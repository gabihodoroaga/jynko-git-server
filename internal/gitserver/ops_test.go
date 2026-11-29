package gitserver

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBareRepoPlumbingAndMergeTree(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	bareDir := filepath.Join(tmpDir, "repo.git")
	workDir := filepath.Join(tmpDir, "work")

	if err := InitBareRepo(ctx, bareDir, "refs/heads/main"); err != nil {
		t.Fatalf("InitBareRepo failed: %v", err)
	}

	// Clone into a working directory to create initial commits and branches.
	runCmd(t, tmpDir, "git", "clone", bareDir, workDir)
	runCmd(t, workDir, "git", "config", "user.name", "Alice")
	runCmd(t, workDir, "git", "config", "user.email", "alice@example.com")
	runCmd(t, workDir, "git", "checkout", "-b", "main")

	writeTestFile(t, filepath.Join(workDir, "README.md"), "# Test Repo\nLine 1\n")
	writeTestFile(t, filepath.Join(workDir, "internal", "app.go"), "package internal\n\nfunc Version() string { return \"v1\" }\n")
	runCmd(t, workDir, "git", "add", ".")
	runCmd(t, workDir, "git", "commit", "-m", "Initial commit")
	runCmd(t, workDir, "git", "push", "origin", "main")

	// Create a feature branch that modifies README.md and adds a new file.
	runCmd(t, workDir, "git", "checkout", "-b", "feat-x")
	writeTestFile(t, filepath.Join(workDir, "README.md"), "# Test Repo\nLine 1\nFeature X addition\n")
	writeTestFile(t, filepath.Join(workDir, "internal", "feature.go"), "package internal\n\nconst Feature = true\n")
	runCmd(t, workDir, "git", "add", ".")
	runCmd(t, workDir, "git", "commit", "-m", "Add feature X")
	runCmd(t, workDir, "git", "push", "origin", "feat-x")

	// Advance main on a non-conflicting file so main and feat-x diverge (3-way merge needed).
	runCmd(t, workDir, "git", "checkout", "main")
	writeTestFile(t, filepath.Join(workDir, "internal", "app.go"), "package internal\n\nfunc Version() string { return \"v2\" }\n")
	runCmd(t, workDir, "git", "add", ".")
	runCmd(t, workDir, "git", "commit", "-m", "Bump version to v2 on main")
	runCmd(t, workDir, "git", "push", "origin", "main")

	// 1. Test ShowRefs
	refs, err := ShowRefs(ctx, bareDir)
	if err != nil {
		t.Fatalf("ShowRefs failed: %v", err)
	}
	mainSHA := refs["refs/heads/main"]
	featSHA := refs["refs/heads/feat-x"]
	if mainSHA == "" || featSHA == "" {
		t.Fatalf("expected main and feat-x refs, got %v", refs)
	}

	// 2. Test ListTree and ReadBlob
	entries, err := ListTree(ctx, bareDir, "refs/heads/main", "")
	if err != nil {
		t.Fatalf("ListTree failed: %v", err)
	}
	if len(entries) != 2 || entries[0].Name != "internal" || entries[0].Type != "tree" || entries[1].Name != "README.md" {
		t.Fatalf("unexpected tree entries: %+v", entries)
	}

	blob, err := ReadBlob(ctx, bareDir, "refs/heads/feat-x", "internal/feature.go")
	if err != nil {
		t.Fatalf("ReadBlob failed: %v", err)
	}
	if !strings.Contains(string(blob), "const Feature = true") {
		t.Fatalf("unexpected blob content: %s", string(blob))
	}

	// 3. Test CommitLog, DiffUnified, DiffNameOnly
	commits, err := CommitLog(ctx, bareDir, "refs/heads/main", 10)
	if err != nil {
		t.Fatalf("CommitLog failed: %v", err)
	}
	if len(commits) != 2 {
		t.Fatalf("expected 2 commits on main, got %d", len(commits))
	}

	changedFiles, err := DiffNameOnly(ctx, bareDir, "refs/heads/main", "refs/heads/feat-x", true)
	if err != nil {
		t.Fatalf("DiffNameOnly failed: %v", err)
	}
	if len(changedFiles) != 2 {
		t.Fatalf("expected 2 changed files in feat-x, got %v", changedFiles)
	}

	// 4. Test ListNewBlobsWithSizes
	baseSHA, err := MergeBase(ctx, bareDir, mainSHA, featSHA)
	if err != nil {
		t.Fatalf("MergeBase failed: %v", err)
	}
	blobs, err := ListNewBlobsWithSizes(ctx, bareDir, baseSHA, featSHA)
	if err != nil {
		t.Fatalf("ListNewBlobsWithSizes failed: %v", err)
	}
	if len(blobs) != 2 {
		t.Fatalf("expected 2 new blobs in feat-x, got %+v", blobs)
	}

	// 5. Test clean 3-way MergeTree + CommitTree in bare repository
	mergeRes, err := MergeTree(ctx, bareDir, "refs/heads/main", "refs/heads/feat-x")
	if err != nil {
		t.Fatalf("MergeTree failed: %v", err)
	}
	if mergeRes.HasConflicts || mergeRes.TreeSHA == "" {
		t.Fatalf("expected clean merge tree, got %+v", mergeRes)
	}

	mergeCommitSHA, err := CommitTree(ctx, bareDir, mergeRes.TreeSHA, []string{mainSHA, featSHA}, "Alice", "alice@example.com", "Merge PR #1")
	if err != nil {
		t.Fatalf("CommitTree failed: %v", err)
	}
	if err := UpdateRef(ctx, bareDir, "refs/heads/main", mergeCommitSHA); err != nil {
		t.Fatalf("UpdateRef failed: %v", err)
	}

	// Verify merged main has both v2 in internal/app.go and internal/feature.go
	mergedBlob, err := ReadBlob(ctx, bareDir, "refs/heads/main", "internal/feature.go")
	if err != nil || !strings.Contains(string(mergedBlob), "Feature = true") {
		t.Fatalf("expected feature.go on merged main, got err=%v", err)
	}

	// 6. Test conflicting branch detection via MergeTree
	runCmd(t, workDir, "git", "checkout", "-b", "conflict-branch", baseSHA)
	writeTestFile(t, filepath.Join(workDir, "internal", "app.go"), "package internal\n\nfunc Version() string { return \"conflict-v99\" }\n")
	runCmd(t, workDir, "git", "add", ".")
	runCmd(t, workDir, "git", "commit", "-m", "Conflicting version change")
	runCmd(t, workDir, "git", "push", "origin", "conflict-branch")

	conflictRes, err := MergeTree(ctx, bareDir, "refs/heads/main", "refs/heads/conflict-branch")
	if err != nil {
		t.Fatalf("MergeTree on conflict failed: %v", err)
	}
	if !conflictRes.HasConflicts {
		t.Fatalf("expected HasConflicts == true, got %+v", conflictRes)
	}
	if len(conflictRes.Conflicts) != 1 || conflictRes.Conflicts[0].Path != "internal/app.go" ||
		!conflictRes.Conflicts[0].InTarget || !conflictRes.Conflicts[0].InSource || conflictRes.Conflicts[0].Types[0] != "contents" {
		t.Fatalf("expected structured conflict for internal/app.go, got %+v", conflictRes.Conflicts)
	}
	conflicted, err := ReadBlob(ctx, bareDir, conflictRes.TreeSHA, "internal/app.go")
	if err != nil || !strings.Contains(string(conflicted), "<<<<<<< refs/heads/main") || !strings.Contains(string(conflicted), "conflict-v99") {
		t.Fatalf("conflicted tree should hold the file with markers, err=%v content=%s", err, conflicted)
	}
}

