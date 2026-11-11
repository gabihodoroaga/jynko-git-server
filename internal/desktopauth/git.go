package desktopauth

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// RemoteTransportPrefix is the Git custom remote helper prefix (`jynko::<url>`).
const RemoteTransportPrefix = "jynko::"

// SetupGitOptions configures how `jynko setup-git` registers Git authentication.
type SetupGitOptions struct {
	Host        string
	Local       bool
	SelfExePath string
}

// HandleCredentialHelper implements the standard Git credential helper protocol.
func HandleCredentialHelper(ctx context.Context, action string, in io.Reader, out io.Writer) error {
	switch action {
	case "get":
		supportsAuthType := false
		scanner := bufio.NewScanner(in)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				break
			}
			if line == "capability[]=authtype" {
				supportsAuthType = true
			}
		}

		token, err := GetValidIDToken(ctx)
		if err != nil {
			return fmt.Errorf("retrieve id token: %w", err)
		}

		if supportsAuthType {
			_, _ = fmt.Fprintf(out, "capability[]=authtype\nauthtype=bearer\ncredential=%s\n", token)
		} else {
			_, _ = fmt.Fprintf(out, "authtype=bearer\ncredential=%s\nusername=oauth2\npassword=%s\n", token, token)
		}
		return nil

	case "store", "erase":
		// No-op: token lifecycle is managed by jynko CLI
		return nil

	default:
		return fmt.Errorf("unrecognized credential helper action: %q (expected 'get', 'store', or 'erase')", action)
	}
}

// ParseGitRemoteArgs parses the arguments passed by Git to `git-remote-jynko`
// (`<url>` or `<remote> <url>`) and extracts the underlying HTTP(S) URL and host scope.
func ParseGitRemoteArgs(args []string) (cleanURL string, originScope string, execArgs []string, err error) {
	if len(args) == 0 {
		return "", "", nil, errors.New("git-remote-jynko requires at least a remote URL argument")
	}

	var remoteName, rawURL string
	if len(args) == 1 {
		rawURL = strings.TrimSpace(args[0])
		remoteName = rawURL
	} else {
		remoteName = strings.TrimSpace(args[0])
		rawURL = strings.TrimSpace(args[1])
	}

	cleanURL = strings.TrimPrefix(rawURL, RemoteTransportPrefix)
	cleanRemote := strings.TrimPrefix(remoteName, RemoteTransportPrefix)

	parsed, err := url.Parse(cleanURL)
	if err != nil {
		return "", "", nil, fmt.Errorf("invalid remote URL %q: %w", cleanURL, err)
	}
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return "", "", nil, fmt.Errorf("unsupported remote URL %q: expected http:// or https:// host", cleanURL)
	}

	originScope = fmt.Sprintf("%s://%s/", parsed.Scheme, parsed.Host)
	if len(args) == 1 {
		execArgs = []string{cleanURL}
	} else {
		execArgs = []string{cleanRemote, cleanURL}
	}
	return cleanURL, originScope, execArgs, nil
}

// BuildGitRemoteEnv returns an environment slice that injects a host-scoped
// `http.<originScope>.extraHeader = Authorization: Bearer <token>` via GIT_CONFIG_COUNT,
// preserving any existing GIT_CONFIG_COUNT / GIT_CONFIG_PARAMETERS entries.
func BuildGitRemoteEnv(baseEnv []string, originScope string, token string) []string {
	existingCount := 0
	for _, entry := range baseEnv {
		if val, ok := strings.CutPrefix(entry, "GIT_CONFIG_PARAMETERS="); ok {
			// Avoid sending duplicate Authorization headers if caller already passed `-c http.extraHeader="Authorization: ..."`
			if strings.Contains(strings.ToLower(val), "authorization:") {
				return append([]string(nil), baseEnv...)
			}
		}
		if val, ok := strings.CutPrefix(entry, "GIT_CONFIG_COUNT="); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && n > 0 {
				existingCount = n
			}
		}
	}

	keyVarPrefix := fmt.Sprintf("GIT_CONFIG_KEY_%d=", existingCount)
	valVarPrefix := fmt.Sprintf("GIT_CONFIG_VALUE_%d=", existingCount)

	out := make([]string, 0, len(baseEnv)+3)
	for _, entry := range baseEnv {
		if strings.HasPrefix(entry, "GIT_CONFIG_COUNT=") ||
			strings.HasPrefix(entry, keyVarPrefix) ||
			strings.HasPrefix(entry, valVarPrefix) {
			continue
		}
		out = append(out, entry)
	}

	out = append(out,
		fmt.Sprintf("GIT_CONFIG_KEY_%d=http.%s.extraHeader", existingCount, originScope),
		fmt.Sprintf("GIT_CONFIG_VALUE_%d=Authorization: Bearer %s", existingCount, token),
		fmt.Sprintf("GIT_CONFIG_COUNT=%d", existingCount+1),
	)
	return out
}

