package updatejobs

import (
	"strings"
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
)

func TestLiveCopyNote(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	const elsewhere = "WARNING: the domain leads somewhere else"

	type check struct {
		paused, down bool
		failures     int
		last         time.Duration
	}
	up := &check{}
	for name, c := range map[string]struct {
		looked, seen, checked *time.Time // the agent's first look, newest probe and last look
		check                 *check
		want                  string
	}{
		"seen":                    {ago(48 * time.Hour), ago(5 * time.Minute), ago(time.Minute), up, ""},
		"seen, check paused now":  {ago(48 * time.Hour), ago(time.Hour), ago(time.Minute), &check{paused: true}, ""},
		"never seen":              {ago(48 * time.Hour), nil, ago(time.Minute), up, elsewhere},
		"not seen lately":         {ago(480 * time.Hour), ago(48 * time.Hour), ago(time.Minute), up, elsewhere},
		"no agent":                {nil, nil, nil, up, "jman-agent doesn't report"},
		"agent stopped":           {ago(480 * time.Hour), ago(48 * time.Hour), ago(47 * time.Hour), up, "hasn't reported lately"},
		"agent just started":      {ago(10 * time.Minute), nil, ago(time.Minute), up, "only just started"},
		"check paused":            {ago(48 * time.Hour), nil, ago(time.Minute), &check{paused: true}, "uptime check is paused"},
		"site down":               {ago(48 * time.Hour), nil, ago(time.Minute), &check{down: true, failures: 9}, "uptime check is paused"},
		"check failing":           {ago(48 * time.Hour), nil, ago(time.Minute), &check{failures: 1}, "uptime check is paused"},
		"check hasn't run lately": {ago(48 * time.Hour), nil, ago(time.Minute), &check{last: 24 * time.Hour}, "uptime check is paused"},
		"no check":                {ago(48 * time.Hour), nil, ago(time.Minute), nil, "uptime check is paused"},
	} {
		t.Run(name, func(t *testing.T) {
			setupRunnerTest(t)
			if c.looked != nil {
				for _, at := range []*time.Time{c.looked, c.checked} {
					if err := db.RecordSiteProbeSeen(testSite, c.seen, *at); err != nil {
						t.Fatal(err)
					}
				}
			}
			if c.check != nil {
				mc := &models.MonitorCheck{SiteID: testSite, IsDefault: true, Enabled: !c.check.paused}
				if err := db.CreateMonitorCheck(mc, "test"); err != nil {
					t.Fatal(err)
				}
				if err := db.SaveMonitorStatusRecord(db.MonitorStatusRecord{CheckID: mc.ID, Domain: "client.fi", IsDown: c.check.down,
					FailureCount: c.check.failures, CurrentMode: "normal", LastChecked: now.Add(-c.check.last)}); err != nil {
					t.Fatal(err)
				}
			}
			got := liveCopyNote(testSite, now)
			if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// The warnings don't stop a move: a new copy may be moved before its DNS is.
func TestMailProvisionWarnsAboutOtherCopy(t *testing.T) {
	f := setupMailTest(t)
	for _, s := range []models.ManagedSite{
		{ID: testSite, Domain: "client.fi", Status: "deployed"},
		{ID: "old", Domain: "www.client.fi", Status: "active", ServerName: "Old host"},
	} {
		s.Provider, s.IsWordpress = "manual", true
		if err := db.SaveManagedSite(s); err != nil {
			t.Fatal(err)
		}
	}
	r := runMail(t, doCheck)
	if r.Status != models.UpdateDone || !strings.Contains(r.Note, "another copy of this site, on") || !strings.Contains(r.Note, "can't tell whether") {
		t.Errorf("production: %+v", r)
	}
	f.env = models.SiteEnvironmentStaging
	if r := runMail(t, doCheck); strings.Contains(r.Note, "copy") {
		t.Errorf("staging: %+v", r)
	}
}
