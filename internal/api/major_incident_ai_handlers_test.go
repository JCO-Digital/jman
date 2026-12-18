package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/JCO-Digital/jman/internal/ai"
	"github.com/JCO-Digital/jman/internal/ai/agents/incident"
	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
)

// majorIncidentAIServer is majorIncidentServer with the incident agents on
// the fake gateway and the AI routes.
func majorIncidentAIServer(t *testing.T) *http.ServeMux {
	t.Helper()
	mux, _ := majorIncidentServer(t)
	oldCfg, oldGateway := config.Cfg, ai.Default
	config.Cfg.AIEnabled, config.Cfg.AIFake, config.Cfg.AIDailyBudgetUSD = true, true, 1
	ctx, cancel := context.WithCancel(context.Background())
	if err := ai.Start(ctx, incident.All()...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		config.Cfg, ai.Default = oldCfg, oldGateway
	})
	mux.HandleFunc("POST /api/major-incidents/severity-suggestion", SuggestMajorIncidentSeverityHandler)
	mux.HandleFunc("POST /api/major-incidents/{id}/report-draft", DraftMajorIncidentReportHandler)
	mux.HandleFunc("POST /api/major-incidents/{id}/summary-draft", DraftMajorIncidentSummaryHandler)
	mux.HandleFunc("POST /api/major-incidents/{id}/summary", PostMajorIncidentSummaryHandler)
	mux.HandleFunc("GET /api/major-incidents/ai-runs/{runId}", GetMajorIncidentAIRunHandler)
	mux.HandleFunc("POST /api/ai/agents/{name}/runs", CreateAIRunHandler)
	mux.HandleFunc("GET /api/ai/runs", ListAIRunsHandler)
	mux.HandleFunc("GET /api/ai/runs/{id}", GetAIRunHandler)
	return mux
}

func decodeRun(t *testing.T, body []byte) models.AIRun {
	t.Helper()
	var run models.AIRun
	if err := json.Unmarshal(body, &run); err != nil {
		t.Fatalf("run: %v: %s", err, body)
	}
	return run
}

