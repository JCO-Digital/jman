package models

import (
	"testing"
	"time"
)

func marker(id int64, kind string, at time.Time) MajorIncidentEvent {
	return MajorIncidentEvent{ID: id, Kind: kind, OccurredAt: at}
}

func TestValidateMajorIncidentMarkers(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC)
	h := time.Hour
	update := MajorIncidentEvent{ID: 99, Kind: MajorIncidentEventUpdate, OccurredAt: t0.Add(-h)}
	tests := []struct {
		name    string
		events  []MajorIncidentEvent
		status  string
		wantErr bool
	}{
		{"open", []MajorIncidentEvent{marker(1, "opened", t0), update}, "open", false},
		{"monitoring", []MajorIncidentEvent{marker(1, "opened", t0)}, "monitoring", false},
		{"closed", []MajorIncidentEvent{marker(1, "opened", t0), marker(2, "closed", t0.Add(h))}, "closed", false},
		{"reopened", []MajorIncidentEvent{marker(1, "opened", t0), marker(2, "closed", t0.Add(h)), marker(3, "opened", t0.Add(2*h))}, "open", false},
		{"no markers", nil, "open", true},
		{"closed before opened", []MajorIncidentEvent{marker(1, "opened", t0), marker(2, "closed", t0.Add(-h))}, "closed", true},
		{"overlapping periods", []MajorIncidentEvent{marker(1, "opened", t0), marker(2, "closed", t0.Add(2*h)), marker(3, "opened", t0.Add(h))}, "open", true},
		{"closed status without closed marker", []MajorIncidentEvent{marker(1, "opened", t0)}, "closed", true},
		{"open status ending closed", []MajorIncidentEvent{marker(1, "opened", t0), marker(2, "closed", t0.Add(h))}, "open", true},
		// Equal times keep the order they were recorded in.
		{"same time", []MajorIncidentEvent{marker(1, "opened", t0), marker(2, "closed", t0)}, "closed", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateMajorIncidentMarkers(tt.events, tt.status)
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestMajorIncidentPeriodsAndDuration(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC)
	events := []MajorIncidentEvent{
		marker(3, "opened", t0.Add(3*time.Hour)),
		marker(1, "opened", t0),
		marker(2, "closed", t0.Add(time.Hour)),
	}
	periods := MajorIncidentPeriods(events)
	if len(periods) != 2 {
		t.Fatalf("periods = %d, want 2", len(periods))
	}
	if periods[0].ClosedAt == nil || !periods[0].ClosedAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("first period = %+v", periods[0])
	}
	if periods[1].ClosedAt != nil {
		t.Errorf("second period should be open: %+v", periods[1])
	}
	now := t0.Add(5 * time.Hour)
	if got := MajorIncidentOpenDuration(periods, now); got != 3*time.Hour {
		t.Errorf("duration = %s, want 3h", got)
	}
}

func TestValidMajorIncidentSeverity(t *testing.T) {
	for _, s := range []string{"warning", "major", "critical"} {
		if !ValidMajorIncidentSeverity(s) {
			t.Errorf("%s refused", s)
		}
	}
	for _, s := range []string{"", "high", "Major"} {
		if ValidMajorIncidentSeverity(s) {
			t.Errorf("%q accepted", s)
		}
	}
}
