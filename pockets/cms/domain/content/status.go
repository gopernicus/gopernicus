package content

import (
	"strings"
	"unicode"

	"github.com/gopernicus/gopernicus/sdk"
)

// Status is an entry's publication state.
type Status string

const (
	StatusDraft     Status = "draft"
	StatusPublished Status = "published"
)

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	return s == StatusDraft || s == StatusPublished
}

// validate enforces the spine invariants shared by every entry, independent of
// persistence: a title with a letter or digit in any script and a valid status.
func validate(title string, status Status) error {
	if title == "" {
		return sdk.Refuse("title", sdk.CodeRequired, "is required")
	}
	if strings.IndexFunc(title, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
		return sdk.Refuse("title", sdk.CodeInvalidFormat, "must contain at least one letter or digit")
	}
	if !status.Valid() {
		return sdk.Refuse("status", sdk.CodeInvalidFormat, "must be draft or published")
	}
	return nil
}
