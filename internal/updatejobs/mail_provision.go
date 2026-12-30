package updatejobs

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/textdiff"
	"github.com/JCO-Digital/jman/internal/viesti"
	"github.com/JCO-Digital/jman/internal/wpcli"
)

// A mail_provision job moves a site's mail from its SMTP2GO or Mailgun
// plugin to the mail router, or back (docs/mail-provisioning.md). The old
// plugin keeps sending until a test mail has gone through the router, and is
// activated again if a later step fails. Every step can be repeated.

const interruptedMailProvisionReason = "jman-api restarted while the site's mail was being moved; check how the site sends mail, then run it again"

// mailProvisionName is the result name of mail_provision jobs.
const mailProvisionName = "Mail router"

// maxMailProvisionFailures is how many sites of one request can fail in a
// row before the rest are skipped.
const maxMailProvisionFailures = 3

// replaceableMailPlugins are the mail plugins the router takes over from.
var replaceableMailPlugins = []string{"mailgun", "smtp2go"}

// mailRouter is what a job needs from the router's API.
type mailRouter interface {
	Domains() ([]viesti.Domain, error)
	Site(id string) (*viesti.Site, error)
	SaveSite(id string, change viesti.SiteChange) error
	EnrolmentCode(id string) (string, error)
}

// Seams for tests.
var (
	// mailRouterClient returns the router's client and its URL.
	mailRouterClient = func() (mailRouter, string, error) {
		c, err := viesti.FromConfig()
		if err != nil {
			return nil, "", err
		}
		return c, c.URL, nil
	}
	runViesti        = wpcli.RunViesti
	readViestiStatus = wpcli.ReadViestiStatus
	switchPlugins    = wpcli.SwitchPlugins
	deactivateViesti = wpcli.DeactivateViesti
	siteEnvironment  = func(siteID string) (models.SiteEnvironmentType, error) {
		env, err := db.GetSiteEnvironment(siteID)
		if err != nil || env != "" {
			return models.SiteEnvironmentType(env), err
		}
		site, err := db.GetManagedSite(siteID)
		if err != nil || site == nil {
			return "", err
		}
		return site.Environment, nil
	}
)

// mailProvisionFailures counts each request's failures in a row. It is lost
// on a restart, which only makes the rest of a request less careful.
var mailProvisionFailures = struct {
	sync.Mutex
	inARow map[string]int
}{inARow: map[string]int{}}

func mailProvisionStopped(batch string) bool {
	mailProvisionFailures.Lock()
	defer mailProvisionFailures.Unlock()
	return batch != "" && mailProvisionFailures.inARow[batch] >= maxMailProvisionFailures
}

func countMailProvision(batch string, failed bool) {
	if batch == "" {
		return
	}
	mailProvisionFailures.Lock()
	defer mailProvisionFailures.Unlock()
	switch {
	case failed:
		mailProvisionFailures.inARow[batch]++
	case mailProvisionFailures.inARow[batch] < maxMailProvisionFailures:
		delete(mailProvisionFailures.inARow, batch)
	}
}

// notReadyError means a site can't be moved as it is. Nothing was changed on
// it, and it says nothing about the next site.
type notReadyError struct{ error }

func notReady(format string, args ...any) error {
	return notReadyError{fmt.Errorf(format, args...)}
}

func jobMailProvision(job models.UpdateJob) models.MailProvisionPayload {
	p, _ := models.DecodePayload[models.MailProvisionPayload](job)
	return p
}

