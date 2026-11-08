package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"cloud.google.com/go/firestore"
	"github.com/gabihodoroaga/jynko-git-server/internal/logging"
	"google.golang.org/api/iterator"
)

func main() {
	var (
		projectID    = flag.String("project", os.Getenv("GCP_PROJECT_ID"), "Google Cloud Project ID (required)")
		databaseID   = flag.String("database", "(default)", "Firestore database ID")
		fromCol      = flag.String("from", "repositories", "Source root collection name")
		toCol        = flag.String("to", "jg-dev-repositories", "Target root collection name")
		dryRun       = flag.Bool("dry-run", false, "Log documents that would be copied without writing")
		deleteSource = flag.Bool("delete-source", false, "Delete source documents after copying")
	)
	flag.Parse()

	logging.InitDefault(*projectID, slog.LevelInfo)
	ctx := context.Background()

	if strings.TrimSpace(*projectID) == "" {
		slog.ErrorContext(ctx, "missing -project flag or GCP_PROJECT_ID environment variable")
		os.Exit(1)
	}
	if strings.TrimSpace(*fromCol) == "" || strings.TrimSpace(*toCol) == "" || *fromCol == *toCol {
		slog.ErrorContext(ctx, "-from and -to must be non-empty and different",
			slog.String("from", *fromCol),
			slog.String("to", *toCol),
		)
		os.Exit(1)
	}

	var (
		client *firestore.Client
		err    error
	)
	if *databaseID == "" || *databaseID == "(default)" {
		client, err = firestore.NewClient(ctx, *projectID)
	} else {
		client, err = firestore.NewClientWithDatabase(ctx, *projectID, *databaseID)
	}
	if err != nil {
		slog.ErrorContext(ctx, "failed to create Firestore client", slog.Any("error", err))
		os.Exit(1)
	}
	defer client.Close()

	slog.InfoContext(ctx, "starting recursive Firestore collection copy",
		slog.String("project", *projectID),
		slog.String("database", *databaseID),
		slog.String("from", *fromCol),
		slog.String("to", *toCol),
		slog.Bool("dryRun", *dryRun),
		slog.Bool("deleteSource", *deleteSource),
	)

	copiedCount, err := copyCollectionRecursive(
		ctx,
		client.Collection(*fromCol),
		client.Collection(*toCol),
		*dryRun,
		*deleteSource,
	)
	if err != nil {
		slog.ErrorContext(ctx, "collection migration failed", slog.Any("error", err))
		os.Exit(1)
	}

	slog.InfoContext(ctx, "collection migration completed successfully",
		slog.Int("totalDocumentsCopied", copiedCount),
		slog.String("from", *fromCol),
		slog.String("to", *toCol),
	)
}

func copyCollectionRecursive(
	ctx context.Context,
	srcCol *firestore.CollectionRef,
	dstCol *firestore.CollectionRef,
	dryRun bool,
	deleteSource bool,
) (int, error) {
	iter := srcCol.Documents(ctx)
	defer iter.Stop()

	total := 0
	for {
		docSnap, err := iter.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return total, fmt.Errorf("iterate collection %s: %w", srcCol.Path, err)
		}

		dstDoc := dstCol.Doc(docSnap.Ref.ID)
		slog.InfoContext(ctx, "copying document",
			slog.String("sourceDoc", docSnap.Ref.ID),
			slog.String("targetCol", dstCol.ID),
			slog.Bool("dryRun", dryRun),
		)

		if !dryRun {
			if _, err := dstDoc.Set(ctx, docSnap.Data()); err != nil {
				return total, fmt.Errorf("write target doc %s: %w", dstDoc.Path, err)
			}
		}
		total++

		// Recursively copy all nested subcollections (refs, collaborators, pull_requests, reviews, comments, etc.)
		subIter := docSnap.Ref.Collections(ctx)
		for {
			subCol, err := subIter.Next()
			if errors.Is(err, iterator.Done) {
				break
			}
			if err != nil {
				return total, fmt.Errorf("list subcollections of %s: %w", docSnap.Ref.Path, err)
			}
			subCopied, err := copyCollectionRecursive(
				ctx,
				subCol,
				dstDoc.Collection(subCol.ID),
				dryRun,
				deleteSource,
			)
			if err != nil {
				return total, err
			}
			total += subCopied
		}

		if deleteSource && !dryRun {
			if _, err := docSnap.Ref.Delete(ctx); err != nil {
				return total, fmt.Errorf("delete source doc %s: %w", docSnap.Ref.Path, err)
			}
		}
	}

	return total, nil
}
