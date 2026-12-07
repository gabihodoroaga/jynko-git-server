package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

var (
	// ErrNotFound is returned when a requested document or object does not exist.
	ErrNotFound = errors.New("not found")
	// ErrAlreadyExists is returned when creating an entity that already exists.
	ErrAlreadyExists = errors.New("already exists")
	// ErrLeaseLocked is returned when a repository write lease is currently held by another operation.
	ErrLeaseLocked = errors.New("repository write lease is currently locked")
	// ErrCASConflict is returned when a compare-and-swap ref or generation check fails.
	ErrCASConflict = errors.New("concurrent modification conflict")
	// ErrInvalidIdentifier is returned when an owner or repository name violates character or safety rules.
	ErrInvalidIdentifier = errors.New("invalid identifier")
)

const (
	VisibilityPrivate  = "private"
	VisibilityInternal = "internal"

	RoleAdmin = "admin"
	RoleWrite = "write"
	RoleRead  = "read"

	MergeStrategyMerge  = "merge"
	MergeStrategySquash = "squash"

	PRStatusOpen   = "open"
	PRStatusMerged = "merged"
	PRStatusClosed = "closed"

	ReviewApproved         = "APPROVED"
	ReviewChangesRequested = "CHANGES_REQUESTED"
	ReviewCommented        = "COMMENTED"

	BuildStatusQueued        = "QUEUED"
	BuildStatusWorking       = "WORKING"
	BuildStatusSuccess       = "SUCCESS"
	BuildStatusFailure       = "FAILURE"
	BuildStatusInternalError = "INTERNAL_ERROR"
	BuildStatusTimeout       = "TIMEOUT"
	BuildStatusCancelled     = "CANCELLED"
)

// Repository represents a repository metadata document in `repositories/{repoId}`.
type Repository struct {
	ID                     string    `firestore:"id" json:"id"`
	Owner                  string    `firestore:"owner" json:"owner"`
	OwnerEmail             string    `firestore:"ownerEmail" json:"ownerEmail"`
	Name                   string    `firestore:"name" json:"name"`
	Description            string    `firestore:"description" json:"description"`
	Visibility             string    `firestore:"visibility" json:"visibility"` // "private" | "internal"
	DefaultBranch          string               `firestore:"defaultBranch" json:"defaultBranch"`
	Generation             int64                `firestore:"generation" json:"generation"`
	Packs                  []string             `firestore:"packs" json:"packs"`
	RetiredPacks           map[string]time.Time `firestore:"retiredPacks,omitempty" json:"retiredPacks,omitempty"`
	AllowMergeCommit       bool                 `firestore:"allowMergeCommit" json:"allowMergeCommit"`
	AllowSquashMerge       bool      `firestore:"allowSquashMerge" json:"allowSquashMerge"`
	DefaultMergeStrategy   string    `firestore:"defaultMergeStrategy" json:"defaultMergeStrategy"` // "merge" | "squash"
	AutoDeleteSourceBranch bool      `firestore:"autoDeleteSourceBranch" json:"autoDeleteSourceBranch"`
	CSRProject             string    `firestore:"csrProject,omitempty" json:"csrProject,omitempty"`
	CSRRepoName            string    `firestore:"csrRepoName,omitempty" json:"csrRepoName,omitempty"`
	CSRWriteThroughMirror  bool      `firestore:"csrWriteThroughMirror" json:"csrWriteThroughMirror"`
	CSRLastSyncedAt           time.Time `firestore:"csrLastSyncedAt,omitempty" json:"csrLastSyncedAt,omitempty"`
	CSRLastSyncStatus         string    `firestore:"csrLastSyncStatus,omitempty" json:"csrLastSyncStatus,omitempty"`
	CloudBuildEnabled            bool      `firestore:"cloudBuildEnabled" json:"cloudBuildEnabled"`
	CloudBuildRegion             string    `firestore:"cloudBuildRegion,omitempty" json:"cloudBuildRegion,omitempty"`
	CloudBuildBranchRegex        string    `firestore:"cloudBuildBranchRegex,omitempty" json:"cloudBuildBranchRegex,omitempty"`
	CloudBuildExcludeBranchRegex string    `firestore:"cloudBuildExcludeBranchRegex,omitempty" json:"cloudBuildExcludeBranchRegex,omitempty"`
	CloudBuildTagRegex           string    `firestore:"cloudBuildTagRegex,omitempty" json:"cloudBuildTagRegex,omitempty"`
	CloudBuildIncludedPaths      []string  `firestore:"cloudBuildIncludedPaths,omitempty" json:"cloudBuildIncludedPaths,omitempty"`
	CloudBuildIgnoredPaths       []string  `firestore:"cloudBuildIgnoredPaths,omitempty" json:"cloudBuildIgnoredPaths,omitempty"`
	CloudBuildConfigPath         string    `firestore:"cloudBuildConfigPath,omitempty" json:"cloudBuildConfigPath,omitempty"`
	CloudBuildServiceAccount     string    `firestore:"cloudBuildServiceAccount,omitempty" json:"cloudBuildServiceAccount,omitempty"`
	CloudBuildLastTriggeredAt time.Time `firestore:"cloudBuildLastTriggeredAt,omitempty" json:"cloudBuildLastTriggeredAt,omitempty"`
	CloudBuildLastBuildID     string    `firestore:"cloudBuildLastBuildId,omitempty" json:"cloudBuildLastBuildId,omitempty"`
	CloudBuildLastStatus      string    `firestore:"cloudBuildLastStatus,omitempty" json:"cloudBuildLastStatus,omitempty"`
	LockHolder             string    `firestore:"lockHolder,omitempty" json:"lockHolder,omitempty"`
	LockExpiresAt          time.Time `firestore:"lockExpiresAt,omitempty" json:"lockExpiresAt,omitempty"`
	CreatedAt              time.Time `firestore:"createdAt" json:"createdAt"`
	UpdatedAt              time.Time `firestore:"updatedAt" json:"updatedAt"`
}

