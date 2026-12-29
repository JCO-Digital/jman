package models

import (
	"slices"
	"testing"
)

func TestSiteMailSenderDomain(t *testing.T) {
	for address, want := range map[string]string{
		"shop@Example.com":                     "example.com",
		"Shop <shop@example.com>":              "example.com",
		"[_site_title] <wordpress@example.fi>": "example.fi",
		"{Email:3}":                            "",
		"[your-name] <[your-email]>":           "",
		"info@{domain}":                        "",
		"nobody":                               "",
	} {
		if got := (SiteMailSender{Address: address}).Domain(); got != want {
			t.Errorf("%q: got %q, want %q", address, got, want)
		}
	}
}

func TestSiteMailSummary(t *testing.T) {
	senders := []SiteMailSender{
		{Source: "wordpress", Address: "wordpress@site.fi"},
		{Source: "mailgun", Address: "info@client.fi"},
		{Source: "gravityforms", Address: "forms@other.fi"},
		{Source: "gravityforms", Address: "{Email:3}"},
	}
	cases := []struct {
		name    string
		mailers []SiteMailer
		domains []string
		notes   []string
	}{
		{"plugin replaces the default", []SiteMailer{{Plugin: "mailgun", Enabled: true, HasKey: true}},
			[]string{"client.fi", "other.fi"}, []string{"gravityforms sends as the visitor"}},
		{"forced address replaces all", []SiteMailer{{Plugin: "mailgun", Enabled: true, HasKey: true, ForceFrom: true}},
			[]string{"client.fi"}, []string{"gravityforms sends as the visitor"}},
		{"plugin turned off", []SiteMailer{{Plugin: "mailgun"}},
			[]string{"other.fi", "site.fi"}, []string{"mailgun is turned off", "gravityforms sends as the visitor"}},
		{"plugin without its own address", []SiteMailer{{Plugin: "smtp2go", Enabled: true, ForceFrom: true}},
			[]string{"client.fi", "other.fi", "site.fi"}, []string{"smtp2go has no key", "gravityforms sends as the visitor"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := SiteMail{BlogCount: 1, Blogs: []SiteMailBlog{{Mailers: c.mailers, Senders: senders}}}
			if got := m.SenderDomains(); !slices.Equal(got, c.domains) {
				t.Errorf("domains = %v, want %v", got, c.domains)
			}
			if got := m.Notes(); !slices.Equal(got, c.notes) {
				t.Errorf("notes = %q, want %q", got, c.notes)
			}
		})
	}
}

func TestSiteMailPlugins(t *testing.T) {
	m := SiteMail{BlogCount: 3, Code: []string{"mu-plugins/x.php"}, Blogs: []SiteMailBlog{
		{Plugins: []string{"two-factor", "smtp2go", "akismet"}},
		{Plugins: []string{"mailgun", "smtp2go", "acme-2fa-login"}},
	}}
	if got := m.MailPlugins(); !slices.Equal(got, []string{"mailgun", "smtp2go"}) {
		t.Errorf("mail plugins = %v", got)
	}
	if got := m.TwoFactorPlugins(); !slices.Equal(got, []string{"acme-2fa-login", "two-factor"}) {
		t.Errorf("2FA plugins = %v", got)
	}
	want := []string{"several mail plugins", "check 2FA in acme-2fa-login", "not every site of the network was read", "own code sets the sender or mailer"}
	if got := m.Notes(); !slices.Equal(got, want) {
		t.Errorf("notes = %q", got)
	}
}
