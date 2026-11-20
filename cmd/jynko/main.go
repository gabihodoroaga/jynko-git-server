package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/desktopauth"
	"github.com/gabihodoroaga/jynko-git-server/internal/version"
)

func main() {
	ctx := context.Background()

	// When invoked by Git via `git-remote-jynko` symlink/binary (`jynko::https://...`),
	// immediately handle the Smart HTTP remote transport with dynamic token refresh.
	exeBase := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	if exeBase == "git-remote-jynko" {
		runGitRemoteHelper(ctx, os.Args[1:])
		return
	}

	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "login":
		runLogin(ctx, os.Args[2:], false)
	case "switch", "switch-user":
		runLogin(ctx, os.Args[2:], true)
	case "token":
		runToken(ctx)
	case "whoami", "status":
		runWhoami(ctx)
	case "logout":
		runLogout(ctx)
	case "credential-helper":
		runCredentialHelper(ctx, os.Args[2:])
	case "git-remote-jynko":
		runGitRemoteHelper(ctx, os.Args[2:])
	case "setup-git":
		runSetupGit(os.Args[2:])
	case "mcp":
		runMCP(ctx, os.Args[2:])
	case "version", "--version", "-v":
		ver := version.Current()
		fmt.Printf("jynko version %s (commit %s)\n", ver.Version, ver.Commit)
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown command %q\n\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`jynko - Developer CLI & Git Remote Auth Helper for jynko Git Server

Usage:
  jynko <command> [arguments]

Available Commands:
  login              Authenticate with Google via Desktop OAuth PKCE flow (--account optional)
  switch             Switch Google account via OAuth account chooser (--account optional)
  token              Print a valid Google OIDC ID token (auto-refreshes if needed)
  whoami / status    Show the currently authenticated user and token status
  logout             Revoke OAuth token and clear locally stored credentials
  setup-git          Configure auto-refreshing Git transport (--global or --local)
  mcp                Run non-expiring MCP stdio-to-IAP proxy for AI IDEs/agents
  git-remote-jynko   Git Smart HTTP remote helper (invoked automatically by Git)
  credential-helper  Git credential helper protocol handler
  version            Print CLI version

Examples:
  # 1. Login once in your browser
  jynko login

  # 2. Configure Git once globally (auto-refreshes tokens on every fetch/pull/push)
  jynko setup-git --host="jynko-git-server-prd-32362200361.europe-west3.run.app"

  # 3. Use standard Git commands forever — tokens never expire!
  git clone https://jynko-git-server-prd-32362200361.europe-west3.run.app/git/gabriel/test.git
  git pull
  git push

  # 4. Connect any MCP client (Antigravity, Claude Code, Cursor) via stdio bridge:
  #    {"mcpServers": {"jynko": {"command": "jynko", "args": ["mcp"]}}}
  jynko mcp`)
}

