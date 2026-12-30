export interface DiskSpace {
	total: number;
	available: number;
	used: number;
	updated_at: string;
}

export interface ServerDatabase {
	server: string;
	host: string;
	port: number;
}

/** Site/server provider. "spinupwp" entities carry extra SpinupWP-only detail fields. */
export type Provider =
	| "spinupwp"
	| "bojaco"
	| "manual"
	| "wpengine"
	| (string & {});

/**
 * A server from GET /api/servers. `id` is always a UUID; the legacy SpinupWP
 * integer id (if any) lives in `provider_server_id`. SpinupWP-only detail
 * fields are present only when `provider === "spinupwp"`.
 */
export interface Server {
	id: string;
	provider: Provider;
	provider_server_id?: string;
	name: string;
	is_logical: boolean;
	ip_address?: string;
	ssh_port?: number;
	// SpinupWP-only
	provider_name?: string;
	ubuntu_version?: string;
	timezone?: string;
	region?: string;
	size?: string;
	disk_space?: DiskSpace;
	database?: ServerDatabase;
	ssh_publickey?: string;
	git_publickey?: string;
	connection_status?: string;
	reboot_required?: boolean;
	upgrade_required?: boolean;
	install_notes?: string;
	created_at?: string;
	status?: string;
}

export interface AdditionalDomain {
	domain: string;
	redirect: {
		enabled: boolean;
	};
	created_at: string;
}

export interface SiteDatabase {
	id?: number;
	user_id?: number;
	table_prefix?: string;
}

export interface StorageProvider {
	id: number;
	region: string;
	bucket: string;
}

export interface Backups {
	files: boolean;
	database: boolean;
	paths_to_exclude: string;
	is_backups_retention_period_enabled: boolean;
	retention_period: number;
	next_run_time: string | null;
	storage_provider: StorageProvider;
}

export type SiteEnvironment =
	| "production"
	| "staging"
	| "development"
	| "archived";

/**
 * A service tier for production sites, from jman-api's siteTiers config.
 * The id is stable and ranks the tier (higher is higher); the name is for
 * display only.
 */
export interface SiteTier {
	id: number;
	name: string;
}

export interface SiteDiskUsage {
	bytes_used: number;
	measured_at: string;
}

/**
 * WordPress's core auto-update setting: "true" (major updates too),
 * "minor", "false", "disabled" (all automatic updates off), "default"
 * (minor only), or "" if unknown (an agent too old to report it).
 */
export type AutoUpdateCore =
	| "true"
	| "minor"
	| "false"
	| "disabled"
	| "default"
	| "";

export interface SiteWpFlags {
	is_multisite: boolean;
	disallow_file_mods: boolean;
	auto_update_core: AutoUpdateCore;
	/**
	 * WP_ENVIRONMENT_TYPE as set in wp-config.php: "" when it isn't set
	 * there, null when unknown (no agent reports it).
	 */
	wp_environment_type: string | null;
	/** Set by an expression (e.g. getenv), which jman doesn't change. */
	wp_environment_computed?: boolean;
	updated_at: string;
}

/**
 * Restricts updates on a site (empty plugin: core and every plugin) or of
 * one plugin to fix releases. Bulk and ordinary updates of locked items
 * only install patch versions; a bigger update needs an explicit,
 * confirmed major update, and the lock stays in place.
 */
export interface UpdateLock {
	id: number;
	site_id: string;
	/** Plugin slug, or "" for a site lock. */
	plugin: string;
	comment: string;
	created_by: string;
	created_at: string;
}

/**
 * A site from GET /api/sites. `id` and `server_id` are UUIDs; the legacy
 * SpinupWP integer id (if any) lives in `provider_site_id`. SpinupWP-only
 * detail fields are present only when `provider === "spinupwp"`.
 */
export interface Site {
	id: string;
	provider: Provider;
	provider_site_id?: string;
	server_id: string | null;
	/** "" when the site has no server. */
	server_name: string;
	organization_id?: number;
	domain: string;
	site_user: string;
	/**
	 * SSH target jman connects to for WP-CLI ("user@host", or
	 * "user@host:port" for a non-default port). Absent when the site has no
	 * SSH host.
	 */
	ssh?: string;
	php_version: string;
	is_wordpress: boolean;
	status: string;
	// Capabilities
	connection_type: ManagedConnectionType;
	can_wp_cli: boolean;
	has_agent: boolean;
	// SpinupWP-only
	additional_domains?: AdditionalDomain[];
	user_auth?: string;
	public_folder?: string;
	page_cache?: {
		enabled: boolean;
	};
	https?: {
		enabled: boolean;
		certificate_expires: string | null;
		certificate_renews: string | null;
	};
	nginx?: {
		uploads_directory_protected: boolean;
		xmlrpc_protected: boolean;
		subdirectory_rewrite_in_place: boolean;
	};
	database?: SiteDatabase;
	backups?: Backups;
	wp_core_update?: boolean | number;
	wp_theme_updates?: boolean | number;
	wp_plugin_updates?: boolean | number;
	basic_auth?: {
		enabled: boolean;
		username: string;
	};
	created_at?: string;
	created_by?: string;
	updated_at?: string;
	updated_by?: string;
	environment?: SiteEnvironment;
	/**
	 * The production site a staging, development or archived site is
	 * linked to.
	 */
	production_site_id?: string;
	/** A production site's tier id (SiteTier.id); absent for none. */
	tier?: number;
	/** The site's override of the nightly core update policy; absent for none. */
	core_update_policy?: CoreUpdatePolicy;
	/** The policy without an override, from the environment and tier. */
	core_update_default?: CoreUpdatePolicy;
	/** The site's override of the nightly plugin update policy; absent for none. */
	plugin_update_policy?: PluginUpdatePolicy;
	/** The plugin policy without an override. */
	plugin_update_default?: PluginUpdatePolicy;
	disk_usage?: SiteDiskUsage;
	wp_flags?: SiteWpFlags;
	last_update?: SiteUpdateLedgerEntry;
	wp_core?: SiteCore;
	update_locks?: UpdateLock[];
	/** jman-agent's WordPress data collection, once it has tried one. */
	agent_wp?: AgentWPStatus;
}

/**
 * jman-agent's collection of a site's plugins and core version. Until the
 * first successful collection the site stays on the periodic SSH refresh.
 */
export interface AgentWPStatus {
	collected_at?: string;
	/** The latest failure, cleared by the next successful collection. */
	error?: string;
	error_at?: string;
}

/**
 * What the nightly core update does for a site: a minor update on an open
 * core vulnerability, a minor update every night, or an update to the
 * latest version (major or minor) every night.
 */
export type CoreUpdatePolicy = "vuln_minor" | "minor" | "major";

/**
 * What the nightly plugin update does for a site: nothing, update the
 * plugins with an open vulnerability, or update every plugin.
 */
export type PluginUpdatePolicy = "none" | "vuln" | "all";

/**
 * What a change of a site's environment or tier returns: the tier it now
 * reports (absent for none) and the default core update policy.
 */
export interface SiteTierState {
	tier?: number;
	core_update_default: CoreUpdatePolicy;
	plugin_update_default: PluginUpdatePolicy;
}

