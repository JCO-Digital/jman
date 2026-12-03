package models

// PluginUpdatePolicy is what the nightly plugin update does for a site
// (see "Nightly updates" in README_API.md).
type PluginUpdatePolicy string

const (
	// PluginPolicyNone leaves the site's plugins alone.
	PluginPolicyNone PluginUpdatePolicy = "none"
	// PluginPolicyVuln updates the plugins with an open, unmuted
	// vulnerability exposure that have an update.
	PluginPolicyVuln PluginUpdatePolicy = "vuln"
	// PluginPolicyAll updates every plugin with an update. Update-locked
	// plugins are still only updated when they are vulnerable, and then
	// only to a fix release.
	PluginPolicyAll PluginUpdatePolicy = "all"
)

// Valid reports whether p is one of the policies.
func (p PluginUpdatePolicy) Valid() bool {
	switch p {
	case PluginPolicyNone, PluginPolicyVuln, PluginPolicyAll:
		return true
	}
	return false
}

// DefaultPluginUpdatePolicy is a site's policy without an override. For
// now every site updates its vulnerable plugins; env and tier (the site's
// own tier, 0 for none) are taken so a default by environment or tier, as
// DefaultCoreUpdatePolicy has, changes only this function.
func DefaultPluginUpdatePolicy(env SiteEnvironmentType, tier int) PluginUpdatePolicy {
	return PluginPolicyVuln
}

// EffectivePluginUpdatePolicy is override when it's set, else the default.
func EffectivePluginUpdatePolicy(override PluginUpdatePolicy, env SiteEnvironmentType, tier int) PluginUpdatePolicy {
	if override.Valid() {
		return override
	}
	return DefaultPluginUpdatePolicy(env, tier)
}
