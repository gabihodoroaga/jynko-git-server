package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type memorySnapshot struct {
	Repos             map[string]*Repository               `json:"repos"`
	Refs              map[string]map[string]*Ref           `json:"refs"`
	Collaborators     map[string]map[string]*Collaborator  `json:"collaborators"`
	BranchProtections map[string]map[string]*BranchProtection `json:"branchProtections"`
	HooksConfigs      map[string]*HooksConfig              `json:"hooksConfigs"`
	Webhooks          map[string]map[string]*Webhook       `json:"webhooks"`
	PullRequests      map[string]map[int]*PullRequest      `json:"pullRequests"`
	PRReviews         map[string]map[int]map[string]*PRReview `json:"prReviews"`
	PRComments        map[string]map[int][]*PRComment         `json:"prComments"`
	BuildRuns         map[string]map[string]*BuildRun         `json:"buildRuns,omitempty"`
	UserProfiles      map[string]*UserProfile                 `json:"userProfiles,omitempty"`
}

// MemoryStore is a concurrency-safe, in-memory implementation of MetadataStore for testing and local dev,
// with optional automatic JSON file persistence across restarts.
type MemoryStore struct {
	mu                sync.RWMutex
	filePath          string
	repos             map[string]*Repository
	refs              map[string]map[string]*Ref              // repoID -> refName -> Ref
	collaborators     map[string]map[string]*Collaborator     // repoID -> email -> Collaborator
	branchProtections map[string]map[string]*BranchProtection // repoID -> id -> BranchProtection
	hooksConfigs      map[string]*HooksConfig                 // repoID -> HooksConfig
	webhooks          map[string]map[string]*Webhook          // repoID -> id -> Webhook
	pullRequests      map[string]map[int]*PullRequest         // repoID -> number -> PullRequest
	prReviews         map[string]map[int]map[string]*PRReview // repoID -> number -> email -> PRReview
	prComments        map[string]map[int][]*PRComment         // repoID -> number -> []PRComment
	buildRuns         map[string]map[string]*BuildRun         // repoID -> buildID -> BuildRun
	userProfiles      map[string]*UserProfile                 // email -> UserProfile
}

// NewMemoryStore creates an initialized in-memory MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		repos:             make(map[string]*Repository),
		refs:              make(map[string]map[string]*Ref),
		collaborators:     make(map[string]map[string]*Collaborator),
		branchProtections: make(map[string]map[string]*BranchProtection),
		hooksConfigs:      make(map[string]*HooksConfig),
		webhooks:          make(map[string]map[string]*Webhook),
		pullRequests:      make(map[string]map[int]*PullRequest),
		prReviews:         make(map[string]map[int]map[string]*PRReview),
		prComments:        make(map[string]map[int][]*PRComment),
		buildRuns:         make(map[string]map[string]*BuildRun),
		userProfiles:      make(map[string]*UserProfile),
	}
}

// NewFileBackedMemoryStore creates a MemoryStore that loads its initial state from `filePath` (if it exists)
// and atomically saves all mutations back to `filePath` so local development survives server restarts.
func NewFileBackedMemoryStore(filePath string) (*MemoryStore, error) {
	m := NewMemoryStore()
	m.filePath = strings.TrimSpace(filePath)
	if m.filePath == "" {
		return m, nil
	}
	if err := os.MkdirAll(filepath.Dir(m.filePath), 0o755); err != nil {
		return nil, fmt.Errorf("create metadata store dir: %w", err)
	}
	raw, err := os.ReadFile(m.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return m, nil
		}
		return nil, fmt.Errorf("read metadata snapshot %s: %w", m.filePath, err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return m, nil
	}
	var snap memorySnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, fmt.Errorf("parse metadata snapshot %s: %w", m.filePath, err)
	}
	if snap.Repos != nil {
		m.repos = snap.Repos
	}
	if snap.Refs != nil {
		m.refs = snap.Refs
	}
	if snap.Collaborators != nil {
		m.collaborators = snap.Collaborators
	}
	if snap.BranchProtections != nil {
		m.branchProtections = snap.BranchProtections
	}
	if snap.HooksConfigs != nil {
		m.hooksConfigs = snap.HooksConfigs
	}
	if snap.Webhooks != nil {
		m.webhooks = snap.Webhooks
	}
	if snap.PullRequests != nil {
		m.pullRequests = snap.PullRequests
	}
	if snap.PRReviews != nil {
		m.prReviews = snap.PRReviews
	}
	if snap.PRComments != nil {
		m.prComments = snap.PRComments
	}
	if snap.UserProfiles != nil {
		m.userProfiles = snap.UserProfiles
	}
	return m, nil
}