/**
 * GET /api/nightly-core-updates: whether the nightly core update (enabled)
 * and the nightly plugin update (plugins_enabled) are on.
 */
export interface NightlyCoreUpdates {
	enabled: boolean;
	plugins_enabled?: boolean;
	/** The hour (server local time) it starts at. */
	start_hour: number;
}

export interface SiteCore {
	site_id: string;
	version: string;
	minor_update?: string;
	major_update?: string;
}

export interface Plugin {
	site_id: string;
	name: string;
	slug?: string;
	status: string;
	version: string;
	update: string;
	autoUpdate: string | boolean;
	/**
	 * Why the site can't install `update` (it needs a newer WordPress or
	 * PHP), as wp-cli words it. Update jobs skip such a plugin.
	 */
	update_blocked?: string;
	/**
	 * WordPress knows of `update` but has no download for it: for a premium
	 * plugin, nearly always a license that isn't active on the site.
	 */
	update_no_package?: boolean;
}

export interface PluginInfo {
	name: string;
	slug: string;
	version: string;
	author: string;
	author_profile: string;
	requires: string;
	tested: string;
	last_updated: string;
	homepage: string;
}

export interface VulnerabilitySource {
	id: string;
	name: string;
	link: string;
	description: string;
	date: string | null;
}

export interface VulnerabilityImpact {
	cvss?: {
		version: string;
		vector: string;
		score: string;
		severity: string;
	};
	cwe?: Array<{
		cwe: string;
		name: string;
		description: string;
	}>;
}

export interface VulnerabilitySite {
	site_id: string;
	site_name: string;
	version: string;
	suppressed: boolean;
}

export interface Vulnerability {
	uuid: string;
	// Core only: the feed's UUID, shared by all of a version's
	// vulnerabilities. Old ignore entries and backport rules may use it.
	feed_uuid?: string;
	name: string;
	description: string | null;
	operator: {
		max_version: string | null;
		max_operator: string | null;
		unfixed: string;
		closed: string;
	};
	source: VulnerabilitySource[];
	impact: VulnerabilityImpact;
	sites: VulnerabilitySite[];
	// Sites in the affected range that a backport rule marks as not
	// affected. Only present while some site is still affected.
	patched_sites?: VulnerabilitySite[];
	suppressed: boolean;
}

export interface PluginVulnerability {
	plugin: string;
	slug: string;
	plugin_name: string;
	suppressed: boolean;
	vulnerabilities: Vulnerability[];
}

export interface EnrichedVulnerability extends Vulnerability {
	slug: string;
	plugin_name: string;
	plugin_suppressed: boolean;
}

// Vulnerabilities affecting a WordPress core version, as reported by
// GET /api/vulns/core. The wpvulnerability.net core endpoint already scopes
// results to the requested version, so every entry applies to every listed site.
export interface CoreVulnReport {
	version: string;
	vulnerabilities: Vulnerability[];
	suppressed: boolean;
}

export interface EnrichedCoreVulnerability extends Vulnerability {
	core_version: string;
}

export interface MonitorHistory {
	id: number;
	check_id: string;
	domain: string;
	status: string;
	error_code: number;
	first_seen: string;
	last_seen: string;
	count: number;
}

/** One thing the uptime monitor checks; default checks belong to a site. */
/**
 * A rule for new default checks: a site on the server, or whose domain
 * matches the glob, gets its check created paused.
 */
export interface MonitorCheckRule {
	id: string;
	match_type: "server" | "host";
	/** A server ID, or a host glob such as *.staging.* */
	value: string;
	action: "start_paused";
	note?: string;
	created_at: string;
	created_by?: string;
	server_name?: string;
	/** Checks the rule holds paused. */
	paused_checks: number;
}

export interface MonitorCheckRulePayload {
	match_type: "server" | "host";
	value: string;
	note?: string;
	/** Also pause the running default checks the rule matches. */
	pause_existing?: boolean;
}

/** An existing default check a rule matches. */
export interface MonitorCheckRuleMatch {
	check_id: string;
	site_id: string;
	domain: string;
	enabled: boolean;
}

export interface MonitorCheck {
	id: string;
	site_id?: string;
	is_default: boolean;
	type: "http" | "heartbeat";
	name?: string;
	host?: string;
	path: string;
	/** HTTP checks only. */
	expect?: "html" | "json";
	assert_path?: string;
	assert_op?: "equals" | "exists";
	/** JSON value the assert_path must equal. */
	assert_value?: unknown;
	/** Overrides the global cache bypass setting; absent follows it. */
	cache_bypass?: boolean;
	/** Heartbeat checks: expected check-in interval and grace. */
	interval_seconds?: number;
	grace_seconds?: number;
	/** Heartbeat checks: failed check-ins in a row before alerting. */
	fail_threshold?: number;
	/** The rule that started this default check paused, while it still is. */
	paused_by_rule_id?: string;
	/** Heartbeat checks: start of the check-in token, and when it was issued. */
	token_prefix?: string;
	token_created_at?: string;
	/** The check-in token itself, only right after it was issued. */
	token?: string;
	enabled: boolean;
	orphaned_at?: string;
	created_at: string;
	updated_at: string;
	/** The checked host: the site's domain for default checks. */
	domain: string;
	url?: string;
	/** Secret headers sent with the check; values are never returned. */
	secret_headers: MonitorCheckSecret[];
}

/** Body for creating or editing a check; absent fields are kept on edit. */
export interface MonitorCheckPayload {
	/** Create only. */
	type?: "http" | "heartbeat";
	site_id?: string;
	name?: string;
	host?: string;
	path?: string;
	expect?: "html" | "json";
	assert_path?: string;
	assert_op?: "" | "equals" | "exists";
	assert_value?: unknown;
	/** null follows the global setting. */
	cache_bypass?: boolean | null;
	interval_seconds?: number;
	grace_seconds?: number;
	fail_threshold?: number;
}

export interface MonitorCheckTestResult {
	up: boolean;
	message?: string;
	status_code?: number;
	url: string;
	duration_ms: number;
}

export interface MonitorCheckSecret {
	name: string;
	updated_at: string;
	updated_by?: string;
}

export interface MonitorStatus {
	check_id?: string;
	domain: string;
	is_down: boolean;
	failure_count: number;
	/** "waiting" until a new check has been seen up; it can't alert before. */
	current_mode?: "waiting" | "normal" | "investigation" | "alert";
	last_alert_time?: string;
	last_checked: string | null;
	/** When the check runs next; for a heartbeat check, its deadline. */
	next_check_at?: string;
	/** Heartbeat checks: when the job last reported starting. */
	last_started_at?: string;
	status_message?: string;
}

/**
 * Update ledger statuses. "full": the site was brought up to date; "vuln":
 * its vulnerable plugins were updated but other updates remain; "partial":
 * updates remain or an action worked for only some plugins. The rest record
 * plugin management actions.
 */
