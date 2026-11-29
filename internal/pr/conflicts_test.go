package pr

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/governance"
	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

func kinds(lines []ConflictLine) string {
	parts := make([]string, len(lines))
	for i, l := range lines {
		k := l.Kind
		if l.Marker != "" {
			k += ":" + l.Marker
		}
		parts[i] = k
	}
	return strings.Join(parts, ",")
}

func TestParseConflictMarkersClassifiesSidesAndAddsContext(t *testing.T) {
	content := strings.Join([]string{
		"l1", "l2", "l3", "l4", "l5",
		"<<<<<<< main",
		"target line",
		"=======",
		"source line A",
		"source line B",
		">>>>>>> feature",
		"l12", "l13", "l14", "l15", "l16",
	}, "\n") + "\n"

	hunks, count := ParseConflictMarkers(content, 2)
	if count != 1 || len(hunks) != 1 {
		t.Fatalf("expected 1 conflict / 1 hunk, got %d / %d", count, len(hunks))
	}
	h := hunks[0]
	if h.StartLine != 4 || h.EndLine != 13 {
		t.Fatalf("hunk range = %d-%d, want 4-13", h.StartLine, h.EndLine)
	}
	want := "context,context,marker:start,target,marker:separator,source,source,marker:end,context,context"
	if got := kinds(h.Lines); got != want {
		t.Fatalf("kinds =\n %s\nwant\n %s", got, want)
	}
	if h.Lines[0].Number != 4 || h.Lines[0].Text != "l4" || h.Lines[3].Text != "target line" {
		t.Fatalf("unexpected line numbering/text: %+v", h.Lines[:4])
	}
}

func TestParseConflictMarkersDiff3MergesNearbyRegionsAndHandlesEdgeCases(t *testing.T) {
	content := strings.Join([]string{
		"<<<<<<< ours",
		"a",
		"||||||| base",
		"b",
		"=======",
		"c",
		">>>>>>> theirs",
		"mid1",
		"mid2",
		"<<<<<<< ours",
		"x",
		"=======",
		">>>>>>> theirs",
		"tail",
	}, "\r\n")
	hunks, count := ParseConflictMarkers(content, 3)
	if count != 2 || len(hunks) != 1 {
		t.Fatalf("expected 2 regions merged into 1 hunk, got %d / %d", count, len(hunks))
	}
	want := "marker:start,target,marker:base,base,marker:separator,source,marker:end,context,context,marker:start,target,marker:separator,marker:end,context"
	if got := kinds(hunks[0].Lines); got != want {
		t.Fatalf("kinds =\n %s\nwant\n %s", got, want)
	}
	if strings.ContainsRune(hunks[0].Lines[1].Text, '\r') {
		t.Fatalf("CR must be stripped from line text")
	}

	// Far-apart regions become separate hunks.
	far := "<<<<<<< a\nx\n=======\ny\n>>>>>>> b\n" + strings.Repeat("ctx\n", 20) + "<<<<<<< a\nx\n=======\ny\n>>>>>>> b\n"
	if hunks, count := ParseConflictMarkers(far, 3); count != 2 || len(hunks) != 2 {
		t.Fatalf("expected 2 separate hunks, got %d regions / %d hunks", count, len(hunks))
	}

	// "=======" outside a conflict is plain content; no markers -> no hunks.
	if hunks, count := ParseConflictMarkers("title\n=======\nbody\n", 3); count != 0 || len(hunks) != 0 {
		t.Fatalf("expected no conflicts, got %d / %d", count, len(hunks))
	}

	// Unterminated conflict extends to EOF.
	if hunks, count := ParseConflictMarkers("<<<<<<< a\nx\n=======\ny", 3); count != 1 || len(hunks) != 1 || hunks[0].EndLine != 4 {
		t.Fatalf("unterminated conflict not handled: %d / %+v", count, hunks)
	}
}

