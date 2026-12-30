<script setup lang="ts">
import {
	ref,
	computed,
	watch,
	onMounted,
	onUnmounted,
	defineAsyncComponent,
} from "vue";
import { RouterLink, useRouter } from "vue-router";
import { useDataStore } from "../stores/data";
import { useMonitorStore } from "../stores/monitor";
import { useSettingsStore } from "../stores/settings";
import { useOrganizationStore } from "../stores/organization";
import { useAuthStore } from "../stores/auth";
import { useIgnoreStore } from "../stores/ignore";
import { useToastStore } from "../stores/toast";
import type { Organization, Contact } from "../types";
import ViewHeader from "../components/ViewHeader.vue";
import RouteTabs, { type RouteTab } from "../components/RouteTabs.vue";
import LoadingSpinner from "../components/LoadingSpinner.vue";
import InfoCard, { type InfoItem } from "../components/InfoCard.vue";
import MonitorHistoryCard from "../components/MonitorHistoryCard.vue";
import PluginRowActions from "../components/PluginRowActions.vue";
import PluginInstallModal from "../components/PluginInstallModal.vue";
import UpdateLockModal from "../components/UpdateLockModal.vue";
import AppIcon from "../components/AppIcon.vue";
import { usePluginUpdatesStore } from "../stores/pluginUpdates";
import { useCoreUpdateStore } from "../stores/coreUpdate";
import { useUpdateJobsStore } from "../stores/updateJobs";
import { useConfirm } from "../composables/useConfirm";
import { usePageTitle } from "../composables/usePageTitle";
import NotesWidget from "../components/NotesWidget.vue";
import SiteUsersCard from "../components/SiteUsersCard.vue";
import VulnerabilityList from "../components/VulnerabilityList.vue";
import BackportRuleModal from "../components/BackportRuleModal.vue";
import SiteTextDiffCard from "../components/SiteTextDiffCard.vue";
import SiteEnvironmentsTab from "../components/SiteEnvironmentsTab.vue";
import SiteMailTab from "../components/SiteMailTab.vue";
import SiteEnvironmentModal from "../components/SiteEnvironmentModal.vue";
import {
	environmentGroup,
	isLinkableEnvironment,
	linkTargets,
	suggestLinkedSites,
	suggestProductionSites,
} from "../utils/siteLinks";
import {
	type VulnListItem,
	compareVersions,
	cvssOf,
	fixedInAll,
	maxVulnCvss,
	toVulnListItem,
} from "../utils/vulnList";
import {
	availablePluginUpdate,
	blockedPluginUpdate,
	corePolicyLabels,
	formatBytes,
	pluginPolicyLabels,
	providerLabel,
} from "../utils/format";
import type {
	CoreUpdatePolicy,
	LedgerStatus,
	PluginUpdatePolicy,
	SiteUpdateLedgerEntry,
} from "../types";
import { BASE_URL, apiFetch } from "../utils/api";
import { createPoller } from "../utils/poller";

// /site/<id>[/<tab>]: the overview is the default and left out.
// The traffic card brings chart.js, about two thirds of this page's code,
// and only shows on the traffic tab.
const SiteTrafficCard = defineAsyncComponent(
	() => import("../components/SiteTrafficCard.vue"),
);

const props = defineProps<{
	id: string;
	tab?: string;
}>();

const router = useRouter();
const dataStore = useDataStore();
const monitorStore = useMonitorStore();
const settingsStore = useSettingsStore();
const organizationStore = useOrganizationStore();
const authStore = useAuthStore();
const coreUpdateStore = useCoreUpdateStore();
const jobsStore = useUpdateJobsStore();
const pluginUpdatesStore = usePluginUpdatesStore();
const ignoreStore = useIgnoreStore();
const toast = useToastStore();
const { confirm } = useConfirm();

const organization = ref<Organization | null>(null);
const contacts = ref<Contact[]>([]);
const site = computed(() => dataStore.getSiteById(props.id));
// The canonical site UUID. Falls back to the route param (which the API also
// accepts as a legacy SpinupWP id) until the site list is loaded.
const siteId = computed(() => site.value?.id ?? props.id);

const LEGACY_ID_RE = /^\d+$/;

// Legacy links (/site/12345) carry a SpinupWP integer id: resolve them to the
// site's UUID route. Unknown ids redirect to the site list once data is loaded
// (after one refresh, in case the session cache predates the site).
let refreshedForMissingSite = false;
watch(
	() => [props.id, dataStore.isLoaded, dataStore.isLoading] as const,
	async ([id, isLoaded, isLoading]) => {
		if (site.value || !isLoaded || isLoading) return;
		if (LEGACY_ID_RE.test(id)) {
			const match = dataStore.sites.find(
				(s) => s.provider_site_id === id,
			);
			if (match) {
				router.replace({
					name: "site-detail",
					params: { id: match.id, tab: props.tab ?? "" },
				});
				return;
			}
		}
		if (!refreshedForMissingSite) {
			refreshedForMissingSite = true;
			await dataStore.refreshData();
			return; // the watcher re-runs once loading finishes
		}
		toast.addToast("Site not found.", "error");
		router.replace({ name: "sites" });
	},
	{ immediate: true },
);

// Update Ledger state
const ledgerEntries = ref<SiteUpdateLedgerEntry[]>([]);
const showAddLedgerModal = ref(false);
const newLedgerType = ref<"core" | "plugin" | "theme">("plugin");
const newLedgerStatus = ref<LedgerStatus>("full");
const newLedgerDetails = ref("");
const isSavingLedger = ref(false);

const fetchLedger = async () => {
	try {
		const res = await apiFetch(
			`${BASE_URL}/sites/${siteId.value}/update-ledger`,
		);
		if (res.ok) {
			const data = await res.json();
			ledgerEntries.value = data || [];
		}
	} catch (e) {
		console.error("Failed to fetch update ledger", e);
	}
};

const saveManualLedgerEntry = async () => {
	isSavingLedger.value = true;
	try {
		let dataJSON = "";
		if (newLedgerDetails.value.trim()) {
			dataJSON = JSON.stringify({ note: newLedgerDetails.value.trim() });
		}

		const res = await apiFetch(
			`${BASE_URL}/sites/${siteId.value}/update-ledger`,
			{
				method: "POST",
				headers: {
					"Content-Type": "application/json",
				},
				body: JSON.stringify({
					update_type: newLedgerType.value,
					status: newLedgerStatus.value,
					data_json: dataJSON,
				}),
			},
		);

		if (res.ok) {
			toast.addToast("Manual update logged successfully.", "success");
			showAddLedgerModal.value = false;
			newLedgerDetails.value = "";
			newLedgerType.value = "plugin";
			newLedgerStatus.value = "full";
			await fetchLedger();
			await dataStore.refreshData();
		} else {
			toast.addToast("Failed to log manual update.", "error");
		}
	} catch (e: any) {
		toast.addToast("Error: " + e.message, "error");
	} finally {
		isSavingLedger.value = false;
	}
};

/** Badge colour per ledger status; plugin management actions stay neutral. */
function ledgerBadgeClass(status: LedgerStatus): string {
	switch (status) {
		case "full":
			return "active";
		case "vuln":
			return "info";
		case "partial":
			return "warning";
		case "failed":
			return "error";
		case "detected":
			return "info";
		default:
			return "";
	}
}

const ledgerStatusTitle: Record<LedgerStatus, string> = {
	full: "Site brought up to date: no plugin updates left",
	vuln: "Vulnerable plugins updated; other updates remain",
	partial: "Updates remain, or only some plugins were changed",
	failed: "Failed",
	activated: "Plugins activated",
	deactivated: "Plugins deactivated",
	deleted: "Plugins deleted",
	installed: "Plugin installed",
	created: "User created",
	changed: "Config changed",
	detected: "Changed outside jman (found by jman-agent or a refresh)",
};

/** The title of a ledger entry's status badge. */
function ledgerTitle(entry: SiteUpdateLedgerEntry): string {
	if (entry.update_type === "user" && entry.status === "deleted") {
		return "User deleted";
	}
	if (entry.update_type === "mu-plugin" && entry.status === "installed") {
		return "Mu-plugin installed";
	}
	return ledgerStatusTitle[entry.status];
}

/** Describes a user job's ledger entry. */
function formatUserChange(data: any): string {
	const action = data.action === "user_create" ? "Created" : "Deleted";
	let txt = `${action} user ${data.login} <${data.email}>`;
	if (data.role) txt += ` (${data.role})`;
	if (data.reassign) txt += `\nPosts reassigned to ${data.reassign}`;
	if (data.note) txt += `\n${data.note}`;
	if (data.error) txt += `\n[Error: ${data.error}]`;
	return txt;
}

