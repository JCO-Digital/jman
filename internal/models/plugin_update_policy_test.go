package models

import "testing"

func TestEffectivePluginUpdatePolicy(t *testing.T) {
	for _, tc := range []struct {
		override PluginUpdatePolicy
		env      SiteEnvironmentType
		tier     int
		want     PluginUpdatePolicy
	}{
		{"", SiteEnvironmentStaging, 0, PluginPolicyVuln},
		{"", SiteEnvironmentProduction, TierBasic, PluginPolicyVuln},
		{"", SiteEnvironmentProduction, TierEnterprise, PluginPolicyVuln},
		{"", SiteEnvironmentArchived, 0, PluginPolicyVuln},
		{"", "", 0, PluginPolicyVuln},
		{PluginPolicyNone, SiteEnvironmentProduction, TierPremium, PluginPolicyNone},
		{PluginPolicyAll, SiteEnvironmentStaging, 0, PluginPolicyAll},
		{"bogus", SiteEnvironmentStaging, 0, PluginPolicyVuln},
	} {
		if got := EffectivePluginUpdatePolicy(tc.override, tc.env, tc.tier); got != tc.want {
			t.Errorf("EffectivePluginUpdatePolicy(%q, %q, %d) = %q, want %q", tc.override, tc.env, tc.tier, got, tc.want)
		}
	}
}