func runCmd(t *testing.T, dir string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v failed: %v\n%s", name, args, err, string(out))
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGitFlagInjectionAndInputValidation(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	bareDir := filepath.Join(tmpDir, "sec.git")
	workDir := filepath.Join(tmpDir, "work")

	if err := InitBareRepo(ctx, bareDir, "refs/heads/main"); err != nil {
		t.Fatalf("InitBareRepo: %v", err)
	}
	runCmd(t, tmpDir, "git", "clone", bareDir, workDir)
	runCmd(t, workDir, "git", "config", "user.name", "Sec Tester")
	runCmd(t, workDir, "git", "config", "user.email", "sec@example.com")
	runCmd(t, workDir, "git", "checkout", "-b", "main")
	writeTestFile(t, filepath.Join(workDir, ".github", "CODEOWNERS"), "* @sec-lead\n")
	writeTestFile(t, filepath.Join(workDir, "docs", "My Guide.md"), "# Guide\n")
	runCmd(t, workDir, "git", "add", ".")
	runCmd(t, workDir, "git", "commit", "-m", "Seed commit")
	runCmd(t, workDir, "git", "push", "origin", "main")

	mainSHA, err := ResolveRef(ctx, bareDir, "refs/heads/main")
	if err != nil {
		t.Fatalf("ResolveRef valid main: %v", err)
	}

	// Verify valid edge-case paths (.github/CODEOWNERS, spaces in filenames) and IsAncestor / DeleteRef
	if _, err := ReadBlob(ctx, bareDir, "refs/heads/main", ".github/CODEOWNERS"); err != nil {
		t.Fatalf("ReadBlob .github/CODEOWNERS failed: %v", err)
	}
	if _, err := ReadBlob(ctx, bareDir, mainSHA, "docs/My Guide.md"); err != nil {
		t.Fatalf("ReadBlob with SHA and space in filename failed: %v", err)
	}
	isAnc, err := IsAncestor(ctx, bareDir, mainSHA, mainSHA)
	if err != nil || !isAnc {
		t.Fatalf("IsAncestor expected true, got isAnc=%v err=%v", isAnc, err)
	}
	if err := UpdateRef(ctx, bareDir, "refs/heads/temp-branch", mainSHA); err != nil {
		t.Fatalf("UpdateRef failed: %v", err)
	}
	if err := DeleteRef(ctx, bareDir, "refs/heads/temp-branch"); err != nil {
		t.Fatalf("DeleteRef failed: %v", err)
	}

	// Verify flag injection payloads never execute flags or write files
	probeFile := filepath.Join(tmpDir, "flag-injection-probe")
	flagPayload := "--output=" + probeFile

	for _, badRef := range []string{
		"",
		flagPayload,
		"-n1",
		"--ext-diff",
		"--exec=touch " + probeFile,
		"refs/heads/main:README.md",
		"refs/heads/main..refs/heads/feat",
		"HEAD~1",
		"HEAD^{tree}",
		"refs/heads/.hidden",
		"refs/heads/branch.lock",
		"refs/heads/bad\x00ref",
		"refs/heads/bad\nref",
	} {
		if err := ValidateGitRef(badRef); !errors.Is(err, ErrInvalidGitRef) {
			t.Fatalf("ValidateGitRef(%q) expected ErrInvalidGitRef, got %v", badRef, err)
		}
	}

	// Verify ReadBlob, ListTree, CommitLog, DiffUnified, DiffNameOnly, ResolveRef, MergeBase, IsAncestor, MergeTree, UpdateRef, DeleteRef, ListNewBlobsWithSizes reject flagPayload
	if _, err := ReadBlob(ctx, bareDir, flagPayload, "docs/My Guide.md"); !errors.Is(err, ErrInvalidGitRef) {
		t.Fatalf("ReadBlob flagPayload expected ErrInvalidGitRef, got %v", err)
	}
	if _, err := ListTree(ctx, bareDir, flagPayload, ""); !errors.Is(err, ErrInvalidGitRef) {
		t.Fatalf("ListTree flagPayload expected ErrInvalidGitRef, got %v", err)
	}
	if _, err := CommitLog(ctx, bareDir, flagPayload, 10); !errors.Is(err, ErrInvalidGitRef) {
		t.Fatalf("CommitLog flagPayload expected ErrInvalidGitRef, got %v", err)
	}
	if _, err := CommitLog(ctx, bareDir, "refs/heads/main.."+flagPayload, 10); !errors.Is(err, ErrInvalidGitRef) {
		t.Fatalf("CommitLog range flagPayload expected ErrInvalidGitRef, got %v", err)
	}
	if _, err := DiffUnified(ctx, bareDir, flagPayload, "refs/heads/main", false); !errors.Is(err, ErrInvalidGitRef) {
		t.Fatalf("DiffUnified flagPayload expected ErrInvalidGitRef, got %v", err)
	}
	if _, err := DiffNameOnly(ctx, bareDir, "refs/heads/main", flagPayload, true); !errors.Is(err, ErrInvalidGitRef) {
		t.Fatalf("DiffNameOnly flagPayload expected ErrInvalidGitRef, got %v", err)
	}
	if _, err := ResolveRef(ctx, bareDir, flagPayload); !errors.Is(err, ErrInvalidGitRef) {
		t.Fatalf("ResolveRef flagPayload expected ErrInvalidGitRef, got %v", err)
	}
	if _, err := MergeBase(ctx, bareDir, flagPayload, mainSHA); !errors.Is(err, ErrInvalidGitRef) {
		t.Fatalf("MergeBase flagPayload expected ErrInvalidGitRef, got %v", err)
	}
	if _, err := IsAncestor(ctx, bareDir, flagPayload, mainSHA); !errors.Is(err, ErrInvalidGitRef) {
		t.Fatalf("IsAncestor flagPayload expected ErrInvalidGitRef, got %v", err)
	}
	if _, err := MergeTree(ctx, bareDir, flagPayload, "refs/heads/main"); !errors.Is(err, ErrInvalidGitRef) {
		t.Fatalf("MergeTree flagPayload expected ErrInvalidGitRef, got %v", err)
	}
	if err := UpdateRef(ctx, bareDir, flagPayload, mainSHA); !errors.Is(err, ErrInvalidGitRef) {
		t.Fatalf("UpdateRef flagPayload expected ErrInvalidGitRef, got %v", err)
	}
	if err := DeleteRef(ctx, bareDir, flagPayload); !errors.Is(err, ErrInvalidGitRef) {
		t.Fatalf("DeleteRef flagPayload expected ErrInvalidGitRef, got %v", err)
	}
	if _, err := ListNewBlobsWithSizes(ctx, bareDir, ZeroSHA, flagPayload); !errors.Is(err, ErrInvalidGitRef) {
		t.Fatalf("ListNewBlobsWithSizes flagPayload expected ErrInvalidGitRef, got %v", err)
	}

	if _, statErr := os.Stat(probeFile); !os.IsNotExist(statErr) {
		t.Fatalf("CRITICAL: Git flag injection created %s!", probeFile)
	}

	// Verify path traversal and control-byte rejection in ReadBlob / ListTree
	for _, badPath := range []string{
		"..",
		"../etc/passwd",
		"docs/../../etc/passwd",
		"docs/./secret",
		"docs//secret",
		"docs\\secret",
		"docs/bad\x00file.md",
		"docs/bad\nfile.md",
	} {
		if _, err := ReadBlob(ctx, bareDir, "refs/heads/main", badPath); !errors.Is(err, ErrInvalidGitPath) {
			t.Fatalf("ReadBlob(%q) expected ErrInvalidGitPath, got %v", badPath, err)
		}
		if _, err := ListTree(ctx, bareDir, "refs/heads/main", badPath); !errors.Is(err, ErrInvalidGitPath) {
			t.Fatalf("ListTree(%q) expected ErrInvalidGitPath, got %v", badPath, err)
		}
	}
}

func TestParseMergeTreeZStructuredConflicts(t *testing.T) {
	out := strings.Join([]string{
		"af8e63bff45b7e6fd4f21c0e28aae3d4b23ed69e",
		"100644 bdc955b7b2e610ad5a72302b139a2e6cb325519a 1\tbin.dat",
		"100644 a903574af00b573ad9bdb2bccf8d93ed00c675de 2\tbin.dat",
		"100644 8835708590a9afa236e1bbad18df9d23de82ccd3 3\tbin.dat",
		"100644 2fa992c0b8b5c6acd2bdd4fa31de29d29799bdd5 1\tdir/del me.txt",
		"100644 5ea2ed416fbd4a4cbe227b75fe255dd7fa6bd4d6 2\tdir/del me.txt",
		"",
		"1", "bin.dat", "CONFLICT (binary)", "warning: Cannot merge binary files: bin.dat (main vs. feat)\n",
		"1", "bin.dat", "Auto-merging", "Auto-merging bin.dat\n",
		"1", "bin.dat", "CONFLICT (contents)", "CONFLICT (content): Merge conflict in bin.dat\n",
		"1", "dir/del me.txt", "CONFLICT (modify/delete)", "CONFLICT (modify/delete): dir/del me.txt deleted in feat and modified in main.\n",
		"",
	}, "\x00")
	res := parseMergeTreeZ(out)
	if res.TreeSHA != "af8e63bff45b7e6fd4f21c0e28aae3d4b23ed69e" {
		t.Fatalf("tree = %q", res.TreeSHA)
	}
	if len(res.Conflicts) != 2 {
		t.Fatalf("expected 2 conflicted paths, got %+v", res.Conflicts)
	}
	bin, del := res.Conflicts[0], res.Conflicts[1]
	if bin.Path != "bin.dat" || !bin.InBase || !bin.InTarget || !bin.InSource {
		t.Fatalf("bad bin entry: %+v", bin)
	}
	if strings.Join(bin.Types, ",") != "binary,contents" || len(bin.Messages) != 2 {
		t.Fatalf("bad bin types/messages (Auto-merging must be skipped): %+v", bin)
	}
	if del.Path != "dir/del me.txt" || !del.InBase || !del.InTarget || del.InSource || del.Types[0] != "modify/delete" {
		t.Fatalf("bad modify/delete entry: %+v", del)
	}
	// Backwards-compatible CONFLICT message list (the binary warning is not a CONFLICT line).
	if len(res.ConflictFiles) != 2 || !strings.HasPrefix(res.ConflictFiles[0], "CONFLICT (content)") {
		t.Fatalf("ConflictFiles = %v", res.ConflictFiles)
	}
	if strings.HasSuffix(res.ConflictFiles[0], "\n") {
		t.Fatalf("messages must be trimmed")
	}

	clean := parseMergeTreeZ("a5b89b48b15ba7371f67a0bde65eb5cf54020f6f\x00")
	if clean.TreeSHA != "a5b89b48b15ba7371f67a0bde65eb5cf54020f6f" || len(clean.Conflicts) != 0 || len(clean.ConflictFiles) != 0 {
		t.Fatalf("clean parse = %+v", clean)
	}
}