/** Describes a mu-plugin install job's ledger entry. */
function formatMuInstall(data: any): string {
	let txt = `Installed mu-plugin ${data.file}`;
	if (data.source) txt += `\nSource: ${data.source}`;
	if (data.sha256) txt += `\nSHA-256: ${data.sha256}`;
	if (data.error) txt += `\n[Error: ${data.error}]`;
	return txt;
}

/** Describes a config job's ledger entry. */
function formatConfigChange(data: any): string {
	let txt =
		data.action === "file_mods"
			? `Set DISALLOW_FILE_MODS to ${data.disallow_file_mods}`
			: data.action === "wp_environment"
				? `Set WP_ENVIRONMENT_TYPE to ${data.wp_environment_type}`
				: data.action === "mail_provision"
					? data.mail_action === "rollback"
						? "Moved mail back from the mail router"
						: "Moved mail to the mail router"
					: `Changed ${data.action}`;
	if (data.note) txt += `\n${data.note}`;
	if (data.error) txt += `\n[Error: ${data.error}]`;
	return txt;
}

/** Describes a change found on the site that jman didn't make. */
function formatDetectedChange(data: any): string {
	const window = data.since
		? `\nBetween ${formatDate(data.since)} and ${formatDate(data.observed_at)} (found by ${data.source === "agent" ? "jman-agent" : "an SSH refresh"})`
		: "";
	if (data.target) {
		return `WordPress Core changed outside jman: ${data.old_version} → ${data.new_version}${window}`;
	}
	const describe = (c: any) => {
		switch (c.change) {
			case "installed":
				return `${c.plugin} installed (${c.new_version || "?"})`;
			case "removed":
				return `${c.plugin} removed (was ${c.old_version || "?"})`;
			case "activated":
			case "deactivated":
				return `${c.plugin} ${c.change}`;
			default:
				return `${c.plugin} ${c.change} (${c.old_version || "?"} → ${c.new_version || "?"})`;
		}
	};
	const changes: any[] = data.changes ?? [];
	return (
		`Plugins changed outside jman: ${changes.map(describe).join(", ")}` +
		window
	);
}

function formatLedgerDetails(entry: SiteUpdateLedgerEntry) {
	if (!entry.data_json) return "—";
	try {
		const data = JSON.parse(entry.data_json);
		if (data.detected) {
			return formatDetectedChange(data);
		}
		if (entry.update_type === "user") {
			return formatUserChange(data);
		}
		if (entry.update_type === "mu-plugin") {
			return formatMuInstall(data);
		}
		if (entry.update_type === "config") {
			return formatConfigChange(data);
		}
		if (data.action) {
			const verbs: Record<string, string> = {
				activate: "Activated",
				deactivate: "Deactivated",
				delete: "Deleted",
				uninstall: "Uninstalled (data removed)",
				install: data.activate
					? "Installed and activated"
					: "Installed",
			};
			const plugins = (data.plugins ?? [])
				.map((p: any) => {
					const version = p.version ? ` ${p.version}` : "";
					const mark =
						p.status === "success" ? "✓" : `✗ ${p.error ?? ""}`;
					return `${p.plugin}${version} (${mark.trim()})`;
				})
				.join(", ");
			let txt = `${verbs[data.action] ?? data.action}: ${plugins}`;
			if (data.action === "install" && data.source) {
				txt += `\nSource: ${data.source}`;
			}
			return txt;
		}
		if (data.summary) {
			let txt = data.summary;
			if (data.updates && data.updates.length > 0) {
				const mark = (status: string) =>
					status === "success"
						? "✓"
						: status === "skipped"
							? "locked"
							: "✗";
				const pluginsList = data.updates
					.map((u: any) => `${u.plugin} (${mark(u.status)})`)
					.join(", ");
				txt += `\nPlugins: ${pluginsList}`;
				for (const u of data.updates) {
					if (u.note) txt += `\n${u.plugin}: ${u.note}`;
				}
			}
			return txt;
		}
		if (data.plugin) {
			let txt = `Plugin: ${data.plugin}`;
			if (data.error) {
				txt += ` [Error: ${data.error}]`;
			} else if (data.skipped) {
				txt += ` (Held back by update lock at ${data.old_version || "?"})`;
			} else if (
				data.old_version &&
				data.new_version &&
				data.old_version === data.new_version
			) {
				txt += ` (Already up to date: ${data.new_version})`;
			} else if (data.old_version || data.new_version) {
				txt += ` (${data.old_version || "?"} → ${data.new_version || "?"})`;
			}
			if (data.note) txt += `\n${data.note}`;
			return txt;
		}
		if (data.target) {
			let txt = `WordPress Core (${data.target}): `;
			if (data.error) {
				txt += `Failed [Error: ${data.error}]`;
			} else {
				txt += `Updated to ${data.new_version}`;
			}
			if (data.note) txt += `\n${data.note}`;
			return txt;
		}
		if (data.note) {
			return data.note;
		}
		return JSON.stringify(data, null, 2);
	} catch (e) {
		return entry.data_json;
	}
}

function formatDate(d: string | Date | null) {
	if (!d) return "—";
	return new Date(d).toLocaleString("de-DE", {
		dateStyle: "short",
		timeStyle: "short",
	});
}

const expandedLedgerEntries = ref<Set<number>>(new Set());

const toggleExpandLedgerEntry = (id: number) => {
	if (expandedLedgerEntries.value.has(id)) {
		expandedLedgerEntries.value.delete(id);
	} else {
		expandedLedgerEntries.value.add(id);
	}
};

const isLedgerEntryExpanded = (id: number) => {
	return expandedLedgerEntries.value.has(id);
};

const getFirstLine = (entry: SiteUpdateLedgerEntry) => {
	const details = formatLedgerDetails(entry);
	return details.split("\n")[0];
};

const hasMultipleLines = (entry: SiteUpdateLedgerEntry) => {
	const details = formatLedgerDetails(entry);
	return details.includes("\n") || details.length > 55;
};

// Fetch initial data
onMounted(async () => {
	dataStore.fetchSiteTiers().catch((e) => {
		console.error("Failed to load site tiers", e);
	});
	dataStore.fetchNightlyCoreUpdates().catch((e) => {
		console.error("Failed to load the nightly core update status", e);
	});
	await Promise.all([dataStore.initData(), ignoreStore.fetchIgnoreEntries()]);
});

// Watch for domain changes to fetch monitor status
watch(
	() => site.value?.domain,
	(domain) => {
		if (domain) {
			monitorStore.fetchStatus(domain);
		}
	},
	{ immediate: true },
);

// Background plugin updates write their ledger entry when they finish,
// usually after the update modal has been closed; reload it then.
watch(
	() =>
		site.value ? jobsStore.lastFinishedBySite[site.value.id] : undefined,
	(finishedAt) => {
		if (finishedAt) fetchLedger();
	},
);

// Watch for the resolved site UUID to fetch its ledger and linked organization
watch(
	() => site.value?.id,
	async (id) => {
		organization.value = null;
		contacts.value = [];
		ledgerEntries.value = [];
		if (id != null) {
			fetchLedger();
			try {
				organization.value =
					await organizationStore.getOrganizationForSite(id);
				dataStore.setSiteOrganizationLink(id, organization.value?.id);
				if (organization.value) {
					contacts.value =
						await organizationStore.fetchOrganizationContacts(
							organization.value.id,
						);
				}
			} catch (e) {
				console.error("Failed to fetch organization for site", e);
			}
		}
	},
	{ immediate: true },
);

const server = computed(() =>
	site.value ? dataStore.getServerById(site.value.server_id) : undefined,
);

const serverName = computed(
	() => site.value?.server_name || server.value?.name || "",
);

const showEnvironmentModal = ref(false);

// A staging, development or archived site's production site.
const linkedProductionSite = computed(() =>
	site.value?.production_site_id
		? dataStore.getSiteById(site.value.production_site_id)
		: undefined,
);

/** The site's environments, production first; empty when none are linked. */
const environments = computed(() =>
	site.value ? environmentGroup(site.value, dataStore.sites) : [],
);

