// Package bojaco reads bojaco-edge's site list: the WordPress sites on our
// own app servers, published by the edge (docs/bojaco-sites.md).
package bojaco

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/utils"
	"github.com/JCO-Digital/jman/internal/verb"
)

// ListVersion is the list format this package reads. A list of another
// version is refused rather than half understood.
const ListVersion = 1

// maxListBytes caps the response: a few hundred sites are tens of KiB.
const maxListBytes = 8 << 20

// List is the site list. Only facts about where a site is and how to reach
// it: jman owns everything about managing it.
type List struct {
	Version int      `json:"version"`
	Servers []Server `json:"servers"`
	Sites   []Site   `json:"sites"`
}

// Server is one app server.
type Server struct {
	Key       string `json:"key"`  // what sites.yml calls it, e.g. "app-01"
	Name      string `json:"name"` // its hostname, e.g. "edge-app-01"
	IPv4      string `json:"ipv4"`
	PrivateIP string `json:"private_ip"`
	SSHPort   int    `json:"ssh_port"`
}

// Site is one site on an app server.
type Site struct {
	// ID is the site's name in sites.yml. It never changes: it's also the
	// site's Linux user and database.
	ID                string   `json:"id"`
	Server            string   `json:"server"` // a Server's Key
	Domain            string   `json:"domain"`
	AdditionalDomains []string `json:"additional_domains"`
	PHPVersion        string   `json:"php_version"`
	IsWordpress       bool     `json:"is_wordpress"`
	Maintenance       bool     `json:"maintenance"`
	SSHHost           string   `json:"ssh_host"`
	SSHPort           int      `json:"ssh_port"`
	SSHUser           string   `json:"ssh_user"`
	Home              string   `json:"home"`
	SitePath          string   `json:"site_path"` // relative to Home
	// MovedFromSpinupWP is the site's SpinupWP site ID when it was moved
	// here from SpinupWP, so jman keeps the site it already has.
	MovedFromSpinupWP *string `json:"moved_from_spinupwp"`
}

// Configured reports whether the bojaco provider is on.
func Configured() bool {
	return strings.TrimSpace(config.Cfg.BojacoSitesURL) != ""
}

// Fetch reads the site list. It returns an error rather than a list that
// doesn't hold together, since a site missing from the list is removed.
func Fetch() (*List, error) {
	url := strings.TrimSpace(config.Cfg.BojacoSitesURL)
	if url == "" {
		return nil, fmt.Errorf("bojaco site list URL (bojacoSitesUrl) is not configured")
	}
	if config.Cfg.BojacoSitesToken == "" {
		return nil, fmt.Errorf("bojaco site list token (bojacoSitesToken) is not configured")
	}
	verb.Printf(verb.Verbose, "Making a GET request to %s\n", url)

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	utils.SetStandardHeaders(req)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+config.Cfg.BojacoSitesToken)

	resp, err := utils.NewHTTPClient(30 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// The edge answers 404 to anything it doesn't serve, a wrong token
		// or an address that isn't jman's included.
		return nil, fmt.Errorf("site list request failed (status %d): check bojacoSitesUrl and bojacoSitesToken, and that jman's IP is allowed", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxListBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read the site list: %w", err)
	}
	if len(body) > maxListBytes {
		return nil, fmt.Errorf("site list is larger than %d bytes", maxListBytes)
	}
	return Parse(body)
}

// Parse decodes and checks a site list.
func Parse(body []byte) (*List, error) {
	var list List
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to decode the site list: %w", err)
	}
	if list.Version != ListVersion {
		return nil, fmt.Errorf("site list version %d, expected %d", list.Version, ListVersion)
	}

	servers := make(map[string]bool, len(list.Servers))
	for _, srv := range list.Servers {
		if srv.Key == "" || srv.Name == "" {
			return nil, fmt.Errorf("site list has a server without a key or name")
		}
		if servers[srv.Key] {
			return nil, fmt.Errorf("site list has server %q twice", srv.Key)
		}
		servers[srv.Key] = true
	}

	ids := make(map[string]bool, len(list.Sites))
	moved := map[string]bool{}
	for _, site := range list.Sites {
		switch {
		case site.ID == "" || site.Domain == "":
			return nil, fmt.Errorf("site list has a site without an id or domain")
		case ids[site.ID]:
			return nil, fmt.Errorf("site list has site %q twice", site.ID)
		case !servers[site.Server]:
			return nil, fmt.Errorf("site %q is on server %q, which isn't in the list", site.ID, site.Server)
		case site.SSHHost == "" || site.SSHUser == "":
			return nil, fmt.Errorf("site %q has no SSH host or user", site.ID)
		}
		if m := site.MovedFromSpinupWP; m != nil {
			if !isDigits(*m) {
				return nil, fmt.Errorf("site %q: moved_from_spinupwp %q isn't a SpinupWP site ID", site.ID, *m)
			}
			if moved[*m] {
				return nil, fmt.Errorf("two sites were moved from SpinupWP site %s", *m)
			}
			moved[*m] = true
		}
		ids[site.ID] = true
	}
	return &list, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
