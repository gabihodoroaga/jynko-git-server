package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"cloud.google.com/go/firestore"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// FirestoreStore implements MetadataStore backed by Google Cloud Firestore.
// Multiple projects and environments share the same Firestore database by prefixing all root collections
// with `<projectPrefix>-<envPrefix>-<collection>` (e.g. `jg-dev-repositories`, `jg-stg-repositories`, `jg-prd-repositories`).
type FirestoreStore struct {
	client        *firestore.Client
	projectPrefix string
	envPrefix     string
}

// RootCollectionName formats a Firestore root collection name with its project and environment prefixes
// (`<projectPrefix>-<envPrefix>-<baseCollection>`, e.g. `jg-dev-repositories`, `jg-stg-repositories`, `jg-prd-repositories`).
func RootCollectionName(projectPrefix, envPrefix, baseCollection string) string {
	proj := strings.ToLower(strings.Trim(strings.TrimSpace(projectPrefix), "-_"))
	if proj == "" {
		proj = "jg"
	}
	env := strings.ToLower(strings.Trim(strings.TrimSpace(envPrefix), "-_"))
	switch env {
	case "", "dev", "development", "local":
		env = "dev"
	case "stg", "stage", "staging":
		env = "stg"
	case "prd", "prod", "production":
		env = "prd"
	}
	base := strings.Trim(strings.TrimSpace(baseCollection), "-_")
	return fmt.Sprintf("%s-%s-%s", proj, env, base)
}

// NewFirestoreStore creates a new FirestoreStore connected to the given GCP project and database ID,
// using `projectPrefix` (e.g. "jg") and `envPrefix` (e.g. "dev", "stg", "prd") for all root collections.
func NewFirestoreStore(ctx context.Context, projectID, databaseID, projectPrefix, envPrefix string) (*FirestoreStore, error) {
	var (
		client *firestore.Client
		err    error
	)
	if databaseID == "" || databaseID == "(default)" {
		client, err = firestore.NewClient(ctx, projectID)
	} else {
		client, err = firestore.NewClientWithDatabase(ctx, projectID, databaseID)
	}
	if err != nil {
		return nil, fmt.Errorf("create firestore client: %w", err)
	}
	return &FirestoreStore{
		client:        client,
		projectPrefix: projectPrefix,
		envPrefix:     envPrefix,
	}, nil
}

// RootCollectionName returns the full prefixed name for the given base root collection on this store.
func (fs *FirestoreStore) RootCollectionName(baseCollection string) string {
	return RootCollectionName(fs.projectPrefix, fs.envPrefix, baseCollection)
}

func (fs *FirestoreStore) rootCollection(baseCollection string) *firestore.CollectionRef {
	return fs.client.Collection(fs.RootCollectionName(baseCollection))
}

// Close closes the underlying Firestore client.
func (fs *FirestoreStore) Close() error {
	if fs.client != nil {
		return fs.client.Close()
	}
	return nil
}

func (fs *FirestoreStore) repoDoc(repoID string) *firestore.DocumentRef {
	return fs.rootCollection("repositories").Doc(repoID)
}

func (fs *FirestoreStore) CreateRepository(ctx context.Context, repo *Repository) error {
	applyRepoDefaults(repo)
	docRef := fs.repoDoc(repo.ID)

	return fs.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		snap, err := tx.Get(docRef)
		if err != nil && status.Code(err) != codes.NotFound {
			return err
		}
		if snap != nil && snap.Exists() {
			return ErrAlreadyExists
		}
		if err := tx.Set(docRef, repo); err != nil {
			return err
		}
		if repo.OwnerEmail != "" {
			email := strings.ToLower(strings.TrimSpace(repo.OwnerEmail))
			collabRef := docRef.Collection("collaborators").Doc(email)
			if err := tx.Set(collabRef, &Collaborator{
				Email:   email,
				Role:    RoleAdmin,
				AddedAt: repo.CreatedAt,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (fs *FirestoreStore) GetRepository(ctx context.Context, repoID string) (*Repository, error) {
	snap, err := fs.repoDoc(repoID).Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var repo Repository
	if err := snap.DataTo(&repo); err != nil {
		return nil, err
	}
	return &repo, nil
}

func (fs *FirestoreStore) UpdateRepository(ctx context.Context, repo *Repository) error {
	repo.UpdatedAt = time.Now().UTC()
	_, err := fs.repoDoc(repo.ID).Set(ctx, repo)
	return err
}

func (fs *FirestoreStore) ListRepositories(ctx context.Context, userEmail string) ([]*Repository, error) {
	email := strings.ToLower(strings.TrimSpace(userEmail))
	iter := fs.rootCollection("repositories").Documents(ctx)
	defer iter.Stop()

	var result []*Repository
	for {
		doc, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, err
		}
		var repo Repository
		if err := doc.DataTo(&repo); err != nil {
			return nil, err
		}
		if email == "" || repo.Visibility == VisibilityInternal || strings.EqualFold(repo.OwnerEmail, email) {
			result = append(result, &repo)
			continue
		}
		collabSnap, err := doc.Ref.Collection("collaborators").Doc(email).Get(ctx)
		if err == nil && collabSnap.Exists() {
			result = append(result, &repo)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].ID < result[j].ID
	})
	return result, nil
}

func (fs *FirestoreStore) AcquireWriteLease(ctx context.Context, repoID, holder string, ttl time.Duration) (int64, error) {
	docRef := fs.repoDoc(repoID)
	var currentGen int64

	err := fs.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		snap, err := tx.Get(docRef)
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return ErrNotFound
			}
			return err
		}
		var repo Repository
		if err := snap.DataTo(&repo); err != nil {
			return err
		}
		now := time.Now().UTC()
		if !repo.LockExpiresAt.IsZero() && repo.LockExpiresAt.After(now) && repo.LockHolder != "" && repo.LockHolder != holder {
			return fmt.Errorf("%w by %s until %s", ErrLeaseLocked, repo.LockHolder, repo.LockExpiresAt.Format(time.RFC3339))
		}
		repo.LockHolder = holder
		repo.LockExpiresAt = now.Add(ttl)
		currentGen = repo.Generation
		return tx.Set(docRef, &repo)
	})
	return currentGen, err
}

