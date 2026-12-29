package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/JCO-Digital/jman/internal/cache"
	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/sitestate"
	"github.com/JCO-Digital/jman/internal/updatejobs"
	"github.com/JCO-Digital/jman/internal/verb"
)

// maxAgentReportBodyBytes bounds the size of a single agent report to guard
// against a misbehaving or compromised agent token flooding the server.
const maxAgentReportBodyBytes = 2 * 1024 * 1024 // 2 MiB

// AgentManifestHandler tells a jman-agent instance which sites it should
// collect data for on its own server, keyed by the server identified by its
// agent token.
func AgentManifestHandler(w http.ResponseWriter, r *http.Request) {
	claims := GetAgentClaims(r.Context())
	if claims == nil {
		WriteError(w, http.StatusUnauthorized, "Agent authentication required")
		return
	}

	sites, err := cache.GetSitesForServer(claims.ServerID)
	if err != nil {
		verb.LogPrintf(verb.Normal, "Failed to load sites for server %s: %v", claims.ServerID, err)
		WriteError(w, http.StatusInternalServerError, "Failed to load sites")
		return
	}

	manifest := models.AgentManifest{
		ServerID:   claims.ServerID,
		Sites:      make([]models.AgentManifestSite, 0, len(sites)),
		APIVersion: config.AppVersion,
		// Agents of this version and later collect WordPress data; older
		// ones ignore the field and stay on the SSH refresh.
		WPDataIntervalMinutes:      config.AgentWPDataIntervalMinutes(),
		CollectUsers:               true,
		ScanIntervalMinutes:        config.AgentScanIntervalMinutes(),
		ContentScanIntervalMinutes: config.AgentContentScanIntervalMinutes(),
		RemoveTruncatedCore:        !config.Cfg.AgentTruncatedCoreCleanupDisabled,
	}
	for _, site := range sites {
		// SpinupWP sites go through deploying -> deployed (or failed), and
		// external sites are active/paused/archived; a site that isn't live
		// yet (e.g. a staging site mid-clone) or has been paused has nothing
		// for the agent to collect, so leave it out of the manifest
		// entirely. site_user is passed through only as an optional
		// fallback hint (see AgentManifestSite doc comment) — it's not
		// required, since most servers use SpinupWP's shared /sites/<domain>
		// layout rather than a dedicated Unix user per site.
		if site.Status != "deployed" && site.Status != "active" {
			verb.LogPrintf(verb.Verbose, "Excluding %s from agent manifest: status=%q", site.Domain, site.Status)
			continue
		}

		entry := models.AgentManifestSite{
			SiteID:      site.ID,
			Domain:      site.Domain,
			SiteUser:    site.SSHUser,
			IsWordpress: site.IsWordpress,
		}
		if site.Provider == "spinupwp" {
			entry.LegacySiteID, _ = strconv.Atoi(site.ProviderSiteID)
		}
		if site.IsWordpress && manifest.WPDataIntervalMinutes > 0 {
			hash, err := sitestate.StoredHash(site.ID)
			if err != nil {
				// An empty hash just makes the agent send its data in full.
				verb.LogPrintf(verb.Normal, "Failed to compute stored WordPress data hash for %s: %v", site.Domain, err)
			}
			entry.WPDataHash = hash
		}
		manifest.Sites = append(manifest.Sites, entry)
	}

	WriteJSON(w, http.StatusOK, manifest)
}

// maxWPEnvironmentTypeLen bounds the WP_ENVIRONMENT_TYPE an agent may
// report; longer values are stored cut short.
const maxWPEnvironmentTypeLen = 64

// applyAgentWPEnvironment stores the WP_ENVIRONMENT_TYPE jman-agent found
// in a site's wp-config.php and, if it doesn't match the site's
// environment, queues a job that sets it. environments are the sites'
// environment classifications.
func applyAgentWPEnvironment(site models.ManagedSite, environments map[string]string, report models.AgentReportSite) {
	current := *report.WPEnvironmentType
	if len(current) > maxWPEnvironmentTypeLen {
		current = current[:maxWPEnvironmentTypeLen]
	}
	computed := report.WPEnvironmentComputed != nil && *report.WPEnvironmentComputed
	if computed {
		current = ""
	}
	if err := db.SetSiteWPEnvironment(site.ID, current, computed); err != nil {
		verb.LogPrintf(verb.Normal, "Failed to set WP_ENVIRONMENT_TYPE for site %s: %v", site.ID, err)
	}
	env := site.Environment
	if classified, ok := environments[site.ID]; ok {
		env = models.SiteEnvironmentType(classified)
	}
	if _, err := updatejobs.SyncWPEnvironment(site, env, &current, computed, updatejobs.WPEnvironmentSyncCreatedBy, false); err != nil {
		verb.LogPrintf(verb.Normal, "Failed to queue a WP_ENVIRONMENT_TYPE change for %s: %v", site.Domain, err)
	}
}

