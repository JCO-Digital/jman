package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/pagerduty"
	"github.com/JCO-Digital/jman/internal/slack"
	"github.com/JCO-Digital/jman/internal/verb"
)

// alertmanagerBodyLimit caps an Alertmanager notification's size.
const alertmanagerBodyLimit = 1 << 20

// alertIncidentMu serializes alert notifications, so two deliveries of the
// same alert can't both open an incident.
var alertIncidentMu sync.Mutex

// alertmanagerPayload is Alertmanager's webhook notification (version 4).
type alertmanagerPayload struct {
	Version string              `json:"version"`
	Alerts  []alertmanagerAlert `json:"alerts"`
}

type alertmanagerAlert struct {
	Status      string            `json:"status"` // firing or resolved
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	StartsAt    time.Time         `json:"startsAt"`
	Fingerprint string            `json:"fingerprint"`
}

// AlertmanagerResponse answers a notification: how many alerts opened,
// updated and resolved an incident, and how many changed nothing.
type AlertmanagerResponse struct {
	OK       bool `json:"ok"`
	Opened   int  `json:"opened"`
	Updated  int  `json:"updated"`
	Resolved int  `json:"resolved"`
	Ignored  int  `json:"ignored"`
	// Paused is true when the token's check is paused: its firing alerts
	// are ignored, resolved ones still close what is open.
	Paused bool `json:"paused,omitempty"`
}

// AlertmanagerHandler handles POST /api/alerts/alertmanager, a Prometheus
// Alertmanager webhook receiver. It is public, like a check-in: the bearer
// token is a heartbeat check's check-in token, which says which
// Alertmanager is reporting (normally the one whose heartbeat it is).
//
// Each firing alert opens an alert incident, or updates its active one;
// a resolved alert resolves it. Labels used: alertname, severity
// ("critical" also pages through PagerDuty; "none" is ignored, as for an
// always-firing heartbeat alert; missing means "warning"), and host or
// instance for what the alert is about. The summary or description
// annotation becomes the incident's message.
func AlertmanagerHandler(limiter *LoginRateLimiter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := limiter.ClientIP(r)
		if !limiter.Allow(ip) {
			WriteError(w, http.StatusTooManyRequests, "Too many invalid requests, try again later")
			return
		}

		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		checkID := ""
		if ok {
			var err error
			if checkID, err = db.GetMonitorCheckIDByToken(strings.TrimSpace(token)); err != nil {
				verb.LogPrintf(verb.Normal, "AlertmanagerHandler: %v", err)
				WriteError(w, http.StatusInternalServerError, "Internal server error")
				return
			}
		}
		if checkID == "" {
			limiter.RecordFailure(ip)
			WriteError(w, http.StatusUnauthorized, "Invalid token")
			return
		}
		check, err := db.GetMonitorCheck(checkID)
		if err != nil {
			verb.LogPrintf(verb.Normal, "AlertmanagerHandler: %v", err)
			WriteError(w, http.StatusInternalServerError, "Internal server error")
			return
		}
		if check == nil || check.Type != models.MonitorCheckTypeHeartbeat {
			limiter.RecordFailure(ip)
			WriteError(w, http.StatusUnauthorized, "Invalid token")
			return
		}

		var payload alertmanagerPayload
		if err := json.NewDecoder(io.LimitReader(r.Body, alertmanagerBodyLimit)).Decode(&payload); err != nil {
			WriteError(w, http.StatusBadRequest, "Invalid Alertmanager notification")
			return
		}
		if payload.Version != "4" {
			WriteError(w, http.StatusBadRequest, "Unsupported Alertmanager notification version")
			return
		}

		// A paused check mutes its source: firing alerts are accepted and
		// ignored, like check-ins to a paused check. Resolved alerts still
		// close incidents opened before the pause.
		paused := !check.Enabled || check.OrphanedAt != nil
		resp := AlertmanagerResponse{OK: true, Paused: paused}
		alertIncidentMu.Lock()
		defer alertIncidentMu.Unlock()
		for _, a := range payload.Alerts {
			if paused && a.Status != "resolved" {
				resp.Ignored++
				continue
			}
			switch handleAlert(check, a) {
			case alertOpened:
				resp.Opened++
			case alertUpdated:
				resp.Updated++
			case alertResolved:
				resp.Resolved++
			default:
				resp.Ignored++
			}
		}
		WriteJSON(w, http.StatusOK, resp)
	}
}

type alertOutcome int

