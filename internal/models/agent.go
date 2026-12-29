package models

import "time"

// AgentToken represents a per-server credential used by jman-agent to
// authenticate to jman-api. The plaintext secret is never stored — only its
// bcrypt hash — so TokenHash is deliberately omitted from this struct, which
// is used for API/CLI responses.
type AgentToken struct {
	ID           int     `json:"id"`
	ServerID     string  `json:"server_id"` // server UUID
	ServerName   string  `json:"server_name"`
	TokenPrefix  string  `json:"token_prefix"`
	Description  *string `json:"description"`
	Revoked      bool    `json:"revoked"`
	LastSeenAt   *string `json:"last_seen_at"`
	AgentVersion *string `json:"agent_version"`
	CreatedAt    string  `json:"created_at"`
	CreatedBy    string  `json:"created_by"`
	// StaleAlertSentAt is internal bookkeeping for the staleness alert in
	// internal/tasks/agent_health.go — deliberately excluded from API/CLI
	// responses via json:"-", same treatment as TokenHash above.
	StaleAlertSentAt *string `json:"-"`
}

// SiteDiskUsage is the most recently reported disk usage for a single site,
// as measured locally by jman-agent (distinct from the server-level
// DiskSpace field on Server, which comes from SpinupWP).
type SiteDiskUsage struct {
	BytesUsed  int64  `json:"bytes_used"`
	MeasuredAt string `json:"measured_at"`
}

// SiteProbeSeen tells whether jman's own requests to a site, mainly its
// uptime checks, reach the server jman has it on. They go through public
// DNS, so a site that answers them while none show up in its access log is
// probably hosted somewhere else (see docs/probe-seen.md).
type SiteProbeSeen struct {
	// LastSeenAt is when the newest request found in the site's access log
	// was made; nil if none has been found.
	LastSeenAt *time.Time `json:"last_seen_at"`
	// FirstCheckedAt and CheckedAt are the first and latest time
	// jman-agent reported having looked.
	FirstCheckedAt time.Time `json:"first_checked_at"`
	CheckedAt      time.Time `json:"checked_at"`
}

// SiteWpFlags holds the current WordPress configuration flags jman-agent
// reads directly from wp-config.php on the server.
type SiteWpFlags struct {
	IsMultisite      bool `json:"is_multisite"`
	DisallowFileMods bool `json:"disallow_file_mods"`
	// AutoUpdateCore is WordPress's core auto-update setting: "true"
	// (major updates too), "minor", "false", "disabled" (all automatic
	// updates off), "default" (minor only), or "" if unknown (an older
	// agent that doesn't report it).
	AutoUpdateCore string `json:"auto_update_core"`
	// WPEnvironmentType is the WP_ENVIRONMENT_TYPE constant set in
	// wp-config.php: "" when it isn't set there, nil when unknown (an older
	// agent, or a site not on an agent). WPEnvironmentComputed is set when
	// it's set to something other than a plain string (e.g. from getenv),
	// which jman doesn't change.
	WPEnvironmentType     *string `json:"wp_environment_type"`
	WPEnvironmentComputed bool    `json:"wp_environment_computed,omitempty"`
	UpdatedAt             string  `json:"updated_at"`
}

// AgentManifestSite is a single site entry returned to jman-agent by the
// manifest endpoint, describing what it should collect data for locally.
// jman-api deliberately does not compute an absolute filesystem path here —
// it has no filesystem access to the managed server to verify one exists.
// jman-agent runs locally as root instead, and resolves the actual path
// itself (see agent.ResolveSitePath): primarily via SpinupWP's standard
// /sites/<domain>/files layout, falling back to a local OS user lookup on
// SiteUser for servers provisioned with a dedicated user per site.
// (SpinupWP's own "public_folder" field describes the web-server-exposed
// docroot, which can differ from the WordPress install location, so it's
// deliberately not used here.)
type AgentManifestSite struct {
	SiteID string `json:"site_id"` // site UUID
	// LegacySiteID is the SpinupWP integer ID (omitted for non-SpinupWP
	// sites). jman-agent only uses it to rename log-state files written by
	// pre-UUID agent releases, which keyed them by this integer.
	LegacySiteID int    `json:"legacy_site_id,omitempty"`
	Domain       string `json:"domain"`
	SiteUser     string `json:"site_user"`
	IsWordpress  bool   `json:"is_wordpress"`
	// WPDataHash is the WPDataHash of the plugins and core state jman-api
	// holds for the site ("" if none). The agent sends its collected
	// WordPress data in full only when its own hash differs.
	WPDataHash string `json:"wp_data_hash,omitempty"`
}