func (fs *FirestoreStore) ReleaseWriteLease(ctx context.Context, repoID, holder string) error {
	docRef := fs.repoDoc(repoID)
	return fs.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		snap, err := tx.Get(docRef)
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return ErrNotFound
			}
			return err
		}
		var repo Repository
		if err := snap.DataTo(&repo); err != nil {
			return err
		}
		if repo.LockHolder == holder || holder == "" {
			repo.LockHolder = ""
			repo.LockExpiresAt = time.Time{}
			return tx.Set(docRef, &repo)
		}
		return nil
	})
}

func (fs *FirestoreStore) CommitRepoFlush(ctx context.Context, repoID, holder string, expectedGen int64, packs []string, refs map[string]string, defaultBranch, updatedByEmail string) (*Repository, error) {
	docRef := fs.repoDoc(repoID)
	refsCol := docRef.Collection("refs")
	var updatedRepo *Repository

	err := fs.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		snap, err := tx.Get(docRef)
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return ErrNotFound
			}
			return err
		}
		var repo Repository
		if err := snap.DataTo(&repo); err != nil {
			return err
		}
		if repo.Generation != expectedGen {
			return fmt.Errorf("%w: expected generation %d, got %d", ErrCASConflict, expectedGen, repo.Generation)
		}
		now := time.Now().UTC()
		if !repo.LockExpiresAt.IsZero() && repo.LockExpiresAt.After(now) && repo.LockHolder != "" && repo.LockHolder != holder {
			return ErrLeaseLocked
		}

		existingDocs, err := tx.Documents(refsCol).GetAll()
		if err != nil {
			return err
		}
		existingKeys := make(map[string]bool, len(existingDocs))
		for _, d := range existingDocs {
			existingKeys[d.Ref.ID] = true
		}

		newKeys := make(map[string]bool, len(refs))
		for refName, sha := range refs {
			if strings.TrimSpace(sha) == "" {
				continue
			}
			key := EncodeRefKey(refName)
			newKeys[key] = true
			if err := tx.Set(refsCol.Doc(key), &Ref{
				RefKey:         key,
				RefName:        refName,
				SHA:            sha,
				UpdatedByEmail: updatedByEmail,
				UpdatedAt:      now,
			}); err != nil {
				return err
			}
		}

		// Delete any refs that were removed.
		for oldKey := range existingKeys {
			if !newKeys[oldKey] {
				if err := tx.Delete(refsCol.Doc(oldKey)); err != nil {
					return err
				}
			}
		}

		repo.Generation++
		repo.Packs = append([]string(nil), packs...)
		if defaultBranch != "" {
			repo.DefaultBranch = NormalizeBranchRef(defaultBranch)
		}
		repo.LockHolder = ""
		repo.LockExpiresAt = time.Time{}
		repo.UpdatedAt = now

		if err := tx.Set(docRef, &repo); err != nil {
			return err
		}
		updatedRepo = &repo
		return nil
	})
	return updatedRepo, err
}

func (fs *FirestoreStore) GetRefs(ctx context.Context, repoID string) (map[string]string, error) {
	iter := fs.repoDoc(repoID).Collection("refs").Documents(ctx)
	defer iter.Stop()

	refs := make(map[string]string)
	for {
		doc, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, err
		}
		var r Ref
		if err := doc.DataTo(&r); err != nil {
			return nil, err
		}
		refs[r.RefName] = r.SHA
	}
	return refs, nil
}