func (m *MemoryStore) persistLocked() {
	if m.filePath == "" {
		return
	}
	snap := memorySnapshot{
		Repos:             m.repos,
		Refs:              m.refs,
		Collaborators:     m.collaborators,
		BranchProtections: m.branchProtections,
		HooksConfigs:      m.hooksConfigs,
		Webhooks:          m.webhooks,
		PullRequests:      m.pullRequests,
		PRReviews:         m.prReviews,
		PRComments:        m.prComments,
		UserProfiles:      m.userProfiles,
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return
	}
	tmpPath := m.filePath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o644); err == nil {
		_ = os.Rename(tmpPath, m.filePath)
	}
}

func cloneRetiredPacks(src map[string]time.Time) map[string]time.Time {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]time.Time, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func updateRetiredPacksOnCommit(existingPacks, newPacks []string, existingRetired map[string]time.Time, now time.Time) map[string]time.Time {
	newSet := make(map[string]bool, len(newPacks))
	for _, p := range newPacks {
		newSet[p] = true
	}

	var out map[string]time.Time
	ensureOut := func() {
		if out == nil {
			out = make(map[string]time.Time)
		}
	}

	for packBase, retiredAt := range existingRetired {
		if !newSet[packBase] {
			ensureOut()
			out[packBase] = retiredAt
		}
	}
	for _, oldPack := range existingPacks {
		if !newSet[oldPack] {
			ensureOut()
			if _, exists := out[oldPack]; !exists {
				out[oldPack] = now
			}
		}
	}
	return out
}

func cloneRepo(r *Repository) *Repository {
	if r == nil {
		return nil
	}
	cp := *r
	if r.Packs != nil {
		cp.Packs = append([]string{}, r.Packs...)
	} else {
		cp.Packs = []string{}
	}
	cp.RetiredPacks = cloneRetiredPacks(r.RetiredPacks)
	return &cp
}

// preserveProtectedRepoFields restores identity, Git storage (`Generation`, `Packs`, `RetiredPacks`), and distributed
// write-lease (`LockHolder`, `LockExpiresAt`) fields from the live snapshot so metadata updates never clobber pushes.
func preserveProtectedRepoFields(dst, existing *Repository) {
	dst.ID = existing.ID
	dst.Owner = existing.Owner
	dst.Name = existing.Name
	dst.OwnerEmail = existing.OwnerEmail
	dst.CreatedAt = existing.CreatedAt
	dst.Generation = existing.Generation
	if existing.Packs != nil {
		dst.Packs = append([]string{}, existing.Packs...)
	} else {
		dst.Packs = []string{}
	}
	dst.RetiredPacks = cloneRetiredPacks(existing.RetiredPacks)
	dst.LockHolder = existing.LockHolder
	dst.LockExpiresAt = existing.LockExpiresAt
}

func copyMutableRepoFields(dst, src *Repository) {
	dst.Description = src.Description
	dst.Visibility = src.Visibility
	if strings.TrimSpace(src.DefaultBranch) != "" {
		dst.DefaultBranch = NormalizeBranchRef(src.DefaultBranch)
	}
	dst.AllowMergeCommit = src.AllowMergeCommit
	dst.AllowSquashMerge = src.AllowSquashMerge
	if strings.TrimSpace(src.DefaultMergeStrategy) != "" {
		dst.DefaultMergeStrategy = src.DefaultMergeStrategy
	}
	dst.AutoDeleteSourceBranch = src.AutoDeleteSourceBranch
	dst.CSRProject = src.CSRProject
	dst.CSRRepoName = src.CSRRepoName
	dst.CSRWriteThroughMirror = src.CSRWriteThroughMirror
	dst.CSRLastSyncedAt = src.CSRLastSyncedAt
	dst.CSRLastSyncStatus = src.CSRLastSyncStatus
}

