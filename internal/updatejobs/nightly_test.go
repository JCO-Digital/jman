package updatejobs

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/models"
)

func TestNightlyWindowStart(t *testing.T) {
	at := func(day, hour, min int) time.Time { return time.Date(2026, 11, day, hour, min, 0, 0, time.Local) }
	cases := []struct {
		name      string
		now       time.Time
		hour      int
		wantStart time.Time
		wantIn    bool
	}{
		{"at the start", at(5, 3, 0), 3, at(5, 3, 0), true},
		{"inside", at(5, 5, 59), 3, at(5, 3, 0), true},
		{"before", at(5, 2, 59), 3, at(4, 3, 0), false},
		{"after", at(5, 6, 0), 3, at(5, 3, 0), false},
		{"across midnight", at(5, 0, 30), 22, at(4, 22, 0), true},
		{"across midnight, over", at(5, 1, 0), 22, at(4, 22, 0), false},
	}
	for _, tc := range cases {
		start, in := nightlyWindowStart(tc.now, tc.hour)
		if in != tc.wantIn || (in && !start.Equal(tc.wantStart)) {
			t.Errorf("%s: nightlyWindowStart(%s, %d) = %s, %v; want %s, %v", tc.name, tc.now.Format("15:04"), tc.hour, start, in, tc.wantStart, tc.wantIn)
		}
	}
}

func TestNightlyCoreCandidates(t *testing.T) {
	now := time.Now()
	core := func(site string) models.VulnExposure {
		return models.VulnExposure{Kind: models.VulnExposureCore, Slug: models.CoreExposureSlug, SiteID: site, Version: "6.8.1"}
	}
	exposures := []models.VulnExposure{
		core("vulnerable"),
		core("muted"),
		core("lifted-mute"),
		core("major-only"),
		core("no-core-data"),
		{Kind: models.VulnExposurePlugin, Slug: "akismet", SiteID: "plugin-only"},
		{Kind: models.VulnExposureCore, Slug: models.CoreExposureSlug, SiteID: "resolved", ResolvedAt: &now},
	}
	mutes := []models.VulnMute{
		{Kind: models.VulnExposureCore, SiteID: "muted", Status: models.VulnMuteNeedsReview},
		{Kind: models.VulnExposureCore, SiteID: "lifted-mute", Status: models.VulnMuteLifted},
		{Kind: models.VulnExposurePlugin, SiteID: "vulnerable", Status: models.VulnMuteActive},
	}
	minor := func(site string) models.SiteCore {
		return models.SiteCore{SiteID: site, Version: "6.8.1", MinorUpdate: "6.8.3"}
	}
	cores := []models.SiteCore{
		minor("vulnerable"), minor("muted"), minor("lifted-mute"), minor("plugin-only"), minor("resolved"),
		{SiteID: "major-only", Version: "6.8.1", MajorUpdate: "6.9"},
		// Nightly policies: no vulnerability needed.
		minor("nightly-minor"),
		{SiteID: "nightly-minor-major-only", Version: "6.8.1", MajorUpdate: "6.9"},
		{SiteID: "nightly-major", Version: "6.8.1", MinorUpdate: "6.8.3", MajorUpdate: "6.9"},
		minor("nightly-major-minor-only"),
		{SiteID: "nightly-major-current", Version: "6.9"},
		// Update-locked: held to minor updates, and left out without one.
		{SiteID: "locked-major", Version: "6.8.1", MinorUpdate: "6.8.3", MajorUpdate: "6.9"},
		{SiteID: "locked-major-only", Version: "6.8.1", MajorUpdate: "6.9"},
	}
	policies := map[string]models.CoreUpdatePolicy{
		"locked-major":             models.CorePolicyMajor,
		"locked-major-only":        models.CorePolicyMajor,
		"vulnerable":               models.CorePolicyVulnMinor,
		"nightly-minor":            models.CorePolicyMinor,
		"nightly-minor-major-only": models.CorePolicyMinor,
		"nightly-major":            models.CorePolicyMajor,
		"nightly-major-minor-only": models.CorePolicyMajor,
		"nightly-major-current":    models.CorePolicyMajor,
		// A vulnerable site on a nightly policy is updated once.
		"muted": models.CorePolicyMinor,
	}

	locked := map[string]bool{"locked-major": true, "locked-major-only": true}
	got := nightlyCoreCandidates(exposures, mutes, cores, policies, locked)
	var ids []string
	for _, c := range got {
		ids = append(ids, c.SiteID+":"+c.Target)
	}
	want := "lifted-mute:minor,locked-major:minor,muted:minor,nightly-major:major,nightly-major-minor-only:major,nightly-minor:minor,vulnerable:minor"
	if strings.Join(ids, ",") != want {
		t.Errorf("candidates = %v, want %s", ids, want)
	}
}

