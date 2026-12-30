package updatejobs

import (
	"cmp"
	"log"
	"slices"
	"time"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/viesti"
)

const (
	// probeFresh is how old the newest probe in a site's access log may be,
	// and how old the agent's last look. Uptime checks run every few minutes.
	probeFresh = 6 * time.Hour
	// probeWait is how long an agent must have looked before no probe at all
	// means anything.
	probeWait = time.Hour
)

// liveCopyNote warns when a site's domain seems to lead to another copy than
// the one jman has, which happens when a site moves to another host and the
// old copy stays. It returns "" when the domain leads here.
func liveCopyNote(siteID string, now time.Time) string {
	const unknown = "can't tell whether the domain leads to this copy: "
	probes, err := db.GetAllSiteProbeSeen()
	if err != nil {
		log.Printf("Mail provision: %v", err)
		return unknown + "reading the agent's reports failed"
	}
	probe, ok := probes[siteID]
	if !ok {
		return unknown + "jman-agent doesn't report on it"
	}
	if now.Sub(probe.CheckedAt) > probeFresh {
		return unknown + "jman-agent hasn't reported lately"
	}
	if probe.LastSeenAt != nil && probe.CheckedAt.Sub(*probe.LastSeenAt) <= probeFresh {
		return ""
	}
	if probe.LastSeenAt == nil && probe.CheckedAt.Sub(probe.FirstCheckedAt) < probeWait {
		return unknown + "jman-agent has only just started looking"
	}
	// A missing probe only means something if the domain answers them.
	up, err := uptimeCheckPasses(siteID, now)
	if err != nil {
		log.Printf("Mail provision: %v", err)
	}
	if !up {
		return unknown + "its uptime check is paused, down or missing"
	}
	return "WARNING: the domain leads somewhere else; our uptime check gets an answer there, but never reaches this copy"
}

// sameDomainNote warns when jman has another live site with the same domain,
// since only one of them can be the one visitors get.
func sameDomainNote(siteID string) string {
	sites, err := db.ListManagedSites()
	if err != nil {
		log.Printf("Mail provision: %v", err)
		return ""
	}
	i := slices.IndexFunc(sites, func(s models.ManagedSite) bool { return s.ID == siteID })
	if i < 0 {
		return ""
	}
	for _, s := range sites {
		if s.ID != siteID && (s.Status == "deployed" || s.Status == "active") && viesti.SameURL("https://"+s.Domain, "https://"+sites[i].Domain) {
			return "WARNING: jman has another copy of this site, on " + cmp.Or(s.ServerName, "an unnamed server")
		}
	}
	return ""
}

// uptimeCheckPasses reports whether the site's default uptime check is on and
// got a good answer lately.
func uptimeCheckPasses(siteID string, now time.Time) (bool, error) {
	checks, err := db.ListMonitorChecks()
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(checks, func(c models.MonitorCheck) bool { return c.SiteID == siteID && c.IsDefault && c.Enabled })
	if i < 0 {
		return false, nil
	}
	statuses, err := db.GetAllMonitorStatuses()
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(statuses, func(s models.MonitorStatus) bool {
		return s.CheckID == checks[i].ID && !s.IsDown && s.FailureCount == 0 && now.Sub(s.LastChecked) <= probeFresh
	}), nil
}
