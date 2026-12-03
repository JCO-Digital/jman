package updatejobs

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
)

// The nightly plugin update: in the nightly run, every site's plugins get
// the updates its plugin policy asks for (models.PluginUpdatePolicy): none,
// the plugins with an open, unmuted vulnerability exposure (the default),
// or every plugin with an update. Each site gets one plugin update job (or
// more, past MaxPluginsPerRun plugins), the same job as "Update
// vulnerable" in the UI queues.

// Seams for tests.
var (
	allSitePlugins = db.GetAllSitePlugins
	pluginPolicies = db.GetEffectivePluginUpdatePolicies
	// activeUpdateJobs returns the queued and running jobs.
	activeUpdateJobs = func() ([]models.UpdateJob, error) { return db.ListUpdateJobs(time.Now()) }
	enqueuePlugins   = Enqueue
)

// nightlyPluginCandidate is a site the nightly plugin update updates, and
// the plugins it updates there.
type nightlyPluginCandidate struct {
	SiteID  string
	Plugins []models.PluginUpdateRequest
}

// hasPluginUpdate reports whether the cached plugin has an update the site
// can take, as the UI's availablePluginUpdate does.
func hasPluginUpdate(p models.WPPlugin) bool {
	return p.UpdateBlocked == "" && p.Update != "" && p.Update != "none" && p.Update != p.Version
}

// nightlyPluginCandidates returns the plugins to update tonight, by site
// ID, from each site's policy (policies; a site without one has the
// vulnerability policy) and its cached plugins:
//   - none: nothing.
//   - vuln: the plugins with an update and an open exposure that isn't
//     muted.
//   - all: every plugin with an update, except update-locked plugins that
//     aren't vulnerable: a lock means nobody updates the plugin unasked,
//     and its fix releases only matter for a vulnerability.
//
// Plugins that already have a job queued or running on the site (busy)
// are left to it. The runner still holds locked plugins to fix releases
// and skips updates the site can't take.
func nightlyPluginCandidates(exposures []models.VulnExposure, mutes []models.VulnMute, plugins []models.WPPlugin, policies map[string]models.PluginUpdatePolicy, locks []models.UpdateLock, busy map[string]map[string]bool) []nightlyPluginCandidate {
	type key struct{ site, slug string }
	muted := map[key]bool{}
	for _, m := range mutes {
		if m.Kind == models.VulnExposurePlugin && m.Open() {
			muted[key{m.SiteID, m.Slug}] = true
		}
	}
	vulnerable := map[key]bool{}
	for _, e := range exposures {
		k := key{e.SiteID, e.Slug}
		if e.Kind == models.VulnExposurePlugin && e.ResolvedAt == nil && !muted[k] {
			vulnerable[k] = true
		}
	}
	siteLocks := map[string]*models.SiteLocks{}
	for _, l := range locks {
		sl := siteLocks[l.SiteID]
		if sl == nil {
			sl = &models.SiteLocks{Plugins: map[string]models.UpdateLock{}}
			siteLocks[l.SiteID] = sl
		}
		if l.Plugin == "" {
			sl.Site = &l
		} else {
			sl.Plugins[l.Plugin] = l
		}
	}

	bySite := map[string][]models.PluginUpdateRequest{}
	for _, p := range plugins {
		if !hasPluginUpdate(p) || busy[p.SiteID][p.Name] {
			continue
		}
		policy := policies[p.SiteID]
		if !policy.Valid() {
			policy = models.PluginPolicyVuln
		}
		vuln := vulnerable[key{p.SiteID, p.Name}]
		switch policy {
		case models.PluginPolicyVuln:
			if !vuln {
				continue
			}
		case models.PluginPolicyAll:
			if sl := siteLocks[p.SiteID]; !vuln && sl != nil && sl.PluginLocked(p.Name) {
				continue
			}
		default:
			continue
		}
		bySite[p.SiteID] = append(bySite[p.SiteID], models.PluginUpdateRequest{Name: p.Name, OldVersion: p.Version})
	}

	var out []nightlyPluginCandidate
	for site, reqs := range bySite {
		sort.Slice(reqs, func(i, j int) bool { return reqs[i].Name < reqs[j].Name })
		for len(reqs) > 0 {
			n := min(len(reqs), MaxPluginsPerRun)
			out = append(out, nightlyPluginCandidate{SiteID: site, Plugins: reqs[:n]})
			reqs = reqs[n:]
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SiteID < out[j].SiteID })
	return out
}