// stubNightly replaces the nightly run's seams. Jobs it "queues" finish at
// once as updated; sites in active already have a core job.
func stubNightly(t *testing.T, now time.Time, last *models.UpdateJob, active map[string]bool) (queued *[]models.UpdateJob, sent *[]string) {
	t.Helper()
	oldNow, oldLast, oldExp, oldMutes, oldCore, oldEnqueue, oldGet, oldSlack, oldNames, oldPoll :=
		nightlyNow, latestNightlyJob, openExposures, openMutes, allSiteCore, enqueueCore, getJob, sendNightlySlack, siteNames, nightlyPollPeriod
	oldPolicies, oldLocks := corePolicies, allUpdateLocks
	oldCoreOn, oldPluginsOn, oldPlugins, oldPluginPolicies, oldActive, oldEnqueuePlugins :=
		nightlyCoreOn, nightlyPluginsOn, allSitePlugins, pluginPolicies, activeUpdateJobs, enqueuePlugins
	t.Cleanup(func() {
		nightlyNow, latestNightlyJob, openExposures, openMutes, allSiteCore, enqueueCore, getJob, sendNightlySlack, siteNames, nightlyPollPeriod =
			oldNow, oldLast, oldExp, oldMutes, oldCore, oldEnqueue, oldGet, oldSlack, oldNames, oldPoll
		corePolicies, allUpdateLocks = oldPolicies, oldLocks
		nightlyCoreOn, nightlyPluginsOn, allSitePlugins, pluginPolicies, activeUpdateJobs, enqueuePlugins =
			oldCoreOn, oldPluginsOn, oldPlugins, oldPluginPolicies, oldActive, oldEnqueuePlugins
	})
	corePolicies = func() (map[string]models.CoreUpdatePolicy, error) { return nil, nil }
	allUpdateLocks = func() ([]models.UpdateLock, error) { return nil, nil }
	// Core only; the plugin tests turn plugins on.
	nightlyCoreOn = func() bool { return true }
	nightlyPluginsOn = func() bool { return false }
	allSitePlugins = func() ([]models.WPPlugin, error) { return nil, nil }
	pluginPolicies = func() (map[string]models.PluginUpdatePolicy, error) { return nil, nil }
	activeUpdateJobs = func() ([]models.UpdateJob, error) { return nil, nil }

	jobs := map[int64]*models.UpdateJob{}
	queued, sent = &[]models.UpdateJob{}, &[]string{}
	nightlyNow = func() time.Time { return now }
	nightlyPollPeriod = time.Millisecond
	latestNightlyJob = func() (*models.UpdateJob, error) { return last, nil }
	openExposures = func() ([]models.VulnExposure, error) {
		return []models.VulnExposure{
			{Kind: models.VulnExposureCore, SiteID: "s1"},
			{Kind: models.VulnExposureCore, SiteID: "s2"},
			{Kind: models.VulnExposureCore, SiteID: "removed"},
		}, nil
	}
	openMutes = func() ([]models.VulnMute, error) { return nil, nil }
	allSiteCore = func() ([]models.SiteCore, error) {
		return []models.SiteCore{
			{SiteID: "s1", Version: "6.8.1", MinorUpdate: "6.8.3"},
			{SiteID: "s2", Version: "6.7.1", MinorUpdate: "6.7.4"},
			{SiteID: "removed", Version: "6.7.1", MinorUpdate: "6.7.4"},
		}, nil
	}
	enqueueCore = func(job *models.UpdateJob) error {
		if active[job.SiteID] {
			return ErrCoreJobActive
		}
		job.ID = int64(len(jobs) + 1)
		job.CreatedAt = now
		*queued = append(*queued, *job)
		done := *job
		done.Status = models.UpdateJobDone
		done.Results = []models.UpdateResult{{Name: "WordPress", Status: models.UpdateUpdated, OldVersion: "6.8.1", NewVersion: "6.8.3"}}
		jobs[job.ID] = &done
		return nil
	}
	enqueuePlugins = func(job *models.UpdateJob) error {
		job.ID = int64(len(jobs) + 1)
		job.CreatedAt = now
		*queued = append(*queued, *job)
		done := *job
		done.Status = models.UpdateJobDone
		for _, p := range jobPlugins(*job) {
			done.Results = append(done.Results, models.UpdateResult{Name: p.Name, Status: models.UpdateUpdated, OldVersion: p.OldVersion, NewVersion: "9.9"})
		}
		jobs[job.ID] = &done
		return nil
	}
	getJob = func(id int64) (*models.UpdateJob, error) { return jobs[id], nil }
	sendNightlySlack = func(msg string) error { *sent = append(*sent, msg); return nil }
	siteNames = func() map[string]string { return map[string]string{"s1": "one.example.com", "s2": "two.example.com"} }
	return queued, sent
}