func runMailProvision(job models.UpdateJob, site models.CliSite) {
	p := jobMailProvision(job)
	if mailProvisionStopped(p.Batch) {
		msg := fmt.Sprintf("not started: %d sites in a row failed", maxMailProvisionFailures)
		finishMailProvision(job, models.UpdateJobFailed, models.UpdateResult{Name: mailProvisionName, Status: models.UpdateFailed, Error: msg}, nil, msg)
		return
	}

	m := &mailMove{site: site, payload: p}
	var note string
	var err error
	switch p.Action {
	case models.MailProvisionCheck, models.MailProvisionSwitch:
		note, err = m.toRouter()
	case models.MailProvisionRollback:
		note, err = m.rollback()
	default:
		err = notReady("unknown action %q", p.Action)
	}
	var unready notReadyError
	countMailProvision(p.Batch, err != nil && !errors.As(err, &unready))

	if m.changed {
		if cacheErr := refreshPluginCache(site); cacheErr != nil {
			log.Printf("Mail provision job %d: failed to refresh plugin cache for %s: %v", job.ID, site.Name, cacheErr)
		}
		m.readMail() // keeps the inventory current
	}

	r := models.UpdateResult{Name: mailProvisionName, Status: models.UpdateDone, Note: note}
	errMsg := ""
	if err != nil {
		errMsg = m.hideCode(err.Error())
		log.Printf("Mail provision job %d on %s: %s", job.ID, site.Name, errMsg)
		r = models.UpdateResult{Name: mailProvisionName, Status: models.UpdateFailed, Error: errMsg}
	}
	finishMailProvision(job, models.UpdateJobDone, r, m.recordedCalls(), errMsg)
}

// mailMove moves one site.
type mailMove struct {
	site    models.CliSite
	payload models.MailProvisionPayload
	calls   []models.WPCLICall
	code    string // the one-time code, kept out of what the job records
	changed bool   // whether the site may have been changed
	url     string // the site's front page
	before  textdiff.Page
}

// mailPlan is what a move will do.
type mailPlan struct {
	change   viesti.SiteChange
	replaces []string
	notes    []string
}

func (p mailPlan) String() string {
	var parts []string
	if p.change.DefaultFrom != "" {
		parts = append(parts, "from "+p.change.DefaultFrom)
	}
	if len(p.change.Domains) > 0 {
		parts = append(parts, "domains "+strings.Join(p.change.Domains, ", "))
	}
	if len(p.replaces) > 0 {
		parts = append(parts, "replaces "+strings.Join(p.replaces, ", "))
	}
	return strings.Join(append(append([]string{p.change.Environment + " site"}, parts...), p.notes...), "; ")
}

func (m *mailMove) readMail() (models.SiteMail, error) {
	mail, err := readMailSetup(m.site)
	if err != nil {
		return mail, err
	}
	if err := db.SetSiteMail(m.site.ID, mail, time.Now()); err != nil {
		log.Printf("Mail provision on %s: %v", m.site.Name, err)
	}
	return mail, nil
}

// plan checks whether the site can be moved, without changing anything.
func (m *mailMove) plan(router mailRouter) (mailPlan, models.SiteMail, error) {
	var plan mailPlan
	env, err := siteEnvironment(m.site.ID)
	if err != nil {
		return plan, models.SiteMail{}, err
	}
	if env == "" {
		// Guessing wrong would hold a live site's mail, or mail a copy's
		// customers.
		return plan, models.SiteMail{}, notReady("the site has no environment; set one in jman first")
	}
	domains, err := router.Domains()
	if err != nil {
		return plan, models.SiteMail{}, err
	}
	known, err := router.Site(m.site.ID)
	if err != nil && !errors.Is(err, viesti.ErrNotFound) {
		return plan, models.SiteMail{}, err
	}
	mail, err := m.readMail()
	if err != nil {
		return plan, mail, fmt.Errorf("can't read how the site sends mail: %w", err)
	}
	if mail.Multisite {
		return plan, mail, notReady("multisite networks need a manual setup for now")
	}
	for _, p := range mail.MailPlugins() {
		if !slices.Contains(replaceableMailPlugins, p) {
			return plan, mail, notReady("%s sends the site's mail, and jman only replaces %s", p, strings.Join(replaceableMailPlugins, " and "))
		}
		plan.replaces = append(plan.replaces, p)
	}

	if !slices.Contains(mail.Blogs[0].Plugins, wpcli.ViestiPlugin) {
		note, err := m.checkPHP()
		if err != nil {
			return plan, mail, err
		}
		if note != "" {
			plan.notes = append(plan.notes, note)
		}
	}

	plan.change = viesti.SiteChange{Name: m.site.Name, URLs: []string{mail.Blogs[0].URL}, Environment: string(env)}
	if known != nil && known.Disabled {
		return plan, mail, notReady("the site is disabled in the mail router")
	}
	if known == nil || known.DefaultFrom == "" || m.payload.From != "" {
		if err := m.planSender(&plan, mail, domains, known); err != nil {
			return plan, mail, err
		}
	} // else someone may have tuned it in the router, so it stays

	// Only a warning: a new copy may be moved before its DNS changes.
	if env == models.SiteEnvironmentProduction {
		for _, n := range []string{sameDomainNote(m.site.ID), liveCopyNote(m.site.ID, time.Now())} {
			if n != "" {
				plan.notes = append(plan.notes, n)
			}
		}
	}
	m.url = mail.Blogs[0].URL
	note, err := m.checkLoads()
	if err != nil {
		return plan, mail, err
	}
	if note != "" {
		plan.notes = append(plan.notes, note)
	}
	for _, n := range mail.Notes() {
		if n != "several mail plugins" {
			plan.notes = append(plan.notes, n)
		}
	}
	return plan, mail, nil
}