// FindGitRemoteHTTPS locates Git's native `git-remote-https` (or `git-remote-http`) executable.
func FindGitRemoteHTTPS() (string, error) {
	candidates := []string{"git-remote-https", "git-remote-http"}
	if runtime.GOOS == "windows" {
		candidates = []string{"git-remote-https.exe", "git-remote-http.exe", "git-remote-https", "git-remote-http"}
	}

	if out, err := exec.Command("git", "--exec-path").Output(); err == nil {
		execDir := strings.TrimSpace(string(out))
		if execDir != "" {
			for _, name := range candidates {
				full := filepath.Join(execDir, name)
				if info, statErr := os.Stat(full); statErr == nil && !info.IsDir() {
					return full, nil
				}
			}
		}
	}

	for _, name := range candidates {
		if full, err := exec.LookPath(name); err == nil {
			return full, nil
		}
	}

	return "", errors.New("could not locate Git's native 'git-remote-https' binary (ensure Git is installed)")
}

// RunGitRemoteHelper executes as `git-remote-jynko`, dynamically fetching/refreshing
// the user's Google OIDC ID token and delegating Smart HTTP transport to `git-remote-https`.
func RunGitRemoteHelper(ctx context.Context, args []string) error {
	_, originScope, execArgs, err := ParseGitRemoteArgs(args)
	if err != nil {
		return err
	}

	token, err := GetValidIDToken(ctx)
	if err != nil {
		return fmt.Errorf("jynko authentication required: %w", err)
	}

	remoteHTTPSBin, err := FindGitRemoteHTTPS()
	if err != nil {
		return err
	}

	env := BuildGitRemoteEnv(os.Environ(), originScope, token)
	argv := append([]string{remoteHTTPSBin}, execArgs...)
	return execReplaceProcess(remoteHTTPSBin, argv, env)
}

// EnsureRemoteHelperInstalled ensures `git-remote-jynko` (or `.exe` on Windows) is installed
// on PATH pointing to the `jynko` binary so Git can invoke the `jynko::` transport helper.
func EnsureRemoteHelperInstalled(selfExePath string) (string, error) {
	if selfExePath == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("resolve jynko executable path: %w", err)
		}
		if resolved, evalErr := filepath.EvalSymlinks(exe); evalErr == nil {
			exe = resolved
		}
		selfExePath = exe
	}

	helperName := "git-remote-jynko"
	if runtime.GOOS == "windows" {
		helperName = "git-remote-jynko.exe"
	}

	primaryDst := filepath.Join(filepath.Dir(selfExePath), helperName)
	if err := installHelperBinary(selfExePath, primaryDst); err == nil {
		return primaryDst, nil
	} else if !errors.Is(err, os.ErrPermission) {
		return "", fmt.Errorf("install %s: %w", primaryDst, err)
	}

	// If primary directory (e.g., /usr/local/bin) is root-owned, check if git-remote-jynko
	// is already available on PATH and points to a valid executable.
	if existing, err := exec.LookPath(helperName); err == nil && existing != "" {
		return existing, nil
	}

	// Otherwise try user-writable directories already present in PATH.
	homeDir, _ := os.UserHomeDir()
	preferredDirs := map[string]bool{}
	if homeDir != "" {
		preferredDirs[filepath.Join(homeDir, ".local", "bin")] = true
		preferredDirs[filepath.Join(homeDir, "go", "bin")] = true
		preferredDirs[filepath.Join(homeDir, "bin")] = true
	}
	preferredDirs["/opt/homebrew/bin"] = true

	pathDirs := filepath.SplitList(os.Getenv("PATH"))
	for _, passPreferredOnly := range []bool{true, false} {
		for _, dir := range pathDirs {
			dir = filepath.Clean(strings.TrimSpace(dir))
			if dir == "" || dir == "." {
				continue
			}
			if passPreferredOnly && !preferredDirs[dir] {
				continue
			}
			if homeDir != "" && !passPreferredOnly && !strings.HasPrefix(dir, homeDir) {
				continue
			}
			dst := filepath.Join(dir, helperName)
			if err := installHelperBinary(selfExePath, dst); err == nil {
				return dst, nil
			}
		}
	}

	return "", fmt.Errorf(
		"permission denied creating %s in %s; run once with sudo:\n  sudo ln -sf %s %s",
		helperName, filepath.Dir(selfExePath), selfExePath, primaryDst,
	)
}

func installHelperBinary(srcPath, dstPath string) error {
	if filepath.Clean(srcPath) == filepath.Clean(dstPath) {
		return nil
	}

	if runtime.GOOS == "windows" {
		_ = os.Remove(dstPath)
		if err := os.Link(srcPath, dstPath); err == nil {
			return nil
		}
		data, err := os.ReadFile(srcPath)
		if err != nil {
			return err
		}
		return os.WriteFile(dstPath, data, 0o755)
	}

	// On Unix, if dstPath is already a symlink resolving to srcPath, nothing to write.
	if info, err := os.Lstat(dstPath); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if resolved, evalErr := filepath.EvalSymlinks(dstPath); evalErr == nil && filepath.Clean(resolved) == filepath.Clean(srcPath) {
			return nil
		}
	}

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}

	tmpLink := filepath.Join(filepath.Dir(dstPath), fmt.Sprintf(".%s.tmp.%d", filepath.Base(dstPath), os.Getpid()))
	_ = os.Remove(tmpLink)
	if err := os.Symlink(srcPath, tmpLink); err != nil {
		return err
	}
	if err := os.Rename(tmpLink, dstPath); err != nil {
		_ = os.Remove(tmpLink)
		return err
	}
	return nil
}

