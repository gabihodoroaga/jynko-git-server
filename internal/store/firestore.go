package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	projectID     string
	databaseID    string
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
	dbID := strings.TrimSpace(databaseID)
	if dbID == "" {
		dbID = "(default)"
	}
	if dbID == "(default)" {
		client, err = firestore.NewClient(ctx, projectID)
	} else {
		client, err = firestore.NewClientWithDatabase(ctx, projectID, dbID)
	}
	if err != nil {
		return nil, fmt.Errorf("create firestore client (project=%q, db=%q): %w", projectID, dbID, err)
	}
	return &FirestoreStore{
		client:        client,
		projectID:     strings.TrimSpace(projectID),
		databaseID:    dbID,
		projectPrefix: projectPrefix,
		envPrefix:     envPrefix,
	}, nil
}

// Ping verifies connectivity to the Firestore database by attempting a 1-document read on the root repositories collection.
func (fs *FirestoreStore) Ping(ctx context.Context) error {
	collName := fs.RootCollectionName("repositories")
	iter := fs.client.Collection(collName).Limit(1).Documents(ctx)
	defer iter.Stop()
	_, err := iter.Next()
	if err != nil && !errors.Is(err, iterator.Done) {
		wrapped := fs.wrapError("Ping", collName, err)
		fs.logError(ctx, "Ping", wrapped, slog.String("collection", collName))
		return wrapped
	}
	return nil
}

func (fs *FirestoreStore) logError(ctx context.Context, op string, err error, extraAttrs ...any) {
	if err == nil || errors.Is(err, iterator.Done) || errors.Is(err, ErrNotFound) || status.Code(err) == codes.NotFound {
		return
	}
	attrs := []any{
		slog.String("store", "firestore"),
		slog.String("op", op),
		slog.String("project", fs.projectID),
		slog.String("database", fs.databaseID),
		slog.Any("error", err),
	}
	attrs = append(attrs, extraAttrs...)
	slog.ErrorContext(ctx, fmt.Sprintf("firestore operation failed: %s", op), attrs...)
}

func (fs *FirestoreStore) wrapError(op, target string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrNotFound) || status.Code(err) == codes.NotFound {
		return ErrNotFound
	}
	if errors.Is(err, ErrAlreadyExists) {
		return ErrAlreadyExists
	}
	if errors.Is(err, ErrLeaseLocked) {
		return ErrLeaseLocked
	}
	if errors.Is(err, ErrCASConflict) {
		return ErrCASConflict
	}
	return fmt.Errorf("firestore %s [%s] (project=%q, db=%q): %w", op, target, fs.projectID, fs.databaseID, err)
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
	if err := validateAndApplyRepoDefaults(repo); err != nil {
		return err
	}
	docRef := fs.repoDoc(repo.ID)

	err := fs.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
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
	if err != nil {
		wrapped := fs.wrapError("CreateRepository", repo.ID, err)
		fs.logError(ctx, "CreateRepository", wrapped, slog.String("repoId", repo.ID), slog.String("collection", fs.RootCollectionName("repositories")))
		return wrapped
	}
	return nil
}

func (fs *FirestoreStore) GetRepository(ctx context.Context, repoID string) (*Repository, error) {
	collName := fs.RootCollectionName("repositories")
	snap, err := fs.repoDoc(repoID).Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, ErrNotFound
		}
		wrapped := fs.wrapError("GetRepository", repoID, err)
		fs.logError(ctx, "GetRepository", wrapped, slog.String("repoId", repoID), slog.String("collection", collName))
		return nil, wrapped
	}
	var repo Repository
	if err := snap.DataTo(&repo); err != nil {
		wrapped := fs.wrapError("GetRepository:decode", repoID, err)
		fs.logError(ctx, "GetRepository:decode", wrapped, slog.String("repoId", repoID), slog.String("collection", collName))
		return nil, wrapped
	}
	if repo.Packs == nil {
		repo.Packs = []string{}
	}
	return &repo, nil
}

