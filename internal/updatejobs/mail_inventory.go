package updatejobs

import (
	"log"
	"time"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/wpcli"
)

// A mail_inventory job reads how a site sends mail, to prepare its move to
// the mail router. Unlike other jobs it changes nothing on the site, so it
// writes no update ledger entry.

const interruptedMailInventoryReason = "jman-api restarted while the mail setup was being read; read it again"

// mailInventoryName is the result name of mail_inventory jobs.
const mailInventoryName = "Mail setup"

// readMailSetup is a seam for tests.
var readMailSetup = wpcli.ReadMailSetup

// runMailInventory reads and stores the site's mail setup.
func runMailInventory(job models.UpdateJob, site models.CliSite) {
	mail, err := readMailSetup(site)
	if err == nil {
		err = db.SetSiteMail(site.ID, mail, time.Now())
	}
	if err != nil {
		log.Printf("Mail inventory job %d on %s: %v", job.ID, site.Name, err)
		failMailInventory(job, models.UpdateJobDone, err.Error())
		return
	}
	finishMailInventory(job, models.UpdateJobDone, models.UpdateResult{Name: mailInventoryName, Status: models.UpdateDone}, "")
}

// failMailInventory finishes a mail_inventory job that couldn't read the
// site. What an earlier job read is kept.
func failMailInventory(job models.UpdateJob, status, msg string) {
	if err := db.SetSiteMailError(job.SiteID, msg); err != nil {
		log.Printf("Mail inventory job %d: %v", job.ID, err)
	}
	finishMailInventory(job, status, models.UpdateResult{Name: mailInventoryName, Status: models.UpdateFailed, Error: msg}, msg)
}

func finishMailInventory(job models.UpdateJob, status string, r models.UpdateResult, errMsg string) {
	if err := db.FinishUpdateJob(job.ID, status, []models.UpdateResult{r}, nil, errMsg); err != nil {
		log.Printf("Mail inventory job %d: failed to record result: %v", job.ID, err)
	}
}