// applyAgentProbeSeen stores when jman's own requests last showed up in a
// site's access log, "" if never. A time that isn't valid, or is in the
// future, is dropped.
func applyAgentProbeSeen(siteID, reported string, checkedAt time.Time) {
	var lastSeen *time.Time
	if reported != "" {
		t, err := time.Parse(time.RFC3339, reported)
		if err != nil || t.After(time.Now().Add(5*time.Minute)) {
			verb.LogPrintf(verb.Normal, "Ignoring invalid last_probe_seen_at %q for site %s", reported, siteID)
			return
		}
		lastSeen = &t
	}
	if err := db.RecordSiteProbeSeen(siteID, lastSeen, checkedAt); err != nil {
		verb.LogPrintf(verb.Normal, "%v", err)
	}
}

// maxAgentPlugins bounds the plugin list an agent may report for one site.
const maxAgentPlugins = 2000

// applyAgentWPData stores a site's WordPress data collected by jman-agent:
// a failure is recorded so it can be shown and alerted on; a success
// counts as a collection (which takes the site off the SSH refresh), and
// full data, sent when the agent's hash differed from jman-api's, goes
// through sitestate like any other observation.
func applyAgentWPData(siteID string, wp *models.AgentWPData, receivedAt time.Time) {
	collectedAt := receivedAt
	if t, err := time.Parse(time.RFC3339, wp.CollectedAt); err == nil && !t.After(receivedAt.Add(5*time.Minute)) {
		collectedAt = t
	}
	record := func(errMsg string) {
		if err := db.RecordSiteAgentWPCollection(siteID, collectedAt, errMsg); err != nil {
			verb.LogPrintf(verb.Normal, "%v", err)
		}
	}

	if wp.Error != "" {
		if len(wp.Error) > 1000 {
			wp.Error = wp.Error[:1000]
		}
		record(wp.Error)
		return
	}

	if wp.Plugins != nil || wp.Core != nil {
		switch {
		case wp.Plugins == nil || wp.Core == nil:
			record("the agent sent incomplete WordPress data")
			return
		case len(wp.Plugins) > maxAgentPlugins:
			record(fmt.Sprintf("the agent reported %d plugins, more than the %d accepted", len(wp.Plugins), maxAgentPlugins))
			return
		case wp.Users != nil && len(wp.Users.Users) > models.MaxSiteUsers:
			record(fmt.Sprintf("the agent reported %d users, more than the %d accepted", len(wp.Users.Users), models.MaxSiteUsers))
			return
		case models.WPDataHash(wp.Plugins, *wp.Core, wp.Users) != wp.Hash:
			record("the agent's WordPress data doesn't match its hash")
			return
		}
		if _, err := sitestate.ApplyPlugins(siteID, wp.Plugins, sitestate.SourceAgent, collectedAt); err != nil {
			verb.LogPrintf(verb.Normal, "Failed to store agent-reported plugins for site %s: %v", siteID, err)
			return
		}
		cache.UpdatePluginInfoFromPlugins(wp.Plugins)
		if _, err := sitestate.ApplyCore(siteID, *wp.Core, sitestate.SourceAgent, collectedAt); err != nil {
			verb.LogPrintf(verb.Normal, "Failed to store agent-reported core version for site %s: %v", siteID, err)
			return
		}
		// An agent that sent no users (an older one, or one that couldn't
		// list them) leaves none stored, so the stored hash matches its own.
		if wp.Users != nil {
			if _, err := sitestate.ApplyUsers(siteID, *wp.Users, sitestate.SourceAgent, collectedAt); err != nil {
				verb.LogPrintf(verb.Normal, "Failed to store agent-reported users for site %s: %v", siteID, err)
				return
			}
		} else if err := db.DeleteSiteUsers(siteID); err != nil {
			verb.LogPrintf(verb.Normal, "Failed to clear users for site %s: %v", siteID, err)
		}
	}
	record("")
}