export type LedgerStatus =
	| "full"
	| "vuln"
	| "partial"
	| "failed"
	| "activated"
	| "deactivated"
	| "deleted"
	| "installed"
	/** A WordPress user created by a user job. */
	| "created"
	/** A wp-config.php setting changed by a job (update type "config"). */
	| "changed"
	/** A change jman found on the site but didn't make itself. */
	| "detected";

export interface SiteUpdateLedgerEntry {
	id: number;
	site_id: string;
	update_type: "core" | "plugin" | "theme" | "user" | "mu-plugin" | "config";
	status: LedgerStatus;
	data_json?: string;
	updated_by: string;
	updated_at: string;
}

export type IgnoreType = "site" | "server" | "plugin" | "vulnerability";

export interface IgnoreEntry {
	id: number;
	type: IgnoreType;
	target: string;
	reason: string;
	negated_site_ids: string[] | null;
	use_for_vuln: boolean;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
}

export interface CreateIgnorePayload {
	type: IgnoreType;
	target: string;
	reason?: string;
	negated_site_ids?: string[];
	use_for_vuln?: boolean;
}

export type UpdateIgnorePayload = Partial<CreateIgnorePayload>;

export type VulnBackportType = "plugin" | "core";

// A vulnerability fixed by a backport release the vulnerability database
// doesn't know about: versions within `branch` that are at least
// `min_version` are not affected.
export interface VulnBackport {
	id: number;
	type: VulnBackportType;
	slug: string;
	vuln_uuid: string;
	branch: string;
	min_version: string;
	reason: string;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
	// Sites whose installed version the rule currently matches.
	matched_sites: number;
}

export interface CreateVulnBackportPayload {
	type: VulnBackportType;
	slug: string;
	vuln_uuid: string;
	branch: string;
	min_version: string;
	reason: string;
}

export interface CreateVulnBackportResponse {
	rule: VulnBackport;
	warnings: string[];
}

export interface EnrichedSite extends Site {
	server: string;
	plugins: Plugin[];
	vulnerabilities: EnrichedVulnerability[];
	coreVulnerabilities: EnrichedCoreVulnerability[];
	monitorStatus?: MonitorStatus;
}

export interface EnrichedPlugin extends PluginInfo {
	shortName: string;
	count: number;
	vulnerabilities: EnrichedVulnerability[];
}

export interface Organization {
	id: number;
	name: string;
	vat_number: string | null;
	info: string | null;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
}

export type ContactType = "Main" | "Technical" | "Billing";

export interface Contact {
	id: number;
	organization_id: number;
	name: string;
	email: string | null;
	phone: string | null;
	type: ContactType;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
}

export interface EnrichedOrganization extends Organization {
	contacts: Contact[];
}

export type AssetType =
	| "Plugin"
	| "Domain"
	| "Hosting Package"
	| "Service Package"
	| "General";
export type BillingFrequency = "Yearly" | "Quarterly" | "Monthly" | "One-time";

export type PaymentMethodType = "Buy" | "Sell";

export interface PaymentMethod {
	id: number;
	name: string;
	type: PaymentMethodType;
	expiry_date: string | null;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
}

export interface CreatePaymentMethodPayload {
	name: string;
	type: PaymentMethodType;
	expiry_date?: string | null;
}

export interface Asset {
	id: number;
	type: AssetType;
	identifier: string | null;
	name: string;
	description: string | null;
	default_price: number | null;
	default_freq: BillingFrequency | null;
	active: boolean;
	payment_method_id: number | null;
	payment_method_name?: string;
	purchase_price: number | null;
	quantity: number;
	next_payment: string | null;
	management_url: string | null;
	management_account: string | null;
	license_key?: string | null;
	usage_count?: number;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
}

export type OrganizationAssetStatus = "active" | "cancelled" | "paused";

export interface OrganizationAsset {
	id: number;
	organization_id: number;
	organization_name?: string;
	site_id: string | null;
	asset_id: number | null;
	asset_name?: string;
	asset_type?: string;
	identifier: string | null;
	price: number;
	billing_freq: BillingFrequency;
	next_billing: string | null;
	last_billed: string | null;
	status: OrganizationAssetStatus;
	description: string | null;
	payment_method_id: number | null;
	payment_method_name?: string;
	asset_purchase_price?: number;
	asset_quantity?: number;
	asset_next_payment?: string | null;
	asset_management_url?: string;
	asset_management_account?: string;
	license_key?: string | null;
	asset_license_key?: string;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
}

export interface AssetPayment {
	id: number;
	organization_asset_id: number;
	amount: number;
	payment_date: string;
	info: string | null;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
}

export interface EnrichedOrganizationAsset extends OrganizationAsset {
	asset?: Asset;
	payments?: AssetPayment[];
}

export type UserLevel = "basic" | "edit" | "execute" | "admin";

export type NoteParentType =
	| "Organization"
	| "Site"
	| "Plugin"
	| "InventoryItem"
	| "Task";

export interface Note {
	id: number;
	parent_type: NoteParentType;
	parent_id: string | number;
	content: string;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
}

export interface AdminUser {
	username: string;
	displayName: string;
	level: UserLevel;
	has2FA: boolean;
}

export interface CreateUserPayload {
	username: string;
	password: string;
	displayName: string;
	level?: UserLevel;
}

export interface UpdateUserPayload {
	displayName?: string;
	level?: UserLevel;
	password?: string;
}

/** The outcome of updating one plugin, or WordPress core ("WordPress"). */
export interface UpdateResult {
	name: string;
	old_version: string;
	new_version: string;
	/**
	 * "Updated", "Up to date", "failed", "Done", "Skipped (locked)" or
	 * "Skipped (requirements)" (the note says what the update needs).
	 */
	status: string;
	error?: string;
	/** Explains a skipped update, e.g. a vulnerability the lock holds back. */
	note?: string;
	/**
	 * What a failed update's output says went wrong (see
	 * failureCauseLabel), with a detail such as what the update needs.
	 */
	cause?: string;
	cause_detail?: string;
}

/**
 * Queue priority of an update job: higher runs first. One site defaults to
 * high, several to normal, the nightly core update to low
 * (docs/update-queue.md).
 */
export type UpdateJobPriority = "low" | "normal" | "high" | "urgent";

export type UpdateJobStatus =
	| "queued"
	| "running"
	/** Ran to completion; individual results may still have failed. */
	| "done"
	/** Couldn't run at all (e.g. site unreachable). */
	| "failed"
	/** jman-api restarted mid-update; the outcome on the site is unknown. */
	| "interrupted";

/** Plugin management job kinds that act on a set of installed plugins. */
export type PluginActionKind =
	| "activate"
	| "deactivate"
	| "delete"
	| "uninstall";

export type UpdateJobKind =
	| "plugins"
	| "core"
	| PluginActionKind
	| "install"
	| UserJobKind
	| "mu_install"
	| "file_mods"
	| "wp_environment"
	| "mail_inventory"
	| "mail_provision";

/** Job kinds that create or delete a WordPress user. */
export type UserJobKind = "user_create" | "user_delete";

/** Payload of plugin update jobs and plugin management jobs. */
export interface PluginsJobPayload {
	plugins: { name: string; old_version: string }[];
	/** Update-locked plugins may get major updates. */
	allow_major?: boolean;
}

