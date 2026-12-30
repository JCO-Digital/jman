package updatejobs

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/wpcli"
)

// A site's WP_ENVIRONMENT_TYPE follows its jman environment (see
// models.WPEnvironmentTypeFor). jman-agent reports the value in
// wp-config.php; when it differs, or when someone changes a site's
// environment, a wp_environment job sets it over SSH.

const interruptedWPEnvironmentReason = "jman-api restarted while this change was running; check WP_ENVIRONMENT_TYPE in the site's wp-config.php"

// wpEnvironmentName is the result name of wp_environment jobs.
const wpEnvironmentName = "WP_ENVIRONMENT_TYPE"

// WPEnvironmentSyncCreatedBy is the CreatedBy of the jobs queued because
// jman-agent found a site's WP_ENVIRONMENT_TYPE out of step.
const WPEnvironmentSyncCreatedBy = "environment-sync"

// After a job, a site whose agent still reports the old value isn't given
// another job for a while: the agent's report may have been read before
// the job ran (wpEnvironmentDoneCooldown), and a change that failed
// usually fails again until someone fixes the site
// (wpEnvironmentFailedCooldown).
const (
	wpEnvironmentDoneCooldown   = time.Hour
	wpEnvironmentFailedCooldown = 24 * time.Hour
)

// Seams for tests.
var (
	setWPEnvironment = func(site models.CliSite, envType string, rec *[]models.WPCLICall) error {
		// Skipped: it only edits wp-config.php.
		_, err := wpcli.RunWP(wpcli.CliOptions{SiteID: site.ID, SSH: site.SSH, Path: site.Path, SkipSiteCode: true, Timeout: wpcli.WriteTimeout, Record: rec},
			"config", "set", wpEnvironmentName, envType, "--type=constant")
		return err
	}
	// readWPEnvironment returns the environment type WordPress runs with.
	readWPEnvironment = func(site models.CliSite, rec *[]models.WPCLICall) (string, error) {
		// Skipped: WordPress knows it before it loads any plugin.
		res, err := wpcli.RunWP(wpcli.CliOptions{SiteID: site.ID, SSH: site.SSH, Path: site.Path, SkipSiteCode: true, Record: rec},
			"eval", "echo PHP_EOL, wp_get_environment_type();")
		if err != nil {
			return "", err
		}
		// The last line, after anything WordPress printed while loading.
		out := strings.TrimSpace(res.Output)
		return strings.TrimSpace(out[strings.LastIndex(out, "\n")+1:]), nil
	}
	latestWPEnvironmentJob = func(siteID string) (*models.UpdateJob, error) {
		return db.LatestSiteUpdateJob(siteID, models.UpdateJobKindWPEnvironment)
	}
	enqueueWPEnvironment = Enqueue
	wpEnvironmentNow     = time.Now
)

// effectiveWPEnvironment returns the environment type WordPress runs with
// for a WP_ENVIRONMENT_TYPE value in wp-config.php: production when it's
// unset or not one WordPress knows. So a production site whose
// wp-config.php doesn't set it is left as it is.
func effectiveWPEnvironment(value string) string {
	if models.ValidWPEnvironmentType(value) {
		return value
	}
	return models.WPEnvironmentProduction
}

func jobWPEnvironment(job models.UpdateJob) models.WPEnvironmentPayload {
	p, _ := models.DecodePayload[models.WPEnvironmentPayload](job)
	return p
}

// wpEnvironmentSyncMu makes checking for a site's latest job and queueing
// a new one atomic.
var wpEnvironmentSyncMu sync.Mutex

// SyncWPEnvironment queues a job that sets a site's WP_ENVIRONMENT_TYPE to
// match env, its jman environment, and returns it (nil when none is
// needed). current and computed are what the site's wp-config.php holds
// (nil current: unknown). explicit is set when someone just changed the
// site's environment: the job is then queued at high priority even when
// the current value is unknown or a recent job failed. Otherwise
// (jman-agent found the value out of step) it's queued only for a known
// value, at low priority, and not again soon after a job for the same
// value.
func SyncWPEnvironment(site models.ManagedSite, env models.SiteEnvironmentType, current *string, computed bool, by string, explicit bool) (*models.UpdateJob, error) {
	want := models.WPEnvironmentTypeFor(env)
	switch {
	case config.Cfg.WPEnvironmentSyncDisabled, want == "", !site.IsWordpress, !site.CanWPCLI:
		return nil, nil
	case site.Status != "deployed" && site.Status != "active":
		return nil, nil
	case computed:
		// Set by an expression (getenv, a condition) on purpose; jman
		// doesn't replace it.
		return nil, nil
	case current != nil && effectiveWPEnvironment(*current) == want:
		return nil, nil
	case current == nil && !explicit:
		return nil, nil
	}

	wpEnvironmentSyncMu.Lock()
	defer wpEnvironmentSyncMu.Unlock()
	latest, err := latestWPEnvironmentJob(site.ID)
	if err != nil {
		return nil, err
	}
	if latest != nil && jobWPEnvironment(*latest).Type == want {
		if latest.Active() {
			return nil, nil
		}
		if !explicit && latest.FinishedAt != nil {
			cooldown := wpEnvironmentDoneCooldown
			if latest.Status != models.UpdateJobDone || len(latest.Results) == 0 || latest.Results[0].Status == models.UpdateFailed {
				cooldown = wpEnvironmentFailedCooldown
			}
			if wpEnvironmentNow().Sub(*latest.FinishedAt) < cooldown {
				return nil, nil
			}
		}
	}

	job := models.NewUpdateJob(models.UpdateJobKindWPEnvironment, site.ID, models.WPEnvironmentPayload{Type: want})
	job.CreatedBy = by
	job.Priority = models.UpdateJobPriorityLow
	if explicit {
		job.Priority = models.UpdateJobPriorityHigh
	}
	if err := enqueueWPEnvironment(&job); err != nil {
		return nil, err
	}
	return &job, nil
}

