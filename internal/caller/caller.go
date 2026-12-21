// Package caller makes phone calls that read a text aloud: Sinch's Voice
// API, or a fake that only logs. It has no database, so jman-api's paging
// and jman-heartbeat share it (docs/paging.md).
package caller

import (
	"context"
	"fmt"
	"regexp"
	"sync/atomic"

	"github.com/JCO-Digital/jman/internal/verb"
)

// Call is one call to make.
type Call struct {
	// To is the number in E.164 form, e.g. +358401234567.
	To string
	// Text is read aloud when the call is answered.
	Text string
	// Menu asks the person to press 1 to acknowledge or 2 to hear the
	// text again; the keypress comes back in the provider's callback.
	// Without it the text is read twice and the call ends.
	Menu bool
}

// Caller makes calls.
type Caller interface {
	// Name is the provider's name, stored with each call (sinch, fake).
	Name() string
	// Call starts a call and returns the provider's ID for it, which its
	// callbacks name.
	Call(ctx context.Context, c Call) (string, error)
}

// MaxTextLen is the longest text a call reads: Sinch's default limit for
// one text-to-speech message is 600 characters, and the menu's own words
// share it.
const MaxTextLen = 450

var e164 = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)

// ValidNumber reports whether s is a phone number in E.164 form.
func ValidNumber(s string) bool {
	return e164.MatchString(s)
}

// Fake logs calls instead of making them; local-dev and tests use it, and
// jman-api when Sinch isn't configured.
type Fake struct {
	n atomic.Int64
}

// Name implements Caller.
func (f *Fake) Name() string { return "fake" }

// Call implements Caller.
func (f *Fake) Call(_ context.Context, c Call) (string, error) {
	if !ValidNumber(c.To) {
		return "", fmt.Errorf("invalid phone number %q", c.To)
	}
	id := fmt.Sprintf("fake-%d", f.n.Add(1))
	verb.LogPrintf(verb.Normal, "Fake call %s to %s: %s", id, c.To, c.Text)
	return id, nil
}

// Truncate shortens text to MaxTextLen characters.
func Truncate(text string) string {
	r := []rune(text)
	if len(r) <= MaxTextLen {
		return text
	}
	return string(r[:MaxTextLen-3]) + "..."
}
