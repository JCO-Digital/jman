package db

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/JCO-Digital/jman/internal/models"
)

// GetActiveAlertIncident returns the active (open or acknowledged) alert
// incident with the given alert key, or nil if there is none.
func GetActiveAlertIncident(alertKey string) (*models.Incident, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	row := db.QueryRow(`
		SELECT `+incidentColumns+`
		FROM incidents
		WHERE type = ? AND alert_key = ? AND status IN ('open', 'acknowledged')
		ORDER BY id DESC LIMIT 1
	`, models.IncidentTypeAlert, alertKey)
	inc, err := scanIncident(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query active alert incident: %w", err)
	}
	return inc, nil
}

// CreateAlertIncident opens an alert incident. domain is what the alert is
// about (a site or a server), shown like an uptime incident's host.
func CreateAlertIncident(alertKey, alertName, domain, severity, message string, since time.Time) (*models.Incident, error) {
	db := GetAPIDB()
	if db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	now := time.Now()
	if since.IsZero() || since.After(now) {
		since = now
	}
	var id int64
	err := db.QueryRow(`
		INSERT INTO incidents (type, alert_key, alert_name, domain, severity, status, error_message,
			error_code, down_since, pd_triggered, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, FALSE, ?, ?)
		RETURNING id
	`, models.IncidentTypeAlert, alertKey, alertName, domain, severity, models.IncidentStatusOpen,
		message, since, now, now).Scan(&id)
	if err != nil {
		return nil, fmt.Errorf("failed to create alert incident: %w", err)
	}
	return GetIncidentByID(id)
}

// UpdateAlertIncident sets an active alert incident's message and severity
// to the alert's latest.
func UpdateAlertIncident(id int64, severity, message string) error {
	db := GetAPIDB()
	if db == nil {
		return fmt.Errorf("database not initialized")
	}
	_, err := db.Exec(`
		UPDATE incidents SET severity = ?, error_message = ?, updated_at = ?
		WHERE id = ?
	`, severity, message, time.Now(), id)
	if err != nil {
		return fmt.Errorf("failed to update alert incident %d: %w", id, err)
	}
	return nil
}
