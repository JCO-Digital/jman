package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
)

// postAlerts posts an Alertmanager notification through a mux, as the
// public route does.
func postAlerts(t *testing.T, limiter *LoginRateLimiter, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/alerts/alertmanager", AlertmanagerHandler(limiter))
	req := httptest.NewRequest("POST", "/api/alerts/alertmanager", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

// amAlert is one alert of a notification, as Alertmanager sends it.
func amAlert(status, fingerprint string, labels, annotations map[string]string) map[string]any {
	return map[string]any{
		"status":       status,
		"labels":       labels,
		"annotations":  annotations,
		"startsAt":     "2026-12-16T08:00:00Z",
		"endsAt":       "0001-01-01T00:00:00Z",
		"generatorURL": "http://monitor:9090/graph",
		"fingerprint":  fingerprint,
	}
}

func amNotification(alerts ...map[string]any) string {
	b, _ := json.Marshal(map[string]any{
		"version":  "4",
		"groupKey": "{}:{alertname=\"x\"}",
		"status":   "firing",
		"receiver": "jman",
		"alerts":   alerts,
	})
	return string(b)
}

func alertIncidents(t *testing.T, filter string) []models.Incident {
	t.Helper()
	incs, _, err := db.GetIncidents(filter, models.IncidentTypeAlert, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	return incs
}

func decodeAMResponse(t *testing.T, w *httptest.ResponseRecorder) AlertmanagerResponse {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var got AlertmanagerResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAlertmanagerAuth(t *testing.T) {
	setupIncidentTest(t)
	limiter := NewLoginRateLimiter(false)
	body := amNotification()

	if w := postAlerts(t, limiter, "", body); w.Code != http.StatusUnauthorized {
		t.Errorf("no token: %d, want 401", w.Code)
	}
	if w := postAlerts(t, limiter, db.CheckInTokenPrefix+"nope", body); w.Code != http.StatusUnauthorized {
		t.Errorf("unknown token: %d, want 401", w.Code)
	}
	check := createHeartbeatViaAPI(t)
	if w := postAlerts(t, limiter, check.Token, `{"version":"3","alerts":[]}`); w.Code != http.StatusBadRequest {
		t.Errorf("version 3: %d, want 400", w.Code)
	}
	if w := postAlerts(t, limiter, check.Token, `not json`); w.Code != http.StatusBadRequest {
		t.Errorf("bad json: %d, want 400", w.Code)
	}
	if got := decodeAMResponse(t, postAlerts(t, limiter, check.Token, body)); !got.OK {
		t.Errorf("empty notification: %+v", got)
	}
}

func TestAlertmanagerLifecycle(t *testing.T) {
	setupIncidentTest(t)
	limiter := NewLoginRateLimiter(false)
	check := createHeartbeatViaAPI(t)

	disk := func(status, summary string) map[string]any {
		return amAlert(status, "aaa111", map[string]string{
			"alertname": "DiskFilling", "instance": "edge-app-01", "job": "node", "severity": "critical",
		}, map[string]string{"summary": summary})
	}
	site := amAlert("firing", "bbb222", map[string]string{
		"alertname": "SiteSlow", "host": "www.example.fi",
	}, map[string]string{"summary": "www.example.fi: 95% of responses take up to 4.2 s."})
	watchdog := amAlert("firing", "ccc333", map[string]string{"alertname": "Watchdog", "severity": "none"}, nil)

	// Firing: one incident per alert; the heartbeat alert is ignored.
	got := decodeAMResponse(t, postAlerts(t, limiter, check.Token,
		amNotification(disk("firing", "edge-app-01: 12% free on /."), site, watchdog)))
	if got.Opened != 2 || got.Ignored != 1 {
		t.Fatalf("first notification: %+v", got)
	}
	active := alertIncidents(t, "active")
	if len(active) != 2 {
		t.Fatalf("active alert incidents: %d, want 2", len(active))
	}
	byName := map[string]models.Incident{}
	for _, inc := range active {
		byName[inc.AlertName] = inc
	}
	d := byName["DiskFilling"]
	if d.Domain != "edge-app-01" || d.Severity != "critical" || d.ErrorMessage != "edge-app-01: 12% free on /." ||
		d.Type != models.IncidentTypeAlert || d.CheckID != "" || d.Status != models.IncidentStatusOpen {
		t.Errorf("disk incident: %+v", d)
	}
	if s := byName["SiteSlow"]; s.Domain != "www.example.fi" || s.Severity != "warning" {
		t.Errorf("site incident: %+v", s)
	}
	// Alert incidents aren't uptime incidents.
	if uptime, _, _ := db.GetIncidents("active", models.IncidentTypeUptime, 50, 0); len(uptime) != 0 {
		t.Errorf("uptime incidents: %d, want 0", len(uptime))
	}
	if both, _, _ := db.GetIncidents("active", "uptime,alert", 50, 0); len(both) != 2 {
		t.Errorf("uptime,alert incidents: %d, want 2", len(both))
	}

	// Firing again (a repeat): same incident, latest message.
	got = decodeAMResponse(t, postAlerts(t, limiter, check.Token,
		amNotification(disk("firing", "edge-app-01: 9% free on /."))))
	if got.Updated != 1 || got.Opened != 0 {
		t.Fatalf("repeat: %+v", got)
	}
	if inc, _ := db.GetIncidentByID(d.ID); inc.ErrorMessage != "edge-app-01: 9% free on /." || inc.Status != models.IncidentStatusOpen {
		t.Errorf("after repeat: %+v", inc)
	}

	// Resolved: the incident resolves; a second resolve changes nothing.
	got = decodeAMResponse(t, postAlerts(t, limiter, check.Token, amNotification(disk("resolved", "x"))))
	if got.Resolved != 1 {
		t.Fatalf("resolve: %+v", got)
	}
	if inc, _ := db.GetIncidentByID(d.ID); inc.Status != models.IncidentStatusResolved || inc.ResolvedAt == nil {
		t.Errorf("after resolve: %+v", inc)
	}
	if got = decodeAMResponse(t, postAlerts(t, limiter, check.Token, amNotification(disk("resolved", "x")))); got.Ignored != 1 {
		t.Errorf("second resolve: %+v", got)
	}

	// Firing after it resolved: a new incident.
	if got = decodeAMResponse(t, postAlerts(t, limiter, check.Token, amNotification(disk("firing", "again")))); got.Opened != 1 {
		t.Errorf("firing again: %+v", got)
	}
	if n := len(alertIncidents(t, "active")); n != 2 {
		t.Errorf("active after refiring: %d, want 2", n)
	}
}

// A paused check mutes its source: firing alerts are ignored, resolved ones
// still close what opened before the pause.
func TestAlertmanagerPausedCheck(t *testing.T) {
	setupIncidentTest(t)
	limiter := NewLoginRateLimiter(false)
	check := createHeartbeatViaAPI(t)

	disk := func(status string) map[string]any {
		return amAlert(status, "aaa111", map[string]string{"alertname": "DiskFilling", "instance": "edge-app-01"}, nil)
	}
	cpu := amAlert("firing", "ddd444", map[string]string{"alertname": "HighCPU", "instance": "edge-app-01"}, nil)

	if got := decodeAMResponse(t, postAlerts(t, limiter, check.Token, amNotification(disk("firing")))); got.Opened != 1 || got.Paused {
		t.Fatalf("before the pause: %+v", got)
	}
	if err := db.SetMonitorCheckEnabled(check.ID, false, "test"); err != nil {
		t.Fatal(err)
	}

	got := decodeAMResponse(t, postAlerts(t, limiter, check.Token, amNotification(cpu, disk("firing"))))
	if got.Ignored != 2 || got.Opened != 0 || got.Updated != 0 || !got.Paused {
		t.Errorf("firing while paused: %+v", got)
	}
	got = decodeAMResponse(t, postAlerts(t, limiter, check.Token, amNotification(disk("resolved"))))
	if got.Resolved != 1 {
		t.Errorf("resolved while paused: %+v", got)
	}
	if n := len(alertIncidents(t, "active")); n != 0 {
		t.Errorf("active alert incidents: %d, want 0", n)
	}
}

// The same fingerprint from another Alertmanager (another heartbeat check's
// token) is another alert.
func TestAlertmanagerAlertsPerSource(t *testing.T) {
	setupIncidentTest(t)
	limiter := NewLoginRateLimiter(false)
	a := createHeartbeatViaAPI(t)
	b := createHeartbeatViaAPI(t)
	alert := amAlert("firing", "same", map[string]string{"alertname": "HighCPU", "instance": "x"}, nil)
	for _, token := range []string{a.Token, b.Token} {
		if got := decodeAMResponse(t, postAlerts(t, limiter, token, amNotification(alert))); got.Opened != 1 {
			t.Errorf("%+v", got)
		}
	}
	incs := alertIncidents(t, "active")
	if len(incs) != 2 {
		t.Fatalf("incidents: %d, want 2", len(incs))
	}
	// Without a summary, the message is the alert's name.
	if incs[0].ErrorMessage != "HighCPU" {
		t.Errorf("message: %q", incs[0].ErrorMessage)
	}
}

// A person can acknowledge and close an alert incident; once closed, the
// alert's next firing notification opens a new one.
func TestAlertIncidentAckAndClose(t *testing.T) {
	setupIncidentTest(t)
	limiter := NewLoginRateLimiter(false)
	check := createHeartbeatViaAPI(t)
	alert := amAlert("firing", "f1", map[string]string{"alertname": "LowMemory", "instance": "edge-proxy-01"}, nil)
	decodeAMResponse(t, postAlerts(t, limiter, check.Token, amNotification(alert)))
	inc := alertIncidents(t, "active")[0]

	call := func(h http.HandlerFunc, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, nil)
		req.SetPathValue("id", fmt.Sprint(inc.ID))
		w := httptest.NewRecorder()
		h(w, req)
		return w
	}
	if w := call(AcknowledgeIncidentHandler, "/ack"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"acknowledged"`) {
		t.Fatalf("ack: %d %s", w.Code, w.Body.String())
	}
	// Still firing while acknowledged: the same incident.
	if got := decodeAMResponse(t, postAlerts(t, limiter, check.Token, amNotification(alert))); got.Updated != 1 {
		t.Errorf("firing while acknowledged: %+v", got)
	}
	if w := call(PauseIncidentCheckHandler, "/pause"); w.Code != http.StatusConflict {
		t.Errorf("pause: %d, want 409 (no monitor check)", w.Code)
	}
	if w := call(CloseIncidentHandler, "/close"); w.Code != http.StatusOK {
		t.Fatalf("close: %d %s", w.Code, w.Body.String())
	}
	if got := decodeAMResponse(t, postAlerts(t, limiter, check.Token, amNotification(alert))); got.Opened != 1 {
		t.Errorf("firing after close: %+v", got)
	}
}

func TestListIncidentsTypes(t *testing.T) {
	setupIncidentTest(t)
	for _, q := range []string{"type=alert", "type=uptime,alert", "type=all"} {
		req := httptest.NewRequest("GET", "/api/incidents?"+q, nil)
		w := httptest.NewRecorder()
		ListIncidentsHandler(w, req)
		if w.Code != http.StatusOK {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
	for _, q := range []string{"type=alerts", "type=uptime,", "type=uptime,bogus"} {
		req := httptest.NewRequest("GET", "/api/incidents?"+q, nil)
		w := httptest.NewRecorder()
		ListIncidentsHandler(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", q, w.Code)
		}
	}
}