/** Payload of core update jobs. */
export interface CoreJobPayload {
	target: "minor" | "major";
	/** A major update may run on an update-locked site. */
	allow_major?: boolean;
}

/** Payload of plugin install jobs. */
export interface InstallJobPayload {
	/** The slug, ZIP URL or uploaded file name. */
	source: string;
	/** Activate after installing. */
	activate?: boolean;
	/** Set when the job updates this installed plugin from a ZIP. */
	plugin?: string;
	/** The plugin's version when a ZIP update was queued. */
	old_version?: string;
	/** The site a ZIP update's files were copied from. */
	from_site?: string;
}

/** One change of a plugin on one site, from the site update ledger. */
export interface PluginHistoryEvent {
	ledger_id: number;
	site_id: string;
	/** Empty for sites jman no longer knows. */
	site_name: string;
	at: string;
	/** The user, "cron", or "detected (agent|ssh)" for outside changes. */
	by: string;
	action:
		| "update"
		| "install"
		| "activate"
		| "deactivate"
		| "delete"
		| "uninstall"
		| string;
	/** Changed outside jman, found by jman-agent or a refresh. */
	detected?: boolean;
	outcome: "success" | "failed" | "skipped" | "unchanged";
	old_version?: string;
	new_version?: string;
	/** The ZIP or slug an install job installed. */
	source?: string;
	note?: string;
	error?: string;
}

/** Whether plugins can be copied off a scanned site now. */
export interface ZipSourceSite {
	ready: boolean;
	/** Why not, in a few words ("2 open findings (high)", "never scanned"). */
	problem?: string;
	/** Open findings that keep plugins from being copied; info isn't one. */
	open_findings: number;
	severity?: ScanSeverity;
	scanned_at?: string;
}

/** GET /plugin-zips/source-sites; sites not listed were never scanned. */
export interface ZipSourceSites {
	scanning_off: boolean;
	sites: Record<string, ZipSourceSite>;
}

/** A plugin ZIP jman-api has checked and holds for a ZIP update. */
export interface StagedPluginZip {
	id: string;
	/** The uploaded file's name, or a name from the URL it came from. */
	filename: string;
	size: number;
	/** The plugin in the ZIP, from its main file's headers. */
	plugin: { slug: string; name: string; version: string };
	created_by: string;
	expires_at: string;
	/** Set when the plugin's files were copied from a site. */
	source_site?: {
		id: string;
		name: string;
		/** The site's latest malware scan, which found nothing. */
		scanned_at: string;
		/** Symlinks and other special files that weren't copied. */
		skipped?: string[];
	};
}

/** Payload of jobs that write a file into wp-content/mu-plugins. */
export interface MuInstallJobPayload {
	/** "bojaco.php" or "compat-<slug>.php". */
	file: string;
	/** The URL jman-api downloaded it from, or "upload <name>". */
	source: string;
	sha256: string;
}

/** Payload of jobs that set DISALLOW_FILE_MODS in wp-config.php. */
export interface WPEnvironmentJobPayload {
	/** The value WP_ENVIRONMENT_TYPE is set to. */
	type: string;
}

export interface FileModsJobPayload {
	/** True stops plugin, theme and core changes from wp-admin. */
	disallow: boolean;
}

/** Payload of user create jobs; the password is never part of it. */
export interface UserCreateJobPayload {
	login: string;
	email: string;
	role: string;
}

/** Payload of user delete jobs. */
export interface UserDeleteJobPayload {
	user_id: number;
	login: string;
	email: string;
	/** Login or email of the user who gets the deleted user's content. */
	reassign?: string;
}

/** Moves a site's mail to the mail router or back; "check" changes nothing. */
export interface MailProvisionJobPayload {
	action: "check" | "switch" | "rollback";
	test_to?: string;
	from?: string;
	batch?: string;
}

/** What a job changes; its type depends on the job's kind. */
export type UpdateJobPayload =
	| { kind: "plugins" | PluginActionKind; payload: PluginsJobPayload }
	| { kind: "core"; payload: CoreJobPayload }
	| { kind: "install"; payload: InstallJobPayload }
	| { kind: "user_create"; payload: UserCreateJobPayload }
	| { kind: "user_delete"; payload: UserDeleteJobPayload }
	| { kind: "mu_install"; payload: MuInstallJobPayload }
	| { kind: "file_mods"; payload: FileModsJobPayload }
	| { kind: "wp_environment"; payload: WPEnvironmentJobPayload }
	/** Only reads how the site sends mail. */
	| { kind: "mail_inventory"; payload: Record<string, never> }
	| { kind: "mail_provision"; payload: MailProvisionJobPayload };

/**
 * A background change on one site: `wp plugin update` for one or more
 * plugins (kind "plugins"), `wp core update`, activating, deactivating,
 * deleting or uninstalling plugins, installing one plugin, creating or
 * deleting a WordPress user, writing a file into mu-plugins, or setting
 * DISALLOW_FILE_MODS or WP_ENVIRONMENT_TYPE.
 */
/** A text diff's state: the check runs on after the job has finished. */
export type TextDiffStatus = "running" | "done" | "interrupted";

/** How one page compared before and after an update. */
export type TextDiffOutcome = "unchanged" | "changed" | "error" | "no_baseline";

export type TextDiffDirection = "added" | "removed";

export interface TextDiffLine {
	kind: "context" | TextDiffDirection;
	text: string;
}

export interface TextDiffHunk {
	lines: TextDiffLine[];
}

export interface TextDiffPage {
	/** The page's path on the site, "/" for the frontpage. */
	path: string;
	/** Empty while the check is running. */
	outcome?: TextDiffOutcome;
	error?: string;
	final_url_before?: string;
	final_url_after?: string;
	hunks?: TextDiffHunk[];
	/** Changed lines left out as noise or by a mute. */
	hidden?: number;
}

/** The visible-text comparison around a plugin, ZIP or core update. */
export interface TextDiff {
	status: TextDiffStatus;
	pages: TextDiffPage[];
}

export interface TextDiffSummary {
	status: TextDiffStatus;
	pages: number;
	changed: number;
	errors: number;
	no_baseline: number;
}

/** An extra page of a site that update jobs compare. */
export interface SiteDiffPage {
	id: number;
	site_id: string;
	path: string;
	created_at: string;
	created_by: string;
}

/** Hides a changed line from a site's later text diffs until it expires. */
export interface TextDiffMute {
	id: number;
	site_id: string;
	path: string;
	direction: TextDiffDirection;
	/** Normalized: digits are "#", month and weekday names "<d>". */
	line: string;
	reason?: string;
	expires_at: string;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
}

/** One wp-cli command an update ran, with everything it printed. */
export interface WPCLICall {
	/** The command's arguments, without jman's global ones. */
	args: string[];
	stdout?: string;
	stderr?: string;
	error?: string;
	duration_ms: number;
}