func applyRepoDefaults(repo *Repository) {
	now := time.Now().UTC()
	if repo.ID == "" {
		repo.ID = RepoID(repo.Owner, repo.Name)
	}
	if repo.Visibility == "" {
		repo.Visibility = VisibilityPrivate
	}
	if repo.Packs == nil {
		repo.Packs = []string{}
	}
	repo.DefaultBranch = NormalizeBranchRef(repo.DefaultBranch)
	if !repo.AllowMergeCommit && !repo.AllowSquashMerge {
		repo.AllowMergeCommit = true
		repo.AllowSquashMerge = true
	}
	if repo.DefaultMergeStrategy == "" {
		repo.DefaultMergeStrategy = MergeStrategyMerge
	}
	if repo.CreatedAt.IsZero() {
		repo.CreatedAt = now
	}
	repo.UpdatedAt = now
}

func validateAndApplyRepoDefaults(repo *Repository) error {
	if repo == nil {
		return fmt.Errorf("%w: repository is nil", ErrInvalidIdentifier)
	}
	repo.Owner = strings.TrimSpace(repo.Owner)
	repo.Name = strings.TrimSuffix(strings.TrimSpace(repo.Name), ".git")
	if err := ValidateOwnerAndRepo(repo.Owner, repo.Name); err != nil {
		return err
	}
	canonicalID := RepoID(repo.Owner, repo.Name)
	if repo.ID != "" && repo.ID != canonicalID {
		return fmt.Errorf("%w: repository id %q does not match %q", ErrInvalidIdentifier, repo.ID, canonicalID)
	}
	repo.ID = canonicalID
	applyRepoDefaults(repo)
	return nil
}

func (m *MemoryStore) CreateRepository(_ context.Context, repo *Repository) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := validateAndApplyRepoDefaults(repo); err != nil {
		return err
	}
	if _, exists := m.repos[repo.ID]; exists {
		return ErrAlreadyExists
	}
	m.repos[repo.ID] = cloneRepo(repo)
	m.refs[repo.ID] = make(map[string]*Ref)
	m.collaborators[repo.ID] = make(map[string]*Collaborator)
	if repo.OwnerEmail != "" {
		email := strings.ToLower(strings.TrimSpace(repo.OwnerEmail))
		m.collaborators[repo.ID][email] = &Collaborator{
			Email:   email,
			Role:    RoleAdmin,
			AddedAt: repo.CreatedAt,
		}
	}
	m.persistLocked()
	return nil
}

func (m *MemoryStore) GetRepository(_ context.Context, repoID string) (*Repository, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	r, ok := m.repos[repoID]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneRepo(r), nil
}

func (m *MemoryStore) UpdateRepository(ctx context.Context, repo *Repository) error {
	if repo == nil {
		return fmt.Errorf("%w: repository is nil", ErrInvalidIdentifier)
	}
	updated, err := m.MutateRepository(ctx, repo.ID, func(cur *Repository) error {
		copyMutableRepoFields(cur, repo)
		return nil
	})
	if err != nil {
		return err
	}
	*repo = *updated
	return nil
}

func (m *MemoryStore) MutateRepository(_ context.Context, repoID string, mutateFn func(repo *Repository) error) (*Repository, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	existing, ok := m.repos[repoID]
	if !ok {
		return nil, ErrNotFound
	}
	if mutateFn == nil {
		return cloneRepo(existing), nil
	}
	candidate := cloneRepo(existing)
	if err := mutateFn(candidate); err != nil {
		return nil, err
	}
	preserveProtectedRepoFields(candidate, existing)
	candidate.UpdatedAt = time.Now().UTC()
	m.repos[repoID] = cloneRepo(candidate)
	m.persistLocked()
	return cloneRepo(candidate), nil
}

