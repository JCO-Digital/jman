package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/JCO-Digital/jman/internal/models"
)

// SetSiteMail stores a site's mail setup (by UUID) and clears the last error.
func SetSiteMail(siteID string, mail models.SiteMail, readAt time.Time) error {
	dbConn := GetAPIDB()
	if dbConn == nil {
		return fmt.Errorf("database not initialized")
	}
	data, err := json.Marshal(mail)
	if err != nil {
		return fmt.Errorf("failed to encode mail setup of site %s: %w", siteID, err)
	}
	if _, err := dbConn.Exec(`
		INSERT INTO site_mail (site_id, data_json, read_at, error) VALUES (?, ?, ?, '')
		ON CONFLICT(site_id) DO UPDATE SET data_json = excluded.data_json, read_at = excluded.read_at, error = ''`,
		siteID, string(data), readAt.UTC()); err != nil {
		return fmt.Errorf("failed to store mail setup of site %s: %w", siteID, err)
	}
	return nil
}

// SetSiteMailError stores why a site's mail setup couldn't be read, keeping
// what an earlier read found.
func SetSiteMailError(siteID, msg string) error {
	dbConn := GetAPIDB()
	if dbConn == nil {
		return fmt.Errorf("database not initialized")
	}
	if _, err := dbConn.Exec(`
		INSERT INTO site_mail (site_id, error) VALUES (?, ?)
		ON CONFLICT(site_id) DO UPDATE SET error = excluded.error`, siteID, msg); err != nil {
		return fmt.Errorf("failed to store mail setup error of site %s: %w", siteID, err)
	}
	return nil
}

// GetAllSiteMail returns every stored mail setup by site UUID.
func GetAllSiteMail() (map[string]models.SiteMailRecord, error) {
	dbConn := GetAPIDB()
	if dbConn == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	rows, err := dbConn.Query(`SELECT site_id, data_json, read_at, error FROM site_mail`)
	if err != nil {
		return nil, fmt.Errorf("failed to query mail setups: %w", err)
	}
	defer rows.Close()

	result := make(map[string]models.SiteMailRecord)
	for rows.Next() {
		var r models.SiteMailRecord
		var data sql.NullString
		var readAt sql.NullTime
		if err := rows.Scan(&r.SiteID, &data, &readAt, &r.Error); err != nil {
			return nil, fmt.Errorf("failed to scan mail setup: %w", err)
		}
		if data.Valid {
			r.Mail = &models.SiteMail{}
			if err := json.Unmarshal([]byte(data.String), r.Mail); err != nil {
				return nil, fmt.Errorf("invalid mail setup of site %s: %w", r.SiteID, err)
			}
		}
		if readAt.Valid {
			r.ReadAt = &readAt.Time
		}
		result[r.SiteID] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating mail setups: %w", err)
	}
	return result, nil
}

// SetSiteMailRouter records that a site's mail goes through the mail router.
func SetSiteMailRouter(siteID string, r models.SiteMailRouter) error {
	dbConn := GetAPIDB()
	if dbConn == nil {
		return fmt.Errorf("database not initialized")
	}
	if r.Replaced == nil {
		r.Replaced = []string{}
	}
	replaced, err := json.Marshal(r.Replaced)
	if err != nil {
		return err
	}
	if _, err := dbConn.Exec(`
		INSERT INTO site_mail_router (site_id, replaced_json, switched_at) VALUES (?, ?, ?)
		ON CONFLICT(site_id) DO UPDATE SET replaced_json = excluded.replaced_json, switched_at = excluded.switched_at`,
		siteID, string(replaced), r.SwitchedAt.UTC()); err != nil {
		return fmt.Errorf("failed to store the mail router move of site %s: %w", siteID, err)
	}
	return nil
}

// DeleteSiteMailRouter forgets a site's move to the mail router.
func DeleteSiteMailRouter(siteID string) error {
	dbConn := GetAPIDB()
	if dbConn == nil {
		return fmt.Errorf("database not initialized")
	}
	if _, err := dbConn.Exec(`DELETE FROM site_mail_router WHERE site_id = ?`, siteID); err != nil {
		return fmt.Errorf("failed to remove the mail router move of site %s: %w", siteID, err)
	}
	return nil
}

// GetAllSiteMailRouters returns the sites jman moved to the mail router, by
// site UUID.
func GetAllSiteMailRouters() (map[string]models.SiteMailRouter, error) {
	dbConn := GetAPIDB()
	if dbConn == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	rows, err := dbConn.Query(`SELECT site_id, replaced_json, switched_at FROM site_mail_router`)
	if err != nil {
		return nil, fmt.Errorf("failed to query mail router moves: %w", err)
	}
	defer rows.Close()

	result := make(map[string]models.SiteMailRouter)
	for rows.Next() {
		var siteID, replaced string
		var r models.SiteMailRouter
		if err := rows.Scan(&siteID, &replaced, &r.SwitchedAt); err != nil {
			return nil, fmt.Errorf("failed to scan mail router move: %w", err)
		}
		if err := json.Unmarshal([]byte(replaced), &r.Replaced); err != nil {
			return nil, fmt.Errorf("invalid mail router move of site %s: %w", siteID, err)
		}
		result[siteID] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating mail router moves: %w", err)
	}
	return result, nil
}