func TestGetPullRequestDetailsReportsConflictFiles(t *testing.T) {
	ctx := context.Background()
	meta := store.NewMemoryStore()
	obj, err := store.NewLocalObjectStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalObjectStorage: %v", err)
	}
	syncMgr, err := store.NewSyncManager(meta, obj, t.TempDir(), 512, 50, 30*time.Second)
	if err != nil {
		t.Fatalf("NewSyncManager: %v", err)
	}
	prSvc := NewService(meta, syncMgr, governance.NewEngine(meta, nil))

	repoID := store.RepoID("acme", "conflicts")
	if err := meta.CreateRepository(ctx, &store.Repository{
		Owner: "acme", Name: "conflicts", OwnerEmail: "owner@company.com",
		Visibility: store.VisibilityPrivate, DefaultBranch: "refs/heads/main",
		AllowMergeCommit: true, DefaultMergeStrategy: store.MergeStrategyMerge,
	}); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	base := "package app\n\nconst A = 1\nconst B = 2\nconst Version = \"v1\"\nconst C = 3\n"
	_, err = syncMgr.WithWriteLockAndFlush(ctx, repoID, "owner@company.com", func(repoDir string, _ *store.Repository) error {
		commitFilesToBareRepo(t, repoDir, "main", map[string]string{"app.go": base, "notes.txt": "keep\n", "README.md": "# R\n"}, "init")
		commitFilesToBareRepo(t, repoDir, "feature/x", map[string]string{
			"app.go":    strings.Replace(base, `"v1"`, `"v2-feature"`, 1),
			"README.md": "# R\nclean change\n",
		}, "feature change")
		commitFilesToBareRepo(t, repoDir, "main", map[string]string{"app.go": strings.Replace(base, `"v1"`, `"v2-main"`, 1)}, "main change")
		return nil
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	pr, err := prSvc.CreatePullRequest(ctx, CreatePRInput{
		RepoID: repoID, AuthorEmail: "owner@company.com", Title: "Conflicting",
		SourceBranch: "feature/x", TargetBranch: "main",
	})
	if err != nil {
		t.Fatalf("CreatePullRequest: %v", err)
	}
	if !pr.HasConflicts {
		t.Fatalf("expected PR to have conflicts")
	}

	details, err := prSvc.GetPullRequestDetails(ctx, repoID, pr.Number)
	if err != nil {
		t.Fatalf("GetPullRequestDetails: %v", err)
	}
	if !details.Readiness.HasConflicts || len(details.Readiness.ConflictFiles) != 1 {
		t.Fatalf("readiness should keep CONFLICT messages: %+v", details.Readiness)
	}
	wantReason := MergeConflictMessage("main", "feature/x")
	foundReason := false
	for _, r := range details.Readiness.BlockedReasons {
		foundReason = foundReason || r == wantReason
	}
	if !foundReason {
		t.Fatalf("blocked reasons should explain how to resolve conflicts, got %v", details.Readiness.BlockedReasons)
	}

	// Merging is refused with the same actionable explanation (GITS-28).
	_, mergeErr := prSvc.MergePullRequest(ctx, MergePRInput{RepoID: repoID, Number: pr.Number, MergerEmail: "owner@company.com", Strategy: "merge"})
	if !errors.Is(mergeErr, ErrMergeBlocked) {
		t.Fatalf("expected ErrMergeBlocked, got %v", mergeErr)
	}
	if !strings.Contains(mergeErr.Error(), "merge it into feature/x, fix the conflicts, then commit and push feature/x again") {
		t.Fatalf("merge error should instruct the user, got %v", mergeErr)
	}
	if len(details.Conflicts) != 1 {
		t.Fatalf("expected exactly 1 conflicted file (README.md merges cleanly), got %+v", details.Conflicts)
	}
	f := details.Conflicts[0]
	if f.Path != "app.go" || f.Status != "Both modified" || f.ConflictCount != 1 || len(f.Hunks) != 1 || f.IsBinary {
		t.Fatalf("unexpected conflict file: %+v", f)
	}
	if len(f.Types) != 1 || f.Types[0] != "contents" {
		t.Fatalf("unexpected conflict types: %v", f.Types)
	}
	var target, source, startMarker, endMarker string
	for _, l := range f.Hunks[0].Lines {
		switch {
		case l.Kind == ConflictLineTarget:
			target = l.Text
		case l.Kind == ConflictLineSource:
			source = l.Text
		case l.Marker == ConflictMarkerStart:
			startMarker = l.Text
		case l.Marker == ConflictMarkerEnd:
			endMarker = l.Text
		}
	}
	if !strings.Contains(target, "v2-main") || !strings.Contains(source, "v2-feature") {
		t.Fatalf("target/source sides wrong: target=%q source=%q", target, source)
	}
	// Markers are relabelled with branch names instead of raw refs / SHAs.
	if startMarker != "<<<<<<< main" || endMarker != ">>>>>>> feature/x" {
		t.Fatalf("markers not relabelled: %q / %q", startMarker, endMarker)
	}
	if strings.Contains(strings.Join(f.Messages, " "), pr.HeadSHA) {
		t.Fatalf("messages must not leak the raw head SHA: %v", f.Messages)
	}
}

func TestMergeConflictMessageInstructsManualResolution(t *testing.T) {
	msg := MergeConflictMessage("refs/heads/dev", "refs/heads/feat/x")
	for _, want := range []string{
		"Merge conflicts with dev must be resolved manually",
		"pull the latest dev",
		"merge it into feat/x",
		"fix the conflicts",
		"commit and push feat/x again",
		"git merge origin/dev",
		"git push origin feat/x",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message %q missing %q", msg, want)
		}
	}
	if strings.Contains(msg, "refs/heads/") {
		t.Fatalf("message must use short branch names: %q", msg)
	}
}
