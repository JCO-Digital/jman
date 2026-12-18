package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JCO-Digital/jman/internal/ai"
	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/incidentslack"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/slack"
	"github.com/JCO-Digital/jman/internal/verb"
)

// Major incidents: incidents people open and work in jman, the UI's
// "incidents" (docs/incidents.md). Only their team and admins see them,
// which every handler here checks itself.

// futureSlack is how far ahead of the server's clock a given time may be.
const futureSlack = time.Minute

// majorIncidentAccess is what the requesting user may do with an incident.
type majorIncidentAccess struct {
	// Write: its team and admins see it, write updates, change its
	// details, status and severity, and link alerts.
	Write bool `json:"write"`
	// Manage: its lead and admins change the lead and team, close and
	// reopen it, move markers and edit the report.
	Manage bool `json:"manage"`
}

func majorIncidentAccessFor(claims *AuthClaims, inc *models.MajorIncident) majorIncidentAccess {
	if claims == nil {
		return majorIncidentAccess{}
	}
	if claims.Level == config.LevelAdmin {
		return majorIncidentAccess{Write: true, Manage: true}
	}
	return majorIncidentAccess{
		Write:  inc.HasMember(claims.Username),
		Manage: inc.Lead == claims.Username,
	}
}

// loadMajorIncident reads the {id} incident and the user's access to it,
// writing the error response and returning nil when it's missing or the
// user isn't allowed to see it, which looks the same.
func loadMajorIncident(w http.ResponseWriter, r *http.Request) (*models.MajorIncident, majorIncidentAccess, *AuthClaims) {
	claims := GetAuthClaims(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid incident ID")
		return nil, majorIncidentAccess{}, claims
	}
	inc, err := db.GetMajorIncident(id)
	if err != nil {
		verb.LogPrintf(verb.Normal, "major incidents: get %d: %v", id, err)
		WriteError(w, http.StatusInternalServerError, "Database error")
		return nil, majorIncidentAccess{}, claims
	}
	access := majorIncidentAccess{}
	if inc != nil {
		access = majorIncidentAccessFor(claims, inc)
	}
	if inc == nil || !access.Write {
		WriteError(w, http.StatusNotFound, "Incident not found")
		return nil, majorIncidentAccess{}, claims
	}
	return inc, access, claims
}

// writeMajorIncidentError answers a repository error.
func writeMajorIncidentError(w http.ResponseWriter, op string, err error) {
	var conflict db.MajorIncidentConflict
	switch {
	case errors.As(err, &conflict):
		WriteError(w, http.StatusConflict, conflict.Error())
	case errors.Is(err, db.ErrMajorIncidentNotFound):
		WriteError(w, http.StatusNotFound, "Not found")
	default:
		verb.LogPrintf(verb.Normal, "major incidents: %s: %v", op, err)
		WriteError(w, http.StatusInternalServerError, "Database error")
	}
}

// pastTime checks a time given for a timeline entry: none means now, and
// it can't be in the future.
func pastTime(t *time.Time) (time.Time, error) {
	now := time.Now().UTC()
	if t == nil || t.IsZero() {
		return now, nil
	}
	if t.After(now.Add(futureSlack)) {
		return time.Time{}, fmt.Errorf("the time can't be in the future")
	}
	return t.UTC(), nil
}

// userDisplayNames maps every jman user to their display name (or
// username, if they have none).
func userDisplayNames(usersCfg *config.UsersConfig) map[string]string {
	usersCfg.LockRead()
	defer usersCfg.UnlockRead()
	names := make(map[string]string, len(usersCfg.Users))
	for _, u := range usersCfg.Users {
		name := u.DisplayName
		if name == "" {
			name = u.Username
		}
		names[u.Username] = name
	}
	return names
}

// userSlackID is the user's Slack member ID setting, empty without one.
func userSlackID(username string) string {
	setting, err := db.GetSetting(username, "slack_id")
	if err != nil || setting == nil {
		return ""
	}
	id, _ := setting.Value.(string)
	return strings.TrimSpace(id)
}