// planSender works out the default sender and the domains the site may use.
func (m *mailMove) planSender(plan *mailPlan, mail models.SiteMail, routes []viesti.Domain, known *viesti.Site) error {
	routed := func(domain string) bool {
		return slices.ContainsFunc(routes, func(d viesti.Domain) bool { return d.Domain == domain && d.Active && d.Verified })
	}
	from := mail.DefaultFrom()
	if m.payload.From != "" {
		from.Address = m.payload.From
	}
	production := plan.change.Environment == string(models.SiteEnvironmentProduction)
	switch {
	case from.Domain() != "" && routed(from.Domain()):
		plan.change.DefaultFrom = from.Sender()
	case m.payload.From != "" || production:
		if from.Domain() == "" {
			return notReady("no sender address found; give one with --from")
		}
		return notReady("the site sends from %s, but the mail router doesn't deliver for %s; add the domain there or give another address with --from", from.Email(), from.Domain())
	} // else the shared staging address is used

	// Only the default sender's domain is allowed by itself: a site copied
	// from another client's can still have that client's address in a form.
	allowed := func(domain string) bool {
		return domain == from.Domain() || known != nil && slices.Contains(known.Domains, domain) ||
			slices.ContainsFunc(routes, func(d viesti.Domain) bool { return d.Domain == domain && d.Shared })
	}
	if known != nil {
		plan.change.Domains = append(plan.change.Domains, known.Domains...)
	}
	shared := slices.ContainsFunc(routes, func(d viesti.Domain) bool { return d.Domain == from.Domain() && d.Shared })
	if plan.change.DefaultFrom != "" && !shared && !slices.Contains(plan.change.Domains, from.Domain()) {
		plan.change.Domains = append(plan.change.Domains, from.Domain())
	}
	slices.Sort(plan.change.Domains)

	if !production {
		return nil // everything is sent from the shared staging address
	}
	var replaced []string
	for _, d := range mail.SenderDomains() {
		if !allowed(d) {
			replaced = append(replaced, d)
		}
	}
	if len(replaced) > 0 {
		plan.notes = append(plan.notes, "mail from "+strings.Join(replaced, ", ")+" will get the default sender, unless the router allows the site to use it")
	}
	return nil
}

