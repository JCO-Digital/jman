package updatejobs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/viesti"
	"github.com/JCO-Digital/jman/internal/wpcli"
)

// goodMailState is a site that sends through the router as it should.
func goodMailState() *mailState {
	return &mailState{
		router: map[string]viesti.Site{"a": {
			ID: "a", Kind: viesti.KindSite, Source: viesti.SourceJman, Name: "Client", URLs: []string{"https://client.fi"},
			Environment: "production", HasKey: true,
		}},
		sites:        map[string]models.ManagedSite{"a": {ID: "a", Domain: "client.fi", CanWPCLI: true, Environment: "staging"}},
		environments: map[string]string{"a": "production"},
		mail: map[string]models.SiteMailRecord{"a": {Mail: &models.SiteMail{BlogCount: 1, Blogs: []models.SiteMailBlog{{
			URL: "https://www.client.fi/", Plugins: []string{wpcli.ViestiPlugin}, Viesti: &models.SiteMailViesti{Enabled: true, HasKey: true},
		}}}}},
		moved: map[string]models.SiteMailRouter{"a": {}},
	}
}

func TestMailCheckProblems(t *testing.T) {
	router := func(s *mailState, change func(*viesti.Site)) {
		r := s.router["a"]
		change(&r)
		s.router["a"] = r
	}
	blog := func(s *mailState) *models.SiteMailBlog { return &s.mail["a"].Mail.Blogs[0] }
	for name, c := range map[string]struct {
		change func(*mailState)
		want   string // "" is no problem
	}{
		"good":           {func(*mailState) {}, ""},
		"not in router":  {func(s *mailState) { delete(s.router, "a") }, "isn't in the mail router"},
		"disabled":       {func(s *mailState) { router(s, func(r *viesti.Site) { r.Disabled = true }) }, "is disabled in the mail router"},
		"no router key":  {func(s *mailState) { router(s, func(r *viesti.Site) { r.HasKey = false }) }, "has no working key in the mail router"},
		"environment":    {func(s *mailState) { s.environments["a"] = "staging" }, "is staging in jman but production in the mail router"},
		"url":            {func(s *mailState) { blog(s).URL = "https://new.fi" }, "has the URL https://new.fi, but the mail router has https://client.fi"},
		"no site key":    {func(s *mailState) { blog(s).Viesti.HasKey = false }, "has no key on the site"},
		"standby":        {func(s *mailState) { blog(s).Viesti.Enabled = false }, "jcore-viesti is in standby"},
		"inactive":       {func(s *mailState) { blog(s).Plugins, blog(s).Viesti = nil, nil }, "jcore-viesti isn't active"},
		"old read":       {func(s *mailState) { blog(s).Viesti = nil }, ""},
		"old plugin":     {func(s *mailState) { blog(s).Plugins = append(blog(s).Plugins, "smtp2go") }, "another mail plugin is active: smtp2go"},
		"read failed":    {func(s *mailState) { r := s.mail["a"]; r.Error = "ssh:\n timeout"; s.mail["a"] = r }, "couldn't be read: ssh: timeout"},
		"not read":       {func(s *mailState) { delete(s.mail, "a") }, "hasn't been read yet"},
		"gone from jman": {func(s *mailState) { delete(s.sites, "a") }, "is in the mail router, but isn't a live site in jman; disable it in the router if it's gone"},
		"gone, disabled": {func(s *mailState) { delete(s.sites, "a"); router(s, func(r *viesti.Site) { r.Disabled = true }) }, ""},
		"never in jman":  {func(s *mailState) { delete(s.sites, "a"); router(s, func(r *viesti.Site) { r.Source = "manual" }) }, ""},
		"moved by hand":  {func(s *mailState) { delete(s.moved, "a"); router(s, func(r *viesti.Site) { r.HasKey = false }) }, "has no working key in the mail router"},
		"rolled back": {func(s *mailState) {
			delete(s.moved, "a")
			blog(s).Viesti.Enabled = false
			blog(s).Plugins = []string{wpcli.ViestiPlugin, "smtp2go"}
		}, ""},
		"only registered": {func(s *mailState) { delete(s.moved, "a"); delete(s.mail, "a") }, ""},
	} {
		s := goodMailState()
		c.change(s)
		var got string
		if p := s.problems(); len(p) > 0 {
			got = strings.Join(p[0].Problems, "; ")
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func setupMailCheckTest(t *testing.T) (sent *[]string, setNow func(string)) {
	t.Helper()
	setupMailTest(t)
	oldList, oldSlack, oldNow, oldPoll := listMailRouterSites, sendNightlySlack, nightlyNow, nightlyPollPeriod
	t.Cleanup(func() {
		listMailRouterSites, sendNightlySlack, nightlyNow, nightlyPollPeriod = oldList, oldSlack, oldNow, oldPoll
	})
	sent = &[]string{}
	sendNightlySlack = func(msg string) error { *sent = append(*sent, msg); return nil }
	nightlyPollPeriod = 5 * time.Millisecond
	return sent, func(clock string) {
		c, err := time.Parse("15:04", clock)
		if err != nil {
			t.Fatal(err)
		}
		d := time.Now()
		nightlyNow = func() time.Time {
			return time.Date(d.Year(), d.Month(), d.Day(), c.Hour(), c.Minute(), 0, 0, time.Local)
		}
	}
}

func TestMailCheckRunsOnceADay(t *testing.T) {
	sent, setNow := setupMailCheckTest(t)
	listMailRouterSites = func() ([]viesti.Site, error) { return nil, errors.New("no answer") }
	ctx := context.Background()

	setNow("05:55")
	last := runMailCheckIfDue(ctx, time.Time{})
	if len(*sent) != 0 {
		t.Fatalf("ran before the hour: %v", *sent)
	}
	for _, clock := range []string{"06:00", "06:05", "08:55", "12:00"} {
		setNow(clock)
		last = runMailCheckIfDue(ctx, last)
	}
	if len(*sent) != 1 || !strings.Contains((*sent)[0], "couldn't run: no answer") {
		t.Errorf("sent %q", *sent)
	}

	// After a restart, the jobs tell that it has run.
	setNow("06:10")
	oldLatest := latestMailCheckJob
	t.Cleanup(func() { latestMailCheckJob = oldLatest })
	latestMailCheckJob = func() (*models.UpdateJob, error) {
		return &models.UpdateJob{CreatedAt: nightlyNow().Add(-time.Minute)}, nil
	}
	if runMailCheckIfDue(ctx, time.Time{}); len(*sent) != 1 {
		t.Errorf("ran again after a restart: %q", *sent)
	}
	latestMailCheckJob = func() (*models.UpdateJob, error) {
		return &models.UpdateJob{CreatedAt: nightlyNow().AddDate(0, 0, -1)}, nil
	}
	if runMailCheckIfDue(ctx, last.AddDate(0, 0, -1)); len(*sent) != 2 {
		t.Errorf("didn't run the next day: %q", *sent)
	}
}

// The check reads the site again, so an old problem isn't reported and a new
// one is.
func TestMailCheckReadsFirst(t *testing.T) {
	sent, _ := setupMailCheckTest(t)
	if err := db.SaveManagedSite(models.ManagedSite{ID: testSite, Provider: "manual", Domain: "client.fi", IsWordpress: true, CanWPCLI: true,
		SSHHost: "h.example.org", SSHUser: "u", SitePath: "files", Status: "active", Environment: models.SiteEnvironmentProduction}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSiteMailRouter(testSite, models.SiteMailRouter{Replaced: []string{"mailgun"}, SwitchedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	listMailRouterSites = func() ([]viesti.Site, error) {
		return []viesti.Site{
			{ID: testSite, Kind: viesti.KindSite, Source: viesti.SourceJman, URLs: []string{"https://client.fi"}, Environment: "production", HasKey: true},
			{ID: "service", Kind: "service", Source: "manual", Name: "Billing"},
		}, nil
	}
	mail := models.SiteMail{BlogCount: 1, Blogs: []models.SiteMailBlog{{URL: "https://client.fi",
		Plugins: []string{wpcli.ViestiPlugin}, Viesti: &models.SiteMailViesti{Enabled: true, HasKey: true}}}}
	readMailSetup = func(models.CliSite) (models.SiteMail, error) { return mail, nil }
	if err := db.SetSiteMailError(testSite, "an old failure"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := Start(ctx); err != nil {
		t.Fatal(err)
	}

	runMailCheck(ctx)
	if len(*sent) != 0 {
		t.Fatalf("reported a good site: %q", *sent)
	}
	mail.Blogs[0].Plugins = append(mail.Blogs[0].Plugins, "mailgun")
	runMailCheck(ctx)
	if len(*sent) != 1 || !strings.Contains((*sent)[0], "client.fi: another mail plugin is active: mailgun") {
		t.Errorf("sent %q", *sent)
	}
	if job, err := latestMailCheckJob(); err != nil || job == nil || job.Kind != models.UpdateJobKindMailInventory {
		t.Errorf("latest job = %+v, %v", job, err)
	}
}

func TestMailCheckSummaryIsBounded(t *testing.T) {
	msg := mailCheckSummary(make([]models.SiteMailProblem, maxMailCheckLines+3))
	if !strings.Contains(msg, "43 site(s)") || !strings.Contains(msg, "and 3 more") {
		t.Errorf("got %q", msg)
	}
}
