package pr

import (
	"bytes"
	"context"
	"regexp"
	"strings"

	"github.com/gabihodoroaga/jynko-git-server/internal/gitserver"
)

// GITS-26: structured merge-conflict details for the pull request page.
//
// `git merge-tree --write-tree` stores the conflicted version of every file in the resulting tree.
// For content conflicts that version contains standard conflict markers, which are parsed into
// hunks (conflict regions plus surrounding context) so the UI can show what each side changed.

const (
	// ConflictContextLines is the number of unchanged lines shown around each conflict region.
	ConflictContextLines = 3
	maxConflictFiles     = 100
	maxConflictBlobBytes = 1 << 20
	maxConflictFileLines = 2000
)

// Conflict line kinds.
const (
	ConflictLineContext = "context"
	ConflictLineMarker  = "marker"
	ConflictLineTarget  = "target"
	ConflictLineBase    = "base"
	ConflictLineSource  = "source"
)

// Conflict marker roles (for ConflictLineMarker lines).
const (
	ConflictMarkerStart     = "start"
	ConflictMarkerBase      = "base"
	ConflictMarkerSeparator = "separator"
	ConflictMarkerEnd       = "end"
)

// ConflictLine is one line of a conflicted file, classified by which side of the conflict it belongs to.
type ConflictLine struct {
	Number int    `json:"number"`
	Kind   string `json:"kind"`
	Marker string `json:"marker,omitempty"`
	Text   string `json:"text"`
}

// ConflictHunk is a contiguous block of conflicted-file lines (one or more conflict regions plus context).
type ConflictHunk struct {
	StartLine int            `json:"startLine"`
	EndLine   int            `json:"endLine"`
	Lines     []ConflictLine `json:"lines"`
}

// ConflictFile describes a single conflicted path in a pull request.
type ConflictFile struct {
	Path          string         `json:"path"`
	Status        string         `json:"status"`
	Types         []string       `json:"types"`
	Messages      []string       `json:"messages"`
	InBase        bool           `json:"inBase"`
	InTarget      bool           `json:"inTarget"`
	InSource      bool           `json:"inSource"`
	IsBinary      bool           `json:"isBinary"`
	Truncated     bool           `json:"truncated"`
	ConflictCount int            `json:"conflictCount"`
	Hunks         []ConflictHunk `json:"hunks"`
}

var (
	reMarkerStart = regexp.MustCompile(`^<{7,}(?:\s.*)?$`)
	reMarkerBase  = regexp.MustCompile(`^\|{7,}(?:\s.*)?$`)
	reMarkerSep   = regexp.MustCompile(`^={7,}$`)
	reMarkerEnd   = regexp.MustCompile(`^>{7,}(?:\s.*)?$`)
)

// ParseConflictMarkers classifies the lines of a conflicted file and groups conflict regions
// (with `context` lines of surrounding context) into hunks. It returns the hunks and the number
// of conflict regions. An unterminated conflict region extends to the end of the file.
func ParseConflictMarkers(content string, context int) ([]ConflictHunk, int) {
	if context < 0 {
		context = 0
	}
	content = strings.TrimSuffix(content, "\n")
	if content == "" {
		return []ConflictHunk{}, 0
	}
	raw := strings.Split(content, "\n")
	lines := make([]ConflictLine, len(raw))

	type region struct{ start, end int }
	var regions []region

	state := "" // "", "target", "base", "source"
	regionStart := -1
	for i, text := range raw {
		text = strings.TrimSuffix(text, "\r")
		ln := ConflictLine{Number: i + 1, Kind: ConflictLineContext, Text: text}
		switch {
		case state == "" && reMarkerStart.MatchString(text):
			ln.Kind, ln.Marker = ConflictLineMarker, ConflictMarkerStart
			state, regionStart = "target", i
		case state == "target" && reMarkerBase.MatchString(text):
			ln.Kind, ln.Marker = ConflictLineMarker, ConflictMarkerBase
			state = "base"
		case (state == "target" || state == "base") && reMarkerSep.MatchString(text):
			ln.Kind, ln.Marker = ConflictLineMarker, ConflictMarkerSeparator
			state = "source"
		case state == "source" && reMarkerEnd.MatchString(text):
			ln.Kind, ln.Marker = ConflictLineMarker, ConflictMarkerEnd
			regions = append(regions, region{regionStart, i})
			state, regionStart = "", -1
		case state == "target":
			ln.Kind = ConflictLineTarget
		case state == "base":
			ln.Kind = ConflictLineBase
		case state == "source":
			ln.Kind = ConflictLineSource
		}
		lines[i] = ln
	}
	if regionStart >= 0 {
		regions = append(regions, region{regionStart, len(raw) - 1})
	}

	hunks := []ConflictHunk{}
	for idx := 0; idx < len(regions); {
		from := max(0, regions[idx].start-context)
		to := min(len(lines)-1, regions[idx].end+context)
		idx++
		// Merge following regions whose context overlaps or touches this hunk.
		for idx < len(regions) && regions[idx].start-context <= to+1 {
			to = min(len(lines)-1, regions[idx].end+context)
			idx++
		}
		hunkLines := make([]ConflictLine, to-from+1)
		copy(hunkLines, lines[from:to+1])
		hunks = append(hunks, ConflictHunk{StartLine: from + 1, EndLine: to + 1, Lines: hunkLines})
	}
	return hunks, len(regions)
}