// buildMajorIncidentTeam returns the team: the jman users usernames plus
// the lead and creator, each once, and the Slack-only members slackIDs, or
// with slackIDs nil those of current. An unknown user is an error.
func buildMajorIncidentTeam(ctx context.Context, names map[string]string, usernames []string, lead, creator string, slackIDs []string, current []models.MajorIncidentMember) ([]models.MajorIncidentMember, error) {
	var team []models.MajorIncidentMember
	seen := map[string]bool{}
	for _, u := range append([]string{lead, creator}, usernames...) {
		u = NormalizeUsername(u)
		if u == "" || seen[u] {
			continue
		}
		name, ok := names[u]
		if !ok {
			return nil, fmt.Errorf("unknown user %q", u)
		}
		seen[u] = true
		team = append(team, models.MajorIncidentMember{Username: u, SlackUserID: userSlackID(u), Name: name})
	}
	if slackIDs == nil {
		for _, m := range current {
			if m.Username == "" {
				team = append(team, m)
			}
		}
		return team, nil
	}
	if len(slackIDs) > 0 && !incidentslack.Enabled() {
		return nil, fmt.Errorf("Slack-only members need Slack channels, which are off")
	}
	for _, id := range slackIDs {
		id = strings.TrimSpace(id)
		if id == "" || slices.ContainsFunc(team, func(m models.MajorIncidentMember) bool { return m.SlackUserID == id }) {
			continue
		}
		u, ok := incidentslack.LookupUser(ctx, id)
		if !ok {
			return nil, fmt.Errorf("unknown Slack user %q", id)
		}
		team = append(team, models.MajorIncidentMember{SlackUserID: id, Name: u.DisplayName()})
	}
	return team, nil
}

// slackMemberIDs are the Slack IDs of the team's Slack-only members.
func slackMemberIDs(members []models.MajorIncidentMember) []string {
	var out []string
	for _, m := range members {
		if m.Username == "" && m.SlackUserID != "" {
			out = append(out, m.SlackUserID)
		}
	}
	return out
}

// addedSlackIDs are the Slack IDs in after but not before.
func addedSlackIDs(before, after []models.MajorIncidentMember) []string {
	var out []string
	for _, m := range after {
		if m.SlackUserID != "" && !slices.ContainsFunc(before, func(b models.MajorIncidentMember) bool { return b.SlackUserID == m.SlackUserID }) {
			out = append(out, m.SlackUserID)
		}
	}
	return out
}

func memberUsernames(members []models.MajorIncidentMember) []string {
	var out []string
	for _, m := range members {
		if m.Username != "" {
			out = append(out, m.Username)
		}
	}
	return out
}

// ListMajorIncidentsHandler handles GET /api/major-incidents. filter is
// active (open and monitoring, the default), closed or all. Users see the
// incidents whose team they are on, admins all.
func ListMajorIncidentsHandler(w http.ResponseWriter, r *http.Request) {
	claims := GetAuthClaims(r.Context())
	var f db.MajorIncidentFilter
	switch r.URL.Query().Get("filter") {
	case "", "active":
		f.Active = true
	case "closed":
		f.Closed = true
	case "all":
	default:
		WriteError(w, http.StatusBadRequest, "Invalid filter")
		return
	}
	if claims == nil || claims.Level != config.LevelAdmin {
		if claims == nil {
			WriteError(w, http.StatusUnauthorized, "Authentication required")
			return
		}
		f.VisibleTo = claims.Username
	}
	incs, err := db.ListMajorIncidents(f)
	if err != nil {
		writeMajorIncidentError(w, "list", err)
		return
	}
	WriteJSON(w, http.StatusOK, incs)
}

// majorIncidentDetail is the response of GET /api/major-incidents/{id}.
type majorIncidentDetail struct {
	*models.MajorIncident
	Events []models.MajorIncidentEvent `json:"events"`
	Alerts []models.Incident           `json:"alerts"`
	// Actions are the action items, oldest first.
	Actions []models.MajorIncidentAction `json:"actions"`
	Access  majorIncidentAccess          `json:"access"`
	// SlackEnabled says incidents get Slack channels; SlackChannelURL
	// opens this one's.
	SlackEnabled    bool   `json:"slack_enabled"`
	SlackChannelURL string `json:"slack_channel_url,omitempty"`
	// AIEnabled says the AI gateway runs agents, for the drafts.
	AIEnabled bool `json:"ai_enabled"`
}