// Collaborator represents a per-repository role assignment in `repositories/{repoId}/collaborators/{email}`.
type Collaborator struct {
	Email   string    `firestore:"email" json:"email"`
	Role    string    `firestore:"role" json:"role"` // "admin" | "write" | "read"
	AddedAt time.Time `firestore:"addedAt" json:"addedAt"`
}

// Ref represents a single Git reference in `repositories/{repoId}/refs/{refKey}`.
type Ref struct {
	RefKey         string    `firestore:"refKey" json:"refKey"`
	RefName        string    `firestore:"refName" json:"refName"`
	SHA            string    `firestore:"sha" json:"sha"`
	UpdatedByEmail string    `firestore:"updatedByEmail" json:"updatedByEmail"`
	UpdatedAt      time.Time `firestore:"updatedAt" json:"updatedAt"`
}

// RefUpdate describes an atomic ref update applied during `FlushRepo`.
type RefUpdate struct {
	RefName        string
	OldSHA         string // Optional CAS check: if non-empty, verified before update
	NewSHA         string // Empty or all-zeros means delete the ref
	UpdatedByEmail string
}

// BranchProtection represents a protected branch rule in `repositories/{repoId}/branch_protections/{id}`.
type BranchProtection struct {
	ID                  string `firestore:"id" json:"id"`
	Pattern             string `firestore:"pattern" json:"pattern"` // e.g. "main" or "release/*"
	BlockDirectPush     bool   `firestore:"blockDirectPush" json:"blockDirectPush"`
	BlockForcePush      bool   `firestore:"blockForcePush" json:"blockForcePush"`
	BlockDeletion       bool   `firestore:"blockDeletion" json:"blockDeletion"`
	RequiredApprovals   int    `firestore:"requiredApprovals" json:"requiredApprovals"`
	RequireCodeOwners   bool   `firestore:"requireCodeOwners" json:"requireCodeOwners"`
	DismissStaleReviews bool   `firestore:"dismissStaleReviews" json:"dismissStaleReviews"`
	RequirePassingBuild bool   `firestore:"requirePassingBuild" json:"requirePassingBuild"`
}

// BuildRun represents a tracked Cloud Build execution in `repositories/{repoId}/builds/{id}`.
type BuildRun struct {
	ID          string    `firestore:"id" json:"id"`
	RepoID      string    `firestore:"repoId" json:"repoId"`
	CommitSHA   string    `firestore:"commitSha" json:"commitSha"`
	Branch      string    `firestore:"branch" json:"branch"`
	PusherEmail string    `firestore:"pusherEmail" json:"pusherEmail"`
	Region      string    `firestore:"region" json:"region"`
	Status      string    `firestore:"status" json:"status"`
	LogURL      string    `firestore:"logUrl,omitempty" json:"logUrl,omitempty"`
	CreatedAt   time.Time `firestore:"createdAt" json:"createdAt"`
	UpdatedAt   time.Time `firestore:"updatedAt" json:"updatedAt"`
	FinishedAt  time.Time `firestore:"finishedAt,omitempty" json:"finishedAt,omitempty"`
}

