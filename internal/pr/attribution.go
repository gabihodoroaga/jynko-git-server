package pr

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode"

	"github.com/gabihodoroaga/jynko-git-server/internal/store"
)

// GITS-32: author attribution ("Name <email>") for pull requests, comments, reviews and merges.
//
// Identity providers (IAP, Google OIDC with the `openid email` scopes) only assert an email, so display
// names come from the user's profile (`store.UserProfile`, set by the user) or, for trusted agent
// accounts acting for a person, from the agent's `on_behalf_of` value. Authorization (RBAC, self-approval,
// webhooks actor) always keeps using the authenticated email; attribution is display-only.

// MaxDisplayNameLength bounds stored display names (in runes).
const MaxDisplayNameLength = 100

// Attribution describes who an action is shown as. OnBehalfOfEmail is empty when the authenticated
// user acts for themselves.
type Attribution struct {
	Name            string
	OnBehalfOfEmail string
}

type attributionKey struct{}

// WithAttribution returns a context carrying a (trusted, already validated) on-behalf-of attribution.
func WithAttribution(ctx context.Context, a Attribution) context.Context {
	a.Name = CleanDisplayName(a.Name)
	a.OnBehalfOfEmail = strings.ToLower(strings.TrimSpace(a.OnBehalfOfEmail))
	return context.WithValue(ctx, attributionKey{}, a)
}

func attributionFrom(ctx context.Context) (Attribution, bool) {
	a, ok := ctx.Value(attributionKey{}).(Attribution)
	return a, ok && a.OnBehalfOfEmail != ""
}

// CleanDisplayName trims a display name, drops control characters and angle brackets (which would make
// "Name <email>" ambiguous), collapses whitespace and caps the length.
func CleanDisplayName(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r == '<' || r == '>':
			continue
		case unicode.IsControl(r) || unicode.IsSpace(r):
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	name := strings.Join(strings.Fields(b.String()), " ")
	if runes := []rune(name); len(runes) > MaxDisplayNameLength {
		name = strings.TrimSpace(string(runes[:MaxDisplayNameLength]))
	}
	return name
}

// ErrInvalidPerson is returned by ParsePerson for values that are not "Name <email>" or "email".
var ErrInvalidPerson = errors.New(`expected "Name <email>" or "email"`)

// ParsePerson parses `Name <email>` or a bare `email` (RFC 5322 address syntax) into a cleaned display
// name and a lower-cased email.
func ParsePerson(raw string) (name, email string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", ErrInvalidPerson
	}
	addr, perr := mail.ParseAddress(raw)
	if perr != nil {
		return "", "", fmt.Errorf("%w: %v", ErrInvalidPerson, perr)
	}
	email = strings.ToLower(strings.TrimSpace(addr.Address))
	if !strings.Contains(email, "@") {
		return "", "", ErrInvalidPerson
	}
	return CleanDisplayName(addr.Name), email, nil
}

// FormatPerson renders "Name <email>", or just the email when no distinct name is known.
func FormatPerson(name, email string) string {
	name = CleanDisplayName(name)
	email = strings.TrimSpace(email)
	if name == "" || strings.EqualFold(name, email) {
		return email
	}
	if email == "" {
		return name
	}
	return name + " <" + email + ">"
}

// ProfileName returns the stored display name for email, or "" when none is set.
func (s *Service) ProfileName(ctx context.Context, email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || s.meta == nil {
		return ""
	}
	p, err := s.meta.GetUserProfile(ctx, email)
	if err != nil || p == nil {
		return ""
	}
	return CleanDisplayName(p.Name)
}

// attributeActor resolves how an action by actorEmail is shown: the on-behalf-of person from ctx (with the
// agent-provided name, falling back to that person's profile), or the actor's own profile name.
func (s *Service) attributeActor(ctx context.Context, actorEmail string) (name, onBehalfOfEmail string) {
	if a, ok := attributionFrom(ctx); ok {
		name = a.Name
		if name == "" {
			name = s.ProfileName(ctx, a.OnBehalfOfEmail)
		}
		return name, a.OnBehalfOfEmail
	}
	return s.ProfileName(ctx, actorEmail), ""
}

// displayEmail is the email an action is shown with.
func displayEmail(actorEmail, onBehalfOfEmail string) string {
	if onBehalfOfEmail != "" {
		return onBehalfOfEmail
	}
	return actorEmail
}

// nameCache resolves profile names once per request for read-time back-filling of older records.
type nameCache struct {
	svc   *Service
	names map[string]string
}

func (s *Service) newNameCache() *nameCache { return &nameCache{svc: s, names: map[string]string{}} }

func (c *nameCache) get(ctx context.Context, email string) string {
	key := strings.ToLower(strings.TrimSpace(email))
	if key == "" {
		return ""
	}
	if n, ok := c.names[key]; ok {
		return n
	}
	n := c.svc.ProfileName(ctx, key)
	c.names[key] = n
	return n
}

// FillPullRequestNames fills missing AuthorName / MergedByName from user profiles (records created before
// GITS-32, or before the user set a name). It only changes the in-memory values returned to clients.
func (s *Service) FillPullRequestNames(ctx context.Context, prs ...*store.PullRequest) {
	c := s.newNameCache()
	for _, p := range prs {
		c.fillPR(ctx, p)
	}
}

func (c *nameCache) fillPR(ctx context.Context, p *store.PullRequest) {
	if p == nil {
		return
	}
	if p.AuthorName == "" {
		p.AuthorName = c.get(ctx, displayEmail(p.AuthorEmail, p.OnBehalfOfEmail))
	}
	if p.MergedByName == "" && p.MergedByEmail != "" {
		p.MergedByName = c.get(ctx, displayEmail(p.MergedByEmail, p.MergedOnBehalfOfEmail))
	}
}

func (c *nameCache) fillComments(ctx context.Context, comments []*store.PRComment) {
	for _, cm := range comments {
		if cm != nil && cm.AuthorName == "" {
			cm.AuthorName = c.get(ctx, displayEmail(cm.AuthorEmail, cm.OnBehalfOfEmail))
		}
	}
}

func (c *nameCache) fillReviews(ctx context.Context, reviews []*store.PRReview) {
	for _, r := range reviews {
		if r != nil && r.ReviewerName == "" {
			r.ReviewerName = c.get(ctx, displayEmail(r.ReviewerEmail, r.OnBehalfOfEmail))
		}
	}
}
