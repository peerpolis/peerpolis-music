package metadata

import (
	"strings"
	"time"
	"unicode"
)

// SearchQueryClass groups user search input by the query form that providers
// can actually match. It is provider-agnostic and computed in Go so QML never
// rewrites user text.
type SearchQueryClass int

const (
	// SearchQueryNormal is free-text input that must keep raw-query semantics
	// (plain words, multi-token phrases, hyphen-only single tokens).
	SearchQueryNormal SearchQueryClass = iota
	// SearchQueryNameLike is a short or strongly-punctuated single-token input
	// (e.g. "M", "U2", "AC/DC", "C++", "M.I.A.") that benefits from a
	// field-targeted quoted query.
	SearchQueryNameLike
	// SearchQuerySymbolOnly has no letters or digits at all (e.g. "@", "!!!").
	SearchQuerySymbolOnly
)

// String renders the class for tests/logs.
func (c SearchQueryClass) String() string {
	switch c {
	case SearchQueryNameLike:
		return "name_like"
	case SearchQuerySymbolOnly:
		return "symbol_only"
	default:
		return "normal"
	}
}

// MBEntity identifies a MusicBrainz search endpoint.
type MBEntity int

const (
	MBEntityArtist MBEntity = iota
	MBEntityReleaseGroup
	MBEntityRecording
)

// searchQueryStrongPunct lists punctuation that makes a single token name-like.
const searchQueryStrongPunct = "@/+.!()#&"

// searchQueryEscapeChars lists characters escaped in unquoted free-text
// Lucene queries. Hyphen and slash are intentionally absent so ordinary names
// such as "Jay-Z" and existing raw-query behavior stay byte-identical.
const searchQueryEscapeChars = "+\"()[]{}^~*?:!\\&|"

// SearchQueryPlan is the Go-owned interpretation of one user search string.
type SearchQueryPlan struct {
	Raw         string
	Class       SearchQueryClass
	IndexerTerm string // punctuation -> space; "" when no alnum remains
	HasPunct    bool
	StrongPunct bool
	TokenCount  int
	AlnumRunes  int
}

// BuildSearchQueryPlan classifies a user search string. The input is never
// rewritten: the plan only selects provider query forms.
func BuildSearchQueryPlan(raw string) SearchQueryPlan {
	trimmed := strings.TrimSpace(raw)
	plan := SearchQueryPlan{Raw: trimmed}
	if trimmed == "" {
		return plan
	}
	plan.TokenCount = len(strings.Fields(trimmed))
	for _, r := range trimmed {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			plan.AlnumRunes++
		case unicode.IsSpace(r):
			// whitespace is not punctuation
		default:
			plan.HasPunct = true
			if strings.ContainsRune(searchQueryStrongPunct, r) {
				plan.StrongPunct = true
			}
		}
	}
	plan.IndexerTerm = NormalizeSearchTerm(trimmed)
	switch {
	case plan.AlnumRunes == 0:
		plan.Class = SearchQuerySymbolOnly
	case plan.AlnumRunes <= 2:
		plan.Class = SearchQueryNameLike
	case plan.TokenCount == 1 && plan.StrongPunct:
		plan.Class = SearchQueryNameLike
	default:
		plan.Class = SearchQueryNormal
	}
	return plan
}

// NormalizeSearchTerm converts an arbitrary display string into a plain
// letter/digit term for external indexers and addons. Case is preserved.
func NormalizeSearchTerm(raw string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range strings.TrimSpace(raw) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevSpace = false
			continue
		}
		if b.Len() > 0 && !prevSpace {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// MBQuery returns the primary Lucene query for an entity endpoint.
func (p SearchQueryPlan) MBQuery(entity MBEntity) string {
	raw := strings.TrimSpace(p.Raw)
	if raw == "" {
		return ""
	}
	switch p.Class {
	case SearchQuerySymbolOnly, SearchQueryNameLike:
		return "artist:" + QuoteLucenePhrase(raw)
	default:
		return EscapeLuceneTerm(raw)
	}
}

// MBArtistFallback returns the single allowed fallback for the artist endpoint,
// or "" when the class does not need one.
func (p SearchQueryPlan) MBArtistFallback() string {
	raw := strings.TrimSpace(p.Raw)
	if raw == "" {
		return ""
	}
	switch p.Class {
	case SearchQuerySymbolOnly:
		return "alias:" + QuoteLucenePhrase(raw)
	case SearchQueryNameLike:
		if p.StrongPunct {
			return EscapeLuceneTerm(raw)
		}
	}
	return ""
}

// VariantTTL returns a shorter cache TTL for non-normal query forms so a
// provider miss is retried quickly, while keeping the historical TTL for
// ordinary searches.
func (p SearchQueryPlan) VariantTTL(normal time.Duration) time.Duration {
	if p.Class == SearchQueryNormal {
		return normal
	}
	return 24 * time.Hour
}

// QuoteLucenePhrase wraps s in a Lucene phrase query. Inside a phrase only
// backslash and double quote are special; everything else (including @, /, +,
// parentheses) is literal.
func QuoteLucenePhrase(s string) string {
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

// EscapeLuceneTerm escapes only characters that can break an unquoted Lucene
// query. Hyphen and slash are intentionally left as-is to preserve current
// semantics for names such as "Jay-Z" and "AC/DC".
func EscapeLuceneTerm(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(searchQueryEscapeChars, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