func TestRunNightlyCoreIfDue(t *testing.T) {
	night := time.Date(2026, 11, 5, 3, 5, 0, 0, time.Local)

	// "removed" isn't in the site list, so it's left out.
	queued, sent := stubNightly(t, night, nil, nil)
	runNightlyIfDue(context.Background(), 3)
	if len(*queued) != 2 {
		t.Fatalf("queued %d jobs, want 2 (not the removed site)", len(*queued))
	}
	for _, job := range *queued {
		p := jobCore(job)
		if job.Kind != models.UpdateJobKindCore || p.Target != "minor" || p.AllowMajor || job.CreatedBy != NightlyCreatedBy {
			t.Errorf("job = %+v, payload %+v", job, p)
		}
	}
	if len(*sent) != 1 || !strings.Contains((*sent)[0], "2 updated") || !strings.Contains((*sent)[0], "one.example.com: 6.8.1 → 6.8.3") {
		t.Errorf("Slack summary = %q", *sent)
	}

	// Already run tonight: nothing is queued again.
	queued, sent = stubNightly(t, night.Add(time.Hour), &models.UpdateJob{CreatedAt: night}, nil)
	runNightlyIfDue(context.Background(), 3)
	if len(*queued) != 0 || len(*sent) != 0 {
		t.Errorf("ran twice in one night: queued %d, sent %d", len(*queued), len(*sent))
	}

	// Last night's run doesn't count for tonight.
	queued, _ = stubNightly(t, night, &models.UpdateJob{CreatedAt: night.AddDate(0, 0, -1)}, nil)
	runNightlyIfDue(context.Background(), 3)
	if len(*queued) != 2 {
		t.Errorf("queued %d jobs after last night's run, want 2", len(*queued))
	}

	// Outside the window nothing happens.
	queued, _ = stubNightly(t, night.Add(-2*time.Hour), nil, nil)
	runNightlyIfDue(context.Background(), 3)
	if len(*queued) != 0 {
		t.Errorf("queued %d jobs outside the window", len(*queued))
	}

	// A site with a core update already queued is left to it.
	queued, _ = stubNightly(t, night, nil, map[string]bool{"s1": true})
	runNightlyIfDue(context.Background(), 3)
	if len(*queued) != 1 || (*queued)[0].SiteID != "s2" {
		t.Errorf("queued = %+v, want only s2", *queued)
	}

	// A site on the major policy gets a major job, still without
	// AllowMajor, so an update lock keeps it on minor updates.
	queued, _ = stubNightly(t, night, nil, nil)
	corePolicies = func() (map[string]models.CoreUpdatePolicy, error) {
		return map[string]models.CoreUpdatePolicy{"s1": models.CorePolicyMajor}, nil
	}
	runNightlyIfDue(context.Background(), 3)
	for _, job := range *queued {
		p := jobCore(job)
		want := map[string]string{"s1": "major", "s2": "minor"}[job.SiteID]
		if p.Target != want || p.AllowMajor {
			t.Errorf("%s: payload %+v, want target %s without AllowMajor", job.SiteID, p, want)
		}
	}

	// With a site lock (not a plugin lock) it gets a minor job instead.
	queued, _ = stubNightly(t, night, nil, nil)
	corePolicies = func() (map[string]models.CoreUpdatePolicy, error) {
		return map[string]models.CoreUpdatePolicy{"s1": models.CorePolicyMajor, "s2": models.CorePolicyMajor}, nil
	}
	allUpdateLocks = func() ([]models.UpdateLock, error) {
		return []models.UpdateLock{{SiteID: "s1"}, {SiteID: "s2", Plugin: "akismet"}}, nil
	}
	runNightlyIfDue(context.Background(), 3)
	for _, job := range *queued {
		want := map[string]string{"s1": "minor", "s2": "major"}[job.SiteID]
		if p := jobCore(job); p.Target != want {
			t.Errorf("locked %s: target %s, want %s", job.SiteID, p.Target, want)
		}
	}

	// No candidates, or all already being updated: no Slack message.
	_, sent = stubNightly(t, night, nil, map[string]bool{"s1": true, "s2": true})
	runNightlyIfDue(context.Background(), 3)
	if len(*sent) != 0 {
		t.Errorf("sent %q with nothing queued", *sent)
	}
}

