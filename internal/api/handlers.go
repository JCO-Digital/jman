package api

import (
	"net/http"

	"github.com/JCO-Digital/jman/internal/config"
)

// RegisterHandlers registers all API routes to the provided mux.
// Authentication is mandatory: all data endpoints are protected by JWT middleware,
// while health and login endpoints remain public.
func RegisterHandlers(mux *http.ServeMux, version string, usersCfg config.UsersConfig, behindProxy bool) {
	limiter := NewLoginRateLimiter(behindProxy)

	// --- Public routes (no auth required) ---
	mux.HandleFunc("GET /api/health", HealthHandler(version))
	mux.HandleFunc("POST /api/auth/login", LoginHandler(&usersCfg, limiter))
	mux.HandleFunc("POST /api/auth/refresh", RefreshHandler(&usersCfg))
	mux.HandleFunc("POST /api/auth/logout", LogoutHandler)
	mux.HandleFunc("POST /api/cli/token", CLITokenHandler(&usersCfg, limiter))
	// Heartbeat check-ins authenticate with their check's token. They get a
	// limiter of their own so invalid check-ins can't lock out logins.
	checkInLimiter := NewLoginRateLimiter(behindProxy)
	mux.HandleFunc("POST /api/checkin", CheckInHandler(checkInLimiter))
	mux.HandleFunc("POST /api/checkin/{signal}", CheckInHandler(checkInLimiter))
	mux.HandleFunc("POST /api/alerts/alertmanager", AlertmanagerHandler(checkInLimiter))

	// --- Protected routes (JWT required with level check) ---
	basic := func(h http.HandlerFunc) http.Handler {
		return AuthMiddleware(&usersCfg, RequireLevel(config.LevelBasic)(h))
	}
	edit := func(h http.HandlerFunc) http.Handler {
		return AuthMiddleware(&usersCfg, RequireLevel(config.LevelEdit)(h))
	}
	admin := func(h http.HandlerFunc) http.Handler {
		return AuthMiddleware(&usersCfg, RequireLevel(config.LevelAdmin)(h))
	}
	execute := func(h http.HandlerFunc) http.Handler {
		return AuthMiddleware(&usersCfg, RequireLevel(config.LevelExecute)(h))
	}
	// --- jman CLI ---
	mux.Handle("POST /api/cli/authorize", basic(CLIAuthorizeHandler))
	mux.Handle("GET /api/cli/tokens", basic(ListCLITokensHandler))
	mux.Handle("DELETE /api/cli/tokens/{id}", basic(DeleteCLITokenHandler))
	mux.Handle("DELETE /api/cli/token", basic(RevokeCurrentCLITokenHandler))
	mux.Handle("GET /api/cli/snapshot", basic(CLISnapshotHandler))
	mux.Handle("POST /api/refresh", execute(RefreshDataHandler))

	mux.Handle("GET /api/plugins", basic(PluginsHandler))
	mux.Handle("GET /api/plugininfo", basic(PluginInfoHandler))
	// WordPress users of the managed sites; /api/users is jman's own.
	mux.Handle("GET /api/site-users", basic(SiteUsersHandler))
	mux.Handle("GET /api/servers", basic(ServersHandler))
	mux.Handle("POST /api/servers", edit(CreateServerHandler))
	mux.Handle("DELETE /api/servers/{id}", edit(DeleteServerHandler))

	mux.Handle("GET /api/sites", basic(SitesHandler))
	mux.Handle("POST /api/sites", edit(CreateSiteHandler))
	mux.Handle("POST /api/sites/batch", edit(BatchCreateSitesHandler))
	mux.Handle("GET /api/sites/{id}", basic(GetSiteHandler))
	mux.Handle("PUT /api/sites/{id}", edit(UpdateSiteHandler))
	mux.Handle("DELETE /api/sites/{id}", edit(DeleteSiteHandler))
	mux.Handle("POST /api/sites/{id}/test-connection", execute(TestSiteConnectionHandler))
	mux.Handle("POST /api/providers/spinupwp/sync", edit(SyncSpinupWPHandler))

	mux.Handle("GET /api/vulns", basic(VulnsHandler))
	mux.Handle("GET /api/vulns/core", basic(CoreVulnsHandler))
	mux.Handle("GET /api/vulns/exposures", basic(ListVulnExposuresHandler))
	mux.Handle("GET /api/vulns/exposures/summary", basic(VulnExposureSummaryHandler))
	mux.Handle("GET /api/vulns/mutes", basic(ListVulnMutesHandler))
	mux.Handle("POST /api/vulns/mutes", execute(MuteVulnExposureHandler))
	mux.Handle("POST /api/vulns/mutes/{id}/confirm", execute(ConfirmVulnMuteHandler))
	mux.Handle("DELETE /api/vulns/mutes/{id}", execute(UnmuteVulnHandler))

	// --- Agent routes (X-Agent-Token auth, not JWT) ---
	mux.Handle("GET /api/agent/manifest", AgentAuthMiddleware(AgentManifestHandler))
	mux.Handle("POST /api/agent/report", AgentAuthMiddleware(AgentReportHandler))
	mux.Handle("GET /api/agent/core-checksums", AgentAuthMiddleware(AgentCoreChecksumsHandler))
	mux.Handle("GET /api/agent/plugin-checksums", AgentAuthMiddleware(AgentPluginChecksumsHandler))

	// --- Agent token management (JWT, admin level) ---
	mux.Handle("GET /api/agent-tokens", admin(ListAgentTokensHandler))
	mux.Handle("POST /api/agent-tokens", admin(CreateAgentTokenHandler))
	mux.Handle("DELETE /api/agent-tokens/{id}", admin(RevokeAgentTokenHandler))

	// --- User Management ---
	mux.Handle("GET /api/users", basic(ListUsersHandler(&usersCfg)))
	mux.Handle("POST /api/users", admin(CreateUserHandler(&usersCfg)))
	mux.Handle("PATCH /api/users/{username}", admin(UpdateUserHandler(&usersCfg)))
	mux.Handle("DELETE /api/users/{username}", admin(DeleteUserHandler(&usersCfg)))

	// --- User Self-Service ---
	mux.Handle("GET /api/user/profile", basic(GetProfileHandler(&usersCfg)))
	mux.Handle("PATCH /api/user/profile", basic(UpdateProfileHandler(&usersCfg)))
	mux.Handle("POST /api/user/password", basic(ChangePasswordHandler(&usersCfg, limiter)))
	mux.Handle("POST /api/user/2fa/setup", basic(Setup2FAHandler(&usersCfg)))
	mux.Handle("POST /api/user/2fa/activate", basic(Activate2FAHandler(&usersCfg, limiter)))
	mux.Handle("POST /api/user/2fa/deactivate", basic(Deactivate2FAHandler(&usersCfg, limiter)))

	// --- Monitoring routes ---
	mux.Handle("GET /api/monitor/history", basic(MonitorHistoryHandler))
	mux.Handle("GET /api/monitor/status", basic(MonitorStatusHandler))
	mux.Handle("GET /api/monitor/checks", basic(ListMonitorChecksHandler))
	mux.Handle("POST /api/monitor/checks", edit(CreateMonitorCheckHandler))
	mux.Handle("POST /api/monitor/checks/test", edit(TestMonitorCheckHandler))
	mux.Handle("GET /api/monitor/checks/{id}", basic(GetMonitorCheckHandler))
	mux.Handle("PATCH /api/monitor/checks/{id}", edit(UpdateMonitorCheckHandler))
	mux.Handle("DELETE /api/monitor/checks/{id}", edit(DeleteMonitorCheckHandler))
	mux.Handle("POST /api/monitor/checks/{id}/pause", edit(PauseMonitorCheckHandler))
	mux.Handle("POST /api/monitor/checks/{id}/resume", edit(ResumeMonitorCheckHandler))
	mux.Handle("POST /api/monitor/checks/{id}/reset", edit(ResetMonitorCheckHandler))
	mux.Handle("POST /api/monitor/checks/{id}/token", edit(IssueMonitorCheckTokenHandler))
	mux.Handle("PUT /api/monitor/checks/{id}/secrets/{header}", edit(SetMonitorCheckSecretHandler))
	mux.Handle("DELETE /api/monitor/checks/{id}/secrets/{header}", edit(DeleteMonitorCheckSecretHandler))
	mux.Handle("GET /api/monitor/rules", basic(ListMonitorCheckRulesHandler))
	mux.Handle("POST /api/monitor/rules", edit(CreateMonitorCheckRuleHandler))
	mux.Handle("POST /api/monitor/rules/preview", edit(PreviewMonitorCheckRuleHandler))
	mux.Handle("DELETE /api/monitor/rules/{id}", edit(DeleteMonitorCheckRuleHandler))

	// --- Incident routes ---
	mux.Handle("GET /api/scan/findings", basic(ListScanFindingsHandler))
	mux.Handle("GET /api/scan/sites", basic(ListSiteScansHandler))
	mux.Handle("POST /api/scan/findings/close", execute(CloseScanFindingsHandler))
	mux.Handle("POST /api/scan/findings/redact", execute(RedactScanFindingsHandler))
	mux.Handle("GET /api/scan/allowlist", basic(ListScanAllowlistHandler))
	mux.Handle("POST /api/scan/allowlist", execute(AddScanAllowlistHandler))
	mux.Handle("DELETE /api/scan/allowlist/{id}", execute(RemoveScanAllowlistHandler))
	mux.Handle("GET /api/scan/acks", basic(ListScanPathAcksHandler))
	mux.Handle("POST /api/scan/acks", execute(AddScanPathAcksHandler))
	mux.Handle("DELETE /api/scan/acks/{id}", execute(RemoveScanPathAckHandler))
	mux.Handle("GET /api/incidents", basic(ListIncidentsHandler))
	mux.Handle("POST /api/incidents/{id}/acknowledge", basic(AcknowledgeIncidentHandler))
	mux.Handle("POST /api/incidents/{id}/close", basic(CloseIncidentHandler))
	mux.Handle("POST /api/incidents/{id}/pause", edit(PauseIncidentCheckHandler))

	// --- Major incidents (the UI's incidents; docs/incidents.md) ---
	// Each handler checks the user against the incident's team.
	mux.Handle("GET /api/major-incidents", basic(ListMajorIncidentsHandler))
	mux.Handle("POST /api/major-incidents", edit(CreateMajorIncidentHandler(&usersCfg)))
	mux.Handle("GET /api/major-incidents/{id}", basic(GetMajorIncidentHandler))
	mux.Handle("PATCH /api/major-incidents/{id}", basic(UpdateMajorIncidentHandler(&usersCfg)))
	mux.Handle("POST /api/major-incidents/{id}/events", basic(AddMajorIncidentUpdateHandler))
	mux.Handle("PATCH /api/major-incidents/{id}/events/{eventId}", basic(EditMajorIncidentEventHandler))
	mux.Handle("POST /api/major-incidents/{id}/alerts", basic(LinkMajorIncidentAlertHandler))
	mux.Handle("DELETE /api/major-incidents/{id}/alerts/{alertId}", basic(UnlinkMajorIncidentAlertHandler))
	mux.Handle("POST /api/major-incidents/{id}/close", basic(CloseMajorIncidentHandler))
	mux.Handle("POST /api/major-incidents/{id}/reopen", basic(ReopenMajorIncidentHandler))
	mux.Handle("PUT /api/major-incidents/{id}/report", basic(UpdateMajorIncidentReportHandler))
	mux.Handle("POST /api/major-incidents/{id}/slack-channel", basic(CreateMajorIncidentSlackChannelHandler))
	mux.Handle("POST /api/major-incidents/severity-suggestion", edit(SuggestMajorIncidentSeverityHandler))
	mux.Handle("POST /api/major-incidents/{id}/report-draft", basic(DraftMajorIncidentReportHandler))
	mux.Handle("POST /api/major-incidents/{id}/summary-draft", basic(DraftMajorIncidentSummaryHandler))
	mux.Handle("POST /api/major-incidents/{id}/summary", basic(PostMajorIncidentSummaryHandler))
	mux.Handle("GET /api/major-incidents/ai-runs/{runId}", basic(GetMajorIncidentAIRunHandler))
	mux.Handle("POST /api/major-incidents/{id}/actions", basic(AddMajorIncidentActionHandler))
	mux.Handle("PATCH /api/major-incidents/{id}/actions/{actionId}", basic(UpdateMajorIncidentActionHandler))
	mux.Handle("DELETE /api/major-incidents/{id}/actions/{actionId}", basic(DeleteMajorIncidentActionHandler))
	mux.Handle("POST /api/major-incidents/{id}/actions-draft", basic(DraftMajorIncidentActionsHandler))
	mux.Handle("GET /api/slack/users", basic(SlackUsersHandler))

	// --- On-call and paging routes (docs/paging.md) ---
	mux.Handle("GET /api/oncall", basic(GetOnCallHandler(&usersCfg)))
	mux.Handle("PUT /api/oncall/rotation", admin(SetOnCallRotationHandler(&usersCfg)))
	mux.Handle("PUT /api/oncall/policy", admin(SetPagingPolicyHandler))
	mux.Handle("POST /api/oncall/overrides", edit(CreateOnCallOverrideHandler(&usersCfg)))
	mux.Handle("DELETE /api/oncall/overrides/{id}", edit(DeleteOnCallOverrideHandler))
	mux.Handle("PUT /api/oncall/phone", basic(SetMyPhoneHandler))
	mux.Handle("POST /api/oncall/test-call", basic(TestCallHandler))
	mux.Handle("GET /api/paging/pages", admin(ListPagesHandler))
	mux.Handle("GET /api/paging/pages/{id}", admin(GetPageHandler))
	mux.Handle("POST /api/paging/simulate", admin(SimulateAlertHandler))
	mux.Handle("POST /api/paging/pages/{id}/ack", admin(AckPageHandler))
	mux.Handle("POST /api/paging/pages/{id}/resolve", admin(ResolvePageHandler))
	mux.Handle("POST /api/paging/notifications/{id}/keypress", admin(FakeKeypressHandler))
	// Sinch signs its callbacks; there is no user.
	mux.HandleFunc("POST "+SinchCallbackPath, SinchCallbackHandler)

	// --- AI gateway (advisory agents; see docs/ai-gateway.md) ---
	mux.Handle("GET /api/ai/status", basic(AIStatusHandler))
	mux.Handle("GET /api/ai/agents", basic(ListAIAgentsHandler))
	mux.Handle("POST /api/ai/agents/{name}/runs", execute(CreateAIRunHandler))
	mux.Handle("GET /api/ai/runs", basic(ListAIRunsHandler))
	mux.Handle("GET /api/ai/runs/{id}", basic(GetAIRunHandler))
	mux.Handle("POST /api/ai/runs/{id}/cancel", execute(CancelAIRunHandler))

	// --- Ignore routes ---
	mux.Handle("GET /api/ignore", basic(ListIgnoreEntriesHandler))
	mux.Handle("POST /api/ignore", edit(CreateIgnoreEntryHandler))
	mux.Handle("PATCH /api/ignore/{id}", edit(UpdateIgnoreEntryHandler))
	mux.Handle("DELETE /api/ignore/{id}", edit(DeleteIgnoreEntryHandler))

	// --- Vulnerability backport routes ---
	mux.Handle("GET /api/vuln-backports", basic(ListVulnBackportsHandler))
	mux.Handle("POST /api/vuln-backports", edit(CreateVulnBackportHandler))
	mux.Handle("DELETE /api/vuln-backports/{id}", edit(DeleteVulnBackportHandler))

	// --- Organization & Contact routes ---
	mux.Handle("GET /api/organizations", basic(ListOrganizationsHandler))
	mux.Handle("POST /api/organizations", edit(CreateOrganizationHandler))
	mux.Handle("GET /api/organizations/{id}", basic(GetOrganizationHandler))
	mux.Handle("PATCH /api/organizations/{id}", edit(UpdateOrganizationHandler))
	mux.Handle("DELETE /api/organizations/{id}", edit(DeleteOrganizationHandler))
	mux.Handle("GET /api/organizations/{id}/contacts", basic(ListContactsHandler))
	mux.Handle("GET /api/organizations/{id}/sites", basic(ListOrganizationSitesHandler))
	mux.Handle("POST /api/contacts", edit(CreateContactHandler))
	mux.Handle("PATCH /api/contacts/{id}", edit(UpdateContactHandler))
	mux.Handle("DELETE /api/contacts/{id}", edit(DeleteContactHandler))

	// --- Payment Method routes ---
	mux.Handle("GET /api/billing/payment-methods", basic(ListPaymentMethodsHandler))
	mux.Handle("POST /api/billing/payment-methods", edit(CreatePaymentMethodHandler))
	mux.Handle("GET /api/billing/payment-methods/{id}", basic(GetPaymentMethodHandler))
	mux.Handle("PATCH /api/billing/payment-methods/{id}", edit(UpdatePaymentMethodHandler))
	mux.Handle("DELETE /api/billing/payment-methods/{id}", edit(DeletePaymentMethodHandler))

	// --- Asset routes ---
	mux.Handle("GET /api/billing/assets", basic(ListAssetsHandler))
	mux.Handle("POST /api/billing/assets", edit(CreateAssetHandler))
	mux.Handle("GET /api/billing/assets/{id}", basic(GetAssetHandler))
	mux.Handle("PATCH /api/billing/assets/{id}", edit(UpdateAssetHandler))
	mux.Handle("DELETE /api/billing/assets/{id}", edit(DeleteAssetHandler))
	mux.Handle("GET /api/billing/organization-assets", basic(ListAllOrganizationAssetsHandler))
	mux.Handle("GET /api/organizations/{id}/assets", basic(ListOrganizationAssetsHandler))
	mux.Handle("POST /api/organizations/{id}/assets", edit(CreateOrganizationAssetHandler))
	mux.Handle("GET /api/billing/organization-assets/{id}", basic(GetOrganizationAssetHandler))
	mux.Handle("PATCH /api/billing/organization-assets/{id}", edit(UpdateOrganizationAssetHandler))
	mux.Handle("DELETE /api/billing/organization-assets/{id}", edit(DeleteOrganizationAssetHandler))
	mux.Handle("GET /api/billing/organization-assets/{id}/payments", basic(ListAssetPaymentsHandler))
	mux.Handle("POST /api/billing/organization-assets/{id}/payments", edit(CreateAssetPaymentHandler))
	mux.Handle("DELETE /api/billing/asset-payments/{id}", edit(DeleteAssetPaymentHandler))

	// --- Inventory (asset registry) routes ---
	mux.Handle("GET /api/inventory/types", basic(ListInventoryTypesHandler))
	mux.Handle("GET /api/inventory/providers", basic(ListInventoryProvidersHandler))
	mux.Handle("GET /api/inventory/items", basic(ListInventoryItemsHandler))
	mux.Handle("POST /api/inventory/items", edit(CreateInventoryItemHandler))
	mux.Handle("GET /api/inventory/items/{id}", basic(GetInventoryItemHandler))
	mux.Handle("PATCH /api/inventory/items/{id}", edit(UpdateInventoryItemHandler))
	mux.Handle("DELETE /api/inventory/items/{id}", edit(DeleteInventoryItemHandler))
	mux.Handle("POST /api/inventory/items/{id}/links", edit(LinkInventoryItemHandler))
	mux.Handle("DELETE /api/inventory/items/{id}/links/{provider}/{providerType}/{providerId}", edit(UnlinkInventoryItemHandler))
	mux.Handle("POST /api/inventory/items/{id}/dismiss", edit(DismissInventoryLinkMatchHandler))
	mux.Handle("POST /api/inventory/items/{id}/lookup", edit(LookupInventoryDomainHandler))
	mux.Handle("POST /api/inventory/sync/{provider}", edit(SyncInventoryProviderHandler))
	mux.Handle("POST /api/inventory/import", edit(ImportInventoryDomainsHandler))

	// --- Site linking routes ---
	mux.Handle("GET /api/sites/{id}/traffic", basic(SiteTrafficHandler))
	mux.Handle("GET /api/sites/{id}/organization", basic(GetSiteOrganizationHandler))
	mux.Handle("POST /api/sites/{id}/link", edit(LinkSiteHandler))
	mux.Handle("DELETE /api/sites/{id}/link", edit(UnlinkSiteHandler))
	mux.Handle("PATCH /api/sites/{id}/environment", edit(SetSiteEnvironmentHandler))
	// Environment links and tiers (docs/site-environments-tiers.md).
	mux.Handle("PUT /api/sites/{id}/production-site", edit(SetSiteProductionLinkHandler))
	mux.Handle("DELETE /api/sites/{id}/production-site", edit(DeleteSiteProductionLinkHandler))
	mux.Handle("PUT /api/sites/{id}/tier", edit(SetSiteTierHandler))
	mux.Handle("PUT /api/sites/{id}/core-update-policy", edit(SetSiteCoreUpdatePolicyHandler))
	mux.Handle("PUT /api/sites/{id}/plugin-update-policy", edit(SetSitePluginUpdatePolicyHandler))
	mux.Handle("GET /api/nightly-core-updates", basic(NightlyCoreUpdatesHandler))
	mux.Handle("GET /api/site-tiers", basic(ListSiteTiersHandler))

	// --- Plugin update routes ---
	mux.Handle("GET /api/sites/{id}/plugin-updates", execute(SitePluginUpdatesHandler))
	mux.Handle("POST /api/plugin-update-jobs", execute(CreatePluginUpdateJobsHandler))
	// The plugin-update-jobs list/get routes predate core jobs; they return
	// the same jobs as update-jobs.
	mux.Handle("GET /api/plugin-update-jobs", basic(ListUpdateJobsHandler))
	mux.Handle("GET /api/plugin-update-jobs/{id}", basic(GetUpdateJobHandler))

	// --- Background update jobs (plugins and core) ---
	mux.Handle("GET /api/update-jobs", basic(ListUpdateJobsHandler))
	mux.Handle("GET /api/update-jobs/text-diffs", basic(ListTextDiffJobsHandler))
	mux.Handle("GET /api/update-jobs/{id}", basic(GetUpdateJobHandler))
	mux.Handle("PATCH /api/update-jobs/{id}", execute(SetUpdateJobPriorityHandler))

	// Update text diff: extra pages per site and mutes (docs/update-text-diff.md).
	mux.Handle("GET /api/sites/{id}/text-diff-pages", basic(ListSiteDiffPagesHandler))
	mux.Handle("POST /api/sites/{id}/text-diff-pages", execute(CreateSiteDiffPageHandler))
	mux.Handle("DELETE /api/sites/{id}/text-diff-pages/{pageId}", execute(DeleteSiteDiffPageHandler))
	mux.Handle("GET /api/sites/{id}/text-diff-mutes", basic(ListTextDiffMutesHandler))
	mux.Handle("POST /api/sites/{id}/text-diff-mutes", execute(CreateTextDiffMuteHandler))
	mux.Handle("DELETE /api/text-diff-mutes/{id}", execute(DeleteTextDiffMuteHandler))

	// --- Plugin management routes (background jobs) ---
	mux.Handle("GET /api/sites/{id}/plugins", basic(SitePluginsHandler))
	mux.Handle("GET /api/sites/{id}/users", basic(SiteUserListHandler))
	// Live reads run WP-CLI on the site, so they need the execute level
	// like the other live endpoints.
	mux.Handle("GET /api/sites/{id}/plugins/live", execute(SiteLivePluginsHandler))
	mux.Handle("GET /api/sites/{id}/plugins/details", execute(SitePluginDetailsHandler))
	mux.Handle("GET /api/sites/{id}/plugins/{slug}/info", execute(SitePluginInfoHandler))
	mux.Handle("GET /api/sites/{id}/users/live", execute(SiteLiveUsersHandler))
	mux.Handle("POST /api/sites/{id}/users", execute(SiteUserCreateHandler))
	mux.Handle("DELETE /api/sites/{id}/users/{userId}", execute(SiteUserDeleteHandler))
	mux.Handle("POST /api/sites/{id}/plugin-actions", execute(SitePluginActionHandler))
	mux.Handle("POST /api/sites/{id}/plugin-install", execute(SitePluginInstallHandler))
	// The bojaco mu-plugin or a bojaco-compat plugin on many sites.
	mux.Handle("POST /api/mu-plugins", execute(InstallMuPluginHandler))
	mux.Handle("POST /api/file-mods", execute(FileModsHandler))
	// How sites send mail, to prepare moving them to the mail router.
	mux.Handle("GET /api/mail-inventory", basic(MailInventoryHandler))
	mux.Handle("POST /api/mail-inventory", execute(ReadMailInventoryHandler))
	mux.Handle("GET /api/mail-overview", basic(MailOverviewHandler))
	mux.Handle("GET /api/mail-check", basic(MailCheckHandler))
	mux.Handle("POST /api/mail-provision", execute(MailProvisionHandler))
	// Updating a plugin from a ZIP on many sites: stage the ZIP, then queue.
	mux.Handle("GET /api/plugin-zips/sources", execute(PluginZipSourcesHandler))
	mux.Handle("GET /api/plugin-zips/source-sites", execute(PluginZipSourceSitesHandler))
	mux.Handle("POST /api/plugin-zips", execute(StagePluginZipHandler))
	mux.Handle("GET /api/plugins/{slug}/history", basic(PluginHistoryHandler))
	mux.Handle("POST /api/plugins/{slug}/zip-update", execute(PluginZipUpdateHandler))

	// --- Update locks (fix-release-only updates) ---
	mux.Handle("GET /api/update-locks", basic(ListUpdateLocksHandler))
	mux.Handle("POST /api/sites/{id}/update-locks", execute(CreateUpdateLockHandler))
	mux.Handle("DELETE /api/update-locks/{id}", execute(DeleteUpdateLockHandler))

	// --- Core update routes ---
	mux.Handle("GET /api/sites/{id}/core-update", execute(SiteCoreCheckHandler))
	mux.Handle("POST /api/sites/{id}/core-update", execute(SiteCoreUpdateHandler))

	// --- Update Ledger routes ---
	mux.Handle("GET /api/sites/{id}/update-ledger", basic(SiteUpdateLedgerHandler))
	mux.Handle("POST /api/sites/{id}/update-ledger", edit(CreateSiteUpdateLedgerHandler))

	// --- Note routes ---
	mux.Handle("GET /api/notes", basic(ListNotesHandler))
	mux.Handle("POST /api/notes", edit(CreateNoteHandler))
	mux.Handle("PATCH /api/notes/{id}", edit(UpdateNoteHandler))
	mux.Handle("DELETE /api/notes/{id}", edit(DeleteNoteHandler))

	// --- Task routes ---
	mux.Handle("GET /api/tasks", basic(ListTasksHandler))
	mux.Handle("GET /api/tasks/{id}", basic(GetTaskHandler))
	mux.Handle("POST /api/tasks", edit(CreateTaskHandler))
	mux.Handle("PATCH /api/tasks/{id}", edit(UpdateTaskHandler))
	mux.Handle("POST /api/tasks/{id}/complete", edit(CompleteTaskHandler))
	mux.Handle("DELETE /api/tasks/{id}", edit(DeleteTaskHandler))
	mux.Handle("POST /api/tasks/{id}/checklist", edit(AddTaskChecklistItemsHandler))
	mux.Handle("PUT /api/tasks/{id}/checklist/order", edit(ReorderTaskChecklistHandler))
	mux.Handle("PATCH /api/tasks/{id}/checklist/{itemId}", edit(UpdateTaskChecklistItemHandler))
	mux.Handle("DELETE /api/tasks/{id}/checklist/{itemId}", edit(DeleteTaskChecklistItemHandler))
	mux.Handle("PUT /api/tasks/{id}/watch", basic(WatchTaskHandler))
	mux.Handle("DELETE /api/tasks/{id}/watch", basic(WatchTaskHandler))

	// --- Report routes ---
	mux.Handle("GET /api/reports", basic(ListReportsHandler))
	mux.Handle("GET /api/reports/{id}/run", basic(RunReportHandler))

	// --- Settings routes ---
	mux.Handle("GET /api/settings", basic(ListSettingsHandler))
	mux.Handle("GET /api/settings/{key}", basic(GetSettingHandler))
	mux.Handle("POST /api/settings/{key}", basic(SaveSettingHandler))
	mux.Handle("PATCH /api/settings/{key}", basic(PatchSettingHandler))
	mux.Handle("DELETE /api/settings/{key}", basic(DeleteSettingHandler))
}

// HealthHandler returns a simple health check response.
func HealthHandler(version string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]string{
			"status":  "ok",
			"version": version,
			"webUrl":  config.Cfg.WebURL,
		})
	}
}
