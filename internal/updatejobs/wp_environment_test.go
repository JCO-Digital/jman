package updatejobs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
)

func stubWPEnvironment(t *testing.T, set func(string) error, read func() (string, error)) {
	t.Helper()
	oldSet, oldRead := setWPEnvironment, readWPEnvironment
	setWPEnvironment = func(_ models.CliSite, envType string, rec *[]models.WPCLICall) error {
		*rec = append(*rec, models.WPCLICall{Args: []string{"config", "set", wpEnvironmentName, envType}})
		return set(envType)
	}
	readWPEnvironment = func(models.CliSite, *[]models.WPCLICall) (string, error) { return read() }
	t.Cleanup(func() { setWPEnvironment, readWPEnvironment = oldSet, oldRead })
}

func wpEnvironmentJob(t *testing.T, envType string) models.UpdateJob {
	t.Helper()
	return createJob(t, models.NewUpdateJob(models.UpdateJobKindWPEnvironment, "", models.WPEnvironmentPayload{Type: envType}))
}

func TestRunWPEnvironment(t *testing.T) {
	setupRunnerTest(t)
	auto := "default"
	if err := db.SetSiteWpFlags(testSite, false, false, &auto); err != nil {
		t.Fatal(err)
	}
	var set []string
	stubWPEnvironment(t, func(v string) error { set = append(set, v); return nil }, func() (string, error) { return "staging", nil })

	job := wpEnvironmentJob(t, "staging")
	run(job)

	if len(set) != 1 || set[0] != "staging" {
		t.Errorf("set = %v", set)
	}
	stored := storedJob(t, job.ID)
	assertResults(t, stored.Results, []models.UpdateResult{{Name: wpEnvironmentName, Status: models.UpdateDone, Note: "Set to staging"}})
	flags, err := db.GetSiteWpFlags(testSite)
	if err != nil || flags == nil || flags.WPEnvironmentType == nil || *flags.WPEnvironmentType != "staging" {
		t.Errorf("stored flags = %+v, %v", flags, err)
	}
	entry, data := actionLedger(t)
	if entry.UpdateType != "config" || entry.Status != models.LedgerChanged || data["wp_environment_type"] != "staging" || data["action"] != "wp_environment" {
		t.Errorf("ledger = %+v %v", entry, data)
	}
}

// WordPress still running with another type means the constant is
// defined somewhere else too: the job fails and nothing is stored.
func TestRunWPEnvironmentNotEffective(t *testing.T) {
	setupRunnerTest(t)
	auto := "default"
	if err := db.SetSiteWpFlags(testSite, false, false, &auto); err != nil {
		t.Fatal(err)
	}
	stubWPEnvironment(t, func(string) error { return nil }, func() (string, error) { return "production", nil })

	job := wpEnvironmentJob(t, "staging")
	run(job)

	stored := storedJob(t, job.ID)
	if len(stored.Results) != 1 || stored.Results[0].Status != models.UpdateFailed || stored.Error == "" || len(stored.Calls) != 1 {
		t.Errorf("job = %+v", stored)
	}
	if flags, _ := db.GetSiteWpFlags(testSite); flags == nil || flags.WPEnvironmentType != nil {
		t.Errorf("stored flags = %+v", flags)
	}
	if entry, data := actionLedger(t); entry.Status != models.LedgerFailed || data["error"] == nil {
		t.Errorf("ledger = %+v %v", entry, data)
	}
}

func TestRunWPEnvironmentFails(t *testing.T) {
	setupRunnerTest(t)
	read := false
	stubWPEnvironment(t, func(string) error { return errors.New("Error: Unable to locate placement anchor.") }, func() (string, error) { read = true; return "", nil })

	job := wpEnvironmentJob(t, "development")
	run(job)

	stored := storedJob(t, job.ID)
	if read || len(stored.Results) != 1 || stored.Results[0].Status != models.UpdateFailed {
		t.Errorf("job = %+v, read = %t", stored, read)
	}
}

