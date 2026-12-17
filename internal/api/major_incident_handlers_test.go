package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
)

// majorIncidentServer serves the major incident routes for users alice
// (edit), bob (basic), carol (edit) and root (admin).
func majorIncidentServer(t *testing.T) (*http.ServeMux, *[]string) {
	t.Helper()
	setupIncidentTest(t)
	users := &config.UsersConfig{Users: []config.UserEntry{
		{Username: "alice", DisplayName: "Alice", Level: config.LevelEdit},
		{Username: "bob", DisplayName: "Bob", Level: config.LevelBasic},
		{Username: "carol", DisplayName: "Carol", Level: config.LevelEdit},
		{Username: "root", DisplayName: "Root", Level: config.LevelAdmin},
	}}
	announced := &[]string{}
	old := announceMajorIncident
	announceMajorIncident = func(inc *models.MajorIncident, leadName string) {
		*announced = append(*announced, fmt.Sprintf("%s %s %s", inc.Ref(), inc.Severity, leadName))
	}
	t.Cleanup(func() { announceMajorIncident = old })

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/major-incidents", ListMajorIncidentsHandler)
	mux.HandleFunc("POST /api/major-incidents", CreateMajorIncidentHandler(users))
	mux.HandleFunc("GET /api/major-incidents/{id}", GetMajorIncidentHandler)
	mux.HandleFunc("PATCH /api/major-incidents/{id}", UpdateMajorIncidentHandler(users))
	mux.HandleFunc("POST /api/major-incidents/{id}/events", AddMajorIncidentUpdateHandler)
	mux.HandleFunc("PATCH /api/major-incidents/{id}/events/{eventId}", EditMajorIncidentEventHandler)
	mux.HandleFunc("POST /api/major-incidents/{id}/alerts", LinkMajorIncidentAlertHandler)
	mux.HandleFunc("POST /api/major-incidents/{id}/close", CloseMajorIncidentHandler)
	mux.HandleFunc("POST /api/major-incidents/{id}/reopen", ReopenMajorIncidentHandler)
	mux.HandleFunc("PUT /api/major-incidents/{id}/report", UpdateMajorIncidentReportHandler)
	return mux, announced
}

func callAs(t *testing.T, mux *http.ServeMux, user string, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	levels := map[string]config.UserLevel{"alice": config.LevelEdit, "bob": config.LevelBasic, "carol": config.LevelEdit, "root": config.LevelAdmin}
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	ctx := contextWithClaims(context.Background(), &AuthClaims{Username: user, Level: levels[user]})
	req := httptest.NewRequest(method, path, &buf).WithContext(ctx)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	return rr
}

