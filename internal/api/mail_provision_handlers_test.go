package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/models"
)

func TestMailProvisionHandler(t *testing.T) {
	setupLiveTest(t)
	old := config.Cfg
	t.Cleanup(func() { config.Cfg = old })
	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		MailProvisionHandler(rec, httptest.NewRequest(http.MethodPost, "/api/mail-provision", strings.NewReader(strings.ReplaceAll(body, "SITE", liveTestSite))))
		return rec
	}
	config.Cfg.ViestiRouterURL = ""
	if rec := post(`{"sites":["SITE"],"action":"check"}`); rec.Code != http.StatusConflict {
		t.Errorf("without a router: status %d", rec.Code)
	}
	config.Cfg.ViestiRouterURL, config.Cfg.ViestiRouterToken, config.Cfg.ViestiTestAddress = "https://router.test", "t", ""
	for _, body := range []string{
		`{`, `{"sites":[],"action":"check"}`, `{"sites":["SITE"]}`, `{"sites":["SITE"],"action":"switch"}`,
		`{"sites":["SITE"],"action":"switch","test_to":"--url=x@a.fi"}`, `{"sites":["SITE"],"action":"switch","test_to":"Me <me@a.fi>"}`,
		`{"sites":["SITE","SITE"],"action":"check","from":"a@a.fi"}`,
	} {
		if rec := post(body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", body, rec.Code)
		}
	}
	config.Cfg.ViestiTestAddress = "default@a.fi"
	rec := post(`{"sites":["SITE"],"action":"switch"}`)
	var resp struct {
		Jobs []models.UpdateJob `json:"jobs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); rec.Code != http.StatusAccepted || err != nil || len(resp.Jobs) != 1 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	p, err := models.DecodePayload[models.MailProvisionPayload](resp.Jobs[0])
	if err != nil || p.Action != "switch" || p.TestTo != "default@a.fi" || p.Batch == "" {
		t.Errorf("payload = %+v, %v", p, err)
	}
}
