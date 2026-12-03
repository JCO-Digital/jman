package updatejobs

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/JCO-Digital/jman/internal/cache"
	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/slack"
)

// The nightly updates: once a night, every site gets the core update its
// policy asks for (models.CoreUpdatePolicy): a minor update when its
// WordPress version has an open, unmuted core vulnerability exposure (the
// default for most production sites), a minor update every night, or an
// update to the latest version every night (the default for staging,
// development and basic tier sites). In the same run its plugins get the
// updates its plugin policy asks for (models.PluginUpdatePolicy; see
// nightly_plugins.go). The core part is off unless nightlyCoreUpdates is
// set, the plugin part unless nightlyPluginUpdates is.

// NightlyCreatedBy is the CreatedBy of the nightly updates' jobs; the
// update ledger and the job list show it as the user.
const NightlyCreatedBy = "nightly"

const (
	// nightlyWindow is how long after the start hour a missed run (jman-api
	// was down at the start) still happens.
	nightlyWindow = 3 * time.Hour
	// nightlyCheckInterval is how often the scheduler checks whether a run
	// is due.
	nightlyCheckInterval = 5 * time.Minute
	// nightlyPollInterval and nightlyMaxWait bound waiting for the queued
	// jobs before the Slack summary goes out.
	nightlyPollInterval = 30 * time.Second
	nightlyMaxWait      = 3 * time.Hour
)

// ErrCoreJobActive is returned by EnqueueCore when the site already has a
// core update job queued or running.
var ErrCoreJobActive = errors.New("a WordPress core update is already queued or running for this site")

// coreJobMu serializes the duplicate check and enqueue of core update jobs,
// so two requests (or a request and the nightly run) can't both queue one.
var coreJobMu sync.Mutex

// EnqueueCore queues a core update job unless the site already has one
// queued or running (ErrCoreJobActive).
func EnqueueCore(job *models.UpdateJob) error {
	coreJobMu.Lock()
	defer coreJobMu.Unlock()
	active, err := db.HasActiveCoreUpdateJob(job.SiteID)
	if err != nil {
		return err
	}
	if active {
		return ErrCoreJobActive
	}
	return Enqueue(job)
}

// Seams for tests.
var (
	nightlyNow        = time.Now
	latestNightlyJob  = func() (*models.UpdateJob, error) { return db.LatestUpdateJobBy(NightlyCreatedBy) }
	openExposures     = db.ListOpenVulnExposures
	openMutes         = db.ListOpenVulnMutes
	allSiteCore       = db.GetAllSiteCore
	corePolicies      = db.GetEffectiveCoreUpdatePolicies
	allUpdateLocks    = db.ListUpdateLocks
	enqueueCore       = EnqueueCore
	nightlyCoreOn     = func() bool { return config.Cfg.NightlyCoreUpdates }
	nightlyPluginsOn  = func() bool { return config.Cfg.NightlyPluginUpdates }
	getJob            = db.GetUpdateJob
	sendNightlySlack  = func(msg string) error { return slack.SendMessage(msg, true) }
	nightlyPollPeriod = nightlyPollInterval
)

// StartNightly starts the nightly update scheduler, if nightlyCoreUpdates
// or nightlyPluginUpdates is on.
func StartNightly(ctx context.Context) {
	core, plugins := nightlyCoreOn(), nightlyPluginsOn()
	if !core && !plugins {
		log.Println("Nightly updates are off (nightlyCoreUpdates, nightlyPluginUpdates)")
		return
	}
	hour := config.NightlyCoreUpdateStartHour()
	log.Printf("Nightly updates (core: %v, plugins: %v) start at %02d:00 (server time)", core, plugins, hour)
	go func() {
		ticker := time.NewTicker(nightlyCheckInterval)
		defer ticker.Stop()
		for {
			runNightlyIfDue(ctx, hour)
			select {
			case <-ticker.C:
			case <-ctx.Done():
				return
			}
		}
	}()
}

// nightlyWindowStart returns the start of the nightly window that now is
// in, and false if it's outside every window. A window may cross midnight
// (a start hour of 22 runs until 01:00).
func nightlyWindowStart(now time.Time, hour int) (time.Time, bool) {
	start := time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, now.Location())
	if now.Before(start) {
		start = start.AddDate(0, 0, -1)
	}
	return start, now.Sub(start) < nightlyWindow
}