export type UpdateJob = UpdateJobPayload & {
	id: number;
	site_id: string;
	status: UpdateJobStatus;
	/**
	 * One entry per plugin (one "WordPress" entry for core jobs, one entry
	 * for the installed plugin for install jobs) once finished.
	 */
	results: UpdateResult[];
	/** Core jobs: the refreshed core state once finished. */
	core?: SiteCore;
	/** Only from the single-job endpoint. */
	text_diff?: TextDiff;
	/** Plugin, install and core jobs. */
	text_diff_summary?: TextDiffSummary;
	/** A short message; `calls` has wp-cli's full output. */
	error?: string;
	/**
	 * The wp-cli calls of an update that failed or didn't change a version,
	 * with everything they printed. Only from the single-job endpoint.
	 */
	calls?: WPCLICall[];
	/** The job has `calls`, which lists leave out. */
	has_output?: boolean;
	priority: UpdateJobPriority;
	/** Queued jobs: approximate place in the queue, 1 runs next. */
	position?: number;
	/**
	 * Set when plugin update jobs on the site ran together in one WP-CLI
	 * call: the first job's ID. They share the text diff and wp-cli output.
	 */
	batch_id?: number;
	created_by: string;
	created_at: string;
	started_at?: string;
	finished_at?: string;
};

export interface TwoFactorSetupResponse {
	secret: string;
	uri: string;
}

export interface UserProfile {
	username: string;
	displayName: string;
	level: UserLevel;
	has2FA: boolean;
}

export type TaskType = "one-time" | "repeating" | "dynamic";
export type TaskStatus =
	| "pending"
	| "in_progress"
	| "completed"
	| "skipped"
	| "on_hold"
	| "blocked"
	| "overdue";
export type TaskPriority = "low" | "medium" | "high";

export type DashboardWidgetType =
	| "stats"
	| "tasks"
	| "vulnerabilities"
	| "renewals";

export interface DashboardSettings {
	layout: DashboardWidgetType[];
}

export interface Task {
	id: number;
	type: TaskType;
	status: TaskStatus;
	priority: TaskPriority;
	title: string;
	description: string | null;
	/** UUID; null or omitted when unset. */
	site_id?: string | null;
	/** UUID; null or omitted when unset. */
	server_id?: string | null;
	organization_id: number | null;
	plugin_slug: string | null;
	assigned_to: string | null;
	interval: string | null;
	metadata: string | null;
	due_date: string | null;
	reminder_date: string | null;
	created_at: string;
	updated_at: string;
	created_by: string;
	completed_at: string | null;
	completed_by: string | null;
	/** The task this one was created from when that was completed. */
	previous_task_id?: number | null;
	checklist_total: number;
	checklist_done: number;
	/** Only on a task read on its own (GET /tasks/{id}); omitted when empty. */
	checklist?: TaskChecklistItem[];
	/** Only on a task read on its own; omitted when empty. */
	watchers?: string[];
}

export type TaskChecklistRefType =
	| "site"
	| "server"
	| "plugin"
	| "inventory_item";

export interface TaskChecklistItem {
	id: number;
	task_id: number;
	position: number;
	text: string;
	done: boolean;
	done_by?: string | null;
	done_at?: string | null;
	ref_type?: TaskChecklistRefType;
	ref_id?: string;
	created_at: string;
	created_by: string;
}

/** A checklist item to add. */
export interface NewTaskChecklistItem {
	text: string;
	ref_type?: TaskChecklistRefType;
	ref_id?: string;
}

export interface CreateTaskPayload {
	type?: TaskType;
	status?: TaskStatus;
	priority?: TaskPriority;
	title: string;
	description?: string;
	site_id?: string | null;
	server_id?: string | null;
	organization_id?: number | null;
	plugin_slug?: string | null;
	assigned_to?: string | null;
	interval?: string | null;
	due_date?: string | null;
	reminder_date?: string | null;
	/** Only on create; the checklist has its own endpoints after that. */
	checklist?: NewTaskChecklistItem[];
}

export type UpdateTaskPayload = Partial<Omit<CreateTaskPayload, "checklist">>;

export interface TaskFilters {
	status?: TaskStatus | "";
	priority?: TaskPriority | "";
	assigned_to?: string;
	site_id?: string;
	organization_id?: number;
	server_id?: string;
	search?: string;
}

export interface AgentToken {
	id: number;
	server_id: string;
	server_name: string;
	token_prefix: string;
	description: string | null;
	revoked: boolean;
	last_seen_at: string | null;
	agent_version: string | null;
	created_at: string;
	created_by: string;
}

// A jman CLI token, issued to one device through the browser login.
export interface CliToken {
	id: number;
	username: string;
	device_name: string;
	token_prefix: string;
	created_at: string;
	last_used_at: string;
	// When the token expires unless it is used before then.
	expires_at: string;
	// True for the token the request was made with (never in the web UI).
	current: boolean;
}

export interface CreateAgentTokenPayload {
	server_id: string;
	server_name: string;
	description?: string;
}

// Returned only once, at creation time, in addition to the normal AgentToken fields.
export interface CreatedAgentToken extends AgentToken {
	token: string;
}

export interface TrafficTopEntry {
	key: string;
	count: number;
}

export interface SiteTrafficPeriod {
	period_start: string;
	requests_total: number;
	requests_human: number;
	requests_bot: number;
	// Note: for period=daily/monthly this is the SUM of each finer-grained
	// period's unique-visitor count, which over-counts visitors active
	// across multiple hours/days within the same day/month (true
	// daily/monthly-distinct isn't tracked server-side to avoid retaining
	// raw IPs). Treat as an approximation, not an exact count.
	unique_visitors: number;
	top_pages: TrafficTopEntry[];
	top_referrers: TrafficTopEntry[];
	// Raw connection count per HTTP status code (e.g. "200", "404"),
	// independent of top_pages — every request counts here, including ones
	// excluded from top_pages (non-200 or a WordPress system path).
	status_codes: TrafficTopEntry[];
}

export type ReportColumnType = "text" | "number" | "currency" | "date";

export interface ReportColumn {
	key: string;
	label: string;
	type: ReportColumnType;
}

export type ReportParamType = "daterange" | "enddate" | "select";

export interface ReportParamOption {
	value: string;
	label: string;
}

export interface ReportParamDef {
	key: string;
	type: ReportParamType;
	label: string;
	required: boolean;
	default?: string;
	options?: ReportParamOption[];
}

export interface ReportMeta {
	id: string;
	name: string;
	description: string;
	params: ReportParamDef[];
}

export interface ReportResult {
	columns: ReportColumn[];
	rows: Record<string, string | number | null>[];
}

export type IncidentStatus = "open" | "acknowledged" | "resolved" | "closed";

/**
 * uptime follows a monitor check; security groups a site's scan findings;
 * alert follows an alert from a Prometheus Alertmanager.
 */
export type IncidentType = "uptime" | "security" | "alert";