// Unlinked sites the domains say belong together, offered on the overview.
const environmentSuggestion = computed(() => {
	const s = site.value;
	if (!s || !authStore.canEdit) return "";
	if (s.environment === "production") {
		const n = suggestLinkedSites(s, dataStore.sites).length;
		if (!n) return "";
		return n === 1
			? "An unlinked site looks like a copy of this one."
			: `${n} unlinked sites look like copies of this one.`;
	}
	if (isLinkableEnvironment(s) && !s.production_site_id) {
		const targets = suggestProductionSites(s, linkTargets(dataStore.sites));
		if (targets.length) {
			return `Looks like a copy of ${targets.map((t) => t.domain).join(" or ")}.`;
		}
	}
	return "";
});

// The nightly core update policy: the site's override ("" for the
// default) and the default from its environment and tier.
const corePolicyDraft = ref<CoreUpdatePolicy | "">("");
watch(
	() => site.value?.core_update_policy,
	(policy) => {
		corePolicyDraft.value = policy ?? "";
	},
	{ immediate: true },
);
const coreDefaultPolicy = computed<CoreUpdatePolicy>(
	() => site.value?.core_update_default ?? "vuln_minor",
);
const savingCorePolicy = ref(false);
const coreEffectivePolicy = computed<CoreUpdatePolicy>(
	() => site.value?.core_update_policy ?? coreDefaultPolicy.value,
);
const corePolicyOptions = Object.entries(corePolicyLabels) as [
	CoreUpdatePolicy,
	string,
][];

const onCorePolicyChange = async () => {
	if (!site.value) return;
	const previous = site.value.core_update_policy ?? "";
	savingCorePolicy.value = true;
	try {
		await dataStore.setCoreUpdatePolicy(
			site.value.id,
			corePolicyDraft.value || null,
		);
		toast.addToast("Nightly core updates updated.", "success");
	} catch (e) {
		corePolicyDraft.value = previous;
		toast.addToast(
			"Failed to update nightly core updates: " +
				(e instanceof Error ? e.message : String(e)),
			"error",
		);
	} finally {
		savingCorePolicy.value = false;
	}
};

// The nightly plugin update policy, as the core one above.
const pluginPolicyDraft = ref<PluginUpdatePolicy | "">("");
watch(
	() => site.value?.plugin_update_policy,
	(policy) => {
		pluginPolicyDraft.value = policy ?? "";
	},
	{ immediate: true },
);
const pluginDefaultPolicy = computed<PluginUpdatePolicy>(
	() => site.value?.plugin_update_default ?? "vuln",
);
const savingPluginPolicy = ref(false);
const pluginEffectivePolicy = computed<PluginUpdatePolicy>(
	() => site.value?.plugin_update_policy ?? pluginDefaultPolicy.value,
);
const pluginPolicyOptions = Object.entries(pluginPolicyLabels) as [
	PluginUpdatePolicy,
	string,
][];

const onPluginPolicyChange = async () => {
	if (!site.value) return;
	const previous = site.value.plugin_update_policy ?? "";
	savingPluginPolicy.value = true;
	try {
		await dataStore.setPluginUpdatePolicy(
			site.value.id,
			pluginPolicyDraft.value || null,
		);
		toast.addToast("Nightly plugin updates updated.", "success");
	} catch (e) {
		pluginPolicyDraft.value = previous;
		toast.addToast(
			"Failed to update nightly plugin updates: " +
				(e instanceof Error ? e.message : String(e)),
			"error",
		);
	} finally {
		savingPluginPolicy.value = false;
	}
};

const history = computed(() =>
	site.value ? monitorStore.historyByDomain[site.value.domain] || [] : [],
);

// The site's status history: loaded for this site only, and refreshed at
// the monitor interval while the page is open and visible.
const historyPoller = createPoller(
	() => {
		if (site.value) return monitorStore.fetchSiteHistory(site.value.domain);
	},
	() => settingsStore.monitorRefreshInterval * 1000,
	{ pauseWhenHidden: true },
);
watch(
	() => site.value?.domain,
	(domain) => {
		historyPoller.stop();
		if (!domain) return;
		void monitorStore.fetchSiteHistory(domain);
		historyPoller.start();
	},
	{ immediate: true },
);
onUnmounted(() => historyPoller.stop());

const sitePlugins = computed(() => {
	const enrichedSite = dataStore.enrichedSites.find(
		(s) => s.id === siteId.value,
	);
	if (!enrichedSite) return [];

	return enrichedSite.plugins.map((plugin) => {
		// Filter relevant vulnerabilities for this plugin on this site
		const vulns = enrichedSite.vulnerabilities.filter(
			(v) => v.slug === plugin.name,
		);

		const vulnItems = vulns.map(toVulnListItem);
		return {
			...plugin,
			vulnerabilities: vulns,
			vulnItems,
			suppressed: vulns.length > 0 && vulns.every((v) => v.suppressed),
		};
	});
});

const vulnerablePlugins = computed(() =>
	sitePlugins.value.filter((p) => p.vulnerabilities.length > 0),
);

// Plugins whose vulnerabilities are shown in a row under theirs.
const openVulnRows = ref(new Set<string>());
const allVulnRowsOpen = computed(
	() =>
		vulnerablePlugins.value.length > 0 &&
		vulnerablePlugins.value.every((p) => openVulnRows.value.has(p.name)),
);
function toggleVulnRow(name: string) {
	const open = new Set(openVulnRows.value);
	if (!open.delete(name)) open.add(name);
	openVulnRows.value = open;
}
// The whole Vulns cell toggles (the badge alone is a small target); the
// rest of the row still opens the plugin page. A click on the button inside
// (or Enter on it) bubbles here too.
function onVulnCellClick(
	event: MouseEvent,
	plugin: { name: string; vulnerabilities: unknown[] },
) {
	if (!plugin.vulnerabilities.length) return;
	event.stopPropagation();
	toggleVulnRow(plugin.name);
}
function toggleAllVulnRows() {
	openVulnRows.value = allVulnRowsOpen.value
		? new Set()
		: new Set(vulnerablePlugins.value.map((p) => p.name));
}

/** Whether updating fixes a plugin's vulnerabilities, in one line. */
function pluginFixNote(plugin: {
	version: string;
	update: string;
	vulnItems: VulnListItem[];
}): string {
	const items = plugin.vulnItems;
	const n = items.length;
	const fixedIn = fixedInAll(items);
	const noFix = items.filter((i) => i.unfixed || !i.fixedIn).length;
	// What fixes the rest, after an update that fixes some.
	const rest = fixedIn
		? `all are fixed in ${fixedIn}`
		: `${noFix} ${noFix === 1 ? "has" : "have"} no known fixed version`;
	const update = availablePluginUpdate(plugin);
	if (update) {
		const fixed = items.filter(
			(i) =>
				!i.unfixed &&
				i.fixedIn &&
				compareVersions(update, i.fixedIn) >= 0,
		).length;
		if (fixed === n) {
			return `Updating to ${update} fixes ${n === 1 ? "it" : `all ${n}`}.`;
		}
		if (fixed > 0) {
			return `Updating to ${update} fixes ${fixed} of ${n}; ${rest}.`;
		}
		return fixedIn
			? `Fixed in ${fixedIn}; the available update (${update}) doesn't fix ${n === 1 ? "it" : "them"}.`
			: `The available update (${update}) doesn't fix ${n === 1 ? "it" : "them"}; ${rest}.`;
	}
	if (fixedIn) {
		return `Fixed in ${fixedIn}; no update is available on this site yet.`;
	}
	return noFix === n
		? `No fixed version is known${n === 1 ? "" : " for any of them"}.`
		: `${noFix} of ${n} have no known fixed version.`;
}

// Vulnerabilities in the site's WordPress core version. Suppressed ones (the
// site, its server or the vulnerability is ignored) stay listed but marked.
const coreVulns = computed(
	() =>
		dataStore.enrichedSites.find((s) => s.id === siteId.value)
			?.coreVulnerabilities ?? [],
);
const coreVulnsSuppressed = computed(
	() =>
		coreVulns.value.length > 0 &&
		coreVulns.value.every((v) => v.suppressed),
);
const coreVulnItems = computed<VulnListItem[]>(() =>
	coreVulns.value.map((v) => ({
		uuid: v.uuid,
		name: v.name,
		link: v.source.find((s) => s.link)?.link,
		cvss: cvssOf(v),
		suppressed: v.suppressed,
	})),
);
const coreVulnsMaxCvss = computed(() => maxVulnCvss(coreVulnItems.value));

// "Mark patched…" on a core or plugin vulnerability: a backport rule for
// the version installed on this site.
const backportTarget = ref<{
	type: "core" | "plugin";
	slug: string;
	item: VulnListItem;
	version: string;
} | null>(null);
const showBackportModal = ref(false);
function openBackport(
	type: "core" | "plugin",
	slug: string,
	item: VulnListItem,
	version: string,
) {
	backportTarget.value = { type, slug, item, version };
	showBackportModal.value = true;
}