// runNightlyIfDue runs the nightly updates if now is in tonight's window
// and they haven't queued jobs since the window started.
func runNightlyIfDue(ctx context.Context, hour int) {
	start, ok := nightlyWindowStart(nightlyNow(), hour)
	if !ok {
		return
	}
	last, err := latestNightlyJob()
	if err != nil {
		log.Printf("Nightly update: %v", err)
		return
	}
	if last != nil && !last.CreatedAt.Before(start) {
		return
	}
	runNightly(ctx)
}

// runNightly queues tonight's core and plugin updates (those that are on),
// waits for them and posts a Slack summary of each.
func runNightly(ctx context.Context) {
	exposures, err := openExposures()
	if err != nil {
		log.Printf("Nightly update: %v", err)
		return
	}
	mutes, err := openMutes()
	if err != nil {
		log.Printf("Nightly update: %v", err)
		return
	}
	locks, err := allUpdateLocks()
	if err != nil {
		log.Printf("Nightly update: %v", err)
		return
	}
	// Only sites jman can run WP-CLI on; a removed site's cached data would
	// otherwise fail every night. Without the site list, all are tried.
	names := siteNames()

	var ids []int64
	if nightlyCoreOn() {
		ids = append(ids, queueNightlyCore(exposures, mutes, locks, names)...)
	}
	if nightlyPluginsOn() {
		ids = append(ids, queueNightlyPlugins(exposures, mutes, locks, names)...)
	}
	if len(ids) == 0 {
		return
	}

	jobs := waitForJobs(ctx, ids)
	var coreJobs, pluginJobs []models.UpdateJob
	for _, job := range jobs {
		if job.Kind == models.UpdateJobKindCore {
			coreJobs = append(coreJobs, job)
		} else {
			pluginJobs = append(pluginJobs, job)
		}
	}
	for _, msg := range []string{nightlySummary(coreJobs, names), nightlyPluginSummary(pluginJobs, names)} {
		if msg == "" {
			continue
		}
		if err := sendNightlySlack(msg); err != nil {
			log.Printf("Nightly update: failed to send the Slack summary: %v", err)
		}
	}
}

// nightlyCandidate is a site the nightly core update updates, and to
// which target ("minor" or "major").
type nightlyCandidate struct {
	SiteID  string
	Version string
	Target  string
}

// nightlyCoreCandidates returns the sites to update tonight, by site ID,
// from each site's policy (policies; a site without one has the
// vulnerability policy) and its cached core updates:
//   - vuln_minor: a minor update, when there's an open core exposure that
//     isn't muted.
//   - minor: a minor update.
//   - major: any update, to the latest version. A site whose core is
//     update-locked (coreLocked) is held to minor updates, as runCore would
//     hold it anyway, so it isn't queued a job with nothing to do.
func nightlyCoreCandidates(exposures []models.VulnExposure, mutes []models.VulnMute, cores []models.SiteCore, policies map[string]models.CoreUpdatePolicy, coreLocked map[string]bool) []nightlyCandidate {
	muted := map[string]bool{}
	for _, m := range mutes {
		if m.Kind == models.VulnExposureCore && m.Open() {
			muted[m.SiteID] = true
		}
	}
	vulnerable := map[string]bool{}
	for _, e := range exposures {
		if e.Kind == models.VulnExposureCore && e.ResolvedAt == nil && !muted[e.SiteID] {
			vulnerable[e.SiteID] = true
		}
	}

	var out []nightlyCandidate
	for _, core := range cores {
		policy := policies[core.SiteID]
		if !policy.Valid() {
			policy = models.CorePolicyVulnMinor
		}
		if policy == models.CorePolicyMajor && coreLocked[core.SiteID] {
			policy = models.CorePolicyMinor
		}
		c := nightlyCandidate{SiteID: core.SiteID, Version: core.Version}
		switch {
		case policy == models.CorePolicyMajor && (core.MajorUpdate != "" || core.MinorUpdate != ""):
			c.Target = "major"
		case policy == models.CorePolicyMinor && core.MinorUpdate != "":
			c.Target = "minor"
		case policy == models.CorePolicyVulnMinor && core.MinorUpdate != "" && vulnerable[core.SiteID]:
			c.Target = "minor"
		default:
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SiteID < out[j].SiteID })
	return out
}

