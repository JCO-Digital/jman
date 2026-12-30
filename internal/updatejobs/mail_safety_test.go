package updatejobs

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/textdiff"
	"github.com/JCO-Digital/jman/internal/wpcli"
)

func TestPHPOlder(t *testing.T) {
	for v, want := range map[string]bool{"7.4": true, "8.1.33": true, "8.2": false, "8.2.0": false, "8.10": false, "10.0": false, "": true, "x": true} {
		if got := phpOlder(v, "8.2"); got != want {
			t.Errorf("phpOlder(%q) = %v", v, got)
		}
	}
}

func TestMailProvisionPHP(t *testing.T) {
	for name, c := range map[string]struct {
		site, cli string
		active    bool
		want      string // in the error, or the note if ok
		ok        bool
	}{
		"new enough":             {site: "8.2", cli: "8.3.1", ok: true},
		"web older than WP-CLI":  {site: "7.4", cli: "8.3.1", want: "runs PHP 7.4"},
		"unknown":                {cli: "8.4.29", want: "doesn't know the site's PHP version (WP-CLI has 8.4.29)", ok: true},
		"unknown, WP-CLI is old": {cli: "8.1.2", want: "WP-CLI runs on PHP 8.1.2"},
		"already active":         {site: "7.4", active: true, ok: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := setupMailTest(t)
			sitePHPVersion = func(string) string { return c.site }
			cliPHPVersion = func(models.CliSite) (string, error) { return c.cli, nil }
			if c.active {
				f.mail.Blogs[0].Plugins = append(f.mail.Blogs[0].Plugins, wpcli.ViestiPlugin)
			}
			for _, p := range []models.MailProvisionPayload{doCheck, doSwitch} {
				r := runMail(t, p)
				if (r.Status == models.UpdateDone) != c.ok || !strings.Contains(r.Note+r.Error, c.want) {
					t.Errorf("%s = %+v", p.Action, r)
				}
			}
			if !c.ok {
				f.assertDone(t)
			}
		})
	}
}

// A site that stops loading must be put back at once.
func TestMailProvisionBrokenSite(t *testing.T) {
	broken := textdiff.Page{Status: 500, Error: "WordPress error page (HTTP 500)"}
	fine := textdiff.Page{Status: 200}
	installed := []string{"register", "install"}
	switched := append(slices.Clone(installed), "code", "enrol", "test", "enable", "deactivate mailgun")
	// breaksAt is a page that breaks when step is done and loads again when
	// the plugin is out.
	breaksAt := func(f *fakeMail, step string) func() textdiff.Page {
		return func() textdiff.Page {
			if slices.Contains(f.done, step) && !slices.Contains(f.done, "take out") {
				return broken
			}
			return fine
		}
	}

	t.Run("after the install", func(t *testing.T) {
		f := setupMailTest(t)
		f.page = breaksAt(f, "install")
		if r := runMail(t, doSwitch); r.Status != models.UpdateFailed || !strings.Contains(r.Error, "stopped loading") || !strings.Contains(r.Error, "loads again. It sends mail as before") {
			t.Errorf("result = %+v", r)
		}
		f.assertDone(t, append(slices.Clone(installed), "take out")...)
	})
	t.Run("after a failed install", func(t *testing.T) {
		f := setupMailTest(t)
		f.page, f.fail["install"] = breaksAt(f, "install"), errors.New("broken install")
		if r := runMail(t, doSwitch); !strings.Contains(r.Error, "broken install") || !strings.Contains(r.Error, "loads again") {
			t.Errorf("result = %+v", r)
		}
		f.assertDone(t, append(slices.Clone(installed), "take out")...)
	})
	t.Run("after the switch", func(t *testing.T) {
		f := setupMailTest(t)
		f.page = breaksAt(f, "enable")
		if r := runMail(t, doSwitch); r.Status != models.UpdateFailed || !strings.Contains(r.Error, "It sends mail as before") {
			t.Errorf("result = %+v", r)
		}
		f.assertDone(t, append(slices.Clone(switched), "take out", "activate mailgun")...)
		if _, ok := movedSite(t); ok {
			t.Error("still recorded as moved")
		}
	})
	t.Run("already on the router", func(t *testing.T) {
		f := setupMailTest(t)
		f.mail.Blogs[0].Plugins, f.mail.Blogs[0].Mailers = []string{wpcli.ViestiPlugin}, nil
		f.status.Enabled = true
		f.page = breaksAt(f, "enable")
		if r := runMail(t, doSwitch); r.Status != models.UpdateFailed || !strings.Contains(r.Error, "left like that") {
			t.Errorf("result = %+v", r)
		}
		if slices.Contains(f.done, "take out") {
			t.Errorf("did %v", f.done)
		}
		if _, ok := movedSite(t); !ok {
			t.Error("no longer recorded as moved")
		}
	})
	t.Run("stays broken", func(t *testing.T) {
		f := setupMailTest(t)
		f.page = func() textdiff.Page {
			if slices.Contains(f.done, "install") {
				return broken
			}
			return fine
		}
		if r := runMail(t, doSwitch); !strings.Contains(r.Error, "check the site now") {
			t.Errorf("result = %+v", r)
		}
	})
	t.Run("a hiccup", func(t *testing.T) {
		f := setupMailTest(t)
		n := 0
		f.page = func() textdiff.Page {
			if n++; n == 2 {
				return textdiff.Page{Error: "timeout"}
			}
			return fine
		}
		if r := runMail(t, doSwitch); r.Status != models.UpdateDone {
			t.Errorf("result = %+v", r)
		}
	})
	t.Run("broken before", func(t *testing.T) {
		f := setupMailTest(t)
		f.page = func() textdiff.Page { return broken }
		if r := runMail(t, doSwitch); !strings.Contains(r.Error, "fix that first") {
			t.Errorf("result = %+v", r)
		}
		f.assertDone(t)
	})
	for name, p := range map[string]textdiff.Page{"bot check": {Status: 403, Error: "HTTP 403"}, "unreachable": {Error: "no such host"}} {
		t.Run(name, func(t *testing.T) {
			f := setupMailTest(t)
			f.page = func() textdiff.Page { return p }
			if r := runMail(t, doSwitch); r.Status != models.UpdateDone || !strings.Contains(r.Note, "can't check that the site loads") {
				t.Errorf("result = %+v", r)
			}
			f.assertDone(t, switched...)
		})
	}
}

// The plugin can be deactivated by hand, as when it broke the site.
func TestMailRollbackInactivePlugin(t *testing.T) {
	f := setupMailTest(t)
	if r := runMail(t, doSwitch); r.Status != models.UpdateDone {
		t.Fatalf("switch = %+v", r)
	}
	f.done = nil
	f.mail.Blogs[0].Plugins = []string{"woocommerce"}
	if r := runMail(t, doRollback); r.Status != models.UpdateDone {
		t.Errorf("rollback = %+v", r)
	}
	f.assertDone(t, "activate mailgun")
	if _, ok := movedSite(t); ok {
		t.Error("still recorded as moved")
	}
}
