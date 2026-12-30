package updatejobs

import (
	"errors"
	"slices"
	"testing"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/viesti"
)

var overviewDomains = []viesti.Domain{
	{Domain: "client.fi", Provider: "smtp2go", Active: true, Verified: true},
	{Domain: "other.fi", Provider: "mailgun", Active: true, Verified: true},
	{Domain: "off.fi", Provider: "mailgun", Verified: true},
	{Domain: "shared.fi", Provider: "smtp2go", Active: true, Verified: true, Shared: true},
}

func TestMailOverviewMovedSite(t *testing.T) {
	s := goodMailState()
	r := s.router["a"]
	r.Domains, r.DefaultFrom, r.Policy = []string{"client.fi"}, `"Client" <info@client.fi>`, viesti.PolicyLog
	s.router["a"] = r
	s.mail["a"].Mail.Blogs[0].Senders = []models.SiteMailSender{
		{Source: "wordpress", Address: "wordpress@www.client.fi"},
		{Source: "gravityforms", Address: "form@client.fi"},
		{Source: "gravityforms", Address: "form@client.fi"},
	}
	o := s.overview("a", overviewDomains, true)
	if o.SendsWith != models.SendsWithRouter || o.Provider != "smtp2go" || o.DefaultFrom != r.DefaultFrom || o.Environment != "production" {
		t.Errorf("overview = %+v", o)
	}
	if len(o.Problems) != 0 || len(o.Blockers) != 0 {
		t.Errorf("problems %v, blockers %v", o.Problems, o.Blockers)
	}
	if len(o.Senders) != 2 || o.Senders[0].Outcome != models.SenderDefault || o.Senders[1].Outcome != models.SenderKept {
		t.Errorf("senders = %+v", o.Senders)
	}

	delete(s.router, "a")
	if o := s.overview("a", nil, true); len(o.Problems) == 0 {
		t.Error("a moved site that isn't in the router has no problem")
	}
	if o := s.overview("a", nil, false); len(o.Problems) != 0 || o.SendsWith != models.SendsWithRouter {
		t.Errorf("without the router's answer: %+v", o)
	}
}

func TestMailOverviewSiteWithPlugin(t *testing.T) {
	site := func(change func(*models.SiteMail)) models.SiteMailOverview {
		s := goodMailState()
		s.router, s.moved = nil, nil
		mail := &models.SiteMail{BlogCount: 1, Blogs: []models.SiteMailBlog{{
			URL: "https://client.fi", Plugins: []string{"mailgun"},
			Mailers: []models.SiteMailer{{Plugin: "mailgun", Enabled: true}},
			Senders: []models.SiteMailSender{{Source: "mailgun", Address: "info@client.fi"}},
		}}}
		change(mail)
		s.mail["a"] = models.SiteMailRecord{Mail: mail}
		return s.overview("a", overviewDomains, true)
	}
	o := site(func(*models.SiteMail) {})
	if o.SendsWith != "mailgun" || o.Provider != "mailgun" || o.DefaultFrom != "info@client.fi" || o.Blockers != nil || o.Senders[0].Outcome != "" {
		t.Errorf("mailgun: %+v", o)
	}
	if o := site(func(m *models.SiteMail) { m.Blogs[0].Mailers[0].Enabled = false }); o.SendsWith != models.SendsWithWordPress || o.Provider != "" {
		t.Errorf("turned off: %+v", o)
	}
	o = site(func(m *models.SiteMail) { m.Multisite, m.Blogs[0].Plugins = true, []string{"wp-mail-smtp"} })
	if o.SendsWith != "wp-mail-smtp" || len(o.Blockers) != 2 {
		t.Errorf("multisite with another plugin: %+v", o)
	}
}

func TestSenderOutcome(t *testing.T) {
	for _, c := range []struct{ source, address, env, policy, want string }{
		{"gravityforms", "a@client.fi", "production", "log", models.SenderKept},
		{"gravityforms", "a@shared.fi", "production", "reject", models.SenderKept},
		{"gravityforms", "a@other.fi", "production", "log", models.SenderUnlisted},
		{"gravityforms", "a@off.fi", "production", "log", models.SenderReplaced},
		{"gravityforms", "a@unknown.fi", "production", "log", models.SenderReplaced},
		{"gravityforms", "a@other.fi", "production", "rewrite", models.SenderReplaced},
		{"gravityforms", "a@other.fi", "production", "reject", models.SenderRejected},
		{"gravityforms", "{Email:3}", "production", "log", models.SenderReplaced},
		{"wordpress", "wordpress@client.fi", "production", "reject", models.SenderDefault},
		{"gravityforms", "a@client.fi", "staging", "rewrite", models.SenderStaging},
	} {
		reg := viesti.Site{Domains: []string{"client.fi"}, DefaultFrom: "info@client.fi", Environment: c.env, Policy: c.policy}
		if got := senderOutcome(models.SiteMailSender{Source: c.source, Address: c.address}, reg, overviewDomains); got != c.want {
			t.Errorf("%+v: got %s", c, got)
		}
	}
}

func TestMailOverviewWithoutRouter(t *testing.T) {
	setupMailCheckTest(t)
	for _, id := range []string{"s1", "s2"} {
		if err := db.SaveManagedSite(models.ManagedSite{ID: id, Provider: "manual", Domain: id + ".fi", IsWordpress: true, CanWPCLI: true, Status: "deployed"}); err != nil {
			t.Fatal(err)
		}
	}
	listMailRouterSites = func() ([]viesti.Site, error) { return nil, errors.New("no answer") }
	o, err := MailOverview("")
	if err != nil {
		t.Fatal(err)
	}
	if o.RouterError != "no answer" || len(o.Sites) < 2 || o.Domains == nil || len(o.Problems) != 0 {
		t.Errorf("overview = %+v", o)
	}

	old := listMailRouterDomains
	t.Cleanup(func() { listMailRouterDomains = old })
	listMailRouterSites = func() ([]viesti.Site, error) { return []viesti.Site{{ID: "x", Domains: []string{"other.fi"}}}, nil }
	listMailRouterDomains = func() ([]viesti.Domain, error) { return slices.Clone(overviewDomains), nil }
	id := o.Sites[0].SiteID
	if o, err = MailOverview(id); err != nil || len(o.Sites) != 1 || o.Sites[0].SiteID != id || o.RouterError != "" {
		t.Fatalf("one site: %+v, %v", o, err)
	}
	if o.Domains[2].Domain != "other.fi" || len(o.Domains) != 4 || !o.Domains[3].Shared {
		t.Errorf("domains = %+v", o.Domains)
	}
}
