package models

import "strings"

// SiteEnvironmentType classifies a site's deployment environment.
type SiteEnvironmentType string

const (
	SiteEnvironmentProduction  SiteEnvironmentType = "production"
	SiteEnvironmentStaging     SiteEnvironmentType = "staging"
	SiteEnvironmentDevelopment SiteEnvironmentType = "development"
	SiteEnvironmentArchived    SiteEnvironmentType = "archived"
)

// InferEnvironmentFromDomain guesses a site's environment from its primary domain.
// It returns an empty SiteEnvironmentType if no pattern matches.
func InferEnvironmentFromDomain(domain string) SiteEnvironmentType {
	d := strings.ToLower(domain)

	switch {
	case strings.Contains(d, ".staging."):
		return SiteEnvironmentStaging
	case strings.Contains(d, ".dev."), strings.Contains(d, ".develop."), strings.Contains(d, ".development."):
		return SiteEnvironmentDevelopment
	default:
		return ""
	}
}

// WordPress environment types (wp_get_environment_type). WordPress treats
// any other WP_ENVIRONMENT_TYPE value as production.
const (
	WPEnvironmentProduction  = "production"
	WPEnvironmentStaging     = "staging"
	WPEnvironmentDevelopment = "development"
	WPEnvironmentLocal       = "local"
)

// ValidWPEnvironmentType reports whether t is a WP_ENVIRONMENT_TYPE value
// WordPress accepts.
func ValidWPEnvironmentType(t string) bool {
	switch t {
	case WPEnvironmentProduction, WPEnvironmentStaging, WPEnvironmentDevelopment, WPEnvironmentLocal:
		return true
	}
	return false
}

// WPEnvironmentTypeFor returns the WP_ENVIRONMENT_TYPE a site of
// environment env should have, or "" for an unclassified site, which jman
// leaves alone. WordPress has no archived type, so archived sites are
// staging.
func WPEnvironmentTypeFor(env SiteEnvironmentType) string {
	switch env {
	case SiteEnvironmentProduction:
		return WPEnvironmentProduction
	case SiteEnvironmentStaging, SiteEnvironmentArchived:
		return WPEnvironmentStaging
	case SiteEnvironmentDevelopment:
		return WPEnvironmentDevelopment
	}
	return ""
}