func (fs *FirestoreStore) UpdateRepository(ctx context.Context, repo *Repository) error {
	if repo == nil {
		return fmt.Errorf("%w: repository is nil", ErrInvalidIdentifier)
	}
	updated, err := fs.MutateRepository(ctx, repo.ID, func(cur *Repository) error {
		copyMutableRepoFields(cur, repo)
		return nil
	})
	if err != nil {
		return err
	}
	*repo = *updated
	return nil
}

func (fs *FirestoreStore) MutateRepository(ctx context.Context, repoID string, mutateFn func(repo *Repository) error) (*Repository, error) {
	if mutateFn == nil {
		return fs.GetRepository(ctx, repoID)
	}
	collName := fs.RootCollectionName("repositories")
	docRef := fs.repoDoc(repoID)
	var updated *Repository

	err := fs.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		snap, err := tx.Get(docRef)
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return ErrNotFound
			}
			return err
		}
		var existing Repository
		if err := snap.DataTo(&existing); err != nil {
			return err
		}
		if existing.Packs == nil {
			existing.Packs = []string{}
		}
		candidate := cloneRepo(&existing)
		if err := mutateFn(candidate); err != nil {
			return err
		}
		preserveProtectedRepoFields(candidate, &existing)
		candidate.UpdatedAt = time.Now().UTC()
		if err := tx.Set(docRef, candidate); err != nil {
			return err
		}
		updated = cloneRepo(candidate)
		return nil
	})
	if err != nil {
		wrapped := fs.wrapError("MutateRepository", repoID, err)
		fs.logError(ctx, "MutateRepository", wrapped, slog.String("repoId", repoID), slog.String("collection", collName))
		return nil, wrapped
	}
	return updated, nil
}

func (fs *FirestoreStore) ListRepositories(ctx context.Context, userEmail string) ([]*Repository, error) {
	email := strings.ToLower(strings.TrimSpace(userEmail))
	if email == "" {
		return []*Repository{}, nil
	}
	collName := fs.RootCollectionName("repositories")
	iter := fs.client.Collection(collName).Documents(ctx)
	defer iter.Stop()

	var result []*Repository
	for {
		doc, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			wrapped := fs.wrapError("ListRepositories", collName, err)
			fs.logError(ctx, "ListRepositories:iter", wrapped, slog.String("collection", collName), slog.String("userEmail", userEmail))
			return nil, wrapped
		}
		var repo Repository
		if err := doc.DataTo(&repo); err != nil {
			wrapped := fs.wrapError("ListRepositories:decode", doc.Ref.ID, err)
			fs.logError(ctx, "ListRepositories:decode", wrapped, slog.String("collection", collName), slog.String("docId", doc.Ref.ID))
			return nil, wrapped
		}
		if repo.Packs == nil {
			repo.Packs = []string{}
		}
		if repo.Visibility == VisibilityInternal || strings.EqualFold(repo.OwnerEmail, email) {
			result = append(result, &repo)
			continue
		}
		collabSnap, err := doc.Ref.Collection("collaborators").Doc(email).Get(ctx)
		if err == nil && collabSnap.Exists() {
			result = append(result, &repo)
		} else if err != nil && status.Code(err) != codes.NotFound {
			fs.logError(ctx, "ListRepositories:collabCheck", err, slog.String("repoId", repo.ID), slog.String("userEmail", email))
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
		if repo.Packs == nil {
			repo.Packs = []string{}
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
	if err != nil {
		wrapped := fs.wrapError("AcquireWriteLease", repoID, err)
		fs.logError(ctx, "AcquireWriteLease", wrapped, slog.String("repoId", repoID), slog.String("holder", holder))
		return currentGen, wrapped
	}
	return currentGen, nil
}

func (fs *FirestoreStore) RenewWriteLease(ctx context.Context, repoID, holder string, ttl time.Duration) error {
	if strings.TrimSpace(holder) == "" {
		return ErrLeaseLocked
	}
	docRef := fs.repoDoc(repoID)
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
		if repo.Packs == nil {
			repo.Packs = []string{}
		}
		if repo.LockHolder != holder {
			return fmt.Errorf("%w: lease no longer owned by %s", ErrLeaseLocked, holder)
		}
		repo.LockExpiresAt = time.Now().UTC().Add(ttl)
		return tx.Set(docRef, &repo)
	})
	if err != nil {
		wrapped := fs.wrapError("RenewWriteLease", repoID, err)
		fs.logError(ctx, "RenewWriteLease", wrapped, slog.String("repoId", repoID), slog.String("holder", holder))
		return wrapped
	}
	return nil
}

