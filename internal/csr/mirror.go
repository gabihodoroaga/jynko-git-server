package csr

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

// handleAfterFlush is registered on `SyncManager` and automatically runs a write-through mirror push
// to Cloud Source Repositories whenever a repository with `CSRWriteThroughMirror == true` is flushed.
func (s *Service) handleAfterFlush(ctx context.Context, repo *store.Repository, repoDir string) {
	if repo == nil || !repo.CSRWriteThroughMirror || repo.CSRProject == "" || repo.CSRRepoName == "" {
		return
	}
	_ = s.MirrorToCSR(ctx, repo, repoDir)
}

// MirrorToCSR pushes all branches and tags (`refs/heads/*` and `refs/tags/*`) from the hydrated
// `/tmp` bare repository to the linked Cloud Source Repository using the Cloud Run Service Account's OAuth2 token.
func (s *Service) MirrorToCSR(ctx context.Context, repo *store.Repository, repoDir string) error {
	if repo == nil || repo.CSRProject == "" || repo.CSRRepoName == "" {
		return fmt.Errorf("repository is not linked to a Cloud Source Repository")
	}
	if err := ValidateGCPProjectID(repo.CSRProject); err != nil {
		return err
	}
	if err := ValidateCSRRepoName(repo.CSRRepoName); err != nil {
		return err
	}

	token, err := s.tokenProvider(ctx)
	if err != nil {
		s.recordSyncStatus(ctx, repo, fmt.Sprintf("error: token: %v", err))
		return err
	}

	targetURL := s.urlResolver(repo.CSRProject, repo.CSRRepoName)
	var args []string
	if strings.TrimSpace(token) != "" {
		args = append(args, "-c", "http.extraHeader=Authorization: Bearer "+strings.TrimSpace(token))
	}
	args = append(args, "-C", repoDir, "push", "--prune", "--force", targetURL,
		"refs/heads/*:refs/heads/*",
		"refs/tags/*:refs/tags/*",
	)

	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := fmt.Sprintf("error: %v (%s)", err, strings.TrimSpace(stderr.String()))
		s.recordSyncStatus(ctx, repo, msg)
		return fmt.Errorf("git push to csr (%s): %s", targetURL, msg)
	}

	s.recordSyncStatus(ctx, repo, "success")
	return nil
}

// SyncRepoNow hydrates `repoID` in `/tmp` and triggers an immediate write-through push to CSR.
func (s *Service) SyncRepoNow(ctx context.Context, repoID string) (*store.Repository, error) {
	repoDir, repo, release, err := s.syncMgr.HydrateRepo(ctx, repoID)
	if err != nil {
		return nil, err
	}
	defer release()

	if err := s.MirrorToCSR(ctx, repo, repoDir); err != nil {
		return nil, err
	}
	return s.meta.GetRepository(ctx, repoID)
}

// ConfigureMirror updates the CSR project/repo linkage and toggles `CSRWriteThroughMirror` on or off.
// Passing `csrProject == ""` and `csrRepoName == ""` with `enabled == false` disconnects CSR after migration is complete.
func (s *Service) ConfigureMirror(ctx context.Context, repoID, csrProject, csrRepoName string, enabled bool) (*store.Repository, error) {
	csrProject = strings.TrimSpace(csrProject)
	csrRepoName = strings.TrimSpace(csrRepoName)
	if csrProject != "" || csrRepoName != "" || enabled {
		if err := ValidateGCPProjectID(csrProject); err != nil {
			return nil, err
		}
		if err := ValidateCSRRepoName(csrRepoName); err != nil {
			return nil, err
		}
	}

	repo, err := s.meta.MutateRepository(ctx, repoID, func(cur *store.Repository) error {
		cur.CSRProject = csrProject
		cur.CSRRepoName = csrRepoName
		cur.CSRWriteThroughMirror = enabled && csrProject != "" && csrRepoName != ""
		return nil
	})
	if err != nil {
		return nil, err
	}
	return repo, nil
}

func (s *Service) recordSyncStatus(ctx context.Context, repo *store.Repository, status string) {
	if repo == nil {
		return
	}
	now := time.Now().UTC()
	_, _ = s.meta.MutateRepository(ctx, repo.ID, func(cur *store.Repository) error {
		// Only record CSR sync status if the repository is still linked to CSR,
		// so disconnecting CSR concurrently is never overwritten.
		if cur.CSRProject == "" && cur.CSRRepoName == "" {
			return nil
		}
		cur.CSRLastSyncedAt = now
		cur.CSRLastSyncStatus = status
		return nil
	})
}