// validAutoUpdateCore holds the core auto-update settings an agent may
// report; anything else is stored as unknown.
var validAutoUpdateCore = map[string]bool{"true": true, "false": true, "minor": true, "disabled": true, "default": true}

// AgentReportHandler ingests a batched report of freshly collected per-site
// data from a jman-agent instance and persists it.
func AgentReportHandler(w http.ResponseWriter, r *http.Request) {
	claims := GetAgentClaims(r.Context())
	if claims == nil {
		WriteError(w, http.StatusUnauthorized, "Agent authentication required")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxAgentReportBodyBytes)

	var report models.AgentReport
	if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	if report.AgentVersion != "" {
		if err := db.SetAgentTokenVersion(claims.TokenID, report.AgentVersion); err != nil {
			verb.LogPrintf(verb.Normal, "Failed to record agent version for token %d: %v", claims.TokenID, err)
		}
	}

	// Only accept data for sites that actually belong to the reporting
	// server, so a compromised or misconfigured token can't overwrite data
	// for sites on other servers.
	serverSites, err := cache.GetSitesForServer(claims.ServerID)
	if err != nil {
		verb.LogPrintf(verb.Normal, "Failed to validate sites for server %s: %v", claims.ServerID, err)
		WriteError(w, http.StatusInternalServerError, "Failed to validate sites")
		return
	}
	allowedSiteIDs := make(map[string]bool, len(serverSites))
	sitesByID := make(map[string]models.ManagedSite, len(serverSites))
	for _, site := range serverSites {
		allowedSiteIDs[site.ID] = true
		sitesByID[site.ID] = site
	}
	// Loaded when a site reports its WP_ENVIRONMENT_TYPE.
	var environments map[string]string

	measuredAt := time.Now().UTC()
	if report.CollectedAt != "" {
		if t, err := time.Parse(time.RFC3339, report.CollectedAt); err == nil {
			measuredAt = t
		} else {
			verb.LogPrintf(verb.Normal, "Agent report from server %s has invalid collected_at %q; using receive time", claims.ServerID, report.CollectedAt)
		}
	}

	type siteDay struct {
		siteID string
		day    string
	}
	dailyRollupsNeeded := map[siteDay]bool{}

	accepted := 0
	for _, siteReport := range report.Sites {
		if !allowedSiteIDs[siteReport.SiteID] {
			verb.LogPrintf(verb.Normal, "Rejected agent report for site %s: does not belong to server %s", siteReport.SiteID, claims.ServerID)
			continue
		}

		if siteReport.DiskUsageBytes != nil {
			if err := db.RecordSiteDiskUsage(siteReport.SiteID, *siteReport.DiskUsageBytes, measuredAt); err != nil {
				verb.LogPrintf(verb.Normal, "Failed to record disk usage for site %s: %v", siteReport.SiteID, err)
			}
		}

		if siteReport.IsMultisite != nil || siteReport.DisallowFileMods != nil {
			isMultisite := siteReport.IsMultisite != nil && *siteReport.IsMultisite
			disallowFileMods := siteReport.DisallowFileMods != nil && *siteReport.DisallowFileMods
			autoUpdateCore := siteReport.AutoUpdateCore
			if autoUpdateCore != nil && !validAutoUpdateCore[*autoUpdateCore] {
				autoUpdateCore = nil
			}
			if err := db.SetSiteWpFlags(siteReport.SiteID, isMultisite, disallowFileMods, autoUpdateCore); err != nil {
				verb.LogPrintf(verb.Normal, "Failed to set wp flags for site %s: %v", siteReport.SiteID, err)
			} else if siteReport.WPEnvironmentType != nil {
				if environments == nil {
					if environments, err = db.GetAllSiteEnvironments(); err != nil {
						verb.LogPrintf(verb.Normal, "Failed to load site environments: %v", err)
						environments = map[string]string{}
					}
				}
				applyAgentWPEnvironment(sitesByID[siteReport.SiteID], environments, siteReport)
			}
		}

		if siteReport.LastProbeSeenAt != nil {
			applyAgentProbeSeen(siteReport.SiteID, *siteReport.LastProbeSeenAt, measuredAt)
		}

		if siteReport.WPData != nil {
			applyAgentWPData(siteReport.SiteID, siteReport.WPData, measuredAt)
		}

		if siteReport.Scan != nil {
			applyAgentScan(siteReport.SiteID, siteReport.Scan, measuredAt)
		}

		// Pre-aggregated backlog beyond jman-agent's hourly retention window
		// (see models.TrafficDailyEntry) is stored directly, and deliberately
		// NOT added to dailyRollupsNeeded, since there's no corresponding
		// hourly data to recompute from (that would just overwrite it with
		// an empty rollup). Both are stored in one transaction per site.
		siteID := siteReport.SiteID
		storedHours, err := db.RecordSiteTraffic(siteID, siteReport.TrafficHourly, siteReport.TrafficDaily, func(err error) {
			verb.LogPrintf(verb.Normal, "Failed to record traffic for site %s: %v", siteID, err)
		})
		if err != nil {
			verb.LogPrintf(verb.Normal, "Failed to record traffic for site %s: %v", siteID, err)
		}
		for _, hourly := range storedHours {
			if hourTime, err := time.Parse(time.RFC3339, hourly.Hour); err == nil {
				dailyRollupsNeeded[siteDay{siteID: siteID, day: hourTime.Format("2006-01-02")}] = true
			}
		}

		accepted++
	}

	for sd := range dailyRollupsNeeded {
		if err := db.RecomputeSiteTrafficDaily(sd.siteID, sd.day); err != nil {
			verb.LogPrintf(verb.Normal, "Failed to recompute daily traffic rollup for site %s day %s: %v", sd.siteID, sd.day, err)
		}
	}

	WriteJSON(w, http.StatusOK, map[string]int{"accepted": accepted, "rejected": len(report.Sites) - accepted})
}

