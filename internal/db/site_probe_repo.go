package db

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/JCO-Digital/jman/internal/models"
)

// RecordSiteProbeSeen stores that jman-agent looked for jman's own requests
// in a site's access log at checkedAt, and when the newest one it found was
// made (nil for none). A stored time is only replaced by a newer one, so an
// agent that lost its state doesn't erase it.
func RecordSiteProbeSeen(siteID string, lastSeen *time.Time, checkedAt time.Time) error {
	dbConn := GetAPIDB()
	if dbConn == nil {
		return fmt.Errorf("database not initialized")
	}
	var seen sql.NullTime
	if lastSeen != nil {
		seen = sql.NullTime{Time: lastSeen.UTC(), Valid: true}
	}
	_, err := dbConn.Exec(`
		INSERT INTO site_probe_seen (site_id, last_seen_at, first_checked_at, checked_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(site_id) DO UPDATE SET
			last_seen_at = CASE
				WHEN last_seen_at IS NULL OR excluded.last_seen_at > last_seen_at THEN excluded.last_seen_at
				ELSE last_seen_at END,
			checked_at = excluded.checked_at`,
		siteID, seen, checkedAt.UTC(), checkedAt.UTC())
	if err != nil {
		return fmt.Errorf("failed to record the last seen probe for site %s: %w", siteID, err)
	}
	return nil
}

// GetAllSiteProbeSeen returns, by site UUID, when jman's own requests last
// showed up in each site's access log, for the sites jman-agent has reported.
func GetAllSiteProbeSeen() (map[string]models.SiteProbeSeen, error) {
	dbConn := GetAPIDB()
	if dbConn == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	rows, err := dbConn.Query(`SELECT site_id, last_seen_at, first_checked_at, checked_at FROM site_probe_seen`)
	if err != nil {
		return nil, fmt.Errorf("failed to query last seen probes: %w", err)
	}
	defer rows.Close()

	result := make(map[string]models.SiteProbeSeen)
	for rows.Next() {
		var siteID string
		var seen models.SiteProbeSeen
		var lastSeen sql.NullTime
		if err := rows.Scan(&siteID, &lastSeen, &seen.FirstCheckedAt, &seen.CheckedAt); err != nil {
			return nil, fmt.Errorf("failed to scan last seen probe: %w", err)
		}
		if lastSeen.Valid {
			seen.LastSeenAt = &lastSeen.Time
		}
		result[siteID] = seen
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating last seen probes: %w", err)
	}
	return result, nil
}
