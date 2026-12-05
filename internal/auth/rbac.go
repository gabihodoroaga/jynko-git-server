package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

// ErrForbidden is returned when an authenticated user lacks the required role on a repository.
var ErrForbidden = errors.New("forbidden: insufficient repository permissions")

// RoleRank maps a role string to its numeric privilege rank.
func RoleRank(role string) int {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case store.RoleAdmin:
		return 3
	case store.RoleWrite:
		return 2
	case store.RoleRead:
		return 1
	default:
		return 0
	}
}

// HasMinimumRole returns true if `actualRole` is at least as privileged as `requiredRole`.
func HasMinimumRole(actualRole, requiredRole string) bool {
	return RoleRank(actualRole) >= RoleRank(requiredRole) && RoleRank(requiredRole) > 0
}

// EffectiveRepoRole resolves the highest role held by `userEmail` on `repo`.
func EffectiveRepoRole(ctx context.Context, meta store.MetadataStore, repo *store.Repository, userEmail string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(userEmail))
	if email == "" || repo == nil {
		return "", nil
	}

	if strings.EqualFold(repo.OwnerEmail, email) || strings.EqualFold(repo.Owner, email) {
		return store.RoleAdmin, nil
	}

	var assignedRole string
	collab, err := meta.GetCollaborator(ctx, repo.ID, email)
	if err == nil && collab != nil {
		assignedRole = collab.Role
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}

	if repo.Visibility == store.VisibilityInternal && RoleRank(assignedRole) < RoleRank(store.RoleRead) {
		assignedRole = store.RoleRead
	}
	if repo.CloudBuildEnabled && repo.CloudBuildServiceAccount != "" &&
		strings.EqualFold(email, strings.TrimSpace(repo.CloudBuildServiceAccount)) &&
		RoleRank(assignedRole) < RoleRank(store.RoleRead) {
		assignedRole = store.RoleRead
	}
	return assignedRole, nil
}

// CheckRepoAccess verifies that `userEmail` holds at least `requiredRole` on `repoID`,
// returning the loaded Repository and the user's effective role.
func CheckRepoAccess(ctx context.Context, meta store.MetadataStore, repoID, userEmail, requiredRole string) (*store.Repository, string, error) {
	repo, err := meta.GetRepository(ctx, repoID)
	if err != nil {
		return nil, "", err
	}
	actualRole, err := EffectiveRepoRole(ctx, meta, repo, userEmail)
	if err != nil {
		return nil, "", err
	}
	if !HasMinimumRole(actualRole, requiredRole) {
		return nil, actualRole, fmt.Errorf("%w: user %q requires %q on %s", ErrForbidden, userEmail, requiredRole, repoID)
	}
	return repo, actualRole, nil
}