func (m *mailMove) toRouter() (string, error) {
	router, routerURL, err := mailRouterClient()
	if err != nil {
		return "", err
	}
	plan, mail, err := m.plan(router)
	if err != nil {
		return "", err
	}
	if m.payload.Action == models.MailProvisionCheck {
		return "Can be moved: " + plan.String(), nil
	}
	if m.payload.TestTo == "" {
		return "", notReady("no address for the test mail")
	}

	if err := router.SaveSite(m.site.ID, plan.change); err != nil {
		return "", err
	}
	m.changed = true
	if !slices.Contains(mail.Blogs[0].Plugins, wpcli.ViestiPlugin) {
		ok, err := installPlugin(m.site, wpcli.ViestiPluginURL, true, &m.calls)
		if err == nil && !ok {
			err = errors.New("WP-CLI did not report a successful install")
		}
		if err != nil {
			err = fmt.Errorf("can't install %s; nothing else was changed: %w", wpcli.ViestiPlugin, err)
		}
		// Even a failed install can leave the plugin active.
		if loadErr := m.stillLoads(); loadErr != nil {
			loadErr = m.takeOut(loadErr)
			if err != nil {
				return "", fmt.Errorf("%w. Then %v", err, loadErr)
			}
			return "", fmt.Errorf("%w. It sends mail as before", loadErr)
		}
		if err != nil {
			return "", err
		}
	}
	status, err := readViestiStatus(m.site, &m.calls)
	if err != nil {
		return "", fmt.Errorf("%s is installed but doesn't answer; the site sends mail as before: %w", wpcli.ViestiPlugin, err)
	}
	if !status.Connected || status.Site == nil || status.Site.ID != m.site.ID || strings.TrimRight(status.Router, "/") != routerURL {
		if m.code, err = router.EnrolmentCode(m.site.ID); err != nil {
			return "", err
		}
		if _, err := runViesti(m.site, &m.calls, "enrol", m.code, "--router="+routerURL); err != nil {
			return "", fmt.Errorf("can't connect the site to the router; it sends mail as before: %w", err)
		}
	}
	if _, err := runViesti(m.site, &m.calls, "test", m.payload.TestTo); err != nil {
		return "", fmt.Errorf("the test mail failed; the site sends mail as before: %w", err)
	}

	// Stored before the old plugin goes, so a rollback is possible even if
	// the job is cut off here. A repeated switch has nothing to replace.
	if err := m.remember(plan.replaces); err != nil {
		return "", err
	}
	if err := m.enable(plan.replaces); err != nil {
		if status.Enabled && len(plan.replaces) == 0 {
			return "", err // it already sent through the router; leave it
		}
		if undoErr := m.restore(plan.replaces, true); undoErr != nil {
			return "", fmt.Errorf("%w. Going back failed too, so check the site now: %v", err, undoErr)
		}
		return "", fmt.Errorf("%w. The site sends mail as before", err)
	}
	if err := m.stillLoads(); err != nil {
		if status.Enabled && len(plan.replaces) == 0 {
			// It already sent through the router, so this run isn't what
			// broke it, and there is no old plugin to go back to.
			return "", fmt.Errorf("%w. It already sent through the router and was left like that; check the site now", err)
		}
		err = m.takeOut(err)
		if undoErr := m.restore(plan.replaces, false); undoErr != nil {
			return "", fmt.Errorf("%w. Going back to the old mail plugin failed, so check the site now: %v", err, undoErr)
		}
		return "", fmt.Errorf("%w. It sends mail as before", err)
	}
	return "Sends through the router: " + plan.String(), nil
}

// remember records the plugins a rollback should activate again.
func (m *mailMove) remember(replaced []string) error {
	all, err := db.GetAllSiteMailRouters()
	if err != nil {
		return err
	}
	if before, ok := all[m.site.ID]; ok {
		if len(replaced) == 0 {
			return nil
		}
		replaced = append(slices.Clone(before.Replaced), replaced...)
		slices.Sort(replaced)
		replaced = slices.Compact(replaced)
	}
	return db.SetSiteMailRouter(m.site.ID, models.SiteMailRouter{Replaced: replaced, SwitchedAt: time.Now()})
}

// enable turns on sending through the router, deactivates the old plugins
// and checks the result.
func (m *mailMove) enable(replaces []string) error {
	if _, err := runViesti(m.site, &m.calls, "enable"); err != nil {
		return fmt.Errorf("can't turn on sending through the router: %w", err)
	}
	if err := switchPlugins(m.site, "deactivate", replaces, &m.calls); err != nil {
		return fmt.Errorf("can't deactivate %s: %w", strings.Join(replaces, " and "), err)
	}
	status, err := readViestiStatus(m.site, &m.calls)
	switch {
	case err != nil:
		return fmt.Errorf("can't check the result: %w", err)
	case !status.Enabled || !status.Connected:
		return fmt.Errorf("the plugin isn't sending through the router (%s)", cmp.Or(status.ConnectionError, "turned off"))
	case len(status.OtherMailPlugins) > 0:
		return fmt.Errorf("%s is still active", strings.Join(status.OtherMailPlugins, " and "))
	case status.WPMailReplacedBy != "":
		// Our plugin never gets the mail then.
		return fmt.Errorf("%s replaces wp_mail(), so the router wouldn't get the mail", status.WPMailReplacedBy)
	}
	return nil
}

