package version

import (
	"os"
	"strings"
	"testing"
)

func TestRootVersionFileMatchesDefaultVersion(t *testing.T) {
	raw, err := os.ReadFile("../../VERSION")
	if err != nil {
		t.Fatalf("read root VERSION file: %v", err)
	}
	got := strings.TrimPrefix(strings.TrimSpace(string(raw)), "v")
	if got == "" {
		t.Fatal("root VERSION file must not be empty")
	}
	if got != DefaultVersion {
		t.Fatalf("root VERSION (%q) != internal/version.DefaultVersion (%q)", got, DefaultVersion)
	}
}

func TestCurrentBuildIDFormatting(t *testing.T) {
	origV, origC, origBT := Version, Commit, BuildTime
	t.Cleanup(func() {
		Version, Commit, BuildTime = origV, origC, origBT
	})

	Version = "v1.3.0"
	Commit = "855047fabcdef1234567890"
	BuildTime = "2026-11-13T22:00:00Z"

	info := Current()
	if info.Version != "1.3.0" {
		t.Fatalf("expected Version 1.3.0, got %q", info.Version)
	}
	if info.Commit != "855047fabcde" {
		t.Fatalf("expected truncated 12-char commit, got %q", info.Commit)
	}
	if info.BuildID != "1.3.0+855047fabcde" {
		t.Fatalf("expected BuildID 1.3.0+855047fabcde, got %q", info.BuildID)
	}

	Commit = "dev"
	BuildTime = ""
	devInfo := Current()
	if devInfo.BuildID != "1.3.0-dev" {
		t.Fatalf("expected BuildID 1.3.0-dev, got %q", devInfo.BuildID)
	}
}
