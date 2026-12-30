package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/fetch/bojaco"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/refresh"
	"github.com/JCO-Digital/jman/internal/utils"
	"github.com/JCO-Digital/jman/internal/verb"
	"github.com/JCO-Digital/jman/internal/wpcli"
)

// syncedReadOnlyMessage is returned when a client tries to modify an entity
// owned by a sync (SpinupWP, or bojaco-edge's site list), since the next
// sync would overwrite the change. Its arguments are the provider's name
// and the kind of entity.
const syncedReadOnlyMessage = "%s-managed %s is read-only; changes would be overwritten by sync"

// readOnlyMessage is syncedReadOnlyMessage for provider.
func readOnlyMessage(provider, kind string) string {
	name := map[string]string{models.ProviderSpinupWP: "SpinupWP", models.ProviderBojaco: "bojaco-edge"}[provider]
	if name == "" {
		name = provider
	}
	return fmt.Sprintf(syncedReadOnlyMessage, name, kind)
}

// CreateSiteRequest defines the JSON payload for creating an external/manual site.
type CreateSiteRequest struct {
	Domain         string                     `json:"domain"`
	ServerID       *string                    `json:"server_id"`
	Provider       string                     `json:"provider"`
	Environment    models.SiteEnvironmentType `json:"environment"`
	IsWordpress    *bool                      `json:"is_wordpress"`
	PHPVersion     string                     `json:"php_version"`
	ConnectionType string                     `json:"connection_type"`
	SSHHost        string                     `json:"ssh_host"`
	SSHPort        int                        `json:"ssh_port"`
	SSHUser        string                     `json:"ssh_user"`
	SitePath       string                     `json:"site_path"`
	CanWPCLI       *bool                      `json:"can_wp_cli"`
	HasAgent       *bool                      `json:"has_agent"`
	Status         string                     `json:"status"`
}

// maxBatchSites caps how many sites one POST /api/sites/batch may create.
const maxBatchSites = 500

// CreateSiteHandler creates a new external or manual site in inventory.db.
func CreateSiteHandler(w http.ResponseWriter, r *http.Request) {
	var req CreateSiteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	created, status, err := createSite(req)
	if err != nil {
		WriteError(w, status, err.Error())
		return
	}
	WriteJSON(w, http.StatusCreated, created)
}

// BatchCreateSitesRequest defines the JSON payload for creating several sites at once.
type BatchCreateSitesRequest struct {
	Sites []CreateSiteRequest `json:"sites"`
}

// BatchSiteError reports why one entry of a batch was not created.
type BatchSiteError struct {
	Index  int    `json:"index"`
	Domain string `json:"domain"`
	Error  string `json:"error"`
}

// BatchCreateSitesResponse lists the sites a batch created and the entries it skipped.
type BatchCreateSitesResponse struct {
	Created []models.ManagedSite `json:"created"`
	Errors  []BatchSiteError     `json:"errors"`
}

// BatchCreateSitesHandler creates several external or manual sites. Each entry
// is created independently: entries that fail (missing or duplicate domain,
// save error) are reported in errors and don't stop the rest.
//
//	POST /api/sites/batch
func BatchCreateSitesHandler(w http.ResponseWriter, r *http.Request) {
	var req BatchCreateSitesRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if len(req.Sites) == 0 {
		WriteError(w, http.StatusBadRequest, "No sites given")
		return
	}
	if len(req.Sites) > maxBatchSites {
		WriteError(w, http.StatusBadRequest, fmt.Sprintf("At most %d sites can be added at once", maxBatchSites))
		return
	}

	resp := BatchCreateSitesResponse{
		Created: []models.ManagedSite{},
		Errors:  []BatchSiteError{},
	}
	seen := make(map[string]bool, len(req.Sites))
	for i, siteReq := range req.Sites {
		domain := strings.TrimSpace(siteReq.Domain)
		key := strings.ToLower(domain)
		if domain != "" && seen[key] {
			resp.Errors = append(resp.Errors, BatchSiteError{
				Index:  i,
				Domain: domain,
				Error:  fmt.Sprintf("Domain %q appears more than once in the batch", domain),
			})
			continue
		}
		seen[key] = true

		created, _, err := createSite(siteReq)
		if err != nil {
			resp.Errors = append(resp.Errors, BatchSiteError{Index: i, Domain: domain, Error: err.Error()})
			continue
		}
		resp.Created = append(resp.Created, *created)
	}

	WriteJSON(w, http.StatusOK, resp)
}