// HooksConfig represents built-in and synchronous HTTP pre-receive hook settings for a repository.
type HooksConfig struct {
	CommitMsgRegex       string `firestore:"commitMsgRegex" json:"commitMsgRegex"`
	MaxFileSizeBytes     int64  `firestore:"maxFileSizeBytes" json:"maxFileSizeBytes"`
	BranchNameRegex      string `firestore:"branchNameRegex" json:"branchNameRegex"`
	EnableSecretScan     bool   `firestore:"enableSecretScan" json:"enableSecretScan"`
	SyncPreReceiveURL    string `firestore:"syncPreReceiveUrl" json:"syncPreReceiveUrl"`
	SyncPreReceiveSecret string `firestore:"syncPreReceiveSecret" json:"syncPreReceiveSecret"`
}

// Webhook represents an asynchronous outbound webhook subscription in `repositories/{repoId}/webhooks/{id}`.
type Webhook struct {
	ID             string    `firestore:"id" json:"id"`
	TargetURL      string    `firestore:"targetUrl" json:"targetUrl"`
	Secret         string    `firestore:"secret" json:"secret"`
	Events         []string  `firestore:"events" json:"events"`
	Active         bool      `firestore:"active" json:"active"`
	LastDeliveryAt time.Time `firestore:"lastDeliveryAt,omitempty" json:"lastDeliveryAt,omitempty"`
	LastStatusCode int       `firestore:"lastStatusCode,omitempty" json:"lastStatusCode,omitempty"`
}

// PullRequest represents a pull request in `repositories/{repoId}/pull_requests/{number}`.
type PullRequest struct {
	Number                  int       `firestore:"number" json:"number"`
	Title                   string    `firestore:"title" json:"title"`
	Description             string    `firestore:"description" json:"description"`
	AuthorEmail             string    `firestore:"authorEmail" json:"authorEmail"`
	// GITS-32: display attribution. AuthorName is the display name of the person the PR is attributed to
	// (OnBehalfOfEmail when set, otherwise AuthorEmail). OnBehalfOfEmail is set when a trusted agent account
	// (AuthorEmail) opened the PR for a person; RBAC and self-approval still use AuthorEmail.
	AuthorName              string    `firestore:"authorName,omitempty" json:"authorName,omitempty"`
	OnBehalfOfEmail         string    `firestore:"onBehalfOfEmail,omitempty" json:"onBehalfOfEmail,omitempty"`
	SourceBranch            string    `firestore:"sourceBranch" json:"sourceBranch"` // e.g. "refs/heads/feat-x"
	TargetBranch            string    `firestore:"targetBranch" json:"targetBranch"` // e.g. "refs/heads/main"
	HeadSHA                 string    `firestore:"headSha" json:"headSha"`
	BaseSHA                 string    `firestore:"baseSha" json:"baseSha"`
	Status                  string    `firestore:"status" json:"status"` // "open" | "merged" | "closed"
	HasConflicts            bool      `firestore:"hasConflicts" json:"hasConflicts"`
	ApprovalCount           int       `firestore:"approvalCount" json:"approvalCount"`
	RequiredCodeOwnerGroups []string  `firestore:"requiredCodeOwnerGroups" json:"requiredCodeOwnerGroups"`
	MergedByEmail           string    `firestore:"mergedByEmail,omitempty" json:"mergedByEmail,omitempty"`
	MergedByName            string    `firestore:"mergedByName,omitempty" json:"mergedByName,omitempty"`
	MergedOnBehalfOfEmail   string    `firestore:"mergedOnBehalfOfEmail,omitempty" json:"mergedOnBehalfOfEmail,omitempty"`
	MergeCommitSHA          string    `firestore:"mergeCommitSha,omitempty" json:"mergeCommitSha,omitempty"`
	CreatedAt               time.Time `firestore:"createdAt" json:"createdAt"`
	UpdatedAt               time.Time `firestore:"updatedAt" json:"updatedAt"`
}

// PRReview represents a reviewer's state on a pull request in `.../pull_requests/{number}/reviews/{email}`.
type PRReview struct {
	ReviewerEmail string    `firestore:"reviewerEmail" json:"reviewerEmail"`
	// GITS-32: display attribution (see PullRequest.AuthorName / OnBehalfOfEmail).
	ReviewerName    string `firestore:"reviewerName,omitempty" json:"reviewerName,omitempty"`
	OnBehalfOfEmail string `firestore:"onBehalfOfEmail,omitempty" json:"onBehalfOfEmail,omitempty"`
	State         string    `firestore:"state" json:"state"` // "APPROVED" | "CHANGES_REQUESTED" | "COMMENTED"
	CommitSHA     string    `firestore:"commitSha" json:"commitSha"`
	Body          string    `firestore:"body" json:"body"`
	UpdatedAt     time.Time `firestore:"updatedAt" json:"updatedAt"`
}

