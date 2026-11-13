package version

import "strings"

// DefaultVersion is the fallback semantic version when build-time -ldflags are not set.
// Kept in sync with the root VERSION file (verified by unit tests).
const DefaultVersion = "1.3.0"

var (
	// Version is the semantic version (e.g. "1.3.0"), overridden at build time via -ldflags.
	Version = DefaultVersion
	// Commit is the Git commit SHA (e.g. "855047f"), overridden at build time via -ldflags.
	Commit = "dev"
	// BuildTime is the UTC RFC3339 build timestamp, overridden at build time via -ldflags.
	BuildTime = ""
)

// Info describes the running build of jynko Git Server / CLI.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"buildTime,omitempty"`
	BuildID   string `json:"buildId"`
}

// Current returns the normalized build version metadata.
func Current() Info {
	v := strings.TrimPrefix(strings.TrimSpace(Version), "v")
	if v == "" {
		v = DefaultVersion
	}

	c := strings.TrimSpace(Commit)
	if c == "" {
		c = "dev"
	}
	shortCommit := c
	if len(shortCommit) > 12 {
		shortCommit = shortCommit[:12]
	}

	bt := strings.TrimSpace(BuildTime)

	var buildID string
	switch {
	case c != "dev":
		buildID = v + "+" + shortCommit
	case bt != "":
		buildID = v + "+" + bt
	default:
		buildID = v + "-dev"
	}

	return Info{
		Version:   v,
		Commit:    shortCommit,
		BuildTime: bt,
		BuildID:   buildID,
	}
}
