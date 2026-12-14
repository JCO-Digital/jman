package models

import (
	"fmt"
	"strconv"
	"strings"
)

// Providers whose servers and sites jman syncs from an external source. Their
// rows are read-only through the API: the next sync would undo a change.
const (
	ProviderSpinupWP = "spinupwp"
	// ProviderBojaco is our own app servers, from bojaco-edge's site list
	// (docs/bojaco-sites.md).
	ProviderBojaco = "bojaco"
)

// IsSyncedProvider reports whether provider's servers and sites come from a
// sync, and so can't be changed or deleted by hand.
func IsSyncedProvider(provider string) bool {
	return provider == ProviderSpinupWP || provider == ProviderBojaco
}

// ManagedServer represents a host-agnostic server entity stored in inventory.db.
// It can be a physical host with root access or a logical placeholder (e.g. "WPEngine").
type ManagedServer struct {
	ID               string `json:"id"`                           // UUID
	Provider         string `json:"provider"`                     // 'spinupwp', 'manual', 'wpengine', etc.
	ProviderServerID string `json:"provider_server_id,omitempty"` // SpinupWP server ID if applicable
	Name             string `json:"name"`
	IsLogical        bool   `json:"is_logical"`
	IPAddress        string `json:"ip_address,omitempty"`
	SSHPort          int    `json:"ssh_port"`
	CreatedAt        string `json:"created_at,omitempty"`
	UpdatedAt        string `json:"updated_at,omitempty"`
}

// ManagedSite represents a host-agnostic WordPress site entity stored in inventory.db.
type ManagedSite struct {
	ID             string              `json:"id"`                         // UUID
	ServerID       *string             `json:"server_id,omitempty"`        // UUID or nil
	ServerName     string              `json:"server_name,omitempty"`      // Denormalized name for display
	Provider       string              `json:"provider"`                   // 'spinupwp', 'manual', 'wpengine', etc.
	ProviderSiteID string              `json:"provider_site_id,omitempty"` // SpinupWP site ID if applicable
	Domain         string              `json:"domain"`
	Environment    SiteEnvironmentType `json:"environment"`
	IsWordpress    bool                `json:"is_wordpress"`
	PHPVersion     string              `json:"php_version,omitempty"`

	// Connection settings
	ConnectionType string `json:"connection_type"` // 'agent', 'ssh', 'none'
	SSHHost        string `json:"ssh_host"`
	SSHPort        int    `json:"ssh_port"`
	SSHUser        string `json:"ssh_user"`
	SitePath       string `json:"site_path"`

	// Capabilities
	CanWPCLI bool `json:"can_wp_cli"`
	HasAgent bool `json:"has_agent"`

	Status    string `json:"status"` // 'active', 'paused', 'archived'
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`

	// Enriched fields for API responses
	DiskUsage  *SiteDiskUsage         `json:"disk_usage,omitempty"`
	WpFlags    *SiteWpFlags           `json:"wp_flags,omitempty"`
	LastUpdate *SiteUpdateLedgerEntry `json:"last_update,omitempty"`
	WPCore     *SiteCore              `json:"wp_core,omitempty"`
}

// ToCliSite converts a ManagedSite to a CliSite for wp-cli execution.
func (s ManagedSite) ToCliSite() CliSite {
	sshSpec := s.SSHHost
	if s.SSHUser != "" {
		sshSpec = s.SSHUser + "@" + s.SSHHost
	}
	if s.SSHPort > 0 && s.SSHPort != 22 {
		sshSpec = fmt.Sprintf("%s:%d", sshSpec, s.SSHPort)
	}

	providerSiteID := 0
	serverName := s.ServerName
	if s.Provider == "spinupwp" {
		providerSiteID, _ = strconv.Atoi(s.ProviderSiteID)
		// SpinupWP server names are FQDNs; CLI output, completions and
		// site search use (and match on) the short host label.
		serverName = strings.Split(serverName, ".")[0]
	}
	serverID := ""
	if s.ServerID != nil {
		serverID = *s.ServerID
	}

	return CliSite{
		ID:             s.ID,
		ProviderSiteID: providerSiteID,
		Provider:       s.Provider,
		ServerID:       serverID,
		Name:           s.Domain,
		ServerName:     serverName,
		SSH:            sshSpec,
		Path:           s.SitePath,
	}
}