func writeMajorIncidentDetail(w http.ResponseWriter, status int, inc *models.MajorIncident, access majorIncidentAccess) {
	events, err := db.GetMajorIncidentEvents(inc.ID)
	if err != nil {
		writeMajorIncidentError(w, "timeline", err)
		return
	}
	alerts, err := db.GetMajorIncidentAlerts(inc.ID)
	if err != nil {
		writeMajorIncidentError(w, "alerts", err)
		return
	}
	actions, err := db.GetMajorIncidentActions(inc.ID)
	if err != nil {
		writeMajorIncidentError(w, "action items", err)
		return
	}
	detail := majorIncidentDetail{MajorIncident: inc, Events: events, Alerts: alerts, Actions: actions, Access: access, SlackEnabled: incidentslack.Enabled(), AIEnabled: ai.Default.Enabled()}
	if base := incidentslack.TeamURL(); base != "" && inc.SlackChannelID != "" {
		detail.SlackChannelURL = strings.TrimSuffix(base, "/") + "/archives/" + inc.SlackChannelID
	}
	WriteJSON(w, status, detail)
}

// reloadMajorIncidentDetail answers with the incident as it is now.
func reloadMajorIncidentDetail(w http.ResponseWriter, claims *AuthClaims, id int64) {
	inc, err := db.GetMajorIncident(id)
	if err != nil || inc == nil {
		writeMajorIncidentError(w, "reload", fmt.Errorf("incident %d: %v", id, err))
		return
	}
	// The change may have taken the user off the team.
	access := majorIncidentAccessFor(claims, inc)
	if !access.Write {
		WriteJSON(w, http.StatusOK, map[string]any{"id": inc.ID, "access": access})
		return
	}
	writeMajorIncidentDetail(w, http.StatusOK, inc, access)
}

// GetMajorIncidentHandler handles GET /api/major-incidents/{id}: the
// incident with its timeline and linked alerts.
func GetMajorIncidentHandler(w http.ResponseWriter, r *http.Request) {
	inc, access, _ := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	writeMajorIncidentDetail(w, http.StatusOK, inc, access)
}

type createMajorIncidentRequest struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Impact      string `json:"impact"`
	Severity    string `json:"severity"`
	// Lead defaults to the creator.
	Lead    string   `json:"lead"`
	Members []string `json:"members"`
	// AlertIDs are the alerts escalated to the incident.
	AlertIDs []int64 `json:"alert_ids"`
	// OpenedAt is the opened marker's time, now when left out.
	OpenedAt *time.Time `json:"opened_at"`
	// SlackMembers are Slack-only team members, by Slack user ID.
	SlackMembers []string `json:"slack_members"`
	// InviteTeam invites the whole team to the incident's Slack channel;
	// the lead is invited anyway.
	InviteTeam bool `json:"invite_team"`
}

// CreateMajorIncidentHandler handles POST /api/major-incidents (edit level
// and up): it opens an incident, escalating the alerts given.
func CreateMajorIncidentHandler(usersCfg *config.UsersConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims := GetAuthClaims(r.Context())
		var req createMajorIncidentRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "Invalid request body")
			return
		}
		req.Title = strings.TrimSpace(req.Title)
		if req.Title == "" {
			WriteError(w, http.StatusBadRequest, "Title is required")
			return
		}
		if !models.ValidMajorIncidentSeverity(req.Severity) {
			WriteError(w, http.StatusBadRequest, "Severity must be warning or critical")
			return
		}
		openedAt, err := pastTime(req.OpenedAt)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "Opened: "+err.Error())
			return
		}
		lead := NormalizeUsername(req.Lead)
		if lead == "" {
			lead = claims.Username
		}
		names := userDisplayNames(usersCfg)
		if _, ok := names[lead]; !ok {
			WriteError(w, http.StatusBadRequest, fmt.Sprintf("unknown user %q", lead))
			return
		}
		slackIDs := req.SlackMembers
		if slackIDs == nil {
			slackIDs = []string{}
		}
		team, err := buildMajorIncidentTeam(r.Context(), names, req.Members, lead, claims.Username, slackIDs, nil)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		inc := &models.MajorIncident{
			Title:       req.Title,
			Description: strings.TrimSpace(req.Description),
			Impact:      strings.TrimSpace(req.Impact),
			Severity:    req.Severity,
			Lead:        lead,
			CreatedBy:   claims.Username,
			Members:     team,
		}
		alertIDs := slices.Compact(slices.Sorted(slices.Values(req.AlertIDs)))
		if len(alertIDs) > 0 && alertIDs[0] <= 0 {
			WriteError(w, http.StatusBadRequest, "Invalid alert ID")
			return
		}
		if err := db.CreateMajorIncident(inc, openedAt, alertIDs); err != nil {
			if errors.Is(err, db.ErrMajorIncidentNotFound) {
				WriteError(w, http.StatusBadRequest, "Alert not found")
				return
			}
			writeMajorIncidentError(w, "create", err)
			return
		}
		announceMajorIncident(inc, names[lead])
		incidentslack.IncidentOpened(inc.ID, req.InviteTeam)
		writeMajorIncidentDetail(w, http.StatusCreated, inc, majorIncidentAccessFor(claims, inc))
	}
}