func TestNightlySummary(t *testing.T) {
	jobs := []models.UpdateJob{
		{SiteID: "s1", Status: models.UpdateJobDone, Results: []models.UpdateResult{{Status: models.UpdateUpdated, OldVersion: "6.8.1", NewVersion: "6.8.3"}}},
		{SiteID: "s2", Status: models.UpdateJobDone, Results: []models.UpdateResult{{Status: models.UpdateFailed, Error: "Error: Could not create directory."}}},
		{SiteID: "s3", Status: models.UpdateJobFailed, Error: "site not reachable via WP-CLI"},
		{SiteID: "s4", Status: models.UpdateJobDone, Results: []models.UpdateResult{{Status: models.UpdateUpToDate}}},
		{SiteID: "s5", Status: models.UpdateJobRunning},
	}
	msg := nightlySummary(jobs, map[string]string{"s1": "one.example.com"})
	for _, want := range []string{
		"⚠️ *Nightly WordPress core updates*: 1 updated, 2 failed",
		"• one.example.com: 6.8.1 → 6.8.3",
		"• s2: Error: Could not create directory.",
		"• s3: site not reachable via WP-CLI",
		"*Already up to date*\n• s4",
		"*Still running*\n• s5",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("summary lacks %q:\n%s", want, msg)
		}
	}
	if nightlySummary(nil, nil) != "" {
		t.Error("summary for no jobs isn't empty")
	}
}

func TestNightlyPluginCandidates(t *testing.T) {
	now := time.Now()
	exp := func(site, slug string) models.VulnExposure {
		return models.VulnExposure{Kind: models.VulnExposurePlugin, Slug: slug, SiteID: site, Version: "1.0"}
	}
	exposures := []models.VulnExposure{
		exp("vuln", "akismet"),
		exp("vuln", "muted"),
		exp("vuln", "lifted"),
		exp("vuln", "no-update"),
		exp("vuln", "blocked"),
		exp("vuln", "busy"),
		exp("all-locked", "vulnerable-locked"),
		exp("none", "akismet"),
		{Kind: models.VulnExposurePlugin, Slug: "resolved", SiteID: "vuln", ResolvedAt: &now},
		{Kind: models.VulnExposureCore, Slug: models.CoreExposureSlug, SiteID: "vuln"},
	}
	mutes := []models.VulnMute{
		{Kind: models.VulnExposurePlugin, Slug: "muted", SiteID: "vuln", Status: models.VulnMuteActive},
		{Kind: models.VulnExposurePlugin, Slug: "lifted", SiteID: "vuln", Status: models.VulnMuteLifted},
		// A core mute doesn't mute a plugin.
		{Kind: models.VulnExposureCore, Slug: "akismet", SiteID: "vuln", Status: models.VulnMuteActive},
	}
	upd := func(site, slug string) models.WPPlugin {
		return models.WPPlugin{SiteID: site, Name: slug, Version: "1.0", Update: "1.1"}
	}
	plugins := []models.WPPlugin{
		upd("vuln", "akismet"), upd("vuln", "muted"), upd("vuln", "lifted"), upd("vuln", "resolved"),
		upd("vuln", "not-vulnerable"), upd("vuln", "busy"),
		{SiteID: "vuln", Name: "no-update", Version: "1.0", Update: "none"},
		{SiteID: "vuln", Name: "blocked", Version: "1.0", Update: "1.1", UpdateBlocked: "requires PHP 8.4"},
		// No policy: the vulnerability policy.
		upd("default", "plain"),
		upd("none", "akismet"),
		upd("all", "a"), upd("all", "b"),
		{SiteID: "all", Name: "current", Version: "1.1", Update: "1.1"},
		upd("all-locked", "locked"), upd("all-locked", "vulnerable-locked"), upd("all-locked", "free"),
		upd("all-site-locked", "x"),
	}
	policies := map[string]models.PluginUpdatePolicy{
		"vuln":            models.PluginPolicyVuln,
		"none":            models.PluginPolicyNone,
		"all":             models.PluginPolicyAll,
		"all-locked":      models.PluginPolicyAll,
		"all-site-locked": models.PluginPolicyAll,
	}
	locks := []models.UpdateLock{
		{SiteID: "all-locked", Plugin: "locked"},
		{SiteID: "all-locked", Plugin: "vulnerable-locked"},
		{SiteID: "all-site-locked"},
	}
	busy := map[string]map[string]bool{"vuln": {"busy": true}}

	var got []string
	for _, c := range nightlyPluginCandidates(exposures, mutes, plugins, policies, locks, busy) {
		var names []string
		for _, p := range c.Plugins {
			if p.OldVersion != "1.0" {
				t.Errorf("%s/%s: old version %q", c.SiteID, p.Name, p.OldVersion)
			}
			names = append(names, p.Name)
		}
		got = append(got, c.SiteID+":"+strings.Join(names, "+"))
	}
	want := "all:a+b,all-locked:free+vulnerable-locked,vuln:akismet+lifted"
	if strings.Join(got, ",") != want {
		t.Errorf("candidates = %v, want %s", got, want)
	}

	// Past MaxPluginsPerRun plugins a site gets more than one job.
	var many []models.WPPlugin
	for i := range MaxPluginsPerRun + 1 {
		many = append(many, upd("big", fmt.Sprintf("p%03d", i)))
	}
	chunks := nightlyPluginCandidates(nil, nil, many, map[string]models.PluginUpdatePolicy{"big": models.PluginPolicyAll}, nil, nil)
	if len(chunks) != 2 || len(chunks[0].Plugins) != MaxPluginsPerRun || len(chunks[1].Plugins) != 1 {
		t.Errorf("chunks = %d", len(chunks))
	}
}

