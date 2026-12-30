package api

import (
	"net/http"

	"github.com/JCO-Digital/jman/internal/updatejobs"
	"github.com/JCO-Digital/jman/internal/verb"
	"github.com/JCO-Digital/jman/internal/viesti"
)

// MailCheckHandler lists the sites whose mail doesn't go through the mail
// router as it should, from the router's current state and each site's
// latest read.
//
//	GET /api/mail-check
func MailCheckHandler(w http.ResponseWriter, r *http.Request) {
	if _, err := viesti.FromConfig(); err != nil {
		WriteError(w, http.StatusConflict, "Can't check mail: "+err.Error())
		return
	}
	problems, err := updatejobs.CheckMail()
	if err != nil {
		verb.LogPrintf(verb.Normal, "MailCheckHandler: %v", err)
		WriteError(w, http.StatusBadGateway, "Can't check mail: "+err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, problems)
}

// MailOverviewHandler returns how every live WordPress site sends mail, and
// the domains the mail router delivers for. It answers without the router
// too, and says why its part is missing.
//
//	GET /api/mail-overview[?site=<uuid>]
func MailOverviewHandler(w http.ResponseWriter, r *http.Request) {
	overview, err := updatejobs.MailOverview(r.URL.Query().Get("site"))
	if err != nil {
		verb.LogPrintf(verb.Normal, "MailOverviewHandler: %v", err)
		WriteError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	WriteJSON(w, http.StatusOK, overview)
}
