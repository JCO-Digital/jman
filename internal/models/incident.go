package models

import "time"

// Incident status constants.
const (
	IncidentStatusOpen         = "open"
	IncidentStatusAcknowledged = "acknowledged"
	IncidentStatusResolved     = "resolved"
	IncidentStatusClosed       = "closed"
)

// Incident types. An uptime incident follows a monitor check's outage; a
// security incident groups a site's file scan findings and only a person
// closes it; an alert incident follows one alert from a Prometheus
// Alertmanager (POST /api/alerts/alertmanager) and resolves when the alert
// does.
const (
	IncidentTypeUptime   = "uptime"
	IncidentTypeSecurity = "security"
	IncidentTypeAlert    = "alert"
)

// Incident represents an outage of a monitored site, or a security
// incident on a scanned one.
type Incident struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	CheckID  string `json:"check_id"`
	SiteID   string `json:"site_id,omitempty"`
	Severity string `json:"severity,omitempty"`
	// Escalation says why a security incident is critical though no single
	// finding is.
	Escalation     string     `json:"escalation,omitempty"`
	Domain         string     `json:"domain"`
	Status         string     `json:"status"` // open, acknowledged, resolved, closed
	ErrorMessage   string     `json:"error_message"`
	ErrorCode      int        `json:"error_code"`
	DownSince      time.Time  `json:"down_since"`
	AcknowledgedBy *string    `json:"acknowledged_by,omitempty"`
	AcknowledgedAt *time.Time `json:"acknowledged_at,omitempty"`
	ResolvedBy     *string    `json:"resolved_by,omitempty"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
	PDTriggered    bool       `json:"pd_triggered"`
	// AlertName is an alert incident's alert (Alertmanager's alertname).
	AlertName string `json:"alert_name,omitempty"`
	// AlertKey identifies an alert incident's alert: the reporting
	// heartbeat check and the alert's fingerprint.
	AlertKey string `json:"-"`
	// MajorIncidentID is the incident the alert was escalated to, 0 when
	// it wasn't.
	MajorIncidentID int64     `json:"major_incident_id,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}