func TestBusyPlugins(t *testing.T) {
	jobs := []models.UpdateJob{
		models.NewUpdateJob(models.UpdateJobKindPlugins, "s1", models.PluginsPayload{Plugins: []models.PluginUpdateRequest{{Name: "a"}}}),
		models.NewUpdateJob(models.UpdateJobKindDelete, "s1", models.PluginsPayload{Plugins: []models.PluginUpdateRequest{{Name: "b"}}}),
		models.NewUpdateJob(models.UpdateJobKindInstall, "s2", models.InstallPayload{Source: "c.zip", Plugin: "c"}),
		models.NewUpdateJob(models.UpdateJobKindPlugins, "s3", models.PluginsPayload{Plugins: []models.PluginUpdateRequest{{Name: "done"}}}),
		models.NewUpdateJob(models.UpdateJobKindCore, "s4", models.CorePayload{Target: "minor"}),
	}
	for i := range jobs {
		jobs[i].Status = models.UpdateJobQueued
	}
	jobs[1].Status = models.UpdateJobRunning
	jobs[3].Status = models.UpdateJobDone
	busy := busyPlugins(jobs)
	if !busy["s1"]["a"] || !busy["s1"]["b"] || !busy["s2"]["c"] || busy["s3"]["done"] || len(busy) != 2 {
		t.Errorf("busy = %v", busy)
	}
}