/** Where the site's plugin and core data comes from, and how fresh it is. */
const wpDataSource = computed(() => {
	const agent = site.value?.agent_wp;
	if (!agent) return "SSH refresh";
	let text = agent.collected_at
		? `jman-agent, ${formatDate(agent.collected_at)}`
		: "SSH refresh (jman-agent hasn't collected it yet)";
	if (agent.error) {
		text += ` · last attempt failed: ${agent.error}`;
	}
	return text;
});

// The WP_ENVIRONMENT_TYPE a site of each environment gets; WordPress has
// no archived type. Unclassified sites are left alone.
const wpEnvironmentFor: Record<string, string> = {
	production: "production",
	staging: "staging",
	archived: "staging",
	development: "development",
};
const wpEnvironmentTypes = ["production", "staging", "development", "local"];

// The site's WP_ENVIRONMENT_TYPE from wp-config.php, and what jman sets it
// to when it differs.
const wpEnvironmentText = computed(() => {
	const flags = site.value?.wp_flags;
	if (!flags || flags.wp_environment_type == null) return "";
	if (flags.wp_environment_computed) {
		return "set by an expression in wp-config.php (not changed by jman)";
	}
	const value = flags.wp_environment_type;
	const effective = wpEnvironmentTypes.includes(value) ? value : "production";
	let text = value === "" ? "not set (production)" : value;
	if (value !== "" && effective !== value) text += " (production)";
	const want = wpEnvironmentFor[site.value?.environment ?? ""];
	if (want && want !== effective) text += ` · jman is setting it to ${want}`;
	return text;
});

const siteInfoItems = computed(() => {
	if (!site.value) return [];
	const items: InfoItem[] = [
		{ label: "Site ID", value: site.value.id, copyable: true },
		{ label: "Provider", value: providerLabel(site.value.provider) },
	];
	if (site.value.provider_site_id) {
		items.push({
			label: `${providerLabel(site.value.provider)} ID`,
			value: site.value.provider_site_id,
			copyable: true,
		});
	}
	items.push(
		{
			label: "Domain",
			value: site.value.domain,
			copyable: true,
			isLink: true,
			href: site.value.domain.startsWith("http")
				? site.value.domain
				: `https://${site.value.domain}`,
		},
		{ label: "PHP Version", value: site.value.php_version || "—" },
		{ label: "WordPress", value: site.value.is_wordpress ? "Yes" : "No" },
		{ label: "Server", value: serverName.value || "No server" },
		{
			label: "Connection",
			value: connectionLabel(site.value.connection_type),
		},
	);

	if (site.value.site_user) {
		items.push({
			label: "System User",
			value: site.value.site_user,
			copyable: true,
			secondaryCopyValue: site.value.ssh || undefined,
			secondaryCopyTitle: site.value.ssh
				? `Copy connection string: ${site.value.ssh}`
				: undefined,
		});
	}

	if (site.value.wp_flags) {
		items.push({
			label: "Multisite",
			value: site.value.wp_flags.is_multisite ? "Yes" : "No",
		});
		items.push({
			label: "File Mods Allowed",
			value: !site.value.wp_flags.disallow_file_mods ? "Yes" : "No",
		});
		if (wpEnvironmentText.value) {
			items.push({
				label: "WP Environment",
				value: wpEnvironmentText.value,
			});
		}
	}

	if (site.value.database?.table_prefix) {
		items.push({
			label: "Table Prefix",
			value: site.value.database.table_prefix,
			copyable: true,
		});
	}

	if (site.value.disk_usage) {
		items.push({
			label: "Disk Usage",
			value: formatBytes(site.value.disk_usage.bytes_used),
		});
	}

	if (site.value.is_wordpress) {
		items.push({ label: "Plugin & Core Data", value: wpDataSource.value });
	}

	items.push({ label: "Status", value: site.value.status });
	return items;
});

// Host for the "user@host" copy shortcut: prefer the server's IP (what SSH
// actually needs), then its name.
function connectionLabel(type: string | undefined): string {
	switch (type) {
		case "agent":
			return "jman-agent";
		case "ssh":
			return "SSH";
		case "none":
			return "None";
		default:
			return "—";
	}
}

const serverInfoItems = computed(() => {
	if (!server.value) return [];
	const items: InfoItem[] = [
		{ label: "Server Name", value: server.value.name, copyable: true },
		{ label: "Provider", value: providerLabel(server.value.provider) },
	];
	if (server.value.is_logical) {
		items.push({ label: "Type", value: "Logical (no host)" });
	}
	if (server.value.ip_address) {
		items.push({
			label: "IP Address",
			value: server.value.ip_address,
			copyable: true,
		});
	}
	if (server.value.ubuntu_version) {
		items.push({ label: "Ubuntu", value: server.value.ubuntu_version });
	}
	if (server.value.provider_name) {
		items.push({ label: "Hosting", value: server.value.provider_name });
	}

	if (server.value.disk_space && server.value.disk_space.total > 0) {
		const used = server.value.disk_space.used;
		const total = server.value.disk_space.total;
		const percent = Math.round((used / total) * 100);
		items.push({
			label: "Disk Space",
			value: `${formatBytes(used)} / ${formatBytes(total)} (${percent}% used)`,
		});
	}

	return items;
});

type Tab =
	| "overview"
	| "updates"
	| "environments"
	| "users"
	| "mail"
	| "traffic"
	| "ledger";

// The tabs replace the history entry, so the back link (and browser back)
// return to the list the site was opened from.
const tabs = computed<RouteTab[]>(() => {
	const to = (tab: Tab) => ({
		name: "site-detail",
		params: { id: props.id, tab: tab === "overview" ? "" : tab },
	});
	const s = site.value;
	const enriched = dataStore.enrichedSites.find((e) => e.id === siteId.value);
	const vulns = enriched
		? enriched.vulnerabilities.filter((v) => !v.suppressed).length +
			enriched.coreVulnerabilities.filter((v) => !v.suppressed).length
		: 0;
	const list: RouteTab[] = [
		{ key: "overview", label: "Overview", to: to("overview") },
		{
			key: "updates",
			label: "Plugins & core",
			to: to("updates"),
			count: vulns,
		},
	];
	if (environments.value.length) {
		list.push({
			key: "environments",
			label: "Environments",
			to: to("environments"),
		});
	}
	if (s?.is_wordpress) {
		list.push(
			{ key: "users", label: "Users", to: to("users") },
			{ key: "mail", label: "Mail", to: to("mail") },
		);
	}
	list.push(
		{ key: "traffic", label: "Traffic", to: to("traffic") },
		{ key: "ledger", label: "Update ledger", to: to("ledger") },
	);
	return list;
});

const activeTab = computed<Tab>(() => {
	const t = (props.tab || "overview") as Tab;
	return tabs.value.some((x) => x.key === t) ? t : "overview";
});

usePageTitle(() => site.value?.domain);

const goToPlugin = (name: string) => {
	router.push({
		name: "plugin-detail",
		params: { name },
	});
};

const goToOrganization = () => {
	if (organization.value) {
		router.push({
			name: "organization-detail",
			params: { id: organization.value.id.toString() },
		});
	}
};

// --- Plugin management ---
const canManagePlugins = computed(
	() => authStore.canExecute && !!site.value?.can_wp_cli,
);
const showInstallModal = ref(false);

/** Plugins with a cached update and no job already queued on them. */
const updatablePlugins = computed(() =>
	sitePlugins.value.filter(
		(p) =>
			availablePluginUpdate(p) &&
			!jobsStore.pendingAction(siteId.value, p.name),
	),
);
const vulnerableUpdatable = computed(() =>
	updatablePlugins.value.filter((p) =>
		p.vulnerabilities.some((v) => !v.suppressed),
	),
);

async function checkPluginUpdates() {
	if (!site.value) return;
	try {
		const updates = await pluginUpdatesStore.checkSite(site.value.id);
		toast.addToast(
			updates.length
				? `${updates.length} plugin update${updates.length === 1 ? "" : "s"} available on ${site.value.domain}.`
				: `All plugins on ${site.value.domain} are up to date.`,
			updates.length ? "info" : "success",
		);
	} catch (e: any) {
		toast.addToast(`Failed to check plugin updates: ${e.message}`, "error");
	}
}

