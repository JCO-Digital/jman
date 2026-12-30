// Package viesti is a client for the mail router's API (viesti-router), with
// what jman needs to move sites to it. jman's token has the router's
// "provision" scope: it can create and change its own sites, but not read
// mail, change domains or see provider credentials.
package viesti

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/utils"
)

// ErrNotFound is returned for a site the router doesn't have.
var ErrNotFound = errors.New("the mail router doesn't have the site")

// Client calls one router.
type Client struct {
	URL   string // without a trailing slash
	Token string
}

// FromConfig returns the client for the configured router (viestiRouterUrl
// and viestiRouterToken).
func FromConfig() (*Client, error) {
	c := &Client{
		URL:   strings.TrimRight(strings.TrimSpace(config.Cfg.ViestiRouterURL), "/"),
		Token: strings.TrimSpace(config.Cfg.ViestiRouterToken),
	}
	if c.URL == "" || c.Token == "" {
		return nil, errors.New("the mail router isn't configured in jman-api (viestiRouterUrl and viestiRouterToken)")
	}
	if u, err := url.Parse(c.URL); err != nil || u.Host == "" || (u.Scheme != "https" && u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") {
		return nil, errors.New("viestiRouterUrl must start with https://")
	}
	return c, nil
}

// Domain is a sender domain the router delivers for.
type Domain struct {
	Domain   string `json:"domain"`
	Provider string `json:"provider"`
	Active   bool   `json:"active"`
	Verified bool   `json:"verified"`
	// Shared lets every site send from the domain.
	Shared bool `json:"shared"`
}

// Site is a site as the router knows it.
type Site struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`   // KindSite or a service
	Source      string   `json:"source"` // SourceJman or added by hand
	Name        string   `json:"name"`
	URLs        []string `json:"urls"`
	Environment string   `json:"environment"`
	Domains     []string `json:"domains"`
	DefaultFrom string   `json:"default_from"`
	Policy      string   `json:"policy"`
	Disabled    bool     `json:"disabled"`
	HasKey      bool     `json:"has_key"`
}

const (
	// KindSite is a WordPress site.
	KindSite = "site"
	// SourceJman is a site that jman registered.
	SourceJman = "jman"
)

// SiteChange creates or changes a site. The router keeps the value of a
// field that is left out.
type SiteChange struct {
	Name        string   `json:"name,omitempty"`
	URLs        []string `json:"urls,omitempty"`
	Environment string   `json:"environment,omitempty"`
	Domains     []string `json:"domains,omitempty"`
	DefaultFrom string   `json:"default_from,omitempty"`
}

// PolicyLog delivers mail from a sender the site may not use, if the router
// has a route for its domain, and logs it.
const PolicyLog = "log"

// Domains lists the domains the router delivers for.
func (c *Client) Domains() ([]Domain, error) {
	var list []Domain
	err := c.call(http.MethodGet, "/v1/domains", nil, &list)
	return list, err
}

// Site returns a site by its jman UUID, or ErrNotFound.
func (c *Client) Site(id string) (*Site, error) {
	var s Site
	if err := c.call(http.MethodGet, "/v1/senders/"+url.PathEscape(id), nil, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// Sites lists everything that may send mail through the router: the sites,
// and services that aren't sites.
func (c *Client) Sites() ([]Site, error) {
	var list []Site
	err := c.call(http.MethodGet, "/v1/senders", nil, &list)
	return list, err
}

// SameURL reports whether two URLs are the same site to the router, which
// compares the host, without "www.", and the path.
func SameURL(a, b string) bool {
	key := func(raw string) string {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Host == "" {
			return ""
		}
		host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
		if p := u.Port(); p != "" && p != "80" && p != "443" {
			host += ":" + p
		}
		return host + strings.TrimRight(u.Path, "/")
	}
	return key(a) != "" && key(a) == key(b)
}

// SaveSite creates or changes a site.
func (c *Client) SaveSite(id string, change SiteChange) error {
	return c.call(http.MethodPut, "/v1/senders/"+url.PathEscape(id), change, nil)
}

// EnrolmentCode returns a one-time code that the site trades for its key. It
// is valid for 15 minutes.
func (c *Client) EnrolmentCode(id string) (string, error) {
	var answer struct {
		Code string `json:"code"`
	}
	if err := c.call(http.MethodPost, "/v1/senders/"+url.PathEscape(id)+"/enrolment", nil, &answer); err != nil {
		return "", err
	}
	if answer.Code == "" {
		return "", errors.New("the mail router gave no code")
	}
	return answer.Code, nil
}

func (c *Client) call(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, c.URL+path, body)
	if err != nil {
		return err
	}
	utils.SetStandardHeaders(req)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := utils.NewHTTPClient(30 * time.Second).Do(req)
	if err != nil {
		return fmt.Errorf("can't reach the mail router: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("can't read the mail router's answer: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound && method == http.MethodGet {
		return ErrNotFound
	}
	if resp.StatusCode >= 300 {
		var answer struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &answer) != nil || answer.Error == "" {
			answer.Error = "no reason given"
		}
		return fmt.Errorf("the mail router answered %d: %s", resp.StatusCode, answer.Error)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("can't read the mail router's answer: %w", err)
	}
	return nil
}
