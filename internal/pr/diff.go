package pr

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/gabihodoroaga/jinko-git-server/internal/store"
)

// DiffResult holds the structured representation of a unified Git diff.
type DiffResult struct {
	Files          []FileDiff `json:"files"`
	TotalFiles     int        `json:"totalFiles"`
	TotalAdditions int        `json:"totalAdditions"`
	TotalDeletions int        `json:"totalDeletions"`
	Raw            string     `json:"raw"`
}

// FileDiff represents the changes to a single file within a diff.
type FileDiff struct {
	OldPath     string     `json:"oldPath"`
	NewPath     string     `json:"newPath"`
	DisplayPath string     `json:"displayPath"`
	IsNew       bool       `json:"isNew"`
	IsDeleted   bool       `json:"isDeleted"`
	IsRenamed   bool       `json:"isRenamed"`
	IsBinary    bool       `json:"isBinary"`
	Additions   int        `json:"additions"`
	Deletions   int        `json:"deletions"`
	Hunks       []DiffHunk `json:"hunks"`
}

// DiffHunk represents a contiguous `@@ -oldStart,oldLines +newStart,newLines @@` block in a file diff.
type DiffHunk struct {
	Header   string     `json:"header"`
	OldStart int        `json:"oldStart"`
	OldLines int        `json:"oldLines"`
	NewStart int        `json:"newStart"`
	NewLines int        `json:"newLines"`
	Lines    []DiffLine `json:"lines"`
}

// DiffLine represents a single line inside a DiffHunk along with any inline PR comments anchored to it.
type DiffLine struct {
	Type     string             `json:"type"`   // "context", "add", "del"
	Prefix   string             `json:"prefix"` // " ", "+", "-"
	Content  string             `json:"content"`
	OldLine  int                `json:"oldLine,omitempty"`
	NewLine  int                `json:"newLine,omitempty"`
	Side     string             `json:"side"` // "LEFT" or "RIGHT"
	AnchorID string             `json:"anchorId"`
	Comments []*store.PRComment `json:"comments,omitempty"`
}

