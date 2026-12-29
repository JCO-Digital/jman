package agent

import (
	"context"
	"fmt"
	"math/rand"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/JCO-Digital/jman/internal/agent/logs"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/update"
	"github.com/JCO-Digital/jman/internal/verb"
)

// maxTrafficEntriesPerReport bounds how many finalized traffic entries —
// hourly and daily combined (see logs.Collect) — summed across every site
// on this server, and across both rotated and live log processing, a
// single report may include. jman-api enforces a 1MB request body limit; a
// worst-case entry (20 top pages + 20 top referrers, each key capped at
// maxKeyLength) runs roughly 12-13KB regardless of whether it covers an
// hour or a day, so this cap leaves a comfortable margin even on a server
// with many sites. Without it, a large backlog (e.g. months of untouched
// rotated logs, or simply many hours already elapsed in today's
// not-yet-rotated live file) could flush far more than that into one
// oversized report; anything beyond this budget is simply deferred to
// later cycles, not lost.
const maxTrafficEntriesPerReport = 40

// backlogCatchUpInterval is how soon the next collection cycle is scheduled
// when a report deferred backlog data, instead of waiting the full
// reportIntervalMinutes — so a large historical backlog (or simply many
// hours already elapsed in today's live log on first deployment) drains in
// a reasonable time rather than one small bounded chunk per ordinary
// interval. Once no more backlog remains, scheduling reverts to normal.
const backlogCatchUpInterval = 30 * time.Second

// RunService runs the agent's continuous collection and self-update loop
// until ctx is cancelled.
func RunService(ctx context.Context, cfg Config, version string) error {
	if err := lowerPriority(); err != nil {
		verb.LogPrintf(verb.Normal, "Running at normal priority: %v", err)
	}
	client := NewClient(cfg)
	checksums = client
	normalInterval := time.Duration(cfg.ReportIntervalMinutes) * time.Minute

	// A resettable timer (rather than a fixed ticker) lets each cycle choose
	// how soon the next one runs, based on whether it found backlog to
	// drain. Firing at 0 delay runs the first cycle immediately.
	reportTimer := time.NewTimer(0)
	defer reportTimer.Stop()

	var selfUpdateChan <-chan time.Time
	if cfg.SelfUpdateEnabled {
		// A few minutes of random jitter so many agents restarted around the
		// same time (e.g. after a fleet-wide reboot) don't all hit
		// api.github.com's rate limit in the same instant.
		jitter := time.Duration(rand.Intn(10*60)) * time.Second
		selfUpdateTicker := time.NewTicker(time.Duration(cfg.SelfUpdateCheckIntervalHours)*time.Hour + jitter)
		defer selfUpdateTicker.Stop()
		selfUpdateChan = selfUpdateTicker.C
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-reportTimer.C:
			hasBacklog, err := safeCollectAndReport(ctx, client, cfg, version)
			next := normalInterval
			if err != nil {
				// A failed send already retried internally with its own
				// backoff (see Client.SendReport) — don't compound that by
				// also hammering a possibly-down jman-api with a short
				// catch-up interval; wait the normal interval and retry.
				verb.LogPrintf(verb.Normal, "Collection failed: %v", err)
			} else if hasBacklog {
				verb.LogPrintf(verb.Verbose, "Backlog remains — checking again in %s instead of the usual %s", backlogCatchUpInterval, normalInterval)
				next = backlogCatchUpInterval
			}
			reportTimer.Reset(next)
		case <-selfUpdateChan:
			// On success this replaces the running process image and never
			// returns; on failure it logs and the loop continues.
			if err := CheckAndSelfUpdate(version); err != nil {
				verb.LogPrintf(verb.Normal, "Self-update check failed: %v", err)
			}
		}
	}
}

// RunOnce performs a single collection-and-report cycle, for --once/cron use.
func RunOnce(cfg Config, version string) error {
	client := NewClient(cfg)
	checksums = client
	hasBacklog, err := collectAndReport(context.Background(), client, cfg, version)
	if err == nil && hasBacklog {
		verb.LogPrintf(verb.Normal, "Backlog remains uncollected — run again soon (or use --service) to continue catching up")
	}
	return err
}

// reportRotationCounter rotates which site is first in line for the shared
// traffic budget each cycle (see rotateSites). Without this, a site that
// always happens to come after another site with a perpetually large
// backlog in manifest.Sites' fixed order would never get any budget at
// all — not just delayed, starved indefinitely, since the earlier site(s)
// exhaust the budget every single cycle in the same fixed order.
var reportRotationCounter int