// PRComment represents a general or inline diff comment in `.../pull_requests/{number}/comments/{id}`.
type PRComment struct {
	ID          string    `firestore:"id" json:"id"`
	AuthorEmail string    `firestore:"authorEmail" json:"authorEmail"`
	// GITS-32: display attribution (see PullRequest.AuthorName / OnBehalfOfEmail).
	AuthorName      string `firestore:"authorName,omitempty" json:"authorName,omitempty"`
	OnBehalfOfEmail string `firestore:"onBehalfOfEmail,omitempty" json:"onBehalfOfEmail,omitempty"`
	Body        string    `firestore:"body" json:"body"`
	CommitSHA   string    `firestore:"commitSha,omitempty" json:"commitSha,omitempty"`
	FilePath    string    `firestore:"filePath,omitempty" json:"filePath,omitempty"`
	Line        int       `firestore:"line,omitempty" json:"line,omitempty"`
	Side        string    `firestore:"side,omitempty" json:"side,omitempty"` // "LEFT" | "RIGHT"
	CreatedAt   time.Time `firestore:"createdAt" json:"createdAt"`
}

// UserProfile holds a user's display name (GITS-32) in the root `users/{email}` collection.
// Identity providers (IAP) only assert an email, so the name is set by the user or learned from a trusted agent.
type UserProfile struct {
	Email     string    `firestore:"email" json:"email"`
	Name      string    `firestore:"name" json:"name"`
	UpdatedAt time.Time `firestore:"updatedAt" json:"updatedAt"`
}

// ValidateIdentifier checks that an owner or repository name matches `^[a-zA-Z0-9._-]+$`
// (length 1..128) and rejects `.`, `..`, leading `-`, and `__` (which is reserved as the RepoID separator).
func ValidateIdentifier(kind, raw string) error {
	val := strings.TrimSpace(raw)
	if len(val) == 0 || len(val) > 128 {
		return fmt.Errorf("%w: %s must be between 1 and 128 characters", ErrInvalidIdentifier, kind)
	}
	if val == "." || val == ".." {
		return fmt.Errorf("%w: %s cannot be '.' or '..'", ErrInvalidIdentifier, kind)
	}
	if strings.HasPrefix(val, "-") {
		return fmt.Errorf("%w: %s cannot start with '-'", ErrInvalidIdentifier, kind)
	}
	if strings.Contains(val, "__") {
		return fmt.Errorf("%w: %s cannot contain '__'", ErrInvalidIdentifier, kind)
	}
	for i := 0; i < len(val); i++ {
		c := val[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '.' && c != '_' && c != '-' {
			return fmt.Errorf("%w: %s may only contain letters, digits, '.', '_', or '-'", ErrInvalidIdentifier, kind)
		}
	}
	return nil
}

// ValidateOwnerAndRepo validates both the owner and repository name.
func ValidateOwnerAndRepo(owner, repo string) error {
	if err := ValidateIdentifier("owner", owner); err != nil {
		return err
	}
	if err := ValidateIdentifier("repository name", repo); err != nil {
		return err
	}
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(repo)), ".git") {
		return fmt.Errorf("%w: repository name cannot end with '.git'", ErrInvalidIdentifier)
	}
	return nil
}

// RepoID returns the canonical Firestore document ID for an owner and repository name.
func RepoID(owner, repo string) string {
	cleanOwner := strings.TrimSpace(owner)
	cleanRepo := strings.TrimSuffix(strings.TrimSpace(repo), ".git")
	return fmt.Sprintf("%s__%s", cleanOwner, cleanRepo)
}

// EncodeRefKey converts a Git reference name like "refs/heads/main" into a Firestore-safe document ID "refs__heads__main".
func EncodeRefKey(refName string) string {
	return strings.ReplaceAll(strings.TrimSpace(refName), "/", "__")
}

// NormalizeBranchRef ensures a branch name starts with "refs/heads/".
func NormalizeBranchRef(branch string) string {
	b := strings.TrimSpace(branch)
	if b == "" {
		return "refs/heads/main"
	}
	if strings.HasPrefix(b, "refs/") {
		return b
	}
	return "refs/heads/" + b
}