func (m *MemoryStore) ListRepositories(_ context.Context, userEmail string) ([]*Repository, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	email := strings.ToLower(strings.TrimSpace(userEmail))
	if email == "" {
		return []*Repository{}, nil
	}
	var out []*Repository
	for id, r := range m.repos {
		if r.Visibility == VisibilityInternal || strings.EqualFold(r.OwnerEmail, email) {
			out = append(out, cloneRepo(r))
			continue
		}
		if collabs, ok := m.collaborators[id]; ok {
			if _, hasAccess := collabs[email]; hasAccess {
				out = append(out, cloneRepo(r))
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemoryStore) AcquireWriteLease(_ context.Context, repoID, holder string, ttl time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.repos[repoID]
	if !ok {
		return 0, ErrNotFound
	}
	now := time.Now().UTC()
	if !r.LockExpiresAt.IsZero() && r.LockExpiresAt.After(now) && r.LockHolder != "" && r.LockHolder != holder {
		return 0, fmt.Errorf("%w by %s until %s", ErrLeaseLocked, r.LockHolder, r.LockExpiresAt.Format(time.RFC3339))
	}
	r.LockHolder = holder
	r.LockExpiresAt = now.Add(ttl)
	return r.Generation, nil
}

func (m *MemoryStore) RenewWriteLease(_ context.Context, repoID, holder string, ttl time.Duration) error {
	if strings.TrimSpace(holder) == "" {
		return ErrLeaseLocked
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.repos[repoID]
	if !ok {
		return ErrNotFound
	}
	if r.LockHolder != holder {
		return fmt.Errorf("%w: lease no longer owned by %s", ErrLeaseLocked, holder)
	}
	r.LockExpiresAt = time.Now().UTC().Add(ttl)
	return nil
}

func (m *MemoryStore) ReleaseWriteLease(_ context.Context, repoID, holder string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.repos[repoID]
	if !ok {
		return ErrNotFound
	}
	if r.LockHolder == holder || holder == "" {
		r.LockHolder = ""
		r.LockExpiresAt = time.Time{}
	}
	return nil
}

func (m *MemoryStore) CommitRepoFlush(_ context.Context, repoID, holder string, expectedGen int64, packs []string, refs map[string]string, defaultBranch, updatedByEmail string) (*Repository, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.repos[repoID]
	if !ok {
		return nil, ErrNotFound
	}
	if r.Generation != expectedGen {
		return nil, fmt.Errorf("%w: expected generation %d, got %d", ErrCASConflict, expectedGen, r.Generation)
	}
	now := time.Now().UTC()
	if r.LockHolder != "" && r.LockHolder != holder {
		return nil, ErrLeaseLocked
	}

	r.RetiredPacks = updateRetiredPacksOnCommit(r.Packs, packs, r.RetiredPacks, now)
	r.Generation++
	r.Packs = append([]string{}, packs...)
	if defaultBranch != "" {
		r.DefaultBranch = NormalizeBranchRef(defaultBranch)
	}
	r.LockHolder = ""
	r.LockExpiresAt = time.Time{}
	r.UpdatedAt = now

	newRefsMap := make(map[string]*Ref, len(refs))
	for refName, sha := range refs {
		if strings.TrimSpace(sha) == "" {
			continue
		}
		newRefsMap[refName] = &Ref{
			RefKey:         EncodeRefKey(refName),
			RefName:        refName,
			SHA:            sha,
			UpdatedByEmail: updatedByEmail,
			UpdatedAt:      now,
		}
	}
	m.refs[repoID] = newRefsMap
	m.persistLocked()
	return cloneRepo(r), nil
}

func (m *MemoryStore) PruneRetiredPacks(_ context.Context, repoID string, packBases []string) error {
	if len(packBases) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.repos[repoID]
	if !ok {
		return ErrNotFound
	}
	if len(r.RetiredPacks) == 0 {
		return nil
	}
	activeSet := make(map[string]bool, len(r.Packs))
	for _, p := range r.Packs {
		activeSet[p] = true
	}
	changed := false
	for _, p := range packBases {
		if _, exists := r.RetiredPacks[p]; exists {
			delete(r.RetiredPacks, p)
			changed = true
		}
	}
	for p := range r.RetiredPacks {
		if activeSet[p] {
			delete(r.RetiredPacks, p)
			changed = true
		}
	}
	if len(r.RetiredPacks) == 0 {
		r.RetiredPacks = nil
	}
	if changed {
		m.persistLocked()
	}
	return nil
}

func (m *MemoryStore) GetRefs(_ context.Context, repoID string) (map[string]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if _, ok := m.repos[repoID]; !ok {
		return nil, ErrNotFound
	}
	out := make(map[string]string)
	for refName, refObj := range m.refs[repoID] {
		out[refName] = refObj.SHA
	}
	return out, nil
}

func (m *MemoryStore) GetRef(_ context.Context, repoID, refName string) (*Ref, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	repoRefs, ok := m.refs[repoID]
	if !ok {
		return nil, ErrNotFound
	}
	ref, ok := repoRefs[refName]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *ref
	return &cp, nil
}

func (m *MemoryStore) SetCollaborator(_ context.Context, repoID string, collab *Collaborator) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.repos[repoID]; !ok {
		return ErrNotFound
	}
	if m.collaborators[repoID] == nil {
		m.collaborators[repoID] = make(map[string]*Collaborator)
	}
	email := strings.ToLower(strings.TrimSpace(collab.Email))
	cp := *collab
	cp.Email = email
	if cp.AddedAt.IsZero() {
		cp.AddedAt = time.Now().UTC()
	}
	m.collaborators[repoID][email] = &cp
	m.persistLocked()
	return nil
}

func (m *MemoryStore) RemoveCollaborator(_ context.Context, repoID, email string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if collabs, ok := m.collaborators[repoID]; ok {
		delete(collabs, strings.ToLower(strings.TrimSpace(email)))
		m.persistLocked()
	}
	return nil
}

func (m *MemoryStore) GetCollaborator(_ context.Context, repoID, email string) (*Collaborator, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	collabs, ok := m.collaborators[repoID]
	if !ok {
		return nil, ErrNotFound
	}
	c, ok := collabs[strings.ToLower(strings.TrimSpace(email))]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *c
	return &cp, nil
}

func (m *MemoryStore) ListCollaborators(_ context.Context, repoID string) ([]*Collaborator, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var list []*Collaborator
	for _, c := range m.collaborators[repoID] {
		cp := *c
		list = append(list, &cp)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Email < list[j].Email
	})
	return list, nil
}

func (m *MemoryStore) UpsertBranchProtection(_ context.Context, repoID string, bp *BranchProtection) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.repos[repoID]; !ok {
		return ErrNotFound
	}
	if m.branchProtections[repoID] == nil {
		m.branchProtections[repoID] = make(map[string]*BranchProtection)
	}
	if bp.ID == "" {
		bp.ID = EncodeRefKey(bp.Pattern)
	}
	cp := *bp
	m.branchProtections[repoID][cp.ID] = &cp
	m.persistLocked()
	return nil
}

func (m *MemoryStore) DeleteBranchProtection(_ context.Context, repoID, protectionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if bps, ok := m.branchProtections[repoID]; ok {
		delete(bps, protectionID)
		m.persistLocked()
	}
	return nil
}

func (m *MemoryStore) ListBranchProtections(_ context.Context, repoID string) ([]*BranchProtection, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var list []*BranchProtection
	for _, bp := range m.branchProtections[repoID] {
		cp := *bp
		list = append(list, &cp)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Pattern < list[j].Pattern
	})
	return list, nil
}

