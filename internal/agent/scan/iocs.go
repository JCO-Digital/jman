package scan

import (
	"bytes"
	"regexp"
)

// knownIOC is an indicator of a specific, published compromise: a string
// or pattern that only that attack's code carries. The comment above each
// group names the compromise and where its indicators come from.
type knownIOC struct {
	// hint is a lowercase string a match must contain, for a cheap search
	// before re runs.
	hint string
	re   *regexp.Regexp
}

// knownIOCs are the indicators matched in PHP files (rule "known-ioc"
// under suspicious-code) and in page code read from the database.
var knownIOCs = []knownIOC{
	// Popup Maker's notice feed (December 2026): a poisoned notice ran
	// script on every wp-admin page, loaded a second stage from a look-alike
	// of wppopupmaker.com and used the admin's session to upload a backdoor
	// plugin, wp-felody.php, posing as "WP Uploads Manager". Indicators
	// from Wordfence's and others' reports of 2026-12-14.
	{"wpopupmakerr", regexp.MustCompile(`(?i)wpopupmakerr\.`)},
	{"felody", regexp.MustCompile(`(?i)wp-felody`)},
	{"wp uploads manager", regexp.MustCompile(`(?im)Plugin Name:[ \t]*WP Uploads Manager[ \t]*\r?$`)},
}

// knownIOCHints are the lowercase hints of knownIOCs.
var knownIOCHints = func() []string {
	hints := make([]string, len(knownIOCs))
	for i, ioc := range knownIOCs {
		hints[i] = ioc.hint
	}
	return hints
}()

// findKnownIOC returns where b first matches a known indicator, or nil.
func findKnownIOC(b []byte) []int {
	lower := bytes.ToLower(b)
	var first []int
	for _, ioc := range knownIOCs {
		if !bytes.Contains(lower, []byte(ioc.hint)) {
			continue
		}
		if loc := ioc.re.FindIndex(b); loc != nil && (first == nil || loc[0] < first[0]) {
			first = loc
		}
	}
	return first
}