// AgentManifest is the response body for GET /api/agent/manifest.
type AgentManifest struct {
	ServerID string              `json:"server_id"` // server UUID
	Sites    []AgentManifestSite `json:"sites"`
	// APIVersion is jman-api's own running version. Every binary in this
	// repo shares one version (one git tag per release), so if this is
	// newer than the agent's own version, a newer jman-agent release should
	// exist too — the agent uses this to trigger an immediate self-update
	// check instead of waiting for its periodic ticker.
	APIVersion string `json:"api_version"`
	// WPDataIntervalMinutes is how often the agent collects each site's
	// WordPress data (plugins and core) with wp-cli. Zero means don't:
	// jman-api versions that predate agent collection don't send it.
	WPDataIntervalMinutes int `json:"wp_data_interval_minutes,omitempty"`
	// CollectUsers asks the agent to include each site's users in its
	// WordPress data. jman-api versions that predate it don't send it, and
	// would reject a hash that includes users.
	CollectUsers bool `json:"collect_users,omitempty"`
	// ScanIntervalMinutes is how often the agent scans each site's files
	// for signs of compromise. Zero means don't: jman-api versions that
	// predate scanning don't send it.
	ScanIntervalMinutes int `json:"scan_interval_minutes,omitempty"`
	// ContentScanIntervalMinutes is how often a site's scan searches all
	// its PHP files for malicious code. Scans at least a day apart run
	// between midnight and 06:00 server time. Zero means don't.
	ContentScanIntervalMinutes int `json:"content_scan_interval_minutes,omitempty"`
	// RemoveTruncatedCore lets a site's scan remove core files left
	// under cut-short names (core-truncated) once core is whole again.
	// jman-api versions that predate it don't send it, and the agent
	// removes nothing.
	RemoveTruncatedCore bool `json:"remove_truncated_core,omitempty"`
}

// TrafficTopEntry is a single ranked entry (a page path or a referrer) in a
// top-N list, truncated agent-side before sending.
type TrafficTopEntry struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

// TrafficHourlyEntry is one fully-elapsed hour's worth of visitor traffic
// for a site, as aggregated locally by jman-agent from its access logs.
// jman-agent only ever sends a given hour once it's closed (the wall clock
// has moved past it), so jman-api can persist these with a plain
// replace-style upsert — no incremental merging required.
type TrafficHourlyEntry struct {
	Hour           string            `json:"hour"` // RFC3339, truncated to the hour, UTC
	RequestsTotal  int               `json:"requests_total"`
	RequestsHuman  int               `json:"requests_human"`
	RequestsBot    int               `json:"requests_bot"`
	UniqueVisitors int               `json:"unique_visitors"`
	TopPages       []TrafficTopEntry `json:"top_pages"`
	TopReferrers   []TrafficTopEntry `json:"top_referrers"`
	// StatusCodes is a raw connection count per HTTP status code (e.g.
	// "200", "404"), independent of TopPages — every request counts here,
	// including ones excluded from TopPages (non-200 or a WordPress system
	// path).
	StatusCodes []TrafficTopEntry `json:"status_codes"`
}

// TrafficDailyEntry is one full calendar day's worth of visitor traffic for
// a site, aggregated locally by jman-agent directly from its access logs.
// It's only used for backlog older than jman-api's site_traffic_hourly
// retention window (see internal/tasks/scheduler.go) — sending such a day
// as 24 individual TrafficHourlyEntry values just to have jman-api roll
// them up and immediately prune the hourly detail would waste report
// budget and bandwidth for no benefit. jman-api stores these directly in
// site_traffic_daily; there is deliberately no site_traffic_hourly data
// backing them.
type TrafficDailyEntry struct {
	Day            string            `json:"day"` // YYYY-MM-DD, UTC
	RequestsTotal  int               `json:"requests_total"`
	RequestsHuman  int               `json:"requests_human"`
	RequestsBot    int               `json:"requests_bot"`
	UniqueVisitors int               `json:"unique_visitors"`
	TopPages       []TrafficTopEntry `json:"top_pages"`
	TopReferrers   []TrafficTopEntry `json:"top_referrers"`
	StatusCodes    []TrafficTopEntry `json:"status_codes"`
}

