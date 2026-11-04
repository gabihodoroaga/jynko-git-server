package store

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemoryStore is a concurrency-safe, in-memory implementation of MetadataStore for testing and local dev.
type MemoryStore struct {
	mu                sync.RWMutex
	repos             map[string]*Repository
	refs              map[string]map[string]*Ref              // repoID -> refName -> Ref
	collaborators     map[string]map[string]*Collaborator     // repoID -> email -> Collaborator
	branchProtections map[string]map[string]*BranchProtection // repoID -> id -> BranchProtection
	hooksConfigs      map[string]*HooksConfig                 // repoID -> HooksConfig
	webhooks          map[string]map[string]*Webhook          // repoID -> id -> Webhook
	pullRequests      map[string]map[int]*PullRequest         // repoID -> number -> PullRequest
	prReviews         map[string]map[int]map[string]*PRReview // repoID -> number -> email -> PRReview
	prComments        map[string]map[int][]*PRComment         // repoID -> number -> []PRComment
}

// NewMemoryStore creates an initialized MemoryStore.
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
	}
}

func cloneRepo(r *Repository) *Repository {
	if r == nil {
		return nil
	}
	cp := *r
	if r.Packs != nil {
		cp.Packs = append([]string(nil), r.Packs...)
	}
	return &cp
}

func applyRepoDefaults(repo *Repository) {
	now := time.Now().UTC()
	if repo.ID == "" {
		repo.ID = RepoID(repo.Owner, repo.Name)
	}
	if repo.Visibility == "" {
		repo.Visibility = VisibilityPrivate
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

func (m *MemoryStore) CreateRepository(_ context.Context, repo *Repository) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	applyRepoDefaults(repo)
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

func (m *MemoryStore) UpdateRepository(_ context.Context, repo *Repository) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.repos[repo.ID]; !ok {
		return ErrNotFound
	}
	repo.UpdatedAt = time.Now().UTC()
	m.repos[repo.ID] = cloneRepo(repo)
	return nil
}

func (m *MemoryStore) ListRepositories(_ context.Context, userEmail string) ([]*Repository, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	email := strings.ToLower(strings.TrimSpace(userEmail))
	var out []*Repository
	for id, r := range m.repos {
		if email == "" || r.Visibility == VisibilityInternal || strings.EqualFold(r.OwnerEmail, email) {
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
	if !r.LockExpiresAt.IsZero() && r.LockExpiresAt.After(now) && r.LockHolder != "" && r.LockHolder != holder {
		return nil, ErrLeaseLocked
	}

	r.Generation++
	r.Packs = append([]string(nil), packs...)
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
	return cloneRepo(r), nil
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
	return nil
}

func (m *MemoryStore) RemoveCollaborator(_ context.Context, repoID, email string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if collabs, ok := m.collaborators[repoID]; ok {
		delete(collabs, strings.ToLower(strings.TrimSpace(email)))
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
	return nil
}

func (m *MemoryStore) DeleteBranchProtection(_ context.Context, repoID, protectionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if bps, ok := m.branchProtections[repoID]; ok {
		delete(bps, protectionID)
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
	return nil
}

func (m *MemoryStore) DeleteWebhook(_ context.Context, repoID, webhookID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if whs, ok := m.webhooks[repoID]; ok {
		delete(whs, webhookID)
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
		}
	}
	return nil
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
