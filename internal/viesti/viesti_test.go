package viesti

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JCO-Digital/jman/internal/config"
)

func TestClient(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(body)))
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Error("no token")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/domains":
			_, _ = io.WriteString(w, `[{"domain":"a.fi","active":true,"verified":true}]`)
		case "GET /v1/senders":
			_, _ = io.WriteString(w, `[{"id":"1","kind":"site","source":"jman","has_key":true}]`)
		case "GET /v1/senders/1":
			_, _ = io.WriteString(w, `{"id":"1","default_from":"x@a.fi"}`)
		case "PUT /v1/senders/1":
			w.WriteHeader(http.StatusCreated)
		case "PUT /v1/senders/2":
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"error":"already registered"}`)
		case "POST /v1/senders/1/enrolment":
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"code":"abc"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL, Token: "secret"}

	if d, err := c.Domains(); err != nil || len(d) != 1 || !d[0].Verified {
		t.Errorf("domains = %+v, %v", d, err)
	}
	if l, err := c.Sites(); err != nil || len(l) != 1 || !l[0].HasKey || l[0].Source != SourceJman {
		t.Errorf("sites = %+v, %v", l, err)
	}
	if s, err := c.Site("1"); err != nil || s.DefaultFrom != "x@a.fi" {
		t.Errorf("site = %+v, %v", s, err)
	}
	if _, err := c.Site("3"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing site: %v", err)
	}
	if err := c.SaveSite("1", SiteChange{Environment: "staging"}); err != nil {
		t.Error(err)
	}
	// Fields left out keep their value in the router, so they mustn't be sent.
	if last := got[len(got)-1]; last != `PUT /v1/senders/1 {"environment":"staging"}` {
		t.Errorf("sent %s", last)
	}
	if err := c.SaveSite("2", SiteChange{}); err == nil || !strings.Contains(err.Error(), "409: already registered") {
		t.Errorf("conflict: %v", err)
	}
	if code, err := c.EnrolmentCode("1"); err != nil || code != "abc" {
		t.Errorf("code = %q, %v", code, err)
	}
	if _, err := c.EnrolmentCode("3"); err == nil {
		t.Error("no error for a missing site")
	}
}

func TestFromConfig(t *testing.T) {
	old := config.Cfg
	t.Cleanup(func() { config.Cfg = old })
	for url, ok := range map[string]bool{"": false, "http://viesti.example": false, "https://viesti.example/": true, "http://127.0.0.1:8080": true} {
		config.Cfg.ViestiRouterURL, config.Cfg.ViestiRouterToken = url, "t"
		if _, err := FromConfig(); (err == nil) != ok {
			t.Errorf("%q: %v", url, err)
		}
	}
}

func TestSameURL(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"https://client.fi", "http://www.Client.fi/", true},
		{"https://client.fi/shop", "https://client.fi", false},
		{"https://client.fi:8443", "https://client.fi", false},
		{"https://client.fi:443", "https://client.fi", true},
		{"", "", false},
	} {
		if SameURL(c.a, c.b) != c.same {
			t.Errorf("SameURL(%q, %q) != %v", c.a, c.b, c.same)
		}
	}
}
