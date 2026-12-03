import { computed, toValue, type MaybeRefOrGetter } from "vue";
import { useDataStore } from "../stores/data";
import { useAuthStore } from "../stores/auth";
import { useUpdateJobsStore } from "../stores/updateJobs";
import { useToastStore } from "../stores/toast";
import { useConfirm } from "./useConfirm";
import { availablePluginUpdate } from "../utils/format";

/**
 * One plugin's installs across sites, which of them can be updated, and
 * the confirmed update that queues one background job per site. The
 * plugin page and the vulnerability groups in Monitoring share it, so
 * their "Update vulnerable" buttons pick the same sites.
 */
export function usePluginSiteUpdates(slug: MaybeRefOrGetter<string>) {
	const dataStore = useDataStore();
	const authStore = useAuthStore();
	const jobsStore = useUpdateJobsStore();
	const toast = useToastStore();
	const { confirm } = useConfirm();

	const info = computed(() =>
		dataStore.enrichedPlugins.find((i) => i.slug === toValue(slug)),
	);

	const sitesWithPlugin = computed(() => {
		const name = toValue(slug);
		const vulnerableSites = new Set(
			info.value?.vulnerabilities.flatMap((v) =>
				v.sites.map((s) => s.site_id),
			) || [],
		);

		const instances = dataStore.pluginsBySlugMap.get(name) || [];

		return instances
			.map((p) => {
				const site = dataStore.getSiteById(p.site_id);
				const enrichedSite = dataStore.enrichedSites.find(
					(s) => s.id === p.site_id,
				);

				// Check if this site specifically suppresses these vulnerabilities
				const isVulnerable = vulnerableSites.has(p.site_id);
				let suppressed = false;

				if (isVulnerable && enrichedSite) {
					const siteVulns = enrichedSite.vulnerabilities.filter(
						(v) => v.slug === name,
					);
					if (
						siteVulns.length > 0 &&
						siteVulns.every((v) => v.suppressed)
					) {
						suppressed = true;
					}
				}

				return {
					...p,
					site_domain: site ? site.domain : "Unknown Site",
					site_id: p.site_id,
					isVulnerable,
					suppressed,
					locked: dataStore.isPluginLocked(p.site_id, p.name),
					// Plugin changes run over WP-CLI.
					canManage: authStore.canExecute && !!site?.can_wp_cli,
				};
			})
			.sort((a, b) => a.site_domain.localeCompare(b.site_domain));
	});

	const manageableSites = computed(() =>
		sitesWithPlugin.value.filter((s) => s.canManage),
	);

	/** Sites with a cached update and no job already queued on the plugin. */
	const updatableSites = computed(() =>
		manageableSites.value.filter(
			(s) =>
				availablePluginUpdate(s) &&
				!jobsStore.pendingAction(s.site_id, s.name),
		),
	);
	const vulnerableUpdatable = computed(() =>
		updatableSites.value.filter((s) => s.isVulnerable && !s.suppressed),
	);

	/** Asks, then queues one background job per site. */
	async function updateSites(
		sites: { site_id: string; name: string; update_no_package?: boolean }[],
		vulnerable: boolean,
	) {
		if (sites.length === 0) return;
		const what = vulnerable ? "vulnerable site" : "site";
		const locked = sites.filter((s) =>
			dataStore.isPluginLocked(s.site_id, s.name),
		).length;
		const lockNote = locked
			? ` It is update-locked on ${locked === sites.length ? (locked === 1 ? "that site" : "all of them") : `${locked} of them`}, which only get fix releases.`
			: "";
		// Still queued: some updaters only supply the download when it starts.
		const noPackage = sites.filter((s) => s.update_no_package).length;
		const packageNote = noPackage
			? ` WordPress has no download for the update on ${noPackage === sites.length ? (noPackage === 1 ? "that site" : "any of them") : `${noPackage} of them`}: the license is probably not active there, and the update will likely fail.`
			: "";
		const ok = await confirm(
			`Update ${toValue(slug)} on ${sites.length} ${what}${sites.length === 1 ? "" : "s"}?${lockNote}${packageNote}`,
			{ confirmLabel: "Update" },
		);
		if (!ok) return;
		try {
			await jobsStore.enqueue(
				sites.map((s) => ({ site_id: s.site_id, plugins: [s.name] })),
			);
		} catch (e: any) {
			toast.addToast(
				`Failed to queue plugin updates: ${e.message}`,
				"error",
			);
		}
	}

	return {
		info,
		sitesWithPlugin,
		manageableSites,
		updatableSites,
		vulnerableUpdatable,
		updateSites,
	};
}
