package models

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// Major incidents are the incidents people open and work in jman (the
// UI's "incidents"); the self-resolving Incident is the UI's "alert". See
// docs/incidents.md.

// Major incident statuses.
const (
	MajorIncidentStatusOpen       = "open"
	MajorIncidentStatusMonitoring = "monitoring"
	MajorIncidentStatusClosed     = "closed"
)

// Major incident severities, lowest first: warning (limited reach, a
// workaround, or not production), major (one important site down or badly
// broken, or a key function partly broken) and critical (many sites, or a
// key function down for clients). See docs/incidents.md.
const (
	MajorIncidentSeverityWarning  = "warning"
	MajorIncidentSeverityMajor    = "major"
	MajorIncidentSeverityCritical = "critical"
)

// MajorIncidentSeverities lists the severities, lowest first.
var MajorIncidentSeverities = []string{MajorIncidentSeverityWarning, MajorIncidentSeverityMajor, MajorIncidentSeverityCritical}

// Timeline entry kinds.
const (
	MajorIncidentEventOpened       = "opened"
	MajorIncidentEventClosed       = "closed"
	MajorIncidentEventUpdate       = "update"
	MajorIncidentEventSlackMessage = "slack_message"
	MajorIncidentEventStatus       = "status"
	MajorIncidentEventSeverity     = "severity"
	MajorIncidentEventLead         = "lead"
	MajorIncidentEventMember       = "member"
	MajorIncidentEventDetails      = "details"
	MajorIncidentEventAlertLinked  = "alert_linked"
	MajorIncidentEventAlertUnlink  = "alert_unlinked"
	MajorIncidentEventNag          = "nag"
	MajorIncidentEventAIDraft      = "ai_draft"
	// MajorIncidentEventAction records a change to an action item.
	MajorIncidentEventAction = "action"
)

// ValidMajorIncidentSeverity reports whether s is a severity.
func ValidMajorIncidentSeverity(s string) bool {
	return slices.Contains(MajorIncidentSeverities, s)
}

// MajorIncidentReport is the report filled in at close. Its timeline is
// written for the report's readers, not copied from the incident's.
type MajorIncidentReport struct {
	Summary    string `json:"summary"`
	Impact     string `json:"impact"`
	Timeline   string `json:"timeline"`
	RootCause  string `json:"root_cause"`
	Resolution string `json:"resolution"`
	FollowUps  string `json:"follow_ups"`
}

// MajorIncidentMember is one person on an incident's team: a jman user
// (Username set) or, from phase 2, a Slack-only member (only SlackUserID).
type MajorIncidentMember struct {
	Username    string `json:"username,omitempty"`
	SlackUserID string `json:"slack_user_id,omitempty"`
	Name        string `json:"name"`
}

// MajorIncidentPeriod is one open period: from an opened marker to the
// closed marker after it, or nil while it lasts.
type MajorIncidentPeriod struct {
	OpenedAt time.Time  `json:"opened_at"`
	ClosedAt *time.Time `json:"closed_at,omitempty"`
}

// MajorIncident is an incident opened by a person, with its team.
type MajorIncident struct {
	ID             int64                 `json:"id"`
	Title          string                `json:"title"`
	Description    string                `json:"description"`
	Impact         string                `json:"impact"`
	Severity       string                `json:"severity"`
	Status         string                `json:"status"`
	Lead           string                `json:"lead"`
	SlackChannelID string                `json:"slack_channel_id,omitempty"`
	Report         MajorIncidentReport   `json:"report"`
	CreatedBy      string                `json:"created_by"`
	CreatedAt      time.Time             `json:"created_at"`
	UpdatedAt      time.Time             `json:"updated_at"`
	Members        []MajorIncidentMember `json:"members"`
	// Periods are the open periods, from the timeline's markers.
	Periods []MajorIncidentPeriod `json:"periods"`
}

// Ref is the incident's display ID, INC-<id>.
func (m *MajorIncident) Ref() string {
	return fmt.Sprintf("INC-%d", m.ID)
}

// HasMember reports whether username is on the incident's team.
func (m *MajorIncident) HasMember(username string) bool {
	return username != "" && slices.ContainsFunc(m.Members, func(mem MajorIncidentMember) bool {
		return mem.Username == username
	})
}

// MajorIncidentEvent is one timeline entry.
type MajorIncidentEvent struct {
	ID         int64     `json:"id"`
	IncidentID int64     `json:"incident_id"`
	Kind       string    `json:"kind"`
	OccurredAt time.Time `json:"occurred_at"`
	RecordedAt time.Time `json:"recorded_at"`
	Author     string    `json:"author"`
	Text       string    `json:"text"`
	SlackTS    string    `json:"slack_ts,omitempty"`
	// Data is the kind's JSON: old and new value, alert ID.
	Data json.RawMessage `json:"data,omitempty"`
}

// IsMarker reports whether e is an opened or closed marker.
func (e *MajorIncidentEvent) IsMarker() bool {
	return e.Kind == MajorIncidentEventOpened || e.Kind == MajorIncidentEventClosed
}