func (fs *FirestoreStore) ReleaseWriteLease(ctx context.Context, repoID, holder string) error {
	docRef := fs.repoDoc(repoID)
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
		if repo.Packs == nil {
			repo.Packs = []string{}
		}
		if repo.LockHolder == holder || holder == "" {
			repo.LockHolder = ""
			repo.LockExpiresAt = time.Time{}
			return tx.Set(docRef, &repo)
		}
		return nil
	})
	if err != nil {
		wrapped := fs.wrapError("ReleaseWriteLease", repoID, err)
		fs.logError(ctx, "ReleaseWriteLease", wrapped, slog.String("repoId", repoID), slog.String("holder", holder))
		return wrapped
	}
	return nil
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
		if repo.LockHolder != "" && repo.LockHolder != holder {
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

		repo.RetiredPacks = updateRetiredPacksOnCommit(repo.Packs, packs, repo.RetiredPacks, now)
		repo.Generation++
		repo.Packs = append([]string{}, packs...)
		if defaultBranch != "" {
			repo.DefaultBranch = NormalizeBranchRef(defaultBranch)
		}
		repo.LockHolder = ""
		repo.LockExpiresAt = time.Time{}
		repo.UpdatedAt = now

		if err := tx.Set(docRef, &repo); err != nil {
			return err
		}
		updatedRepo = cloneRepo(&repo)
		return nil
	})
	if err != nil {
		wrapped := fs.wrapError("CommitRepoFlush", repoID, err)
		fs.logError(ctx, "CommitRepoFlush", wrapped, slog.String("repoId", repoID), slog.String("holder", holder))
		return nil, wrapped
	}
	return updatedRepo, nil
}

func (fs *FirestoreStore) PruneRetiredPacks(ctx context.Context, repoID string, packBases []string) error {
	if len(packBases) == 0 {
		return nil
	}
	docRef := fs.repoDoc(repoID)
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
		if len(repo.RetiredPacks) == 0 {
			return nil
		}
		if repo.Packs == nil {
			repo.Packs = []string{}
		}
		activeSet := make(map[string]bool, len(repo.Packs))
		for _, p := range repo.Packs {
			activeSet[p] = true
		}
		changed := false
		for _, p := range packBases {
			if _, exists := repo.RetiredPacks[p]; exists {
				delete(repo.RetiredPacks, p)
				changed = true
			}
		}
		for p := range repo.RetiredPacks {
			if activeSet[p] {
				delete(repo.RetiredPacks, p)
				changed = true
			}
		}
		if len(repo.RetiredPacks) == 0 {
			repo.RetiredPacks = nil
		}
		if !changed {
			return nil
		}
		return tx.Set(docRef, &repo)
	})
	if err != nil {
		wrapped := fs.wrapError("PruneRetiredPacks", repoID, err)
		fs.logError(ctx, "PruneRetiredPacks", wrapped, slog.String("repoId", repoID))
		return wrapped
	}
	return nil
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
			wrapped := fs.wrapError("GetRefs", repoID, err)
			fs.logError(ctx, "GetRefs:iter", wrapped, slog.String("repoId", repoID))
			return nil, wrapped
		}
		var r Ref
		if err := doc.DataTo(&r); err != nil {
			wrapped := fs.wrapError("GetRefs:decode", doc.Ref.ID, err)
			fs.logError(ctx, "GetRefs:decode", wrapped, slog.String("repoId", repoID), slog.String("docId", doc.Ref.ID))
			return nil, wrapped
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
		wrapped := fs.wrapError("GetRef", repoID+"/"+refName, err)
		fs.logError(ctx, "GetRef", wrapped, slog.String("repoId", repoID), slog.String("ref", refName))
		return nil, wrapped
	}
	var r Ref
	if err := snap.DataTo(&r); err != nil {
		wrapped := fs.wrapError("GetRef:decode", repoID+"/"+refName, err)
		fs.logError(ctx, "GetRef:decode", wrapped, slog.String("repoId", repoID), slog.String("ref", refName))
		return nil, wrapped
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
	if err != nil {
		wrapped := fs.wrapError("SetCollaborator", repoID+"/"+email, err)
		fs.logError(ctx, "SetCollaborator", wrapped, slog.String("repoId", repoID), slog.String("email", email))
		return wrapped
	}
	return nil
}

