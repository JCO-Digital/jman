package updatejobs

import (
	"errors"
	"testing"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
)

func TestRunMailInventory(t *testing.T) {
	setupRunnerTest(t)
	old := readMailSetup
	t.Cleanup(func() { readMailSetup = old })
	var readErr error
	readMailSetup = func(models.CliSite) (models.SiteMail, error) {
		return models.SiteMail{BlogCount: 1, Blogs: []models.SiteMailBlog{{URL: "https://a.fi"}}}, readErr
	}

	job := createJob(t, models.NewUpdateJob(models.UpdateJobKindMailInventory, "", struct{}{}))
	run(job)
	assertResults(t, storedJob(t, job.ID).Results, []models.UpdateResult{{Name: mailInventoryName, Status: models.UpdateDone}})

	readErr = errors.New("wp-cli timed out")
	job = createJob(t, models.NewUpdateJob(models.UpdateJobKindMailInventory, "", struct{}{}))
	run(job)
	if s := storedJob(t, job.ID); s.Error != "wp-cli timed out" || s.Results[0].Status != models.UpdateFailed {
		t.Errorf("job = %+v", s)
	}

	all, err := db.GetAllSiteMail()
	if err != nil || all[testSite].Mail == nil || all[testSite].Error != "wp-cli timed out" {
		t.Errorf("stored = %+v, %v", all, err)
	}
	// Reading isn't a change to the site.
	if ledger, err := db.GetSiteUpdateLedger(testSite); err != nil || len(ledger) != 0 {
		t.Errorf("ledger = %+v, %v", ledger, err)
	}
}