// SiteTrafficPeriod is a single hourly or daily traffic data point returned
// by GET /api/sites/{id}/traffic.
type SiteTrafficPeriod struct {
	PeriodStart    string            `json:"period_start"`
	RequestsTotal  int               `json:"requests_total"`
	RequestsHuman  int               `json:"requests_human"`
	RequestsBot    int               `json:"requests_bot"`
	UniqueVisitors int               `json:"unique_visitors"`
	TopPages       []TrafficTopEntry `json:"top_pages"`
	TopReferrers   []TrafficTopEntry `json:"top_referrers"`
	StatusCodes    []TrafficTopEntry `json:"status_codes"`
}

// SiteTrafficDailyRow is a single site's daily traffic row, used by the
// cross-site traffic report — unlike SiteTrafficPeriod (a single site's own
// breakdown), this carries the site ID so report rows from multiple sites
// can be enriched with a site label after the query.
type SiteTrafficDailyRow struct {
	SiteID         string `json:"site_id"` // site UUID
	Day            string `json:"day"`
	RequestsTotal  int    `json:"requests_total"`
	RequestsHuman  int    `json:"requests_human"`
	RequestsBot    int    `json:"requests_bot"`
	UniqueVisitors int    `json:"unique_visitors"`
}

// AgentReportSite is a single site's worth of freshly collected data in a
// POST /api/agent/report request body.
type AgentReportSite struct {
	SiteID           string  `json:"site_id"` // site UUID
	DiskUsageBytes   *int64  `json:"disk_usage_bytes"`
	IsMultisite      *bool   `json:"is_multisite"`
	DisallowFileMods *bool   `json:"disallow_file_mods"`
	AutoUpdateCore   *string `json:"auto_update_core,omitempty"` // see SiteWpFlags.AutoUpdateCore
	// WPEnvironmentType and WPEnvironmentComputed are the
	// WP_ENVIRONMENT_TYPE found in wp-config.php (see SiteWpFlags). Older
	// agents don't send them.
	WPEnvironmentType     *string `json:"wp_environment_type,omitempty"`
	WPEnvironmentComputed *bool   `json:"wp_environment_computed,omitempty"`
	// WPData is set on cycles where the agent collected the site's
	// WordPress data (about every WPDataIntervalMinutes).
	WPData        *AgentWPData         `json:"wp_data,omitempty"`
	TrafficHourly []TrafficHourlyEntry `json:"traffic_hourly,omitempty"`
	TrafficDaily  []TrafficDailyEntry  `json:"traffic_daily,omitempty"`
	// LastProbeSeenAt is when jman's newest own request in the site's
	// access logs was made (RFC3339, UTC), "" if they hold none. It's left
	// out when the agent didn't read the live log to its end this cycle,
	// and by older agents.
	LastProbeSeenAt *string `json:"last_probe_seen_at,omitempty"`
	// Scan is set on cycles where the agent scanned the site's files
	// (about every ScanIntervalMinutes).
	Scan *AgentScan `json:"scan,omitempty"`
}

// ScanFinding is one thing a file scan flagged. Findings describe changes:
// the agent reports a file once, when it appears or changes, not on every
// scan it is still there.
type ScanFinding struct {
	// Engine is what produced the finding: "builtin" for the agent's own
	// rules, "api" for ones jman-api raises itself.
	Engine   string `json:"engine"`
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // low, medium, high or critical
	Path     string `json:"path"`     // relative to the site's directory
	SHA256   string `json:"sha256,omitempty"`
	// Snippet is the start of the file, for triage. It's left out for
	// files that hold secrets, such as wp-config.php.
	Snippet string `json:"snippet,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// AgentScan is one file scan of a site, as reported by jman-agent.
type AgentScan struct {
	ScannedAt      string `json:"scanned_at"` // RFC3339, UTC
	RuleSetVersion string `json:"rule_set_version"`
	// Fingerprint is a hash of the agent's baseline after this scan, and
	// PrevFingerprint of the one it compared against. jman-api checks the
	// latter against the fingerprint it last stored, to notice a baseline
	// that was reset or changed behind its back.
	Fingerprint     string `json:"fingerprint,omitempty"`
	PrevFingerprint string `json:"prev_fingerprint,omitempty"`
	// Rebaselined is set when the agent had no baseline for the site (the
	// first scan, or its state was lost) and recorded one. Such a scan only
	// reports the rules that flag a state (stray, foreign-owned and
	// unreadable files), not changes.
	Rebaselined bool `json:"rebaselined,omitempty"`
	// Entries is how many files the baseline holds, and Omitted how many
	// more the scan skipped because the baseline was full.
	Entries    int           `json:"entries"`
	Omitted    int           `json:"omitted,omitempty"`
	DurationMs int64         `json:"duration_ms"`
	Findings   []ScanFinding `json:"findings,omitempty"`
	// FindingsOmitted counts findings left out to keep the report small.
	FindingsOmitted int `json:"findings_omitted,omitempty"`
	// Cleared lists what the baseline flagged that no longer holds: a file
	// that was removed or replaced, an owner that was fixed, a file that's
	// readable again. Empty when the scan had no baseline to compare with.
	Cleared []ScanCleared `json:"cleared,omitempty"`
	// Error is set when the scan failed; nothing else is then meaningful.
	Error string `json:"error,omitempty"`
}

// ScanCleared says the findings for a path no longer apply.
type ScanCleared struct {
	Path string `json:"path"`
	// Rule limits it to one rule's findings, and SHA256 to the findings
	// for that content. Empty, they match every finding for the path.
	Rule   string `json:"rule,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	// Detail says what changed, such as "removed" or "replaced".
	Detail string `json:"detail"`
}