// restore activates the old plugins again and puts jcore-viesti in standby.
// The old plugins come first, so the site always has a way to send. An
// inactive jcore-viesti sends nothing and has no commands, so it stays as it
// is.
func (m *mailMove) restore(plugins []string, active bool) error {
	if err := switchPlugins(m.site, "activate", plugins, &m.calls); err != nil {
		return fmt.Errorf("can't activate %s: %w", strings.Join(plugins, " and "), err)
	}
	if active {
		if _, err := runViesti(m.site, &m.calls, "disable"); err != nil {
			return fmt.Errorf("can't turn off sending through the router: %w", err)
		}
	}
	return db.DeleteSiteMailRouter(m.site.ID)
}

func (m *mailMove) rollback() (string, error) {
	all, err := db.GetAllSiteMailRouters()
	if err != nil {
		return "", err
	}
	moved, ok := all[m.site.ID]
	if !ok {
		return "", notReady("jman didn't move this site to the mail router, so it doesn't know what to go back to")
	}
	mail, err := m.readMail()
	if err != nil {
		return "", fmt.Errorf("can't read how the site sends mail: %w", err)
	}
	active := slices.ContainsFunc(mail.Blogs, func(b models.SiteMailBlog) bool { return slices.Contains(b.Plugins, wpcli.ViestiPlugin) })
	m.changed = true
	if err := m.restore(moved.Replaced, active); err != nil {
		return "", err
	}
	return "Sends mail with " + cmp.Or(strings.Join(moved.Replaced, ", "), "WordPress") + " again", nil
}

// hideCode removes the one-time code from s.
func (m *mailMove) hideCode(s string) string {
	if m.code == "" {
		return s
	}
	return strings.ReplaceAll(s, m.code, "[one-time code]")
}

func (m *mailMove) recordedCalls() []models.WPCLICall {
	for i := range m.calls {
		c := &m.calls[i]
		for k := range c.Args {
			c.Args[k] = m.hideCode(c.Args[k])
		}
		c.Stdout, c.Stderr, c.Error = m.hideCode(c.Stdout), m.hideCode(c.Stderr), m.hideCode(c.Error)
	}
	return m.calls
}

// failMailProvision finishes a mail_provision job that didn't run, or was
// cut off.
func failMailProvision(job models.UpdateJob, status, msg string) {
	finishMailProvision(job, status, models.UpdateResult{Name: mailProvisionName, Status: models.UpdateFailed, Error: msg}, nil, msg)
}

func finishMailProvision(job models.UpdateJob, status string, r models.UpdateResult, calls []models.WPCLICall, errMsg string) {
	if len(calls) > 0 {
		if err := db.SetUpdateJobCalls(job.ID, calls); err != nil {
			log.Printf("Mail provision job %d: failed to store wp-cli output: %v", job.ID, err)
		}
	}
	if err := db.FinishUpdateJob(job.ID, status, []models.UpdateResult{r}, nil, errMsg); err != nil {
		log.Printf("Mail provision job %d: failed to record result: %v", job.ID, err)
	}
	if jobMailProvision(job).Action != models.MailProvisionCheck {
		writeMailProvisionLedger(job, r)
	}
}

func writeMailProvisionLedger(job models.UpdateJob, r models.UpdateResult) {
	data := map[string]any{"action": job.Kind, "mail_action": jobMailProvision(job).Action}
	status := models.LedgerChanged
	if r.Status == models.UpdateFailed {
		status = models.LedgerFailed
		data["error"] = r.Error
	}
	if r.Note != "" {
		data["note"] = r.Note
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		log.Printf("Mail provision job %d: failed to encode ledger entry: %v", job.ID, err)
		return
	}
	if err := db.SaveSiteUpdateLedgerEntry(&models.SiteUpdateLedgerEntry{
		SiteID:     job.SiteID,
		UpdateType: "config",
		Status:     status,
		DataJSON:   string(encoded),
		UpdatedBy:  ledgerUser(job),
	}); err != nil {
		log.Printf("Mail provision job %d: failed to write ledger entry: %v", job.ID, err)
	}
}
