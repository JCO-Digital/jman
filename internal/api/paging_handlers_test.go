package api

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JCO-Digital/jman/internal/caller"
	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/paging"
)

func pagingUsers() *config.UsersConfig {
	u := config.NewUsersConfig("secret")
	u.Users = []config.UserEntry{
		{Username: "anna", DisplayName: "Anna", Level: config.LevelAdmin},
		{Username: "ben", DisplayName: "Ben", Level: config.LevelEdit},
	}
	return &u
}

func pagingReq(t *testing.T, user, method, path string, body any) *http.Request {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	return req.WithContext(contextWithClaims(context.Background(), &AuthClaims{Username: user, Level: config.LevelAdmin}))
}

func TestOnCallHandlers(t *testing.T) {
	setupIncidentTest(t)
	paging.UseCaller(&caller.Fake{})
	users := pagingUsers()

	// Rotation: unknown users are refused.
	w := httptest.NewRecorder()
	SetOnCallRotationHandler(users)(w, pagingReq(t, "anna", "PUT", "/api/oncall/rotation", map[string]any{
		"users": []string{"anna", "zed"}, "start": "2026-12-07", "handoff_time": "09:00",
		"timezone": "Europe/Helsinki", "shift_days": 7}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unknown user: %d", w.Code)
	}
	w = httptest.NewRecorder()
	SetOnCallRotationHandler(users)(w, pagingReq(t, "anna", "PUT", "/api/oncall/rotation", map[string]any{
		"users": []string{"anna", "ben"}, "start": "2026-12-07", "handoff_time": "09:00",
		"timezone": "Europe/Helsinki", "shift_days": 7}))
	if w.Code != http.StatusOK {
		t.Fatalf("rotation: %d %s", w.Code, w.Body)
	}

	// Phone numbers: international form only, and not through the
	// generic settings route.
	w = httptest.NewRecorder()
	SetMyPhoneHandler(w, pagingReq(t, "anna", "PUT", "/api/oncall/phone", map[string]string{"phone": "040 123 4567"}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("local number: %d", w.Code)
	}
	for _, u := range []string{"anna", "ben"} {
		w = httptest.NewRecorder()
		SetMyPhoneHandler(w, pagingReq(t, u, "PUT", "/api/oncall/phone", map[string]string{"phone": "+358 40 123 456" + map[string]string{"anna": "7", "ben": "8"}[u]}))
		if w.Code != http.StatusOK {
			t.Fatalf("phone: %d %s", w.Code, w.Body)
		}
	}
	req := pagingReq(t, "anna", "POST", "/api/settings/oncall_phone", "+358401111111")
	req.SetPathValue("key", paging.PhoneSetting)
	w = httptest.NewRecorder()
	SaveSettingHandler(w, req)
	if w.Code != http.StatusBadRequest || paging.Phone("anna") != "+358401234567" {
		t.Fatalf("generic settings route: %d, phone %s", w.Code, paging.Phone("anna"))
	}

	// An override puts ben on call now.
	now := time.Now().UTC()
	w = httptest.NewRecorder()
	CreateOnCallOverrideHandler(users)(w, pagingReq(t, "ben", "POST", "/api/oncall/overrides", map[string]any{
		"username": "ben", "starts_at": now.Add(-time.Hour), "ends_at": now.Add(time.Hour)}))
	if w.Code != http.StatusCreated {
		t.Fatalf("override: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	CreateOnCallOverrideHandler(users)(w, pagingReq(t, "ben", "POST", "/api/oncall/overrides", map[string]any{
		"username": "ben", "starts_at": now.Add(-2 * time.Hour), "ends_at": now.Add(-time.Hour)}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("past override: %d", w.Code)
	}

	w = httptest.NewRecorder()
	GetOnCallHandler(users)(w, pagingReq(t, "anna", "GET", "/api/oncall", nil))
	var got struct {
		Now struct {
			OnCall   string `json:"oncall"`
			Override bool   `json:"override"`
			Backup   string `json:"backup"`
		} `json:"now"`
		Users    []onCallUser   `json:"users"`
		Shifts   []paging.Shift `json:"shifts"`
		MyPhone  string         `json:"my_phone"`
		Provider string         `json:"provider"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Now.OnCall != "ben" || !got.Now.Override || got.Now.Backup != "anna" || got.MyPhone != "+358401234567" ||
		len(got.Users) != 2 || !got.Users[0].HasPhone || len(got.Shifts) < 6 || got.Provider != "fake" {
		t.Fatalf("on call: %s", w.Body)
	}

	// A simulated alert calls ben; pressing 1 on the fake call
	// acknowledges it.
	w = httptest.NewRecorder()
	SimulateAlertHandler(w, pagingReq(t, "anna", "POST", "/api/paging/simulate", map[string]string{
		"kind": "uptime", "subject": "example.fi"}))
	if w.Code != http.StatusCreated {
		t.Fatalf("simulate: %d %s", w.Code, w.Body)
	}
	var page models.Page
	_ = json.Unmarshal(w.Body.Bytes(), &page)
	if page.Summary != "Site example.fi is down" || len(page.Notifications) != 1 || page.Notifications[0].Username != "ben" {
		t.Fatalf("page: %s", w.Body)
	}
	n := page.Notifications[0]
	req = pagingReq(t, "anna", "POST", "/", map[string]string{"digit": "1"})
	req.SetPathValue("id", fmt.Sprint(n.ID))
	w = httptest.NewRecorder()
	FakeKeypressHandler(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Acknowledged") {
		t.Fatalf("keypress: %d %s", w.Code, w.Body)
	}
	req = pagingReq(t, "anna", "GET", "/", nil)
	req.SetPathValue("id", fmt.Sprint(page.ID))
	w = httptest.NewRecorder()
	GetPageHandler(w, req)
	_ = json.Unmarshal(w.Body.Bytes(), &page)
	if page.Status != models.PageStatusAcked || page.AckedBy != "ben" || page.Notifications[0].Status != models.PageNotificationAcked {
		t.Fatalf("after keypress: %s", w.Body)
	}

	// Acknowledging again conflicts; resolving works once.
	req = pagingReq(t, "anna", "POST", "/", nil)
	req.SetPathValue("id", fmt.Sprint(page.ID))
	w = httptest.NewRecorder()
	AckPageHandler(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("second ack: %d", w.Code)
	}
	w = httptest.NewRecorder()
	ResolvePageHandler(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("resolve: %d %s", w.Code, w.Body)
	}
}

func TestSinchCallbackHandler(t *testing.T) {
	setupIncidentTest(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"callId":"sinch-call-1"}`))
	}))
	defer srv.Close()
	s := &caller.Sinch{Key: "app", Secret: base64.StdEncoding.EncodeToString([]byte("k")), CLI: "+358401111111", BaseURL: srv.URL}
	paging.UseCaller(s)
	t.Cleanup(func() { paging.UseCaller(&caller.Fake{}) })

	if err := paging.SaveRotation(paging.Rotation{Users: []string{"anna"}, Start: "2026-01-05", HandoffTime: "09:00",
		Timezone: "Europe/Helsinki", ShiftDays: 7}); err != nil {
		t.Fatal(err)
	}
	if err := paging.SetPhone("anna", "+358401234567"); err != nil {
		t.Fatal(err)
	}
	p, err := paging.Trigger(context.Background(), paging.Alert{Simulated: true, Kind: "uptime", Subject: "x", Summary: "x"})
	if err != nil || len(p.Notifications) != 1 || p.Notifications[0].ProviderID != "sinch-call-1" {
		t.Fatalf("trigger: %v %+v", err, p)
	}

	post := func(body string, sign bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", SinchCallbackPath, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		ts := time.Now().UTC().Format(time.RFC3339)
		req.Header.Set("x-timestamp", ts)
		if sign {
			sum := md5.Sum([]byte(body))
			sig, _ := caller.SinchSignature(s.Secret, "POST", base64.StdEncoding.EncodeToString(sum[:]),
				"application/json", ts, SinchCallbackPath)
			req.Header.Set("Authorization", "application app:"+sig)
		}
		w := httptest.NewRecorder()
		SinchCallbackHandler(w, req)
		return w
	}

	pie := `{"event":"pie","callId":"sinch-call-1","menuResult":{"menuId":"main","type":"return","value":"ack","inputMethod":"dtmf"}}`
	if w := post(pie, false); w.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned: %d", w.Code)
	}
	w := post(pie, true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Acknowledged") || !strings.Contains(w.Body.String(), `"hangup"`) {
		t.Fatalf("pie: %d %s", w.Code, w.Body)
	}
	if w := post(`{"event":"dice","callId":"sinch-call-1","result":"ANSWERED","reason":"CALLEEHANGUP"}`, true); w.Code != http.StatusOK {
		t.Fatalf("dice: %d", w.Code)
	}
	got, err := db.GetPage(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != models.PageStatusAcked || got.AckedVia != paging.ViaPhone || got.Notifications[0].Status != models.PageNotificationAcked {
		t.Fatalf("after callbacks: %+v", got)
	}
}
