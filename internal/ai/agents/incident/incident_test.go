package incident

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/models"
)

func testIncident() (*models.MajorIncident, []models.MajorIncidentEvent, []models.Incident) {
	t0 := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	closed := t0.Add(90 * time.Minute)
	inc := &models.MajorIncident{
		ID: 7, Title: "Shop down", Severity: "critical", Status: "closed", Lead: "alice",
		Description: "Checkout fails", Impact: "No orders",
		Members: []models.MajorIncidentMember{
			{Username: "alice", Name: "Alice A"}, {SlackUserID: "UEXT", Name: "Pat Partner"},
		},
		Periods: []models.MajorIncidentPeriod{{OpenedAt: t0, ClosedAt: &closed}},
		Report:  models.MajorIncidentReport{RootCause: "Expired certificate"},
	}
	events := []models.MajorIncidentEvent{
		{Kind: "opened", OccurredAt: t0, Author: "alice"},
		{Kind: "update", OccurredAt: t0.Add(5 * time.Minute), Author: "alice", Text: "Looking"},
		{Kind: "slack_message", OccurredAt: t0.Add(6 * time.Minute), Author: "Pat Partner", Text: "Renewing the cert"},
		{Kind: "slack_message", OccurredAt: t0.Add(7 * time.Minute), Author: "alice", Text: "(message deleted in Slack)"},
		{Kind: "nag", OccurredAt: t0.Add(30 * time.Minute), Text: "Reminded the lead"},
		{Kind: "severity", OccurredAt: t0.Add(40 * time.Minute), Author: "alice", Text: "Severity changed from warning to critical"},
		{Kind: "closed", OccurredAt: closed, Author: "alice"},
	}
	alerts := []models.Incident{{Type: "uptime", Domain: "shop.example.com", Status: "resolved",
		DownSince: t0.Add(-2 * time.Minute), ErrorMessage: "HTTP 503"}}
	return inc, events, alerts
}

func TestRecord(t *testing.T) {
	inc, events, alerts := testIncident()
	rec := record(inc, events, alerts, inc.Periods[0].ClosedAt.Add(time.Hour), true)
	for _, want := range []string{
		"Incident INC-7: Shop down", "Lead: Alice A.", "Pat Partner (Slack only, e.g. a partner)",
		"(time open: 1 h 30 min)", "shop.example.com down", "HTTP 503",
		"Update by Alice A: Looking", "Slack message by Pat Partner: Renewing the cert",
		"Severity changed from warning to critical (by Alice A)", "Incident closed",
		"Report sections already written by the team:", "Root cause:\nExpired certificate",
	} {
		if !strings.Contains(rec, want) {
			t.Errorf("record lacks %q:\n%s", want, rec)
		}
	}
	for _, not := range []string{"Reminded the lead", "message deleted"} {
		if strings.Contains(rec, not) {
			t.Errorf("record has %q", not)
		}
	}
	if strings.Contains(record(inc, events, alerts, time.Now(), false), "Report sections") {
		t.Error("summary record has the report")
	}
}

func TestAgents(t *testing.T) {
	inc, events, alerts := testIncident()
	load := func(id int64) (*models.MajorIncident, []models.MajorIncidentEvent, []models.Incident, error) {
		return inc, events, alerts, nil
	}
	ctx := context.Background()
	now := func() time.Time { return time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC) }

	sev := &Severity{alerts: func([]int64) ([]models.Incident, error) { return alerts, nil }}
	if _, err := sev.ValidateInput(json.RawMessage(`{"title":"  "}`)); err == nil {
		t.Error("empty title accepted")
	}
	if _, err := sev.ValidateInput(json.RawMessage(`{"title":"x","other":1}`)); err == nil {
		t.Error("unknown field accepted")
	}
	in, err := sev.ValidateInput(json.RawMessage(`{"title":" Shop down ","alert_ids":[5]}`))
	if err != nil {
		t.Fatal(err)
	}
	p, err := sev.Prompt(ctx, in)
	if err != nil || !strings.Contains(p.Text, "Title: Shop down") || !strings.Contains(p.Text, "Escalated monitoring alerts") {
		t.Errorf("severity prompt = %q, %v", p.Text, err)
	}
	if _, err := sev.Finalize(ctx, p, json.RawMessage(`{"severity":"major","rationale":"x","confidence":"low"}`)); err == nil {
		t.Error("unknown severity accepted")
	}

	rep := &Report{load: load, now: now}
	if _, err := rep.ValidateInput(json.RawMessage(`{}`)); err == nil {
		t.Error("report without incident_id accepted")
	}
	p, _ = rep.Prompt(ctx, json.RawMessage(`{"incident_id":7}`))
	if !strings.HasPrefix(p.Text, "<incident_record>") {
		t.Errorf("report prompt = %q", p.Text)
	}
	out, err := rep.Finalize(ctx, p, json.RawMessage(`{"summary":" S ","impact":"I","timeline":"T","root_cause":"R","resolution":"X","follow_ups":"- F","gaps":[" ", " Check times "]}`))
	if err != nil || !strings.Contains(string(out), `"summary":"S"`) || !strings.Contains(string(out), `"gaps":["Check times"]`) {
		t.Errorf("report output = %s, %v", out, err)
	}

	sum := &Summary{load: load, now: now}
	if _, err := sum.Finalize(ctx, p, json.RawMessage(`{"summary":"  "}`)); err == nil {
		t.Error("empty summary accepted")
	}
	for _, a := range All() {
		if s := a.Spec(); !s.Private || s.Batchable {
			t.Errorf("%s: private %v, batchable %v", s.Name, s.Private, s.Batchable)
		}
	}
}
