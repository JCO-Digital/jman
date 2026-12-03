package db

import (
	"fmt"

	"github.com/JCO-Digital/jman/internal/models"
)

// Tables of the per-site nightly update policy overrides.
const (
	coreUpdatePolicyTable   = "site_core_update_policy"
	pluginUpdatePolicyTable = "site_plugin_update_policy"
)

// setSitePolicy sets a site's override in one of the policy tables.
func setSitePolicy(table, what, siteID, policy, updatedBy string) error {
	dbConn := GetInventoryDB()
	if dbConn == nil {
		return fmt.Errorf("database not initialized")
	}
	_, err := dbConn.Exec(`
		INSERT INTO `+table+` (site_id, policy, updated_at, updated_by)
		VALUES (?, ?, CURRENT_TIMESTAMP, ?)
		ON CONFLICT(site_id) DO UPDATE SET
			policy = excluded.policy,
			updated_at = CURRENT_TIMESTAMP,
			updated_by = excluded.updated_by`,
		siteID, policy, updatedBy)
	if err != nil {
		return fmt.Errorf("failed to set %s of site %s: %w", what, siteID, err)
	}
	return nil
}

// clearSitePolicy removes a site's override from one of the policy tables.
func clearSitePolicy(table, what, siteID string) error {
	dbConn := GetInventoryDB()
	if dbConn == nil {
		return fmt.Errorf("database not initialized")
	}
	if _, err := dbConn.Exec(`DELETE FROM `+table+` WHERE site_id = ?`, siteID); err != nil {
		return fmt.Errorf("failed to clear %s of site %s: %w", what, siteID, err)
	}
	return nil
}

// allSitePolicies returns every override in one of the policy tables, by
// site UUID.
func allSitePolicies(table, what string) (map[string]string, error) {
	dbConn := GetInventoryDB()
	if dbConn == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	rows, err := dbConn.Query(`SELECT site_id, policy FROM ` + table)
	if err != nil {
		return nil, fmt.Errorf("failed to query %ss: %w", what, err)
	}
	defer rows.Close()
	policies := make(map[string]string)
	for rows.Next() {
		var siteID, policy string
		if err := rows.Scan(&siteID, &policy); err != nil {
			return nil, fmt.Errorf("failed to scan %s: %w", what, err)
		}
		policies[siteID] = policy
	}
	return policies, rows.Err()
}

// siteEnvTier is what a site's default update policies depend on.
type siteEnvTier struct {
	env  models.SiteEnvironmentType
	tier int
}

// allSiteEnvTiers returns every inventory site's effective environment and
// tier (0 outside production), by site UUID.
func allSiteEnvTiers() (map[string]siteEnvTier, error) {
	sites, err := ListManagedSites()
	if err != nil {
		return nil, err
	}
	environments, err := GetAllSiteEnvironments()
	if err != nil {
		return nil, err
	}
	tiers, err := GetAllSiteTiers()
	if err != nil {
		return nil, err
	}
	out := make(map[string]siteEnvTier, len(sites))
	for _, s := range sites {
		env := s.Environment
		if e, ok := environments[s.ID]; ok {
			env = models.SiteEnvironmentType(e)
		}
		tier := 0
		if env == models.SiteEnvironmentProduction {
			tier = tiers[s.ID]
		}
		out[s.ID] = siteEnvTier{env: env, tier: tier}
	}
	return out, nil
}

// SetSiteCoreUpdatePolicy sets a site's core update policy override. The
// caller checks that the policy is valid.
func SetSiteCoreUpdatePolicy(siteID string, policy models.CoreUpdatePolicy, updatedBy string) error {
	return setSitePolicy(coreUpdatePolicyTable, "core update policy", siteID, string(policy), updatedBy)
}

// ClearSiteCoreUpdatePolicy removes a site's override, so the default
// applies again.
func ClearSiteCoreUpdatePolicy(siteID string) error {
	return clearSitePolicy(coreUpdatePolicyTable, "core update policy", siteID)
}

// GetAllSiteCoreUpdatePolicies returns every site's override, by site UUID.
func GetAllSiteCoreUpdatePolicies() (map[string]models.CoreUpdatePolicy, error) {
	raw, err := allSitePolicies(coreUpdatePolicyTable, "core update policy")
	if err != nil {
		return nil, err
	}
	policies := make(map[string]models.CoreUpdatePolicy, len(raw))
	for id, p := range raw {
		policies[id] = models.CoreUpdatePolicy(p)
	}
	return policies, nil
}

// GetEffectiveCoreUpdatePolicies returns the core update policy in effect
// for every inventory site, by site UUID: its override, or the default for
// its environment and tier.
func GetEffectiveCoreUpdatePolicies() (map[string]models.CoreUpdatePolicy, error) {
	sites, err := allSiteEnvTiers()
	if err != nil {
		return nil, err
	}
	overrides, err := GetAllSiteCoreUpdatePolicies()
	if err != nil {
		return nil, err
	}
	out := make(map[string]models.CoreUpdatePolicy, len(sites))
	for id, s := range sites {
		out[id] = models.EffectiveCoreUpdatePolicy(overrides[id], s.env, s.tier)
	}
	return out, nil
}
