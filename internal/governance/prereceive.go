package governance

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/gitserver"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

type secretRule struct {
	Name  string
	Regex *regexp.Regexp
}

var builtInSecretRules = []secretRule{
	{
		Name:  "PEM Private Key",
		Regex: regexp.MustCompile(`-----BEGIN (?:RSA |DSA |EC |OPENSSH )?PRIVATE KEY-----`),
	},
	{
		Name:  "GCP Service Account Private Key",
		Regex: regexp.MustCompile(`"type"\s*:\s*"service_account"`),
	},
	{
		Name:  "AWS Access Key ID",
		Regex: regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	},
	{
		Name:  "GitHub Personal Access Token",
		Regex: regexp.MustCompile(`\bghp_[0-9a-zA-Z]{36}\b`),
	},
}

// SyncPreReceivePayload is the JSON body sent to an external synchronous HTTP pre-receive endpoint.
type SyncPreReceivePayload struct {
	RepoID      string                 `json:"repoId"`
	PusherEmail string                 `json:"pusherEmail"`
	Updates     []store.RefUpdate      `json:"updates"`
	Commits     []gitserver.CommitInfo `json:"commits"`
}

// SyncPreReceiveResponse is the JSON response expected from an external synchronous HTTP pre-receive endpoint.
type SyncPreReceiveResponse struct {
	Allowed bool   `json:"allowed"`
	Message string `json:"message"`
}

// Engine enforces Protected Branches, Built-in Policy Hooks, Synchronous HTTP Pre-Receive Hooks,
// `CODEOWNERS`, and Asynchronous HMAC-SHA256 Webhooks.
type Engine struct {
	meta       store.MetadataStore
	httpClient *http.Client
}

// NewEngine creates a new Governance Engine. When `httpClient` is nil, an SSRF-safe HTTP client is used.
func NewEngine(meta store.MetadataStore, httpClient *http.Client) *Engine {
	if httpClient == nil {
		httpClient = NewSafeWebhookHTTPClient(10 * time.Second)
	} else if httpClient.CheckRedirect == nil {
		cp := *httpClient
		cp.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		}
		httpClient = &cp
	}
	return &Engine{
		meta:       meta,
		httpClient: httpClient,
	}
}

// RunPreReceive executes the ordered pre-receive validation pipeline during `git push`:
// 1. Protected Branch checks (deletion, direct push, force-push).
// 2. Built-in Policy Code Hooks (branch regex, commit message regex, max file size, secret scanning).
// 3. Synchronous HTTP Pre-Receive callout (signed with HMAC-SHA256).
func (e *Engine) RunPreReceive(ctx context.Context, repoID, repoDir, pusherEmail string, updates []store.RefUpdate) error {
	protections, err := e.meta.ListBranchProtections(ctx, repoID)
	if err != nil {
		return fmt.Errorf("load branch protections: %w", err)
	}

	hooksCfg, err := e.meta.GetHooksConfig(ctx, repoID)
	if err != nil {
		return fmt.Errorf("load hooks config: %w", err)
	}

	var branchRegex *regexp.Regexp
	if strings.TrimSpace(hooksCfg.BranchNameRegex) != "" {
		branchRegex, err = regexp.Compile(hooksCfg.BranchNameRegex)
		if err != nil {
			return fmt.Errorf("invalid repository branchNameRegex %q: %w", hooksCfg.BranchNameRegex, err)
		}
	}

	var commitRegex *regexp.Regexp
	if strings.TrimSpace(hooksCfg.CommitMsgRegex) != "" {
		commitRegex, err = regexp.Compile(hooksCfg.CommitMsgRegex)
		if err != nil {
			return fmt.Errorf("invalid repository commitMsgRegex %q: %w", hooksCfg.CommitMsgRegex, err)
		}
	}

	var (
		allNewCommits   []gitserver.CommitInfo
		existingRefs    map[string]string
		loadedRefs      bool
	)

	excludeHeadsExcept := func(targetRef string) []string {
		if !loadedRefs {
			existingRefs, _ = gitserver.ShowRefs(ctx, repoDir)
			loadedRefs = true
		}
		if len(existingRefs) == 0 {
			return nil
		}
		var out []string
		for refName, sha := range existingRefs {
			if refName == targetRef || !strings.HasPrefix(refName, "refs/heads/") || gitserver.IsZeroSHA(sha) {
				continue
			}
			out = append(out, sha)
		}
		sort.Strings(out)
		return out
	}

	for _, u := range updates {
		// Stage 1: Protected Branch Enforcement
		if err := EvaluatePushProtection(ctx, repoDir, protections, u); err != nil {
			return err
		}

		if gitserver.IsZeroSHA(u.NewSHA) {
			continue
		}

		// Stage 2A: Branch Naming Regex
		if branchRegex != nil && strings.HasPrefix(u.RefName, "refs/heads/") {
			shortBranch := store.ShortBranchName(u.RefName)
			if !branchRegex.MatchString(shortBranch) {
				return fmt.Errorf("[REJECTED] Branch name %q does not match required pattern %q", shortBranch, hooksCfg.BranchNameRegex)
			}
		}

		var excludeSHAs []string
		if gitserver.IsZeroSHA(u.OldSHA) {
			excludeSHAs = excludeHeadsExcept(u.RefName)
		}

		commits, err := gitserver.ListPushedCommits(ctx, repoDir, u.OldSHA, u.NewSHA, excludeSHAs)
		if err != nil {
			return fmt.Errorf("inspect pushed commits: %w", err)
		}
		allNewCommits = append(allNewCommits, commits...)

		// Stage 2B: Commit Message Regex
		if commitRegex != nil {
			for _, c := range commits {
				if !commitRegex.MatchString(c.Subject) {
					return fmt.Errorf("[REJECTED] Commit %s subject %q does not match required pattern %q", c.ShortSHA, c.Subject, hooksCfg.CommitMsgRegex)
				}
			}
		}

		// Stage 2C: Max File Size Limit
		if hooksCfg.MaxFileSizeBytes > 0 {
			blobs, err := gitserver.ListNewBlobsWithSizes(ctx, repoDir, u.OldSHA, u.NewSHA)
			if err != nil {
				return fmt.Errorf("inspect blob sizes: %w", err)
			}
			for _, blob := range blobs {
				if blob.Size > hooksCfg.MaxFileSizeBytes {
					return fmt.Errorf("[REJECTED] File %q (%d bytes) exceeds maximum allowed blob size (%d bytes)", blob.Path, blob.Size, hooksCfg.MaxFileSizeBytes)
				}
			}
		}

		// Stage 2D: Secret Scanning across every pushed commit
		if hooksCfg.EnableSecretScan {
			if err := scanPushedCommitsForSecrets(ctx, repoDir, u.OldSHA, u.NewSHA, excludeSHAs); err != nil {
				return err
			}
		}
	}

	// Stage 3: Synchronous HTTP Pre-Receive Hook Callout
	if strings.TrimSpace(hooksCfg.SyncPreReceiveURL) != "" {
		if err := e.callSyncPreReceiveHook(ctx, hooksCfg, repoID, pusherEmail, updates, allNewCommits); err != nil {
			return err
		}
	}

	return nil
}