func TestMajorIncidentAI(t *testing.T) {
	mux := majorIncidentAIServer(t)

	// alice leads INC-1 with carol on the team; bob isn't on it.
	rr := callAs(t, mux, "alice", "POST", "/api/major-incidents", map[string]any{
		"title": "Shop down", "severity": "critical", "members": []string{"carol"},
		"description": "Checkout fails", "impact": "No orders",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rr.Code, rr.Body)
	}

	// The severity suggestion, for edit level.
	rr = callAs(t, mux, "carol", "POST", "/api/major-incidents/severity-suggestion", map[string]any{"title": "All sites down on web3"})
	sev := decodeRun(t, rr.Body.Bytes())
	if rr.Code != http.StatusOK || sev.Status != models.AIRunSucceeded || !strings.Contains(string(sev.Output), `"severity":"critical"`) {
		t.Fatalf("severity = %d %s", rr.Code, rr.Body)
	}
	rr = callAs(t, mux, "carol", "POST", "/api/major-incidents/severity-suggestion", map[string]any{})
	if rr.Code != http.StatusBadRequest {
		t.Errorf("severity without a title = %d", rr.Code)
	}

	// The report draft is for the lead and admins; the summary for the team.
	for _, tc := range []struct {
		user, path string
		want       int
	}{
		{"alice", "report-draft", http.StatusOK},
		{"root", "report-draft", http.StatusOK},
		{"carol", "report-draft", http.StatusForbidden},
		{"bob", "report-draft", http.StatusNotFound},
		{"carol", "summary-draft", http.StatusOK},
		{"bob", "summary-draft", http.StatusNotFound},
	} {
		rr := callAs(t, mux, tc.user, "POST", "/api/major-incidents/1/"+tc.path, nil)
		if rr.Code != tc.want {
			t.Errorf("%s %s = %d, want %d: %s", tc.user, tc.path, rr.Code, tc.want, rr.Body)
		}
	}
	rr = callAs(t, mux, "carol", "POST", "/api/major-incidents/1/summary-draft", nil)
	summary := decodeRun(t, rr.Body.Bytes())
	if !strings.Contains(string(summary.Output), "INC-1 is open") {
		t.Errorf("summary = %s", summary.Output)
	}

	// Incident runs are read through the incident, not the general AI API.
	for _, tc := range []struct {
		user, id string
		want     int
	}{
		{"carol", summary.ID, http.StatusOK},
		{"root", summary.ID, http.StatusOK},
		{"bob", summary.ID, http.StatusNotFound},
		{"carol", sev.ID, http.StatusOK},
		{"alice", sev.ID, http.StatusNotFound},
		{"root", sev.ID, http.StatusOK},
	} {
		rr := callAs(t, mux, tc.user, "GET", "/api/major-incidents/ai-runs/"+tc.id, nil)
		if rr.Code != tc.want {
			t.Errorf("%s reads run of %s = %d, want %d", tc.user, tc.id, rr.Code, tc.want)
		}
	}
	if rr := callAs(t, mux, "root", "GET", "/api/ai/runs/"+summary.ID, nil); rr.Code != http.StatusNotFound {
		t.Errorf("general GET of an incident run = %d", rr.Code)
	}
	if rr := callAs(t, mux, "root", "GET", "/api/ai/runs", nil); strings.Contains(rr.Body.String(), "incident-") {
		t.Errorf("general list shows incident runs: %s", rr.Body)
	}
	if rr := callAs(t, mux, "root", "POST", "/api/ai/agents/incident-summary/runs", map[string]any{"input": map[string]any{"incident_id": 1}}); rr.Code != http.StatusNotFound {
		t.Errorf("general start of an incident agent = %d", rr.Code)
	}

	// Posting the reviewed summary adds an ai_draft entry by the poster.
	rr = callAs(t, mux, "carol", "POST", "/api/major-incidents/1/summary", map[string]any{"text": " Edited summary ", "run_id": summary.ID})
	if rr.Code != http.StatusCreated {
		t.Fatalf("post summary = %d %s", rr.Code, rr.Body)
	}
	events, _ := db.GetMajorIncidentEvents(1)
	last := events[len(events)-1]
	if last.Kind != models.MajorIncidentEventAIDraft || last.Author != "carol" || last.Text != "Edited summary" ||
		!strings.Contains(string(last.Data), summary.ID) {
		t.Errorf("summary entry = %+v", last)
	}
	for _, body := range []map[string]any{{"text": ""}, {"text": "x", "run_id": sev.ID}} {
		if rr := callAs(t, mux, "carol", "POST", "/api/major-incidents/1/summary", body); rr.Code != http.StatusBadRequest {
			t.Errorf("post summary %v = %d", body, rr.Code)
		}
	}
	if rr := callAs(t, mux, "bob", "POST", "/api/major-incidents/1/summary", map[string]any{"text": "x"}); rr.Code != http.StatusNotFound {
		t.Errorf("bob posts a summary = %d", rr.Code)
	}

	rr = callAs(t, mux, "alice", "GET", "/api/major-incidents/1", nil)
	if !strings.Contains(rr.Body.String(), `"ai_enabled":true`) {
		t.Errorf("detail lacks ai_enabled: %s", rr.Body)
	}
}

func TestMajorIncidentSeverityMajor(t *testing.T) {
	mux := majorIncidentAIServer(t)
	rr := callAs(t, mux, "alice", "POST", "/api/major-incidents", map[string]any{"title": "Shop down", "severity": "major"})
	if rr.Code != http.StatusCreated || !strings.Contains(rr.Body.String(), `"severity":"major"`) {
		t.Fatalf("create major = %d %s", rr.Code, rr.Body)
	}
	rr = callAs(t, mux, "carol", "POST", "/api/major-incidents/severity-suggestion", map[string]any{"title": "Client shop down"})
	if !strings.Contains(rr.Body.String(), `"severity":"major"`) {
		t.Errorf("suggestion = %s", rr.Body)
	}
}

