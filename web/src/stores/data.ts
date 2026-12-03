import { ref, computed } from "vue";
import { defineStore } from "pinia";
import type {
	Server,
	Site,
	SiteEnvironment,
	SiteTier,
	Plugin,
	PluginInfo,
	PluginVulnerability,
	CoreVulnReport,
	EnrichedVulnerability,
	EnrichedCoreVulnerability,
	EnrichedSite,
	EnrichedPlugin,
	SiteCore,
	UpdateLock,
	CoreUpdatePolicy,
	PluginUpdatePolicy,
	NightlyCoreUpdates,
	SiteTierState,
} from "../types";
import { useAuthStore } from "./auth";
import { BASE_URL, handleErrorResponse, apiFetch } from "../utils/api";

// Cache keys are versioned: bump a key when the shape of what it holds
// changes (ids moving from SpinupWP integers to UUID strings, sites gaining
// `ssh`), so stale session caches are ignored instead of served.
const CACHE_KEY_SERVERS = "jman_servers_v2";
// v4: sites carry update_locks; a v3 cache would show locked sites as
// unlocked.
const CACHE_KEY_SITES = "jman_sites_v5";
const CACHE_KEY_PLUGINS = "jman_plugins_v2";
const CACHE_KEY_PLUGIN_INFO = "jman_plugin_info";
const CACHE_KEY_VULNS = "jman_vulns_v3";
const CACHE_KEY_CORE_VULNS = "jman_core_vulns_v2";
const CACHE_KEY_SITE_ORG_LINKS = "jman_site_organization_links_v2";
const LEGACY_CACHE_KEYS = [
	"jman_servers",
	"jman_sites",
	"jman_sites_v2",
	"jman_sites_v3",
	"jman_sites_v4",
	"jman_plugins",
	"jman_vulns_v2",
	"jman_core_vulns",
	"jman_site_organization_links",
];

/** Display label for a site's server, e.g. for lists and detail views. */
export const NO_SERVER_LABEL = "No server";

