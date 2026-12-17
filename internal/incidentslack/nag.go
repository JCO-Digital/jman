package incidentslack

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/verb"
)

// The nag reminds an incident's lead in Slack when nothing happens: a
// direct message, or with no Slack ID an @mention by name in the
// incident's channel. Open incidents are nagged after the severity's
// interval without activity and again every interval; monitored ones once
// a day at the lead's reminder time, after a day without activity. Each
// nag is a timeline entry, which isn't activity. See docs/incidents.md.

// nagInterval is how often the loop checks the incidents.
const nagInterval = time.Minute

// defaultReminderTime is the lead's reminder time when they haven't set
// slack_reminder_time, as for task reminders.
const defaultReminderTime = "10:00"

// nagMinutes is the configured interval for a severity; 0 is off.
func nagMinutes(severity string) int {
	switch severity {
	case models.MajorIncidentSeverityCritical:
		return config.Cfg.IncidentNagCriticalMinutes
	case models.MajorIncidentSeverityMajor:
		return config.Cfg.IncidentNagMajorMinutes
	}
	return config.Cfg.IncidentNagWarningMinutes
}

// nagDue reports whether an incident's lead is due a nag at now, given its
// last activity and last nag, the severity's interval and, for monitored
// incidents, the lead's reminder time today.
func nagDue(status string, interval time.Duration, lastActivity, lastNag, now, reminderToday time.Time) bool {
	switch status {
	case models.MajorIncidentStatusOpen:
		if interval <= 0 {
			return false
		}
		since := lastActivity
		if lastNag.After(since) {
			since = lastNag
		}
		return now.Sub(since) >= interval
	case models.MajorIncidentStatusMonitoring:
		return !now.Before(reminderToday) &&
			now.Sub(lastActivity) >= 24*time.Hour &&
			lastNag.Before(reminderToday)
	}
	return false
}

// reminderToday is the lead's slack_reminder_time today, in the server's
// time zone like the task reminders.
func reminderToday(username string, now time.Time) time.Time {
	hhmm := defaultReminderTime
	if setting, err := db.GetSetting(username, "slack_reminder_time"); err == nil && setting != nil {
		if v, ok := setting.Value.(string); ok && v != "" {
			hhmm = v
		}
	}
	t, err := time.ParseInLocation("15:04", hhmm, now.Location())
	if err != nil {
		t, _ = time.ParseInLocation("15:04", defaultReminderTime, now.Location())
	}
	return time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
}

// leadSlackID is the lead's Slack ID: their slack_id setting as it is now,
// else the one stored with the team.
func leadSlackID(inc *models.MajorIncident) string {
	if setting, err := db.GetSetting(inc.Lead, "slack_id"); err == nil && setting != nil {
		if v, ok := setting.Value.(string); ok && v != "" {
			return v
		}
	}
	return memberFor(inc, inc.Lead).SlackUserID
}

// quietFor says how long there has been no activity, e.g. "17 minutes".
func quietFor(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d/(24*time.Hour)))
	case d >= 24*time.Hour:
		return "a day"
	case d >= 2*time.Hour:
		return fmt.Sprintf("%d hours", int(d/time.Hour))
	default:
		return fmt.Sprintf("%d minutes", int(d/time.Minute))
	}
}

// nagLoop checks the incidents every minute until ctx ends. The checks run
// in the service's queue, after any channel changes before them.
func (s *Service) nagLoop(ctx context.Context) {
	t := time.NewTicker(nagInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.enqueue("nag check", func(ctx context.Context) { s.nag(ctx, time.Now()) })
		}
	}
}

// nag reminds the leads of the incidents that are due.
func (s *Service) nag(ctx context.Context, now time.Time) {
	incs, err := db.ListMajorIncidents(db.MajorIncidentFilter{Active: true})
	if err != nil {
		verb.LogPrintf(verb.Normal, "incident nag: %v", err)
		return
	}
	for i := range incs {
		inc := &incs[i]
		lastActivity, lastNag, err := db.MajorIncidentActivity(inc.ID)
		if err != nil || lastActivity.IsZero() {
			continue
		}
		interval := time.Duration(nagMinutes(inc.Severity)) * time.Minute
		if !nagDue(inc.Status, interval, lastActivity, lastNag, now, reminderToday(inc.Lead, now)) {
			continue
		}
		if err := s.nagLead(ctx, inc, now.Sub(lastActivity), now); err != nil {
			verb.LogPrintf(verb.Normal, "incident nag: %s: %v", inc.Ref(), err)
		}
	}
}

// nagLead sends the reminder and records it on the timeline.
func (s *Service) nagLead(ctx context.Context, inc *models.MajorIncident, quiet time.Duration, now time.Time) error {
	lead := memberFor(inc, inc.Lead)
	what := fmt.Sprintf("has had no activity for %s", quietFor(quiet))
	ask := "Add an update in jman"
	if inc.Status == models.MajorIncidentStatusMonitoring {
		what = fmt.Sprintf("is being monitored and %s", what)
		ask = "Close it if it's over, or add an update in jman"
	}
	if inc.SlackChannelID != "" {
		ask += fmt.Sprintf(" or in <#%s>", inc.SlackChannelID)
	}
	link := ""
	if u := incidentURL(inc); u != "" {
		link = fmt.Sprintf(" <%s|Open in jman>", u)
	}

	var how string
	if slackID := leadSlackID(inc); slackID != "" {
		dm, err := s.api.OpenDM(ctx, slackID)
		if err != nil {
			return fmt.Errorf("open DM: %w", err)
		}
		msg := fmt.Sprintf("⏰ *%s: %s* (%s) %s. You're the lead: %s.%s", inc.Ref(), inc.Title, inc.Severity, what, ask, link)
		if _, err := s.api.Post(ctx, dm, msg); err != nil {
			return fmt.Errorf("DM: %w", err)
		}
		how = "in a direct message"
	} else if inc.SlackChannelID != "" {
		msg := fmt.Sprintf("⏰ %s: the incident %s. You're the lead: %s.%s", lead.Name, what, ask, link)
		if _, err := s.api.Post(ctx, inc.SlackChannelID, msg); err != nil {
			return fmt.Errorf("post: %w", err)
		}
		how = "in the channel (no Slack ID set)"
	} else {
		// Nowhere to reach the lead: no Slack ID and no channel.
		return nil
	}

	data, _ := json.Marshal(map[string]any{"quiet_minutes": int(quiet / time.Minute)})
	e := models.MajorIncidentEvent{
		IncidentID: inc.ID, Kind: models.MajorIncidentEventNag,
		OccurredAt: now.UTC(), RecordedAt: now.UTC(),
		Text: fmt.Sprintf("Reminded the lead, %s, %s: no activity for %s", lead.Name, how, quietFor(quiet)),
		Data: data,
	}
	return db.AddMajorIncidentEvent(&e)
}
