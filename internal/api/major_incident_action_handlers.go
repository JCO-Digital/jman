package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/incidentslack"
	"github.com/JCO-Digital/jman/internal/models"
)

// maxActionText bounds an action item's text.
const maxActionText = 4000

// actionLabel is an action item's text as the timeline names it: its first
// line, shortened.
func actionLabel(text string) string {
	line, _, more := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.TrimSpace(line)
	if r := []rune(line); len(r) > 120 {
		return string(r[:120]) + "…"
	} else if more {
		return line + " …"
	}
	return line
}

// actionAssignee finds the team member an item is to be assigned to: a
// jman user by username, or a Slack-only member by Slack user ID. Both
// empty is no one.
func actionAssignee(inc *models.MajorIncident, username, slackID string) (*models.MajorIncidentMember, error) {
	if username == "" && slackID == "" {
		return nil, nil
	}
	m := inc.AssigneeMember(&models.MajorIncidentAction{Assignee: username, AssigneeSlackUserID: slackID})
	if m == nil {
		return nil, fmt.Errorf("the assignee must be on the incident's team")
	}
	return m, nil
}

// assignmentEventData asks for the assignee to be @mentioned in the Slack
// channel.
func assignmentEventData(m *models.MajorIncidentMember) json.RawMessage {
	if m == nil || m.SlackUserID == "" {
		return nil
	}
	raw, _ := json.Marshal(map[string]string{"mention": m.SlackUserID})
	return raw
}

type majorIncidentActionRequest struct {
	Text                *string `json:"text"`
	Assignee            *string `json:"assignee"`
	AssigneeSlackUserID *string `json:"assignee_slack_user_id"`
	Done                *bool   `json:"done"`
}

func (req *majorIncidentActionRequest) assignment() (string, string, bool) {
	if req.Assignee == nil && req.AssigneeSlackUserID == nil {
		return "", "", false
	}
	var u, s string
	if req.Assignee != nil {
		u = *req.Assignee
	}
	if req.AssigneeSlackUserID != nil {
		s = *req.AssigneeSlackUserID
	}
	if u != "" {
		s = ""
	}
	return u, s, true
}

func cleanActionText(text string) (string, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return "", fmt.Errorf("Text is required")
	case len(text) > maxActionText:
		return "", fmt.Errorf("The text is too long (at most %d characters)", maxActionText)
	}
	return text, nil
}

// AddMajorIncidentActionHandler handles POST /api/major-incidents/{id}/actions:
// a new action item, for the team.
func AddMajorIncidentActionHandler(w http.ResponseWriter, r *http.Request) {
	inc, _, claims := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	var req majorIncidentActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Text == nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	text, err := cleanActionText(*req.Text)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	user, slackID, _ := req.assignment()
	assignee, err := actionAssignee(inc, user, slackID)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	a := &models.MajorIncidentAction{IncidentID: inc.ID, Text: text, CreatedBy: claims.Username}
	e := &models.MajorIncidentEvent{Author: claims.Username, Text: "Action item added: " + actionLabel(text)}
	if assignee != nil {
		a.Assignee, a.AssigneeSlackUserID = assignee.Username, assignee.SlackUserID
		if a.Assignee != "" {
			a.AssigneeSlackUserID = ""
		}
		e.Text += " (for " + assignee.Name + ")"
		e.Data = assignmentEventData(assignee)
	}
	if err := db.AddMajorIncidentAction(a, e); err != nil {
		writeMajorIncidentError(w, "add action item", err)
		return
	}
	incidentslack.EventsAdded(inc.ID, []models.MajorIncidentEvent{*e})
	WriteJSON(w, http.StatusCreated, a)
}

// loadMajorIncidentAction reads the incident and the action item in the
// path, answering when it can't.
func loadMajorIncidentAction(w http.ResponseWriter, r *http.Request) (*models.MajorIncident, *models.MajorIncidentAction, *AuthClaims) {
	inc, _, claims := loadMajorIncident(w, r)
	if inc == nil {
		return nil, nil, claims
	}
	id, err := strconv.ParseInt(r.PathValue("actionId"), 10, 64)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid action item ID")
		return nil, nil, claims
	}
	a, err := db.GetMajorIncidentAction(inc.ID, id)
	if err != nil {
		writeMajorIncidentError(w, "get action item", err)
		return nil, nil, claims
	}
	return inc, a, claims
}

