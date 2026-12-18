// Package incident holds the AI agents for incidents (major_incidents):
// incident-severity suggests a severity for the start form,
// incident-report drafts the report, and incident-summary writes a status
// summary. They are advisory: people review what they write before it is
// used. See docs/incidents.md.
//
// An incident's record holds people's names and Slack messages, so the
// agents are private (only the incident's team gets their runs, through
// the incident API) and never batched.
package incident

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
)

// incidentData is an incident with its timeline, linked alerts and action
// items.
type incidentData struct {
	inc     *models.MajorIncident
	events  []models.MajorIncidentEvent
	alerts  []models.Incident
	actions []models.MajorIncidentAction
}

// source reads an incident's data; replaced in tests.
type source func(id int64) (*incidentData, error)

func dbSource(id int64) (*incidentData, error) {
	inc, err := db.GetMajorIncident(id)
	if err != nil {
		return nil, err
	}
	if inc == nil {
		return nil, fmt.Errorf("incident %d not found", id)
	}
	d := &incidentData{inc: inc}
	if d.events, err = db.GetMajorIncidentEvents(id); err != nil {
		return nil, err
	}
	if d.alerts, err = db.GetMajorIncidentAlerts(id); err != nil {
		return nil, err
	}
	if d.actions, err = db.GetMajorIncidentActions(id); err != nil {
		return nil, err
	}
	return d, nil
}

// incidentInput is the input of the agents that work on one incident.
type incidentInput struct {
	IncidentID int64 `json:"incident_id"`
}

var incidentInputSchema = json.RawMessage(`{"type":"object","required":["incident_id"],` +
	`"properties":{"incident_id":{"type":"integer","description":"The incident's ID."}},"additionalProperties":false}`)

func validateIncidentInput(raw json.RawMessage) (json.RawMessage, error) {
	var in incidentInput
	if err := strictDecode(raw, &in); err != nil {
		return nil, err
	}
	if in.IncidentID <= 0 {
		return nil, fmt.Errorf("incident_id is required")
	}
	return json.Marshal(in)
}