// --- Update locks ---
const siteLocks = computed(() => dataStore.getSiteLocks(siteId.value));
const lockedPlugins = computed(() => [...siteLocks.value.plugins.values()]);
const hasLocks = computed(
	() => !!siteLocks.value.site || lockedPlugins.value.length > 0,
);
const showLockModal = ref(false);

/**
 * Automatic updates that bypass jman's locks: WordPress's own major core
 * updates on a locked site, and plugin auto-updates of locked plugins.
 * "unknown" when no agent (or an old one) reported the core setting.
 */
const coreAutoUpdates = computed<"major" | "unknown" | null>(() => {
	if (!siteLocks.value.site) return null;
	const setting = site.value?.wp_flags?.auto_update_core;
	if (!setting) return "unknown";
	return setting === "true" ? "major" : null;
});
const autoUpdatingLockedPlugins = computed(() =>
	sitePlugins.value
		.filter(
			(p) =>
				(p.autoUpdate === true || p.autoUpdate === "on") &&
				dataStore.isPluginLocked(siteId.value, p.name),
		)
		.map((p) => p.name),
);

function lockLabel(lock: { created_by: string; created_at: string }) {
	return `${lock.created_by || "unknown"}, ${formatDate(lock.created_at)}`;
}

async function unlockSite() {
	const lock = siteLocks.value.site;
	if (!site.value || !lock) return;
	const plugins = lockedPlugins.value.length;
	const ok = await confirm(
		`Remove the update lock of ${site.value.domain}? Bulk updates will install the latest versions again.` +
			(plugins
				? ` The ${plugins} plugin lock${plugins === 1 ? "" : "s"} on this site stay in place.`
				: ""),
		{ confirmLabel: "Unlock" },
	);
	if (!ok) return;
	try {
		await dataStore.unlockUpdates(site.value.id, lock.id);
	} catch (e: any) {
		toast.addToast(
			`Failed to unlock ${site.value.domain}: ${e.message}`,
			"error",
		);
	}
}

/** Queues one background job updating the given plugins. */
async function updatePlugins(plugins: { name: string }[], vulnerable: boolean) {
	if (!site.value || plugins.length === 0) return;
	const what = vulnerable ? "vulnerable plugin" : "plugin";
	const locked = plugins.filter((p) =>
		dataStore.isPluginLocked(siteId.value, p.name),
	).length;
	const lockNote = locked
		? ` ${locked === plugins.length ? (locked === 1 ? "It is" : "All are") : `${locked} of them are`} update-locked and only get fix releases.`
		: "";
	const ok = await confirm(
		`Update ${plugins.length} ${what}${plugins.length === 1 ? "" : "s"} on ${site.value.domain}?${lockNote}`,
		{ confirmLabel: "Update" },
	);
	if (!ok) return;
	try {
		await jobsStore.enqueue([
			{ site_id: site.value.id, plugins: plugins.map((p) => p.name) },
		]);
	} catch (e: any) {
		toast.addToast(`Failed to queue plugin updates: ${e.message}`, "error");
	}
}

// WordPress Core update card state
const isCheckingCoreUpdate = ref(false);
// Set while the request to queue a core update is in flight; the job
// store tracks the job itself, so the button state survives reloads.
const queueingCoreTarget = ref<"minor" | "major" | null>(null);
const coreJob = computed(() =>
	site.value ? jobsStore.activeCoreJob(site.value.id) : undefined,
);
const isUpdatingCore = computed(() => {
	const target =
		queueingCoreTarget.value ?? coreJob.value?.payload.target ?? null;
	return { minor: target === "minor", major: target === "major" };
});

async function checkCoreUpdate() {
	if (!site.value) return;
	isCheckingCoreUpdate.value = true;
	try {
		await coreUpdateStore.checkCoreUpdate(site.value.id);
	} catch (e: any) {
		toast.addToast(
			`Failed to check WordPress core updates: ${e.message}`,
			"error",
		);
	} finally {
		isCheckingCoreUpdate.value = false;
	}
}

async function runCoreUpdate(target: "minor" | "major") {
	if (!site.value) return;
	const allowMajor = target === "major" && !!siteLocks.value.site;
	if (allowMajor) {
		const ok = await confirm(
			`${site.value.domain} is update-locked. Update WordPress from ${site.value.wp_core?.version ?? "?"} to ${site.value.wp_core?.major_update ?? "the latest version"}? The lock stays in place.`,
			{ confirmLabel: "Update anyway", danger: true },
		);
		if (!ok) return;
	}
	queueingCoreTarget.value = target;
	try {
		await coreUpdateStore.updateCore(site.value.id, target, allowMajor);
	} catch {
		// The store already surfaces a toast with the error detail.
	} finally {
		queueingCoreTarget.value = null;
	}
}

const showLinkModal = ref(false);
const organizationSearchQuery = ref("");
const searchResults = ref<Organization[]>([]);
const isSearching = ref(false);
let searchTimeout: number | null = null;
let abortController: AbortController | null = null;

const handleSearch = () => {
	if (searchTimeout) {
		clearTimeout(searchTimeout);
	}

	if (organizationSearchQuery.value.length < 2) {
		searchResults.value = [];
		isSearching.value = false;
		if (abortController) {
			abortController.abort();
			abortController = null;
		}
		return;
	}

	searchTimeout = window.setTimeout(async () => {
		if (abortController) {
			abortController.abort();
		}
		abortController = new AbortController();
		isSearching.value = true;

		try {
			await organizationStore.fetchOrganizations(
				organizationSearchQuery.value,
				abortController.signal,
			);
			searchResults.value = organizationStore.organizations;
		} catch (e: any) {
			if (e.name !== "AbortError") {
				console.error("Search failed", e);
			}
		} finally {
			if (!abortController?.signal.aborted) {
				isSearching.value = false;
			}
		}
	}, 300);
};

const linkOrganization = async (organizationId: number) => {
	try {
		await organizationStore.linkSiteToOrganization(
			siteId.value,
			organizationId,
		);
		dataStore.setSiteOrganizationLink(siteId.value, organizationId);
		await dataStore.refreshData();
		organization.value = await organizationStore.getOrganizationForSite(
			siteId.value,
		);
		if (organization.value) {
			contacts.value = await organizationStore.fetchOrganizationContacts(
				organization.value.id,
			);
		}
		showLinkModal.value = false;
	} catch (e: any) {
		toast.addToast("Failed to link organization: " + e.message, "error");
	}
};

const unlinkOrganization = async () => {
	if (!(await confirm("Are you sure you want to unlink this organization?")))
		return;
	try {
		await organizationStore.unlinkSite(siteId.value);
		dataStore.setSiteOrganizationLink(siteId.value, undefined);
		await dataStore.refreshData();
		organization.value = null;
		contacts.value = [];
	} catch (e: any) {
		toast.addToast("Failed to unlink organization: " + e.message, "error");
	}
};
</script>