func TestMajorIncidentAccess(t *testing.T) {
	mux, announced := majorIncidentServer(t)

	alert, err := db.CreateIncident("check-1", "example.com", "HTTP 500", 500, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	// alice opens one led by bob, escalating the alert.
	rr := callAs(t, mux, "alice", "POST", "/api/major-incidents", map[string]any{
		"title": "Server down", "severity": "critical", "lead": "bob", "alert_ids": []int64{alert.ID},
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rr.Code, rr.Body)
	}
	var created majorIncidentDetail
	json.Unmarshal(rr.Body.Bytes(), &created)
	if len(*announced) != 1 || (*announced)[0] != fmt.Sprintf("INC-%d critical Bob", created.ID) {
		t.Errorf("announced = %v", *announced)
	}
	if len(created.Alerts) != 1 || created.Access.Manage || !created.Access.Write {
		t.Errorf("created = %+v", created)
	}
	path := fmt.Sprintf("/api/major-incidents/%d", created.ID)

	// Unknown lead and bad severity.
	if rr := callAs(t, mux, "alice", "POST", "/api/major-incidents", map[string]any{"title": "x", "severity": "critical", "lead": "nobody"}); rr.Code != http.StatusBadRequest {
		t.Errorf("unknown lead = %d", rr.Code)
	}
	if rr := callAs(t, mux, "alice", "POST", "/api/major-incidents", map[string]any{"title": "x", "severity": "high"}); rr.Code != http.StatusBadRequest {
		t.Errorf("bad severity = %d", rr.Code)
	}

	// carol isn't on the team: she doesn't see it, can't change it.
	if rr := callAs(t, mux, "carol", "GET", path, nil); rr.Code != http.StatusNotFound {
		t.Errorf("carol get = %d", rr.Code)
	}
	if rr := callAs(t, mux, "carol", "POST", path+"/events", map[string]any{"text": "hi"}); rr.Code != http.StatusNotFound {
		t.Errorf("carol update = %d", rr.Code)
	}
	rr = callAs(t, mux, "carol", "GET", "/api/major-incidents", nil)
	if rr.Body.String() != "[]\n" {
		t.Errorf("carol list = %s", rr.Body)
	}
	// The admin sees it.
	if rr := callAs(t, mux, "root", "GET", path, nil); rr.Code != http.StatusOK {
		t.Errorf("root get = %d", rr.Code)
	}

	// alice (team, not lead) writes updates and changes the severity but
	// can't change the team or close it.
	if rr := callAs(t, mux, "alice", "POST", path+"/events", map[string]any{"text": "Looking into it"}); rr.Code != http.StatusCreated {
		t.Errorf("alice update = %d %s", rr.Code, rr.Body)
	}
	if rr := callAs(t, mux, "alice", "PATCH", path, map[string]any{"severity": "warning", "status": "monitoring"}); rr.Code != http.StatusOK {
		t.Errorf("alice severity = %d %s", rr.Code, rr.Body)
	}
	if rr := callAs(t, mux, "alice", "PATCH", path, map[string]any{"members": []string{"carol"}}); rr.Code != http.StatusForbidden {
		t.Errorf("alice members = %d", rr.Code)
	}
	if rr := callAs(t, mux, "alice", "POST", path+"/close", map[string]any{}); rr.Code != http.StatusForbidden {
		t.Errorf("alice close = %d", rr.Code)
	}
	if rr := callAs(t, mux, "alice", "PATCH", path, map[string]any{"status": "closed"}); rr.Code != http.StatusBadRequest {
		t.Errorf("status closed via PATCH = %d", rr.Code)
	}

	// bob (lead) adds carol and closes it with a report.
	if rr := callAs(t, mux, "bob", "PATCH", path, map[string]any{"members": []string{"carol"}}); rr.Code != http.StatusOK {
		t.Errorf("bob members = %d %s", rr.Code, rr.Body)
	}
	if rr := callAs(t, mux, "carol", "GET", path, nil); rr.Code != http.StatusOK {
		t.Errorf("carol after added = %d", rr.Code)
	}
	rr = callAs(t, mux, "bob", "POST", path+"/close", map[string]any{"report": map[string]string{"summary": " Fixed "}})
	if rr.Code != http.StatusOK {
		t.Fatalf("bob close = %d %s", rr.Code, rr.Body)
	}
	var closed majorIncidentDetail
	json.Unmarshal(rr.Body.Bytes(), &closed)
	if closed.Status != "closed" || closed.Report.Summary != "Fixed" || len(closed.Periods) != 1 || closed.Periods[0].ClosedAt == nil {
		t.Errorf("closed = %+v", closed.MajorIncident)
	}
	// The lead, alice (creator) and carol are on the team.
	if len(closed.Members) != 3 {
		t.Errorf("members = %+v", closed.Members)
	}
	kinds := map[string]int{}
	for _, e := range closed.Events {
		kinds[e.Kind]++
	}
	for _, k := range []string{"opened", "closed", "update", "severity", "status", "member", "alert_linked"} {
		if kinds[k] != 1 {
			t.Errorf("timeline has %d %s entries, want 1 (%v)", kinds[k], k, kinds)
		}
	}

	// alice can't move the opened marker; bob can't move it into the future.
	var openedID int64
	for _, e := range closed.Events {
		if e.Kind == "opened" {
			openedID = e.ID
		}
	}
	evPath := fmt.Sprintf("%s/events/%d", path, openedID)
	if rr := callAs(t, mux, "alice", "PATCH", evPath, map[string]any{"occurred_at": time.Now().Add(-2 * time.Hour)}); rr.Code != http.StatusForbidden {
		t.Errorf("alice moves marker = %d", rr.Code)
	}
	if rr := callAs(t, mux, "bob", "PATCH", evPath, map[string]any{"occurred_at": time.Now().Add(time.Hour)}); rr.Code != http.StatusBadRequest {
		t.Errorf("marker into the future = %d", rr.Code)
	}
	if rr := callAs(t, mux, "bob", "PATCH", evPath, map[string]any{"occurred_at": time.Now().Add(-2 * time.Hour)}); rr.Code != http.StatusOK {
		t.Errorf("bob moves marker = %d %s", rr.Code, rr.Body)
	}

	// Reopen, and a second reopen conflicts.
	if rr := callAs(t, mux, "bob", "POST", path+"/reopen", nil); rr.Code != http.StatusOK {
		t.Errorf("reopen = %d %s", rr.Code, rr.Body)
	}
	if rr := callAs(t, mux, "bob", "POST", path+"/reopen", nil); rr.Code != http.StatusConflict {
		t.Errorf("second reopen = %d", rr.Code)
	}
}

func TestMajorIncidentSlackMembersNeedSlack(t *testing.T) {
	mux, _ := majorIncidentServer(t)
	rr := callAs(t, mux, "alice", "POST", "/api/major-incidents", map[string]any{
		"title": "x", "severity": "warning", "slack_members": []string{"UEXT"},
	})
	if rr.Code != http.StatusBadRequest {
		t.Errorf("Slack-only member without Slack = %d %s", rr.Code, rr.Body)
	}
	var detail majorIncidentDetail
	rr = callAs(t, mux, "alice", "POST", "/api/major-incidents", map[string]any{"title": "x", "severity": "warning"})
	json.Unmarshal(rr.Body.Bytes(), &detail)
	if rr.Code != http.StatusCreated || detail.SlackEnabled || detail.SlackChannelURL != "" {
		t.Errorf("create without Slack = %d %+v", rr.Code, detail)
	}
}