// ShortBranchName strips "refs/heads/" or "refs/tags/" from a full ref name.
func ShortBranchName(refName string) string {
	s := strings.TrimPrefix(refName, "refs/heads/")
	return strings.TrimPrefix(s, "refs/tags/")
}

// MetadataStore defines all persistence operations backed by Cloud Firestore (or MemoryStore in tests/dev).
type MetadataStore interface {
	// Repositories
	CreateRepository(ctx context.Context, repo *Repository) error
	GetRepository(ctx context.Context, repoID string) (*Repository, error)
	UpdateRepository(ctx context.Context, repo *Repository) error
	MutateRepository(ctx context.Context, repoID string, mutateFn func(repo *Repository) error) (*Repository, error)
	ListRepositories(ctx context.Context, userEmail string) ([]*Repository, error)

	// Distributed Write Lease & Atomic Ref/Pack Flush
	AcquireWriteLease(ctx context.Context, repoID, holder string, ttl time.Duration) (int64, error)
	RenewWriteLease(ctx context.Context, repoID, holder string, ttl time.Duration) error
	ReleaseWriteLease(ctx context.Context, repoID, holder string) error
	CommitRepoFlush(ctx context.Context, repoID, holder string, expectedGen int64, packs []string, refs map[string]string, defaultBranch, updatedByEmail string) (*Repository, error)
	PruneRetiredPacks(ctx context.Context, repoID string, packBases []string) error

	// References
	GetRefs(ctx context.Context, repoID string) (map[string]string, error)
	GetRef(ctx context.Context, repoID, refName string) (*Ref, error)

	// Collaborators & RBAC
	SetCollaborator(ctx context.Context, repoID string, collab *Collaborator) error
	RemoveCollaborator(ctx context.Context, repoID, email string) error
	GetCollaborator(ctx context.Context, repoID, email string) (*Collaborator, error)
	ListCollaborators(ctx context.Context, repoID string) ([]*Collaborator, error)

	// Branch Protections
	UpsertBranchProtection(ctx context.Context, repoID string, bp *BranchProtection) error
	DeleteBranchProtection(ctx context.Context, repoID, protectionID string) error
	ListBranchProtections(ctx context.Context, repoID string) ([]*BranchProtection, error)

	// Hooks Config & Webhooks
	GetHooksConfig(ctx context.Context, repoID string) (*HooksConfig, error)
	SaveHooksConfig(ctx context.Context, repoID string, cfg *HooksConfig) error
	CreateWebhook(ctx context.Context, repoID string, hook *Webhook) error
	DeleteWebhook(ctx context.Context, repoID, webhookID string) error
	ListWebhooks(ctx context.Context, repoID string) ([]*Webhook, error)
	UpdateWebhookDelivery(ctx context.Context, repoID, webhookID string, statusCode int, deliveredAt time.Time) error

	// Cloud Build Runs
	UpsertBuildRun(ctx context.Context, repoID string, run *BuildRun) error
	GetBuildRun(ctx context.Context, repoID, buildID string) (*BuildRun, error)
	ListBuildRuns(ctx context.Context, repoID, branch, commitSHA string, limit int) ([]*BuildRun, error)

	// Pull Requests, Reviews & Comments
	CreatePullRequest(ctx context.Context, repoID string, pr *PullRequest) (*PullRequest, error)
	GetPullRequest(ctx context.Context, repoID string, number int) (*PullRequest, error)
	UpdatePullRequest(ctx context.Context, repoID string, pr *PullRequest) error
	ListPullRequests(ctx context.Context, repoID, status string) ([]*PullRequest, error)
	UpsertPRReview(ctx context.Context, repoID string, number int, review *PRReview) error
	ListPRReviews(ctx context.Context, repoID string, number int) ([]*PRReview, error)
	AddPRComment(ctx context.Context, repoID string, number int, comment *PRComment) error
	ListPRComments(ctx context.Context, repoID string, number int) ([]*PRComment, error)

	// User profiles (GITS-32). GetUserProfile returns ErrNotFound when no profile exists.
	GetUserProfile(ctx context.Context, email string) (*UserProfile, error)
	SetUserProfile(ctx context.Context, profile *UserProfile) error
}

// ObjectStorage abstracts streaming reads, writes, and deletions of immutable Git packfiles on Google Cloud Storage.
type ObjectStorage interface {
	UploadObject(ctx context.Context, objectKey string, r io.Reader) error
	DownloadObject(ctx context.Context, objectKey string) (io.ReadCloser, error)
	DeleteObject(ctx context.Context, objectKey string) error
}