// announceMajorIncident tells the security channel (slackSecurityChannel,
// or slackChannel when unset) that an incident was
// opened: its ID, severity and lead only, as the incident itself is for its
// team. A variable so tests can catch it.
var announceMajorIncident = func(inc *models.MajorIncident, leadName string) {
	icon := "⚠️"
	switch inc.Severity {
	case models.MajorIncidentSeverityCritical:
		icon = "🚨"
	case models.MajorIncidentSeverityMajor:
		icon = "🟠"
	}
	msg := fmt.Sprintf("%s Incident *%s* opened · %s · lead: %s", icon, inc.Ref(), inc.Severity, leadName)
	if base := strings.TrimSuffix(config.Cfg.WebURL, "/"); base != "" {
		msg += fmt.Sprintf(" · <%s/incidents/%d|open in jman>", base, inc.ID)
	}
	if config.Cfg.TokenSlack == "" {
		return
	}
	go func() {
		if err := slack.SendMessageToChannel(msg, securitySlackChannel(), true); err != nil {
			verb.LogPrintf(verb.Normal, "Failed to announce incident %s in Slack: %v", inc.Ref(), err)
		}
	}()
}

type updateMajorIncidentRequest struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Impact      *string `json:"impact"`
	Severity    *string `json:"severity"`
	// Status is open or monitoring; close and reopen have their own
	// endpoints.
	Status  *string   `json:"status"`
	Lead    *string   `json:"lead"`
	Members *[]string `json:"members"`
	// SlackMembers replaces the Slack-only members, by Slack user ID.
	SlackMembers *[]string `json:"slack_members"`
}

