package db

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/models"
)

func newTestMajorIncident(t *testing.T, lead string, members ...string) *models.MajorIncident {
	t.Helper()
	inc := &models.MajorIncident{
		Title: "Server down", Severity: models.MajorIncidentSeverityCritical,
		Lead: lead, CreatedBy: lead,
	}
	for _, m := range append([]string{lead}, members...) {
		inc.Members = append(inc.Members, models.MajorIncidentMember{Username: m, Name: m})
	}
	return inc
}

func TestMajorIncidentLifecycle(t *testing.T) {
	setupTestAPIDB(t)

	alert, err := CreateIncident("check-1", "example.com", "HTTP 500", 500, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	openedAt := time.Now().Add(-30 * time.Minute).UTC().Truncate(time.Second)
	inc := newTestMajorIncident(t, "alice", "bob")
	if err := CreateMajorIncident(inc, openedAt, []int64{alert.ID}); err != nil {
		t.Fatalf("CreateMajorIncident: %v", err)
	}

	got, err := GetMajorIncident(inc.ID)
	if err != nil || got == nil {
		t.Fatalf("GetMajorIncident: %v, %v", got, err)
	}
	if got.Status != models.MajorIncidentStatusOpen || len(got.Members) != 2 || !got.HasMember("bob") {
		t.Errorf("incident = %+v", got)
	}
	if len(got.Periods) != 1 || !got.Periods[0].OpenedAt.Equal(openedAt) {
		t.Errorf("periods = %+v", got.Periods)
	}

	// The alert is linked and can't be linked twice.
	a, _ := GetIncidentByID(alert.ID)
	if a.MajorIncidentID != inc.ID {
		t.Errorf("alert major_incident_id = %d, want %d", a.MajorIncidentID, inc.ID)
	}
	other := newTestMajorIncident(t, "carol")
	if err := CreateMajorIncident(other, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	var conflict MajorIncidentConflict
	if err := LinkAlertToMajorIncident(other.ID, alert.ID, "carol"); !errors.As(err, &conflict) {
		t.Errorf("second link err = %v, want a conflict", err)
	}

	// Visibility: alice sees hers only, admins (no filter) see both.
	list, err := ListMajorIncidents(MajorIncidentFilter{VisibleTo: "bob"})
	if err != nil || len(list) != 1 || list[0].ID != inc.ID {
		t.Errorf("bob's list = %+v, %v", list, err)
	}
	list, _ = ListMajorIncidents(MajorIncidentFilter{})
	if len(list) != 2 {
		t.Errorf("all = %d, want 2", len(list))
	}

	// A closed marker before the opened one is refused.
	if err := CloseMajorIncident(inc.ID, models.MajorIncidentReport{}, openedAt.Add(-time.Minute), "alice"); !errors.As(err, &conflict) {
		t.Errorf("close before opened err = %v, want a conflict", err)
	}
	closedAt := openedAt.Add(20 * time.Minute)
	if err := CloseMajorIncident(inc.ID, models.MajorIncidentReport{Summary: "Fixed"}, closedAt, "alice"); err != nil {
		t.Fatalf("CloseMajorIncident: %v", err)
	}
	if err := CloseMajorIncident(inc.ID, models.MajorIncidentReport{}, closedAt, "alice"); !errors.As(err, &conflict) {
		t.Errorf("second close err = %v, want a conflict", err)
	}
	got, _ = GetMajorIncident(inc.ID)
	if got.Status != models.MajorIncidentStatusClosed || got.Report.Summary != "Fixed" {
		t.Errorf("closed incident = %+v", got)
	}
	if d := models.MajorIncidentOpenDuration(got.Periods, time.Now()); d != 20*time.Minute {
		t.Errorf("time to closure = %s, want 20m", d)
	}
	closed, _ := ListMajorIncidents(MajorIncidentFilter{Closed: true})
	active, _ := ListMajorIncidents(MajorIncidentFilter{Active: true})
	if len(closed) != 1 || len(active) != 1 {
		t.Errorf("closed = %d, active = %d, want 1 and 1", len(closed), len(active))
	}

	// Moving the opened marker after the closed one is refused; moving it
	// earlier is fine.
	events, _ := GetMajorIncidentEvents(inc.ID)
	var openedID int64
	for _, e := range events {
		if e.Kind == models.MajorIncidentEventOpened {
			openedID = e.ID
		}
	}
	late := closedAt.Add(time.Minute)
	if _, err := EditMajorIncidentEvent(inc.ID, openedID, &late, nil); !errors.As(err, &conflict) {
		t.Errorf("moving opened after closed err = %v, want a conflict", err)
	}
	early := openedAt.Add(-10 * time.Minute)
	if _, err := EditMajorIncidentEvent(inc.ID, openedID, &early, nil); err != nil {
		t.Errorf("moving opened earlier: %v", err)
	}
	if _, err := EditMajorIncidentEvent(other.ID, openedID, &early, nil); !errors.Is(err, ErrMajorIncidentNotFound) {
		t.Errorf("editing another incident's entry err = %v, want not found", err)
	}
	text := "new text"
	if _, err := EditMajorIncidentEvent(inc.ID, openedID, nil, &text); !errors.As(err, &conflict) {
		t.Errorf("editing a marker's text err = %v, want a conflict", err)
	}

	// Reopen adds a second period.
	if err := ReopenMajorIncident(inc.ID, closedAt.Add(time.Hour), "alice"); err != nil {
		t.Fatalf("ReopenMajorIncident: %v", err)
	}
	got, _ = GetMajorIncident(inc.ID)
	if got.Status != models.MajorIncidentStatusOpen || len(got.Periods) != 2 {
		t.Errorf("reopened = %s, %d periods", got.Status, len(got.Periods))
	}

	// Unlink, then the other incident can link the alert.
	if err := UnlinkAlertFromMajorIncident(inc.ID, alert.ID, "alice"); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	if err := LinkAlertToMajorIncident(other.ID, alert.ID, "carol"); err != nil {
		t.Errorf("link after unlink: %v", err)
	}
	alerts, _ := GetMajorIncidentAlerts(other.ID)
	if len(alerts) != 1 {
		t.Errorf("other's alerts = %d, want 1", len(alerts))
	}
}

func TestUpdateMajorIncidentMembers(t *testing.T) {
	setupTestAPIDB(t)
	inc := newTestMajorIncident(t, "alice", "bob")
	if err := CreateMajorIncident(inc, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	inc.Lead = "carol"
	inc.Members = []models.MajorIncidentMember{{Username: "alice"}, {Username: "carol"}}
	ev := []models.MajorIncidentEvent{{Kind: models.MajorIncidentEventLead, OccurredAt: time.Now(), RecordedAt: time.Now(), Author: "alice", Text: "Lead changed"}}
	if err := UpdateMajorIncident(inc, true, ev); err != nil {
		t.Fatal(err)
	}
	got, _ := GetMajorIncident(inc.ID)
	if got.Lead != "carol" || got.HasMember("bob") || !got.HasMember("carol") {
		t.Errorf("incident = %+v", got)
	}
	events, _ := GetMajorIncidentEvents(inc.ID)
	if len(events) != 2 {
		t.Errorf("events = %d, want 2", len(events))
	}
}

func TestReplaceSlackEmojiCodes(t *testing.T) {
	setupTestAPIDB(t)
	inc := &models.MajorIncident{Title: "x", Severity: "major", Lead: "alice", CreatedBy: "alice"}
	if err := CreateMajorIncident(inc, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"On it :+1::skin-tone-2:", "Plain 10:30"} {
		e := &models.MajorIncidentEvent{IncidentID: inc.ID, Kind: models.MajorIncidentEventSlackMessage,
			OccurredAt: time.Now().Add(time.Duration(i) * time.Second), RecordedAt: time.Now(), Author: "alice",
			Text: text, SlackTS: fmt.Sprintf("1800000000.00000%d", i)}
		if _, err := AddSlackMessageEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	dbConn := GetAPIDB().DB
	if _, err := dbConn.Exec(`DELETE FROM schema_migrations WHERE name = ?`, slackEmojiMigrationName); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceSlackEmojiCodes(dbConn); err != nil {
		t.Fatal(err)
	}
	events, _ := GetMajorIncidentEvents(inc.ID)
	var texts []string
	for _, e := range events {
		if e.Kind == models.MajorIncidentEventSlackMessage {
			texts = append(texts, e.Text)
		}
	}
	if len(texts) != 2 || texts[0] != "On it 👍🏻" || texts[1] != "Plain 10:30" {
		t.Errorf("texts = %q", texts)
	}
}