func (fs *FirestoreStore) RemoveCollaborator(ctx context.Context, repoID, email string) error {
	clean := strings.ToLower(strings.TrimSpace(email))
	_, err := fs.repoDoc(repoID).Collection("collaborators").Doc(clean).Delete(ctx)
	if err != nil {
		wrapped := fs.wrapError("RemoveCollaborator", repoID+"/"+clean, err)
		fs.logError(ctx, "RemoveCollaborator", wrapped, slog.String("repoId", repoID), slog.String("email", clean))
		return wrapped
	}
	return nil
}

func (fs *FirestoreStore) GetCollaborator(ctx context.Context, repoID, email string) (*Collaborator, error) {
	clean := strings.ToLower(strings.TrimSpace(email))
	snap, err := fs.repoDoc(repoID).Collection("collaborators").Doc(clean).Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, ErrNotFound
		}
		wrapped := fs.wrapError("GetCollaborator", repoID+"/"+clean, err)
		fs.logError(ctx, "GetCollaborator", wrapped, slog.String("repoId", repoID), slog.String("email", clean))
		return nil, wrapped
	}
	var c Collaborator
	if err := snap.DataTo(&c); err != nil {
		wrapped := fs.wrapError("GetCollaborator:decode", repoID+"/"+clean, err)
		fs.logError(ctx, "GetCollaborator:decode", wrapped, slog.String("repoId", repoID), slog.String("email", clean))
		return nil, wrapped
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
			wrapped := fs.wrapError("ListCollaborators", repoID, err)
			fs.logError(ctx, "ListCollaborators:iter", wrapped, slog.String("repoId", repoID))
			return nil, wrapped
		}
		var c Collaborator
		if err := doc.DataTo(&c); err != nil {
			wrapped := fs.wrapError("ListCollaborators:decode", doc.Ref.ID, err)
			fs.logError(ctx, "ListCollaborators:decode", wrapped, slog.String("repoId", repoID), slog.String("docId", doc.Ref.ID))
			return nil, wrapped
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
	if err != nil {
		wrapped := fs.wrapError("UpsertBranchProtection", repoID+"/"+cp.ID, err)
		fs.logError(ctx, "UpsertBranchProtection", wrapped, slog.String("repoId", repoID), slog.String("pattern", cp.Pattern))
		return wrapped
	}
	return nil
}

func (fs *FirestoreStore) DeleteBranchProtection(ctx context.Context, repoID, protectionID string) error {
	_, err := fs.repoDoc(repoID).Collection("branch_protections").Doc(protectionID).Delete(ctx)
	if err != nil {
		wrapped := fs.wrapError("DeleteBranchProtection", repoID+"/"+protectionID, err)
		fs.logError(ctx, "DeleteBranchProtection", wrapped, slog.String("repoId", repoID), slog.String("protectionId", protectionID))
		return wrapped
	}
	return nil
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
			wrapped := fs.wrapError("ListBranchProtections", repoID, err)
			fs.logError(ctx, "ListBranchProtections:iter", wrapped, slog.String("repoId", repoID))
			return nil, wrapped
		}
		var bp BranchProtection
		if err := doc.DataTo(&bp); err != nil {
			wrapped := fs.wrapError("ListBranchProtections:decode", doc.Ref.ID, err)
			fs.logError(ctx, "ListBranchProtections:decode", wrapped, slog.String("repoId", repoID), slog.String("docId", doc.Ref.ID))
			return nil, wrapped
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
		wrapped := fs.wrapError("GetHooksConfig", repoID, err)
		fs.logError(ctx, "GetHooksConfig", wrapped, slog.String("repoId", repoID))
		return nil, wrapped
	}
	var cfg HooksConfig
	if err := snap.DataTo(&cfg); err != nil {
		wrapped := fs.wrapError("GetHooksConfig:decode", repoID, err)
		fs.logError(ctx, "GetHooksConfig:decode", wrapped, slog.String("repoId", repoID))
		return nil, wrapped
	}
	return &cfg, nil
}

