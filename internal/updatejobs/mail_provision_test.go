package updatejobs

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/textdiff"
	"github.com/JCO-Digital/jman/internal/viesti"
	"github.com/JCO-Digital/jman/internal/wpcli"
)

const testCode = "vie_one-time-secret"

// fakeMail is a site and a router. fail makes a step fail; done lists what
// changed, in order.
type fakeMail struct {
	mail    models.SiteMail
	env     models.SiteEnvironmentType
	routes  []viesti.Domain
	known   *viesti.Site
	saved   viesti.SiteChange
	enabled bool
	status  wpcli.ViestiStatus
	fail    map[string]error
	done    []string
	// page answers each front page request, nil for a page that loads.
	page func() textdiff.Page
}

func (f *fakeMail) step(name string) error { f.done = append(f.done, name); return f.fail[name] }

func (f *fakeMail) Domains() ([]viesti.Domain, error) { return f.routes, f.fail["domains"] }
func (f *fakeMail) Site(string) (*viesti.Site, error) {
	if f.known == nil {
		return nil, viesti.ErrNotFound
	}
	return f.known, nil
}
func (f *fakeMail) SaveSite(_ string, c viesti.SiteChange) error {
	f.saved = c
	return f.step("register")
}
func (f *fakeMail) EnrolmentCode(string) (string, error) { return testCode, f.step("code") }

func setupMailTest(t *testing.T) *fakeMail {
	t.Helper()
	setupRunnerTest(t)
	f := &fakeMail{
		env:    models.SiteEnvironmentProduction,
		routes: []viesti.Domain{{Domain: "client.fi", Active: true, Verified: true}, {Domain: "old.fi", Active: true}},
		mail: models.SiteMail{BlogCount: 1, Blogs: []models.SiteMailBlog{{
			URL: "https://client.fi", Plugins: []string{"mailgun", "woocommerce"},
			Mailers: []models.SiteMailer{{Plugin: "mailgun", Enabled: true, HasKey: true}},
			Senders: []models.SiteMailSender{
				{Source: "wordpress", Address: "wordpress@client.fi"},
				{Source: "mailgun", Address: "Info@Client.fi", Name: "Client, Oy"},
				{Source: "woocommerce", Address: "shop@old.fi"},
			},
		}}},
		fail: map[string]error{},
	}
	oldClient, oldRun, oldStatus, oldSwitch, oldEnv, oldRead := mailRouterClient, runViesti, readViestiStatus, switchPlugins, siteEnvironment, readMailSetup
	t.Cleanup(func() {
		mailRouterClient, runViesti, readViestiStatus, switchPlugins, siteEnvironment, readMailSetup = oldClient, oldRun, oldStatus, oldSwitch, oldEnv, oldRead
	})
	oldFetch, oldHeaders, oldTakeOut, oldWait := fetchPage, textDiffHeaders, deactivateViesti, loadRetryWait
	t.Cleanup(func() {
		fetchPage, textDiffHeaders, deactivateViesti, loadRetryWait = oldFetch, oldHeaders, oldTakeOut, oldWait
	})
	loadRetryWait = 0
	textDiffHeaders = func(string, string) map[string]string { return nil }
	fetchPage = func(url string, _ map[string]string) textdiff.Page {
		if url != "https://client.fi" {
			t.Errorf("fetched %q", url)
		}
		if f.page == nil {
			return textdiff.Page{Status: 200}
		}
		return f.page()
	}
	deactivateViesti = func(models.CliSite, *[]models.WPCLICall) error { return f.step("take out") }
	mailRouterClient = func() (mailRouter, string, error) { return f, "https://router.test", nil }
	siteEnvironment = func(string) (models.SiteEnvironmentType, error) { return f.env, nil }
	readMailSetup = func(models.CliSite) (models.SiteMail, error) { return f.mail, nil }
	installPlugin = func(_ models.CliSite, source string, activate bool, _ *[]models.WPCLICall) (bool, error) {
		if source != wpcli.ViestiPluginURL || !activate {
			t.Errorf("installed %q, activate %v", source, activate)
		}
		return true, f.step("install")
	}
	readViestiStatus = func(models.CliSite, *[]models.WPCLICall) (wpcli.ViestiStatus, error) {
		s := f.status
		s.Enabled = s.Enabled || f.enabled
		s.Connected = s.Connected || slices.Contains(f.done, "enrol")
		return s, f.fail["status"]
	}
	runViesti = func(_ models.CliSite, rec *[]models.WPCLICall, args ...string) (string, error) {
		err := f.step(args[0])
		call := models.WPCLICall{Args: slices.Clone(args), Stdout: "ran " + strings.Join(args, " ")}
		if err != nil {
			call.Error = err.Error()
		}
		*rec = append(*rec, call)
		if err == nil && (args[0] == "enable" || args[0] == "disable") {
			f.enabled = args[0] == "enable"
		}
		return "", err
	}
	switchPlugins = func(_ models.CliSite, action string, plugins []string, _ *[]models.WPCLICall) error {
		if len(plugins) == 0 {
			return nil
		}
		return f.step(action + " " + strings.Join(plugins, "+"))
	}
	return f
}