// createSite validates req, fills in defaults and saves the new site. On
// failure it returns the HTTP status and a message suitable for the client.
func createSite(req CreateSiteRequest) (*models.ManagedSite, int, error) {
	req.Domain = strings.TrimSpace(req.Domain)
	if req.Domain == "" {
		return nil, http.StatusBadRequest, fmt.Errorf("Domain is required")
	}

	// Check if site with this domain already exists
	existing, err := db.GetManagedSiteByDomain(req.Domain)
	if err != nil {
		verb.LogPrintf(verb.Normal, "createSite lookup error: %v", err)
		return nil, http.StatusInternalServerError, fmt.Errorf("Internal server error")
	}
	if existing != nil {
		return nil, http.StatusConflict, fmt.Errorf("Site with domain %q already exists", req.Domain)
	}

	provider := strings.TrimSpace(req.Provider)
	if provider == "" {
		provider = "manual"
	}

	connType := strings.TrimSpace(req.ConnectionType)
	if connType == "" {
		connType = "ssh"
	}

	sshPort := req.SSHPort
	if sshPort <= 0 {
		sshPort = 22
	}

	sitePath := strings.TrimSpace(req.SitePath)
	if sitePath == "" {
		sitePath = "files"
	}

	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = "active"
	}

	env := req.Environment
	if env == "" {
		env = models.SiteEnvironmentProduction
	}

	isWordpress := true
	if req.IsWordpress != nil {
		isWordpress = *req.IsWordpress
	}

	canWPCLI := true
	if req.CanWPCLI != nil {
		canWPCLI = *req.CanWPCLI
	}

	hasAgent := false
	if req.HasAgent != nil {
		hasAgent = *req.HasAgent
	}

	serverID := req.ServerID
	if serverID != nil && strings.TrimSpace(*serverID) == "" {
		serverID = nil
	}

	site := models.ManagedSite{
		ID:             utils.NewV7UUID(),
		ServerID:       serverID,
		Provider:       provider,
		Domain:         req.Domain,
		Environment:    env,
		IsWordpress:    isWordpress,
		PHPVersion:     strings.TrimSpace(req.PHPVersion),
		ConnectionType: connType,
		SSHHost:        strings.TrimSpace(req.SSHHost),
		SSHPort:        sshPort,
		SSHUser:        strings.TrimSpace(req.SSHUser),
		SitePath:       sitePath,
		CanWPCLI:       canWPCLI,
		HasAgent:       hasAgent,
		Status:         status,
	}

	if err := db.SaveManagedSite(site); err != nil {
		verb.LogPrintf(verb.Normal, "createSite save error: %v", err)
		return nil, http.StatusInternalServerError, fmt.Errorf("Failed to save site")
	}

	// Fetch created site to return fully populated model
	created, err := db.GetManagedSite(site.ID)
	if err != nil || created == nil {
		return &site, 0, nil
	}
	return created, 0, nil
}

