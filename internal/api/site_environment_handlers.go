package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/updatejobs"
	"github.com/JCO-Digital/jman/internal/verb"
)

var validSiteEnvironments = map[string]bool{
	string(models.SiteEnvironmentProduction):  true,
	string(models.SiteEnvironmentStaging):     true,
	string(models.SiteEnvironmentDevelopment): true,
	string(models.SiteEnvironmentArchived):    true,
}

// SetSiteEnvironmentHandler sets or clears the environment classification for a site.
// An empty environment value clears the classification (unclassified).
func SetSiteEnvironmentHandler(w http.ResponseWriter, r *http.Request) {
	siteID, err := resolveSiteUUID(r.PathValue("id"))
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	var body struct {
		Environment string `json:"environment"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	if body.Environment == "" {
		if err := db.ClearSiteEnvironment(siteID); err != nil {
			verb.LogPrintf(verb.Normal, "SetSiteEnvironmentHandler: %v", err)
			WriteError(w, http.StatusInternalServerError, "Internal server error")
			return
		}
		writeSiteTierState(w, siteID)
		return
	}

	if !validSiteEnvironments[body.Environment] {
		WriteError(w, http.StatusBadRequest, fmt.Sprintf("Invalid environment: %q", body.Environment))
		return
	}
	previous := effectiveSiteEnvironment(siteID)

	if err := db.SetSiteEnvironment(siteID, body.Environment, getUsername(r)); err != nil {
		verb.LogPrintf(verb.Normal, "SetSiteEnvironmentHandler: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	syncWPEnvironmentNow(siteID, previous, getUsername(r))
	// The site's tier and default core update policy follow its
	// environment.
	writeSiteTierState(w, siteID)
}

// effectiveSiteEnvironment returns a site's environment: its
// classification, or the inventory's when it has none ("" if the site
// can't be read).
func effectiveSiteEnvironment(siteID string) models.SiteEnvironmentType {
	site, err := db.GetManagedSite(siteID)
	if err != nil || site == nil {
		return ""
	}
	return classifiedEnvironment(*site)
}

// classifiedEnvironment returns site's environment classification, or its
// inventory environment when it has none.
func classifiedEnvironment(site models.ManagedSite) models.SiteEnvironmentType {
	classified, err := db.GetSiteEnvironment(site.ID)
	if err != nil {
		verb.LogPrintf(verb.Normal, "Failed to read the environment of %s: %v", site.Domain, err)
	}
	if classified != "" {
		return models.SiteEnvironmentType(classified)
	}
	return site.Environment
}

// syncWPEnvironmentNow queues a job that sets the site's WP_ENVIRONMENT_TYPE
// to match the environment it was just given, if that differs from
// previous and the site's wp-config.php doesn't already match. Saving a
// site with its environment unchanged queues nothing. A failure is only
// logged: the environment itself was changed, and the site's agent reports
// the mismatch again later.
func syncWPEnvironmentNow(siteID string, previous models.SiteEnvironmentType, by string) {
	site, err := db.GetManagedSite(siteID)
	if err != nil || site == nil {
		if err != nil {
			verb.LogPrintf(verb.Normal, "WP environment sync of %s: %v", siteID, err)
		}
		return
	}
	env := classifiedEnvironment(*site)
	if env == previous {
		return
	}
	var current *string
	computed := false
	if flags, err := db.GetSiteWpFlags(siteID); err != nil {
		verb.LogPrintf(verb.Normal, "WP environment sync of %s: %v", site.Domain, err)
	} else if flags != nil {
		current, computed = flags.WPEnvironmentType, flags.WPEnvironmentComputed
	}
	if _, err := updatejobs.SyncWPEnvironment(*site, env, current, computed, by, true); err != nil {
		verb.LogPrintf(verb.Normal, "WP environment sync of %s: %v", site.Domain, err)
	}
}