func (m *MemoryStore) GetHooksConfig(_ context.Context, repoID string) (*HooksConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if cfg, ok := m.hooksConfigs[repoID]; ok {
		cp := *cfg
		return &cp, nil
	}
	return &HooksConfig{}, nil
}

func (m *MemoryStore) SaveHooksConfig(_ context.Context, repoID string, cfg *HooksConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cp := *cfg
	m.hooksConfigs[repoID] = &cp
	m.persistLocked()
	return nil
}

func (m *MemoryStore) CreateWebhook(_ context.Context, repoID string, hook *Webhook) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.webhooks[repoID] == nil {
		m.webhooks[repoID] = make(map[string]*Webhook)
	}
	if hook.ID == "" {
		hook.ID = fmt.Sprintf("wh-%d", time.Now().UnixNano())
	}
	cp := *hook
	cp.Events = append([]string(nil), hook.Events...)
	m.webhooks[repoID][cp.ID] = &cp
	m.persistLocked()
	return nil
}

func (m *MemoryStore) DeleteWebhook(_ context.Context, repoID, webhookID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if whs, ok := m.webhooks[repoID]; ok {
		delete(whs, webhookID)
		m.persistLocked()
	}
	return nil
}

func (m *MemoryStore) ListWebhooks(_ context.Context, repoID string) ([]*Webhook, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var list []*Webhook
	for _, wh := range m.webhooks[repoID] {
		cp := *wh
		cp.Events = append([]string(nil), wh.Events...)
		list = append(list, &cp)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].ID < list[j].ID
	})
	return list, nil
}

