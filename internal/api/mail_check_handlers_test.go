package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JCO-Digital/jman/internal/config"
)

func TestMailCheckHandler(t *testing.T) {
	setupLiveTest(t)
	old := config.Cfg
	t.Cleanup(func() { config.Cfg = old })
	config.Cfg.ViestiRouterURL, config.Cfg.ViestiRouterToken = "", ""
	if rec := liveRequest(t, MailCheckHandler, "/api/mail-check", nil); rec.Code != http.StatusConflict {
		t.Errorf("not configured: status %d", rec.Code)
	}

	answer, status := `[]`, http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	config.Cfg.ViestiRouterURL, config.Cfg.ViestiRouterToken = srv.URL, "t"
	if rec := liveRequest(t, MailCheckHandler, "/api/mail-check", nil); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("no problems: status %d: %s", rec.Code, rec.Body.String())
	}
	answer = `[{"id":"gone","kind":"site","source":"jman","name":"Old site"}]`
	if rec := liveRequest(t, MailCheckHandler, "/api/mail-check", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"Old site"`) {
		t.Errorf("a problem: status %d: %s", rec.Code, rec.Body.String())
	}
	status = http.StatusInternalServerError
	if rec := liveRequest(t, MailCheckHandler, "/api/mail-check", nil); rec.Code != http.StatusBadGateway {
		t.Errorf("router error: status %d", rec.Code)
	}
}