// sortedMarkers returns the opened and closed markers in time order, the
// earlier-recorded first at equal times.
func sortedMarkers(events []MajorIncidentEvent) []MajorIncidentEvent {
	var markers []MajorIncidentEvent
	for _, e := range events {
		if e.IsMarker() {
			markers = append(markers, e)
		}
	}
	slices.SortStableFunc(markers, func(a, b MajorIncidentEvent) int {
		if c := a.OccurredAt.Compare(b.OccurredAt); c != 0 {
			return c
		}
		return int(a.ID - b.ID)
	})
	return markers
}

// ValidateMajorIncidentMarkers checks the opened and closed markers among
// events: they alternate opened, closed, opened… from an opened one, so
// open periods don't overlap, and a closed incident ends with a closed
// marker while any other ends with an opened one.
func ValidateMajorIncidentMarkers(events []MajorIncidentEvent, status string) error {
	markers := sortedMarkers(events)
	if len(markers) == 0 {
		return fmt.Errorf("the incident has no opened marker")
	}
	for i, m := range markers {
		want := MajorIncidentEventOpened
		if i%2 == 1 {
			want = MajorIncidentEventClosed
		}
		if m.Kind != want {
			if want == MajorIncidentEventOpened {
				return fmt.Errorf("a closed marker at %s has no opened marker before it", m.OccurredAt.Format(time.RFC3339))
			}
			return fmt.Errorf("an opened marker at %s comes before the previous period is closed", m.OccurredAt.Format(time.RFC3339))
		}
	}
	last := markers[len(markers)-1].Kind
	if status == MajorIncidentStatusClosed && last != MajorIncidentEventClosed {
		return fmt.Errorf("a closed incident must end with a closed marker")
	}
	if status != MajorIncidentStatusClosed && last != MajorIncidentEventOpened {
		return fmt.Errorf("an incident that isn't closed must end with an opened marker")
	}
	return nil
}

// MajorIncidentPeriods pairs the markers among events into open periods.
// It expects markers that ValidateMajorIncidentMarkers accepts.
func MajorIncidentPeriods(events []MajorIncidentEvent) []MajorIncidentPeriod {
	periods := []MajorIncidentPeriod{}
	for _, m := range sortedMarkers(events) {
		switch m.Kind {
		case MajorIncidentEventOpened:
			periods = append(periods, MajorIncidentPeriod{OpenedAt: m.OccurredAt})
		case MajorIncidentEventClosed:
			if n := len(periods); n > 0 && periods[n-1].ClosedAt == nil {
				t := m.OccurredAt
				periods[n-1].ClosedAt = &t
			}
		}
	}
	return periods
}

// MajorIncidentOpenDuration is the sum of the open periods, the last one
// counted up to now while it lasts: the time to closure.
func MajorIncidentOpenDuration(periods []MajorIncidentPeriod, now time.Time) time.Duration {
	var total time.Duration
	for _, p := range periods {
		end := now
		if p.ClosedAt != nil {
			end = *p.ClosedAt
		}
		if end.After(p.OpenedAt) {
			total += end.Sub(p.OpenedAt)
		}
	}
	return total
}

// AIIncidentSeverity is the incident-severity agent's suggestion.
type AIIncidentSeverity struct {
	Severity   string `json:"severity"`
	Rationale  string `json:"rationale"`
	Confidence string `json:"confidence"`
}

// AIIncidentReportDraft is the incident-report agent's draft of the
// report, with what the writer should check before sending it.
type AIIncidentReportDraft struct {
	MajorIncidentReport
	// Gaps are what the record doesn't establish, e.g. the root cause.
	Gaps []string `json:"gaps"`
}

// AIIncidentSummary is the incident-summary agent's status summary.
type AIIncidentSummary struct {
	Summary string `json:"summary"`
}

// MajorIncidentAction is an action item: something to do for the
// incident, done or not, optionally assigned to a team member (a jman
// user by Assignee, or a Slack-only member by AssigneeSlackUserID).
type MajorIncidentAction struct {
	ID                  int64      `json:"id"`
	IncidentID          int64      `json:"incident_id"`
	Text                string     `json:"text"`
	Assignee            string     `json:"assignee,omitempty"`
	AssigneeSlackUserID string     `json:"assignee_slack_user_id,omitempty"`
	Done                bool       `json:"done"`
	DoneBy              string     `json:"done_by,omitempty"`
	DoneAt              *time.Time `json:"done_at,omitempty"`
	CreatedBy           string     `json:"created_by"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// AssigneeMember is the team member the item is assigned to, nil when it
// isn't assigned or its assignee has left the team.
func (m *MajorIncident) AssigneeMember(a *MajorIncidentAction) *MajorIncidentMember {
	for i := range m.Members {
		mem := &m.Members[i]
		if a.Assignee != "" && mem.Username == a.Assignee {
			return mem
		}
		if a.Assignee == "" && a.AssigneeSlackUserID != "" && mem.Username == "" && mem.SlackUserID == a.AssigneeSlackUserID {
			return mem
		}
	}
	return nil
}

// AIIncidentActions are the incident-actions agent's suggestions.
type AIIncidentActions struct {
	Actions []AIIncidentAction `json:"actions"`
}

// AIIncidentAction is one suggested action item, with the team member it
// would go to (empty when none is obvious) and why.
type AIIncidentAction struct {
	Text                string `json:"text"`
	Assignee            string `json:"assignee,omitempty"`
	AssigneeSlackUserID string `json:"assignee_slack_user_id,omitempty"`
	AssigneeName        string `json:"assignee_name,omitempty"`
	Reason              string `json:"reason"`
}