// SiteScan is the latest file scan jman-api holds for a site.
type SiteScan struct {
	SiteID         string  `json:"site_id"`
	ScannedAt      string  `json:"scanned_at"`
	RuleSetVersion string  `json:"rule_set_version"`
	Entries        int     `json:"entries"`
	Omitted        int     `json:"omitted"`
	DurationMs     int64   `json:"duration_ms"`
	Error          string  `json:"error,omitempty"`
	RebaselinedAt  *string `json:"rebaselined_at,omitempty"`
}

// StoredScanFinding is a scan finding as jman-api stores it. The same
// site, rule, path and hash is one finding, however often it's reported.
type StoredScanFinding struct {
	ID     int64  `json:"id"`
	SiteID string `json:"site_id"`
	ScanFinding
	RuleSetVersion string `json:"rule_set_version"`
	FirstSeenAt    string `json:"first_seen_at"`
	LastSeenAt     string `json:"last_seen_at"`
	// IncidentID is the security incident the finding belongs to.
	IncidentID *int64 `json:"incident_id,omitempty"`
	// Status is one of the ScanFindingStatus constants; StatusBy and
	// StatusAt say who changed it last and when.
	Status   string  `json:"status"`
	StatusBy string  `json:"status_by,omitempty"`
	StatusAt *string `json:"status_at,omitempty"`
	// ClearedAt is when the agent found that the finding no longer holds
	// (the file was removed, replaced, chowned, …), and ClearedDetail
	// what it found. Clearing doesn't close anything: an attacker can
	// remove their own files too.
	ClearedAt     *string `json:"cleared_at,omitempty"`
	ClearedDetail string  `json:"cleared_detail,omitempty"`
	// RedactedAt is when the snippet and detail were removed, by hand or
	// once the finding had been triaged for scanSnippetRetentionDays, and
	// RedactedBy by whom ("jman-api" when they expired).
	RedactedAt *string `json:"redacted_at,omitempty"`
	RedactedBy string  `json:"redacted_by,omitempty"`
}

// Scan finding statuses. An open finding needs looking at; a closed one
// was dismissed, or its incident closed. Allowlisted findings have a hash
// on the allowlist, acknowledged ones a path acknowledged for their site.
const (
	ScanFindingOpen         = "open"
	ScanFindingClosed       = "closed"
	ScanFindingAllowlisted  = "allowlisted"
	ScanFindingAcknowledged = "acknowledged"
)

// ScanAllowlistEntry trusts a file hash on every site. SiteID, Rule, Path
// and Snippet describe the finding it was made from. A removed entry is
// kept for the record; UpdatedBy and UpdatedAt say who removed it.
type ScanAllowlistEntry struct {
	ID      int64  `json:"id"`
	SHA256  string `json:"sha256"`
	Reason  string `json:"reason"`
	SiteID  string `json:"site_id"`
	Rule    string `json:"rule"`
	Path    string `json:"path"`
	Snippet string `json:"snippet,omitempty"`
	Removed bool   `json:"removed"`
	AuditFields
}

// ScanPathAck acknowledges a state rule's findings for one path on one
// site, whatever the file holds. Removal works as in ScanAllowlistEntry.
type ScanPathAck struct {
	ID      int64  `json:"id"`
	SiteID  string `json:"site_id"`
	Rule    string `json:"rule"`
	Path    string `json:"path"`
	Reason  string `json:"reason"`
	Removed bool   `json:"removed"`
	AuditFields
}

// AgentReport is the request body jman-agent POSTs on each collection cycle.
type AgentReport struct {
	CollectedAt  string            `json:"collected_at"`
	AgentVersion string            `json:"agent_version,omitempty"`
	Sites        []AgentReportSite `json:"sites"`
}