// rotateSites returns sites reordered so that element `counter % len(sites)`
// comes first, wrapping around. Called with an ever-incrementing counter,
// this cycles every site through the "front of the queue" position over
// time, so budget starvation for any one site is temporary, not permanent.
func rotateSites(sites []models.AgentManifestSite, counter int) []models.AgentManifestSite {
	if len(sites) == 0 {
		return sites
	}
	offset := counter % len(sites)
	rotated := make([]models.AgentManifestSite, 0, len(sites))
	rotated = append(rotated, sites[offset:]...)
	rotated = append(rotated, sites[:offset]...)
	return rotated
}

// safeCollectAndReport wraps collectAndReport with a recover(), so a panic
// during collection (e.g. a forward-incompatible on-disk state file from an
// older agent version — this has happened before, see
// internal/agent/logs/state_test.go's
// TestHourAccumulator_AddHandlesNilMapsFromOldPersistedState) degrades to a
// failed cycle instead of crashing the process. Under systemd's
// Restart=always this loop's report cycle fires immediately on every
// process start (reportTimer above), before the self-update ticker ever
// gets a chance to run — so an unrecovered panic here would crash-loop the
// agent forever, unable to ever reach a newer release that might fix it.
func safeCollectAndReport(ctx context.Context, client *Client, cfg Config, version string) (bool, error) {
	return recoverPanic(func() (bool, error) {
		return collectAndReport(ctx, client, cfg, version)
	})
}

// recoverPanic runs fn, converting any panic into an error instead of
// letting it propagate — pulled out of safeCollectAndReport so the recover
// behavior itself can be unit tested without needing a full collection cycle
// to actually panic.
func recoverPanic(fn func() (bool, error)) (hasBacklog bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic during collection: %v\n%s", r, debug.Stack())
		}
	}()
	return fn()
}