// UpdateMajorIncidentHandler handles PATCH /api/major-incidents/{id}. The
// team changes the details, severity and status; the lead and admins also
// the lead and team. Every change is a timeline entry.
func UpdateMajorIncidentHandler(usersCfg *config.UsersConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		inc, access, claims := loadMajorIncident(w, r)
		if inc == nil {
			return
		}
		var req updateMajorIncidentRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "Invalid request body")
			return
		}
		if (req.Lead != nil || req.Members != nil || req.SlackMembers != nil) && !access.Manage {
			WriteError(w, http.StatusForbidden, "Only the lead or an admin can change the lead or team")
			return
		}

		now := time.Now().UTC()
		var events []models.MajorIncidentEvent
		add := func(kind, text string, old, new any) {
			data, _ := json.Marshal(map[string]any{"old": old, "new": new})
			events = append(events, models.MajorIncidentEvent{
				Kind: kind, OccurredAt: now, RecordedAt: now, Author: claims.Username, Text: text, Data: data,
			})
		}

		var changedDetails []string
		for _, f := range []struct {
			label string
			in    *string
			field *string
		}{
			{"title", req.Title, &inc.Title},
			{"description", req.Description, &inc.Description},
			{"impact", req.Impact, &inc.Impact},
		} {
			if f.in == nil {
				continue
			}
			v := strings.TrimSpace(*f.in)
			if f.label == "title" && v == "" {
				WriteError(w, http.StatusBadRequest, "Title is required")
				return
			}
			if v != *f.field {
				changedDetails = append(changedDetails, f.label)
				*f.field = v
			}
		}
		if len(changedDetails) > 0 {
			add(models.MajorIncidentEventDetails, "Changed the "+strings.Join(changedDetails, ", "), nil, changedDetails)
		}

		if req.Severity != nil && *req.Severity != inc.Severity {
			if !models.ValidMajorIncidentSeverity(*req.Severity) {
				WriteError(w, http.StatusBadRequest, "Severity must be warning or critical")
				return
			}
			add(models.MajorIncidentEventSeverity, fmt.Sprintf("Severity changed from %s to %s", inc.Severity, *req.Severity), inc.Severity, *req.Severity)
			inc.Severity = *req.Severity
		}

		if req.Status != nil && *req.Status != inc.Status {
			if *req.Status != models.MajorIncidentStatusOpen && *req.Status != models.MajorIncidentStatusMonitoring {
				WriteError(w, http.StatusBadRequest, "Status must be open or monitoring; close and reopen the incident instead")
				return
			}
			if inc.Status == models.MajorIncidentStatusClosed {
				WriteError(w, http.StatusConflict, "The incident is closed; reopen it first")
				return
			}
			add(models.MajorIncidentEventStatus, fmt.Sprintf("Status changed from %s to %s", inc.Status, *req.Status), inc.Status, *req.Status)
			inc.Status = *req.Status
		}

		setMembers := false
		var invite []string
		if req.Lead != nil || req.Members != nil || req.SlackMembers != nil {
			names := userDisplayNames(usersCfg)
			lead := inc.Lead
			if req.Lead != nil {
				lead = NormalizeUsername(*req.Lead)
				if _, ok := names[lead]; !ok {
					WriteError(w, http.StatusBadRequest, fmt.Sprintf("unknown user %q", lead))
					return
				}
			}
			usernames := memberUsernames(inc.Members)
			if req.Members != nil {
				usernames = *req.Members
			}
			var slackIDs []string
			if req.SlackMembers != nil {
				slackIDs = append([]string{}, *req.SlackMembers...)
			}
			team, err := buildMajorIncidentTeam(r.Context(), names, usernames, lead, inc.CreatedBy, slackIDs, inc.Members)
			if err != nil {
				WriteError(w, http.StatusBadRequest, err.Error())
				return
			}
			if lead != inc.Lead {
				add(models.MajorIncidentEventLead, fmt.Sprintf("Lead changed from %s to %s", nameOr(names, inc.Lead), names[lead]), inc.Lead, lead)
				inc.Lead = lead
			}
			for _, m := range team {
				if m.Username == "" && !slices.Contains(slackMemberIDs(inc.Members), m.SlackUserID) {
					add(models.MajorIncidentEventMember, m.Name+" (Slack) added to the team", nil, m.SlackUserID)
				}
			}
			for _, m := range inc.Members {
				if m.Username == "" && !slices.Contains(slackMemberIDs(team), m.SlackUserID) {
					add(models.MajorIncidentEventMember, m.Name+" (Slack) removed from the team", m.SlackUserID, nil)
				}
			}
			invite = addedSlackIDs(inc.Members, team)
			before := memberUsernames(inc.Members)
			after := memberUsernames(team)
			for _, u := range after {
				if !slices.Contains(before, u) {
					add(models.MajorIncidentEventMember, names[u]+" added to the team", nil, u)
				}
			}
			for _, u := range before {
				if !slices.Contains(after, u) {
					add(models.MajorIncidentEventMember, nameOr(names, u)+" removed from the team", u, nil)
				}
			}
			inc.Members = team
			setMembers = true
		}

		if len(events) > 0 || setMembers {
			if err := db.UpdateMajorIncident(inc, setMembers, events); err != nil {
				writeMajorIncidentError(w, "update", err)
				return
			}
			incidentslack.EventsAdded(inc.ID, events)
			incidentslack.MembersAdded(inc.ID, invite)
		}
		reloadMajorIncidentDetail(w, claims, inc.ID)
	}
}

// nameOr is the user's display name, or username for a user that no
// longer exists.
func nameOr(names map[string]string, username string) string {
	if n, ok := names[username]; ok {
		return n
	}
	return username
}

type majorIncidentUpdateRequest struct {
	Text       string     `json:"text"`
	OccurredAt *time.Time `json:"occurred_at"`
}