// GetSiteHandler returns a single site by UUID or legacy SpinupWP integer ID.
func GetSiteHandler(w http.ResponseWriter, r *http.Request) {
	rawID := r.PathValue("id")
	siteUUID, err := resolveSiteUUID(rawID)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	site, err := db.GetManagedSite(siteUUID)
	if err != nil {
		verb.LogPrintf(verb.Normal, "GetSiteHandler error: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	if site == nil {
		// Fallback check by provider_site_id if rawID was numeric
		if _, numErr := strconv.Atoi(rawID); numErr == nil {
			site, _ = db.GetManagedSiteByProviderID("spinupwp", rawID)
		}
		if site == nil {
			WriteError(w, http.StatusNotFound, "Site not found")
			return
		}
	}

	WriteJSON(w, http.StatusOK, site)
}

// UpdateSiteHandler updates an existing site's configuration.
func UpdateSiteHandler(w http.ResponseWriter, r *http.Request) {
	rawID := r.PathValue("id")
	siteUUID, err := resolveSiteUUID(rawID)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	site, err := db.GetManagedSite(siteUUID)
	if err != nil {
		verb.LogPrintf(verb.Normal, "UpdateSiteHandler lookup error: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	if site == nil {
		WriteError(w, http.StatusNotFound, "Site not found")
		return
	}
	if models.IsSyncedProvider(site.Provider) {
		WriteError(w, http.StatusConflict, readOnlyMessage(site.Provider, "site"))
		return
	}

	var req CreateSiteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	previousEnv := classifiedEnvironment(*site)

	if req.Domain != "" {
		site.Domain = strings.TrimSpace(req.Domain)
	}
	if req.ServerID != nil {
		// An empty server_id unassigns the site from its server.
		if strings.TrimSpace(*req.ServerID) == "" {
			site.ServerID = nil
		} else {
			site.ServerID = req.ServerID
		}
	}
	if req.Environment != "" {
		site.Environment = req.Environment
	}
	if req.IsWordpress != nil {
		site.IsWordpress = *req.IsWordpress
	}
	if req.PHPVersion != "" {
		site.PHPVersion = strings.TrimSpace(req.PHPVersion)
	}
	if req.ConnectionType != "" {
		site.ConnectionType = strings.TrimSpace(req.ConnectionType)
	}
	if req.SSHHost != "" {
		site.SSHHost = strings.TrimSpace(req.SSHHost)
	}
	if req.SSHPort > 0 {
		site.SSHPort = req.SSHPort
	}
	if req.SSHUser != "" {
		site.SSHUser = strings.TrimSpace(req.SSHUser)
	}
	if req.SitePath != "" {
		site.SitePath = strings.TrimSpace(req.SitePath)
	}
	if req.CanWPCLI != nil {
		site.CanWPCLI = *req.CanWPCLI
	}
	if req.HasAgent != nil {
		site.HasAgent = *req.HasAgent
	}
	if req.Status != "" {
		site.Status = strings.TrimSpace(req.Status)
	}

	if err := db.SaveManagedSite(*site); err != nil {
		verb.LogPrintf(verb.Normal, "UpdateSiteHandler save error: %v", err)
		WriteError(w, http.StatusInternalServerError, "Failed to update site")
		return
	}
	// The site_environment classification overrides the inventory default in
	// /api/sites, so keep it in step with an explicit edit here.
	if req.Environment != "" {
		if err := db.SetSiteEnvironment(site.ID, string(site.Environment), getUsername(r)); err != nil {
			verb.LogPrintf(verb.Normal, "UpdateSiteHandler environment error: %v", err)
		} else {
			syncWPEnvironmentNow(site.ID, previousEnv, getUsername(r))
		}
	}

	updated, err := db.GetManagedSite(site.ID)
	if err != nil || updated == nil {
		WriteJSON(w, http.StatusOK, site)
		return
	}

	WriteJSON(w, http.StatusOK, updated)
}

// DeleteSiteHandler deletes a site from inventory.db.
func DeleteSiteHandler(w http.ResponseWriter, r *http.Request) {
	rawID := r.PathValue("id")
	siteUUID, err := resolveSiteUUID(rawID)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	site, err := db.GetManagedSite(siteUUID)
	if err != nil {
		verb.LogPrintf(verb.Normal, "DeleteSiteHandler lookup error: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	if site == nil {
		WriteError(w, http.StatusNotFound, "Site not found")
		return
	}
	if models.IsSyncedProvider(site.Provider) {
		WriteError(w, http.StatusConflict, readOnlyMessage(site.Provider, "site"))
		return
	}

	if err := db.DeleteManagedSite(site.ID); err != nil {
		verb.LogPrintf(verb.Normal, "DeleteSiteHandler error: %v", err)
		WriteError(w, http.StatusInternalServerError, "Failed to delete site")
		return
	}
	// Its cached plugins and core would otherwise keep it in the
	// vulnerability reports until the next refresh.
	forgetDeletedSite(site.ID)

	WriteJSON(w, http.StatusOK, map[string]string{
		"message": fmt.Sprintf("Site %s deleted successfully", site.Domain),
	})
}

// TestSiteConnectionHandler tests remote SSH and WP-CLI execution for a site.
func TestSiteConnectionHandler(w http.ResponseWriter, r *http.Request) {
	rawID := r.PathValue("id")
	siteUUID, err := resolveSiteUUID(rawID)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	site, err := db.GetManagedSite(siteUUID)
	if err != nil || site == nil {
		WriteError(w, http.StatusNotFound, "Site not found")
		return
	}

	if !site.CanWPCLI {
		WriteError(w, http.StatusBadRequest, "WP-CLI is not enabled for this site")
		return
	}

	if site.SSHHost == "" {
		WriteError(w, http.StatusBadRequest, "SSH host is not configured for this site")
		return
	}

	sshSpec := fmt.Sprintf("%s@%s", site.SSHUser, site.SSHHost)
	if site.SSHPort > 0 && site.SSHPort != 22 {
		sshSpec = fmt.Sprintf("%s@%s:%d", site.SSHUser, site.SSHHost, site.SSHPort)
	}

	opts := wpcli.CliOptions{
		SSH:     sshSpec,
		Path:    site.SitePath,
		Timeout: 15 * time.Second,
		// It tests the connection, not the site.
		SkipSiteCode: true,
	}

	res, runErr := wpcli.RunWP(opts, "core", "version")
	if runErr != nil {
		WriteJSON(w, http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   runErr.Error(),
			"output":  strings.TrimSpace(res.Output),
			"stderr":  strings.TrimSpace(res.Error),
		})
		return
	}

	version := strings.TrimSpace(res.Output)
	WriteJSON(w, http.StatusOK, map[string]interface{}{
		"success":    true,
		"wp_version": version,
		"message":    fmt.Sprintf("Successfully connected to WordPress %s", version),
	})
}

// CreateServerRequest defines the JSON payload for creating a managed server.
type CreateServerRequest struct {
	Name      string `json:"name"`
	Provider  string `json:"provider"`
	IsLogical bool   `json:"is_logical"`
	IPAddress string `json:"ip_address"`
	SSHPort   int    `json:"ssh_port"`
}

// CreateServerHandler creates a physical or logical server in inventory.db.
func CreateServerHandler(w http.ResponseWriter, r *http.Request) {
	var req CreateServerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		WriteError(w, http.StatusBadRequest, "Server name is required")
		return
	}

	provider := strings.TrimSpace(req.Provider)
	if provider == "" {
		provider = "manual"
	}

	sshPort := req.SSHPort
	if sshPort <= 0 {
		sshPort = 22
	}

	server := models.ManagedServer{
		ID:        utils.NewV7UUID(),
		Name:      name,
		Provider:  provider,
		IsLogical: req.IsLogical,
		IPAddress: strings.TrimSpace(req.IPAddress),
		SSHPort:   sshPort,
	}

	if err := db.SaveManagedServer(server); err != nil {
		verb.LogPrintf(verb.Normal, "CreateServerHandler error: %v", err)
		WriteError(w, http.StatusInternalServerError, "Failed to save server")
		return
	}

	WriteJSON(w, http.StatusCreated, server)
}

// DeleteServerHandler deletes a server from inventory.db.
func DeleteServerHandler(w http.ResponseWriter, r *http.Request) {
	id, err := resolveServerUUID(r.PathValue("id"))
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	server, err := db.GetManagedServer(id)
	if err != nil {
		verb.LogPrintf(verb.Normal, "DeleteServerHandler error: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	if server == nil {
		WriteError(w, http.StatusNotFound, "Server not found")
		return
	}
	if models.IsSyncedProvider(server.Provider) {
		WriteError(w, http.StatusConflict, readOnlyMessage(server.Provider, "server"))
		return
	}

	siteCount, err := db.CountManagedSitesForServer(id)
	if err != nil {
		verb.LogPrintf(verb.Normal, "DeleteServerHandler count error: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	if siteCount > 0 {
		WriteError(w, http.StatusConflict, fmt.Sprintf("Server %s still has %d site(s) assigned", server.Name, siteCount))
		return
	}

	if err := db.DeleteManagedServer(id); err != nil {
		verb.LogPrintf(verb.Normal, "DeleteServerHandler delete error: %v", err)
		WriteError(w, http.StatusInternalServerError, "Failed to delete server")
		return
	}

	WriteJSON(w, http.StatusOK, map[string]string{
		"message": fmt.Sprintf("Server %s deleted successfully", server.Name),
	})
}

// SyncSpinupWPHandler manually triggers a sync of SpinupWP servers and sites.
// A sync already in progress (e.g. the scheduler's) is joined, not repeated.
func SyncSpinupWPHandler(w http.ResponseWriter, r *http.Request) {
	if config.Cfg.TokenSpinup == "" {
		WriteError(w, http.StatusBadRequest, "SpinupWP API token is not configured")
		return
	}

	result, err := refresh.RefreshServersAndSites()
	if err != nil {
		verb.LogPrintf(verb.Normal, "SyncSpinupWPHandler error: %v", err)
		WriteError(w, http.StatusInternalServerError, fmt.Sprintf("Sync failed: %v", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"servers": result.Servers,
		"sites":   result.Sites,
		"message": fmt.Sprintf("Successfully synced %d servers and %d sites from %s", result.Servers, result.Sites, syncSources()),
	})
}

// RefreshDataHandler refreshes servers and sites from SpinupWP for the CLI and
// returns when it has finished. A refresh already in progress is joined, and
// one that finished less than refresh.ManualRefreshMinInterval ago is
// reused (skipped: true) instead of fetching again.
//
//	POST /api/refresh
func RefreshDataHandler(w http.ResponseWriter, r *http.Request) {
	result, err := refresh.RequestRefresh()
	if err != nil {
		verb.LogPrintf(verb.Normal, "RefreshDataHandler error: %v", err)
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("Refresh failed: %v", err))
		return
	}
	WriteJSON(w, http.StatusOK, result)
}

// forgetDeletedSite drops a deleted site's cached plugins and core and
// resolves its open vulnerability exposures. The exposure sync would do
// the same on its next run (it resolves those of sites that no longer
// exist), and also lifts the site's mutes then. Failures are logged only:
// the site is deleted either way.
func forgetDeletedSite(siteID string) {
	if err := db.DeleteSitePlugins(siteID); err != nil {
		verb.LogPrintf(verb.Normal, "%v", err)
	}
	if err := db.DeleteSiteCore(siteID); err != nil {
		verb.LogPrintf(verb.Normal, "%v", err)
	}
	open, err := db.ListOpenVulnExposures()
	if err != nil {
		verb.LogPrintf(verb.Normal, "Failed to resolve the exposures of deleted site %s: %v", siteID, err)
		return
	}
	var ids []int64
	for _, e := range open {
		if e.SiteID == siteID {
			ids = append(ids, e.ID)
		}
	}
	if err := db.ResolveVulnExposures(ids, time.Now()); err != nil {
		verb.LogPrintf(verb.Normal, "Failed to resolve the exposures of deleted site %s: %v", siteID, err)
	}
}

// syncSources names where a servers/sites refresh reads from.
func syncSources() string {
	if bojaco.Configured() {
		return "SpinupWP and bojaco-edge"
	}
	return "SpinupWP"
}