func TestSyncWPEnvironment(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	str := func(s string) *string { return &s }
	done := []models.UpdateResult{{Name: wpEnvironmentName, Status: models.UpdateDone}}
	failed := []models.UpdateResult{{Name: wpEnvironmentName, Status: models.UpdateFailed}}
	latestJob := func(envType, status string, finished *time.Time, results []models.UpdateResult) *models.UpdateJob {
		j := models.NewUpdateJob(models.UpdateJobKindWPEnvironment, "s1", models.WPEnvironmentPayload{Type: envType})
		j.Status, j.FinishedAt, j.Results = status, finished, results
		return &j
	}
	site := models.ManagedSite{ID: "s1", Domain: "example.com", IsWordpress: true, CanWPCLI: true, Status: "deployed"}

	cases := []struct {
		name     string
		site     models.ManagedSite
		env      models.SiteEnvironmentType
		current  *string
		computed bool
		explicit bool
		latest   *models.UpdateJob
		disabled bool
		want     string // queued type, "" for none
		priority models.UpdateJobPriority
	}{
		{name: "staging out of step", env: "staging", current: str("production"), want: "staging", priority: models.UpdateJobPriorityLow},
		{name: "archived is staging", env: "archived", current: str(""), want: "staging", priority: models.UpdateJobPriorityLow},
		{name: "local is changed for development", env: "development", current: str("local"), want: "development", priority: models.UpdateJobPriorityLow},
		{name: "in step", env: "staging", current: str("staging")},
		{name: "unset is production", env: "production", current: str("")},
		{name: "unknown value is production", env: "production", current: str("prod")},
		{name: "production made explicit", env: "production", current: str("staging"), want: "production", priority: models.UpdateJobPriorityLow},
		{name: "unclassified", env: "", current: str("staging")},
		{name: "computed", env: "staging", current: str(""), computed: true, explicit: true},
		{name: "unknown current", env: "staging"},
		{name: "unknown current, explicit", env: "staging", explicit: true, want: "staging", priority: models.UpdateJobPriorityHigh},
		{name: "not WordPress", site: models.ManagedSite{ID: "s1", CanWPCLI: true, Status: "deployed"}, env: "staging", current: str("")},
		{name: "no wp-cli", site: models.ManagedSite{ID: "s1", IsWordpress: true, Status: "deployed"}, env: "staging", current: str("")},
		{name: "paused", site: models.ManagedSite{ID: "s1", IsWordpress: true, CanWPCLI: true, Status: "paused"}, env: "staging", current: str("")},
		{name: "disabled", env: "staging", current: str(""), explicit: true, disabled: true},
		{name: "already queued", env: "staging", current: str(""), explicit: true, latest: latestJob("staging", models.UpdateJobQueued, nil, nil)},
		{name: "queued for another type", env: "staging", current: str(""), latest: latestJob("development", models.UpdateJobQueued, nil, nil), want: "staging", priority: models.UpdateJobPriorityLow},
		{name: "done recently", env: "staging", current: str(""), latest: latestJob("staging", models.UpdateJobDone, ago(30*time.Minute), done)},
		{name: "done a while ago", env: "staging", current: str(""), latest: latestJob("staging", models.UpdateJobDone, ago(2*time.Hour), done), want: "staging", priority: models.UpdateJobPriorityLow},
		{name: "failed today", env: "staging", current: str(""), latest: latestJob("staging", models.UpdateJobDone, ago(5*time.Hour), failed)},
		{name: "failed today, explicit", env: "staging", current: str(""), explicit: true, latest: latestJob("staging", models.UpdateJobDone, ago(5*time.Hour), failed), want: "staging", priority: models.UpdateJobPriorityHigh},
		{name: "failed yesterday", env: "staging", current: str(""), latest: latestJob("staging", models.UpdateJobInterrupted, ago(25*time.Hour), failed), want: "staging", priority: models.UpdateJobPriorityLow},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			oldLatest, oldEnqueue, oldNow, oldDisabled := latestWPEnvironmentJob, enqueueWPEnvironment, wpEnvironmentNow, config.Cfg.WPEnvironmentSyncDisabled
			t.Cleanup(func() {
				latestWPEnvironmentJob, enqueueWPEnvironment, wpEnvironmentNow, config.Cfg.WPEnvironmentSyncDisabled = oldLatest, oldEnqueue, oldNow, oldDisabled
			})
			latestWPEnvironmentJob = func(string) (*models.UpdateJob, error) { return c.latest, nil }
			var queued []models.UpdateJob
			enqueueWPEnvironment = func(j *models.UpdateJob) error { queued = append(queued, *j); return nil }
			wpEnvironmentNow = func() time.Time { return now }
			config.Cfg.WPEnvironmentSyncDisabled = c.disabled

			s := site
			if c.site.ID != "" {
				s = c.site
			}
			job, err := SyncWPEnvironment(s, c.env, c.current, c.computed, "someone", c.explicit)
			if err != nil {
				t.Fatal(err)
			}
			if c.want == "" {
				if job != nil || len(queued) != 0 {
					t.Errorf("queued %+v", queued)
				}
				return
			}
			if job == nil || len(queued) != 1 {
				t.Fatalf("queued %+v", queued)
			}
			if got := jobWPEnvironment(queued[0]).Type; got != c.want || queued[0].Priority != c.priority || queued[0].CreatedBy != "someone" {
				t.Errorf("queued %s at %v by %s, want %s at %v", got, queued[0].Priority, queued[0].CreatedBy, c.want, c.priority)
			}
		})
	}
}

func TestStartInterruptsWPEnvironment(t *testing.T) {
	setupRunnerTest(t)
	job := wpEnvironmentJob(t, "staging")
	if err := db.StartUpdateJob(job.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Start(ctx); err != nil {
		t.Fatal(err)
	}
	stored := storedJob(t, job.ID)
	if stored.Status != models.UpdateJobInterrupted || len(stored.Results) != 1 || stored.Results[0].Name != wpEnvironmentName {
		t.Errorf("job = %+v", stored)
	}
	if entry, data := actionLedger(t); entry.UpdateType != "config" || entry.Status != models.LedgerFailed || data["wp_environment_type"] != "staging" {
		t.Errorf("ledger = %+v %v", entry, data)
	}
}
