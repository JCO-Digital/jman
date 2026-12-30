package wpcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/JCO-Digital/jman/internal/models"
)

// ViestiPlugin is the plugin that sends a site's mail through our mail
// router.
const ViestiPlugin = "jcore-viesti"

// ViestiPluginURL is the ZIP of its latest release.
const ViestiPluginURL = "https://github.com/JCO-Digital/jcore-viesti/releases/latest/download/jcore-viesti.zip"

// ViestiMinPHP is the oldest PHP the plugin runs on. Its header says the
// same, but WP-CLI compares that with its own PHP, not the website's.
const ViestiMinPHP = "8.2"

// ViestiStatus is what `wp jcore-viesti status` reports.
type ViestiStatus struct {
	Enabled         bool   `json:"enabled"`
	Connected       bool   `json:"connected"`
	ConnectionError string `json:"connection_error"`
	SiteURL         string `json:"site_url"`
	Router          string `json:"router"`
	KeyStorage      string `json:"key_storage"`
	// Site is the site the key belongs to, nil without a connection.
	Site *struct {
		ID string `json:"id"`
	} `json:"site"`
	OtherMailPlugins []string `json:"other_mail_plugins"`
	// WPMailReplacedBy is the file that redefined wp_mail(), which keeps
	// jcore-viesti from sending anything.
	WPMailReplacedBy string `json:"wp_mail_replaced_by"`
}

// viestiTimeout bounds a jcore-viesti command. The test command waits up to
// 30 seconds for the provider.
const viestiTimeout = 2 * time.Minute

// RunViesti runs a jcore-viesti command. The other plugins are loaded too:
// the command doesn't exist without the plugin itself.
func RunViesti(site models.CliSite, rec *[]models.WPCLICall, args ...string) (string, error) {
	res, err := RunWP(CliOptions{SiteID: site.ID, SSH: site.SSH, Path: site.Path, IncludePlugins: true, Timeout: viestiTimeout, Record: rec},
		append([]string{ViestiPlugin}, args...)...)
	return res.Output, err
}

// ReadViestiStatus reads the plugin's status.
func ReadViestiStatus(site models.CliSite, rec *[]models.WPCLICall) (ViestiStatus, error) {
	out, err := RunViesti(site, rec, "status", "--format=json")
	if err != nil {
		return ViestiStatus{}, err
	}
	return ParseViestiStatus(out)
}

// ParseViestiStatus parses the status's JSON line, after any notice other
// plugins print.
func ParseViestiStatus(output string) (ViestiStatus, error) {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var s ViestiStatus
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			return ViestiStatus{}, fmt.Errorf("failed to parse the status of %s: %w", ViestiPlugin, err)
		}
		return s, nil
	}
	return ViestiStatus{}, errors.New("the site gave no status of " + ViestiPlugin)
}

// DeactivateViesti deactivates the plugin without loading any plugin or
// theme, so it also works when the plugin itself breaks the site.
func DeactivateViesti(site models.CliSite, rec *[]models.WPCLICall) error {
	_, err := RunWP(CliOptions{SiteID: site.ID, SSH: site.SSH, Path: site.Path, EnglishMessages: true, Timeout: viestiTimeout, Record: rec},
		"plugin", "deactivate", ViestiPlugin)
	return err
}

// SwitchPlugins activates or deactivates plugins on a single site.
func SwitchPlugins(site models.CliSite, action string, plugins []string, rec *[]models.WPCLICall) error {
	if len(plugins) == 0 {
		return nil
	}
	_, err := RunWP(CliOptions{SiteID: site.ID, SSH: site.SSH, Path: site.Path, IncludePlugins: true, EnglishMessages: true, Timeout: viestiTimeout, Record: rec},
		append([]string{"plugin", action}, plugins...)...)
	return err
}
