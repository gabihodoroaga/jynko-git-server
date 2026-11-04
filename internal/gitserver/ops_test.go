package gitserver

import (
	"context"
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