func runLogin(ctx context.Context, args []string, isSwitch bool) {
	cmdName := "login"
	if isSwitch {
		cmdName = "switch"
	}
	fs := flag.NewFlagSet(cmdName, flag.ExitOnError)
	clientID := fs.String("client-id", "", "Google Desktop OAuth Client ID (optional, defaults to build-time client ID)")
	clientSecret := fs.String("client-secret", "", "Google Desktop OAuth Client Secret (optional, defaults to build-time secret)")
	account := fs.String("account", "", "Suggested Google account email (login_hint)")
	port := fs.Int("port", desktopauth.DefaultPort, "Local callback port")
	_ = fs.Parse(args)

	id := strings.TrimSpace(*clientID)
	secret := strings.TrimSpace(*clientSecret)
	loginHint := strings.TrimSpace(*account)
	if loginHint == "" && fs.NArg() > 0 && strings.Contains(fs.Arg(0), "@") {
		loginHint = strings.TrimSpace(fs.Arg(0))
	}

	prevCreds, _ := desktopauth.LoadCredentials()
	if isSwitch && prevCreds != nil && prevCreds.Email != "" {
		fmt.Printf("Switching from %s...\n", prevCreds.Email)
	}

	if id == "" {
		id = os.Getenv("JYNKO_CLIENT_ID")
		if id == "" {
			id = os.Getenv("DESKTOP_CLIENT_ID")
		}
	}
	if secret == "" {
		secret = os.Getenv("JYNKO_CLIENT_SECRET")
		if secret == "" {
			secret = os.Getenv("DESKTOP_CLIENT_SECRET")
		}
	}

	// Fallback to existing saved credentials if already present
	if id == "" && prevCreds != nil && prevCreds.ClientID != "" {
		id = prevCreds.ClientID
		if secret == "" {
			secret = prevCreds.ClientSecret
		}
	}

	// Fallback to build-time injected default OAuth credentials (-ldflags)
	if id == "" {
		id = desktopauth.DefaultClientID
	}
	if secret == "" {
		secret = desktopauth.DefaultClientSecret
	}

	// Interactive prompt fallback for local/dev builds without -ldflags injection
	if id == "" {
		reader := bufio.NewReader(os.Stdin)
		fmt.Print("Enter Google Desktop OAuth Client ID: ")
		line, _ := reader.ReadString('\n')
		id = strings.TrimSpace(line)
		if id != "" && secret == "" {
			fmt.Print("Enter Google Desktop OAuth Client Secret (optional, press Enter to skip): ")
			secLine, _ := reader.ReadString('\n')
			secret = strings.TrimSpace(secLine)
		}
	}

	opts := desktopauth.LoginOptions{
		ClientID:     id,
		ClientSecret: secret,
		Port:         *port,
		LoginHint:    loginHint,
	}

	creds, err := desktopauth.Login(ctx, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s failed: %v\n", cmdName, err)
		os.Exit(1)
	}

	// If switching away from a previous different Google account, best-effort revoke the old refresh token
	// after the new credentials are safely persisted on disk.
	if prevCreds != nil && prevCreds.RefreshToken != "" &&
		!strings.EqualFold(prevCreds.Email, creds.Email) &&
		prevCreds.RefreshToken != creds.RefreshToken {
		_ = desktopauth.RevokeToken(ctx, "", prevCreds.RefreshToken, nil)
	}

	fmt.Printf("\n✓ Successfully authenticated as %s\n", creds.Email)
	fmt.Printf("✓ Credentials saved securely in ~/.config/jynko/auth.json\n")
	fmt.Printf("✓ Tokens will auto-refresh silently in the background.\n")
}

