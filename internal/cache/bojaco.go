package cache

import (
	"fmt"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/fetch/bojaco"
	"github.com/JCO-Digital/jman/internal/verb"
)

// RefreshBojacoSites reads bojaco-edge's site list and syncs it into
// inventory.db (docs/bojaco-sites.md). Nothing is cached: inventory.db is
// the copy, and a failed fetch leaves it as it was.
func RefreshBojacoSites() (db.BojacoSyncResult, error) {
	list, err := bojaco.Fetch()
	if err != nil {
		return db.BojacoSyncResult{}, fmt.Errorf("error fetching the bojaco site list: %w", err)
	}
	result, err := db.SyncBojacoIntoInventory(list)
	if err != nil {
		return db.BojacoSyncResult{}, fmt.Errorf("error syncing the bojaco site list: %w", err)
	}
	verb.Printf(verb.Verbose, "Synced %d bojaco servers and %d sites (%d removed).\n", result.Servers, result.Sites, result.Removed)
	return result, nil
}