// SetupGitConfig registers `git-remote-jynko` globally for the given host.
func SetupGitConfig(host string) error {
	return SetupGitConfigWithOptions(SetupGitOptions{Host: host})
}

// SetupGitConfigWithOptions configures Git (`--global` or `--local`) to route requests for
// the target host through `git-remote-jynko` and cleans up any stale static Bearer headers.
func SetupGitConfigWithOptions(opts SetupGitOptions) error {
	scheme, host, err := resolveTargetHost(opts.Host, opts.Local)
	if err != nil {
		return err
	}

	helperPath, err := EnsureRemoteHelperInstalled(opts.SelfExePath)
	if err != nil {
		return err
	}
	fmt.Printf("✓ Verified Git remote helper: %s\n", helperPath)

	originPrefix := fmt.Sprintf("%s://%s/", scheme, host)
	rewriteKey := fmt.Sprintf("url.%s%s.insteadOf", RemoteTransportPrefix, originPrefix)

	scopeFlag := "--global"
	scopeLabel := "global (~/.gitconfig)"
	if opts.Local {
		scopeFlag = "--local"
		scopeLabel = "repository (.git/config)"
	}

	// Clean up any expired static `Authorization: Bearer ...` headers from previous manual setup
	unsetStaleBearerHeaders(scopeFlag, originPrefix)
	if !opts.Local && isInsideGitRepo() {
		unsetStaleBearerHeaders("--local", originPrefix)
	}

	// Clean up legacy broken credential helper entries that lacked the `!` prefix
	if !opts.Local {
		legacyCredKey := fmt.Sprintf("credential.%s://%s.helper", scheme, host)
		_ = exec.Command("git", "config", "--global", "--unset-all", legacyCredKey, "^jynko credential-helper$").Run()
	}

	// Register `url.jynko::<scheme>://<host>/.insteadOf = <scheme>://<host>/`
	cmd := exec.Command("git", "config", scopeFlag, "--replace-all", rewriteKey, originPrefix)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("configure %s (%s): %s: %w", rewriteKey, scopeFlag, strings.TrimSpace(string(out)), err)
	}
	fmt.Printf("✓ Configured %s auto-refreshing IAP transport for %s\n", scopeLabel, originPrefix)

	return nil
}

func resolveTargetHost(rawHost string, local bool) (scheme string, host string, err error) {
	rawHost = strings.TrimSpace(rawHost)
	if rawHost == "" && local {
		out, gitErr := exec.Command("git", "config", "--local", "--get", "remote.origin.url").Output()
		if gitErr == nil {
			rawHost = strings.TrimSpace(string(out))
		}
	}
	if rawHost == "" {
		return "", "", errors.New("server host is required (pass --host=\"...\" or run inside a repository with remote 'origin')")
	}

	rawHost = strings.TrimPrefix(rawHost, RemoteTransportPrefix)
	scheme = "https"
	if strings.HasPrefix(rawHost, "http://") {
		scheme = "http"
	}

	if strings.Contains(rawHost, "://") {
		parsed, parseErr := url.Parse(rawHost)
		if parseErr != nil || parsed.Host == "" {
			return "", "", fmt.Errorf("invalid host or URL %q", rawHost)
		}
		if parsed.Scheme == "http" || parsed.Scheme == "https" {
			scheme = parsed.Scheme
		}
		return scheme, parsed.Host, nil
	}

	// Plain hostname (strip any accidental path suffix)
	if slashIdx := strings.IndexByte(rawHost, '/'); slashIdx != -1 {
		rawHost = rawHost[:slashIdx]
	}
	if rawHost == "" {
		return "", "", errors.New("server host cannot be empty")
	}
	if strings.HasPrefix(rawHost, "localhost:") || rawHost == "localhost" || strings.HasPrefix(rawHost, "127.0.0.1") {
		scheme = "http"
	}
	return scheme, rawHost, nil
}

func unsetStaleBearerHeaders(scopeFlag string, originPrefix string) {
	keys := []string{
		"http.extraHeader",
		fmt.Sprintf("http.%s.extraHeader", originPrefix),
		fmt.Sprintf("http.%s.extraHeader", strings.TrimRight(originPrefix, "/")),
	}
	for _, key := range keys {
		cmd := exec.Command("git", "config", scopeFlag, "--unset-all", key, "^[Aa]uthorization:[[:space:]]*[Bb]earer[[:space:]]+")
		if err := cmd.Run(); err == nil {
			fmt.Printf("✓ Removed expired static Bearer token from %s (%s)\n", key, scopeFlag)
		}
	}
}

func isInsideGitRepo() bool {
	out, err := exec.Command("git", "rev-parse", "--is-inside-work-tree").Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}