// collectAndReport runs one collection cycle and reports whether it
// deferred any backlog (more rotated files, or more live-log lines, than
// this cycle's budget allowed) — see backlogCatchUpInterval.
func collectAndReport(ctx context.Context, client *Client, cfg Config, version string) (bool, error) {
	manifest, err := client.FetchManifest(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to fetch manifest: %w", err)
	}

	// jman-api's own version is a reliable signal that a newer jman-agent
	// release exists too, since every binary in this repo shares one
	// version per release — check immediately rather than waiting for the
	// periodic self-update ticker (internal/agent/selfupdate.go), which
	// could otherwise take up to selfUpdateCheckIntervalHours to notice.
	// This comparison is local (no network call); CheckAndSelfUpdate is
	// only invoked, and GitHub only hit, when a mismatch is actually found.
	if cfg.SelfUpdateEnabled {
		if newer, err := update.IsNewer(manifest.APIVersion, version); err != nil {
			verb.LogPrintf(verb.Normal, "Failed to compare agent version against jman-api's (%s): %v", manifest.APIVersion, err)
		} else if newer {
			verb.LogPrintf(verb.Normal, "jman-api is running %s (agent is %s) — checking for an agent update now", manifest.APIVersion, version)
			if err := CheckAndSelfUpdate(version); err != nil {
				verb.LogPrintf(verb.Normal, "Self-update check failed: %v", err)
			}
		}
	}

	report := models.AgentReport{
		CollectedAt:  time.Now().UTC().Format(time.RFC3339),
		AgentVersion: version,
	}

	// Log-tailing state is only persisted after a successful send (below),
	// so a failed report simply re-reads the same log range next cycle
	// instead of losing or duplicating traffic data.
	pendingLogStates := map[string]*logs.FileState{}

	// Shared across all sites in this cycle so a server with many
	// simultaneously-backlogged sites still produces one bounded report,
	// not one bounded-per-site report that's still too large in aggregate.
	remainingTrafficBudget := maxTrafficEntriesPerReport
	hasBacklog := false
	totalTrafficEntries := 0

	// Sites whose disk usage this report carries; they're marked measured
	// once it's sent, so a failed report measures them again.
	var diskMeasured []string

	sites := rotateSites(manifest.Sites, reportRotationCounter)
	reportRotationCounter++

	// WordPress data (plugins, core) runs on its own, slower schedule set
	// by jman-api; a site is only marked collected once the report holding
	// its data has been sent.
	wpData, wpCollected := collectWPDataForSites(ctx, manifest, time.Now())

	// File scans run on their own schedule too; a site's baseline is only
	// saved once the report holding its scan has been sent.
	scans, scansDone := collectScansForSites(ctx, cfg.StateDir, manifest, time.Now())

	for _, site := range sites {
		siteReport := models.AgentReportSite{SiteID: site.SiteID, WPData: wpData[site.SiteID], Scan: scans[site.SiteID]}

		if sitePath, err := ResolveSitePath(site.Domain, site.SiteUser); err != nil {
			skipTarget := "disk usage"
			if site.IsWordpress {
				skipTarget = "disk usage/wp-flags"
			}
			verb.LogPrintf(verb.Normal, "Skipping %s for %s: %v", skipTarget, site.Domain, err)
		} else {
			if diskUsageDue(site.SiteID, time.Now()) {
				if bytesUsed, err := CollectDiskUsage(sitePath); err != nil {
					verb.LogPrintf(verb.Normal, "Failed to measure disk usage for %s at %s: %v", site.Domain, sitePath, err)
				} else {
					siteReport.DiskUsageBytes = &bytesUsed
					diskMeasured = append(diskMeasured, site.SiteID)
				}
			}

			if site.IsWordpress {
				if flags, err := CollectWpFlags(sitePath); err != nil {
					verb.LogPrintf(verb.Normal, "Failed to read wp-config.php flags for %s at %s: %v", site.Domain, sitePath, err)
				} else {
					siteReport.IsMultisite = &flags.IsMultisite
					siteReport.DisallowFileMods = &flags.DisallowFileMods
					siteReport.AutoUpdateCore = &flags.AutoUpdateCore
					siteReport.WPEnvironmentType = &flags.EnvironmentType
					siteReport.WPEnvironmentComputed = &flags.EnvironmentComputed
				}
			}
		}

		// Access logs live under /sites/<domain>/logs (in its nginx/ link on
		// current SpinupWP servers) — a sibling of the site's content
		// directory, independent of how (or whether) that resolved above, so
		// a site with unresolvable content can still report traffic.
		logsDir := logs.SiteLogsDir(filepath.Join("/sites", site.Domain))
		if err := logs.MigrateLegacyState(cfg.StateDir, site.LegacySiteID, site.SiteID); err != nil {
			verb.LogPrintf(verb.Normal, "%s: %v", site.Domain, err)
		}
		logState, err := logs.LoadState(cfg.StateDir, site.SiteID)
		if err != nil {
			verb.LogPrintf(verb.Normal, "Failed to load log state for %s: %v", site.Domain, err)
		} else if hourly, daily, more, err := logs.Collect(logsDir, logState, time.Now(), remainingTrafficBudget, site.Domain); err != nil {
			verb.LogPrintf(verb.Normal, "Failed to collect traffic logs for %s at %s: %v", site.Domain, logsDir, err)
		} else {
			siteReport.TrafficHourly = hourly
			siteReport.TrafficDaily = daily
			siteReport.LastProbeSeenAt = logState.ProbeSeen()
			pendingLogStates[site.SiteID] = logState
			remainingTrafficBudget -= len(hourly) + len(daily)
			if remainingTrafficBudget < 0 {
				remainingTrafficBudget = 0
			}
			if more {
				hasBacklog = true
			}
			if len(hourly) > 0 || len(daily) > 0 {
				totalTrafficEntries += len(hourly) + len(daily)
				verb.LogPrintf(verb.Verbose, "%s: collected %d traffic hour(s), %d traffic day(s)", site.Domain, len(hourly), len(daily))
			}
		}

		report.Sites = append(report.Sites, siteReport)
	}

	if err := client.SendReport(ctx, report); err != nil {
		return false, fmt.Errorf("failed to send report: %w", err)
	}

	markWPCollected(wpCollected, time.Now())
	for _, siteID := range diskMeasured {
		markDiskUsage(siteID, time.Now())
	}
	saveScans(cfg.StateDir, scansDone, time.Now())

	for siteID, state := range pendingLogStates {
		if err := logs.SaveState(cfg.StateDir, siteID, state); err != nil {
			verb.LogPrintf(verb.Normal, "Failed to save log state for site %s: %v", siteID, err)
		}
	}

	verb.LogPrintf(verb.Normal, "Reported data for %d site(s), %d traffic entries (hourly+daily)", len(report.Sites), totalTrafficEntries)
	return hasBacklog, nil
}
