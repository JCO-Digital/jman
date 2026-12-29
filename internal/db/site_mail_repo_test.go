package db

import (
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/models"
)

func TestSiteMail(t *testing.T) {
	setupTestAPIDB(t)
	const read, failed = "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	mail := models.SiteMail{BlogCount: 1, Blogs: []models.SiteMailBlog{{URL: "https://a.fi"}}}

	if err := SetSiteMail(read, mail, at); err != nil {
		t.Fatal(err)
	}
	// A failed read keeps what the last good one found.
	for _, id := range []string{read, failed} {
		if err := SetSiteMailError(id, "timed out"); err != nil {
			t.Fatal(err)
		}
	}
	all, err := GetAllSiteMail()
	if err != nil {
		t.Fatal(err)
	}
	if r := all[read]; r.Mail == nil || r.Mail.Blogs[0].URL != "https://a.fi" || !r.ReadAt.Equal(at) || r.Error != "timed out" {
		t.Errorf("record = %+v", r)
	}
	if r := all[failed]; r.Mail != nil || r.ReadAt != nil || r.Error != "timed out" {
		t.Errorf("record = %+v", r)
	}

	if err := SetSiteMail(read, mail, at); err != nil {
		t.Fatal(err)
	}
	if all, _ = GetAllSiteMail(); all[read].Error != "" {
		t.Errorf("error wasn't cleared: %+v", all[read])
	}
}