func TestRunNightlyPlugins(t *testing.T) {
	night := time.Date(2026, 11, 5, 3, 5, 0, 0, time.Local)
	setup := func(coreOn bool) (*[]models.UpdateJob, *[]string) {
		queued, sent := stubNightly(t, night, nil, nil)
		nightlyCoreOn = func() bool { return coreOn }
		nightlyPluginsOn = func() bool { return true }
		openExposures = func() ([]models.VulnExposure, error) {
			return []models.VulnExposure{
				{Kind: models.VulnExposureCore, SiteID: "s1"},
				{Kind: models.VulnExposurePlugin, Slug: "akismet", SiteID: "s1"},
				{Kind: models.VulnExposurePlugin, Slug: "akismet", SiteID: "removed"},
			}, nil
		}
		allSitePlugins = func() ([]models.WPPlugin, error) {
			return []models.WPPlugin{
				{SiteID: "s1", Name: "akismet", Version: "5.0", Update: "5.1"},
				{SiteID: "s1", Name: "jetpack", Version: "1.0", Update: "2.0"},
				{SiteID: "s2", Name: "jetpack", Version: "1.0", Update: "2.0"},
				{SiteID: "removed", Name: "akismet", Version: "5.0", Update: "5.1"},
			}, nil
		}
		return queued, sent
	}

	// Plugins only, default policy: only s1's vulnerable akismet, and not
	// the removed site's.
	queued, sent := setup(false)
	runNightlyIfDue(context.Background(), 3)
	if len(*queued) != 1 {
		t.Fatalf("queued %d jobs, want 1", len(*queued))
	}
	job := (*queued)[0]
	if ps := jobPlugins(job); job.Kind != models.UpdateJobKindPlugins || job.SiteID != "s1" || len(ps) != 1 || ps[0].Name != "akismet" ||
		ps[0].OldVersion != "5.0" || jobPluginsPayload(job).AllowMajor || job.CreatedBy != NightlyCreatedBy || job.Priority != models.UpdateJobPriorityLow {
		t.Errorf("job = %+v, payload %s", job, job.Payload)
	}
	if len(*sent) != 1 || !strings.Contains((*sent)[0], "*Nightly plugin updates*: 1 updated") || !strings.Contains((*sent)[0], "one.example.com: akismet 5.0 → 9.9") {
		t.Errorf("Slack summary = %q", *sent)
	}

	// With core on too, and s2 on "all": s1's core job (the only core
	// exposure), two plugin jobs and a
	// summary for each.
	queued, sent = setup(true)
	pluginPolicies = func() (map[string]models.PluginUpdatePolicy, error) {
		return map[string]models.PluginUpdatePolicy{"s2": models.PluginPolicyAll}, nil
	}
	runNightlyIfDue(context.Background(), 3)
	kinds := map[string]int{}
	for _, j := range *queued {
		kinds[j.Kind]++
	}
	if kinds[models.UpdateJobKindCore] != 1 || kinds[models.UpdateJobKindPlugins] != 2 {
		t.Errorf("queued %v, want 1 core and 2 plugin jobs", kinds)
	}
	if len(*sent) != 2 || !strings.Contains((*sent)[0], "core updates") || !strings.Contains((*sent)[1], "two.example.com: jetpack 1.0 → 9.9") {
		t.Errorf("Slack summaries = %q", *sent)
	}

	// A plugin already being updated is left to that job.
	queued, _ = setup(false)
	activeUpdateJobs = func() ([]models.UpdateJob, error) {
		j := models.NewUpdateJob(models.UpdateJobKindPlugins, "s1", models.PluginsPayload{Plugins: []models.PluginUpdateRequest{{Name: "akismet"}}})
		j.Status = models.UpdateJobRunning
		return []models.UpdateJob{j}, nil
	}
	runNightlyIfDue(context.Background(), 3)
	if len(*queued) != 0 {
		t.Errorf("queued %+v next to a running job", *queued)
	}
}

func TestNightlyPluginSummary(t *testing.T) {
	jobs := []models.UpdateJob{
		{SiteID: "s1", Status: models.UpdateJobDone, Results: []models.UpdateResult{
			{Name: "akismet", Status: models.UpdateUpdated, OldVersion: "5.0", NewVersion: "5.1"},
			{Name: "jetpack", Status: models.UpdateUpdated, OldVersion: "1.0", NewVersion: "2.0"},
			{Name: "locked", Status: models.UpdateSkippedLocked, Note: "Still vulnerable; fixed in 3.0 or later, which the update lock holds back"},
		}},
		{SiteID: "s2", Status: models.UpdateJobDone, Results: []models.UpdateResult{
			{Name: "woo", Status: models.UpdateFailed, Error: "Download failed."},
			{Name: "yoast", Status: models.UpdateUpToDate},
		}},
		{SiteID: "s3", Status: models.UpdateJobFailed, Error: "site not reachable via WP-CLI"},
		{SiteID: "s4", Status: models.UpdateJobQueued},
	}
	msg := nightlyPluginSummary(jobs, map[string]string{"s1": "one.example.com"})
	for _, want := range []string{
		"⚠️ *Nightly plugin updates*: 2 updated, 2 failed",
		"• one.example.com: akismet 5.0 → 5.1, jetpack 1.0 → 2.0",
		"• s2: woo: Download failed.",
		"• s3: site not reachable via WP-CLI",
		"*Held back*\n• one.example.com: locked (Still vulnerable",
		"*Already up to date*\n• s2: yoast",
		"*Still running*\n• s4",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("summary lacks %q:\n%s", want, msg)
		}
	}
	if nightlyPluginSummary(nil, nil) != "" {
		t.Error("summary for no jobs isn't empty")
	}
}
