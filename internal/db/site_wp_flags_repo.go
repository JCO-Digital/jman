package db

import (
	"database/sql"
	"fmt"

	"github.com/JCO-Digital/jman/internal/models"
)

// SetSiteWpFlags inserts or updates the current WordPress config flags for a
// site (by UUID). A nil autoUpdateCore stores the core auto-update setting
// as unknown.
func SetSiteWpFlags(siteID string, isMultisite, disallowFileMods bool, autoUpdateCore *string) error {
	dbConn := GetAPIDB()
	if dbConn == nil {
		return fmt.Errorf("database not initialized")
	}

	query := `
	INSERT INTO site_wp_flags (site_id, is_multisite, disallow_file_mods, auto_update_core, updated_at)
	VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP)
	ON CONFLICT(site_id) DO UPDATE SET
		is_multisite = excluded.is_multisite,
		disallow_file_mods = excluded.disallow_file_mods,
		auto_update_core = excluded.auto_update_core,
		updated_at = CURRENT_TIMESTAMP;
	`

	var autoUpdate sql.NullString
	if autoUpdateCore != nil {
		autoUpdate = sql.NullString{String: *autoUpdateCore, Valid: true}
	}
	if _, err := dbConn.Exec(query, siteID, isMultisite, disallowFileMods, autoUpdate); err != nil {
		return fmt.Errorf("failed to set wp flags for site %s: %w", siteID, err)
	}
	return nil
}

// SetSiteDisallowFileMods updates the stored DISALLOW_FILE_MODS flag of a
// site after jman changed it. A site without stored flags is left alone:
// its next collection stores them all.
func SetSiteDisallowFileMods(siteID string, disallow bool) error {
	dbConn := GetAPIDB()
	if dbConn == nil {
		return fmt.Errorf("database not initialized")
	}
	if _, err := dbConn.Exec(`UPDATE site_wp_flags SET disallow_file_mods = ?, updated_at = CURRENT_TIMESTAMP WHERE site_id = ?`, disallow, siteID); err != nil {
		return fmt.Errorf("failed to set DISALLOW_FILE_MODS for site %s: %w", siteID, err)
	}
	return nil
}

// SetSiteWPEnvironment stores the WP_ENVIRONMENT_TYPE found in a site's
// wp-config.php ("" when it isn't set there), or set by jman. computed
// marks a value set by an expression, whose value isn't known. Like
// SetSiteDisallowFileMods, it leaves a site without stored flags alone.
func SetSiteWPEnvironment(siteID, envType string, computed bool) error {
	dbConn := GetAPIDB()
	if dbConn == nil {
		return fmt.Errorf("database not initialized")
	}
	if _, err := dbConn.Exec(`UPDATE site_wp_flags SET wp_environment_type = ?, wp_environment_computed = ?, updated_at = CURRENT_TIMESTAMP WHERE site_id = ?`, envType, computed, siteID); err != nil {
		return fmt.Errorf("failed to set WP_ENVIRONMENT_TYPE for site %s: %w", siteID, err)
	}
	return nil
}

// GetSiteWpFlags returns a site's WordPress config flags, or nil if none
// are stored.
func GetSiteWpFlags(siteID string) (*models.SiteWpFlags, error) {
	all, err := querySiteWpFlags(` WHERE site_id = ?`, siteID)
	if err != nil {
		return nil, err
	}
	if flags, ok := all[siteID]; ok {
		return &flags, nil
	}
	return nil, nil
}

// GetAllSiteWpFlags returns a map of site UUID to its current WordPress config flags.
func GetAllSiteWpFlags() (map[string]models.SiteWpFlags, error) {
	return querySiteWpFlags("")
}

func querySiteWpFlags(where string, args ...any) (map[string]models.SiteWpFlags, error) {
	dbConn := GetAPIDB()
	if dbConn == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	rows, err := dbConn.Query(`SELECT site_id, is_multisite, disallow_file_mods, auto_update_core, wp_environment_type, wp_environment_computed, updated_at FROM site_wp_flags`+where, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query site wp flags: %w", err)
	}
	defer rows.Close()

	result := make(map[string]models.SiteWpFlags)
	for rows.Next() {
		var siteID string
		var flags models.SiteWpFlags
		var autoUpdate, envType sql.NullString
		var envComputed sql.NullBool
		if err := rows.Scan(&siteID, &flags.IsMultisite, &flags.DisallowFileMods, &autoUpdate, &envType, &envComputed, &flags.UpdatedAt); err != nil {
			return nil, fmt.Errorf("failed to scan site wp flags: %w", err)
		}
		flags.AutoUpdateCore = autoUpdate.String
		if envType.Valid {
			flags.WPEnvironmentType = &envType.String
		}
		flags.WPEnvironmentComputed = envComputed.Bool
		result[siteID] = flags
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating site wp flags: %w", err)
	}

	return result, nil
}