export interface Incident {
	id: number;
	type: IncidentType;
	check_id: string;
	/** Security incidents only. */
	site_id?: string;
	/**
	 * Security incidents: the worst open finding's severity. Alert
	 * incidents: the alert's (warning or critical).
	 */
	severity?: ScanSeverity | "warning";
	/** Alert incidents only: the alert's name (Alertmanager's alertname). */
	alert_name?: string;
	/** Security incidents only: why it's critical though no finding is. */
	escalation?: string;
	domain: string;
	status: IncidentStatus;
	error_message: string;
	error_code: number;
	down_since: string;
	acknowledged_by?: string | null;
	acknowledged_at?: string | null;
	resolved_by?: string | null;
	resolved_at?: string | null;
	pd_triggered: boolean;
	/** The incident (major incident) the alert was escalated to. */
	major_incident_id?: number;
	created_at: string;
	updated_at: string;
}

export interface IncidentsResponse {
	incidents: Incident[];
	total: number;
	active_count: number;
	active_by_type?: Partial<Record<IncidentType, number>>;
}

// ---------------------------------------------------------------------------
// Incidents: opened by people and worked in jman (major incidents in the
// API; the Incident type above is an alert). See docs/incidents.md.
// ---------------------------------------------------------------------------

export type MajorIncidentStatus = "open" | "monitoring" | "closed";
/** Lowest first: limited reach; one important site or function; many
 * sites or a key function down for clients. */
export type MajorIncidentSeverity = "warning" | "major" | "critical";

export interface MajorIncidentReport {
	summary: string;
	impact: string;
	timeline: string;
	root_cause: string;
	resolution: string;
	follow_ups: string;
}

export interface MajorIncidentMember {
	/** A jman user; Slack-only members have only a Slack user ID. */
	username?: string;
	slack_user_id?: string;
	name: string;
}

export interface MajorIncidentPeriod {
	opened_at: string;
	closed_at?: string;
}

export interface MajorIncident {
	id: number;
	title: string;
	description: string;
	impact: string;
	severity: MajorIncidentSeverity;
	status: MajorIncidentStatus;
	lead: string;
	slack_channel_id?: string;
	report: MajorIncidentReport;
	created_by: string;
	created_at: string;
	updated_at: string;
	members: MajorIncidentMember[];
	periods: MajorIncidentPeriod[];
}

export type MajorIncidentEventKind =
	| "opened"
	| "closed"
	| "update"
	| "slack_message"
	| "status"
	| "severity"
	| "lead"
	| "member"
	| "details"
	| "alert_linked"
	| "alert_unlinked"
	| "nag"
	| "ai_draft"
	| "action";

export interface MajorIncidentEvent {
	id: number;
	incident_id: number;
	kind: MajorIncidentEventKind;
	occurred_at: string;
	recorded_at: string;
	author: string;
	text: string;
	slack_ts?: string;
	data?: Record<string, unknown>;
}

export interface MajorIncidentAccess {
	/** The team and admins: updates, details, status, severity, alerts. */
	write: boolean;
	/** The lead and admins: lead and team, close, reopen, markers, report. */
	manage: boolean;
}

export interface MajorIncidentDetail extends MajorIncident {
	events: MajorIncidentEvent[];
	alerts: Incident[];
	access: MajorIncidentAccess;
	/** Incidents get Slack channels (jman-api has the Slack tokens). */
	slack_enabled: boolean;
	slack_channel_url?: string;
	/** The AI gateway runs agents: drafts can be asked for. */
	ai_enabled: boolean;
	/** Action items, oldest first. */
	actions: MajorIncidentAction[];
}

/** An incident's action item. The assignee is a team member: a jman user
 * (assignee) or a Slack-only member (assignee_slack_user_id). */
export interface MajorIncidentAction {
	id: number;
	incident_id: number;
	text: string;
	assignee?: string;
	assignee_slack_user_id?: string;
	done: boolean;
	done_by?: string;
	done_at?: string;
	created_by: string;
	created_at: string;
	updated_at: string;
}

/** The incident-actions agent's suggestions. */
export interface AIIncidentActions {
	actions: {
		text: string;
		assignee?: string;
		assignee_slack_user_id?: string;
		assignee_name?: string;
		reason: string;
	}[];
}

/** The incident-severity agent's suggestion. */
export interface AIIncidentSeverity {
	severity: MajorIncidentSeverity;
	rationale: string;
	confidence: "low" | "medium" | "high";
}

/** The incident-report agent's draft. */
export interface AIIncidentReportDraft extends MajorIncidentReport {
	/** What the record doesn't establish: check before sending. */
	gaps: string[];
}

/** The incident-summary agent's status summary. */
export interface AIIncidentSummary {
	summary: string;
}

/** A Slack workspace member, for Slack-only team members. */
export interface SlackUser {
	id: string;
	name: string;
	real_name: string;
}

export interface NewMajorIncident {
	title: string;
	description: string;
	impact: string;
	severity: MajorIncidentSeverity;
	lead: string;
	members: string[];
	alert_ids: number[];
	opened_at?: string;
	/** Slack-only team members, by Slack user ID. */
	slack_members: string[];
	/** Invite the whole team to the Slack channel; the lead always is. */
	invite_team: boolean;
}

// ---------------------------------------------------------------------------
// File scan findings (jman-agent) and their triage
// ---------------------------------------------------------------------------

/** info is below low: backups of files that aren't code, and the like. */
export type ScanSeverity = "info" | "low" | "medium" | "high" | "critical";

/**
 * open needs looking at; closed was dismissed or its incident closed;
 * allowlisted has a trusted hash; acknowledged has a trusted path.
 */
export type ScanFindingStatus =
	| "open"
	| "closed"
	| "allowlisted"
	| "acknowledged";

export interface ScanFinding {
	id: number;
	site_id: string;
	engine: string;
	rule: string;
	severity: ScanSeverity;
	path: string;
	sha256?: string;
	snippet?: string;
	detail?: string;
	rule_set_version: string;
	first_seen_at: string;
	last_seen_at: string;
	incident_id?: number;
	status: ScanFindingStatus;
	status_by?: string;
	status_at?: string;
	/**
	 * When the agent found the finding no longer holds (the file was
	 * removed, replaced, chowned, …), and what it found. Nothing is closed
	 * because of it.
	 */
	cleared_at?: string;
	cleared_detail?: string;
	/**
	 * When the snippet and detail were removed (by hand, or once the finding
	 * had been triaged for scanSnippetRetentionDays), and by whom.
	 */
	redacted_at?: string;
	redacted_by?: string;
}

export interface ScanAllowlistEntry {
	id: number;
	sha256: string;
	reason: string;
	site_id: string;
	rule: string;
	path: string;
	snippet?: string;
	removed: boolean;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
}

export interface ScanPathAck {
	id: number;
	site_id: string;
	rule: string;
	path: string;
	reason: string;
	removed: boolean;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
}

// ---------------------------------------------------------------------------
// Managed (host-agnostic) sites and servers from inventory.db
// ---------------------------------------------------------------------------

export type ManagedConnectionType = "ssh" | "agent" | "none";
/** "removed": a SpinupWP site that SpinupWP no longer lists. */
export type ManagedSiteStatus = "active" | "paused" | "archived" | "removed";

export interface ManagedServer {
	id: string;
	provider: string;
	provider_server_id?: string;
	name: string;
	is_logical: boolean;
	ip_address?: string;
	ssh_port: number;
	created_at?: string;
	updated_at?: string;
}

