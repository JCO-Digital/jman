package db

import "github.com/JCO-Digital/jman/internal/models"

// SetSitePluginUpdatePolicy sets a site's plugin update policy override.
// The caller checks that the policy is valid.
func SetSitePluginUpdatePolicy(siteID string, policy models.PluginUpdatePolicy, updatedBy string) error {
	return setSitePolicy(pluginUpdatePolicyTable, "plugin update policy", siteID, string(policy), updatedBy)
}

// ClearSitePluginUpdatePolicy removes a site's override, so the default
// applies again.
func ClearSitePluginUpdatePolicy(siteID string) error {
	return clearSitePolicy(pluginUpdatePolicyTable, "plugin update policy", siteID)
}

// GetAllSitePluginUpdatePolicies returns every site's override, by site
// UUID.
func GetAllSitePluginUpdatePolicies() (map[string]models.PluginUpdatePolicy, error) {
	raw, err := allSitePolicies(pluginUpdatePolicyTable, "plugin update policy")
	if err != nil {
		return nil, err
	}
	policies := make(map[string]models.PluginUpdatePolicy, len(raw))
	for id, p := range raw {
		policies[id] = models.PluginUpdatePolicy(p)
	}
	return policies, nil
}

// GetEffectivePluginUpdatePolicies returns the plugin update policy in
// effect for every inventory site, by site UUID: its override, or the
// default for its environment and tier.
func GetEffectivePluginUpdatePolicies() (map[string]models.PluginUpdatePolicy, error) {
	sites, err := allSiteEnvTiers()
	if err != nil {
		return nil, err
	}
	overrides, err := GetAllSitePluginUpdatePolicies()
	if err != nil {
		return nil, err
	}
	out := make(map[string]models.PluginUpdatePolicy, len(sites))
	for id, s := range sites {
		out[id] = models.EffectivePluginUpdatePolicy(overrides[id], s.env, s.tier)
	}
	return out, nil
}