func scanPushedCommitsForSecrets(ctx context.Context, repoDir, oldSHA, newSHA string, excludeSHAs []string) error {
	err := gitserver.ScanPushedCommitsPatch(ctx, repoDir, oldSHA, newSHA, excludeSHAs, func(commitSHA, filePath, addedContent string) error {
		for _, rule := range builtInSecretRules {
			if rule.Regex.MatchString(addedContent) {
				shortSHA := commitSHA
				if len(shortSHA) > 7 {
					shortSHA = shortSHA[:7]
				}
				if shortSHA != "" {
					return fmt.Errorf("[REJECTED] Secret scan detected %s in %q (commit %s)", rule.Name, filePath, shortSHA)
				}
				return fmt.Errorf("[REJECTED] Secret scan detected %s in %q", rule.Name, filePath)
			}
		}
		return nil
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "[REJECTED]") {
			return err
		}
		return fmt.Errorf("scan pushed commits for secrets: %w", err)
	}
	return nil
}

func (e *Engine) callSyncPreReceiveHook(ctx context.Context, cfg *store.HooksConfig, repoID, pusherEmail string, updates []store.RefUpdate, commits []gitserver.CommitInfo) error {
	validatedURL, err := ValidateOutboundHookURL(cfg.SyncPreReceiveURL)
	if err != nil {
		return fmt.Errorf("[REJECTED] Invalid syncPreReceiveUrl: %w", err)
	}

	payload := SyncPreReceivePayload{
		RepoID:      repoID,
		PusherEmail: pusherEmail,
		Updates:     updates,
		Commits:     commits,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, validatedURL.String(), bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("invalid syncPreReceiveUrl: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitServer-Event", "pre_receive")
	if cfg.SyncPreReceiveSecret != "" {
		req.Header.Set("X-GitServer-Signature-256", ComputeHMACSignature(cfg.SyncPreReceiveSecret, bodyBytes))
	}

	resp, err := e.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("[REJECTED] Synchronous pre-receive hook request failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxHookResponseBytes+1))
	if readErr != nil {
		return fmt.Errorf("[REJECTED] Failed to read pre-receive hook response: %v", readErr)
	}
	if len(respBody) > MaxHookResponseBytes {
		return fmt.Errorf("[REJECTED] External pre-receive hook response exceeded maximum allowed size (%d bytes)", MaxHookResponseBytes)
	}

	var parsed SyncPreReceiveResponse
	jsonErr := json.Unmarshal(respBody, &parsed)

	if resp.StatusCode != http.StatusOK || jsonErr != nil || !parsed.Allowed {
		msg := sanitizeHookMessage(parsed.Message)
		if msg == "" {
			msg = sanitizeHookMessage(string(respBody))
		}
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return fmt.Errorf("[REJECTED] External pre-receive hook rejected push: %s", msg)
	}
	return nil
}

// ComputeHMACSignature returns `sha256=<hex>` for a secret and payload body.
func ComputeHMACSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}