export interface ManagedSite {
	id: string;
	server_id?: string | null;
	server_name?: string;
	provider: string;
	provider_site_id?: string;
	domain: string;
	environment: SiteEnvironment;
	is_wordpress: boolean;
	php_version?: string;
	connection_type: ManagedConnectionType;
	ssh_host: string;
	ssh_port: number;
	ssh_user: string;
	site_path: string;
	can_wp_cli: boolean;
	has_agent: boolean;
	status: ManagedSiteStatus;
	created_at?: string;
	updated_at?: string;
}

export interface ManagedSitePayload {
	domain?: string;
	/** Empty string unassigns the site from its server. */
	server_id?: string;
	provider?: string;
	environment?: SiteEnvironment;
	is_wordpress?: boolean;
	php_version?: string;
	connection_type?: ManagedConnectionType;
	ssh_host?: string;
	ssh_port?: number;
	ssh_user?: string;
	site_path?: string;
	can_wp_cli?: boolean;
	has_agent?: boolean;
	status?: ManagedSiteStatus;
}

export interface BatchSiteError {
	/** Position of the entry in the submitted sites array. */
	index: number;
	domain: string;
	error: string;
}

export interface BatchCreateSitesResult {
	created: ManagedSite[];
	errors: BatchSiteError[];
}

export interface ManagedServerPayload {
	name: string;
	provider?: string;
	is_logical: boolean;
	ip_address?: string;
	ssh_port?: number;
}

export interface TestConnectionResult {
	success: boolean;
	wp_version?: string;
	message?: string;
	error?: string;
	output?: string;
	stderr?: string;
}

export interface SpinupWPSyncResult {
	success: boolean;
	servers: number;
	sites: number;
	message: string;
}

/** A WordPress user of a managed site (not a jman user, see AdminUser). */
export interface SiteUser {
	site_id: string;
	id: number;
	login: string;
	email: string;
	display_name: string;
	/** Comma-separated roles, e.g. "editor,author". */
	roles: string;
	registered: string;
	/**
	 * Posts of any type and status the user authored, which deleting the
	 * user deletes unless they're reassigned; absent if unknown.
	 */
	post_count?: number;
}

/** A site's user counts for the roles that aren't listed. */
export interface SiteUserSummary {
	site_id: string;
	/** Users by excluded role (subscriber, customer). */
	excluded_counts: Record<string, number>;
	/** The site has more users than were listed. */
	truncated?: boolean;
	updated_at: string;
}

/** One site's users, from GET /api/sites/{id}/users. */
export interface SiteUserList {
	users: SiteUser[];
	excluded_counts: Record<string, number>;
	truncated?: boolean;
	/** "" if the users were never read. */
	updated_at: string;
}

// ─── Vulnerability exposures (GET /api/vulns/exposures) ─────────────────────

export type VulnExposureKind = "plugin" | "core";
export type VulnFixState = "fix_available" | "no_fix";
export type VulnMuteStatus = "active" | "needs_review" | "lifted";

/** One site running a vulnerable version of a plugin or of core. */
export interface VulnExposure {
	id: number;
	kind: VulnExposureKind;
	slug: string;
	site_id: string;
	version: string;
	vuln_uuids: string[];
	max_cvss: number | null;
	fix_state: VulnFixState;
	/** Lowest version fixing every vulnerability; fix-available only. */
	fixed_in?: string;
	/** No-fix only: a newer version outside every affected range. */
	possible_fix_version?: string;
	fix_available_since: string | null;
	first_seen_at: string;
	last_seen_at: string;
	resolved_at: string | null;
}

/** Accepted risk of one plugin (or core) exposure on one site. */
export interface VulnMute {
	id: number;
	kind: VulnExposureKind;
	slug: string;
	site_id: string;
	reason: string;
	status: VulnMuteStatus;
	fix_state_at_mute: VulnFixState;
	vuln_uuids_at_mute: string[];
	possible_fix_at_mute?: string;
	review_at: string;
	lifted_at: string | null;
	lifted_reason?: string;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
	/** Set in GET /api/vulns/mutes. */
	site_name?: string;
	name?: string;
	version?: string;
}

export interface VulnExposureSite extends VulnExposure {
	site_name: string;
	due_at: string | null;
	/** Past due; a muted site never counts toward overdue totals. */
	overdue: boolean;
	mute?: VulnMute;
}

export interface VulnExposureVuln {
	uuid: string;
	name: string;
	cvss: number | null;
	fixed_in?: string;
	unfixed: boolean;
	link?: string;
}

/** A vulnerable plugin, or core version, with its exposed sites. */
export interface VulnExposureGroup {
	kind: VulnExposureKind;
	slug: string;
	/** Core groups only. */
	version?: string;
	name: string;
	closed: boolean;
	closed_reason?: string;
	closed_date?: string;
	last_updated?: string;
	max_cvss: number | null;
	fix_available_count: number;
	no_fix_count: number;
	/** Unmuted overdue sites. */
	overdue_count: number;
	muted_count: number;
	vulnerabilities: VulnExposureVuln[];
	sites: VulnExposureSite[];
}

export interface VulnExposureSummary {
	groups: number;
	exposures: number;
	overdue: number;
	no_fix: number;
	muted: number;
	needs_review: number;
}

// --- AI gateway (see docs/ai-gateway.md) ---

export type AIRunStatus =
	| "queued"
	| "running"
	| "succeeded"
	| "failed"
	| "refused"
	| "canceled";

export interface AIStatus {
	enabled: boolean;
	/** Canned answers instead of the Claude API (local development). */
	fake: boolean;
	reason?: string;
	daily_budget_usd: number;
	spent_today_usd: number;
}

export interface AIRun<Output = unknown> {
	id: string;
	agent: string;
	agent_version: string;
	model: string;
	status: AIRunStatus;
	input: unknown;
	/** Sent through the Message Batches API. */
	batch: boolean;
	batch_id?: string;
	output?: Output;
	error?: string;
	refusal_category?: string;
	reused_from?: string;
	turns: number;
	cost_micros: number;
	requested_by: string;
	trigger: "api" | "schedule";
	created_at: string;
	started_at?: string;
	finished_at?: string;
}

export type AIVulnPriority = "P1" | "P2" | "P3" | "P4";

export type AIVulnAction =
	| "update_now"
	| "update_this_week"
	| "remove_plugin"
	| "mute_candidate"
	| "investigate";

/** The vuln-rank agent's ranking of one exposure group. */
export interface AIVulnRank {
	/** "plugin:<slug>" or "core:<version>". */
	key: string;
	rank: number;
	priority: AIVulnPriority;
	score: number;
	action: AIVulnAction;
	rationale: string;
	confidence: "low" | "medium" | "high";
}

export interface AIVulnRanking {
	rankings: AIVulnRank[];
	unranked?: string[];
}

// --- Asset inventory (docs/inventory.md) ---

export type InventoryItemType = "server" | "domain" | (string & {});
export type InventoryItemOrigin = "manual" | "provider";
export type InventoryItemStatus = "active" | "removed";

export interface InventoryItemLink {
	id: number;
	item_id: string;
	provider: string;
	provider_type: string;
	provider_id: string;
	created_at: string;
}