// ListAgentTokensHandler returns every agent token (admin only).
func ListAgentTokensHandler(w http.ResponseWriter, r *http.Request) {
	tokens, err := db.ListAgentTokens()
	if err != nil {
		verb.LogPrintf(verb.Normal, "ListAgentTokens error: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	WriteJSON(w, http.StatusOK, tokens)
}

type createAgentTokenRequest struct {
	ServerID    FlexID `json:"server_id"` // server UUID (legacy SpinupWP integer accepted)
	ServerName  string `json:"server_name"`
	Description string `json:"description"`
}

type createAgentTokenResponse struct {
	models.AgentToken
	Token string `json:"token"`
}

// CreateAgentTokenHandler mints a new per-server agent token (admin only).
// The plaintext token is returned exactly once — it cannot be retrieved again.
func CreateAgentTokenHandler(w http.ResponseWriter, r *http.Request) {
	var req createAgentTokenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.ServerID == "" {
		WriteError(w, http.StatusBadRequest, "server_id is required")
		return
	}
	serverID, err := resolveServerUUID(string(req.ServerID))
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	server, err := db.GetManagedServer(serverID)
	if err != nil {
		verb.LogPrintf(verb.Normal, "Failed to look up server %s: %v", serverID, err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	if server == nil {
		WriteError(w, http.StatusNotFound, "Server not found")
		return
	}
	if server.IsLogical {
		WriteError(w, http.StatusBadRequest, "jman-agent cannot run on a logical server")
		return
	}
	serverName := strings.TrimSpace(req.ServerName)
	if serverName == "" {
		serverName = server.Name
	}

	claims := GetAuthClaims(r.Context())
	createdBy := ""
	if claims != nil {
		createdBy = claims.Username
	}

	token, plaintext, err := db.CreateAgentToken(serverID, serverName, req.Description, createdBy)
	if err != nil {
		verb.LogPrintf(verb.Normal, "Failed to create agent token: %v", err)
		WriteError(w, http.StatusInternalServerError, "Failed to create agent token")
		return
	}
	token.CreatedAt = time.Now().UTC().Format(time.RFC3339)

	WriteJSON(w, http.StatusCreated, createAgentTokenResponse{AgentToken: token, Token: plaintext})
}

// RevokeAgentTokenHandler revokes an agent token by ID (admin only).
func RevokeAgentTokenHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid token ID")
		return
	}

	if err := db.RevokeAgentToken(id); err != nil {
		verb.LogPrintf(verb.Normal, "Failed to revoke agent token %d: %v", id, err)
		WriteError(w, http.StatusNotFound, "Agent token not found")
		return
	}

	WriteJSON(w, http.StatusOK, map[string]bool{"revoked": true})
}