<template>
	<div class="view-container">
		<ViewHeader
			:title="site?.domain ?? 'Site'"
			:back="{ label: 'Sites', to: { name: 'sites' } }"
		>
			<template v-if="site" #subtitle>
				<span
					v-if="site.environment"
					class="status-badge badge-sm"
					:class="site.environment"
				>
					{{ site.environment }}
				</span>
				<template v-if="linkedProductionSite">
					of
					<RouterLink
						:to="{
							name: 'site-detail',
							params: { id: linkedProductionSite.id },
						}"
						>{{ linkedProductionSite.domain }}</RouterLink
					>
				</template>
				<span
					v-if="site.environment === 'production' && site.tier"
					class="status-badge badge-sm tier"
				>
					{{ dataStore.tierName(site.tier) }}
				</span>
				<span
					v-else-if="linkedProductionSite?.tier"
					class="status-badge badge-sm tier"
					title="The production site's tier"
				>
					{{ dataStore.tierName(linkedProductionSite.tier) }}
				</span>
				<template v-if="serverName"> · {{ serverName }}</template>
			</template>
			<template v-if="site && authStore.canEdit" #actions>
				<button
					class="btn btn-outline btn-sm"
					@click="showEnvironmentModal = true"
				>
					<AppIcon name="edit" size="14" />
					Edit environment
				</button>
			</template>
			<template v-if="site" #tabs>
				<RouteTabs
					:tabs="tabs"
					:active="activeTab"
					label="Site sections"
					replace
				/>
			</template>
		</ViewHeader>

		<main v-if="site" class="content">
			<template v-if="activeTab === 'overview'">
				<div v-if="environmentSuggestion" class="flex-row gap-3 mb-4">
					<span class="text-muted">{{ environmentSuggestion }}</span>
					<button
						class="btn btn-outline btn-sm"
						@click="showEnvironmentModal = true"
					>
						Link environments…
					</button>
				</div>

				<div class="detail-layout detail-aside-first">
					<aside class="detail-aside">
						<div class="grid-2-cols">
							<InfoCard
								title="Site Information"
								:items="siteInfoItems"
							/>
							<InfoCard
								v-if="server"
								title="Server Information"
								:items="serverInfoItems"
							/>
						</div>

						<NotesWidget parent-type="Site" :parent-id="site.id" />
					</aside>
					<div class="detail-main">
						<div class="mt-4">
							<MonitorHistoryCard
								:history="history"
								:domain="site.domain"
								:site-id="site.id"
								:server-id="site.server_id"
							/>
						</div>
						<section class="card mt-4">
							<div class="card-header">
								<h2>Organization Information</h2>
								<div class="flex-row gap-3">
									<button
										v-if="organization && authStore.canEdit"
										class="btn btn-text danger"
										@click="unlinkOrganization"
									>
										Unlink
									</button>
									<button
										v-if="organization"
										class="btn btn-outline btn-sm"
										@click="goToOrganization"
									>
										View Organization
									</button>
									<button
										v-if="
											!organization && authStore.canEdit
										"
										class="btn btn-primary btn-sm"
										@click="showLinkModal = true"
									>
										Link Organization
									</button>
								</div>
							</div>

							<div v-if="organization">
								<div class="info-grid">
									<div class="info-item">
										<span class="label">Name</span>
										<span class="value">{{
											organization.name
										}}</span>
									</div>
									<div
										v-if="organization.vat_number"
										class="info-item"
									>
										<span class="label">VAT Number</span>
										<span class="value">{{
											organization.vat_number
										}}</span>
									</div>
								</div>

								<div v-if="contacts.length > 0" class="mt-4">
									<h3 class="sub-text font-medium mb-4">
										Contacts
									</h3>
									<div class="table-container">
										<table class="data-table">
											<thead>
												<tr>
													<th>Name</th>
													<th>Type</th>
													<th>Email</th>
												</tr>
											</thead>
											<tbody>
												<tr
													v-for="contact in contacts"
													:key="contact.id"
												>
													<td class="font-medium">
														{{ contact.name }}
													</td>
													<td>
														<span
															:class="[
																'status-badge',
																'badge-sm',
																contact.type.toLowerCase(),
															]"
														>
															{{ contact.type }}
														</span>
													</td>
													<td class="text-muted">
														{{
															contact.email || "—"
														}}
													</td>
												</tr>
											</tbody>
										</table>
									</div>
								</div>
							</div>
							<div v-else class="empty-state">
								No organization linked to this site.
							</div>
						</section>
					</div>
				</div>
			</template>
			<template v-if="activeTab === 'updates'">
				<section class="card mt-4">
					<div class="card-header">
						<h2>Update Lock</h2>
						<div
							v-if="authStore.canExecute && site.can_wp_cli"
							class="flex-row gap-2"
						>
							<template v-if="siteLocks.site">
								<button
									class="btn btn-outline btn-sm"
									@click="showLockModal = true"
								>
									Edit comment
								</button>
								<button
									class="btn btn-outline btn-sm"
									@click="unlockSite"
								>
									Unlock
								</button>
							</template>
							<button
								v-else
								class="btn btn-outline btn-sm"
								@click="showLockModal = true"
							>
								<AppIcon name="lock" size="14" /> Lock updates
							</button>
						</div>
					</div>

					<div v-if="siteLocks.site" class="info-item">
						<span class="label">Site</span>
						<span class="value">
							<span class="status-badge badge-sm warning">
								<AppIcon name="lock" size="11" /> Fix releases
								only
							</span>
							{{ siteLocks.site.comment || "No comment" }}
							<span class="text-muted">
								({{ lockLabel(siteLocks.site) }})
							</span>
						</span>
					</div>
					<p v-else class="text-muted">
						Updates on this site aren't locked.
						{{
							lockedPlugins.length
								? "Locked plugins only get fix releases."
								: "Lock the site, or single plugins below, to only allow fix-release updates."
						}}
					</p>

					<div
						v-for="lock in lockedPlugins"
						:key="lock.id"
						class="info-item"
					>
						<span class="label">{{ lock.plugin }}</span>
						<span class="value">
							{{ lock.comment || "No comment" }}
							<span class="text-muted"
								>({{ lockLabel(lock) }})</span
							>
						</span>
					</div>

					<p
						v-if="coreAutoUpdates === 'major'"
						class="confirm-option-warning"
					>
						WordPress installs major core updates on its own on this
						site (WP_AUTO_UPDATE_CORE or the wp-admin setting),
						which the lock can't stop.
					</p>
					<p
						v-else-if="coreAutoUpdates === 'unknown'"
						class="confirm-option-warning"
					>
						WordPress's own core auto-update setting is unknown for
						this site, so it may install major updates despite the
						lock.
					</p>
					<p
						v-if="hasLocks && autoUpdatingLockedPlugins.length"
						class="confirm-option-warning"
					>
						WordPress auto-updates these locked plugins on its own,
						which the lock can't stop:
						{{ autoUpdatingLockedPlugins.join(", ") }}.
					</p>
				</section>

				<section class="card mt-4">
					<div class="card-header">
						<h2>WordPress Core</h2>
						<button
							v-if="authStore.canExecute && site.can_wp_cli"
							class="btn btn-outline btn-sm"
							:disabled="isCheckingCoreUpdate"
							@click="checkCoreUpdate"
						>
							{{
								isCheckingCoreUpdate
									? "Checking..."
									: "Check for Updates"
							}}
						</button>
					</div>

					<p v-if="!site.can_wp_cli" class="text-muted">
						Core and plugin updates require WP-CLI access to this
						site.
					</p>

					<div class="info-item">
						<span class="label">Installed Version</span>
						<span class="value flex-row items-center gap-2">
							{{
								site.wp_core ? site.wp_core.version : "Unknown"
							}}
							<span
								v-if="
									site.wp_core &&
									!site.wp_core.minor_update &&
									!site.wp_core.major_update
								"
								class="status-badge badge-sm active"
							>
								Up to date
							</span>
							<span
								v-if="site.wp_core?.minor_update"
								class="status-badge badge-sm warning"
							>
								Minor update available
							</span>
							<span
								v-if="site.wp_core?.major_update"
								class="status-badge badge-sm error"
							>
								Major update available
							</span>
							<span
								v-if="coreVulns.length"
								class="status-badge badge-sm"
								:class="
									coreVulnsSuppressed ? 'warning' : 'error'
								"
								:title="
									coreVulnsSuppressed
										? 'All vulnerabilities are suppressed via ignore rules'
										: undefined
								"
							>
								{{ coreVulns.length }}
								{{
									coreVulns.length === 1
										? "vulnerability"
										: "vulnerabilities"
								}}
								<template v-if="coreVulnsMaxCvss != null">
									· max {{ coreVulnsMaxCvss.toFixed(1) }}
								</template>
							</span>
						</span>
					</div>

					<div class="info-item">
						<label for="core-update-policy" class="label"
							>Nightly Updates</label
						>
						<span class="value flex-row items-center gap-2">
							<select
								v-if="authStore.canEdit"
								id="core-update-policy"
								v-model="corePolicyDraft"
								:disabled="savingCorePolicy"
								@change="onCorePolicyChange"
							>
								<option value="">
									Default:
									{{ corePolicyLabels[coreDefaultPolicy] }}
								</option>
								<option
									v-for="[value, label] in corePolicyOptions"
									:key="value"
									:value="value"
								>
									{{ label }}
								</option>
							</select>
							<template v-else>
								{{ corePolicyLabels[coreEffectivePolicy] }}
								<span
									v-if="!site.core_update_policy"
									class="text-muted"
									>(default)</span
								>
							</template>
							<span
								v-if="
									coreEffectivePolicy === 'major' &&
									siteLocks.site
								"
								class="text-muted"
								title="An update-locked site only gets minor core updates"
							>
								<AppIcon name="lock" size="12" />
								Minor only while locked
							</span>
						</span>
					</div>
					<p
						v-if="dataStore.nightlyCoreUpdates?.enabled === false"
						class="text-muted"
					>
						Nightly core updates are off on this jman-api
						(nightlyCoreUpdates), so this setting has no effect
						until they're turned on.
					</p>

					<div
						v-if="
							authStore.canExecute &&
							site.can_wp_cli &&
							(site.wp_core?.minor_update ||
								site.wp_core?.major_update)
						"
						class="flex-row gap-3 mt-4"
					>
						<button
							v-if="site.wp_core?.minor_update"
							class="btn btn-primary btn-sm"
							:disabled="!!coreJob || !!queueingCoreTarget"
							@click="runCoreUpdate('minor')"
						>
							{{
								isUpdatingCore.minor
									? "Updating..."
									: `Update to ${site.wp_core.minor_update}`
							}}
						</button>
						<button
							v-if="site.wp_core?.major_update"
							class="btn btn-outline btn-sm"
							:disabled="!!coreJob || !!queueingCoreTarget"
							:title="
								siteLocks.site
									? 'Update-locked: asks for confirmation'
									: undefined
							"
							@click="runCoreUpdate('major')"
						>
							<AppIcon
								v-if="siteLocks.site"
								name="lock"
								size="12"
							/>
							{{
								isUpdatingCore.major
									? "Updating..."
									: `Update to ${site.wp_core.major_update}`
							}}
						</button>
					</div>

					<div v-if="coreVulnItems.length" class="mt-4">
						<VulnerabilityList
							:items="coreVulnItems"
							:can-mark-patched="authStore.canEdit"
							@mark-patched="
								(item: VulnListItem) =>
									openBackport(
										'core',
										'',
										item,
										site!.wp_core!.version,
									)
							"
						/>
					</div>
				</section>

				<section class="card mt-4">
					<div class="card-header">
						<h2>Installed Plugins ({{ sitePlugins.length }})</h2>
						<div
							v-if="canManagePlugins || vulnerablePlugins.length"
							class="plugin-card-actions"
						>
							<button
								v-if="vulnerablePlugins.length"
								class="btn btn-text btn-sm"
								@click="toggleAllVulnRows"
							>
								{{
									allVulnRowsOpen
										? "Hide vulnerabilities"
										: `Show vulnerabilities (${vulnerablePlugins.length} ${vulnerablePlugins.length === 1 ? "plugin" : "plugins"})`
								}}
							</button>
							<template v-if="canManagePlugins">
								<button
									class="btn btn-outline btn-sm"
									:disabled="
										pluginUpdatesStore.isChecking(site.id)
									"
									@click="checkPluginUpdates"
								>
									<span
										v-if="
											pluginUpdatesStore.isChecking(
												site.id,
											)
										"
										class="spinner spinner-small"
									></span>
									{{
										pluginUpdatesStore.isChecking(site.id)
											? "Checking…"
											: "Check for updates"
									}}
								</button>
								<button
									v-if="vulnerableUpdatable.length"
									class="btn btn-outline btn-sm"
									@click="
										updatePlugins(vulnerableUpdatable, true)
									"
								>
									Update vulnerable ({{
										vulnerableUpdatable.length
									}})
								</button>
								<button
									v-if="updatablePlugins.length"
									class="btn btn-primary btn-sm"
									@click="
										updatePlugins(updatablePlugins, false)
									"
								>
									Update all ({{ updatablePlugins.length }})
								</button>
								<button
									class="btn btn-primary btn-sm"
									@click="showInstallModal = true"
								>
									Install plugin
								</button>
							</template>
						</div>
					</div>
					<div class="info-item mb-4">
						<label for="plugin-update-policy" class="label"
							>Nightly Updates</label
						>
						<span class="value flex-row items-center gap-2">
							<select
								v-if="authStore.canEdit"
								id="plugin-update-policy"
								v-model="pluginPolicyDraft"
								:disabled="savingPluginPolicy"
								@change="onPluginPolicyChange"
							>
								<option value="">
									Default:
									{{
										pluginPolicyLabels[pluginDefaultPolicy]
									}}
								</option>
								<option
									v-for="[
										value,
										label,
									] in pluginPolicyOptions"
									:key="value"
									:value="value"
								>
									{{ label }}
								</option>
							</select>
							<template v-else>
								{{ pluginPolicyLabels[pluginEffectivePolicy] }}
								<span
									v-if="!site.plugin_update_policy"
									class="text-muted"
									>(default)</span
								>
							</template>
						</span>
						<p
							v-if="
								dataStore.nightlyCoreUpdates &&
								!dataStore.nightlyCoreUpdates.plugins_enabled
							"
							class="text-muted"
						>
							Nightly plugin updates are off on this jman-api
							(nightlyPluginUpdates), so this setting has no
							effect until they're turned on.
						</p>
					</div>
					<div class="table-container">
						<table class="data-table">
							<thead>
								<tr>
									<th>Plugin Name</th>
									<th>Version</th>
									<th>Status</th>
									<th>Vulns</th>
									<th
										v-if="canManagePlugins"
										class="text-right"
									>
										Actions
									</th>
								</tr>
							</thead>
							<tbody>
								<tr
									v-for="job in jobsStore.activeInstalls(
										site.id,
									)"
									:key="`install-${job.id}`"
								>
									<td
										:colspan="canManagePlugins ? 5 : 4"
										class="text-muted"
									>
										<span class="plugin-actions-pending">
											<span
												class="spinner spinner-small"
											></span>
											{{
												job.status === "queued"
													? "Queued install of"
													: "Installing"
											}}
											{{ job.payload.source }}…
										</span>
									</td>
								</tr>
								<tr v-if="sitePlugins.length === 0">
									<td
										:colspan="canManagePlugins ? 5 : 4"
										class="empty-state"
									>
										No plugins found.
									</td>
								</tr>
								<template
									v-for="plugin in sitePlugins"
									:key="plugin.name"
								>
									<tr
										class="clickable-row"
										@click="goToPlugin(plugin.name)"
									>
										<td class="font-medium">
											{{ plugin.name }}
											<span
												v-if="
													dataStore.isPluginLocked(
														site.id,
														plugin.name,
													)
												"
												class="status-badge badge-sm warning"
												:title="
													siteLocks.plugins.get(
														plugin.name,
													)?.comment ||
													siteLocks.site?.comment ||
													'Update-locked: fix releases only'
												"
											>
												<AppIcon
													name="lock"
													size="11"
												/>
												Locked
											</span>
										</td>
										<td class="text-muted">
											{{ plugin.version }}
											<span
												v-if="
													availablePluginUpdate(
														plugin,
													)
												"
												class="plugin-update-available"
												:title="`Update available: ${availablePluginUpdate(plugin)}`"
											>
												→
												{{
													availablePluginUpdate(
														plugin,
													)
												}}
											</span>
											<span
												v-else-if="
													blockedPluginUpdate(plugin)
												"
												class="plugin-update-blocked"
												:title="
													blockedPluginUpdate(plugin)!
														.reason
												"
											>
												→
												{{
													blockedPluginUpdate(plugin)!
														.version
												}}
												({{
													blockedPluginUpdate(plugin)!
														.label
												}})
											</span>
											<span
												v-if="
													plugin.update_no_package &&
													availablePluginUpdate(
														plugin,
													)
												"
												class="plugin-update-no-package"
												title="WordPress has no download for this update. For a premium plugin that nearly always means its license isn't active on this site; the update will likely fail."
											>
												<AppIcon
													name="alert"
													size="11"
												/>
												no package
											</span>
										</td>
										<td>
											<span
												:class="[
													'status-badge',
													'badge-sm',
													plugin.status.toLowerCase(),
												]"
											>
												{{ plugin.status }}
											</span>
										</td>
										<td
											:class="{
												'vuln-toggle-cell':
													plugin.vulnerabilities
														.length > 0,
											}"
											@click="
												onVulnCellClick($event, plugin)
											"
										>
											<button
												v-if="
													plugin.vulnerabilities
														.length > 0
												"
												class="vuln-toggle"
												:class="{
													open: openVulnRows.has(
														plugin.name,
													),
												}"
												:aria-expanded="
													openVulnRows.has(
														plugin.name,
													)
												"
												:title="`${plugin.vulnerabilities.length} vulnerabilities${plugin.suppressed ? ' (suppressed)' : ''}: show them here`"
											>
												<span
													class="status-badge badge-sm"
													:class="
														plugin.suppressed
															? 'warning'
															: 'error'
													"
												>
													{{
														plugin.vulnerabilities
															.length
													}}
												</span>
												<AppIcon
													name="chevron-right"
													size="12"
													class="chevron"
												/>
											</button>
											<span v-else class="text-muted"
												>—</span
											>
										</td>
										<td v-if="canManagePlugins">
											<PluginRowActions
												:site-id="site.id"
												:site-name="site.domain"
												:plugin="plugin"
											/>
										</td>
									</tr>
									<tr
										v-if="openVulnRows.has(plugin.name)"
										class="vuln-detail-row"
									>
										<td :colspan="canManagePlugins ? 5 : 4">
											<div class="vuln-detail">
												<p class="vuln-detail-note">
													{{ pluginFixNote(plugin) }}
												</p>
												<VulnerabilityList
													:items="plugin.vulnItems"
													:can-mark-patched="
														authStore.canEdit
													"
													@mark-patched="
														(item: VulnListItem) =>
															openBackport(
																'plugin',
																plugin.name,
																item,
																plugin.version,
															)
													"
												/>
											</div>
										</td>
									</tr>
								</template>
							</tbody>
						</table>
					</div>
				</section>
				<SiteTextDiffCard
					v-if="site.is_wordpress"
					:site-id="site.id"
					:domain="site.domain"
				/>
			</template>
			<template v-if="activeTab === 'environments'">
				<SiteEnvironmentsTab :site="site" />
			</template>
			<template v-if="activeTab === 'users'">
				<SiteUsersCard v-if="site.is_wordpress" :site="site" />
			</template>
			<template v-if="activeTab === 'mail'">
				<SiteMailTab v-if="site.is_wordpress" :site="site" />
			</template>
			<template v-if="activeTab === 'traffic'">
				<SiteTrafficCard v-if="site.has_agent" :site-id="site.id" />
				<section v-else class="card mt-4">
					<div class="card-header">
						<h2>Traffic</h2>
					</div>
					<p class="text-muted">
						Traffic analytics require jman-agent on this site's
						server.
					</p>
				</section>
			</template>
			<template v-if="activeTab === 'ledger'">
				<section class="card mt-4">
					<div class="card-header">
						<h2>Update Ledger</h2>
						<button
							v-if="authStore.canEdit"
							class="btn btn-primary btn-sm"
							@click="showAddLedgerModal = true"
						>
							Log Manual Update
						</button>
					</div>
					<div class="table-container">
						<table class="data-table">
							<thead>
								<tr>
									<th>Type</th>
									<th>Status</th>
									<th>Details</th>
									<th>User</th>
									<th>Timestamp</th>
								</tr>
							</thead>
							<tbody>
								<tr
									v-if="
										!ledgerEntries ||
										ledgerEntries.length === 0
									"
								>
									<td colspan="5" class="empty-state">
										No update ledger entries recorded.
									</td>
								</tr>
								<tr
									v-for="entry in ledgerEntries || []"
									:key="entry.id"
								>
									<td>
										<span
											class="status-badge badge-sm info"
										>
											{{
												entry.update_type.toUpperCase()
											}}
										</span>
									</td>
									<td>
										<span
											:class="[
												'status-badge',
												'badge-sm',
												ledgerBadgeClass(entry.status),
											]"
											:title="ledgerTitle(entry)"
										>
											{{ entry.status }}
										</span>
									</td>
									<td
										class="font-xs text-muted"
										style="max-width: 350px"
									>
										<div
											style="
												display: flex;
												flex-direction: column;
											"
										>
											<div
												:style="
													isLedgerEntryExpanded(
														entry.id,
													)
														? 'white-space: pre-wrap; word-break: break-word;'
														: 'white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 100%;'
												"
											>
												{{
													isLedgerEntryExpanded(
														entry.id,
													)
														? formatLedgerDetails(
																entry,
															)
														: getFirstLine(entry)
												}}
											</div>
											<button
												v-if="hasMultipleLines(entry)"
												class="btn btn-text btn-sm mt-1 p-0 text-left"
												style="
													font-size: 11px;
													height: auto;
													min-height: 0;
													align-self: flex-start;
												"
												@click.stop="
													toggleExpandLedgerEntry(
														entry.id,
													)
												"
											>
												{{
													isLedgerEntryExpanded(
														entry.id,
													)
														? "Show Less"
														: "Show More"
												}}
											</button>
										</div>
									</td>
									<td class="font-medium">
										{{ entry.updated_by }}
									</td>
									<td class="text-muted">
										{{ formatDate(entry.updated_at) }}
									</td>
								</tr>
							</tbody>
						</table>
					</div>
				</section>
			</template>
		</main>
		<main v-else class="content mt-4">
			<div class="card">
				<LoadingSpinner
					v-if="dataStore.isLoading"
					message="Loading site details..."
				/>
				<div v-else class="empty-state">
					<p>Site not found.</p>
					<RouterLink :to="{ name: 'sites' }" class="back-btn mt-4">
						Go back to sites
					</RouterLink>
				</div>
			</div>
		</main>

		<PluginInstallModal
			v-if="site"
			:visible="showInstallModal"
			:site-id="site.id"
			:site-name="site.domain"
			@close="showInstallModal = false"
		/>

		<BackportRuleModal
			v-if="backportTarget"
			v-model="showBackportModal"
			:type="backportTarget.type"
			:slug="backportTarget.slug"
			:vuln-uuid="backportTarget.item.uuid"
			:vuln-name="backportTarget.item.name"
			:version="backportTarget.version"
		/>
		<UpdateLockModal
			v-if="site"
			v-model="showLockModal"
			:site-id="site.id"
			:site-name="site.domain"
			plugin=""
			:comment="siteLocks.site?.comment"
		/>
		<SiteEnvironmentModal
			v-if="site"
			v-model="showEnvironmentModal"
			:site="site"
		/>

		<!-- Link Organization Modal -->
		<div
			v-if="showLinkModal"
			class="modal-overlay"
			@click.self="showLinkModal = false"
		>
			<div class="modal-content card">
				<h2>Link Organization to Site</h2>
				<div class="content">
					<div class="form-group">
						<label for="org-search">Search Organization</label>
						<input
							id="org-search"
							v-model="organizationSearchQuery"
							type="text"
							placeholder="Type name or VAT..."
							@input="handleSearch"
						/>
					</div>

					<div
						v-if="searchResults.length > 0"
						class="table-container"
						style="max-height: 300px"
					>
						<table class="data-table">
							<tbody>
								<tr
									v-for="res in searchResults"
									:key="res.id"
									class="clickable-row"
									@click="linkOrganization(res.id)"
								>
									<td>
										<div class="font-medium">
											{{ res.name }}
										</div>
										<div
											v-if="res.vat_number"
											class="sub-text"
										>
											{{ res.vat_number }}
										</div>
									</td>
								</tr>
							</tbody>
						</table>
					</div>
					<div
						v-else-if="
							organizationSearchQuery.length >= 2 && !isSearching
						"
						class="empty-state"
					>
						No organizations found.
					</div>
					<div v-else-if="isSearching" class="empty-state">
						Searching...
					</div>

					<div class="form-actions">
						<button
							class="btn btn-outline"
							@click="showLinkModal = false"
						>
							Cancel
						</button>
					</div>
				</div>
			</div>
		</div>

		<!-- Add Ledger Modal -->
		<div
			v-if="showAddLedgerModal"
			class="modal-overlay"
			@click.self="showAddLedgerModal = false"
		>
			<div class="modal-content card modal-sm">
				<h2>Log Manual Update</h2>
				<div class="content mt-4">
					<div class="form-group mb-4">
						<label for="ledger-type">Update Type</label>
						<select id="ledger-type" v-model="newLedgerType">
							<option value="plugin">Plugin</option>
							<option value="core">WordPress Core</option>
							<option value="theme">Theme</option>
						</select>
					</div>

					<div class="form-group mb-4">
						<label for="ledger-status">Status</label>
						<select id="ledger-status" v-model="newLedgerStatus">
							<option value="full">Full (site up to date)</option>
							<option value="vuln">
								Vulnerable plugins updated
							</option>
							<option value="partial">Partial</option>
							<option value="failed">Failed</option>
						</select>
					</div>

					<div class="form-group mb-4">
						<label for="ledger-details"
							>Details / Notes (Optional)</label
						>
						<textarea
							id="ledger-details"
							v-model="newLedgerDetails"
							placeholder="E.g., Updated WooCommerce from WP Admin"
							rows="3"
						></textarea>
					</div>

					<div class="form-actions mt-4">
						<button
							class="btn btn-outline"
							@click="showAddLedgerModal = false"
						>
							Cancel
						</button>
						<button
							class="btn btn-primary"
							:disabled="isSavingLedger"
							@click="saveManualLedgerEntry"
						>
							{{ isSavingLedger ? "Saving..." : "Save Log" }}
						</button>
					</div>
				</div>
			</div>
		</div>
	</div>
</template>
