package db

import (
	"fmt"
	"strconv"

	"github.com/JCO-Digital/jman/internal/fetch/bojaco"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/utils"
	"github.com/JCO-Digital/jman/internal/verb"
)

// BojacoSyncResult says what a sync of bojaco-edge's site list did.
type BojacoSyncResult struct {
	Servers int `json:"servers"`
	Sites   int `json:"sites"`
	// Removed is how many sites it marked removed.
	Removed int `json:"removed"`
}

// BojacoSiteUUID is the UUID jman gives a site in bojaco-edge's site list:
// the one of the SpinupWP site it was moved from, so jman keeps that site
// (its history, organization, notes), else one of its own.
func BojacoSiteUUID(site bojaco.Site) string {
	if site.MovedFromSpinupWP != nil {
		if id, err := strconv.Atoi(*site.MovedFromSpinupWP); err == nil {
			return utils.SpinupWPSiteUUID(id)
		}
	}
	return utils.BojacoSiteUUID(site.ID)
}

// SyncBojacoIntoInventory imports or updates the app servers and sites in
// bojaco-edge's site list (docs/bojaco-sites.md) into inventory.db, and
// marks the bojaco sites it no longer lists as removed. One transaction,
// like the SpinupWP sync. A site moved from SpinupWP takes over that
// site's row, which the SpinupWP sync then leaves alone.
func SyncBojacoIntoInventory(list *bojaco.List) (BojacoSyncResult, error) {
	dbConn := GetInventoryDB()
	if dbConn == nil {
		return BojacoSyncResult{}, fmt.Errorf("database not initialized")
	}
	known, err := ListManagedSites(models.ProviderBojaco)
	if err != nil {
		return BojacoSyncResult{}, fmt.Errorf("failed to list bojaco sites: %w", err)
	}
	tx, err := dbConn.Begin()
	if err != nil {
		return BojacoSyncResult{}, fmt.Errorf("failed to begin the bojaco sync: %w", err)
	}
	result, err := syncBojaco(tx, list, known)
	if err != nil {
		_ = tx.Rollback()
		return BojacoSyncResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return BojacoSyncResult{}, fmt.Errorf("failed to commit the bojaco sync: %w", err)
	}

	// Like new SpinupWP sites: a dev or staging domain classifies the site.
	domains := make(map[string]string, len(list.Sites))
	for _, site := range list.Sites {
		domains[BojacoSiteUUID(site)] = site.Domain
	}
	if n, err := autoClassifyDomains(domains); err != nil {
		verb.PrintErrorf(verb.Normal, "Warning: failed to auto-classify bojaco site environments: %v\n", err)
	} else if n > 0 {
		verb.Printf(verb.Verbose, "Auto-classified environment for %d bojaco sites.\n", n)
	}
	return result, nil
}

func syncBojaco(ex execer, list *bojaco.List, known []models.ManagedSite) (BojacoSyncResult, error) {
	var result BojacoSyncResult

	servers := make(map[string]bojaco.Server, len(list.Servers))
	for _, srv := range list.Servers {
		servers[srv.Key] = srv
		managed := models.ManagedServer{
			ID:               utils.BojacoServerUUID(srv.Key),
			Provider:         models.ProviderBojaco,
			ProviderServerID: srv.Key,
			Name:             srv.Name,
			IPAddress:        srv.IPv4,
			SSHPort:          sshPortOr22(srv.SSHPort),
		}
		if err := saveManagedServer(ex, managed); err != nil {
			return result, fmt.Errorf("failed to sync server %s: %w", srv.Name, err)
		}
		result.Servers++
	}

	listed := make(map[string]bool, len(list.Sites))
	for _, site := range list.Sites {
		id := BojacoSiteUUID(site)
		listed[id] = true
		serverID := utils.BojacoServerUUID(site.Server)
		env := models.InferEnvironmentFromDomain(site.Domain)
		if env == "" {
			env = models.SiteEnvironmentProduction
		}
		sitePath := site.SitePath
		if sitePath == "" {
			sitePath = "files"
		}
		managed := models.ManagedSite{
			ID:             id,
			ServerID:       &serverID,
			Provider:       models.ProviderBojaco,
			ProviderSiteID: site.ID,
			Domain:         site.Domain,
			// Only the fallback: an environment set in jman (or by the
			// auto-classifier) is kept apart, in site_environment.
			Environment:    env,
			IsWordpress:    site.IsWordpress,
			PHPVersion:     site.PHPVersion,
			ConnectionType: "ssh",
			SSHHost:        site.SSHHost,
			SSHPort:        sshPortOr22(site.SSHPort),
			SSHUser:        site.SSHUser,
			SitePath:       sitePath,
			CanWPCLI:       site.IsWordpress,
			Status:         "active",
		}
		if err := saveManagedSite(ex, managed); err != nil {
			return result, fmt.Errorf("failed to sync site %s: %w", site.Domain, err)
		}
		result.Sites++
	}

	// An empty list more likely means a broken publish than no sites at
	// all: it removes nothing.
	if len(list.Sites) == 0 {
		return result, nil
	}
	for _, ms := range known {
		if listed[ms.ID] || ms.Status == SiteStatusRemoved {
			continue
		}
		if _, err := ex.Exec(`UPDATE sites SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, SiteStatusRemoved, ms.ID); err != nil {
			return result, fmt.Errorf("failed to mark site %s removed: %w", ms.Domain, err)
		}
		result.Removed++
		verb.LogPrintf(verb.Normal, "bojaco-edge no longer lists %s; marked it removed", ms.Domain)
	}
	return result, nil
}

func sshPortOr22(port int) int {
	if port <= 0 {
		return 22
	}
	return port
}
