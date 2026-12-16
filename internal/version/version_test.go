package version

import (
	"os"
	"regexp"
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

func TestDockerfileParallelCLIBuildShellContract(t *testing.T) {
	raw, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}
	content := string(raw)

	// Verify LDFLAGS= is terminated by ';' (not chained via '&&' into a '&' background job).
	ldflagsRe := regexp.MustCompile(`(?m)^\s*LDFLAGS="[^"]*"([^\n]*)`)
	ldflagsMatch := ldflagsRe.FindStringSubmatch(content)
	if ldflagsMatch == nil {
		t.Fatal("expected LDFLAGS=... assignment in Dockerfile")
	}
	suffix := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(ldflagsMatch[1]), `\`))
	if !strings.HasPrefix(suffix, ";") {
		t.Fatalf("LDFLAGS= must be terminated by ';' in parent shell, got trailing %q", ldflagsMatch[1])
	}

	// Verify background go build jobs do not use a single multi-argument wait call.
	multiWaitRe := regexp.MustCompile(`wait\s+["']?\$p\d+["']?(?:\s+["']?\$p\d+["']?)+`)
	if loc := multiWaitRe.FindString(content); loc != "" {
		t.Fatalf("multi-argument wait %q ignores earlier PID exit codes in POSIX sh; await each PID individually", loc)
	}

	// Verify every captured background PID variable has its own wait call.
	pidAssignRe := regexp.MustCompile(`&\s*(p\d+)=\$!`)
	pidMatches := pidAssignRe.FindAllStringSubmatch(content, -1)
	if len(pidMatches) == 0 {
		t.Fatal("expected background go build PID captures (& pN=$!) in Dockerfile")
	}
	for _, m := range pidMatches {
		pidVar := m[1]
		singleWaitRe := regexp.MustCompile(`\bwait\s+["']?\$` + regexp.QuoteMeta(pidVar) + `["']?(?:\s*[;&\n]|$)`)
		if !singleWaitRe.MatchString(content) {
			t.Fatalf("background PID %s is not individually awaited with wait \"$%s\"", pidVar, pidVar)
		}
	}
}