func runMail(t *testing.T, p models.MailProvisionPayload) models.UpdateResult {
	t.Helper()
	if p.TestTo == "" {
		p.TestTo = "test@jco.fi"
	}
	job := createJob(t, models.NewUpdateJob(models.UpdateJobKindMailProvision, "", p))
	run(job)
	stored := storedJob(t, job.ID)
	ledger, err := db.GetSiteUpdateLedger(testSite)
	if err != nil {
		t.Fatal(err)
	}
	all, _ := json.Marshal([]any{stored, ledger})
	if strings.Contains(string(all), testCode) {
		t.Errorf("the one-time code was stored: %s", all)
	}
	for _, c := range stored.Calls {
		if c.Args[0] == "enrol" && c.Args[1] != "[one-time code]" {
			t.Errorf("enrol call = %+v", c)
		}
	}
	if len(stored.Results) != 1 {
		t.Fatalf("job = %+v", stored)
	}
	return stored.Results[0]
}

func (f *fakeMail) assertDone(t *testing.T, want ...string) {
	t.Helper()
	if strings.Join(f.done, ", ") != strings.Join(want, ", ") {
		t.Errorf("did  %v\nwant %v", f.done, want)
	}
}

func movedSite(t *testing.T) (models.SiteMailRouter, bool) {
	t.Helper()
	all, err := db.GetAllSiteMailRouters()
	if err != nil {
		t.Fatal(err)
	}
	r, ok := all[testSite]
	return r, ok
}

var (
	doCheck    = models.MailProvisionPayload{Action: models.MailProvisionCheck}
	doSwitch   = models.MailProvisionPayload{Action: models.MailProvisionSwitch}
	doRollback = models.MailProvisionPayload{Action: models.MailProvisionRollback}
)