const (
	alertIgnored alertOutcome = iota
	alertOpened
	alertUpdated
	alertResolved
)

// handleAlert applies one alert of a notification from check's
// Alertmanager. Called with alertIncidentMu held.
func handleAlert(check *models.MonitorCheck, a alertmanagerAlert) alertOutcome {
	severity := strings.ToLower(strings.TrimSpace(a.Labels["severity"]))
	if severity == "" {
		severity = "warning"
	}
	if severity == "none" || a.Fingerprint == "" {
		return alertIgnored
	}
	name := cleanCheckInMessage([]byte(a.Labels["alertname"]))
	if name == "" {
		name = "Alert"
	}
	about := a.Labels["host"]
	if about == "" {
		about = a.Labels["instance"]
	}
	if about == "" {
		about = check.Name
	}
	about = cleanCheckInMessage([]byte(about))
	message := a.Annotations["summary"]
	if message == "" {
		message = a.Annotations["description"]
	}
	message = cleanCheckInMessage([]byte(message))
	if message == "" {
		message = name
	}
	key := check.ID + "/" + a.Fingerprint

	active, err := db.GetActiveAlertIncident(key)
	if err != nil {
		verb.LogPrintf(verb.Normal, "AlertmanagerHandler: %v", err)
		return alertIgnored
	}

	if a.Status == "resolved" {
		if active == nil {
			return alertIgnored
		}
		if _, err := db.ResolveIncident(active.ID, ""); err != nil {
			verb.LogPrintf(verb.Normal, "AlertmanagerHandler: %v", err)
			return alertIgnored
		}
		sendMonitorSlack(fmt.Sprintf("✅ *%s* on *%s* is resolved.", name, about))
		resolveAlertPagerDuty(active)
		return alertResolved
	}
	if a.Status != "firing" {
		return alertIgnored
	}

	if active != nil {
		if err := db.UpdateAlertIncident(active.ID, severity, message); err != nil {
			verb.LogPrintf(verb.Normal, "AlertmanagerHandler: %v", err)
			return alertIgnored
		}
		// An alert that became critical pages, unless someone has it.
		if severity == "critical" && active.Status == models.IncidentStatusOpen && !active.PDTriggered {
			triggerAlertPagerDuty(active, name, about, message)
		}
		return alertUpdated
	}

	inc, err := db.CreateAlertIncident(key, name, about, severity, message, a.StartsAt)
	if err != nil {
		verb.LogPrintf(verb.Normal, "AlertmanagerHandler: %v", err)
		return alertIgnored
	}
	icon := "⚠️"
	if severity == "critical" {
		icon = "🚨"
	}
	sendMonitorSlack(fmt.Sprintf("%s *%s* on *%s*: %s", icon, name, about, message))
	if severity == "critical" {
		triggerAlertPagerDuty(inc, name, about, message)
	}
	return alertOpened
}

// monitorSlackChannel is where uptime and alert messages go.
func monitorSlackChannel() string {
	if config.Cfg.SlackMonitorChannel != "" {
		return config.Cfg.SlackMonitorChannel
	}
	return config.Cfg.SlackChannel
}

func sendMonitorSlack(msg string) {
	if config.Cfg.TokenSlack == "" {
		return
	}
	if err := slack.SendMessageToChannel(msg, monitorSlackChannel(), true); err != nil {
		verb.LogPrintf(verb.Normal, "Failed to send Slack alert message: %v", err)
	}
}

func triggerAlertPagerDuty(inc *models.Incident, name, about, message string) {
	if !pagerduty.Enabled() {
		return
	}
	summary := fmt.Sprintf("%s on %s: %s", name, about, message)
	if err := pagerduty.TriggerAlertEvent(inc.ID, about, summary); err != nil {
		verb.LogPrintf(verb.Normal, "Failed to send PagerDuty trigger for alert incident %d: %v", inc.ID, err)
		return
	}
	if err := db.SetIncidentPDTriggered(inc.ID, true); err != nil {
		verb.LogPrintf(verb.Normal, "%v", err)
	}
}

// resolveAlertPagerDuty resolves an alert incident's PagerDuty alert, if
// it paged.
func resolveAlertPagerDuty(inc *models.Incident) {
	if inc.PDTriggered && pagerduty.Enabled() {
		if err := pagerduty.ResolveAlertEvent(inc.ID); err != nil {
			verb.LogPrintf(verb.Normal, "Failed to resolve PagerDuty for alert incident %d: %v", inc.ID, err)
		}
	}
}
