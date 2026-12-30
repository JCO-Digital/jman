package wpcli

import (
	"strings"
	"testing"
)

// The site's plugins and theme are loaded unless a call skips both; never
// one without the other.
func TestSiteCodeArgs(t *testing.T) {
	fakeWP(t, map[string]string{"*": `echo "$*"`})
	const skipped = "--skip-plugins --skip-themes"
	tests := []struct {
		name string
		opts CliOptions
		skip bool
	}{
		{"default", CliOptions{}, false},
		{"premium updates", CliOptions{PremiumUpdates: true}, false},
		{"skipped", CliOptions{SkipSiteCode: true}, true},
		{"skipped with premium updates", CliOptions{SkipSiteCode: true, PremiumUpdates: true}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := RunWP(tt.opts, "plugin", "list")
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(res.Output, skipped); got != tt.skip {
				t.Errorf("args %q: skips the site's code = %v, want %v", res.Output, got, tt.skip)
			}
			if !tt.skip && strings.Contains(res.Output, "--skip-") {
				t.Errorf("args %q skip something", res.Output)
			}
			if got, want := strings.Contains(res.Output, "WPSEO_Addon_Manager"), tt.opts.PremiumUpdates && !tt.skip; got != want {
				t.Errorf("args %q: premium update checks = %v, want %v", res.Output, got, want)
			}
		})
	}
}

func TestParseCreatedUserID(t *testing.T) {
	for out, want := range map[string]int{
		"42\n":                            42,
		"Notice: x on line 7\n42\n":       42,
		"42\nWelcome email queued.\n":     42,
		"PHP Warning: something failed\n": 0,
		"":                                0,
	} {
		got, err := parseCreatedUserID(out)
		if got != want || (err != nil) != (want == 0) {
			t.Errorf("parseCreatedUserID(%q) = %d, %v; want %d", out, got, err, want)
		}
	}
}
