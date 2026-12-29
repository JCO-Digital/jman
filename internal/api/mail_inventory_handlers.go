package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/updatejobs"
	"github.com/JCO-Digital/jman/internal/verb"
)

// MailInventoryHandler lists every live WordPress site with how it sends
// mail, as far as it has been read.
//
//	GET /api/mail-inventory
func MailInventoryHandler(w http.ResponseWriter, r *http.Request) {
	entries, err := mailInventory()
	if err != nil {
		verb.LogPrintf(verb.Normal, "MailInventoryHandler: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	WriteJSON(w, http.StatusOK, entries)
}

func mailInventory() ([]models.SiteMailEntry, error) {
	sites, err := db.ListManagedSites()
	if err != nil {
		return nil, err
	}
	environments, err := db.GetAllSiteEnvironments()
	if err != nil {
		return nil, err
	}
	stored, err := db.GetAllSiteMail()
	if err != nil {
		return nil, err
	}
	moved, err := db.GetAllSiteMailRouters()
	if err != nil {
		return nil, err
	}

	entries := []models.SiteMailEntry{}
	for _, s := range sites {
		if !s.IsWordpress || (s.Status != "deployed" && s.Status != "active") {
			continue
		}
		e := models.SiteMailEntry{SiteMailRecord: stored[s.ID], Domain: s.Domain, ServerName: s.ServerName, Environment: s.Environment, CanWPCLI: s.CanWPCLI}
		e.SiteID = s.ID
		if m, ok := moved[s.ID]; ok {
			e.Router = &m
		}
		if env := environments[s.ID]; env != "" {
			e.Environment = models.SiteEnvironmentType(env)
		}
		if e.Mail != nil {
			e.MailPlugins = e.Mail.MailPlugins()
			e.TwoFactorPlugins = e.Mail.TwoFactorPlugins()
			e.SenderDomains = e.Mail.SenderDomains()
			e.Notes = e.Mail.Notes()
		}
		entries = append(entries, e)
	}
	slices.SortFunc(entries, func(a, b models.SiteMailEntry) int { return strings.Compare(a.Domain, b.Domain) })
	return entries, nil
}

// ReadMailInventoryHandler queues a job per site that reads how it sends
// mail. The jobs change nothing on the sites.
//
//	POST /api/mail-inventory
//	{"sites": ["<uuid>", …]}
func ReadMailInventoryHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sites []string `json:"sites"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	sites, err := bulkJobSites(req.Sites)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	jobs := make([]models.UpdateJob, len(sites))
	for i, siteID := range sites {
		jobs[i] = models.NewUpdateJob(models.UpdateJobKindMailInventory, siteID, struct{}{})
		jobs[i].CreatedBy = getUsername(r)
		jobs[i].Priority = models.UpdateJobPriorityHigh
		if len(sites) > 1 {
			// Nobody waits for a whole inventory, and updates matter more.
			jobs[i].Priority = models.UpdateJobPriorityLow
		}
	}
	n, err := updatejobs.EnqueueAll(jobs)
	if err != nil {
		verb.LogPrintf(verb.Normal, "ReadMailInventoryHandler: %v", err)
		if n == 0 {
			WriteError(w, http.StatusInternalServerError, "Failed to queue the reads")
			return
		}
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{"jobs": jobs[:n]})
}