func (m *MemoryStore) UpdateWebhookDelivery(_ context.Context, repoID, webhookID string, statusCode int, deliveredAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if whs, ok := m.webhooks[repoID]; ok {
		if wh, ok := whs[webhookID]; ok {
			wh.LastStatusCode = statusCode
			wh.LastDeliveryAt = deliveredAt
			m.persistLocked()
		}
	}
	return nil
}

func (m *MemoryStore) UpsertBuildRun(_ context.Context, repoID string, run *BuildRun) error {
	if run == nil || run.ID == "" {
		return fmt.Errorf("%w: build run id is required", ErrInvalidIdentifier)
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.buildRuns[repoID] == nil {
		m.buildRuns[repoID] = make(map[string]*BuildRun)
	}
	cp := *run
	cp.RepoID = repoID
	m.buildRuns[repoID][cp.ID] = &cp
	m.persistLocked()
	return nil
}

func (m *MemoryStore) GetBuildRun(_ context.Context, repoID, buildID string) (*BuildRun, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if runs, ok := m.buildRuns[repoID]; ok {
		if r, ok := runs[buildID]; ok {
			cp := *r
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (m *MemoryStore) ListBuildRuns(_ context.Context, repoID, branch, commitSHA string, limit int) ([]*BuildRun, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var list []*BuildRun
	for _, r := range m.buildRuns[repoID] {
		if branch != "" && r.Branch != branch {
			continue
		}
		if commitSHA != "" && r.CommitSHA != commitSHA {
			continue
		}
		cp := *r
		list = append(list, &cp)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt.After(list[j].CreatedAt)
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

func (m *MemoryStore) CreatePullRequest(_ context.Context, repoID string, pr *PullRequest) (*PullRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.repos[repoID]; !ok {
		return nil, ErrNotFound
	}
	if m.pullRequests[repoID] == nil {
		m.pullRequests[repoID] = make(map[int]*PullRequest)
	}
	nextNum := 1
	for num := range m.pullRequests[repoID] {
		if num >= nextNum {
			nextNum = num + 1
		}
	}
	now := time.Now().UTC()
	cp := *pr
	cp.Number = nextNum
	if cp.Status == "" {
		cp.Status = PRStatusOpen
	}
	cp.SourceBranch = NormalizeBranchRef(cp.SourceBranch)
	cp.TargetBranch = NormalizeBranchRef(cp.TargetBranch)
	cp.CreatedAt = now
	cp.UpdatedAt = now
	cp.RequiredCodeOwnerGroups = append([]string(nil), pr.RequiredCodeOwnerGroups...)
	m.pullRequests[repoID][nextNum] = &cp
	m.persistLocked()
	out := cp
	return &out, nil
}

func (m *MemoryStore) GetPullRequest(_ context.Context, repoID string, number int) (*PullRequest, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	prs, ok := m.pullRequests[repoID]
	if !ok {
		return nil, ErrNotFound
	}
	pr, ok := prs[number]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *pr
	cp.RequiredCodeOwnerGroups = append([]string(nil), pr.RequiredCodeOwnerGroups...)
	return &cp, nil
}

func (m *MemoryStore) UpdatePullRequest(_ context.Context, repoID string, pr *PullRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	prs, ok := m.pullRequests[repoID]
	if !ok {
		return ErrNotFound
	}
	if _, exists := prs[pr.Number]; !exists {
		return ErrNotFound
	}
	cp := *pr
	cp.UpdatedAt = time.Now().UTC()
	cp.RequiredCodeOwnerGroups = append([]string(nil), pr.RequiredCodeOwnerGroups...)
	prs[pr.Number] = &cp
	m.persistLocked()
	return nil
}

func (m *MemoryStore) ListPullRequests(_ context.Context, repoID, status string) ([]*PullRequest, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var list []*PullRequest
	for _, pr := range m.pullRequests[repoID] {
		if status != "" && status != "all" && pr.Status != status {
			continue
		}
		cp := *pr
		cp.RequiredCodeOwnerGroups = append([]string(nil), pr.RequiredCodeOwnerGroups...)
		list = append(list, &cp)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Number > list[j].Number
	})
	return list, nil
}

func (m *MemoryStore) UpsertPRReview(_ context.Context, repoID string, number int, review *PRReview) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.prReviews[repoID] == nil {
		m.prReviews[repoID] = make(map[int]map[string]*PRReview)
	}
	if m.prReviews[repoID][number] == nil {
		m.prReviews[repoID][number] = make(map[string]*PRReview)
	}
	email := strings.ToLower(strings.TrimSpace(review.ReviewerEmail))
	cp := *review
	cp.ReviewerEmail = email
	cp.UpdatedAt = time.Now().UTC()
	m.prReviews[repoID][number][email] = &cp
	m.persistLocked()
	return nil
}

func (m *MemoryStore) ListPRReviews(_ context.Context, repoID string, number int) ([]*PRReview, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var list []*PRReview
	if byPR, ok := m.prReviews[repoID]; ok {
		for _, rev := range byPR[number] {
			cp := *rev
			list = append(list, &cp)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].UpdatedAt.Before(list[j].UpdatedAt)
	})
	return list, nil
}

func (m *MemoryStore) AddPRComment(_ context.Context, repoID string, number int, comment *PRComment) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.prComments[repoID] == nil {
		m.prComments[repoID] = make(map[int][]*PRComment)
	}
	cp := *comment
	if cp.ID == "" {
		cp.ID = fmt.Sprintf("c-%d", time.Now().UnixNano())
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	m.prComments[repoID][number] = append(m.prComments[repoID][number], &cp)
	m.persistLocked()
	return nil
}

func (m *MemoryStore) ListPRComments(_ context.Context, repoID string, number int) ([]*PRComment, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var list []*PRComment
	if byPR, ok := m.prComments[repoID]; ok {
		for _, c := range byPR[number] {
			cp := *c
			list = append(list, &cp)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt.Before(list[j].CreatedAt)
	})
	return list, nil
}

// GetUserProfile returns the stored display profile for email (GITS-32), or ErrNotFound.
func (m *MemoryStore) GetUserProfile(ctx context.Context, email string) (*UserProfile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.userProfiles[strings.ToLower(strings.TrimSpace(email))]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *p
	return &cp, nil
}

// SetUserProfile creates or replaces the display profile for profile.Email (GITS-32).
func (m *MemoryStore) SetUserProfile(ctx context.Context, profile *UserProfile) error {
	email := strings.ToLower(strings.TrimSpace(profile.Email))
	if email == "" {
		return fmt.Errorf("user profile email is required")
	}
	cp := *profile
	cp.Email = email
	if cp.UpdatedAt.IsZero() {
		cp.UpdatedAt = time.Now().UTC()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.userProfiles[email] = &cp
	m.persistLocked()
	return nil
}
