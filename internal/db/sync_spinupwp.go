package db

import (
	"fmt"
	"strconv"

	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/utils"
	"github.com/JCO-Digital/jman/internal/verb"
)

// SyncSpinupWPIntoInventory imports or updates SpinupWP servers and sites
// into the authoritative managed servers and sites tables in inventory.db,
// and marks the SpinupWP sites it no longer lists as removed. It runs on
// every refresh, so it's one transaction: one commit for every server and
// site, and no half-applied sync if a row fails.
func SyncSpinupWPIntoInventory(servers []models.Server, sites []models.Site) error {
	dbConn := GetInventoryDB()
	if dbConn == nil {
		return fmt.Errorf("database not initialized")
	}
	// Read before the transaction takes the write lock.
	known, err := ListManagedSites("spinupwp")
	if err != nil {
		return fmt.Errorf("failed to list SpinupWP sites: %w", err)
	}
	takenOver, err := takenOverSpinupWPSites()
	if err != nil {
		return err
	}
	tx, err := dbConn.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin the SpinupWP sync: %w", err)
	}
	if err := syncSpinupWP(tx, servers, sites, known, takenOver); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit the SpinupWP sync: %w", err)
	}
	return nil
}

// takenOverSpinupWPSites returns the UUIDs of SpinupWP sites whose row
// another provider has taken over: sites moved from SpinupWP to our own
// app servers keep their SpinupWP UUID (BojacoSiteUUID). SpinupWP may list
// them until the old site is deleted there.
func takenOverSpinupWPSites() (map[string]bool, error) {
	moved, err := ListManagedSites(models.ProviderBojaco)
	if err != nil {
		return nil, fmt.Errorf("failed to list bojaco sites: %w", err)
	}
	ids := make(map[string]bool, len(moved))
	for _, ms := range moved {
		ids[ms.ID] = true
	}
	return ids, nil
}

// syncSpinupWP writes SpinupWP's servers and sites, except the sites in
// takenOver (see takenOverSpinupWPSites).
func syncSpinupWP(ex execer, servers []models.Server, sites []models.Site, known []models.ManagedSite, takenOver map[string]bool) error {

	serverMap := make(map[int]models.Server, len(servers))
	for _, srv := range servers {
		serverMap[srv.ID] = srv
		managedServer := models.ManagedServer{
			ID:               utils.SpinupWPServerUUID(srv.ID),
			Provider:         "spinupwp",
			ProviderServerID: strconv.Itoa(srv.ID),
			Name:             srv.Name,
			IsLogical:        false,
			IPAddress:        srv.IPAddress,
			SSHPort:          srv.SSHPort,
		}
		if managedServer.SSHPort == 0 {
			managedServer.SSHPort = 22
		}
		if err := saveManagedServer(ex, managedServer); err != nil {
			return fmt.Errorf("failed to sync server %s: %w", srv.Name, err)
		}
	}

	for _, site := range sites {
		if takenOver[utils.SpinupWPSiteUUID(site.ID)] {
			continue
		}
		serverUUID := utils.SpinupWPServerUUID(site.ServerID)
		sshHost := ""
		sshPort := 22
		if srv, ok := serverMap[site.ServerID]; ok {
			sshHost = srv.Name
			if srv.SSHPort > 0 {
				sshPort = srv.SSHPort
			}
		}

		managedSite := models.ManagedSite{
			ID:             utils.SpinupWPSiteUUID(site.ID),
			ServerID:       &serverUUID,
			Provider:       "spinupwp",
			ProviderSiteID: strconv.Itoa(site.ID),
			Domain:         site.Domain,
			Environment:    site.Environment,
			IsWordpress:    site.IsWordpress,
			PHPVersion:     site.PHPVersion,
			ConnectionType: "agent",
			SSHHost:        sshHost,
			SSHPort:        sshPort,
			SSHUser:        site.SiteUser,
			SitePath:       "files",
			CanWPCLI:       true,
			HasAgent:       true,
			Status:         site.Status,
		}
		if err := saveManagedSite(ex, managedSite); err != nil {
			return fmt.Errorf("failed to sync site %s: %w", site.Domain, err)
		}
	}

	return markRemovedSpinupWPSites(ex, sites, known)
}

// SiteStatusRemoved marks a synced site that its source (SpinupWP, or
// bojaco-edge's site list) no longer lists. It stays in inventory.db, so what api.db links to it (organizations, notes,
// update history) keeps its site, but drops out of the site list, the
// agent manifest and monitoring.
const SiteStatusRemoved = "removed"

// markRemovedSpinupWPSites marks the SpinupWP sites in inventory.db that
// aren't in sites, SpinupWP's current list, as removed. An empty list is
// ignored: it more likely means a failed fetch than no sites at all.
// known are the SpinupWP sites inventory.db held before the sync.
func markRemovedSpinupWPSites(dbConn execer, sites []models.Site, known []models.ManagedSite) error {
	if len(sites) == 0 {
		return nil
	}
	listed := make(map[string]bool, len(sites))
	for _, site := range sites {
		listed[utils.SpinupWPSiteUUID(site.ID)] = true
	}

	for _, ms := range known {
		if listed[ms.ID] || ms.Status == SiteStatusRemoved {
			continue
		}
		if _, err := dbConn.Exec(`UPDATE sites SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, SiteStatusRemoved, ms.ID); err != nil {
			return fmt.Errorf("failed to mark site %s removed: %w", ms.Domain, err)
		}
		verb.LogPrintf(verb.Normal, "SpinupWP no longer lists %s; marked it removed", ms.Domain)
	}
	return nil
}