func (fs *FirestoreStore) GetRef(ctx context.Context, repoID, refName string) (*Ref, error) {
	key := EncodeRefKey(refName)
	snap, err := fs.repoDoc(repoID).Collection("refs").Doc(key).Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var r Ref
	if err := snap.DataTo(&r); err != nil {
		return nil, err
	}
	return &r, nil
}

func (fs *FirestoreStore) SetCollaborator(ctx context.Context, repoID string, collab *Collaborator) error {
	email := strings.ToLower(strings.TrimSpace(collab.Email))
	cp := *collab
	cp.Email = email
	if cp.AddedAt.IsZero() {
		cp.AddedAt = time.Now().UTC()
	}
	_, err := fs.repoDoc(repoID).Collection("collaborators").Doc(email).Set(ctx, &cp)
	return err
}

func (fs *FirestoreStore) RemoveCollaborator(ctx context.Context, repoID, email string) error {
	clean := strings.ToLower(strings.TrimSpace(email))
	_, err := fs.repoDoc(repoID).Collection("collaborators").Doc(clean).Delete(ctx)
	return err
}

func (fs *FirestoreStore) GetCollaborator(ctx context.Context, repoID, email string) (*Collaborator, error) {
	clean := strings.ToLower(strings.TrimSpace(email))
	snap, err := fs.repoDoc(repoID).Collection("collaborators").Doc(clean).Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var c Collaborator
	if err := snap.DataTo(&c); err != nil {
		return nil, err
	}
	return &c, nil
}

func (fs *FirestoreStore) ListCollaborators(ctx context.Context, repoID string) ([]*Collaborator, error) {
	iter := fs.repoDoc(repoID).Collection("collaborators").Documents(ctx)
	defer iter.Stop()

	var list []*Collaborator
	for {
		doc, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, err
		}
		var c Collaborator
		if err := doc.DataTo(&c); err != nil {
			return nil, err
		}
		list = append(list, &c)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Email < list[j].Email
	})
	return list, nil
}

func (fs *FirestoreStore) UpsertBranchProtection(ctx context.Context, repoID string, bp *BranchProtection) error {
	cp := *bp
	if cp.ID == "" {
		cp.ID = EncodeRefKey(cp.Pattern)
	}
	_, err := fs.repoDoc(repoID).Collection("branch_protections").Doc(cp.ID).Set(ctx, &cp)
	return err
}

func (fs *FirestoreStore) DeleteBranchProtection(ctx context.Context, repoID, protectionID string) error {
	_, err := fs.repoDoc(repoID).Collection("branch_protections").Doc(protectionID).Delete(ctx)
	return err
}

func (fs *FirestoreStore) ListBranchProtections(ctx context.Context, repoID string) ([]*BranchProtection, error) {
	iter := fs.repoDoc(repoID).Collection("branch_protections").Documents(ctx)
	defer iter.Stop()

	var list []*BranchProtection
	for {
		doc, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, err
		}
		var bp BranchProtection
		if err := doc.DataTo(&bp); err != nil {
			return nil, err
		}
		list = append(list, &bp)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Pattern < list[j].Pattern
	})
	return list, nil
}

func (fs *FirestoreStore) GetHooksConfig(ctx context.Context, repoID string) (*HooksConfig, error) {
	snap, err := fs.repoDoc(repoID).Collection("settings").Doc("hooks_config").Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return &HooksConfig{}, nil
		}
		return nil, err
	}
	var cfg HooksConfig
	if err := snap.DataTo(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (fs *FirestoreStore) SaveHooksConfig(ctx context.Context, repoID string, cfg *HooksConfig) error {
	_, err := fs.repoDoc(repoID).Collection("settings").Doc("hooks_config").Set(ctx, cfg)
	return err
}

func (fs *FirestoreStore) CreateWebhook(ctx context.Context, repoID string, hook *Webhook) error {
	cp := *hook
	if cp.ID == "" {
		cp.ID = fmt.Sprintf("wh-%d", time.Now().UnixNano())
	}
	_, err := fs.repoDoc(repoID).Collection("webhooks").Doc(cp.ID).Set(ctx, &cp)
	return err
}

func (fs *FirestoreStore) DeleteWebhook(ctx context.Context, repoID, webhookID string) error {
	_, err := fs.repoDoc(repoID).Collection("webhooks").Doc(webhookID).Delete(ctx)
	return err
}

func (fs *FirestoreStore) ListWebhooks(ctx context.Context, repoID string) ([]*Webhook, error) {
	iter := fs.repoDoc(repoID).Collection("webhooks").Documents(ctx)
	defer iter.Stop()

	var list []*Webhook
	for {
		doc, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, err
		}
		var wh Webhook
		if err := doc.DataTo(&wh); err != nil {
			return nil, err
		}
		list = append(list, &wh)
	}
	return list, nil
}