export interface InventoryItem {
	id: string;
	type: InventoryItemType;
	name: string;
	origin: InventoryItemOrigin;
	status: InventoryItemStatus;
	description: string;
	tags: string[];
	/** Free-form manual fields; no secrets, at most usernames. */
	details: Record<string, unknown>;
	/**
	 * Latest snapshot from each linked API, keyed by provider name
	 * ({"spinupwp": {...}, "hetzner": {...}}); read-only, written by syncs.
	 */
	provider_data: Record<string, Record<string, unknown>>;
	site_id?: string | null;
	server_id?: string | null;
	links?: InventoryItemLink[];
	/**
	 * A domain item's registry lookup, once it has been looked up under its
	 * current name (in the list and the item responses).
	 */
	domain_lookup?: InventoryDomainLookup;
	created_at: string;
	created_by: string;
	updated_at: string;
	updated_by: string;
}

export interface InventoryItemPayload {
	type: InventoryItemType;
	name: string;
	description?: string;
	tags?: string[];
	details?: Record<string, unknown>;
	site_id?: string | null;
	server_id?: string | null;
}

export interface InventoryDetailField {
	key: string;
	/** "text" or "list" (comma-separated input, stored as a JSON array). */
	kind: "text" | "list";
	hint?: string;
}

export interface InventoryTypeInfo {
	type: InventoryItemType;
	/** The type's details template, in display order. */
	detail_fields: InventoryDetailField[];
}

/**
 * What a domain item's registry publishes (RDAP, with WHOIS for what RDAP
 * leaves out). Empty fields are not published by the registry.
 */
export interface InventoryDomainLookup {
	item_id: string;
	/** The name that was looked up. */
	domain: string;
	nameservers: string[];
	registrar: string;
	expires_at?: string;
	/** "rdap", "whois" or "rdap+whois"; "" before the first success. */
	source: string;
	/** Why the last lookup failed; the data is then from last_success_at. */
	error?: string;
	checked_at: string;
	last_success_at?: string;
}

export interface InventoryItemResponse extends InventoryItem {
	/** Other items matching type+name that the link/dismiss prompt offers. */
	matches?: InventoryItem[];
}

export interface InventoryLinkPayload {
	provider: string;
	provider_type: string;
	provider_id: string;
}

export interface InventorySyncResult {
	provider: string;
	fetched: number;
	created: number;
	updated: number;
	links_added: number;
	links_removed: number;
	removed: number;
	skipped?: boolean;
}

/** How to read a domain import CSV (POST /api/inventory/import). */
export interface InventoryImportOptions {
	/** Header of the domain column; the first column when empty. */
	domain_column?: string;
	/** Column header → details key; "" skips the column. Unlisted columns keep their header. */
	columns?: Record<string, string>;
	/** Replace existing details values that differ; otherwise they are conflicts. */
	overwrite?: boolean;
}

export type InventoryImportAction = "create" | "update" | "unchanged" | "skip";

export interface InventoryImportConflict {
	key: string;
	existing: string;
	imported: string;
	/** True when two rows of the file disagree (existing is the earlier row's). */
	in_file?: boolean;
}

export interface InventoryImportRow {
	lines: number[];
	raw: string;
	domain?: string;
	action: InventoryImportAction;
	reason?: string;
	item_id?: string;
	details?: Record<string, unknown>;
	changes?: string[];
	conflicts?: InventoryImportConflict[];
}

export interface InventoryImportResult {
	headers: string[];
	domain_column: string;
	rows: InventoryImportRow[];
	summary: {
		create: number;
		update: number;
		unchanged: number;
		skip: number;
		conflicts: number;
	};
	dry_run: boolean;
	created: number;
	updated: number;
}

// On-call and paging (docs/paging.md).
export interface OnCallRotation {
	users: string[];
	start: string;
	handoff_time: string;
	timezone: string;
	shift_days: number;
}

export interface PagingStep {
	after_minutes: number;
	target: "oncall" | "backup" | "everyone";
}

export interface PagingPolicy {
	steps: PagingStep[];
	repeat_minutes: number;
}

export interface OnCallOverride {
	id: number;
	username: string;
	starts_at: string;
	ends_at: string;
	note: string;
	created_by: string;
	created_at: string;
}

export interface OnCallShift {
	username: string;
	start: string;
	end: string;
	override: boolean;
}

export interface OnCallUser {
	username: string;
	display_name: string;
	has_phone: boolean;
}

export interface OnCallState {
	mode: string;
	provider: string;
	callback_path: string;
	rotation: OnCallRotation;
	policy: PagingPolicy;
	overrides: OnCallOverride[];
	shifts: OnCallShift[];
	now: { oncall: string; override: boolean; backup: string };
	users: OnCallUser[];
	my_phone: string;
}

export interface PageNotification {
	id: number;
	page_id: number;
	step: number;
	username: string;
	phone: string;
	provider: string;
	provider_id: string;
	status: string;
	detail: string;
	created_at: string;
	updated_at: string;
}

export interface PagingPage {
	id: number;
	incident_id: number;
	simulated: boolean;
	kind: string;
	subject: string;
	summary: string;
	status: "triggered" | "acked" | "resolved";
	step: number;
	next_step_at?: string;
	triggered_at: string;
	acked_by: string;
	acked_via: string;
	acked_at?: string;
	resolved_by: string;
	resolved_at?: string;
	created_by: string;
	notifications?: PageNotification[];
}

// ---------------------------------------------------------------------------
// How sites send mail: GET /mail-overview (docs/API_SPECS.md).
// ---------------------------------------------------------------------------

/** What the mail router does with mail from a sender found on a site. */
export type MailSenderOutcome =
	| "kept"
	| "unlisted"
	| "default"
	| "replaced"
	| "rejected"
	| "staging";

export interface SiteMailSenderUse {
	source: string;
	address: string;
	outcome?: MailSenderOutcome;
}

export interface SiteMailRouterState {
	domains: string[] | null;
	default_from: string;
	policy: string;
	environment: string;
	has_key: boolean;
	disabled: boolean;
}

export interface SiteMailOverview {
	site_id: string;
	domain: string;
	server_name?: string;
	environment: string;
	/** "router", "wordpress", a mail plugin's slug, or "" when not read. */
	sends_with: string;
	provider?: string;
	default_from?: string;
	/** Why the site needs a manual move to the router. */
	blockers?: string[];
	problems?: string[];
	notes?: string[];
	mail_plugins?: string[];
	two_factor_plugins?: string[];
	senders?: SiteMailSenderUse[];
	router?: SiteMailRouterState;
	moved?: { replaced: string[] | null; switched_at: string };
	read_at: string | null;
	error?: string;
}

export interface MailRouterDomain {
	domain: string;
	provider: string;
	active: boolean;
	verified: boolean;
	/** Every site may send from it; `sites` counts those that list it. */
	shared: boolean;
	sites: number;
}

export interface MailOverview {
	router_error?: string;
	domains: MailRouterDomain[];
	sites: SiteMailOverview[];
	problems: { site_id: string; name: string; problems: string[] }[];
}
