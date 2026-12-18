package incident

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/JCO-Digital/jman/internal/ai"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
)

// The agents' names in the API.
const (
	SeverityName = "incident-severity"
	ReportName   = "incident-report"
	SummaryName  = "incident-summary"
	ActionsName  = "incident-actions"
)

var (
	//go:embed severity.md
	severityPrompt string
	//go:embed report.md
	reportPrompt string
	//go:embed summary.md
	summaryPrompt string
	//go:embed actions.md
	actionsPrompt string
)

// All returns the incident agents reading jman-api's data.
func All() []ai.Agent {
	return []ai.Agent{
		&Severity{alerts: alertsByID},
		&Report{load: dbSource, now: time.Now},
		&Summary{load: dbSource, now: time.Now},
		&Actions{load: dbSource, now: time.Now},
	}
}

// alertsByID reads the alerts that exist among ids.
func alertsByID(ids []int64) ([]models.Incident, error) {
	var out []models.Incident
	for _, id := range ids {
		a, err := db.GetIncidentByID(id)
		if err != nil {
			continue
		}
		out = append(out, *a)
	}
	return out, nil
}

// str is a string property of an output schema.
func str(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func object(required []string, props map[string]any) map[string]any {
	return map[string]any{"type": "object", "additionalProperties": false, "required": required, "properties": props}
}

var confidence = map[string]any{"type": "string", "enum": []string{"low", "medium", "high"}}

// --- incident-severity ---------------------------------------------------

// Severity suggests a severity from the start form.
type Severity struct {
	alerts func(ids []int64) ([]models.Incident, error)
}

// SeverityInput is the start form's text and the alerts being escalated.
type SeverityInput struct {
	Title       string  `json:"title"`
	Description string  `json:"description,omitempty"`
	Impact      string  `json:"impact,omitempty"`
	AlertIDs    []int64 `json:"alert_ids,omitempty"`
}

const maxFormText = 20000

// Spec implements ai.Agent.
func (a *Severity) Spec() ai.Spec {
	return ai.Spec{
		Name:        SeverityName,
		Version:     "2",
		Description: "Suggests warning, major or critical for an incident being started, from its title, description, impact and escalated alerts.",
		Effort:      "low",
		System:      severityPrompt,
		InputSchema: json.RawMessage(`{"type":"object","required":["title"],"properties":{` +
			`"title":{"type":"string"},"description":{"type":"string"},"impact":{"type":"string"},` +
			`"alert_ids":{"type":"array","items":{"type":"integer"}}},"additionalProperties":false}`),
		OutputSchema: object([]string{"severity", "rationale", "confidence"}, map[string]any{
			"severity":   map[string]any{"type": "string", "enum": models.MajorIncidentSeverities},
			"rationale":  str("One or two short sentences citing what decided it."),
			"confidence": confidence,
		}),
		MaxTokens: 8000,
		ReuseFor:  time.Hour,
		Timeout:   2 * time.Minute,
		Private:   true,
	}
}

// ValidateInput implements ai.Agent.
func (a *Severity) ValidateInput(raw json.RawMessage) (json.RawMessage, error) {
	var in SeverityInput
	if err := strictDecode(raw, &in); err != nil {
		return nil, err
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	in.Impact = strings.TrimSpace(in.Impact)
	if in.Title == "" {
		return nil, fmt.Errorf("title is required")
	}
	if len(in.Title)+len(in.Description)+len(in.Impact) > maxFormText {
		return nil, fmt.Errorf("the text is too long (at most %d characters)", maxFormText)
	}
	if len(in.AlertIDs) > 50 {
		return nil, fmt.Errorf("at most 50 alerts")
	}
	return json.Marshal(in)
}

// Prompt implements ai.Agent.
func (a *Severity) Prompt(ctx context.Context, raw json.RawMessage) (ai.Prompt, error) {
	var in SeverityInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return ai.Prompt{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Title: %s\n", in.Title)
	if in.Description != "" {
		fmt.Fprintf(&b, "\nDescription:\n%s\n", in.Description)
	}
	if in.Impact != "" {
		fmt.Fprintf(&b, "\nImpact:\n%s\n", in.Impact)
	}
	if len(in.AlertIDs) > 0 {
		alerts, err := a.alerts(in.AlertIDs)
		if err != nil {
			return ai.Prompt{}, err
		}
		if len(alerts) > 0 {
			b.WriteString("\nEscalated monitoring alerts:\n")
			for _, al := range alerts {
				fmt.Fprintf(&b, "- %s\n", alertText(al))
			}
		}
	}
	return ai.Prompt{
		Text:  "<incident_form>\n" + b.String() + "</incident_form>\n\nSuggest the incident's severity.",
		State: raw,
	}, nil
}

// Finalize implements ai.Agent.
func (a *Severity) Finalize(ctx context.Context, p ai.Prompt, answer json.RawMessage) (json.RawMessage, error) {
	var got models.AIIncidentSeverity
	if err := json.Unmarshal(answer, &got); err != nil {
		return nil, err
	}
	if !models.ValidMajorIncidentSeverity(got.Severity) {
		return nil, fmt.Errorf("unknown severity %q", got.Severity)
	}
	got.Rationale = strings.TrimSpace(got.Rationale)
	return json.Marshal(got)
}

// FakeAnswer implements ai.Faker for local development: critical when the
// text speaks of all sites or a server, major when a site is down,
// otherwise warning.
func (a *Severity) FakeAnswer(ctx context.Context, p ai.Prompt) (json.RawMessage, error) {
	out := models.AIIncidentSeverity{Severity: models.MajorIncidentSeverityWarning, Confidence: "low",
		Rationale: "Fake suggestion (aiFake): nothing says a site is down."}
	text := strings.ToLower(p.Text)
	for _, rule := range []struct{ severity, word string }{
		{models.MajorIncidentSeverityCritical, "all sites"}, {models.MajorIncidentSeverityCritical, "kaikki"},
		{models.MajorIncidentSeverityCritical, "server"}, {models.MajorIncidentSeverityCritical, "hacked"},
		{models.MajorIncidentSeverityMajor, " down"}, {models.MajorIncidentSeverityMajor, "alhaalla"},
		{models.MajorIncidentSeverityMajor, "ei toimi"},
	} {
		if strings.Contains(text, rule.word) {
			out.Severity = rule.severity
			out.Rationale = fmt.Sprintf("Fake suggestion (aiFake): the text mentions %q.", strings.TrimSpace(rule.word))
			break
		}
	}
	return json.Marshal(out)
}

// --- incident-report -----------------------------------------------------

// Report drafts an incident's report.
type Report struct {
	load source
	now  func() time.Time
}

// Spec implements ai.Agent.
func (a *Report) Spec() ai.Spec {
	return ai.Spec{
		Name:        ReportName,
		Version:     "2",
		Description: "Drafts an incident's report for clients and partners from its record, with what the writer should check.",
		Effort:      "high",
		System:      reportPrompt,
		InputSchema: incidentInputSchema,
		OutputSchema: object([]string{"summary", "impact", "timeline", "root_cause", "resolution", "follow_ups", "gaps"}, map[string]any{
			"summary":    str("Two to four sentences."),
			"impact":     str("Who and what was affected, how and for how long."),
			"timeline":   str("Key moments, one per line: \"YYYY-MM-DD HH:MM – what happened\"."),
			"root_cause": str("Why it happened, as far as the record shows."),
			"resolution": str("What was done to restore service."),
			"follow_ups": str("Actions, one per line starting with \"- \"."),
			"gaps":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "What to check or add before sending."},
		}),
		MaxTokens: 32000,
		Timeout:   5 * time.Minute,
		Private:   true,
	}
}

// ValidateInput implements ai.Agent.
func (a *Report) ValidateInput(raw json.RawMessage) (json.RawMessage, error) {
	return validateIncidentInput(raw)
}

// Prompt implements ai.Agent.
func (a *Report) Prompt(ctx context.Context, raw json.RawMessage) (ai.Prompt, error) {
	d, err := a.load(IncidentID(raw))
	if err != nil {
		return ai.Prompt{}, err
	}
	return ai.Prompt{
		Text:  wrap(record(d, a.now(), true)) + "\n\nDraft the incident report.",
		State: raw,
	}, nil
}

// Finalize implements ai.Agent.
func (a *Report) Finalize(ctx context.Context, p ai.Prompt, answer json.RawMessage) (json.RawMessage, error) {
	var got models.AIIncidentReportDraft
	if err := json.Unmarshal(answer, &got); err != nil {
		return nil, err
	}
	r := &got.MajorIncidentReport
	for _, s := range []*string{&r.Summary, &r.Impact, &r.Timeline, &r.RootCause, &r.Resolution, &r.FollowUps} {
		*s = strings.TrimSpace(*s)
	}
	gaps := []string{}
	for _, g := range got.Gaps {
		if g = strings.TrimSpace(g); g != "" {
			gaps = append(gaps, g)
		}
	}
	got.Gaps = gaps
	return json.Marshal(got)
}

// FakeAnswer implements ai.Faker from the incident's own fields, for local
// development.
func (a *Report) FakeAnswer(ctx context.Context, p ai.Prompt) (json.RawMessage, error) {
	d, err := a.load(IncidentID(p.State))
	if err != nil {
		return nil, err
	}
	inc, events := d.inc, d.events
	var timeline []string
	for _, e := range events {
		if e.IsMarker() {
			timeline = append(timeline, fmt.Sprintf("%s – Incident %s", fmtTime(e.OccurredAt), e.Kind))
		}
	}
	out := models.AIIncidentReportDraft{
		MajorIncidentReport: models.MajorIncidentReport{
			Summary:    "Fake draft (aiFake): " + inc.Title + ".",
			Impact:     orFake(inc.Impact),
			Timeline:   strings.Join(timeline, "\n"),
			RootCause:  "The cause is still being investigated.",
			Resolution: orFake(inc.Description),
			FollowUps:  "- Proposed: review monitoring for this site.",
		},
		Gaps: []string{"This is a fake draft: aiFake is on."},
	}
	return json.Marshal(out)
}

func orFake(s string) string {
	if s = strings.TrimSpace(s); s != "" {
		return s
	}
	return "(fake draft: nothing in the record)"
}

// --- incident-summary ----------------------------------------------------

// Summary writes a status summary of an incident for its Slack channel.
type Summary struct {
	load source
	now  func() time.Time
}

// Spec implements ai.Agent.
func (a *Summary) Spec() ai.Spec {
	return ai.Spec{
		Name:         SummaryName,
		Version:      "2",
		Description:  "Writes a short status summary of an incident from its record, for the team to post in its Slack channel.",
		Effort:       "medium",
		System:       summaryPrompt,
		InputSchema:  incidentInputSchema,
		OutputSchema: object([]string{"summary"}, map[string]any{"summary": str("The status summary, under about 150 words.")}),
		MaxTokens:    16000,
		Timeout:      3 * time.Minute,
		Private:      true,
	}
}

// ValidateInput implements ai.Agent.
func (a *Summary) ValidateInput(raw json.RawMessage) (json.RawMessage, error) {
	return validateIncidentInput(raw)
}

// Prompt implements ai.Agent.
func (a *Summary) Prompt(ctx context.Context, raw json.RawMessage) (ai.Prompt, error) {
	d, err := a.load(IncidentID(raw))
	if err != nil {
		return ai.Prompt{}, err
	}
	return ai.Prompt{
		Text:  wrap(record(d, a.now(), false)) + "\n\nWrite the status summary.",
		State: raw,
	}, nil
}

// Finalize implements ai.Agent.
func (a *Summary) Finalize(ctx context.Context, p ai.Prompt, answer json.RawMessage) (json.RawMessage, error) {
	var got models.AIIncidentSummary
	if err := json.Unmarshal(answer, &got); err != nil {
		return nil, err
	}
	got.Summary = strings.TrimSpace(got.Summary)
	if got.Summary == "" {
		return nil, fmt.Errorf("the summary is empty")
	}
	return json.Marshal(got)
}

// FakeAnswer implements ai.Faker, for local development.
func (a *Summary) FakeAnswer(ctx context.Context, p ai.Prompt) (json.RawMessage, error) {
	d, err := a.load(IncidentID(p.State))
	if err != nil {
		return nil, err
	}
	inc, events := d.inc, d.events
	last := "nothing yet"
	for i := len(events) - 1; i >= 0; i-- {
		if k := events[i].Kind; k == models.MajorIncidentEventUpdate || k == models.MajorIncidentEventSlackMessage {
			last = events[i].Text
			break
		}
	}
	return json.Marshal(models.AIIncidentSummary{Summary: fmt.Sprintf(
		"*Fake summary (aiFake)*\n%s is %s (%s). Latest: %s", inc.Ref(), inc.Status, inc.Severity, last)})
}

// --- incident-actions ----------------------------------------------------

// Actions suggests action items that aren't on the incident's list yet.
type Actions struct {
	load source
	now  func() time.Time
}

// maxSuggestedActions bounds the suggestions of one run.
const maxSuggestedActions = 10

// Spec implements ai.Agent.
func (a *Actions) Spec() ai.Spec {
	return ai.Spec{
		Name:        ActionsName,
		Version:     "1",
		Description: "Suggests action items for an incident from its record, with who on the team they would go to.",
		Effort:      "medium",
		System:      actionsPrompt,
		InputSchema: incidentInputSchema,
		OutputSchema: object([]string{"actions"}, map[string]any{
			"actions": map[string]any{"type": "array", "items": object([]string{"text", "assignee", "reason"}, map[string]any{
				"text":     str("What to do, as a short imperative sentence; more lines only when needed."),
				"assignee": str("The team member's name exactly as in the team list, or an empty string."),
				"reason":   str("One short sentence: why, from the record."),
			})},
		}),
		MaxTokens: 16000,
		Timeout:   3 * time.Minute,
		Private:   true,
	}
}

// ValidateInput implements ai.Agent.
func (a *Actions) ValidateInput(raw json.RawMessage) (json.RawMessage, error) {
	return validateIncidentInput(raw)
}

// actionsState keeps the team, to turn the suggested names into members.
type actionsState struct {
	IncidentID int64                        `json:"incident_id"`
	Members    []models.MajorIncidentMember `json:"members"`
	Existing   []string                     `json:"existing"`
}

// Prompt implements ai.Agent.
func (a *Actions) Prompt(ctx context.Context, raw json.RawMessage) (ai.Prompt, error) {
	d, err := a.load(IncidentID(raw))
	if err != nil {
		return ai.Prompt{}, err
	}
	st := actionsState{IncidentID: d.inc.ID, Members: d.inc.Members}
	for _, act := range d.actions {
		st.Existing = append(st.Existing, act.Text)
	}
	state, err := json.Marshal(st)
	if err != nil {
		return ai.Prompt{}, err
	}
	return ai.Prompt{
		Text:  wrap(record(d, a.now(), false)) + "\n\nSuggest action items that aren't on the list yet.",
		State: state,
	}, nil
}

// Finalize implements ai.Agent: it trims the suggestions, drops empty ones,
// ones already on the list and repeats, and turns the assignee names into
// team members (none when the name isn't on the team).
func (a *Actions) Finalize(ctx context.Context, p ai.Prompt, answer json.RawMessage) (json.RawMessage, error) {
	var st actionsState
	if err := json.Unmarshal(p.State, &st); err != nil {
		return nil, err
	}
	var got struct {
		Actions []struct {
			Text, Assignee, Reason string
		} `json:"actions"`
	}
	if err := json.Unmarshal(answer, &got); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, t := range st.Existing {
		seen[normalize(t)] = true
	}
	out := models.AIIncidentActions{Actions: []models.AIIncidentAction{}}
	for _, s := range got.Actions {
		text := strings.TrimSpace(s.Text)
		if text == "" || seen[normalize(text)] || len(out.Actions) == maxSuggestedActions {
			continue
		}
		seen[normalize(text)] = true
		act := models.AIIncidentAction{Text: text, Reason: strings.TrimSpace(s.Reason)}
		for _, m := range st.Members {
			if name := strings.TrimSpace(s.Assignee); name != "" && strings.EqualFold(m.Name, name) {
				act.AssigneeName = m.Name
				if m.Username != "" {
					act.Assignee = m.Username
				} else {
					act.AssigneeSlackUserID = m.SlackUserID
				}
				break
			}
		}
		out.Actions = append(out.Actions, act)
	}
	return json.Marshal(out)
}

func normalize(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// FakeAnswer implements ai.Faker, for local development.
func (a *Actions) FakeAnswer(ctx context.Context, p ai.Prompt) (json.RawMessage, error) {
	var st actionsState
	if err := json.Unmarshal(p.State, &st); err != nil {
		return nil, err
	}
	lead := ""
	if len(st.Members) > 0 {
		lead = st.Members[0].Name
	}
	type item struct {
		Text     string `json:"text"`
		Assignee string `json:"assignee"`
		Reason   string `json:"reason"`
	}
	return json.Marshal(map[string][]item{"actions": {
		{"Check the error logs for the first failure", lead, "Fake suggestion (aiFake)."},
		{"Tell the client when service is back", "", "Fake suggestion (aiFake)."},
	}})
}
