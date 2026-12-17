package incidentslack

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
)

func TestNagDue(t *testing.T) {
	now := time.Date(2026, 12, 17, 14, 0, 0, 0, time.Local)
	reminder := time.Date(2026, 12, 17, 10, 0, 0, 0, time.Local)
	min := time.Minute
	var never time.Time
	tests := []struct {
		name         string
		status       string
		interval     time.Duration
		lastActivity time.Time
		lastNag      time.Time
		now          time.Time
		want         bool
	}{
		{"open, quiet long enough", "open", 15 * min, now.Add(-15 * min), never, now, true},
		{"open, not yet", "open", 15 * min, now.Add(-14 * min), never, now, false},
		{"open, nagged recently", "open", 15 * min, now.Add(-40 * min), now.Add(-10 * min), now, false},
		{"open, nagged an interval ago", "open", 15 * min, now.Add(-40 * min), now.Add(-15 * min), now, true},
		{"open, activity after the nag", "open", 15 * min, now.Add(-5 * min), now.Add(-30 * min), now, false},
		{"open, nag off", "open", 0, now.Add(-time.Hour), never, now, false},
		{"monitoring, quiet a day, after reminder time", "monitoring", 15 * min, now.Add(-25 * time.Hour), never, now, true},
		{"monitoring, before reminder time", "monitoring", 15 * min, now.Add(-25 * time.Hour), never, reminder.Add(-min), false},
		{"monitoring, active within a day", "monitoring", 15 * min, now.Add(-23 * time.Hour), never, now, false},
		{"monitoring, nagged today", "monitoring", 15 * min, now.Add(-48 * time.Hour), reminder.Add(min), now, false},
		{"monitoring, nagged yesterday", "monitoring", 15 * min, now.Add(-48 * time.Hour), reminder.Add(-23 * time.Hour), now, true},
		{"monitoring ignores the interval being off", "monitoring", 0, now.Add(-25 * time.Hour), never, now, true},
		{"closed", "closed", 15 * min, now.Add(-time.Hour), never, now, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := nagDue(tt.status, tt.interval, tt.lastActivity, tt.lastNag, tt.now, reminder); got != tt.want {
				t.Errorf("nagDue = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNagLead(t *testing.T) {
	s, f, drain := setup(t)
	config.Cfg.IncidentNagCriticalMinutes = 15
	config.Cfg.IncidentNagWarningMinutes = 60
	inc := openIncident(t, "Shop down")
	IncidentOpened(inc.ID, true)
	drain()
	f.takeCalls()
	ctx := context.Background()

	// Not yet: the incident was just opened.
	s.nag(ctx, time.Now())
	if calls := f.takeCalls(); len(calls) != 0 {
		t.Fatalf("early nag: %q", calls)
	}

	// 20 minutes later the lead, who has a Slack ID, gets a DM; the nag
	// isn't activity, so the next one comes 15 minutes after it.
	later := time.Now().Add(20 * time.Minute)
	s.nag(ctx, later)
	calls := f.takeCalls()
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "post DUALICE ⏰ *INC-1: Shop down* (critical) has had no activity for 20 minutes") ||
		!strings.Contains(calls[0], "<#CINC1SHOPDOWN>") {
		t.Fatalf("nag = %q", calls)
	}
	s.nag(ctx, later.Add(5*time.Minute))
	if calls := f.takeCalls(); len(calls) != 0 {
		t.Errorf("nag again too soon: %q", calls)
	}
	s.nag(ctx, later.Add(16*time.Minute))
	if calls := f.takeCalls(); len(calls) != 1 {
		t.Errorf("repeat nag: %q", calls)
	}
	events, _ := db.GetMajorIncidentEvents(inc.ID)
	nags := 0
	for _, e := range events {
		if e.Kind == models.MajorIncidentEventNag {
			nags++
		}
	}
	if nags != 2 {
		t.Errorf("nag entries = %d, want 2", nags)
	}

	// A lead without a Slack ID is mentioned by name in the channel.
	inc.Lead = "bob"
	if err := db.UpdateMajorIncident(inc, false, nil); err != nil {
		t.Fatal(err)
	}
	s.nag(ctx, later.Add(40*time.Minute))
	calls = f.takeCalls()
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "post CINC1SHOPDOWN ⏰ Bob: the incident has had no activity") {
		t.Errorf("channel nag = %q", calls)
	}

	// Closed incidents aren't nagged.
	if err := db.CloseMajorIncident(inc.ID, models.MajorIncidentReport{}, time.Now(), "bob"); err != nil {
		t.Fatal(err)
	}
	s.nag(ctx, later.Add(3*time.Hour))
	if calls := f.takeCalls(); len(calls) != 0 {
		t.Errorf("closed nag = %q", calls)
	}
}

func TestNagMinutes(t *testing.T) {
	old := config.Cfg
	t.Cleanup(func() { config.Cfg = old })
	config.Cfg.IncidentNagCriticalMinutes, config.Cfg.IncidentNagMajorMinutes, config.Cfg.IncidentNagWarningMinutes = 15, 30, 60
	for sev, want := range map[string]int{"critical": 15, "major": 30, "warning": 60} {
		if got := nagMinutes(sev); got != want {
			t.Errorf("nagMinutes(%s) = %d, want %d", sev, got, want)
		}
	}
}