func (fs *FirestoreStore) SaveHooksConfig(ctx context.Context, repoID string, cfg *HooksConfig) error {
	_, err := fs.repoDoc(repoID).Collection("settings").Doc("hooks_config").Set(ctx, cfg)
	if err != nil {
		wrapped := fs.wrapError("SaveHooksConfig", repoID, err)
		fs.logError(ctx, "SaveHooksConfig", wrapped, slog.String("repoId", repoID))
		return wrapped
	}
	return nil
}

func (fs *FirestoreStore) CreateWebhook(ctx context.Context, repoID string, hook *Webhook) error {
	cp := *hook
	if cp.ID == "" {
		cp.ID = fmt.Sprintf("wh-%d", time.Now().UnixNano())
	}
	_, err := fs.repoDoc(repoID).Collection("webhooks").Doc(cp.ID).Set(ctx, &cp)
	if err != nil {
		wrapped := fs.wrapError("CreateWebhook", repoID+"/"+cp.ID, err)
		fs.logError(ctx, "CreateWebhook", wrapped, slog.String("repoId", repoID), slog.String("webhookId", cp.ID))
		return wrapped
	}
	return nil
}

func (fs *FirestoreStore) DeleteWebhook(ctx context.Context, repoID, webhookID string) error {
	_, err := fs.repoDoc(repoID).Collection("webhooks").Doc(webhookID).Delete(ctx)
	if err != nil {
		wrapped := fs.wrapError("DeleteWebhook", repoID+"/"+webhookID, err)
		fs.logError(ctx, "DeleteWebhook", wrapped, slog.String("repoId", repoID), slog.String("webhookId", webhookID))
		return wrapped
	}
	return nil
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
			wrapped := fs.wrapError("ListWebhooks", repoID, err)
			fs.logError(ctx, "ListWebhooks:iter", wrapped, slog.String("repoId", repoID))
			return nil, wrapped
		}
		var wh Webhook
		if err := doc.DataTo(&wh); err != nil {
			wrapped := fs.wrapError("ListWebhooks:decode", doc.Ref.ID, err)
			fs.logError(ctx, "ListWebhooks:decode", wrapped, slog.String("repoId", repoID), slog.String("docId", doc.Ref.ID))
			return nil, wrapped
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
	if err != nil {
		wrapped := fs.wrapError("UpdateWebhookDelivery", repoID+"/"+webhookID, err)
		fs.logError(ctx, "UpdateWebhookDelivery", wrapped, slog.String("repoId", repoID), slog.String("webhookId", webhookID))
		return wrapped
	}
	return nil
}

func (fs *FirestoreStore) UpsertBuildRun(ctx context.Context, repoID string, run *BuildRun) error {
	if run == nil || run.ID == "" {
		return fmt.Errorf("%w: build run id is required", ErrInvalidIdentifier)
	}
	cp := *run
	cp.RepoID = repoID
	_, err := fs.repoDoc(repoID).Collection("builds").Doc(cp.ID).Set(ctx, &cp)
	if err != nil {
		wrapped := fs.wrapError("UpsertBuildRun", repoID+"/"+cp.ID, err)
		fs.logError(ctx, "UpsertBuildRun", wrapped, slog.String("repoId", repoID), slog.String("buildId", cp.ID))
		return wrapped
	}
	return nil
}

