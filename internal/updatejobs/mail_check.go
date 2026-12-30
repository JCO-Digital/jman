package updatejobs

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/viesti"
	"github.com/JCO-Digital/jman/internal/wpcli"
)

// The daily mail check: once a day, the sites on the mail router are read
// again and compared with the router and jman, and what's wrong is posted to
// Slack (docs/mail-provisioning.md). It changes nothing.

// MailCheckCreatedBy is the CreatedBy of the daily check's mail_inventory
// jobs.
const MailCheckCreatedBy = "mail check"

const (
	// mailCheckHour is when the check starts (server local time): after the
	// nightly updates, and before people come to work.
	mailCheckHour = 6
	// maxMailCheckLines is how many sites one Slack message lists.
	maxMailCheckLines = 40
)

// Seams for tests.
var (
	listMailRouterSites = func() ([]viesti.Site, error) {
		c, err := viesti.FromConfig()
		if err != nil {
			return nil, err
		}
		return c.Sites()
	}
	latestMailCheckJob = func() (*models.UpdateJob, error) { return db.LatestUpdateJobBy(MailCheckCreatedBy) }
)

// StartMailCheck starts the daily mail check, if the mail router is
// configured.
func StartMailCheck(ctx context.Context) {
	if _, err := viesti.FromConfig(); err != nil {
		log.Printf("The daily mail check is off: %v", err)
		return
	}
	go func() {
		ticker := time.NewTicker(nightlyCheckInterval)
		defer ticker.Stop()
		var last time.Time
		for {
			last = runMailCheckIfDue(ctx, last)
			select {
			case <-ticker.C:
			case <-ctx.Done():
				return
			}
		}
	}()
}

// runMailCheckIfDue runs the check if now is in today's window and it hasn't
// run since the window started. last is when this process last ran it; its
// jobs tell of a run before a restart. It returns the new last.
func runMailCheckIfDue(ctx context.Context, last time.Time) time.Time {
	now := nightlyNow()
	start, ok := nightlyWindowStart(now, mailCheckHour)
	if !ok || !last.Before(start) {
		return last
	}
	job, err := latestMailCheckJob()
	if err != nil {
		log.Printf("Mail check: %v", err)
		return last
	}
	if job != nil && !job.CreatedAt.Before(start) {
		return job.CreatedAt
	}
	runMailCheck(ctx)
	return now
}

// runMailCheck reads the sites on the router again, compares them and posts
// the problems, if there are any.
func runMailCheck(ctx context.Context) {
	state, err := loadMailState()
	if err == nil {
		if ids := state.queueReads(); len(ids) > 0 {
			waitForJobs(ctx, ids)
			if ctx.Err() != nil {
				return // jman-api is stopping
			}
			state, err = loadMailState()
		}
	}
	var msg string
	if err != nil {
		log.Printf("Mail check: %v", err)
		msg = "⚠️ *Mail router check* couldn't run: " + err.Error()
	} else {
		msg = mailCheckSummary(state.problems())
	}
	if msg == "" {
		return
	}
	if err := sendNightlySlack(msg); err != nil {
		log.Printf("Mail check: failed to send the Slack summary: %v", err)
	}
}

// CheckMail compares the mail router's sites with jman and with what the
// latest reads found. It asks the router but not the sites.
func CheckMail() ([]models.SiteMailProblem, error) {
	state, err := loadMailState()
	if err != nil {
		return nil, err
	}
	return state.problems(), nil
}

// mailState is what the check compares, by site UUID.
type mailState struct {
	router       map[string]viesti.Site
	sites        map[string]models.ManagedSite // live WordPress sites
	environments map[string]string
	mail         map[string]models.SiteMailRecord
	moved        map[string]models.SiteMailRouter
}

func loadMailState() (*mailState, error) {
	listed, err := listMailRouterSites()
	if err != nil {
		return nil, err
	}
	return newMailState(listed)
}

// newMailState adds what jman knows to the router's list.
func newMailState(listed []viesti.Site) (*mailState, error) {
	s := &mailState{router: map[string]viesti.Site{}, sites: map[string]models.ManagedSite{}}
	for _, site := range listed {
		if site.Kind == viesti.KindSite {
			s.router[site.ID] = site
		}
	}
	managed, err := db.ListManagedSites()
	if err != nil {
		return nil, err
	}
	for _, site := range managed {
		if site.IsWordpress && (site.Status == "deployed" || site.Status == "active") {
			s.sites[site.ID] = site
		}
	}
	if s.environments, err = db.GetAllSiteEnvironments(); err != nil {
		return nil, err
	}
	if s.mail, err = db.GetAllSiteMail(); err != nil {
		return nil, err
	}
	if s.moved, err = db.GetAllSiteMailRouters(); err != nil {
		return nil, err
	}
	return s, nil
}

