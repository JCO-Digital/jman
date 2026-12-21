package caller

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The example from Sinch's signed-request documentation.
func TestSinchSignatureDocExample(t *testing.T) {
	got, err := SinchSignature("BeIukql3pTKJ8RGL5zo0DA==", "POST", "REWF+X220L4/Gw1spXOU7g==",
		"application/json", "2014-09-24T10:59:41Z", "/sinch/callback/ace")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Tg6fMyo8mj9pYfWQ9ssbx3Tc1BNC87IEygAfLbJqZb4="; got != want {
		t.Fatalf("signature = %s, want %s", got, want)
	}
}

func signedRequest(t *testing.T, s *Sinch, body []byte, ts string) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/paging/sinch/callback", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("x-timestamp", ts)
	sum := md5.Sum(body)
	sig, err := SinchSignature(s.Secret, "POST", base64.StdEncoding.EncodeToString(sum[:]),
		"application/json", ts, "/api/paging/sinch/callback")
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "application "+s.Key+":"+sig)
	return r
}

func TestVerifyCallback(t *testing.T) {
	s := &Sinch{Key: "app-key", Secret: base64.StdEncoding.EncodeToString([]byte("secret"))}
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	body := []byte(`{"event":"pie","callId":"c1"}`)
	ts := now.Format(time.RFC3339)

	if err := s.VerifyCallback(signedRequest(t, s, body, ts), body, now); err != nil {
		t.Fatalf("valid callback refused: %v", err)
	}
	// Another body than the one signed.
	if err := s.VerifyCallback(signedRequest(t, s, body, ts), []byte(`{"event":"pie","callId":"c2"}`), now); err == nil {
		t.Fatal("changed body accepted")
	}
	// Too old.
	if err := s.VerifyCallback(signedRequest(t, s, body, ts), body, now.Add(time.Hour)); err == nil {
		t.Fatal("old callback accepted")
	}
	// Another application.
	other := &Sinch{Key: "other", Secret: s.Secret}
	if err := s.VerifyCallback(signedRequest(t, other, body, ts), body, now); err == nil {
		t.Fatal("other application's callback accepted")
	}
	// Unsigned.
	r := httptest.NewRequest(http.MethodPost, "/api/paging/sinch/callback", bytes.NewReader(body))
	if err := s.VerifyCallback(r, body, now); err == nil {
		t.Fatal("unsigned callback accepted")
	}
}

func TestSinchCall(t *testing.T) {
	var got map[string]any
	var user, pass string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/calling/v1/callouts" {
			t.Errorf("path = %s", r.URL.Path)
		}
		user, pass, _ = r.BasicAuth()
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		_, _ = w.Write([]byte(`{"callId":"call-1"}`))
	}))
	defer srv.Close()

	s := &Sinch{Key: "k", Secret: "s", CLI: "+358401111111", BaseURL: srv.URL}
	id, err := s.Call(context.Background(), Call{To: "+358402222222", Text: "Site [x] is down; now", Menu: true})
	if err != nil {
		t.Fatal(err)
	}
	if id != "call-1" || user != "k" || pass != "s" {
		t.Fatalf("id=%s user=%s pass=%s", id, user, pass)
	}
	if got["method"] != "customCallout" {
		t.Fatalf("method = %v", got["method"])
	}
	cc := got["customCallout"].(map[string]any)
	var ice, ace map[string]any
	_ = json.Unmarshal([]byte(cc["ice"].(string)), &ice)
	_ = json.Unmarshal([]byte(cc["ace"].(string)), &ace)
	action := ice["action"].(map[string]any)
	if action["number"] != "+358402222222" || action["cli"] != "+358401111111" {
		t.Fatalf("ice = %v", ice)
	}
	menu := ace["action"].(map[string]any)
	if menu["name"] != "runMenu" {
		t.Fatalf("ace = %v", ace)
	}
	prompt := menu["menus"].([]any)[0].(map[string]any)["mainPrompt"].(string)
	if !strings.HasPrefix(prompt, "#tts[Site (x) is down, now") || strings.Count(prompt, "]") != 1 {
		t.Fatalf("prompt = %q", prompt)
	}
}

func TestSinchCallErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"errorCode":40001}`))
	}))
	defer srv.Close()
	s := &Sinch{Key: "k", Secret: "s", CLI: "+358401111111", BaseURL: srv.URL}
	if _, err := s.Call(context.Background(), Call{To: "+358402222222", Text: "x"}); err == nil || !strings.Contains(err.Error(), "40001") {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Call(context.Background(), Call{To: "0402222222", Text: "x"}); err == nil {
		t.Fatal("number without country code accepted")
	}
	if _, err := (&Sinch{Key: "k", Secret: "s"}).Call(context.Background(), Call{To: "+358402222222"}); err == nil {
		t.Fatal("call without caller ID accepted")
	}
}
