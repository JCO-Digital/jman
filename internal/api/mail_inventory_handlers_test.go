package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
)

func TestMailInventoryHandler(t *testing.T) {
	setupLiveTest(t)
	for _, s := range []models.ManagedSite{
		{ID: "55555555-5555-5555-5555-555555555555", Provider: "manual", Domain: "a-manual.example.org", IsWordpress: true, Status: "active"},
		{ID: "66666666-6666-6666-6666-666666666666", Provider: "manual", Domain: "static.example.org", Status: "active"},
	} {
		if err := db.SaveManagedSite(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SetSiteMail(liveTestSite, models.SiteMail{BlogCount: 1, Blogs: []models.SiteMailBlog{{
		Plugins: []string{"mailgun"}, Senders: []models.SiteMailSender{{Source: "wordpress", Address: "wordpress@example.org"}},
	}}}, time.Now()); err != nil {
		t.Fatal(err)
	}

	rec := liveRequest(t, MailInventoryHandler, "/api/mail-inventory", nil)
	var got []models.SiteMailEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var manual, live *models.SiteMailEntry
	for i := range got {
		switch got[i].Domain {
		case "a-manual.example.org":
			manual = &got[i]
		case "live.example.org":
			live = &got[i]
		case "static.example.org":
			t.Error("lists a site without WordPress")
		}
	}
	if manual == nil || manual.CanWPCLI || manual.Mail != nil {
		t.Errorf("manual = %+v", manual)
	}
	if live == nil || !live.CanWPCLI || len(live.MailPlugins) != 1 || len(live.SenderDomains) != 1 || live.SenderDomains[0] != "example.org" {
		t.Errorf("live = %+v", live)
	}
}

func TestReadMailInventoryHandler(t *testing.T) {
	setupLiveTest(t)
	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		ReadMailInventoryHandler(rec, httptest.NewRequest(http.MethodPost, "/api/mail-inventory", strings.NewReader(body)))
		return rec
	}
	for _, body := range []string{`{`, `{"sites": []}`} {
		if rec := post(body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", body, rec.Code)
		}
	}
	rec := post(`{"sites": ["` + liveTestSite + `"]}`)
	var resp struct {
		Jobs []models.UpdateJob `json:"jobs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); rec.Code != http.StatusAccepted || err != nil || len(resp.Jobs) != 1 ||
		resp.Jobs[0].Kind != models.UpdateJobKindMailInventory || resp.Jobs[0].Priority != models.UpdateJobPriorityHigh {
		t.Errorf("status %d: %s", rec.Code, rec.Body.String())
	}
}