func strictDecode(raw json.RawMessage, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// IncidentID reads the incident a run of an incident agent is about, 0 for
// a run that isn't about one (incident-severity).
func IncidentID(input json.RawMessage) int64 {
	var in incidentInput
	_ = json.Unmarshal(input, &in)
	return in.IncidentID
}

// timeFormat is how times are written in the record, in the server's time
// zone like the web UI's.
const timeFormat = "2006-01-02 15:04 MST"

func fmtTime(t time.Time) string { return t.In(time.Local).Format(timeFormat) }

// fmtDuration writes a duration as "2 h 5 min".
func fmtDuration(d time.Duration) string {
	d = d.Round(time.Minute)
	h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
	switch {
	case h >= 24:
		return fmt.Sprintf("%d d %d h %d min", h/24, h%24, m)
	case h > 0:
		return fmt.Sprintf("%d h %d min", h, m)
	default:
		return fmt.Sprintf("%d min", m)
	}
}

// alertText describes a linked alert as the web UI does, with its state.
func alertText(a models.Incident) string {
	var what string
	switch a.Type {
	case "alert":
		name := a.AlertName
		if name == "" {
			name = "Alert"
		}
		what = fmt.Sprintf("%s on %s", name, a.Domain)
	case "security":
		what = "Security alert on " + a.Domain
	default:
		what = a.Domain + " down"
	}
	if a.Severity != "" {
		what += " (" + a.Severity + ")"
	}
	what += ", since " + fmtTime(a.DownSince)
	if a.ResolvedAt != nil {
		what += ", resolved " + fmtTime(*a.ResolvedAt)
	} else {
		what += ", " + a.Status
	}
	if msg := strings.TrimSpace(a.ErrorMessage); msg != "" {
		what += ": " + oneLine(msg, 300)
	}
	return what
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}

// record writes what the model gets about an incident: its details, team,
// open periods, linked alerts and timeline, oldest first. Nags are left
// out; the text of every entry is kept whole.
func record(d *incidentData, now time.Time, withReport bool) string {
	inc, events, alerts := d.inc, d.events, d.alerts
	names := map[string]string{}
	for _, m := range inc.Members {
		if m.Username != "" {
			names[m.Username] = m.Name
		}
	}
	name := func(author string) string {
		if n := names[author]; n != "" {
			return n
		}
		if author == "" {
			return "jman"
		}
		return author
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Incident %s: %s\n", inc.Ref(), inc.Title)
	fmt.Fprintf(&b, "Severity: %s. Status: %s. Lead: %s.\n", inc.Severity, inc.Status, name(inc.Lead))
	var team []string
	for _, m := range inc.Members {
		n := m.Name
		if m.Username == "" {
			n += " (Slack only, e.g. a partner)"
		}
		team = append(team, n)
	}
	fmt.Fprintf(&b, "Team: %s\n", strings.Join(team, ", "))
	var periods []string
	for _, p := range inc.Periods {
		s := fmtTime(p.OpenedAt) + " – "
		if p.ClosedAt != nil {
			s += fmtTime(*p.ClosedAt)
		} else {
			s += "still open"
		}
		periods = append(periods, s)
	}
	fmt.Fprintf(&b, "Open periods: %s (time open: %s)\n", strings.Join(periods, "; "),
		fmtDuration(models.MajorIncidentOpenDuration(inc.Periods, now)))
	fmt.Fprintf(&b, "Now: %s\n", fmtTime(now))
	if t := strings.TrimSpace(inc.Description); t != "" {
		fmt.Fprintf(&b, "\nDescription:\n%s\n", t)
	}
	if t := strings.TrimSpace(inc.Impact); t != "" {
		fmt.Fprintf(&b, "\nImpact:\n%s\n", t)
	}
	if len(alerts) > 0 {
		b.WriteString("\nLinked monitoring alerts:\n")
		for _, a := range alerts {
			fmt.Fprintf(&b, "- %s\n", alertText(a))
		}
	}

	if len(d.actions) > 0 {
		b.WriteString("\nAction items:\n")
		for _, a := range d.actions {
			box := "[ ]"
			if a.Done {
				box = "[x]"
			}
			line := box + " " + strings.ReplaceAll(strings.TrimSpace(a.Text), "\n", "\n    ")
			if m := inc.AssigneeMember(&a); m != nil {
				line += " (assigned to " + m.Name + ")"
			}
			fmt.Fprintf(&b, "%s\n", line)
		}
	}

	b.WriteString("\nTimeline, oldest first:\n")
	for _, e := range events {
		var line string
		text := strings.TrimSpace(e.Text)
		switch e.Kind {
		case models.MajorIncidentEventNag:
			continue
		case models.MajorIncidentEventOpened:
			line = "Incident opened"
		case models.MajorIncidentEventClosed:
			line = "Incident closed"
		case models.MajorIncidentEventUpdate:
			line = fmt.Sprintf("Update by %s: %s", name(e.Author), text)
		case models.MajorIncidentEventSlackMessage:
			if text == "(message deleted in Slack)" {
				continue
			}
			line = fmt.Sprintf("Slack message by %s: %s", name(e.Author), text)
		case models.MajorIncidentEventAIDraft:
			line = fmt.Sprintf("Status summary posted by %s: %s", name(e.Author), text)
		default:
			line = fmt.Sprintf("%s (by %s)", text, name(e.Author))
		}
		if (e.Kind == models.MajorIncidentEventOpened || e.Kind == models.MajorIncidentEventClosed) && text != "" {
			line += ": " + text
		}
		fmt.Fprintf(&b, "[%s] %s\n", fmtTime(e.OccurredAt), line)
	}

	if withReport {
		r := inc.Report
		sections := []struct{ name, text string }{
			{"Summary", r.Summary}, {"Impact", r.Impact}, {"Timeline", r.Timeline},
			{"Root cause", r.RootCause}, {"Resolution", r.Resolution}, {"Follow-ups", r.FollowUps},
		}
		var written strings.Builder
		for _, s := range sections {
			if t := strings.TrimSpace(s.text); t != "" {
				fmt.Fprintf(&written, "\n%s:\n%s\n", s.name, t)
			}
		}
		if written.Len() > 0 {
			b.WriteString("\nReport sections already written by the team:\n")
			b.WriteString(written.String())
		}
	}
	return b.String()
}

// wrap marks the record as data for the model.
func wrap(rec string) string {
	return "<incident_record>\n" + rec + "</incident_record>"
}