func (fs *FirestoreStore) GetBuildRun(ctx context.Context, repoID, buildID string) (*BuildRun, error) {
	doc, err := fs.repoDoc(repoID).Collection("builds").Doc(buildID).Get(ctx)
	if err != nil {
		wrapped := fs.wrapError("GetBuildRun", repoID+"/"+buildID, err)
		fs.logError(ctx, "GetBuildRun", wrapped, slog.String("repoId", repoID), slog.String("buildId", buildID))
		return nil, wrapped
	}
	var run BuildRun
	if err := doc.DataTo(&run); err != nil {
		wrapped := fs.wrapError("GetBuildRun:decode", repoID+"/"+buildID, err)
		fs.logError(ctx, "GetBuildRun:decode", wrapped, slog.String("repoId", repoID), slog.String("buildId", buildID))
		return nil, wrapped
	}
	return &run, nil
}

func (fs *FirestoreStore) ListBuildRuns(ctx context.Context, repoID, branch, commitSHA string, limit int) ([]*BuildRun, error) {
	q := fs.repoDoc(repoID).Collection("builds").OrderBy("createdAt", firestore.Desc)
	if branch != "" {
		q = q.Where("branch", "==", branch)
	}
	if commitSHA != "" {
		q = q.Where("commitSha", "==", commitSHA)
	}
	if limit > 0 {
		q = q.Limit(limit)
	}
	iter := q.Documents(ctx)
	defer iter.Stop()

	var list []*BuildRun
	for {
		doc, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			wrapped := fs.wrapError("ListBuildRuns", repoID, err)
			fs.logError(ctx, "ListBuildRuns:iter", wrapped, slog.String("repoId", repoID))
			return nil, wrapped
		}
		var run BuildRun
		if err := doc.DataTo(&run); err != nil {
			wrapped := fs.wrapError("ListBuildRuns:decode", doc.Ref.ID, err)
			fs.logError(ctx, "ListBuildRuns:decode", wrapped, slog.String("repoId", repoID), slog.String("docId", doc.Ref.ID))
			return nil, wrapped
		}
		list = append(list, &run)
	}
	return list, nil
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
	if err != nil {
		wrapped := fs.wrapError("CreatePullRequest", repoID, err)
		fs.logError(ctx, "CreatePullRequest", wrapped, slog.String("repoId", repoID))
		return nil, wrapped
	}
	return created, nil
}

func (fs *FirestoreStore) GetPullRequest(ctx context.Context, repoID string, number int) (*PullRequest, error) {
	numStr := strconv.Itoa(number)
	snap, err := fs.repoDoc(repoID).Collection("pull_requests").Doc(numStr).Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, ErrNotFound
		}
		wrapped := fs.wrapError("GetPullRequest", fmt.Sprintf("%s#%d", repoID, number), err)
		fs.logError(ctx, "GetPullRequest", wrapped, slog.String("repoId", repoID), slog.Int("pr", number))
		return nil, wrapped
	}
	var pr PullRequest
	if err := snap.DataTo(&pr); err != nil {
		wrapped := fs.wrapError("GetPullRequest:decode", fmt.Sprintf("%s#%d", repoID, number), err)
		fs.logError(ctx, "GetPullRequest:decode", wrapped, slog.String("repoId", repoID), slog.Int("pr", number))
		return nil, wrapped
	}
	return &pr, nil
}

