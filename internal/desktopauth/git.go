package desktopauth

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// HandleCredentialHelper implements the standard Git credential helper protocol.
func HandleCredentialHelper(ctx context.Context, action string, in io.Reader, out io.Writer) error {
	switch action {
	case "get":
		// Read Git request key-value pairs from stdin until blank line or EOF
		scanner := bufio.NewScanner(in)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				break
			}
		}

		token, err := GetValidIDToken(ctx)
		if err != nil {
			return fmt.Errorf("retrieve id token: %w", err)
		}

		// Emit both bearer token format (Git 2.40+) and fallback basic auth format
		_, _ = fmt.Fprintf(out, "authtype=bearer\ncredential=%s\nusername=oauth2\npassword=%s\n", token, token)
		return nil

	case "store", "erase":
		// No-op: token lifecycle is managed by jynko CLI
		return nil

	default:
		return fmt.Errorf("unrecognized credential helper action: %q (expected 'get', 'store', or 'erase')", action)
	}
}

// SetupGitConfig registers the jynko credential helper and aliases in Git global config.
func SetupGitConfig(host string) error {
	host = strings.TrimSpace(host)
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	host = strings.TrimRight(host, "/")

	if host != "" {
		helperKey := fmt.Sprintf("credential.https://%s.helper", host)
		cmd := exec.Command("git", "config", "--global", helperKey, "jynko credential-helper")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("set git credential helper: %s: %w", string(out), err)
		}
		fmt.Printf("✓ Configured Git credential helper for https://%s\n", host)
	}

	// Also install the universal jclone alias that pre-emptively passes the Bearer header
	aliasCmd := exec.Command("git", "config", "--global", "alias.jclone", "!f() { git -c http.extraHeader=\"Authorization: Bearer $(jynko token)\" clone \"$@\"; }; f")
	if out, err := aliasCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("set git alias.jclone: %s: %w", string(out), err)
	}
	fmt.Printf("✓ Configured Git alias 'git jclone' for instant IAP-authenticated cloning\n")

	return nil
}