func TestMailProvision(t *testing.T) {
	f := setupMailTest(t)

	r := runMail(t, doCheck)
	if r.Status != models.UpdateDone || !strings.Contains(r.Note, `from "Client, Oy" <Info@client.fi>`) || !strings.Contains(r.Note, "replaces mailgun") || !strings.Contains(r.Note, "old.fi") {
		t.Errorf("check = %+v", r)
	}
	f.assertDone(t)
	if ledger, _ := db.GetSiteUpdateLedger(testSite); len(ledger) != 0 {
		t.Errorf("a check wrote to the ledger: %+v", ledger)
	}

	if r := runMail(t, doSwitch); r.Status != models.UpdateDone {
		t.Fatalf("switch = %+v", r)
	}
	f.assertDone(t, "register", "install", "code", "enrol", "test", "enable", "deactivate mailgun")
	if s := f.saved; s.Environment != "production" || s.DefaultFrom != `"Client, Oy" <Info@client.fi>` || !slices.Equal(s.Domains, []string{"client.fi"}) || !slices.Equal(s.URLs, []string{"https://client.fi"}) {
		t.Errorf("saved = %+v", s)
	}
	if m, ok := movedSite(t); !ok || !slices.Equal(m.Replaced, []string{"mailgun"}) {
		t.Errorf("moved = %+v, %v", m, ok)
	}

	// Again, now that it's moved and someone tuned it in the router.
	f.done = nil
	f.mail.Blogs[0].Plugins = []string{wpcli.ViestiPlugin}
	f.mail.Blogs[0].Mailers = nil
	f.known = &viesti.Site{ID: testSite, DefaultFrom: "tuned@client.fi", Domains: []string{"client.fi"}, Policy: "rewrite"}
	f.status = wpcli.ViestiStatus{Connected: true, Router: "https://router.test/", Site: &struct {
		ID string `json:"id"`
	}{testSite}}
	if r := runMail(t, doSwitch); r.Status != models.UpdateDone {
		t.Fatalf("second switch = %+v", r)
	}
	f.assertDone(t, "register", "test", "enable")
	if s := f.saved; s.DefaultFrom != "" || s.Domains != nil {
		t.Errorf("a repeated switch overwrote the router's settings: %+v", s)
	}
	if m, _ := movedSite(t); !slices.Equal(m.Replaced, []string{"mailgun"}) {
		t.Errorf("a repeated switch forgot the old plugin: %+v", m)
	}

	f.done = nil
	if r := runMail(t, doRollback); r.Status != models.UpdateDone || !strings.Contains(r.Note, "mailgun") {
		t.Errorf("rollback = %+v", r)
	}
	f.assertDone(t, "activate mailgun", "disable")
	if _, ok := movedSite(t); ok {
		t.Error("still recorded as moved")
	}
	f.done = nil
	if r := runMail(t, doRollback); r.Status != models.UpdateFailed {
		t.Errorf("second rollback = %+v", r)
	}
	f.assertDone(t)
}

// A site copied from another client's can still have that client's address in
// a form. It must not get to send as them.
func TestMailProvisionDomains(t *testing.T) {
	f := setupMailTest(t)
	f.routes = append(f.routes, viesti.Domain{Domain: "other.fi", Active: true, Verified: true},
		viesti.Domain{Domain: "shared.fi", Active: true, Verified: true, Shared: true})
	f.mail.Blogs[0].Senders = append(f.mail.Blogs[0].Senders, models.SiteMailSender{Source: "gravityforms", Address: "info@other.fi"},
		models.SiteMailSender{Source: "gravityforms", Address: "form@shared.fi"})

	r := runMail(t, doSwitch)
	if r.Status != models.UpdateDone || !strings.Contains(r.Note, "mail from old.fi, other.fi will get the default sender") {
		t.Errorf("result = %+v", r)
	}
	if !slices.Equal(f.saved.Domains, []string{"client.fi"}) {
		t.Errorf("domains = %v", f.saved.Domains)
	}

	// The shared domain isn't listed, and what someone allowed stays.
	f.known = &viesti.Site{ID: testSite, DefaultFrom: "info@client.fi", Domains: []string{"other.fi"}}
	r = runMail(t, models.MailProvisionPayload{Action: models.MailProvisionSwitch, From: "client@shared.fi"})
	if r.Status != models.UpdateDone || !strings.Contains(r.Note, "mail from client.fi, old.fi will get") || !slices.Equal(f.saved.Domains, []string{"other.fi"}) {
		t.Errorf("shared sender: %+v, domains %v", r, f.saved.Domains)
	}
}