// AddMajorIncidentUpdateHandler handles POST
// /api/major-incidents/{id}/events: an update written by the team.
func AddMajorIncidentUpdateHandler(w http.ResponseWriter, r *http.Request) {
	inc, _, claims := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	var req majorIncidentUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	req.Text = strings.TrimSpace(req.Text)
	if req.Text == "" {
		WriteError(w, http.StatusBadRequest, "Text is required")
		return
	}
	at, err := pastTime(req.OccurredAt)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	e := models.MajorIncidentEvent{
		IncidentID: inc.ID, Kind: models.MajorIncidentEventUpdate,
		OccurredAt: at, RecordedAt: time.Now().UTC(), Author: claims.Username, Text: req.Text,
	}
	if err := db.AddMajorIncidentEvent(&e); err != nil {
		writeMajorIncidentError(w, "add update", err)
		return
	}
	incidentslack.EventsAdded(inc.ID, []models.MajorIncidentEvent{e})
	WriteJSON(w, http.StatusCreated, e)
}

type editMajorIncidentEventRequest struct {
	Text       *string    `json:"text"`
	OccurredAt *time.Time `json:"occurred_at"`
}

// EditMajorIncidentEventHandler handles PATCH
// /api/major-incidents/{id}/events/{eventId}: an update's text and time,
// by its author, the lead or an admin; a marker's time, by the lead or an
// admin.
func EditMajorIncidentEventHandler(w http.ResponseWriter, r *http.Request) {
	inc, access, claims := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	eventID, err := strconv.ParseInt(r.PathValue("eventId"), 10, 64)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid entry ID")
		return
	}
	var req editMajorIncidentEventRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	events, err := db.GetMajorIncidentEvents(inc.ID)
	if err != nil {
		writeMajorIncidentError(w, "timeline", err)
		return
	}
	i := slices.IndexFunc(events, func(e models.MajorIncidentEvent) bool { return e.ID == eventID })
	if i < 0 {
		WriteError(w, http.StatusNotFound, "Entry not found")
		return
	}
	e := events[i]
	if !access.Manage && (e.IsMarker() || e.Author != claims.Username) {
		WriteError(w, http.StatusForbidden, "Only the lead or an admin can move the markers or edit others' updates")
		return
	}
	if req.Text != nil {
		t := strings.TrimSpace(*req.Text)
		if t == "" {
			WriteError(w, http.StatusBadRequest, "Text is required")
			return
		}
		req.Text = &t
	}
	if req.OccurredAt != nil {
		at, err := pastTime(req.OccurredAt)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		req.OccurredAt = &at
	}
	updated, err := db.EditMajorIncidentEvent(inc.ID, eventID, req.OccurredAt, req.Text)
	if err != nil {
		writeMajorIncidentError(w, "edit entry", err)
		return
	}
	WriteJSON(w, http.StatusOK, updated)
}

// LinkMajorIncidentAlertHandler handles POST
// /api/major-incidents/{id}/alerts with {"alert_id": n}: escalates an
// alert to an incident that is already open.
func LinkMajorIncidentAlertHandler(w http.ResponseWriter, r *http.Request) {
	inc, _, claims := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	var req struct {
		AlertID int64 `json:"alert_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.AlertID <= 0 {
		WriteError(w, http.StatusBadRequest, "alert_id is required")
		return
	}
	if err := db.LinkAlertToMajorIncident(inc.ID, req.AlertID, claims.Username); err != nil {
		writeMajorIncidentError(w, "link alert", err)
		return
	}
	reloadMajorIncidentDetail(w, claims, inc.ID)
}

// UnlinkMajorIncidentAlertHandler handles DELETE
// /api/major-incidents/{id}/alerts/{alertId}.
func UnlinkMajorIncidentAlertHandler(w http.ResponseWriter, r *http.Request) {
	inc, _, claims := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	alertID, err := strconv.ParseInt(r.PathValue("alertId"), 10, 64)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid alert ID")
		return
	}
	if err := db.UnlinkAlertFromMajorIncident(inc.ID, alertID, claims.Username); err != nil {
		writeMajorIncidentError(w, "unlink alert", err)
		return
	}
	reloadMajorIncidentDetail(w, claims, inc.ID)
}

type closeMajorIncidentRequest struct {
	Report   models.MajorIncidentReport `json:"report"`
	ClosedAt *time.Time                 `json:"closed_at"`
}

// CloseMajorIncidentHandler handles POST /api/major-incidents/{id}/close
// (lead and admins): saves the report and adds the closed marker.
func CloseMajorIncidentHandler(w http.ResponseWriter, r *http.Request) {
	inc, access, claims := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	if !access.Manage {
		WriteError(w, http.StatusForbidden, "Only the lead or an admin can close the incident")
		return
	}
	var req closeMajorIncidentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	at, err := pastTime(req.ClosedAt)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "Closed: "+err.Error())
		return
	}
	if err := db.CloseMajorIncident(inc.ID, trimReport(req.Report), at, claims.Username); err != nil {
		writeMajorIncidentError(w, "close", err)
		return
	}
	incidentslack.Closed(inc.ID, claims.Username)
	reloadMajorIncidentDetail(w, claims, inc.ID)
}

// ReopenMajorIncidentHandler handles POST /api/major-incidents/{id}/reopen
// (lead and admins) with an optional {"opened_at": time}.
func ReopenMajorIncidentHandler(w http.ResponseWriter, r *http.Request) {
	inc, access, claims := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	if !access.Manage {
		WriteError(w, http.StatusForbidden, "Only the lead or an admin can reopen the incident")
		return
	}
	var req struct {
		OpenedAt *time.Time `json:"opened_at"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "Invalid request body")
			return
		}
	}
	at, err := pastTime(req.OpenedAt)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "Opened: "+err.Error())
		return
	}
	if err := db.ReopenMajorIncident(inc.ID, at, claims.Username); err != nil {
		writeMajorIncidentError(w, "reopen", err)
		return
	}
	incidentslack.Reopened(inc.ID, claims.Username)
	reloadMajorIncidentDetail(w, claims, inc.ID)
}