// conflictStatus summarises which sides still have the file.
func conflictStatus(e gitserver.MergeConflictEntry) string {
	switch {
	case e.InTarget && e.InSource && e.InBase:
		return "Both modified"
	case e.InTarget && e.InSource:
		return "Both added"
	case e.InTarget && !e.InSource && e.InBase:
		return "Deleted in source"
	case e.InSource && !e.InTarget && e.InBase:
		return "Deleted in target"
	default:
		return "Conflict"
	}
}

// BuildConflictFiles turns a conflicting merge-tree result into per-file conflict details.
// `targetRef`/`sourceRef` are the revisions passed to merge-tree; they are replaced by the
// human-friendly `targetLabel`/`sourceLabel` in messages and marker lines.
func BuildConflictFiles(ctx context.Context, repoDir string, res *gitserver.MergeTreeResult, targetRef, sourceRef, targetLabel, sourceLabel string) []ConflictFile {
	files := []ConflictFile{}
	if res == nil || !res.HasConflicts {
		return files
	}
	relabel := strings.NewReplacer(targetRef, targetLabel, sourceRef, sourceLabel)

	for _, e := range res.Conflicts {
		if len(files) >= maxConflictFiles {
			break
		}
		f := ConflictFile{
			Path:     e.Path,
			Status:   conflictStatus(e),
			Types:    append([]string{}, e.Types...),
			Messages: []string{},
			InBase:   e.InBase,
			InTarget: e.InTarget,
			InSource: e.InSource,
			Hunks:    []ConflictHunk{},
		}
		for _, m := range e.Messages {
			f.Messages = append(f.Messages, relabel.Replace(m))
		}
		for _, t := range e.Types {
			if t == "binary" {
				f.IsBinary = true
			}
		}

		if !f.IsBinary && res.TreeSHA != "" {
			if blob, err := gitserver.ReadBlob(ctx, repoDir, res.TreeSHA, e.Path); err == nil {
				switch {
				case bytes.IndexByte(blob, 0) >= 0:
					f.IsBinary = true
				case len(blob) > maxConflictBlobBytes:
					f.Truncated = true
				default:
					hunks, count := ParseConflictMarkers(string(blob), ConflictContextLines)
					f.ConflictCount = count
					total := 0
					for i := range hunks {
						for j := range hunks[i].Lines {
							if hunks[i].Lines[j].Kind == ConflictLineMarker {
								hunks[i].Lines[j].Text = relabel.Replace(hunks[i].Lines[j].Text)
							}
						}
						total += len(hunks[i].Lines)
						if total > maxConflictFileLines {
							f.Truncated = true
							break
						}
						f.Hunks = append(f.Hunks, hunks[i])
					}
				}
			}
		}
		files = append(files, f)
	}
	return files
}
