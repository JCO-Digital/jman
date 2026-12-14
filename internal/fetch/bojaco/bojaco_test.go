package bojaco

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JCO-Digital/jman/internal/config"
)

const validList = `{
  "version": 1,
  "servers": [{"key": "app-01", "name": "edge-app-01", "ipv4": "192.0.2.10", "private_ip": "10.20.2.10", "ssh_port": 22}],
  "sites": [{
    "id": "wppilot", "server": "app-01", "domain": "wp-pilot.dev.example.com", "additional_domains": [],
    "php_version": "8.4", "is_wordpress": true, "maintenance": false,
    "ssh_host": "192.0.2.10", "ssh_port": 22, "ssh_user": "wppilot",
    "home": "/sites/wp-pilot.dev.example.com", "site_path": "files", "moved_from_spinupwp": null
  }]
}`

func TestParse(t *testing.T) {
	list, err := Parse([]byte(validList))
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Servers) != 1 || len(list.Sites) != 1 || list.Sites[0].SSHUser != "wppilot" || list.Sites[0].MovedFromSpinupWP != nil {
		t.Errorf("unexpected list: %+v", list)
	}

	bad := map[string]string{
		"other version":      strings.Replace(validList, `"version": 1`, `"version": 2`, 1),
		"unknown server":     strings.Replace(validList, `"server": "app-01"`, `"server": "app-02"`, 1),
		"no ssh user":        strings.Replace(validList, `"ssh_user": "wppilot"`, `"ssh_user": ""`, 1),
		"bad spinupwp id":    strings.Replace(validList, `"moved_from_spinupwp": null`, `"moved_from_spinupwp": "12a"`, 1),
		"not json":           "<html>",
		"site without id":    strings.Replace(validList, `"id": "wppilot"`, `"id": ""`, 1),
		"server without key": strings.Replace(validList, `"key": "app-01"`, `"key": ""`, 1),
	}
	for name, body := range bad {
		if _, err := Parse([]byte(body)); err == nil {
			t.Errorf("%s: parsed without an error", name)
		}
	}

	twice := strings.Replace(validList, `"sites": [{`, `"sites": [{"id": "wppilot", "server": "app-01", "domain": "x.example", "ssh_host": "h", "ssh_user": "u"}, {`, 1)
	if _, err := Parse([]byte(twice)); err == nil {
		t.Error("a site listed twice parsed without an error")
	}
}

func TestFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(validList))
	}))
	defer srv.Close()

	old := config.Cfg
	t.Cleanup(func() { config.Cfg = old })

	config.Cfg.BojacoSitesURL = srv.URL
	config.Cfg.BojacoSitesToken = "secret"
	if !Configured() {
		t.Fatal("not configured")
	}
	list, err := Fetch()
	if err != nil || len(list.Sites) != 1 {
		t.Fatalf("Fetch: %+v, %v", list, err)
	}

	config.Cfg.BojacoSitesToken = "wrong"
	if _, err := Fetch(); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("wrong token: %v", err)
	}

	config.Cfg.BojacoSitesURL = ""
	if Configured() {
		t.Error("configured without a URL")
	}
}