func (fs *FirestoreStore) UpdatePullRequest(ctx context.Context, repoID string, pr *PullRequest) error {
	pr.UpdatedAt = time.Now().UTC()
	_, err := fs.repoDoc(repoID).Collection("pull_requests").Doc(strconv.Itoa(pr.Number)).Set(ctx, pr)
	if err != nil {
		wrapped := fs.wrapError("UpdatePullRequest", fmt.Sprintf("%s#%d", repoID, pr.Number), err)
		fs.logError(ctx, "UpdatePullRequest", wrapped, slog.String("repoId", repoID), slog.Int("pr", pr.Number))
		return wrapped
	}
	return nil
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
			wrapped := fs.wrapError("ListPullRequests", repoID, err)
			fs.logError(ctx, "ListPullRequests:iter", wrapped, slog.String("repoId", repoID), slog.String("statusFilter", statusFilter))
			return nil, wrapped
		}
		var pr PullRequest
		if err := doc.DataTo(&pr); err != nil {
			wrapped := fs.wrapError("ListPullRequests:decode", doc.Ref.ID, err)
			fs.logError(ctx, "ListPullRequests:decode", wrapped, slog.String("repoId", repoID), slog.String("docId", doc.Ref.ID))
			return nil, wrapped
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
	if err != nil {
		wrapped := fs.wrapError("UpsertPRReview", fmt.Sprintf("%s#%d:%s", repoID, number, email), err)
		fs.logError(ctx, "UpsertPRReview", wrapped, slog.String("repoId", repoID), slog.Int("pr", number), slog.String("reviewer", email))
		return wrapped
	}
	return nil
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
			wrapped := fs.wrapError("ListPRReviews", fmt.Sprintf("%s#%d", repoID, number), err)
			fs.logError(ctx, "ListPRReviews:iter", wrapped, slog.String("repoId", repoID), slog.Int("pr", number))
			return nil, wrapped
		}
		var rev PRReview
		if err := doc.DataTo(&rev); err != nil {
			wrapped := fs.wrapError("ListPRReviews:decode", doc.Ref.ID, err)
			fs.logError(ctx, "ListPRReviews:decode", wrapped, slog.String("repoId", repoID), slog.Int("pr", number), slog.String("docId", doc.Ref.ID))
			return nil, wrapped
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
	if err != nil {
		wrapped := fs.wrapError("AddPRComment", fmt.Sprintf("%s#%d", repoID, number), err)
		fs.logError(ctx, "AddPRComment", wrapped, slog.String("repoId", repoID), slog.Int("pr", number))
		return wrapped
	}
	return nil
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
			wrapped := fs.wrapError("ListPRComments", fmt.Sprintf("%s#%d", repoID, number), err)
			fs.logError(ctx, "ListPRComments:iter", wrapped, slog.String("repoId", repoID), slog.Int("pr", number))
			return nil, wrapped
		}
		var c PRComment
		if err := doc.DataTo(&c); err != nil {
			wrapped := fs.wrapError("ListPRComments:decode", doc.Ref.ID, err)
			fs.logError(ctx, "ListPRComments:decode", wrapped, slog.String("repoId", repoID), slog.Int("pr", number), slog.String("docId", doc.Ref.ID))
			return nil, wrapped
		}
		list = append(list, &c)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt.Before(list[j].CreatedAt)
	})
	return list, nil
}

// GetUserProfile returns the display profile in `users/{email}` (GITS-32), or ErrNotFound.
func (fs *FirestoreStore) GetUserProfile(ctx context.Context, email string) (*UserProfile, error) {
	clean := strings.ToLower(strings.TrimSpace(email))
	if clean == "" {
		return nil, ErrNotFound
	}
	snap, err := fs.rootCollection("users").Doc(clean).Get(ctx)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, ErrNotFound
		}
		wrapped := fs.wrapError("GetUserProfile", clean, err)
		fs.logError(ctx, "GetUserProfile", wrapped, slog.String("email", clean))
		return nil, wrapped
	}
	var p UserProfile
	if err := snap.DataTo(&p); err != nil {
		wrapped := fs.wrapError("GetUserProfile:decode", clean, err)
		fs.logError(ctx, "GetUserProfile:decode", wrapped, slog.String("email", clean))
		return nil, wrapped
	}
	return &p, nil
}

// SetUserProfile creates or replaces the display profile in `users/{email}` (GITS-32).
func (fs *FirestoreStore) SetUserProfile(ctx context.Context, profile *UserProfile) error {
	email := strings.ToLower(strings.TrimSpace(profile.Email))
	if email == "" {
		return fmt.Errorf("user profile email is required")
	}
	cp := *profile
	cp.Email = email
	if cp.UpdatedAt.IsZero() {
		cp.UpdatedAt = time.Now().UTC()
	}
	if _, err := fs.rootCollection("users").Doc(email).Set(ctx, &cp); err != nil {
		wrapped := fs.wrapError("SetUserProfile", email, err)
		fs.logError(ctx, "SetUserProfile", wrapped, slog.String("email", email))
		return wrapped
	}
	return nil
}