func TestMajorIncidentActions(t *testing.T) {
	mux := majorIncidentAIServer(t)
	mux.HandleFunc("POST /api/major-incidents/{id}/actions", AddMajorIncidentActionHandler)
	mux.HandleFunc("PATCH /api/major-incidents/{id}/actions/{actionId}", UpdateMajorIncidentActionHandler)
	mux.HandleFunc("DELETE /api/major-incidents/{id}/actions/{actionId}", DeleteMajorIncidentActionHandler)
	mux.HandleFunc("POST /api/major-incidents/{id}/actions-draft", DraftMajorIncidentActionsHandler)

	rr := callAs(t, mux, "alice", "POST", "/api/major-incidents", map[string]any{"title": "Shop down", "severity": "major", "members": []string{"carol"}})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rr.Code, rr.Body)
	}

	// Adding: the team only, assignees from the team.
	rr = callAs(t, mux, "carol", "POST", "/api/major-incidents/1/actions", map[string]any{"text": " Check backups\nfrom last night ", "assignee": "alice"})
	var a models.MajorIncidentAction
	json.Unmarshal(rr.Body.Bytes(), &a)
	if rr.Code != http.StatusCreated || a.Text != "Check backups\nfrom last night" || a.Assignee != "alice" || a.CreatedBy != "carol" {
		t.Fatalf("add = %d %s", rr.Code, rr.Body)
	}
	for _, tc := range []struct {
		user string
		body map[string]any
		want int
	}{
		{"bob", map[string]any{"text": "x"}, http.StatusNotFound},
		{"carol", map[string]any{"text": "  "}, http.StatusBadRequest},
		{"carol", map[string]any{"text": "x", "assignee": "bob"}, http.StatusBadRequest},
		{"carol", map[string]any{}, http.StatusBadRequest},
	} {
		if rr := callAs(t, mux, tc.user, "POST", "/api/major-incidents/1/actions", tc.body); rr.Code != tc.want {
			t.Errorf("%s adds %v = %d, want %d", tc.user, tc.body, rr.Code, tc.want)
		}
	}

	// Done and reassigned in one change: two timeline entries.
	path := fmt.Sprintf("/api/major-incidents/1/actions/%d", a.ID)
	rr = callAs(t, mux, "alice", "PATCH", path, map[string]any{"done": true, "assignee": "carol"})
	json.Unmarshal(rr.Body.Bytes(), &a)
	if rr.Code != http.StatusOK || !a.Done || a.DoneBy != "alice" || a.DoneAt == nil || a.Assignee != "carol" {
		t.Fatalf("update = %d %s", rr.Code, rr.Body)
	}
	rr = callAs(t, mux, "alice", "PATCH", path, map[string]any{"done": false, "assignee": "", "text": "Check backups"})
	a = models.MajorIncidentAction{}
	json.Unmarshal(rr.Body.Bytes(), &a)
	if a.Done || a.DoneAt != nil || a.Assignee != "" || a.Text != "Check backups" {
		t.Errorf("reopen = %+v", a)
	}
	if rr := callAs(t, mux, "bob", "PATCH", path, map[string]any{"done": true}); rr.Code != http.StatusNotFound {
		t.Errorf("bob updates = %d", rr.Code)
	}
	if rr := callAs(t, mux, "alice", "PATCH", "/api/major-incidents/1/actions/999", map[string]any{"done": true}); rr.Code != http.StatusNotFound {
		t.Errorf("unknown item = %d", rr.Code)
	}

	// Suggestions, then removing.
	rr = callAs(t, mux, "carol", "POST", "/api/major-incidents/1/actions-draft", nil)
	if run := decodeRun(t, rr.Body.Bytes()); run.Status != models.AIRunSucceeded || !strings.Contains(string(run.Output), "Check the error logs") {
		t.Errorf("suggestions = %s", rr.Body)
	}
	if rr := callAs(t, mux, "carol", "DELETE", path, nil); rr.Code != http.StatusNoContent {
		t.Errorf("delete = %d", rr.Code)
	}

	var texts []string
	events, _ := db.GetMajorIncidentEvents(1)
	for _, e := range events {
		if e.Kind == models.MajorIncidentEventAction {
			texts = append(texts, e.Author+": "+e.Text)
			if !strings.Contains(string(e.Data), fmt.Sprintf(`"action_id":%d`, a.ID)) {
				t.Errorf("entry data = %s", e.Data)
			}
		}
	}
	want := []string{
		"carol: Action item added: Check backups … (for Alice)",
		"alice: Action item assigned to Carol: Check backups …",
		"alice: Action item done: Check backups …",
		"alice: Action item unassigned from Carol: Check backups",
		"alice: Action item reopened: Check backups",
		"carol: Action item removed: Check backups",
	}
	if strings.Join(texts, "\n") != strings.Join(want, "\n") {
		t.Errorf("entries:\n%s\nwant:\n%s", strings.Join(texts, "\n"), strings.Join(want, "\n"))
	}
	rr = callAs(t, mux, "alice", "GET", "/api/major-incidents/1", nil)
	if !strings.Contains(rr.Body.String(), `"actions":[]`) {
		t.Errorf("detail actions: %s", rr.Body)
	}
}