export const useDataStore = defineStore("data", () => {
	// State
	const servers = ref<Server[]>([]);
	const sites = ref<Site[]>([]);
	const siteOrganizationLinks = ref<Record<string, number>>({});
	// The site tiers from jman-api's config, lowest first; loaded once.
	const siteTiers = ref<SiteTier[]>([]);
	let siteTiersRequest: Promise<void> | null = null;
	/** Whether jman-api runs the nightly core update; null until loaded. */
	const nightlyCoreUpdates = ref<NightlyCoreUpdates | null>(null);
	let nightlyCoreUpdatesRequest: Promise<void> | null = null;
	const plugins = ref<Plugin[]>([]);
	const pluginInfo = ref<PluginInfo[]>([]);
	const vulnerabilities = ref<PluginVulnerability[]>([]);
	const coreVulnerabilities = ref<CoreVulnReport[]>([]);

	const isLoaded = ref(false);
	const isLoading = ref(false);
	const isVulnsLoading = ref(false);
	const error = ref<string | null>(null);
	const vulnsError = ref<string | null>(null);

	// Optimization Maps
	const vulnerabilitiesBySlug = computed(() => {
		const map = new Map<string, EnrichedVulnerability[]>();
		for (const pv of vulnerabilities.value) {
			map.set(
				pv.slug,
				pv.vulnerabilities.map((v) => ({
					...v,
					slug: pv.slug,
					plugin_name: pv.plugin_name,
					plugin_suppressed: pv.suppressed,
				})),
			);
		}
		return map;
	});

	const vulnerabilitiesBySiteId = computed(() => {
		const map = new Map<string, EnrichedVulnerability[]>();
		for (const pv of vulnerabilities.value) {
			for (const v of pv.vulnerabilities) {
				for (const s of v.sites) {
					if (!map.has(s.site_id)) map.set(s.site_id, []);
					map.get(s.site_id)!.push({
						...v,
						slug: pv.slug,
						plugin_name: pv.plugin_name,
						plugin_suppressed: pv.suppressed,
					});
				}
			}
		}
		return map;
	});

	// Core vulnerabilities are reported per core version rather than per plugin,
	// so they are keyed back to the sites running that version.
	const coreVulnerabilitiesBySiteId = computed(() => {
		const map = new Map<string, EnrichedCoreVulnerability[]>();
		for (const report of coreVulnerabilities.value) {
			if (report.suppressed) continue;

			for (const v of report.vulnerabilities) {
				for (const s of v.sites) {
					if (!map.has(s.site_id)) map.set(s.site_id, []);
					map.get(s.site_id)!.push({
						...v,
						core_version: report.version,
						// A core vulnerability is effectively suppressed for a
						// site if the vulnerability itself is ignored or the
						// site/server is ignored.
						suppressed: v.suppressed || s.suppressed,
					});
				}
			}
		}
		return map;
	});

	const pluginsBySiteIdMap = computed(() => {
		const map = new Map<string, Plugin[]>();
		for (const p of plugins.value) {
			if (!map.has(p.site_id)) map.set(p.site_id, []);
			map.get(p.site_id)!.push(p);
		}
		return map;
	});

	const pluginsBySlugMap = computed(() => {
		const map = new Map<string, Plugin[]>();
		for (const p of plugins.value) {
			if (!map.has(p.name)) map.set(p.name, []);
			map.get(p.name)!.push(p);
		}
		return map;
	});

	const pluginNameMap = computed(() => {
		const map = new Map<string, string>();
		for (const info of enrichedPlugins.value) {
			map.set(info.slug, info.name);
		}
		return map;
	});

	const sitesByIdMap = computed(() => {
		const map = new Map<string, Site>();
		for (const s of sites.value) {
			map.set(s.id, s);
		}
		return map;
	});

	const serversByIdMap = computed(() => {
		const map = new Map<string, Server>();
		for (const s of servers.value) {
			map.set(s.id, s);
		}
		return map;
	});

	const activeVulnerabilities = computed(() => {
		// Filter out vulnerabilities that are suppressed at the plugin level
		// and only count sites where the vulnerability is not suppressed at the site/server level.
		const active: EnrichedVulnerability[] = [];
		for (const pv of vulnerabilities.value) {
			if (pv.suppressed) continue;

			for (const v of pv.vulnerabilities) {
				if (v.suppressed) continue;

				const activeSites = v.sites.filter((s) => !s.suppressed);
				if (activeSites.length > 0) {
					active.push({
						...v,
						slug: pv.slug,
						plugin_name: pv.plugin_name,
						plugin_suppressed: pv.suppressed,
						sites: activeSites,
					});
				}
			}
		}
		return active;
	});

	// Getters
	const enrichedPlugins = computed<EnrichedPlugin[]>(() => {
		return pluginInfo.value.map((info) => {
			const count = pluginsBySlugMap.value.get(info.slug)?.length || 0;
			let name = info.name || info.slug || "Unknown Plugin";
			if (name === info.slug) {
				// Turn "advanced-custom-fields-pro" into "Advanced Custom Fields Pro".
				name = name
					.split(/[-_]/)
					.map((word) => word.charAt(0).toUpperCase() + word.slice(1))
					.join(" ");
			}
			let shortName = name;

			if (shortName) {
				const parts = shortName.split(/ [-–—] /);
				if (parts.length > 1 && parts[0] !== undefined) {
					shortName = parts[0];
				}
			}

			const vulns = (
				vulnerabilitiesBySlug.value.get(info.slug) || []
			).map((v) => ({
				...v,
				// Effective suppression at the plugin level:
				// either the plugin is suppressed OR the specific vulnerability is suppressed.
				suppressed: v.plugin_suppressed || v.suppressed,
			}));

			return {
				...info,
				name,
				shortName,
				version: info.version || "N/A",
				author: info.author || "Unknown",
				count,
				vulnerabilities: vulns,
			};
		});
	});

	const enrichedSites = computed<EnrichedSite[]>(() => {
		return sites.value.map((site) => {
			const vulns = (
				vulnerabilitiesBySiteId.value.get(site.id) || []
			).map((v) => {
				// Find the entry for THIS site in the vulnerability report
				const siteSpecificVuln = v.sites.find(
					(s) => s.site_id === site.id,
				);
				return {
					...v,
					// A vulnerability is effectively suppressed for a site if:
					// 1. The plugin is ignored globally (v.plugin_suppressed)
					// 2. The vulnerability itself is ignored (v.suppressed)
					// 3. The site/server is ignored (siteSpecificVuln.suppressed)
					suppressed:
						v.plugin_suppressed ||
						v.suppressed ||
						siteSpecificVuln?.suppressed ||
						false,
				};
			});

			return {
				...site,
				organization_id:
					site.organization_id ??
					siteOrganizationLinks.value[site.id],
				server: serverNameForSite(site),
				plugins: pluginsBySiteIdMap.value.get(site.id) || [],
				vulnerabilities: vulns,
				coreVulnerabilities:
					coreVulnerabilitiesBySiteId.value.get(site.id) || [],
			};
		});
	});

	function serverNameForSite(site: Site): string {
		if (site.server_name) return site.server_name;
		if (site.server_id == null) return NO_SERVER_LABEL;
		return serversByIdMap.value.get(site.server_id)?.name ?? "—";
	}

	// The lists are kept in sessionStorage so a reload doesn't fetch them
	// again. Writing them is batched: a bulk update changes plugins once per
	// finished job, and serializing the whole list each time is slow. A
	// write that fails (the storage quota on a large dataset) drops that
	// entry rather than leave a stale one, and never fails a data load.
	const pendingWrites = new Map<string, () => unknown>();
	let persistTimer: ReturnType<typeof setTimeout> | null = null;

	function persist(key: string, value: () => unknown) {
		pendingWrites.set(key, value);
		if (persistTimer === null) {
			persistTimer = setTimeout(flushPersist, 1000);
		}
	}

	function flushPersist() {
		persistTimer = null;
		for (const [key, value] of pendingWrites) {
			try {
				sessionStorage.setItem(key, JSON.stringify(value()));
			} catch {
				try {
					sessionStorage.removeItem(key);
				} catch {
					// storage unavailable
				}
			}
		}
		pendingWrites.clear();
	}

	// A reload with a cache doesn't fetch the lists again, so writes still
	// pending when the page goes away are made then.
	if (typeof window !== "undefined") {
		window.addEventListener("pagehide", () => {
			if (persistTimer !== null) {
				clearTimeout(persistTimer);
				flushPersist();
			}
		});
	}

	function cancelPersist() {
		if (persistTimer !== null) {
			clearTimeout(persistTimer);
			persistTimer = null;
		}
		pendingWrites.clear();
	}

	// Actions
	function loadFromCache(): boolean {
		try {
			for (const key of LEGACY_CACHE_KEYS) sessionStorage.removeItem(key);
		} catch {
			// ignore storage access errors
		}
		try {
			const cachedServers = sessionStorage.getItem(CACHE_KEY_SERVERS);
			const cachedSites = sessionStorage.getItem(CACHE_KEY_SITES);
			const cachedPlugins = sessionStorage.getItem(CACHE_KEY_PLUGINS);
			const cachedPluginInfo = sessionStorage.getItem(
				CACHE_KEY_PLUGIN_INFO,
			);
			const cachedVulns = sessionStorage.getItem(CACHE_KEY_VULNS);
			const cachedCoreVulns =
				sessionStorage.getItem(CACHE_KEY_CORE_VULNS);

			const cachedLinks = sessionStorage.getItem(
				CACHE_KEY_SITE_ORG_LINKS,
			);

			if (
				cachedServers &&
				cachedSites &&
				cachedPlugins &&
				cachedPluginInfo
			) {
				servers.value = JSON.parse(cachedServers);
				sites.value = JSON.parse(cachedSites);
				if (cachedLinks) {
					siteOrganizationLinks.value = JSON.parse(cachedLinks);
				}
				plugins.value = JSON.parse(cachedPlugins);
				pluginInfo.value = JSON.parse(cachedPluginInfo);
				if (cachedVulns) {
					vulnerabilities.value = JSON.parse(cachedVulns);
				}
				if (cachedCoreVulns) {
					coreVulnerabilities.value = JSON.parse(cachedCoreVulns);
				}
				isLoaded.value = true;
				return true;
			}
		} catch (e) {
			console.error("Failed to parse cached data", e);
		}
		return false;
	}

	function clearCache() {
		cancelPersist();
		sessionStorage.removeItem(CACHE_KEY_SERVERS);
		sessionStorage.removeItem(CACHE_KEY_SITES);
		sessionStorage.removeItem(CACHE_KEY_SITE_ORG_LINKS);
		sessionStorage.removeItem(CACHE_KEY_PLUGINS);
		sessionStorage.removeItem(CACHE_KEY_PLUGIN_INFO);
		sessionStorage.removeItem(CACHE_KEY_VULNS);
		sessionStorage.removeItem(CACHE_KEY_CORE_VULNS);
		servers.value = [];
		sites.value = [];
		siteOrganizationLinks.value = {};
		plugins.value = [];
		pluginInfo.value = [];
		vulnerabilities.value = [];
		coreVulnerabilities.value = [];
		isLoaded.value = false;
	}

	// Loads plugin and core vulnerability reports. Called on every data
	// fetch, and after backport rule changes alter which sites are affected.
	async function fetchVulnerabilities() {
		isVulnsLoading.value = true;
		vulnsError.value = null;
		const core = apiFetch(`${BASE_URL}/vulns/core`, {})
			.then(async (res) => {
				if (res.ok) {
					const data = await res.json();
					coreVulnerabilities.value = data;
					persist(
						CACHE_KEY_CORE_VULNS,
						() => coreVulnerabilities.value,
					);
				} else if (res.status !== 401) {
					console.error(
						"Failed to fetch core vulnerabilities:",
						res.statusText,
					);
				}
			})
			.catch((err) => {
				console.error("Failed to fetch core vulnerabilities:", err);
			});

		const plugin = apiFetch(`${BASE_URL}/vulns`, {})
			.then(async (res) => {
				if (res.ok) {
					const data = await res.json();
					vulnerabilities.value = data;
					persist(CACHE_KEY_VULNS, () => vulnerabilities.value);
				} else if (res.status !== 401) {
					vulnsError.value = "Failed to load vulnerability data";
					console.error(
						"Failed to fetch vulnerabilities:",
						res.statusText,
					);
				}
			})
			.catch((err) => {
				vulnsError.value = "Failed to load vulnerability data";
				console.error("Failed to fetch vulnerabilities:", err);
			})
			.finally(() => {
				isVulnsLoading.value = false;
			});
		await Promise.all([core, plugin]);
	}

	async function fetchFromApi() {
		const authStore = useAuthStore();

		isLoading.value = true;
		error.value = null;
		try {
			const headers: Record<string, string> = {};

			const [serversRes, sitesRes, pluginsRes, pluginInfoRes] =
				await Promise.all([
					apiFetch(`${BASE_URL}/servers`, { headers }),
					apiFetch(`${BASE_URL}/sites`, { headers }),
					apiFetch(`${BASE_URL}/plugins`, { headers }),
					apiFetch(`${BASE_URL}/plugininfo`, { headers }),
				]);

			// Fetch vulnerabilities separately to not block primary data
			void fetchVulnerabilities();

			// Handle 401 on any response — token is invalid or expired
			if (
				serversRes.status === 401 ||
				sitesRes.status === 401 ||
				pluginsRes.status === 401 ||
				pluginInfoRes.status === 401
			) {
				clearCache();
				authStore.logout();
				return;
			}

			if (
				!serversRes.ok ||
				!sitesRes.ok ||
				!pluginsRes.ok ||
				!pluginInfoRes.ok
			) {
				throw new Error("Failed to fetch data from API endpoints");
			}

			const serversData = await serversRes.json();
			const sitesData = await sitesRes.json();
			const pluginsData = await pluginsRes.json();
			const pluginInfoData: PluginInfo[] = await pluginInfoRes.json();

			servers.value = serversData;
			sites.value = sitesData;
			plugins.value = pluginsData;
			pluginInfo.value = pluginInfoData;

			persist(CACHE_KEY_SERVERS, () => servers.value);
			persist(CACHE_KEY_SITES, () => sites.value);
			persist(CACHE_KEY_PLUGINS, () => plugins.value);
			persist(CACHE_KEY_PLUGIN_INFO, () => pluginInfo.value);

			isLoaded.value = true;
		} catch (e: any) {
			console.error("API Fetch error:", e);
			error.value = e.message || "An error occurred while fetching data";
		} finally {
			isLoading.value = false;
		}
	}

	async function initData() {
		if (!isLoaded.value && !isLoading.value) {
			const hasCache = loadFromCache();
			if (!hasCache) {
				await fetchFromApi();
			}
		}
	}

	async function refreshData() {
		await fetchFromApi();
	}

	function getSiteById(id: string | null | undefined) {
		if (id == null) return undefined;
		return sitesByIdMap.value.get(id);
	}

	function getServerById(id: string | null | undefined) {
		if (id == null) return undefined;
		return serversByIdMap.value.get(id);
	}

	function getPluginsBySiteId(siteId: string) {
		return pluginsBySiteIdMap.value.get(siteId) || [];
	}

	function getVulnerabilitiesBySlug(slug: string) {
		return vulnerabilitiesBySlug.value.get(slug) || [];
	}

	function applyPluginUpdate(
		siteId: string,
		pluginName: string,
		newVersion: string,
	) {
		const plugin = plugins.value.find(
			(p) => p.site_id === siteId && p.name === pluginName,
		);
		if (plugin) {
			plugin.version = newVersion;
			plugin.update = "";
			plugin.update_blocked = undefined;
			plugin.update_no_package = undefined;

			// Persist to session storage so it survives reloads
			persist(CACHE_KEY_PLUGINS, () => plugins.value);
		}
	}

	/**
	 * Reloads one site's plugins from jman-api's cache, e.g. after a
	 * background plugin change or an update check refreshed it.
	 */
	async function reloadSitePlugins(siteId: string) {
		const res = await apiFetch(`${BASE_URL}/sites/${siteId}/plugins`);
		if (!res.ok) await handleErrorResponse(res);
		const sitePlugins: Plugin[] = await res.json();
		plugins.value = [
			...plugins.value.filter((p) => p.site_id !== siteId),
			...sitePlugins,
		];
		persist(CACHE_KEY_PLUGINS, () => plugins.value);
	}

	function applyCoreUpdate(siteId: string, core: SiteCore) {
		const site = sites.value.find((s) => s.id === siteId);
		if (site) {
			site.wp_core = core;

			// Persist to session storage so it survives reloads
			persist(CACHE_KEY_SITES, () => sites.value);
		}
	}

	async function setSiteEnvironment(
		siteId: string,
		environment: SiteEnvironment | "",
	) {
		const res = await apiFetch(`${BASE_URL}/sites/${siteId}/environment`, {
			method: "PATCH",
			headers: {
				"Content-Type": "application/json",
			},
			body: JSON.stringify({ environment }),
		});
		if (!res.ok) await handleErrorResponse(res);
		const state: SiteTierState = await res.json();

		const site = sites.value.find((s) => s.id === siteId);
		if (site) {
			site.environment = environment || undefined;
			applySiteTierState(site, state);
			persist(CACHE_KEY_SITES, () => sites.value);
		}
	}

	/**
	 * Takes the tier and default update policies that a change of the
	 * site's environment or tier returns: a site moved back to production
	 * gets its stored tier back, and the defaults follow both.
	 */
	function applySiteTierState(site: Site, state: SiteTierState) {
		site.tier = state.tier || undefined;
		site.core_update_default = state.core_update_default;
		site.plugin_update_default = state.plugin_update_default;
	}

	/** Loads the site tiers once; later calls reuse the first request. */
	function fetchSiteTiers(): Promise<void> {
		siteTiersRequest ??= (async () => {
			const res = await apiFetch(`${BASE_URL}/site-tiers`);
			if (!res.ok) await handleErrorResponse(res);
			siteTiers.value = await res.json();
		})().catch((e) => {
			siteTiersRequest = null;
			throw e;
		});
		return siteTiersRequest;
	}

	/** Loads the nightly core update status once. */
	function fetchNightlyCoreUpdates(): Promise<void> {
		nightlyCoreUpdatesRequest ??= (async () => {
			const res = await apiFetch(`${BASE_URL}/nightly-core-updates`);
			if (!res.ok) await handleErrorResponse(res);
			nightlyCoreUpdates.value = await res.json();
		})().catch((e) => {
			nightlyCoreUpdatesRequest = null;
			throw e;
		});
		return nightlyCoreUpdatesRequest;
	}

	/** A tier's name, or "Tier <id>" for one no longer configured. */
	function tierName(id: number | undefined): string {
		if (!id) return "";
		return siteTiers.value.find((t) => t.id === id)?.name ?? `Tier ${id}`;
	}

	/** Sets a production site's tier; null clears it. */
	async function setSiteTier(siteId: string, tier: number | null) {
		const res = await apiFetch(`${BASE_URL}/sites/${siteId}/tier`, {
			method: "PUT",
			headers: { "Content-Type": "application/json" },
			body: JSON.stringify({ tier }),
		});
		if (!res.ok) await handleErrorResponse(res);
		const state: SiteTierState = await res.json();
		const site = sites.value.find((s) => s.id === siteId);
		if (site) {
			applySiteTierState(site, state);
			persist(CACHE_KEY_SITES, () => sites.value);
		}
	}

	/**
	 * Sets a site's nightly core update policy override; null clears it,
	 * so the default applies.
	 */
	async function setCoreUpdatePolicy(
		siteId: string,
		policy: CoreUpdatePolicy | null,
	) {
		const res = await apiFetch(
			`${BASE_URL}/sites/${siteId}/core-update-policy`,
			{
				method: "PUT",
				headers: { "Content-Type": "application/json" },
				body: JSON.stringify({ policy }),
			},
		);
		if (!res.ok) await handleErrorResponse(res);
		const site = sites.value.find((s) => s.id === siteId);
		if (site) {
			site.core_update_policy = policy || undefined;
			persist(CACHE_KEY_SITES, () => sites.value);
		}
	}

	/**
	 * Sets a site's nightly plugin update policy override; null clears it,
	 * so the default applies.
	 */
	async function setPluginUpdatePolicy(
		siteId: string,
		policy: PluginUpdatePolicy | null,
	) {
		const res = await apiFetch(
			`${BASE_URL}/sites/${siteId}/plugin-update-policy`,
			{
				method: "PUT",
				headers: { "Content-Type": "application/json" },
				body: JSON.stringify({ policy }),
			},
		);
		if (!res.ok) await handleErrorResponse(res);
		const site = sites.value.find((s) => s.id === siteId);
		if (site) {
			site.plugin_update_policy = policy || undefined;
			persist(CACHE_KEY_SITES, () => sites.value);
		}
	}

	/**
	 * Links a staging, development or archived site to its production
	 * site; null removes the link.
	 */
	async function setProductionSite(
		siteId: string,
		productionSiteId: string | null,
	) {
		const res = await apiFetch(
			`${BASE_URL}/sites/${siteId}/production-site`,
			productionSiteId
				? {
						method: "PUT",
						headers: { "Content-Type": "application/json" },
						body: JSON.stringify({
							production_site_id: productionSiteId,
						}),
					}
				: { method: "DELETE" },
		);
		if (!res.ok) await handleErrorResponse(res);
		const site = sites.value.find((s) => s.id === siteId);
		if (site) {
			site.production_site_id = productionSiteId || undefined;
			persist(CACHE_KEY_SITES, () => sites.value);
		}
	}

	/** A site's update locks: the site lock and plugin locks by slug. */
	function getSiteLocks(siteId: string): {
		site?: UpdateLock;
		plugins: Map<string, UpdateLock>;
	} {
		const locks = getSiteById(siteId)?.update_locks ?? [];
		return {
			site: locks.find((l) => l.plugin === ""),
			plugins: new Map(
				locks.filter((l) => l.plugin !== "").map((l) => [l.plugin, l]),
			),
		};
	}

	/** Whether a plugin on a site is update-locked, itself or by the site lock. */
	function isPluginLocked(siteId: string, pluginName: string): boolean {
		const locks = getSiteLocks(siteId);
		return !!locks.site || locks.plugins.has(pluginName);
	}

	function storeSiteLocks(siteId: string, locks: UpdateLock[]) {
		const site = sites.value.find((s) => s.id === siteId);
		if (site) {
			site.update_locks = locks;
			persist(CACHE_KEY_SITES, () => sites.value);
		}
	}

	/**
	 * Locks a site (empty plugin) or one of its plugins to fix-release
	 * updates. Locking something already locked replaces its comment.
	 */
	async function lockUpdates(
		siteId: string,
		plugin: string,
		comment: string,
	) {
		const res = await apiFetch(`${BASE_URL}/sites/${siteId}/update-locks`, {
			method: "POST",
			headers: {
				"Content-Type": "application/json",
			},
			body: JSON.stringify({ plugin, comment }),
		});
		if (!res.ok) await handleErrorResponse(res);
		const lock: UpdateLock = await res.json();
		const others = (getSiteById(siteId)?.update_locks ?? []).filter(
			(l) => l.id !== lock.id && l.plugin !== lock.plugin,
		);
		storeSiteLocks(siteId, [...others, lock]);
	}

	/** Removes an update lock. A site's plugin locks outlive its site lock. */
	async function unlockUpdates(siteId: string, lockId: number) {
		const res = await apiFetch(`${BASE_URL}/update-locks/${lockId}`, {
			method: "DELETE",
		});
		// Already gone (e.g. removed by someone else) is what we wanted.
		if (!res.ok && res.status !== 404) await handleErrorResponse(res);
		storeSiteLocks(
			siteId,
			(getSiteById(siteId)?.update_locks ?? []).filter(
				(l) => l.id !== lockId,
			),
		);
	}

	function setSiteOrganizationLink(
		siteId: string,
		organizationId: number | undefined,
	) {
		if (organizationId === undefined) {
			delete siteOrganizationLinks.value[siteId];
		} else {
			siteOrganizationLinks.value[siteId] = organizationId;
		}
		persist(CACHE_KEY_SITE_ORG_LINKS, () => siteOrganizationLinks.value);
	}

	return {
		// State
		servers,
		sites,
		siteTiers,
		nightlyCoreUpdates,
		fetchNightlyCoreUpdates,
		plugins,
		pluginInfo,
		vulnerabilities,
		coreVulnerabilities,
		activeVulnerabilities,
		isLoaded,
		isLoading,
		isVulnsLoading,
		error,
		vulnsError,
		// Getters
		enrichedPlugins,
		enrichedSites,
		vulnerabilitiesBySlug,
		vulnerabilitiesBySiteId,
		coreVulnerabilitiesBySiteId,
		pluginsBySiteIdMap,
		pluginsBySlugMap,
		pluginNameMap,
		sitesByIdMap,
		serversByIdMap,
		getSiteById,
		getServerById,
		serverNameForSite,
		getPluginsBySiteId,
		getVulnerabilitiesBySlug,
		setSiteOrganizationLink,
		setSiteEnvironment,
		fetchSiteTiers,
		tierName,
		setSiteTier,
		setCoreUpdatePolicy,
		setPluginUpdatePolicy,
		setProductionSite,
		getSiteLocks,
		isPluginLocked,
		lockUpdates,
		unlockUpdates,
		applyPluginUpdate,
		applyCoreUpdate,
		reloadSitePlugins,
		// Actions
		initData,
		refreshData,
		fetchVulnerabilities,
		clearCache,
	};
});