// Whatever fails, the old plugin must be the one sending in the end.
func TestMailProvisionFailures(t *testing.T) {
	until := []string{"register", "install", "code", "enrol", "test", "enable", "deactivate mailgun"}
	for i, step := range until {
		t.Run(step, func(t *testing.T) {
			f := setupMailTest(t)
			f.fail[step] = errors.New("broken")
			if i > slices.Index(until, "code") {
				f.fail[step] = errors.New("broken " + testCode) // as WP-CLI might repeat it
			}
			r := runMail(t, doSwitch)
			if r.Status != models.UpdateFailed || !strings.Contains(r.Error, "broken") {
				t.Errorf("result = %+v", r)
			}
			want := slices.Clone(until[:i+1])
			if step == "enable" || step == "deactivate mailgun" {
				want = append(want, "activate mailgun", "disable")
			}
			f.assertDone(t, want...)
			if _, ok := movedSite(t); ok || f.enabled {
				t.Errorf("recorded as moved: %v, enabled: %v", ok, f.enabled)
			}
		})
	}

	t.Run("something else takes the mail", func(t *testing.T) {
		f := setupMailTest(t)
		f.status.WPMailReplacedBy = "wp-content/mu-plugins/mail.php"
		if r := runMail(t, doSwitch); r.Status != models.UpdateFailed || !strings.Contains(r.Error, "mu-plugins/mail.php") || !strings.Contains(r.Error, "as before") {
			t.Errorf("result = %+v", r)
		}
		f.assertDone(t, append(until, "activate mailgun", "disable")...)
	})
	t.Run("going back fails too", func(t *testing.T) {
		f := setupMailTest(t)
		f.fail["enable"], f.fail["activate mailgun"] = errors.New("broken"), errors.New("broken")
		if r := runMail(t, doSwitch); !strings.Contains(r.Error, "check the site now") {
			t.Errorf("result = %+v", r)
		}
		if _, ok := movedSite(t); !ok {
			t.Error("forgot the old plugin, so it can't be rolled back")
		}
	})
}

func TestMailProvisionNotReady(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*fakeMail)
		p      models.MailProvisionPayload
		want   string
	}{
		"no environment":     {func(f *fakeMail) { f.env = "" }, doSwitch, "no environment"},
		"multisite":          {func(f *fakeMail) { f.mail.Multisite = true }, doSwitch, "multisite"},
		"other mail plugin":  {func(f *fakeMail) { f.mail.Blogs[0].Plugins = []string{"wp-mail-smtp"} }, doSwitch, "wp-mail-smtp"},
		"no route":           {func(f *fakeMail) { f.routes = nil }, doSwitch, "doesn't deliver for client.fi"},
		"unverified domain":  {func(f *fakeMail) { f.routes[0].Verified = false }, doSwitch, "doesn't deliver for client.fi"},
		"disabled in router": {func(f *fakeMail) { f.known = &viesti.Site{Disabled: true, DefaultFrom: "a@client.fi"} }, doSwitch, "disabled"},
		"--from without route": {func(*fakeMail) {}, models.MailProvisionPayload{Action: models.MailProvisionSwitch, From: "a@other.fi"},
			"doesn't deliver for other.fi"},
	} {
		t.Run(name, func(t *testing.T) {
			f := setupMailTest(t)
			c.change(f)
			if r := runMail(t, c.p); r.Status != models.UpdateFailed || !strings.Contains(r.Error, c.want) {
				t.Errorf("result = %+v", r)
			}
			f.assertDone(t)
		})
	}

	// A copy needs no domain of its own: the router uses the staging address.
	f := setupMailTest(t)
	f.env, f.routes = models.SiteEnvironmentStaging, nil
	if r := runMail(t, doSwitch); r.Status != models.UpdateDone || f.saved.DefaultFrom != "" || f.saved.Environment != "staging" {
		t.Errorf("staging = %+v, saved %+v", r, f.saved)
	}
}

func TestMailProvisionStopsAfterFailures(t *testing.T) {
	f := setupMailTest(t)
	p := doSwitch
	p.Batch = t.Name()
	try := func() string { f.done = nil; return runMail(t, p).Error }

	f.fail["test"] = errors.New("refused")
	try()
	try()
	delete(f.fail, "test")
	try() // one that works starts the count again
	f.fail["test"] = errors.New("refused")
	try()
	try()
	f.env = ""
	try() // not ready: doesn't stop the batch
	f.env = models.SiteEnvironmentProduction
	for range maxMailProvisionFailures {
		try()
	}
	if msg := try(); !strings.Contains(msg, "in a row") || len(f.done) != 0 {
		t.Errorf("not stopped: %q, did %v", msg, f.done)
	}
	p.Batch = "another"
	if msg := try(); strings.Contains(msg, "in a row") {
		t.Error("stopped another request")
	}
}
