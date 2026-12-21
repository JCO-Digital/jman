package models

import "time"

// Paging: jman's own on-call rotation, escalation and phone calls, which
// replace PagerDuty (docs/paging.md). Until the switch only simulated
// alerts page.

// Page states.
const (
	PageStatusTriggered = "triggered"
	PageStatusAcked     = "acked"
	PageStatusResolved  = "resolved"
)

// Page is one alert being paged: it walks the escalation policy's steps
// until someone acknowledges it or the alert resolves.
type Page struct {
	ID int64 `json:"id"`
	// IncidentID is the alert (incidents.id) paged for, 0 for a
	// simulated alert.
	IncidentID int64 `json:"incident_id"`
	Simulated  bool  `json:"simulated"`
	// Kind is what the alert is about: uptime, security or alert.
	Kind    string `json:"kind"`
	Subject string `json:"subject"`
	Summary string `json:"summary"`
	Status  string `json:"status"`
	// Step is the index of the policy step to run next; NextStepAt when.
	Step        int        `json:"step"`
	NextStepAt  *time.Time `json:"next_step_at,omitempty"`
	TriggeredAt time.Time  `json:"triggered_at"`
	AckedBy     string     `json:"acked_by"`
	AckedVia    string     `json:"acked_via"`
	AckedAt     *time.Time `json:"acked_at,omitempty"`
	ResolvedBy  string     `json:"resolved_by"`
	ResolvedAt  *time.Time `json:"resolved_at,omitempty"`
	CreatedBy   string     `json:"created_by"`

	Notifications []PageNotification `json:"notifications,omitempty"`
}

// Page notification states.
const (
	PageNotificationCalling  = "calling"
	PageNotificationAnswered = "answered"
	PageNotificationAcked    = "acked"
	PageNotificationNoAck    = "no_ack"
	PageNotificationNoAnswer = "no_answer"
	PageNotificationBusy     = "busy"
	PageNotificationFailed   = "failed"
	PageNotificationSkipped  = "skipped"
)

// PageNotification is one call made for a page, or one that couldn't be
// made (skipped: the user has no phone number).
type PageNotification struct {
	ID       int64  `json:"id"`
	PageID   int64  `json:"page_id"`
	Step     int    `json:"step"`
	Username string `json:"username"`
	Phone    string `json:"phone"`
	// Provider is the caller that made the call (sinch, fake) and
	// ProviderID its ID for the call, which its callbacks name.
	Provider   string    `json:"provider"`
	ProviderID string    `json:"provider_id"`
	Status     string    `json:"status"`
	Detail     string    `json:"detail"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// OnCallOverride puts Username on call from StartsAt to EndsAt instead of
// the rotation.
type OnCallOverride struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	StartsAt  time.Time `json:"starts_at"`
	EndsAt    time.Time `json:"ends_at"`
	Note      string    `json:"note"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}
