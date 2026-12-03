package gitserver

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// TreeEntry represents a single file (blob) or directory (tree) in a Git tree.
type TreeEntry struct {
	Mode string `json:"mode"`
	Type string `json:"type"` // "blob" or "tree"
	SHA  string `json:"sha"`
	Size int64  `json:"size"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// CommitInfo represents metadata for a single Git commit.
type CommitInfo struct {
	SHA         string    `json:"sha"`
	ShortSHA    string    `json:"shortSha"`
	AuthorName  string    `json:"authorName"`
	AuthorEmail string    `json:"authorEmail"`
	Subject     string    `json:"subject"`
	Body        string    `json:"body"`
	CommittedAt time.Time `json:"committedAt"`
}

// MergeTreeResult holds the outcome of `git merge-tree --write-tree`.
type MergeTreeResult struct {
	TreeSHA      string `json:"treeSha"`
	HasConflicts bool   `json:"hasConflicts"`
	// ConflictFiles holds the human-readable `CONFLICT (...)` messages (one per conflict).
	ConflictFiles []string `json:"conflictFiles,omitempty"`
	// ConflictDetails is the newline-joined list of all informational messages.
	ConflictDetails string `json:"conflictDetails,omitempty"`
	// Conflicts lists each conflicted path with the index stages present and its conflict messages (GITS-26).
	Conflicts []MergeConflictEntry `json:"conflicts,omitempty"`
}

// MergeConflictEntry describes one conflicted path from `git merge-tree --write-tree -z`.
// Stage 1 is the merge base, stage 2 the target ("ours") and stage 3 the source ("theirs").
// The conflicted version of the file (with conflict markers for content conflicts) is stored
// at Path inside MergeTreeResult.TreeSHA.
type MergeConflictEntry struct {
	Path     string   `json:"path"`
	InBase   bool     `json:"inBase"`
	InTarget bool     `json:"inTarget"`
	InSource bool     `json:"inSource"`
	Types    []string `json:"types,omitempty"`
	Messages []string `json:"messages,omitempty"`
}

// ObjectSizeInfo holds size metadata for a Git object inspected during pre-receive checks.
type ObjectSizeInfo struct {
	SHA  string `json:"sha"`
	Type string `json:"type"`
	Size int64  `json:"size"`
	Path string `json:"path"`
}

// ZeroSHA is the 40-character all-zero Git object ID representing creation or deletion.
const ZeroSHA = "0000000000000000000000000000000000000000"

var (
	// ErrInvalidGitRef indicates an invalid or unsafe Git reference, revision, or object ID.
	ErrInvalidGitRef = errors.New("invalid git reference")
	// ErrInvalidGitPath indicates an invalid or unsafe repository tree/blob path.
	ErrInvalidGitPath = errors.New("invalid git path")
)

// ValidateGitRef validates a single Git reference, short branch/tag name, or commit/tree SHA
// before passing it to a `git` subprocess. It rejects empty strings, leading '-' (flag injection),
// whitespace/control bytes, range operators ('..'), colons (':'), and Git ref metacharacters.
func ValidateGitRef(ref string) error {
	if ref == "" {
		return fmt.Errorf("%w: empty reference", ErrInvalidGitRef)
	}
	if len(ref) > 256 {
		return fmt.Errorf("%w: reference exceeds maximum length", ErrInvalidGitRef)
	}
	if strings.HasPrefix(ref, "-") {
		return fmt.Errorf("%w: reference cannot start with '-'", ErrInvalidGitRef)
	}
	if ref == "@" || strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") ||
		strings.HasPrefix(ref, ".") || strings.HasSuffix(ref, ".") || strings.HasSuffix(ref, ".lock") {
		return fmt.Errorf("%w: malformed reference %q", ErrInvalidGitRef, ref)
	}
	if strings.Contains(ref, "..") || strings.Contains(ref, "//") || strings.Contains(ref, "@{") {
		return fmt.Errorf("%w: forbidden sequence in reference %q", ErrInvalidGitRef, ref)
	}
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if c <= 0x20 || c == 0x7f {
			return fmt.Errorf("%w: control or whitespace character in reference", ErrInvalidGitRef)
		}
		switch c {
		case ':', '~', '^', '?', '*', '[', '\\':
			return fmt.Errorf("%w: forbidden character %q in reference", ErrInvalidGitRef, c)
		}
	}
	for _, seg := range strings.Split(ref, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") || strings.HasSuffix(seg, ".lock") {
			return fmt.Errorf("%w: invalid component in reference %q", ErrInvalidGitRef, ref)
		}
	}
	return nil
}

// ValidateGitRevRange validates either a single Git reference/SHA or a two-dot/three-dot
// revision range (`base..head` or `base...head`) where both endpoints pass ValidateGitRef.
func ValidateGitRevRange(revRange string) error {
	if revRange == "" {
		return fmt.Errorf("%w: empty revision range", ErrInvalidGitRef)
	}
	if strings.HasPrefix(revRange, "-") {
		return fmt.Errorf("%w: revision range cannot start with '-'", ErrInvalidGitRef)
	}
	if base, head, ok := strings.Cut(revRange, "..."); ok {
		if err := ValidateGitRef(base); err != nil {
			return err
		}
		return ValidateGitRef(head)
	}
	if base, head, ok := strings.Cut(revRange, ".."); ok {
		if err := ValidateGitRef(base); err != nil {
			return err
		}
		return ValidateGitRef(head)
	}
	return ValidateGitRef(revRange)
}

// CleanAndValidateGitPath normalizes a repository-relative tree/blob path and rejects
// NUL/control characters, backslashes, and '.' / '..' traversal segments.
func CleanAndValidateGitPath(p string, allowEmpty bool) (string, error) {
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c < 0x20 || c == 0x7f {
			return "", fmt.Errorf("%w: control character in path", ErrInvalidGitPath)
		}
		if c == '\\' {
			return "", fmt.Errorf("%w: backslash not allowed in git path", ErrInvalidGitPath)
		}
	}
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		if allowEmpty {
			return "", nil
		}
		return "", fmt.Errorf("%w: path is required", ErrInvalidGitPath)
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("%w: invalid path segment %q", ErrInvalidGitPath, seg)
		}
	}
	return trimmed, nil
}

// IsZeroSHA returns true if sha is empty or all zeros.
func IsZeroSHA(sha string) bool {
	trimmed := strings.TrimSpace(sha)
	return trimmed == "" || trimmed == ZeroSHA
}

// InitBareRepo initializes a bare Git repository at repoDir if it does not already exist.
func InitBareRepo(ctx context.Context, repoDir, defaultBranch string) error {
	if defaultBranch == "" {
		defaultBranch = "refs/heads/main"
	} else if !strings.HasPrefix(defaultBranch, "refs/heads/") {
		defaultBranch = "refs/heads/" + defaultBranch
	}
	if err := ValidateGitRef(defaultBranch); err != nil {
		return err
	}

	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		return fmt.Errorf("mkdir repoDir: %w", err)
	}

	headPath := filepath.Join(repoDir, "HEAD")
	if _, err := os.Stat(headPath); os.IsNotExist(err) {
		if _, err := runGit(ctx, repoDir, nil, "init", "--bare"); err != nil {
			return fmt.Errorf("git init --bare: %w", err)
		}
	}

	// Ensure HEAD points to defaultBranch.
	headContent := fmt.Sprintf("ref: %s\n", defaultBranch)
	if err := atomicWriteFile(headPath, []byte(headContent), 0o644); err != nil {
		return fmt.Errorf("write HEAD: %w", err)
	}
	return nil
}

// ShowRefs returns a map of refName -> 40-char SHA for all refs in the bare repository.
func ShowRefs(ctx context.Context, repoDir string) (map[string]string, error) {
	refs := make(map[string]string)
	out, err := runGit(ctx, repoDir, nil, "show-ref")
	if err != nil {
		// git show-ref exits with code 1 when a repository has no refs yet.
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

// ResolveRef resolves a branch name, tag, or commit-ish to a 40-character commit SHA.
func ResolveRef(ctx context.Context, repoDir, ref string) (string, error) {
	if err := ValidateGitRef(ref); err != nil {
		return "", err
	}
	out, err := runGit(ctx, repoDir, nil, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("resolve ref %q: %w", ref, err)
	}
	return strings.TrimSpace(out), nil
}

// WritePackedRefs writes the authoritative refs map to `<repoDir>/packed-refs` and updates `HEAD`.
// It also removes loose ref files under `refs/heads` and `refs/tags` so `packed-refs` is never shadowed.
func WritePackedRefs(repoDir string, refs map[string]string, defaultBranch string) error {
	if defaultBranch == "" {
		defaultBranch = "refs/heads/main"
	} else if !strings.HasPrefix(defaultBranch, "refs/heads/") {
		defaultBranch = "refs/heads/" + defaultBranch
	}
	if err := ValidateGitRef(defaultBranch); err != nil {
		return err
	}

	var buf bytes.Buffer
	buf.WriteString("# pack-refs with: peeled fully-peeled sorted\n")

	keys := make([]string, 0, len(refs))
	for k := range refs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, refName := range keys {
		sha := strings.TrimSpace(refs[refName])
		if IsZeroSHA(sha) || !strings.HasPrefix(refName, "refs/") {
			continue
		}
		if ValidateGitRef(refName) != nil || ValidateGitRef(sha) != nil {
			continue
		}
		buf.WriteString(fmt.Sprintf("%s %s\n", sha, refName))
	}

	if err := os.MkdirAll(filepath.Join(repoDir, "refs", "heads"), 0o755); err != nil {
		return fmt.Errorf("mkdir refs/heads: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(repoDir, "refs", "tags"), 0o755); err != nil {
		return fmt.Errorf("mkdir refs/tags: %w", err)
	}

	packedRefsPath := filepath.Join(repoDir, "packed-refs")
	if err := atomicWriteFile(packedRefsPath, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write packed-refs: %w", err)
	}

	headPath := filepath.Join(repoDir, "HEAD")
	headContent := fmt.Sprintf("ref: %s\n", defaultBranch)
	if err := atomicWriteFile(headPath, []byte(headContent), 0o644); err != nil {
		return fmt.Errorf("write HEAD: %w", err)
	}

	// Remove loose ref files AFTER packed-refs and HEAD are atomically in place so packed-refs is authoritative
	// without deleting the refs/heads or refs/tags directories themselves.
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

// HasLooseObjects returns true if the bare repo currently has any unpacked loose objects in `objects/00..ff`.
func HasLooseObjects(repoDir string) (bool, error) {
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

// RepackIncremental packs only loose objects into a new packfile without modifying existing packs.
func RepackIncremental(ctx context.Context, repoDir string) error {
	hasLoose, err := HasLooseObjects(repoDir)
	if err != nil {
		return err
	}
	if !hasLoose {
		return nil
	}
	_, err = runGit(ctx, repoDir, nil, "repack", "-d")
	if err != nil {
		return fmt.Errorf("git repack -d: %w", err)
	}
	_, _ = runGit(ctx, repoDir, nil, "prune-packed")
	return nil
}

// RepackAll consolidates all existing packfiles and loose objects into a single consolidated packfile.
func RepackAll(ctx context.Context, repoDir string) error {
	_, err := runGit(ctx, repoDir, nil, "repack", "-a", "-d")
	if err != nil {
		return fmt.Errorf("git repack -ad: %w", err)
	}
	_, _ = runGit(ctx, repoDir, nil, "prune-packed")
	return nil
}

// ListPackBases returns the sorted list of pack base names (e.g. "pack-1a2b3c...") present in `<repoDir>/objects/pack`.
func ListPackBases(repoDir string) ([]string, error) {
	packDir := filepath.Join(repoDir, "objects", "pack")
	entries, err := os.ReadDir(packDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read pack dir: %w", err)
	}

	hasPack := make(map[string]bool)
	hasIdx := make(map[string]bool)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, "pack-") && strings.HasSuffix(name, ".pack") {
			base := strings.TrimSuffix(name, ".pack")
			hasPack[base] = true
		} else if strings.HasPrefix(name, "pack-") && strings.HasSuffix(name, ".idx") {
			base := strings.TrimSuffix(name, ".idx")
			hasIdx[base] = true
		}
	}

	var bases []string
	for base := range hasPack {
		if hasIdx[base] {
			bases = append(bases, base)
		}
	}
	sort.Strings(bases)
	return bases, nil
}

// ListTree lists the immediate entries inside `treePath` at `ref`.
func ListTree(ctx context.Context, repoDir, ref, treePath string) ([]TreeEntry, error) {
	if err := ValidateGitRef(ref); err != nil {
		return nil, err
	}
	cleanPath, err := CleanAndValidateGitPath(treePath, true)
	if err != nil {
		return nil, err
	}
	target := ref
	if cleanPath != "" {
		target = fmt.Sprintf("%s:%s", ref, cleanPath)
	}

	out, err := runGit(ctx, repoDir, nil, "ls-tree", "-l", "--end-of-options", target)
	if err != nil {
		return nil, fmt.Errorf("git ls-tree %s: %w", target, err)
	}

	var entries []TreeEntry
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		// Format: "<mode> <type> <object> <size>\t<file>"
		tabIdx := strings.IndexByte(line, '\t')
		if tabIdx < 0 {
			continue
		}
		meta := strings.Fields(line[:tabIdx])
		name := line[tabIdx+1:]
		if len(meta) < 4 {
			continue
		}
		var size int64
		if meta[3] != "-" {
			size, _ = strconv.ParseInt(meta[3], 10, 64)
		}
		entryPath := name
		if cleanPath != "" {
			entryPath = cleanPath + "/" + name
		}
		entries = append(entries, TreeEntry{
			Mode: meta[0],
			Type: meta[1],
			SHA:  meta[2],
			Size: size,
			Name: name,
			Path: entryPath,
		})
	}

	// Sort directories ("tree") first, then files ("blob") alphabetically.
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Type != entries[j].Type {
			return entries[i].Type == "tree"
		}
		return entries[i].Name < entries[j].Name
	})
	return entries, nil
}

// ReadBlob reads the raw contents of a file at `ref:filePath`.
func ReadBlob(ctx context.Context, repoDir, ref, filePath string) ([]byte, error) {
	if err := ValidateGitRef(ref); err != nil {
		return nil, err
	}
	cleanPath, err := CleanAndValidateGitPath(filePath, false)
	if err != nil {
		return nil, err
	}
	spec := fmt.Sprintf("%s:%s", ref, cleanPath)
	cmd := exec.CommandContext(ctx, "git", "-C", repoDir, "show", "--end-of-options", spec)
	if ctxEnv := GitEnvFromContext(ctx); len(ctxEnv) > 0 {
		cmd.Env = append(os.Environ(), ctxEnv...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git show %s: %w (%s)", spec, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// CommitLog returns commits for `revRange` (e.g., "refs/heads/main" or "refs/heads/main..refs/heads/feat").
func CommitLog(ctx context.Context, repoDir, revRange string, maxCount int) ([]CommitInfo, error) {
	if err := ValidateGitRevRange(revRange); err != nil {
		return nil, err
	}
	if maxCount <= 0 {
		maxCount = 50
	}
	format := "%H%x00%h%x00%an%x00%ae%x00%ct%x00%s%x00%b%x1e"
	out, err := runGit(ctx, repoDir, nil, "log", fmt.Sprintf("-n%d", maxCount), "--format="+format, "--end-of-options", revRange)
	if err != nil {
		return nil, fmt.Errorf("git log %s: %w", revRange, err)
	}
	return parseCommitLogOutput(out), nil
}

func parseCommitLogOutput(out string) []CommitInfo {
	records := strings.Split(out, "\x1e")
	var commits []CommitInfo
	for _, rec := range records {
		rec = strings.TrimSpace(rec)
		if rec == "" {
			continue
		}
		fields := strings.Split(rec, "\x00")
		if len(fields) < 6 {
			continue
		}
		ts, _ := strconv.ParseInt(fields[4], 10, 64)
		var body string
		if len(fields) >= 7 {
			body = strings.TrimSpace(fields[6])
		}
		commits = append(commits, CommitInfo{
			SHA:         fields[0],
			ShortSHA:    fields[1],
			AuthorName:  fields[2],
			AuthorEmail: fields[3],
			CommittedAt: time.Unix(ts, 0).UTC(),
			Subject:     fields[5],
			Body:        body,
		})
	}
	return commits
}

func buildPushRevisionArgs(oldSHA, newSHA string, excludeSHAs []string) ([]string, error) {
	if err := ValidateGitRef(newSHA); err != nil {
		return nil, err
	}
	if !IsZeroSHA(oldSHA) {
		if err := ValidateGitRef(oldSHA); err != nil {
			return nil, err
		}
		return []string{oldSHA + ".." + newSHA}, nil
	}
	revs := []string{newSHA}
	seen := make(map[string]bool, len(excludeSHAs))
	for _, ex := range excludeSHAs {
		ex = strings.TrimSpace(ex)
		if ex == "" || IsZeroSHA(ex) || ex == newSHA || seen[ex] {
			continue
		}
		if err := ValidateGitRef(ex); err != nil {
			return nil, err
		}
		seen[ex] = true
		revs = append(revs, "^"+ex)
	}
	return revs, nil
}

// ListPushedCommits returns all commits introduced between `oldSHA` and `newSHA` without any count cap,
// ensuring large pushes (>100 commits) cannot bypass pre-receive commit message policies.
func ListPushedCommits(ctx context.Context, repoDir, oldSHA, newSHA string, excludeSHAs []string) ([]CommitInfo, error) {
	revArgs, err := buildPushRevisionArgs(oldSHA, newSHA, excludeSHAs)
	if err != nil {
		return nil, err
	}
	format := "%H%x00%h%x00%an%x00%ae%x00%ct%x00%s%x00%b%x1e"
	args := append([]string{"log", "--format=" + format, "--end-of-options"}, revArgs...)
	out, err := runGit(ctx, repoDir, nil, args...)
	if err != nil {
		return nil, fmt.Errorf("git log pushed commits: %w", err)
	}
	return parseCommitLogOutput(out), nil
}

// ScanPushedCommitsPatch streams added lines across every pushed commit (including root commits,
// intermediate commits later reverted/deleted in the same push, and evil merge commits) via `git log -p -c`.
// If `visitAddedLine` returns a non-nil error, scanning halts immediately and returns that error.
func ScanPushedCommitsPatch(
	ctx context.Context,
	repoDir, oldSHA, newSHA string,
	excludeSHAs []string,
	visitAddedLine func(commitSHA, filePath, addedLine string) error,
) error {
	revArgs, err := buildPushRevisionArgs(oldSHA, newSHA, excludeSHAs)
	if err != nil {
		return err
	}

	scanCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	const commitMarker = "__JYNKO_COMMIT__:"
	gitArgs := []string{
		"-C", repoDir,
		"log",
		"-p",
		"-c",
		"-a",
		"--root",
		"--no-color",
		"--unified=0",
		"--format=" + commitMarker + "%H:%P",
		"--end-of-options",
	}
	gitArgs = append(gitArgs, revArgs...)

	cmd := exec.CommandContext(scanCtx, "git", gitArgs...)
	if ctxEnv := GitEnvFromContext(ctx); len(ctxEnv) > 0 {
		cmd.Env = append(os.Environ(), ctxEnv...)
	}

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("git log patch pipe: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start git log patch scan: %w", err)
	}

	reader := bufio.NewReaderSize(stdoutPipe, 64*1024)
	var (
		currentCommit string
		plusCols      = 1
		currentFile   string
		inHunk        bool
		visitErr      error
	)

	for {
		rawLine, readErr := reader.ReadString('\n')
		if len(rawLine) > 0 {
			line := strings.TrimRight(rawLine, "\r\n")
			switch {
			case strings.HasPrefix(line, commitMarker):
				rest := strings.TrimPrefix(line, commitMarker)
				commitSHA, parentsStr, _ := strings.Cut(rest, ":")
				currentCommit = commitSHA
				parents := strings.Fields(parentsStr)
				if len(parents) >= 2 {
					plusCols = len(parents)
				} else {
					plusCols = 1
				}
				currentFile = ""
				inHunk = false

			case strings.HasPrefix(line, "diff --git "),
				strings.HasPrefix(line, "diff --cc "),
				strings.HasPrefix(line, "diff --combined "):
				inHunk = false

			case !inHunk && strings.HasPrefix(line, "+++ b/"):
				currentFile = strings.TrimPrefix(line, "+++ b/")

			case strings.HasPrefix(line, "@@"):
				inHunk = true

			case inHunk && hasLeadingPluses(line, plusCols):
				addedContent := line[plusCols:]
				if err := visitAddedLine(currentCommit, currentFile, addedContent); err != nil {
					visitErr = err
					cancel()
				}
			}
		}
		if visitErr != nil {
			break
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			cancel()
			_ = cmd.Wait()
			return fmt.Errorf("read git log patch stream: %w", readErr)
		}
	}

	waitErr := cmd.Wait()
	if visitErr != nil {
		return visitErr
	}
	if waitErr != nil {
		return fmt.Errorf("git log patch scan failed: %w (%s)", waitErr, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func hasLeadingPluses(s string, count int) bool {
	if count <= 0 || len(s) < count {
		return false
	}
	for i := 0; i < count; i++ {
		if s[i] != '+' {
			return false
		}
	}
	return true
}

// DiffUnified returns the unified diff between `baseRef` and `headRef`.
// If threeDot is true, it compares `baseRef...headRef` (changes since merge-base).
func DiffUnified(ctx context.Context, repoDir, baseRef, headRef string, threeDot bool) (string, error) {
	if err := ValidateGitRef(baseRef); err != nil {
		return "", err
	}
	if err := ValidateGitRef(headRef); err != nil {
		return "", err
	}
	sep := ".."
	if threeDot {
		sep = "..."
	}
	out, err := runGit(ctx, repoDir, nil, "diff", "--no-color", "--end-of-options", baseRef+sep+headRef)
	if err != nil {
		return "", fmt.Errorf("git diff %s%s%s: %w", baseRef, sep, headRef, err)
	}
	return out, nil
}

// DiffNameOnly returns the list of file paths modified between `baseRef` and `headRef`.
func DiffNameOnly(ctx context.Context, repoDir, baseRef, headRef string, threeDot bool) ([]string, error) {
	if err := ValidateGitRef(baseRef); err != nil {
		return nil, err
	}
	if err := ValidateGitRef(headRef); err != nil {
		return nil, err
	}
	sep := ".."
	if threeDot {
		sep = "..."
	}
	out, err := runGit(ctx, repoDir, nil, "diff", "--name-only", "--end-of-options", baseRef+sep+headRef)
	if err != nil {
		return nil, fmt.Errorf("git diff --name-only %s%s%s: %w", baseRef, sep, headRef, err)
	}
	var files []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}

// MergeBase finds the best common ancestor commit SHA between two refs.
func MergeBase(ctx context.Context, repoDir, ref1, ref2 string) (string, error) {
	if err := ValidateGitRef(ref1); err != nil {
		return "", err
	}
	if err := ValidateGitRef(ref2); err != nil {
		return "", err
	}
	out, err := runGit(ctx, repoDir, nil, "merge-base", "--end-of-options", ref1, ref2)
	if err != nil {
		return "", fmt.Errorf("git merge-base %s %s: %w", ref1, ref2, err)
	}
	return strings.TrimSpace(out), nil
}

// IsAncestor returns true if `ancestorSHA` is an ancestor of `descendantSHA` (i.e. fast-forward).
func IsAncestor(ctx context.Context, repoDir, ancestorSHA, descendantSHA string) (bool, error) {
	if err := ValidateGitRef(ancestorSHA); err != nil {
		return false, err
	}
	if err := ValidateGitRef(descendantSHA); err != nil {
		return false, err
	}
	_, err := runGit(ctx, repoDir, nil, "merge-base", "--is-ancestor", "--end-of-options", ancestorSHA, descendantSHA)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return false, nil
		}
		return false, fmt.Errorf("git merge-base --is-ancestor: %w", err)
	}
	return true, nil
}

// MergeTree runs a 3-way merge in a bare repository using `git merge-tree --write-tree -z`.
func MergeTree(ctx context.Context, repoDir, targetRef, sourceRef string) (*MergeTreeResult, error) {
	if err := ValidateGitRef(targetRef); err != nil {
		return nil, err
	}
	if err := ValidateGitRef(sourceRef); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "git", "-C", repoDir, "merge-tree", "--write-tree", "-z", "--end-of-options", targetRef, sourceRef)
	if ctxEnv := GitEnvFromContext(ctx); len(ctxEnv) > 0 {
		cmd.Env = append(os.Environ(), ctxEnv...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()

	if err == nil {
		res := parseMergeTreeZ(stdout.String())
		res.HasConflicts = false
		return res, nil
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		// Exit code 1 indicates merge conflicts.
		res := parseMergeTreeZ(stdout.String())
		res.HasConflicts = true
		return res, nil
	}

	return nil, fmt.Errorf("git merge-tree --write-tree %s %s: %w (%s)", targetRef, sourceRef, err, strings.TrimSpace(stderr.String()))
}

// parseMergeTreeZ parses NUL-separated `git merge-tree --write-tree -z` output:
//
//	<tree>NUL
//	(<mode> SP <oid> SP <stage> TAB <path>NUL)*  NUL
//	(<n>NUL <path>NUL{n} <type>NUL <message>NUL)*
func parseMergeTreeZ(out string) *MergeTreeResult {
	tokens := strings.Split(out, "\x00")
	res := &MergeTreeResult{}
	if len(tokens) == 0 {
		return res
	}
	res.TreeSHA = strings.TrimSpace(tokens[0])
	i := 1

	byPath := map[string]*MergeConflictEntry{}
	var order []string
	entry := func(p string) *MergeConflictEntry {
		if e, ok := byPath[p]; ok {
			return e
		}
		e := &MergeConflictEntry{Path: p}
		byPath[p] = e
		order = append(order, p)
		return e
	}

	// Conflicted file info section, terminated by an empty token.
	for ; i < len(tokens); i++ {
		tok := tokens[i]
		if tok == "" {
			i++
			break
		}
		tab := strings.IndexByte(tok, '\t')
		if tab < 0 {
			continue
		}
		fields := strings.Fields(tok[:tab])
		if len(fields) != 3 {
			continue
		}
		e := entry(tok[tab+1:])
		switch fields[2] {
		case "1":
			e.InBase = true
		case "2":
			e.InTarget = true
		case "3":
			e.InSource = true
		}
	}

	// Informational messages section.
	var details []string
	for i < len(tokens) {
		n, convErr := strconv.Atoi(strings.TrimSpace(tokens[i]))
		if convErr != nil || n < 0 || i+1+n+1 >= len(tokens) {
			break
		}
		paths := tokens[i+1 : i+1+n]
		msgType := tokens[i+1+n]
		msg := strings.TrimRight(tokens[i+2+n], "\n")
		i += n + 3

		details = append(details, msg)
		if !strings.HasPrefix(msgType, "CONFLICT") {
			continue
		}
		if strings.HasPrefix(msg, "CONFLICT ") {
			res.ConflictFiles = append(res.ConflictFiles, msg)
		}
		for _, p := range paths {
			e := entry(p)
			e.Types = appendUnique(e.Types, conflictTypeLabel(msgType))
			e.Messages = appendUnique(e.Messages, msg)
		}
	}
	res.ConflictDetails = strings.Join(details, "\n")
	for _, p := range order {
		res.Conflicts = append(res.Conflicts, *byPath[p])
	}
	return res
}

// conflictTypeLabel turns "CONFLICT (modify/delete)" into "modify/delete".
func conflictTypeLabel(t string) string {
	t = strings.TrimSpace(strings.TrimPrefix(t, "CONFLICT"))
	t = strings.TrimSuffix(strings.TrimPrefix(t, "("), ")")
	return strings.TrimSpace(t)
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

// CommitTree creates a new commit object from `treeSHA` and `parentSHAs` in a bare repository.
func CommitTree(ctx context.Context, repoDir, treeSHA string, parentSHAs []string, authorName, authorEmail, message string) (string, error) {
	if err := ValidateGitRef(treeSHA); err != nil {
		return "", err
	}
	if authorName == "" {
		authorName = authorEmail
	}
	cleanAuthorName := strings.NewReplacer("\x00", "", "\r", "", "\n", "").Replace(authorName)
	cleanAuthorEmail := strings.NewReplacer("\x00", "", "\r", "", "\n", "").Replace(authorEmail)

	args := []string{"commit-tree", treeSHA}
	for _, p := range parentSHAs {
		if !IsZeroSHA(p) {
			if err := ValidateGitRef(p); err != nil {
				return "", err
			}
			args = append(args, "-p", p)
		}
	}
	args = append(args, "-m", message)

	env := []string{
		"GIT_AUTHOR_NAME=" + cleanAuthorName,
		"GIT_AUTHOR_EMAIL=" + cleanAuthorEmail,
		"GIT_COMMITTER_NAME=" + cleanAuthorName,
		"GIT_COMMITTER_EMAIL=" + cleanAuthorEmail,
	}
	out, err := runGit(ctx, repoDir, env, args...)
	if err != nil {
		return "", fmt.Errorf("git commit-tree: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// UpdateRef updates `refName` to `newSHA` in the local bare repository.
func UpdateRef(ctx context.Context, repoDir, refName, newSHA string) error {
	if err := ValidateGitRef(refName); err != nil {
		return err
	}
	if err := ValidateGitRef(newSHA); err != nil {
		return err
	}
	_, err := runGit(ctx, repoDir, nil, "update-ref", "--end-of-options", refName, newSHA)
	if err != nil {
		return fmt.Errorf("git update-ref %s %s: %w", refName, newSHA, err)
	}
	return nil
}

// DeleteRef deletes `refName` from the local bare repository.
func DeleteRef(ctx context.Context, repoDir, refName string) error {
	if err := ValidateGitRef(refName); err != nil {
		return err
	}
	_, err := runGit(ctx, repoDir, nil, "update-ref", "-d", "--end-of-options", refName)
	if err != nil {
		return fmt.Errorf("git update-ref -d %s: %w", refName, err)
	}
	return nil
}

// ListNewBlobsWithSizes inspects all newly introduced blobs in `oldSHA..newSHA` (or reachable from `newSHA` if `oldSHA` is zero).
func ListNewBlobsWithSizes(ctx context.Context, repoDir, oldSHA, newSHA string) ([]ObjectSizeInfo, error) {
	if IsZeroSHA(newSHA) {
		return nil, nil
	}
	if err := ValidateGitRef(newSHA); err != nil {
		return nil, err
	}
	revSpec := newSHA
	if !IsZeroSHA(oldSHA) {
		if err := ValidateGitRef(oldSHA); err != nil {
			return nil, err
		}
		revSpec = oldSHA + ".." + newSHA
	}

	revOut, err := runGit(ctx, repoDir, nil, "rev-list", "--objects", "--end-of-options", revSpec)
	if err != nil {
		return nil, fmt.Errorf("git rev-list --objects %s: %w", revSpec, err)
	}
	if strings.TrimSpace(revOut) == "" {
		return nil, nil
	}

	cmd := exec.CommandContext(ctx, "git", "-C", repoDir, "cat-file", "--batch-check=%(objectname) %(objecttype) %(objectsize) %(rest)")
	if ctxEnv := GitEnvFromContext(ctx); len(ctxEnv) > 0 {
		cmd.Env = append(os.Environ(), ctxEnv...)
	}
	cmd.Stdin = strings.NewReader(revOut)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git cat-file --batch-check: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}

	var blobs []ObjectSizeInfo
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " ", 4)
		if len(parts) < 3 || parts[1] != "blob" {
			continue
		}
		sz, _ := strconv.ParseInt(parts[2], 10, 64)
		var path string
		if len(parts) == 4 {
			path = parts[3]
		}
		blobs = append(blobs, ObjectSizeInfo{
			SHA:  parts[0],
			Type: parts[1],
			Size: sz,
			Path: path,
		})
	}
	return blobs, nil
}

type gitEnvContextKey struct{}

// WithGitEnv attaches extra Git environment variables (such as `GIT_OBJECT_DIRECTORY` and
// `GIT_ALTERNATE_OBJECT_DIRECTORIES` from `git-receive-pack` quarantine) to `ctx`.
func WithGitEnv(ctx context.Context, env []string) context.Context {
	if len(env) == 0 {
		return ctx
	}
	return context.WithValue(ctx, gitEnvContextKey{}, env)
}

// GitEnvFromContext returns any Git environment variables attached to `ctx`.
func GitEnvFromContext(ctx context.Context) []string {
	env, _ := ctx.Value(gitEnvContextKey{}).([]string)
	return env
}

func runGit(ctx context.Context, repoDir string, extraEnv []string, args ...string) (string, error) {
	fullArgs := append([]string{"-C", repoDir}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	ctxEnv := GitEnvFromContext(ctx)
	if len(ctxEnv) > 0 || len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), ctxEnv...)
		cmd.Env = append(cmd.Env, extraEnv...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func atomicWriteFile(destPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()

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

// CommitParents returns the parent SHAs of commit `sha` (empty for a root commit) (GITS-34).
func CommitParents(ctx context.Context, repoDir, sha string) ([]string, error) {
	if err := ValidateGitRef(sha); err != nil {
		return nil, err
	}
	out, err := runGit(ctx, repoDir, nil, "rev-list", "--parents", "-n1", "--end-of-options", sha)
	if err != nil {
		return nil, fmt.Errorf("git rev-list --parents %s: %w", sha, err)
	}
	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) == 0 {
		return nil, fmt.Errorf("commit %s not found", sha)
	}
	return fields[1:], nil
}

// CommitDiff returns the unified diff introduced by commit `sha` (GITS-34): against its first parent, or
// against the empty tree for a root commit. Merge commits therefore show what the merge brought into the
// first-parent line, like `git show --first-parent`.
func CommitDiff(ctx context.Context, repoDir, sha string) (string, error) {
	parents, err := CommitParents(ctx, repoDir, sha)
	if err != nil {
		return "", err
	}
	if len(parents) > 0 {
		return DiffUnified(ctx, repoDir, parents[0], sha, false)
	}
	out, err := runGit(ctx, repoDir, nil, "diff-tree", "-p", "--root", "--no-commit-id", "--no-color", "-M", "--end-of-options", sha)
	if err != nil {
		return "", fmt.Errorf("git diff-tree --root %s: %w", sha, err)
	}
	return out, nil
}
