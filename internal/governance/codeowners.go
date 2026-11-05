package governance

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/gabrielhodoroaga/git-cloud-server/internal/gitserver"
)

// CodeOwnerRule represents a single line in a `CODEOWNERS` file.
type CodeOwnerRule struct {
	Pattern string   `json:"pattern"`
	Owners  []string `json:"owners"` // Normalized lowercase emails or handles
}

// CodeOwnerGroupStatus represents the approval status for a matched `CODEOWNERS` rule on a Pull Request.
type CodeOwnerGroupStatus struct {
	Pattern    string   `json:"pattern"`
	Owners     []string `json:"owners"`
	Files      []string `json:"files"`
	ApprovedBy string   `json:"approvedBy,omitempty"`
	Satisfied  bool     `json:"satisfied"`
}

// CodeOwnersEvaluation summarizes all matched `CODEOWNERS` requirements for a Pull Request.
type CodeOwnersEvaluation struct {
	FoundFile    bool                   `json:"foundFile"`
	Groups       []CodeOwnerGroupStatus `json:"groups"`
	AllSatisfied bool                   `json:"allSatisfied"`
}

// FormatGroupSummary formats a matched rule into a compact string stored on PullRequest.RequiredCodeOwnerGroups
// (e.g. "/internal/auth/** -> sec-lead@company.com, cto@company.com").
func FormatGroupSummary(pattern string, owners []string) string {
	return fmt.Sprintf("%s -> %s", pattern, strings.Join(owners, ", "))
}

// LoadCodeOwners reads `CODEOWNERS`, `.github/CODEOWNERS`, or `docs/CODEOWNERS` from `targetRef` in `repoDir`.
func LoadCodeOwners(ctx context.Context, repoDir, targetRef string) ([]CodeOwnerRule, bool, error) {
	candidates := []string{"CODEOWNERS", ".github/CODEOWNERS", "docs/CODEOWNERS"}
	for _, candidate := range candidates {
		data, err := gitserver.ReadBlob(ctx, repoDir, targetRef, candidate)
		if err == nil {
			return ParseCodeOwners(string(data)), true, nil
		}
	}
	return nil, false, nil
}

// ParseCodeOwners parses the contents of a standard `CODEOWNERS` file into ordered rules.
func ParseCodeOwners(content string) []CodeOwnerRule {
	var rules []CodeOwnerRule
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Strip inline comments.
		if idx := strings.Index(line, " #"); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pattern := fields[0]
		var owners []string
		for _, o := range fields[1:] {
			norm := normalizeOwnerIdentifier(o)
			if norm != "" {
				owners = append(owners, norm)
			}
		}
		if len(owners) > 0 {
			rules = append(rules, CodeOwnerRule{
				Pattern: pattern,
				Owners:  owners,
			})
		}
	}
	return rules
}

func normalizeOwnerIdentifier(owner string) string {
	o := strings.ToLower(strings.TrimSpace(owner))
	// Strip leading '@' when an email address is prefixed with '@' (e.g. "@alice@company.com").
	if strings.HasPrefix(o, "@") && strings.Count(o, "@") >= 2 {
		o = strings.TrimPrefix(o, "@")
	}
	return o
}