func runToken(ctx context.Context) {
	token, err := desktopauth.GetValidIDToken(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	// Print raw token to stdout with no extra newlines or prefixes for clean subshell piping
	fmt.Print(token)
}

func runWhoami(ctx context.Context) {
	if err := writeWhoami(ctx, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

func writeWhoami(ctx context.Context, out io.Writer) error {
	if !desktopauth.IsMetadataAuthForced() {
		creds, err := desktopauth.LoadCredentials()
		if err == nil && creds != nil {
			path, _ := desktopauth.CredentialsPath()
			now := time.Now()
			remaining := creds.ExpiresAt.Sub(now).Round(time.Second)

			displayClientID := creds.ClientID
			if displayClientID == "" {
				displayClientID = desktopauth.DefaultClientID
			}

			fmt.Fprintf(out, "Authenticated User : %s\n", creds.Email)
			fmt.Fprintf(out, "OAuth Client ID    : %s\n", displayClientID)
			if remaining > 0 {
				fmt.Fprintf(out, "ID Token Status    : Valid (expires in %s at %s)\n", remaining, creds.ExpiresAt.Local().Format("15:04:05"))
			} else {
				fmt.Fprintf(out, "ID Token Status    : Expired (will auto-refresh on next use)\n")
			}
			hasRefresh := "No"
			if creds.RefreshToken != "" {
				hasRefresh = "Yes (silent auto-refresh enabled)"
			}
			fmt.Fprintf(out, "Refresh Token      : %s\n", hasRefresh)
			fmt.Fprintf(out, "Config File        : %s\n", path)
			return nil
		}
		if err != nil && !errors.Is(err, desktopauth.ErrNotLoggedIn) {
			return err
		}
	}

	// Headless GCE/GKE Workload Identity Metadata Server path (either JYNKO_AUTH_MODE=metadata or no ~/.config/jynko/auth.json)
	token, err := desktopauth.GetValidIDToken(ctx)
	if err != nil {
		return err
	}
	claims, err := desktopauth.ParseIDTokenClaims(token)
	if err != nil {
		return fmt.Errorf("Error parsing metadata ID token: %w", err)
	}

	resolvedAudience := desktopauth.ResolveTargetAudience()
	if resolvedAudience == "" {
		resolvedAudience = claims.Audience
	}

	expiresAt := time.Unix(claims.ExpiresAt, 0)
	remaining := time.Until(expiresAt).Round(time.Second)

	fmt.Fprintf(out, "Authenticated User : %s\n", claims.Email)
	fmt.Fprintf(out, "OIDC Audience      : %s\n", resolvedAudience)
	fmt.Fprintf(out, "Auth Source        : GCE/GKE Metadata Server (Workload Identity)\n")
	if remaining > 0 {
		fmt.Fprintf(out, "ID Token Status    : Valid (expires in %s at %s)\n", remaining, expiresAt.Local().Format("15:04:05"))
	} else {
		fmt.Fprintf(out, "ID Token Status    : Expired (will auto-refresh on next use)\n")
	}
	return nil
}

func runLogout(ctx context.Context) {
	revoked, err := desktopauth.RevokeAndDeleteCredentials(ctx, "", nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error deleting credentials: %v\n", err)
		os.Exit(1)
	}
	if revoked {
		fmt.Println("✓ Logged out. Google OAuth token revoked and local credentials deleted.")
	} else {
		fmt.Println("✓ Logged out. Local credentials deleted.")
	}
}

func runCredentialHelper(ctx context.Context, args []string) {
	action := "get"
	if len(args) > 0 {
		action = args[0]
	}

	if err := desktopauth.HandleCredentialHelper(ctx, action, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "credential-helper error: %v\n", err)
		os.Exit(1)
	}
}

func runGitRemoteHelper(ctx context.Context, args []string) {
	if err := desktopauth.RunGitRemoteHelper(ctx, args); err != nil {
		fmt.Fprintf(os.Stderr, "git-remote-jynko: %v\n", err)
		os.Exit(1)
	}
}

func runSetupGit(args []string) {
	defaultHost := os.Getenv("JYNKO_HOST")
	fs := flag.NewFlagSet("setup-git", flag.ExitOnError)
	local := fs.Bool("local", false, "Configure only the current Git repository (.git/config) instead of ~/.gitconfig")
	host := fs.String("host", defaultHost, "jynko Git Server hostname (auto-detected from origin when --local is used)")
	_ = fs.Parse(args)

	targetHost := strings.TrimSpace(*host)
	if targetHost == "" && !*local {
		targetHost = desktopauth.DefaultServerHost
	}

	err := desktopauth.SetupGitConfigWithOptions(desktopauth.SetupGitOptions{
		Host:  targetHost,
		Local: *local,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error configuring Git: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("\nStandard 'git clone', 'git pull', and 'git push' now authenticate automatically with non-expiring token refresh.")
}

func runMCP(ctx context.Context, args []string) {
	defaultHost := os.Getenv("JYNKO_HOST")
	defaultURL := os.Getenv("JYNKO_MCP_URL")

	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	host := fs.String("host", defaultHost, "jynko Git Server hostname (defaults to production Cloud Run host)")
	endpointURL := fs.String("url", defaultURL, "Explicit MCP endpoint URL (overrides --host, e.g. http://localhost:8084/mcp)")
	_ = fs.Parse(args)

	resolvedURL, err := desktopauth.ResolveMCPURL(*endpointURL, *host)
	if err != nil {
		fmt.Fprintf(os.Stderr, "jynko mcp: %v\n", err)
		os.Exit(1)
	}

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	err = desktopauth.RunMCPStdioBridge(sigCtx, desktopauth.MCPBridgeOptions{
		EndpointURL: resolvedURL,
		In:          os.Stdin,
		Out:         os.Stdout,
		ErrOut:      os.Stderr,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "jynko mcp: %v\n", err)
		os.Exit(1)
	}
}