// ids returns the sites to check, sorted: those in the router and those jman
// moved there.
func (s *mailState) ids() []string {
	var ids []string
	for id := range s.router {
		ids = append(ids, id)
	}
	for id := range s.moved {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// queueReads queues a read of each site jman can reach and returns the job
// IDs.
func (s *mailState) queueReads() []int64 {
	var jobs []models.UpdateJob
	for _, id := range s.ids() {
		if site, ok := s.sites[id]; ok && site.CanWPCLI {
			job := models.NewUpdateJob(models.UpdateJobKindMailInventory, id, struct{}{})
			job.CreatedBy = MailCheckCreatedBy
			job.Priority = models.UpdateJobPriorityLow
			jobs = append(jobs, job)
		}
	}
	n, err := EnqueueAll(jobs)
	if err != nil {
		log.Printf("Mail check: failed to queue every read: %v", err)
	}
	ids := make([]int64, n)
	for i := range ids {
		ids[i] = jobs[i].ID
	}
	return ids
}

// problems lists the sites with something wrong, by name.
func (s *mailState) problems() []models.SiteMailProblem {
	list := []models.SiteMailProblem{}
	for _, id := range s.ids() {
		p := models.SiteMailProblem{SiteID: id, Name: s.sites[id].Domain, Problems: s.siteProblems(id)}
		if p.Name == "" {
			p.Name = s.router[id].Name
		}
		if p.Name == "" {
			p.Name = id
		}
		if len(p.Problems) > 0 {
			list = append(list, p)
		}
	}
	slices.SortStableFunc(list, func(a, b models.SiteMailProblem) int { return strings.Compare(a.Name, b.Name) })
	return list
}

// usesRouter reports whether the site should send through the router: jman
// moved it, or its plugin was turned on by hand.
func (s *mailState) usesRouter(id string) bool {
	if _, moved := s.moved[id]; moved {
		return true
	}
	mail := s.mail[id].Mail
	return mail != nil && slices.ContainsFunc(mail.Blogs, func(b models.SiteMailBlog) bool { return b.Viesti != nil && b.Viesti.Enabled })
}

// environment is the one set in jman, else the provider's.
func (s *mailState) environment(id string) string {
	if env := s.environments[id]; env != "" {
		return env
	}
	return string(s.sites[id].Environment)
}

func (s *mailState) siteProblems(id string) []string {
	reg, registered := s.router[id]
	site, live := s.sites[id]
	if !live {
		// Sites added to the router by hand may never have been in jman.
		if registered && reg.Source == viesti.SourceJman && !reg.Disabled {
			return []string{"is in the mail router, but isn't a live site in jman; disable it in the router if it's gone"}
		}
		return nil
	}

	record := s.mail[id]
	var blogs []models.SiteMailBlog
	if record.Mail != nil {
		blogs = record.Mail.Blogs
	}
	// A site that was only registered, or was rolled back, stays in the
	// router but sends with its old plugin. That's fine.
	if !s.usesRouter(id) {
		return nil
	}

	var problems []string
	add := func(format string, args ...any) {
		if p := fmt.Sprintf(format, args...); !slices.Contains(problems, p) {
			problems = append(problems, p)
		}
	}
	switch {
	case !registered:
		add("isn't in the mail router")
	case reg.Disabled:
		add("is disabled in the mail router")
	default:
		if !reg.HasKey {
			add("has no working key in the mail router")
		}
		if env := s.environment(id); env != "" && env != reg.Environment {
			add("is %s in jman but %s in the mail router", env, reg.Environment)
		}
	}

	switch {
	case !site.CanWPCLI:
		return problems
	case record.Error != "":
		// What an earlier read found may no longer be true.
		add("couldn't be read: %s", strings.Join(strings.Fields(record.Error), " "))
		return problems
	case record.Mail == nil:
		add("hasn't been read yet")
		return problems
	}
	if registered && len(blogs) > 0 && !slices.ContainsFunc(reg.URLs, func(u string) bool { return viesti.SameURL(u, blogs[0].URL) }) {
		add("has the URL %s, but the mail router has %s", blogs[0].URL, strings.Join(reg.URLs, ", "))
	}
	for _, b := range blogs {
		switch {
		case !slices.Contains(b.Plugins, wpcli.ViestiPlugin):
			add("%s isn't active", wpcli.ViestiPlugin)
		case b.Viesti == nil:
			// Read by a jman that didn't look at the plugin's settings.
		case !b.Viesti.Enabled:
			add("%s is in standby", wpcli.ViestiPlugin)
		case !b.Viesti.HasKey:
			add("has no key on the site")
		}
	}
	if others := record.Mail.MailPlugins(); len(others) > 0 {
		add("another mail plugin is active: %s", strings.Join(others, ", "))
	}
	return problems
}

// mailCheckSummary is the Slack message, empty without problems.
func mailCheckSummary(problems []models.SiteMailProblem) string {
	if len(problems) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "⚠️ *Mail router check*: %d site(s) need a look", len(problems))
	for i, p := range problems {
		if i == maxMailCheckLines {
			fmt.Fprintf(&b, "\n…and %d more. See them all with `jman mail check`.", len(problems)-i)
			break
		}
		fmt.Fprintf(&b, "\n• %s: %s", p.Name, strings.Join(p.Problems, "; "))
	}
	return b.String()
}