// EvaluatePRCodeOwners matches each changed file against the last matching rule in `rules`
// and verifies whether at least one listed owner in each matched rule has approved (`approvedEmails[owner] == true`).
func EvaluatePRCodeOwners(rules []CodeOwnerRule, changedFiles []string, approvedEmails map[string]bool) CodeOwnersEvaluation {
	eval := CodeOwnersEvaluation{
		FoundFile:    len(rules) > 0,
		AllSatisfied: true,
	}
	if len(rules) == 0 || len(changedFiles) == 0 {
		return eval
	}

	// Map rule index -> matched files (preserving rule order).
	matchedFilesByRule := make(map[int][]string)
	var matchedIndices []int

	for _, file := range changedFiles {
		cleanFile := strings.TrimPrefix(strings.TrimSpace(file), "/")
		if cleanFile == "" {
			continue
		}
		lastMatchIdx := -1
		for idx, rule := range rules {
			if matchCodeOwnerPattern(rule.Pattern, cleanFile) {
				lastMatchIdx = idx
			}
		}
		if lastMatchIdx >= 0 {
			if _, seen := matchedFilesByRule[lastMatchIdx]; !seen {
				matchedIndices = append(matchedIndices, lastMatchIdx)
			}
			matchedFilesByRule[lastMatchIdx] = append(matchedFilesByRule[lastMatchIdx], cleanFile)
		}
	}

	normApprovals := make(map[string]bool, len(approvedEmails))
	for email, ok := range approvedEmails {
		if ok {
			norm := normalizeOwnerIdentifier(email)
			normApprovals[norm] = true
			// Also allow matching `@username` shorthand against `username@...` email prefix.
			if atIdx := strings.IndexByte(norm, '@'); atIdx > 0 {
				normApprovals["@"+norm[:atIdx]] = true
				normApprovals[norm[:atIdx]] = true
			}
		}
	}

	for _, idx := range matchedIndices {
		rule := rules[idx]
		status := CodeOwnerGroupStatus{
			Pattern: rule.Pattern,
			Owners:  append([]string(nil), rule.Owners...),
			Files:   matchedFilesByRule[idx],
		}
		for _, owner := range rule.Owners {
			if normApprovals[normalizeOwnerIdentifier(owner)] {
				status.Satisfied = true
				status.ApprovedBy = owner
				break
			}
		}
		if !status.Satisfied {
			eval.AllSatisfied = false
		}
		eval.Groups = append(eval.Groups, status)
	}
	return eval
}

func matchCodeOwnerPattern(pattern, filePath string) bool {
	pattern = strings.TrimSpace(pattern)
	filePath = strings.Trim(filePath, "/")
	if pattern == "" || filePath == "" {
		return false
	}
	if pattern == "*" || pattern == "**" || pattern == "/**" {
		return true
	}

	anchored := strings.HasPrefix(pattern, "/")
	cleanPat := strings.TrimPrefix(pattern, "/")

	// Directory prefix pattern: e.g. "internal/auth/" or "/internal/auth/**"
	if strings.HasSuffix(cleanPat, "/") {
		dirPrefix := strings.TrimSuffix(cleanPat, "/")
		return filePath == dirPrefix || strings.HasPrefix(filePath, dirPrefix+"/")
	}
	if strings.HasSuffix(cleanPat, "/**") {
		dirPrefix := strings.TrimSuffix(cleanPat, "/**")
		return filePath == dirPrefix || strings.HasPrefix(filePath, dirPrefix+"/")
	}
	if strings.HasSuffix(cleanPat, "/*") {
		dirPrefix := strings.TrimSuffix(cleanPat, "/*")
		if !strings.HasPrefix(filePath, dirPrefix+"/") {
			return false
		}
		rem := strings.TrimPrefix(filePath, dirPrefix+"/")
		return !strings.Contains(rem, "/")
	}

	// Unanchored pattern without slash (e.g. "*.go" or "Makefile") matches basename in any folder.
	if !anchored && !strings.Contains(cleanPat, "/") {
		base := path.Base(filePath)
		if ok, err := path.Match(cleanPat, base); err == nil && ok {
			return true
		}
	}

	// Prefix `**/` pattern (e.g. "**/*.sql")
	if strings.HasPrefix(cleanPat, "**/") {
		subPat := strings.TrimPrefix(cleanPat, "**/")
		if ok, err := path.Match(subPat, path.Base(filePath)); err == nil && ok {
			return true
		}
	}

	if ok, err := path.Match(cleanPat, filePath); err == nil && ok {
		return true
	}
	return cleanPat == filePath
}