// runWPEnvironment sets WP_ENVIRONMENT_TYPE in the site's wp-config.php,
// checks that WordPress now runs with it, and stores the new value.
func runWPEnvironment(job models.UpdateJob, site models.CliSite) {
	p := jobWPEnvironment(job)
	var calls []models.WPCLICall
	fail := func(msg string) {
		log.Printf("WP environment job %d on %s: %s", job.ID, site.Name, msg)
		r := models.UpdateResult{Name: wpEnvironmentName, Status: models.UpdateFailed, Error: msg}
		finishWPEnvironment(job, models.UpdateJobDone, r, calls, msg)
	}
	if !models.ValidWPEnvironmentType(p.Type) {
		fail(fmt.Sprintf("invalid environment type %q", p.Type))
		return
	}
	if err := setWPEnvironment(site, p.Type, &calls); err != nil {
		fail(err.Error())
		return
	}
	got, err := readWPEnvironment(site, &calls)
	if err != nil {
		fail("set, but WordPress's environment type couldn't be read: " + err.Error())
		return
	}
	if got != p.Type {
		fail(fmt.Sprintf("set in wp-config.php, but WordPress still runs as %q: WP_ENVIRONMENT_TYPE is probably defined somewhere else too", got))
		return
	}
	if err := db.SetSiteWPEnvironment(site.ID, p.Type, false); err != nil {
		log.Printf("WP environment job %d: %v", job.ID, err)
	}
	r := models.UpdateResult{Name: wpEnvironmentName, Status: models.UpdateDone, Note: "Set to " + p.Type}
	finishWPEnvironment(job, models.UpdateJobDone, r, calls, "")
}

// failWPEnvironment finishes a wp_environment job that changed nothing.
func failWPEnvironment(job models.UpdateJob, msg string) {
	r := models.UpdateResult{Name: wpEnvironmentName, Status: models.UpdateFailed, Error: msg}
	finishWPEnvironment(job, models.UpdateJobFailed, r, nil, msg)
}

func finishWPEnvironment(job models.UpdateJob, status string, r models.UpdateResult, calls []models.WPCLICall, errMsg string) {
	if len(calls) > 0 {
		if err := db.SetUpdateJobCalls(job.ID, calls); err != nil {
			log.Printf("WP environment job %d: failed to store wp-cli output: %v", job.ID, err)
		}
	}
	if err := db.FinishUpdateJob(job.ID, status, []models.UpdateResult{r}, nil, errMsg); err != nil {
		log.Printf("WP environment job %d: failed to record result: %v", job.ID, err)
	}
	writeWPEnvironmentLedger(job, r, errMsg)
}

// writeWPEnvironmentLedger records a finished wp_environment job in the
// site update ledger.
func writeWPEnvironmentLedger(job models.UpdateJob, r models.UpdateResult, jobErr string) {
	data := map[string]any{"action": job.Kind, "wp_environment_type": jobWPEnvironment(job).Type}
	status := models.LedgerChanged
	if r.Status == models.UpdateFailed {
		status = models.LedgerFailed
	}
	if jobErr != "" {
		data["error"] = jobErr
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		log.Printf("WP environment job %d: failed to encode ledger entry: %v", job.ID, err)
		return
	}
	if err := db.SaveSiteUpdateLedgerEntry(&models.SiteUpdateLedgerEntry{
		SiteID:     job.SiteID,
		UpdateType: "config",
		Status:     status,
		DataJSON:   string(encoded),
		UpdatedBy:  ledgerUser(job),
	}); err != nil {
		log.Printf("WP environment job %d: failed to write ledger entry: %v", job.ID, err)
	}
}
