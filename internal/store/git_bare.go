package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const zeroSHA = "0000000000000000000000000000000000000000"

func initBareRepo(ctx context.Context, repoDir, defaultBranch string) error {
	defaultBranch = NormalizeBranchRef(defaultBranch)
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		return fmt.Errorf("mkdir repoDir: %w", err)
	}
	headPath := filepath.Join(repoDir, "HEAD")
	if _, err := os.Stat(headPath); os.IsNotExist(err) {
		if _, err := runStoreGit(ctx, repoDir, "init", "--bare"); err != nil {
			return fmt.Errorf("git init --bare: %w", err)
		}
	}
	headContent := fmt.Sprintf("ref: %s\n", defaultBranch)
	return atomicWriteStoreFile(headPath, []byte(headContent), 0o644)
}

func showRefs(ctx context.Context, repoDir string) (map[string]string, error) {
	refs := make(map[string]string)
	out, err := runStoreGit(ctx, repoDir, "show-ref")
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && strings.TrimSpace(out) == "" {
			return refs, nil
		}
		return nil, fmt.Errorf("git show-ref: %w", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) >= 2 {
			refs[parts[1]] = parts[0]
		}
	}
	return refs, nil
}

func writePackedRefs(repoDir string, refs map[string]string, defaultBranch string) error {
	defaultBranch = NormalizeBranchRef(defaultBranch)
	var buf bytes.Buffer
	buf.WriteString("# pack-refs with: peeled fully-peeled sorted\n")

	keys := make([]string, 0, len(refs))
	for k := range refs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, refName := range keys {
		sha := strings.TrimSpace(refs[refName])
		if sha == "" || sha == zeroSHA || !strings.HasPrefix(refName, "refs/") {
			continue
		}
		buf.WriteString(fmt.Sprintf("%s %s\n", sha, refName))
	}

	if err := os.MkdirAll(filepath.Join(repoDir, "refs", "heads"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(repoDir, "refs", "tags"), 0o755); err != nil {
		return err
	}

	if err := atomicWriteStoreFile(filepath.Join(repoDir, "packed-refs"), buf.Bytes(), 0o644); err != nil {
		return err
	}
	headContent := fmt.Sprintf("ref: %s\n", defaultBranch)
	if err := atomicWriteStoreFile(filepath.Join(repoDir, "HEAD"), []byte(headContent), 0o644); err != nil {
		return err
	}

	// Prune loose ref files only AFTER packed-refs and HEAD are atomically in place,
	// without unlinking the top-level refs/heads or refs/tags directories.
	pruneLooseRefFiles(filepath.Join(repoDir, "refs", "heads"))
	pruneLooseRefFiles(filepath.Join(repoDir, "refs", "tags"))
	return nil
}

func pruneLooseRefFiles(root string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		child := filepath.Join(root, entry.Name())
		if entry.IsDir() {
			pruneLooseRefSubdir(child)
		} else {
			_ = os.Remove(child)
		}
	}
}

func pruneLooseRefSubdir(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		child := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			pruneLooseRefSubdir(child)
		} else {
			_ = os.Remove(child)
		}
	}
	_ = os.Remove(dir)
}

func hasLooseObjects(repoDir string) (bool, error) {
	objDir := filepath.Join(repoDir, "objects")
	entries, err := os.ReadDir(objDir)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || len(entry.Name()) != 2 {
			continue
		}
		subEntries, err := os.ReadDir(filepath.Join(objDir, entry.Name()))
		if err == nil && len(subEntries) > 0 {
			return true, nil
		}
	}
	return false, nil
}

func repackIncremental(ctx context.Context, repoDir string) error {
	hasLoose, err := hasLooseObjects(repoDir)
	if err != nil || !hasLoose {
		return err
	}
	if _, err := runStoreGit(ctx, repoDir, "repack", "-d"); err != nil {
		return fmt.Errorf("git repack -d: %w", err)
	}
	_, _ = runStoreGit(ctx, repoDir, "prune-packed")
	return nil
}

func repackAll(ctx context.Context, repoDir string) error {
	if _, err := runStoreGit(ctx, repoDir, "repack", "-a", "-d"); err != nil {
		return fmt.Errorf("git repack -ad: %w", err)
	}
	_, _ = runStoreGit(ctx, repoDir, "prune-packed")
	return nil
}

func listPackBases(repoDir string) ([]string, error) {
	packDir := filepath.Join(repoDir, "objects", "pack")
	entries, err := os.ReadDir(packDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	hasPack := make(map[string]bool)
	hasIdx := make(map[string]bool)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, "pack-") && strings.HasSuffix(name, ".pack") {
			hasPack[strings.TrimSuffix(name, ".pack")] = true
		} else if strings.HasPrefix(name, "pack-") && strings.HasSuffix(name, ".idx") {
			hasIdx[strings.TrimSuffix(name, ".idx")] = true
		}
	}
	var bases []string
	for b := range hasPack {
		if hasIdx[b] {
			bases = append(bases, b)
		}
	}
	sort.Strings(bases)
	return bases, nil
}

func runStoreGit(ctx context.Context, repoDir string, args ...string) (string, error) {
	fullArgs := append([]string{"-C", repoDir}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func atomicWriteStoreFile(destPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Chmod(perm); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, destPath)
}