// UpdateMajorIncidentReportHandler handles PUT
// /api/major-incidents/{id}/report (lead and admins): the report's
// sections, saved as given, at any time.
func UpdateMajorIncidentReportHandler(w http.ResponseWriter, r *http.Request) {
	inc, access, claims := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	if !access.Manage {
		WriteError(w, http.StatusForbidden, "Only the lead or an admin can edit the report")
		return
	}
	var report models.MajorIncidentReport
	if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	inc.Report = trimReport(report)
	if err := db.UpdateMajorIncident(inc, false, nil); err != nil {
		writeMajorIncidentError(w, "report", err)
		return
	}
	reloadMajorIncidentDetail(w, claims, inc.ID)
}

func trimReport(r models.MajorIncidentReport) models.MajorIncidentReport {
	for _, f := range []*string{&r.Summary, &r.Impact, &r.Timeline, &r.RootCause, &r.Resolution, &r.FollowUps} {
		*f = strings.TrimSpace(*f)
	}
	return r
}

// CreateMajorIncidentSlackChannelHandler handles POST
// /api/major-incidents/{id}/slack-channel (lead and admins): creates the
// channel of an incident that has none, as when opening it failed.
func CreateMajorIncidentSlackChannelHandler(w http.ResponseWriter, r *http.Request) {
	inc, access, claims := loadMajorIncident(w, r)
	if inc == nil {
		return
	}
	if !access.Manage {
		WriteError(w, http.StatusForbidden, "Only the lead or an admin can create the channel")
		return
	}
	if !incidentslack.Enabled() {
		WriteError(w, http.StatusConflict, "Slack channels are off: jman-api needs slackToken and slackAppToken")
		return
	}
	if inc.SlackChannelID != "" {
		WriteError(w, http.StatusConflict, "The incident has a channel")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	if err := incidentslack.CreateChannel(ctx, inc.ID, true); err != nil {
		verb.LogPrintf(verb.Normal, "major incidents: channel for %s: %v", inc.Ref(), err)
		WriteError(w, http.StatusBadGateway, "Slack: "+err.Error())
		return
	}
	reloadMajorIncidentDetail(w, claims, inc.ID)
}

// SlackUsersHandler handles GET /api/slack/users: the workspace's people,
// for adding Slack-only members to an incident's team. enabled is false
// when Slack channels are off.
func SlackUsersHandler(w http.ResponseWriter, r *http.Request) {
	users, err := incidentslack.Users(r.Context())
	if err != nil {
		verb.LogPrintf(verb.Normal, "slack users: %v", err)
		WriteError(w, http.StatusBadGateway, "Failed to list Slack users")
		return
	}
	if users == nil {
		users = []incidentslack.User{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"enabled": incidentslack.Enabled(), "users": users})
}