// busyPlugins returns the plugins of the queued and running plugin jobs
// (updates, ZIP updates, and management actions), by site ID and slug.
func busyPlugins(jobs []models.UpdateJob) map[string]map[string]bool {
	busy := map[string]map[string]bool{}
	for _, job := range jobs {
		if !job.Active() {
			continue
		}
		var names []string
		switch {
		case job.Kind == models.UpdateJobKindPlugins || models.IsPluginActionKind(job.Kind):
			for _, p := range jobPlugins(job) {
				names = append(names, p.Name)
			}
		case job.Kind == models.UpdateJobKindInstall:
			if p := jobInstall(job).Plugin; p != "" {
				names = append(names, p)
			}
		}
		for _, n := range names {
			if busy[job.SiteID] == nil {
				busy[job.SiteID] = map[string]bool{}
			}
			busy[job.SiteID][n] = true
		}
	}
	return busy
}

// queueNightlyPlugins queues tonight's plugin updates and returns their
// job IDs.
func queueNightlyPlugins(exposures []models.VulnExposure, mutes []models.VulnMute, locks []models.UpdateLock, names map[string]string) []int64 {
	plugins, err := allSitePlugins()
	if err != nil {
		log.Printf("Nightly plugin update: %v", err)
		return nil
	}
	policies, err := pluginPolicies()
	if err != nil {
		log.Printf("Nightly plugin update: %v", err)
		return nil
	}
	active, err := activeUpdateJobs()
	if err != nil {
		log.Printf("Nightly plugin update: %v", err)
		return nil
	}

	var ids []int64
	for _, c := range nightlyPluginCandidates(exposures, mutes, plugins, policies, locks, busyPlugins(active)) {
		if names != nil && names[c.SiteID] == "" {
			continue
		}
		job := models.NewUpdateJob(models.UpdateJobKindPlugins, c.SiteID, models.PluginsPayload{Plugins: c.Plugins})
		job.CreatedBy = NightlyCreatedBy
		// Nobody waits for it; it ages to normal if it waits long.
		job.Priority = models.UpdateJobPriorityLow
		if err := enqueuePlugins(&job); err != nil {
			log.Printf("Nightly plugin update: failed to queue %s: %v", c.SiteID, err)
			continue
		}
		ids = append(ids, job.ID)
	}
	if len(ids) > 0 {
		log.Printf("Nightly plugin update: queued %d plugin update job(s)", len(ids))
	}
	return ids
}

// nightlyPluginSummary is the Slack message about the nightly plugin
// update's jobs: which plugins were updated (by site), failed, held back,
// or already up to date, and which sites aren't done yet. It's empty when
// there were no jobs.
func nightlyPluginSummary(jobs []models.UpdateJob, names map[string]string) string {
	if len(jobs) == 0 {
		return ""
	}
	name := func(id string) string {
		if n := names[id]; n != "" {
			return n
		}
		return id
	}
	updatedBySite := map[string][]string{}
	var failed, skipped, upToDate, unfinished []string
	updatedCount := 0
	for _, job := range jobs {
		site := name(job.SiteID)
		switch {
		case job.Active():
			unfinished = append(unfinished, site)
			continue
		case len(job.Results) == 0:
			failed = append(failed, fmt.Sprintf("%s: %s", site, firstNonEmpty(job.Error, job.Status)))
			continue
		}
		for _, r := range job.Results {
			switch r.Status {
			case models.UpdateUpdated:
				updatedCount++
				updatedBySite[site] = append(updatedBySite[site], fmt.Sprintf("%s %s → %s", r.Name, r.OldVersion, r.NewVersion))
			case models.UpdateUpToDate:
				upToDate = append(upToDate, fmt.Sprintf("%s: %s", site, r.Name))
			case models.UpdateSkippedLocked, models.UpdateSkippedRequirements:
				skipped = append(skipped, fmt.Sprintf("%s: %s (%s)", site, r.Name, firstNonEmpty(r.Note, r.Status)))
			default:
				failed = append(failed, fmt.Sprintf("%s: %s: %s", site, r.Name, firstNonEmpty(r.Error, r.Status)))
			}
		}
	}
	var updated []string
	for site, items := range updatedBySite {
		sort.Strings(items)
		updated = append(updated, fmt.Sprintf("%s: %s", site, strings.Join(items, ", ")))
	}

	var b strings.Builder
	icon := "✅"
	if len(failed) > 0 || len(unfinished) > 0 {
		icon = "⚠️"
	}
	fmt.Fprintf(&b, "%s *Nightly plugin updates*: %d updated", icon, updatedCount)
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
	section("Held back", skipped)
	section("Already up to date", upToDate)
	section("Still running", unfinished)
	return b.String()
}