func (fs *FirestoreStore) UpdateWebhookDelivery(ctx context.Context, repoID, webhookID string, statusCode int, deliveredAt time.Time) error {
	_, err := fs.repoDoc(repoID).Collection("webhooks").Doc(webhookID).Update(ctx, []firestore.Update{
		{Path: "lastStatusCode", Value: statusCode},
		{Path: "lastDeliveryAt", Value: deliveredAt},
	})
	return err
}

func (fs *FirestoreStore) CreatePullRequest(ctx context.Context, repoID string, pr *PullRequest) (*PullRequest, error) {
	prsCol := fs.repoDoc(repoID).Collection("pull_requests")
	var created *PullRequest

	err := fs.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		docs, err := tx.Documents(prsCol).GetAll()
		if err != nil {
			return err
		}
		nextNum := 1
		for _, d := range docs {
			if n, err := strconv.Atoi(d.Ref.ID); err == nil && n >= nextNum {
				nextNum = n + 1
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
		if err := tx.Set(prsCol.Doc(strconv.Itoa(nextNum)), &cp); err != nil {
			return err
		}
		created = &cp
		return nil
	})
	return created, err
}

func (fs *FirestoreStore) GetPullRequest(ctx context.Context, repoID string, number int) (*PullRequest, error) {
	snap, err := fs.repoDoc(repoID).Collection("pull_requests").Doc(strconv.Itoa(number)).Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var pr PullRequest
	if err := snap.DataTo(&pr); err != nil {
		return nil, err
	}
	return &pr, nil
}

func (fs *FirestoreStore) UpdatePullRequest(ctx context.Context, repoID string, pr *PullRequest) error {
	pr.UpdatedAt = time.Now().UTC()
	_, err := fs.repoDoc(repoID).Collection("pull_requests").Doc(strconv.Itoa(pr.Number)).Set(ctx, pr)
	return err
}

func (fs *FirestoreStore) ListPullRequests(ctx context.Context, repoID, statusFilter string) ([]*PullRequest, error) {
	iter := fs.repoDoc(repoID).Collection("pull_requests").Documents(ctx)
	defer iter.Stop()

	var list []*PullRequest
	for {
		doc, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, err
		}
		var pr PullRequest
		if err := doc.DataTo(&pr); err != nil {
			return nil, err
		}
		if statusFilter != "" && statusFilter != "all" && pr.Status != statusFilter {
			continue
		}
		list = append(list, &pr)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Number > list[j].Number
	})
	return list, nil
}

func (fs *FirestoreStore) UpsertPRReview(ctx context.Context, repoID string, number int, review *PRReview) error {
	email := strings.ToLower(strings.TrimSpace(review.ReviewerEmail))
	cp := *review
	cp.ReviewerEmail = email
	cp.UpdatedAt = time.Now().UTC()
	_, err := fs.repoDoc(repoID).Collection("pull_requests").Doc(strconv.Itoa(number)).Collection("reviews").Doc(email).Set(ctx, &cp)
	return err
}

func (fs *FirestoreStore) ListPRReviews(ctx context.Context, repoID string, number int) ([]*PRReview, error) {
	iter := fs.repoDoc(repoID).Collection("pull_requests").Doc(strconv.Itoa(number)).Collection("reviews").Documents(ctx)
	defer iter.Stop()

	var list []*PRReview
	for {
		doc, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, err
		}
		var rev PRReview
		if err := doc.DataTo(&rev); err != nil {
			return nil, err
		}
		list = append(list, &rev)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].UpdatedAt.Before(list[j].UpdatedAt)
	})
	return list, nil
}

func (fs *FirestoreStore) AddPRComment(ctx context.Context, repoID string, number int, comment *PRComment) error {
	cp := *comment
	if cp.ID == "" {
		cp.ID = fmt.Sprintf("c-%d", time.Now().UnixNano())
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	_, err := fs.repoDoc(repoID).Collection("pull_requests").Doc(strconv.Itoa(number)).Collection("comments").Doc(cp.ID).Set(ctx, &cp)
	return err
}

func (fs *FirestoreStore) ListPRComments(ctx context.Context, repoID string, number int) ([]*PRComment, error) {
	iter := fs.repoDoc(repoID).Collection("pull_requests").Doc(strconv.Itoa(number)).Collection("comments").Documents(ctx)
	defer iter.Stop()

	var list []*PRComment
	for {
		doc, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return nil, err
		}
		var c PRComment
		if err := doc.DataTo(&c); err != nil {
			return nil, err
		}
		list = append(list, &c)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt.Before(list[j].CreatedAt)
	})
	return list, nil
}