// queueNightlyCore queues tonight's core updates and returns their job
// IDs.
func queueNightlyCore(exposures []models.VulnExposure, mutes []models.VulnMute, locks []models.UpdateLock, names map[string]string) []int64 {
	cores, err := allSiteCore()
	if err != nil {
		log.Printf("Nightly core update: %v", err)
		return nil
	}
	policies, err := corePolicies()
	if err != nil {
		log.Printf("Nightly core update: %v", err)
		return nil
	}
	coreLocked := map[string]bool{}
	for _, l := range locks {
		// A site lock (no plugin) is the one that locks core.
		if l.Plugin == "" {
			coreLocked[l.SiteID] = true
		}
	}

	var ids []int64
	for _, c := range nightlyCoreCandidates(exposures, mutes, cores, policies, coreLocked) {
		if names != nil && names[c.SiteID] == "" {
			continue
		}
		job := models.NewUpdateJob(models.UpdateJobKindCore, c.SiteID, models.CorePayload{Target: c.Target})
		job.CreatedBy = NightlyCreatedBy
		// Nobody waits for it; it ages to normal if it waits long.
		job.Priority = models.UpdateJobPriorityLow
		switch err := enqueueCore(&job); {
		case errors.Is(err, ErrCoreJobActive):
			// Someone is already updating it.
		case err != nil:
			log.Printf("Nightly core update: failed to queue %s: %v", c.SiteID, err)
		default:
			ids = append(ids, job.ID)
		}
	}
	if len(ids) > 0 {
		log.Printf("Nightly core update: queued %d core update(s)", len(ids))
	}
	return ids
}

// waitForJobs polls the jobs until all have finished, nightlyMaxWait has
// passed or ctx is done, and returns their last state.
func waitForJobs(ctx context.Context, ids []int64) []models.UpdateJob {
	deadline := nightlyNow().Add(nightlyMaxWait)
	for {
		jobs := make([]models.UpdateJob, 0, len(ids))
		pending := false
		for _, id := range ids {
			job, err := getJob(id)
			if err != nil || job == nil {
				continue
			}
			jobs = append(jobs, *job)
			if job.Status == models.UpdateJobQueued || job.Status == models.UpdateJobRunning {
				pending = true
			}
		}
		if !pending || !nightlyNow().Before(deadline) {
			return jobs
		}
		select {
		case <-ctx.Done():
			return jobs
		case <-time.After(nightlyPollPeriod):
		}
	}
}

// siteNames returns the names of the sites jman can run WP-CLI on, by ID,
// or nil if the site list can't be read.
var siteNames = func() map[string]string {
	sites, err := cache.GetFastSiteList()
	if err != nil {
		log.Printf("Nightly update: failed to get the site list: %v", err)
		return nil
	}
	names := make(map[string]string, len(sites))
	for _, s := range sites {
		names[s.ID] = s.Name
	}
	return names
}

// nightlySummary is the Slack message about the nightly core update's
// jobs: which sites were updated, already up to date, failed, or not done
// yet. It's empty when there were no jobs.
func nightlySummary(jobs []models.UpdateJob, names map[string]string) string {
	if len(jobs) == 0 {
		return ""
	}
	name := func(id string) string {
		if n := names[id]; n != "" {
			return n
		}
		return id
	}
	var updated, upToDate, failed, unfinished []string
	for _, job := range jobs {
		site := name(job.SiteID)
		switch {
		case job.Status == models.UpdateJobQueued || job.Status == models.UpdateJobRunning:
			unfinished = append(unfinished, site)
		case job.Status != models.UpdateJobDone || len(job.Results) == 0:
			failed = append(failed, fmt.Sprintf("%s: %s", site, firstNonEmpty(job.Error, job.Status)))
		default:
			r := job.Results[0]
			switch r.Status {
			case models.UpdateUpdated:
				updated = append(updated, fmt.Sprintf("%s: %s → %s", site, r.OldVersion, r.NewVersion))
			case models.UpdateUpToDate:
				upToDate = append(upToDate, site)
			default:
				failed = append(failed, fmt.Sprintf("%s: %s", site, firstNonEmpty(r.Error, r.Status)))
			}
		}
	}

	var b strings.Builder
	icon := "✅"
	if len(failed) > 0 || len(unfinished) > 0 {
		icon = "⚠️"
	}
	fmt.Fprintf(&b, "%s *Nightly WordPress core updates*: %d updated", icon, len(updated))
	if len(failed) > 0 {
		fmt.Fprintf(&b, ", %d failed", len(failed))
	}
	section := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		sort.Strings(items)
		fmt.Fprintf(&b, "\n*%s*", title)
		for _, it := range items {
			fmt.Fprintf(&b, "\n• %s", it)
		}
	}
	section("Failed", failed)
	section("Updated", updated)
	section("Already up to date", upToDate)
	section("Still running", unfinished)
	return b.String()
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
