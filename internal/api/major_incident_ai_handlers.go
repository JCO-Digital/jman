package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/JCO-Digital/jman/internal/ai"
	"github.com/JCO-Digital/jman/internal/ai/agents/incident"
	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/incidentslack"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/verb"
)

// The incident agents (docs/incidents.md, AI) are private: their runs hold
// the incident's record, so they are started and read only here, where the
// incident's access rules apply.

// incidentAIWait is how long starting a run waits for it to finish before
// answering with the run still going; the UI then polls.
var incidentAIWait = 60 * time.Second

// isIncidentAgent reports whether name is one of the incident agents.
func isIncidentAgent(name string) bool {
	switch name {
	case incident.SeverityName, incident.ReportName, incident.SummaryName, incident.ActionsName:
		return true
	}
	return false
}

// startIncidentAIRun queues a run, waits for it a while and answers with
// it: 200 when it has finished, 202 when it is still going.
func startIncidentAIRun(w http.ResponseWriter, r *http.Request, agent string, input any, username string) {
	raw, err := json.Marshal(input)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid input")
		return
	}
	run, err := ai.Default.Enqueue(agent, raw, false, username, models.AIRunTriggerAPI)
	var inputErr *ai.InputError
	switch {
	case errors.As(err, &inputErr):
		WriteError(w, http.StatusBadRequest, inputErr.Error())
		return
	case errors.Is(err, ai.ErrDisabled):
		WriteError(w, http.StatusServiceUnavailable, err.Error())
		return
	case err != nil:
		verb.LogPrintf(verb.Normal, "major incidents: queue %s: %v", agent, err)
		WriteError(w, http.StatusInternalServerError, "Failed to queue the run")
		return
	}
	if waited, err := ai.Default.Wait(r.Context(), run.ID, incidentAIWait); err == nil {
		run = waited
	}
	status := http.StatusAccepted
	if models.AIRunFinished(run.Status) {
		status = http.StatusOK
	}
	WriteJSON(w, status, run)
}

// SuggestMajorIncidentSeverityHandler handles POST
// /api/major-incidents/severity-suggestion: the incident-severity agent on
// the start form's title, description, impact and alert_ids. Edit level,
// like starting an incident.
func SuggestMajorIncidentSeverityHandler(w http.ResponseWriter, r *http.Request) {
	var in incident.SeverityInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	startIncidentAIRun(w, r, incident.SeverityName, in, GetAuthClaims(r.Context()).Username)
}

// DraftMajorIncidentReportHandler handles POST
// /api/major-incidents/{id}/report-draft: the incident-report agent, for
// whoever may edit the report (the lead, admins).
func DraftMajorIncidentReportHandler(w http.ResponseWriter, r *http.Request) {
	inc, access, claims := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	if !access.Manage {
		WriteError(w, http.StatusForbidden, "Only the lead or an admin can draft the report")
		return
	}
	startIncidentAIRun(w, r, incident.ReportName, map[string]int64{"incident_id": inc.ID}, claims.Username)
}

// DraftMajorIncidentSummaryHandler handles POST
// /api/major-incidents/{id}/summary-draft: the incident-summary agent, for
// the team.
func DraftMajorIncidentSummaryHandler(w http.ResponseWriter, r *http.Request) {
	inc, _, claims := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	startIncidentAIRun(w, r, incident.SummaryName, map[string]int64{"incident_id": inc.ID}, claims.Username)
}

// DraftMajorIncidentActionsHandler handles POST
// /api/major-incidents/{id}/actions-draft: the incident-actions agent's
// suggestions, for the team, who add the ones they want.
func DraftMajorIncidentActionsHandler(w http.ResponseWriter, r *http.Request) {
	inc, _, claims := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	startIncidentAIRun(w, r, incident.ActionsName, map[string]int64{"incident_id": inc.ID}, claims.Username)
}

// GetMajorIncidentAIRunHandler handles GET
// /api/major-incidents/ai-runs/{runId}: a run of an incident agent, for
// the incident's team (or, for a severity suggestion, whoever asked for
// it) and admins. Others get 404.
func GetMajorIncidentAIRunHandler(w http.ResponseWriter, r *http.Request) {
	claims := GetAuthClaims(r.Context())
	run, err := db.GetAIRun(r.PathValue("runId"))
	if err != nil && !errors.Is(err, db.ErrAIRunNotFound) {
		verb.LogPrintf(verb.Normal, "major incidents: get AI run: %v", err)
		WriteError(w, http.StatusInternalServerError, "Failed to get the run")
		return
	}
	if err != nil || !isIncidentAgent(run.Agent) || !mayReadIncidentAIRun(claims, run) {
		WriteError(w, http.StatusNotFound, "Run not found")
		return
	}
	WriteJSON(w, http.StatusOK, run)
}

func mayReadIncidentAIRun(claims *AuthClaims, run *models.AIRun) bool {
	if id := incident.IncidentID(run.Input); id > 0 {
		inc, err := db.GetMajorIncident(id)
		return err == nil && inc != nil && majorIncidentAccessFor(claims, inc).Write
	}
	return run.RequestedBy == claims.Username || claims.Level == config.LevelAdmin
}

type postMajorIncidentSummaryRequest struct {
	Text string `json:"text"`
	// RunID is the incident-summary run the text was drafted by.
	RunID string `json:"run_id"`
}

// PostMajorIncidentSummaryHandler handles POST
// /api/major-incidents/{id}/summary: a status summary, drafted by AI and
// reviewed by the poster, added to the timeline as an ai_draft entry by
// the poster and posted to the Slack channel. For the team.
func PostMajorIncidentSummaryHandler(w http.ResponseWriter, r *http.Request) {
	inc, _, claims := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	var req postMajorIncidentSummaryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	req.Text = strings.TrimSpace(req.Text)
	if req.Text == "" {
		WriteError(w, http.StatusBadRequest, "Text is required")
		return
	}
	data := json.RawMessage(`{}`)
	if req.RunID != "" {
		run, err := db.GetAIRun(req.RunID)
		if err != nil || run.Agent != incident.SummaryName || incident.IncidentID(run.Input) != inc.ID {
			WriteError(w, http.StatusBadRequest, "run_id isn't a summary of this incident")
			return
		}
		data, _ = json.Marshal(map[string]string{"run_id": run.ID})
	}
	now := time.Now().UTC()
	e := models.MajorIncidentEvent{
		IncidentID: inc.ID, Kind: models.MajorIncidentEventAIDraft,
		OccurredAt: now, RecordedAt: now, Author: claims.Username, Text: req.Text, Data: data,
	}
	if err := db.AddMajorIncidentEvent(&e); err != nil {
		writeMajorIncidentError(w, "add summary", err)
		return
	}
	incidentslack.EventsAdded(inc.ID, []models.MajorIncidentEvent{e})
	WriteJSON(w, http.StatusCreated, e)
}