var hunkHeaderRegex = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@(.*)$`)

// ParseUnifiedDiff parses the output of `git diff --no-color` into structured FileDiff, DiffHunk, and DiffLine objects.
func ParseUnifiedDiff(rawDiff string) *DiffResult {
	res := &DiffResult{
		Files: []FileDiff{},
		Raw:   rawDiff,
	}
	if strings.TrimSpace(rawDiff) == "" {
		return res
	}

	lines := strings.Split(rawDiff, "\n")
	var currentFile *FileDiff
	var currentHunk *DiffHunk
	var oldLineNum, newLineNum int

	flushHunk := func() {
		if currentFile != nil && currentHunk != nil {
			currentFile.Hunks = append(currentFile.Hunks, *currentHunk)
			currentHunk = nil
		}
	}
	flushFile := func() {
		flushHunk()
		if currentFile != nil {
			if currentFile.DisplayPath == "" {
				if currentFile.NewPath != "" && currentFile.NewPath != "/dev/null" {
					currentFile.DisplayPath = currentFile.NewPath
				} else {
					currentFile.DisplayPath = currentFile.OldPath
				}
			}
			res.Files = append(res.Files, *currentFile)
			currentFile = nil
		}
	}

	for _, rawLine := range lines {
		line := strings.TrimSuffix(rawLine, "\r")

		if strings.HasPrefix(line, "diff --git ") {
			flushFile()
			parts := strings.Fields(line)
			var oldP, newP string
			if len(parts) >= 4 {
				oldP = strings.TrimPrefix(parts[2], "a/")
				newP = strings.TrimPrefix(parts[3], "b/")
			}
			currentFile = &FileDiff{
				OldPath:     oldP,
				NewPath:     newP,
				DisplayPath: newP,
			}
			continue
		}

		if currentFile == nil {
			continue
		}

		if strings.HasPrefix(line, "new file mode ") {
			currentFile.IsNew = true
			continue
		}
		if strings.HasPrefix(line, "deleted file mode ") {
			currentFile.IsDeleted = true
			continue
		}
		if strings.HasPrefix(line, "rename from ") {
			currentFile.IsRenamed = true
			currentFile.OldPath = strings.TrimPrefix(line, "rename from ")
			continue
		}
		if strings.HasPrefix(line, "rename to ") {
			currentFile.IsRenamed = true
			currentFile.NewPath = strings.TrimPrefix(line, "rename to ")
			currentFile.DisplayPath = currentFile.NewPath
			continue
		}
		if strings.HasPrefix(line, "Binary files ") {
			currentFile.IsBinary = true
			continue
		}
		if strings.HasPrefix(line, "--- ") {
			p := strings.TrimSpace(strings.TrimPrefix(line, "--- "))
			if p == "/dev/null" {
				currentFile.IsNew = true
			} else {
				currentFile.OldPath = strings.TrimPrefix(p, "a/")
			}
			continue
		}
		if strings.HasPrefix(line, "+++ ") {
			p := strings.TrimSpace(strings.TrimPrefix(line, "+++ "))
			if p == "/dev/null" {
				currentFile.IsDeleted = true
				currentFile.DisplayPath = currentFile.OldPath
			} else {
				currentFile.NewPath = strings.TrimPrefix(p, "b/")
				currentFile.DisplayPath = currentFile.NewPath
			}
			continue
		}

		if matches := hunkHeaderRegex.FindStringSubmatch(line); matches != nil {
			flushHunk()
			oldStart, _ := strconv.Atoi(matches[1])
			oldCount := 1
			if matches[2] != "" {
				oldCount, _ = strconv.Atoi(matches[2])
			}
			newStart, _ := strconv.Atoi(matches[3])
			newCount := 1
			if matches[4] != "" {
				newCount, _ = strconv.Atoi(matches[4])
			}
			oldLineNum = oldStart
			newLineNum = newStart
			currentHunk = &DiffHunk{
				Header:   line,
				OldStart: oldStart,
				OldLines: oldCount,
				NewStart: newStart,
				NewLines: newCount,
			}
			continue
		}

		if currentHunk == nil {
			continue
		}

		if strings.HasPrefix(line, `\ No newline at end of file`) {
			continue
		}

		if strings.HasPrefix(line, "+") {
			dl := DiffLine{
				Type:     "add",
				Prefix:   "+",
				Content:  line[1:],
				NewLine:  newLineNum,
				Side:     "RIGHT",
				AnchorID: fmt.Sprintf("%s-RIGHT-%d", sanitizeAnchor(currentFile.DisplayPath), newLineNum),
			}
			currentHunk.Lines = append(currentHunk.Lines, dl)
			currentFile.Additions++
			res.TotalAdditions++
			newLineNum++
		} else if strings.HasPrefix(line, "-") {
			dl := DiffLine{
				Type:     "del",
				Prefix:   "-",
				Content:  line[1:],
				OldLine:  oldLineNum,
				Side:     "LEFT",
				AnchorID: fmt.Sprintf("%s-LEFT-%d", sanitizeAnchor(currentFile.DisplayPath), oldLineNum),
			}
			currentHunk.Lines = append(currentHunk.Lines, dl)
			currentFile.Deletions++
			res.TotalDeletions++
			oldLineNum++
		} else if strings.HasPrefix(line, " ") || line == "" {
			content := line
			if strings.HasPrefix(line, " ") {
				content = line[1:]
			}
			dl := DiffLine{
				Type:     "context",
				Prefix:   " ",
				Content:  content,
				OldLine:  oldLineNum,
				NewLine:  newLineNum,
				Side:     "RIGHT",
				AnchorID: fmt.Sprintf("%s-RIGHT-%d", sanitizeAnchor(currentFile.DisplayPath), newLineNum),
			}
			currentHunk.Lines = append(currentHunk.Lines, dl)
			oldLineNum++
			newLineNum++
		}
	}

	flushFile()
	res.TotalFiles = len(res.Files)
	return res
}

// AttachCommentsToDiff attaches inline diff comments (those with `FilePath != ""` and `Line > 0`)
// to their corresponding DiffLine in `diff`, and returns the remaining general conversation comments.
func AttachCommentsToDiff(diff *DiffResult, comments []*store.PRComment) []*store.PRComment {
	general := []*store.PRComment{}
	if diff == nil {
		if comments == nil {
			return general
		}
		return comments
	}

	type lineKey struct {
		path string
		side string
		line int
	}
	byKey := make(map[lineKey][]*store.PRComment)

	for _, c := range comments {
		if c == nil {
			continue
		}
		cleanPath := strings.TrimPrefix(strings.TrimSpace(c.FilePath), "/")
		if cleanPath == "" || c.Line <= 0 {
			general = append(general, c)
			continue
		}
		side := strings.ToUpper(strings.TrimSpace(c.Side))
		if side != "LEFT" {
			side = "RIGHT"
		}
		k := lineKey{path: cleanPath, side: side, line: c.Line}
		byKey[k] = append(byKey[k], c)
	}

	for fi := range diff.Files {
		f := &diff.Files[fi]
		for hi := range f.Hunks {
			h := &f.Hunks[hi]
			for li := range h.Lines {
				l := &h.Lines[li]
				if l.Side == "LEFT" && l.OldLine > 0 {
					k := lineKey{path: f.DisplayPath, side: "LEFT", line: l.OldLine}
					if matched, ok := byKey[k]; ok {
						l.Comments = append(l.Comments, matched...)
						delete(byKey, k)
					}
				} else if l.NewLine > 0 {
					k := lineKey{path: f.DisplayPath, side: "RIGHT", line: l.NewLine}
					if matched, ok := byKey[k]; ok {
						l.Comments = append(l.Comments, matched...)
						delete(byKey, k)
					}
				}
			}
		}
	}

	// Any inline comments on lines no longer visible in the latest diff still appear in the general timeline.
	for _, leftover := range byKey {
		general = append(general, leftover...)
	}
	return general
}

func sanitizeAnchor(path string) string {
	r := strings.NewReplacer("/", "-", ".", "-", "_", "-")
	return r.Replace(path)
}