// UpdateMajorIncidentActionHandler handles PATCH
// /api/major-incidents/{id}/actions/{actionId}: an action item's text,
// assignee and done state, for the team. Each change is a timeline entry
// but text edits, which are only stored.
func UpdateMajorIncidentActionHandler(w http.ResponseWriter, r *http.Request) {
	inc, a, claims := loadMajorIncidentAction(w, r)
	if a == nil {
		return
	}
	var req majorIncidentActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	var events []models.MajorIncidentEvent
	if req.Text != nil {
		text, err := cleanActionText(*req.Text)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		a.Text = text
	}
	label := actionLabel(a.Text)
	if user, slackID, ok := req.assignment(); ok {
		assignee, err := actionAssignee(inc, user, slackID)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		before := inc.AssigneeMember(a)
		if assignee == nil {
			a.Assignee, a.AssigneeSlackUserID = "", ""
		} else {
			a.Assignee, a.AssigneeSlackUserID = assignee.Username, ""
			if assignee.Username == "" {
				a.AssigneeSlackUserID = assignee.SlackUserID
			}
		}
		switch {
		case assignee != nil && (before == nil || before.Name != assignee.Name):
			events = append(events, models.MajorIncidentEvent{Author: claims.Username,
				Text: fmt.Sprintf("Action item assigned to %s: %s", assignee.Name, label), Data: assignmentEventData(assignee)})
		case assignee == nil && before != nil:
			events = append(events, models.MajorIncidentEvent{Author: claims.Username,
				Text: fmt.Sprintf("Action item unassigned from %s: %s", before.Name, label)})
		}
	}
	if req.Done != nil && *req.Done != a.Done {
		a.Done = *req.Done
		if a.Done {
			now := time.Now().UTC()
			a.DoneBy, a.DoneAt = claims.Username, &now
			events = append(events, models.MajorIncidentEvent{Author: claims.Username, Text: "Action item done: " + label})
		} else {
			a.DoneBy, a.DoneAt = "", nil
			events = append(events, models.MajorIncidentEvent{Author: claims.Username, Text: "Action item reopened: " + label})
		}
	}

	// One timeline entry per change; the first is stored with the item.
	var first *models.MajorIncidentEvent
	if len(events) > 0 {
		first = &events[0]
	}
	if err := db.UpdateMajorIncidentAction(a, first); err != nil {
		writeMajorIncidentError(w, "update action item", err)
		return
	}
	for i := 1; i < len(events); i++ {
		e := &events[i]
		e.IncidentID, e.Kind = inc.ID, models.MajorIncidentEventAction
		e.OccurredAt, e.RecordedAt = first.OccurredAt, first.RecordedAt
		raw, _ := json.Marshal(map[string]int64{"action_id": a.ID})
		e.Data = raw
		if err := db.AddMajorIncidentEvent(e); err != nil {
			writeMajorIncidentError(w, "record action item change", err)
			return
		}
	}
	incidentslack.EventsAdded(inc.ID, events)
	WriteJSON(w, http.StatusOK, a)
}

// DeleteMajorIncidentActionHandler handles DELETE
// /api/major-incidents/{id}/actions/{actionId}, for the team.
func DeleteMajorIncidentActionHandler(w http.ResponseWriter, r *http.Request) {
	inc, a, claims := loadMajorIncidentAction(w, r)
	if a == nil {
		return
	}
	e := &models.MajorIncidentEvent{Author: claims.Username, Text: "Action item removed: " + actionLabel(a.Text)}
	if err := db.DeleteMajorIncidentAction(inc.ID, a.ID, e); err != nil {
		writeMajorIncidentError(w, "remove action item", err)
		return
	}
	incidentslack.EventsAdded(inc.ID, []models.MajorIncidentEvent{*e})
	w.WriteHeader(http.StatusNoContent)
}
