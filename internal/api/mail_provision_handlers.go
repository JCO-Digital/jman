package api

import (
	"encoding/json"
	"net/http"
	"net/mail"
	"strings"

	"github.com/google/uuid"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/updatejobs"
	"github.com/JCO-Digital/jman/internal/verb"
	"github.com/JCO-Digital/jman/internal/viesti"
)

// MailProvisionHandler queues a job per site that moves its mail to the mail
// router ("switch"), goes back ("rollback"), or only reports what a switch
// would do ("check").
//
//	POST /api/mail-provision
//	{"sites": ["<uuid>", …], "action": "switch", "test_to": "me@example.com", "from": "shop@example.com"}
func MailProvisionHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sites  []string `json:"sites"`
		Action string   `json:"action"`
		TestTo string   `json:"test_to"`
		From   string   `json:"from"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	payload := models.MailProvisionPayload{Action: req.Action, Batch: uuid.NewString()}
	switch req.Action {
	case models.MailProvisionCheck, models.MailProvisionSwitch:
		if _, err := viesti.FromConfig(); err != nil {
			WriteError(w, http.StatusConflict, "Can't move mail: "+err.Error())
			return
		}
		if payload.From = strings.TrimSpace(req.From); payload.From != "" {
			if len(req.Sites) != 1 {
				WriteError(w, http.StatusBadRequest, "A sender address can only be given for one site")
				return
			}
			if !plainAddress(payload.From) {
				WriteError(w, http.StatusBadRequest, "Invalid sender address")
				return
			}
		}
	case models.MailProvisionRollback:
	default:
		WriteError(w, http.StatusBadRequest, "action must be check, switch or rollback")
		return
	}
	if req.Action == models.MailProvisionSwitch {
		if payload.TestTo = strings.TrimSpace(req.TestTo); payload.TestTo == "" {
			payload.TestTo = strings.TrimSpace(config.Cfg.ViestiTestAddress)
		}
		if !plainAddress(payload.TestTo) {
			WriteError(w, http.StatusBadRequest, "Give a valid address for the test mail (test_to)")
			return
		}
	}
	sites, err := bulkJobSites(req.Sites)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	jobs := make([]models.UpdateJob, len(sites))
	for i, siteID := range sites {
		jobs[i] = models.NewUpdateJob(models.UpdateJobKindMailProvision, siteID, payload)
		jobs[i].CreatedBy = getUsername(r)
		jobs[i].Priority = defaultJobPriority(len(sites))
	}
	n, err := updatejobs.EnqueueAll(jobs)
	if err != nil {
		verb.LogPrintf(verb.Normal, "MailProvisionHandler: %v", err)
		if n == 0 {
			WriteError(w, http.StatusInternalServerError, "Failed to queue the jobs")
			return
		}
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{"jobs": jobs[:n]})
}

// plainAddress reports whether s is a bare email address. It ends up as a
// WP-CLI argument, so it can't start with a dash.
func plainAddress(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && !strings.HasPrefix(s, "-")
}
