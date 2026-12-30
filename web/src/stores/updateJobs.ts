import { defineStore } from "pinia";
import { computed, ref } from "vue";
import { useDataStore } from "./data";
import { useNotificationStore, type NotificationType } from "./notifications";
import { useSiteUsersStore } from "./siteUsers";
import { useAuthStore } from "./auth";
import { useDesktopNotifyStore } from "./desktopNotify";
import type {
	PluginActionKind,
	StagedPluginZip,
	ZipSourceSites,
	UpdateJob,
	UpdateJobKind,
	UpdateJobPriority,
	UpdateResult,
	UserCreateJobPayload,
} from "../types";
import { BASE_URL, handleErrorResponse, apiFetch } from "../utils/api";
import { failureCauseLabel } from "../utils/format";

/** How often the job list is polled while any job is queued or running. */
const POLL_INTERVAL_MS = 3000;

/** A job of one kind, with that kind's payload. */
type JobOfKind<K extends UpdateJobKind> = Extract<UpdateJob, { kind: K }>;

/** The plugins a plugin update or management job acts on. */
const jobPlugins = (job: UpdateJob) =>
	"plugins" in job.payload ? job.payload.plugins : [];

const isActive = (job: UpdateJob) =>
	job.status === "queued" || job.status === "running";

/**
 * The text diff (docs/update-text-diff.md) runs on for a while after its
 * job has finished: the pages are fetched again once the update is done.
 */
const textDiffRunning = (job: UpdateJob) =>
	job.text_diff_summary?.status === "running";

/** The job or its text diff is still going, so it is polled. */
const isBusy = (job: UpdateJob) => isActive(job) || textDiffRunning(job);

/** Whether a job's text diff found something worth reviewing. */
export const hasTextDiffFindings = (job: UpdateJob) => {
	const s = job.text_diff_summary;
	return s?.status === "done" && s.changed + s.errors + s.no_baseline > 0;
};

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;

const truncate = (msg: string) =>
	msg.length > 150 ? msg.substring(0, 147) + "..." : msg;

/** A failed job's message: why, when its output says, then the error. */
const failureText = (job: UpdateJob, r: UpdateResult | undefined) => {
	const error = truncate(job.error || r?.error || "Unknown error");
	const cause = r ? failureCauseLabel(r) : "";
	return cause ? `${cause}. ${error}` : error;
};

/** Present and past tense of each plugin management action, for messages. */
const ACTION_VERBS: Record<PluginActionKind, [string, string]> = {
	activate: ["Activating", "Activated"],
	deactivate: ["Deactivating", "Deactivated"],
	delete: ["Deleting", "Deleted"],
	uninstall: ["Uninstalling", "Uninstalled"],
};

const isPluginAction = (kind: UpdateJobKind): kind is PluginActionKind =>
	kind in ACTION_VERBS;

/** A user to create; the password goes to jman-api but never into the job. */
export type NewSiteUser = UserCreateJobPayload & { password: string };

/** What an install request installs: a slug or ZIP URL, or a ZIP file. */
export type InstallSource =
	| { source: string; activate: boolean }
	| { file: File; activate: boolean };

/**
 * Background plugin and core updates. jman-api runs each job (one site,
 * one or more plugins or WordPress core) on its own; this store queues
 * jobs, polls while any are active, applies finished results to the data
 * store and mirrors every job into the task center. Job state lives in
 * jman-api, so spinners survive reloads and show other users' updates too.
 */
export const useUpdateJobsStore = defineStore("updateJobs", () => {
	const dataStore = useDataStore();
	const notifications = useNotificationStore();
	const authStore = useAuthStore();
	const desktopNotify = useDesktopNotifyStore();
	const siteUsersStore = useSiteUsersStore();

	const jobs = ref<UpdateJob[]>([]);
	/**
	 * Site ID → when (ms) a job on that site last finished in this tab.
	 * Views watch this to reload data jman-api wrote, like the ledger.
	 */
	const lastFinishedBySite = ref<Record<string, number>>({});
	// Jobs seen while active, so a completion is handled exactly once and
	// jobs that had already finished before this tab loaded aren't toasted.
	const watched = new Set<number>();
	// The same for jobs seen while their text diff was still running.
	const busyWatched = new Set<number>();
	let pollTimer: ReturnType<typeof setTimeout> | null = null;

	const activeJobs = computed(() => jobs.value.filter(isActive));
	const busyJobs = computed(() => jobs.value.filter(isBusy));

	/**
	 * Site ID → plugin name → the kind of the oldest queued or running job
	 * acting on it (an update or a management action).
	 */
	const pendingBySite = computed(() => {
		const map = new Map<string, Map<string, UpdateJobKind>>();
		for (const job of activeJobs.value) {
			const plugins =
				job.kind === "install"
					? job.payload.plugin
						? [job.payload.plugin]
						: []
					: jobPlugins(job).map((p) => p.name);
			if (plugins.length === 0) continue;
			const names =
				map.get(job.site_id) ?? new Map<string, UpdateJobKind>();
			for (const name of plugins) {
				if (!names.has(name)) names.set(name, job.kind);
			}
			map.set(job.site_id, names);
		}
		return map;
	});

	/** The kind of job queued or running on a plugin, if any. */
	function pendingAction(
		siteId: string,
		pluginName: string,
	): UpdateJobKind | undefined {
		return pendingBySite.value.get(siteId)?.get(pluginName);
	}

	/**
	 * Queued or running plugin installs on a site; ZIP updates of installed
	 * plugins show as pending on the plugin instead (pendingAction).
	 */
	function activeInstalls(siteId: string): JobOfKind<"install">[] {
		return activeJobs.value.filter(
			(j): j is JobOfKind<"install"> =>
				j.kind === "install" &&
				j.site_id === siteId &&
				!j.payload.plugin,
		);
	}

	/** The queued or running core update job on a site, if any. */
	function activeCoreJob(siteId: string): JobOfKind<"core"> | undefined {
		return activeJobs.value.find(
			(j): j is JobOfKind<"core"> =>
				j.kind === "core" && j.site_id === siteId,
		);
	}

	// Vulnerability reports are reloaded once for jobs finishing together
	// (a bulk update finishes many in a row).
	let vulnRefreshTimer: ReturnType<typeof setTimeout> | null = null;
	function scheduleVulnRefresh() {
		if (vulnRefreshTimer !== null) clearTimeout(vulnRefreshTimer);
		vulnRefreshTimer = setTimeout(() => {
			vulnRefreshTimer = null;
			void dataStore.fetchVulnerabilities();
		}, 1000);
	}

	function handleFinished(job: UpdateJob) {
		if (job.kind === "user_create" || job.kind === "user_delete") {
			// The job refreshed jman-api's user list for the site.
			if (siteUsersStore.isLoaded) siteUsersStore.fetchAll(true);
		} else if (job.kind === "core") {
			if (job.core) dataStore.applyCoreUpdate(job.site_id, job.core);
			// Which core vulnerabilities apply depends on the new version.
			scheduleVulnRefresh();
		} else {
			// Which plugin vulnerabilities apply depends on the versions now
			// installed, which the job refreshed in jman-api.
			scheduleVulnRefresh();
			if (
				job.kind === "plugins" ||
				(job.kind === "install" && job.payload.plugin)
			) {
				// Show new versions right away; the reload below confirms them.
				for (const r of job.results) {
					if (r.status === "Updated") {
						dataStore.applyPluginUpdate(
							job.site_id,
							r.name,
							r.new_version,
						);
					}
				}
			}
			// The job refreshed jman-api's cached plugin list for the site.
			dataStore.reloadSitePlugins(job.site_id).catch((e) => {
				console.error("Failed to reload site plugins", e);
			});
		}
		lastFinishedBySite.value = {
			...lastFinishedBySite.value,
			[job.site_id]: Date.now(),
		};
	}

	/** What the task center shows for a job in its current state. */
	function describeJob(job: UpdateJob): {
		title: string;
		message: string;
		type: NotificationType;
	} {
		return withTextDiff(job, describeJobOnly(job));
	}

	/** Adds the text diff's state to a finished job's description. */
	function withTextDiff(
		job: UpdateJob,
		d: { title: string; message: string; type: NotificationType },
	): { title: string; message: string; type: NotificationType } {
		const s = job.text_diff_summary;
		if (!s || isActive(job)) return d;
		if (s.status === "running") {
			return {
				...d,
				type: "running",
				message: `${d.message} Checking the site's pages for changes…`,
			};
		}
		if (s.status === "interrupted") {
			return {
				...d,
				message: `${d.message} The page check was interrupted by a jman-api restart.`,
			};
		}
		const parts: string[] = [];
		if (s.errors) parts.push(`${plural(s.errors, "page")} broke`);
		if (s.changed)
			parts.push(`text changed on ${plural(s.changed, "page")}`);
		if (s.no_baseline) {
			parts.push(`${plural(s.no_baseline, "page")} couldn't be checked`);
		}
		if (parts.length === 0) return d;
		const found = parts.join(", ");
		return {
			...d,
			message: `${d.message} ${found.charAt(0).toUpperCase()}${found.slice(1)}.`,
			type: s.errors ? "error" : d.type === "success" ? "info" : d.type,
		};
	}

	function describeJobOnly(job: UpdateJob): {
		title: string;
		message: string;
		type: NotificationType;
	} {
		const site = dataStore.getSiteById(job.site_id)?.domain ?? job.site_id;
		if (job.kind === "user_create" || job.kind === "user_delete") {
			const action = job.kind === "user_create" ? "Add" : "Delete";
			return {
				title: `${action} user ${job.payload.login} · ${site}`,
				...describeUser(job, site),
			};
		}
		if (job.kind === "mu_install") {
			return {
				title: `Mu-plugin ${job.payload.file} · ${site}`,
				...describeMuInstall(job, site),
			};
		}
		if (job.kind === "file_mods") {
			return {
				title: `File mods · ${site}`,
				...describeFileMods(job, site),
			};
		}
		if (job.kind === "wp_environment") {
			return {
				title: `WP environment · ${site}`,
				...describeWPEnvironment(job, site),
			};
		}
		if (job.kind === "mail_inventory") {
			return {
				title: `Mail setup · ${site}`,
				...describeMailInventory(job, site),
			};
		}
		if (job.kind === "mail_provision") {
			return {
				title: `Mail router · ${site}`,
				...describeMailProvision(job, site),
			};
		}
		if (job.kind === "core") {
			return {
				title: `WordPress core · ${site}`,
				...describeCore(job, site),
			};
		}
		if (job.kind === "install" && job.payload.plugin) {
			return {
				title: `${job.payload.plugin} from ZIP · ${site}`,
				...describeZipUpdate(job.payload, job, site),
			};
		}
		if (job.kind === "install") {
			return {
				title: `Install plugin · ${site}`,
				...describeInstall(job, site),
			};
		}
		if (isPluginAction(job.kind)) {
			const plugins = jobPlugins(job);
			const what =
				plugins.length === 1
					? plugins[0]!.name
					: `${plugins.length} plugins`;
			const action = job.kind.charAt(0).toUpperCase() + job.kind.slice(1);
			return {
				title: `${action} ${what} · ${site}`,
				...describeAction(job, job.kind, site),
			};
		}
		const count = jobPlugins(job).length;
		return {
			title: `${count} plugin${count === 1 ? "" : "s"} · ${site}`,
			...describePlugins(job, site),
		};
	}

	function describeCore(
		job: UpdateJob,
		siteName: string,
	): { message: string; type: NotificationType } {
		const target =
			job.kind === "core" && job.payload.target === "major"
				? "major"
				: "minor";
		const r = job.results[0];
		switch (job.status) {
			case "queued":
				return {
					message: `WordPress ${target} update on ${siteName} is queued.`,
					type: "running",
				};
			case "running":
				return {
					message: `Updating WordPress (${target}) on ${siteName}…`,
					type: "running",
				};
			case "interrupted":
				return {
					message: `WordPress update on ${siteName} was interrupted by a jman-api restart. Check the site's WordPress version.`,
					type: "error",
				};
		}
		if (job.status === "failed" || r?.status === "failed") {
			return {
				message: `Failed to update WordPress core on ${siteName}: ${failureText(job, r)}`,
				type: "error",
			};
		}
		if (r?.status === "Up to date") {
			const note = r.note ? ` ${r.note}.` : "";
			return {
				message: `WordPress on ${siteName} was already up to date (${r.new_version}).${note}`,
				type: "success",
			};
		}
		const from = r?.old_version ? ` from ${r.old_version}` : "";
		const note = r?.note ? ` ${r.note}.` : "";
		return {
			message: `Updated WordPress on ${siteName}${from} to ${r?.new_version || "the latest version"}.${note}`,
			type: "success",
		};
	}

	function describeAction(
		job: UpdateJob,
		kind: PluginActionKind,
		siteName: string,
	): { message: string; type: NotificationType } {
		const [doing, done] = ACTION_VERBS[kind];
		const requested = jobPlugins(job)
			.map((p) => p.name)
			.join(", ");
		switch (job.status) {
			case "queued":
				return {
					message: `Queued: ${doing.toLowerCase()} ${requested} on ${siteName}.`,
					type: "running",
				};
			case "running":
				return {
					message: `${doing} ${requested} on ${siteName}…`,
					type: "running",
				};
			case "interrupted":
				return {
					message: `${doing} ${requested} on ${siteName} was interrupted by a jman-api restart. Check the site's plugins.`,
					type: "error",
				};
		}
		const failed = job.results.filter((r) => r.status === "failed");
		if (job.status === "failed" || failed.length > 0) {
			const names = failed.length
				? failed.map((r) => r.name).join(", ")
				: requested;
			const reason = failed[0]?.error || job.error || "Unknown error";
			return {
				message: `Failed: ${doing.toLowerCase()} ${names} on ${siteName}: ${truncate(reason)}`,
				type: "error",
			};
		}
		return {
			message: `${done} ${requested} on ${siteName}.`,
			type: "success",
		};
	}

	function describeUser(
		job: JobOfKind<"user_create" | "user_delete">,
		siteName: string,
	): { message: string; type: NotificationType } {
		const login = job.payload.login;
		const [doing, done] =
			job.kind === "user_create"
				? ["Creating", "Created"]
				: ["Deleting", "Deleted"];
		switch (job.status) {
			case "queued":
				return {
					message: `Queued: ${doing.toLowerCase()} user ${login} on ${siteName}.`,
					type: "running",
				};
			case "running":
				return {
					message: `${doing} user ${login} on ${siteName}…`,
					type: "running",
				};
			case "interrupted":
				return {
					message: `${doing} user ${login} on ${siteName} was interrupted by a jman-api restart. Check the site's users.`,
					type: "error",
				};
		}
		const r = job.results[0];
		if (job.status === "failed" || r?.status === "failed") {
			return {
				message: `Failed: ${doing.toLowerCase()} user ${login} on ${siteName}: ${truncate(r?.error || job.error || "Unknown error")}`,
				type: "error",
			};
		}
		const note = r?.note ? ` ${r.note}.` : "";
		return {
			message: `${done} user ${login} on ${siteName}.${note}`,
			type: "success",
		};
	}

	function describeMuInstall(
		job: JobOfKind<"mu_install">,
		siteName: string,
	): { message: string; type: NotificationType } {
		const file = job.payload.file;
		switch (job.status) {
			case "queued":
				return {
					message: `Queued: installing ${file} on ${siteName}.`,
					type: "running",
				};
			case "running":
				return {
					message: `Installing ${file} on ${siteName}…`,
					type: "running",
				};
			case "interrupted":
				return {
					message: `Installing ${file} on ${siteName} was interrupted by a jman-api restart. Check the site's mu-plugins.`,
					type: "error",
				};
		}
		const r = job.results[0];
		if (job.status === "failed" || r?.status === "failed") {
			return {
				message: `Failed to install ${file} on ${siteName}: ${truncate(r?.error || job.error || "Unknown error")}`,
				type: "error",
			};
		}
		return {
			message: `Installed ${file} on ${siteName}.`,
			type: "success",
		};
	}

	function describeWPEnvironment(
		job: JobOfKind<"wp_environment">,
		siteName: string,
	): { message: string; type: NotificationType } {
		const type = job.payload.type;
		switch (job.status) {
			case "queued":
				return {
					message: `Queued: setting WP_ENVIRONMENT_TYPE to ${type} on ${siteName}.`,
					type: "running",
				};
			case "running":
				return {
					message: `Setting WP_ENVIRONMENT_TYPE to ${type} on ${siteName}…`,
					type: "running",
				};
			case "interrupted":
				return {
					message: `Setting WP_ENVIRONMENT_TYPE on ${siteName} was interrupted by a jman-api restart. Check its wp-config.php.`,
					type: "error",
				};
		}
		const r = job.results[0];
		if (job.status === "failed" || r?.status === "failed") {
			return {
				message: `Failed to set WP_ENVIRONMENT_TYPE on ${siteName}: ${truncate(r?.error || job.error || "Unknown error")}`,
				type: "error",
			};
		}
		return {
			message: `WP_ENVIRONMENT_TYPE set to ${type} on ${siteName}.`,
			type: "success",
		};
	}

	function describeMailInventory(
		job: UpdateJob,
		siteName: string,
	): { message: string; type: NotificationType } {
		switch (job.status) {
			case "queued":
				return {
					message: `Queued: reading the mail setup of ${siteName}.`,
					type: "running",
				};
			case "running":
				return {
					message: `Reading the mail setup of ${siteName}…`,
					type: "running",
				};
		}
		const r = job.results[0];
		if (job.status !== "done" || r?.status === "failed") {
			return {
				message: `Failed to read the mail setup of ${siteName}: ${truncate(r?.error || job.error || "Unknown error")}`,
				type: "error",
			};
		}
		return {
			message: `Read the mail setup of ${siteName}.`,
			type: "success",
		};
	}

	function describeMailProvision(
		job: JobOfKind<"mail_provision">,
		siteName: string,
	): { message: string; type: NotificationType } {
		const doing = {
			check: `checking whether the mail of ${siteName} can move to the router`,
			switch: `moving the mail of ${siteName} to the router`,
			rollback: `going back to the old mail plugin on ${siteName}`,
		}[job.payload.action];
		switch (job.status) {
			case "queued":
				return { message: `Queued: ${doing}.`, type: "running" };
			case "running":
				return {
					message: `${doing.charAt(0).toUpperCase()}${doing.slice(1)}…`,
					type: "running",
				};
		}
		const r = job.results[0];
		if (job.status !== "done" || r?.status === "failed") {
			return {
				message: `Failed ${doing}: ${truncate(r?.error || job.error || "Unknown error")}`,
				type: "error",
			};
		}
		return {
			message: `${siteName}: ${r?.note || "Done"}`,
			type: "success",
		};
	}

	function describeFileMods(
		job: JobOfKind<"file_mods">,
		siteName: string,
	): { message: string; type: NotificationType } {
		const change = job.payload.disallow
			? "disallowing file changes from wp-admin"
			: "allowing file changes from wp-admin";
		switch (job.status) {
			case "queued":
				return {
					message: `Queued: ${change} on ${siteName}.`,
					type: "running",
				};
			case "running":
				return {
					message: `${change.charAt(0).toUpperCase()}${change.slice(1)} on ${siteName}…`,
					type: "running",
				};
			case "interrupted":
				return {
					message: `Setting DISALLOW_FILE_MODS on ${siteName} was interrupted by a jman-api restart. Check its wp-config.php.`,
					type: "error",
				};
		}
		const r = job.results[0];
		if (job.status === "failed" || r?.status === "failed") {
			return {
				message: `Failed to set DISALLOW_FILE_MODS on ${siteName}: ${truncate(r?.error || job.error || "Unknown error")}`,
				type: "error",
			};
		}
		return {
			message: `DISALLOW_FILE_MODS set to ${job.payload.disallow} on ${siteName}.`,
			type: "success",
		};
	}

	function describeInstall(
		job: UpdateJob,
		siteName: string,
	): { message: string; type: NotificationType } {
		const install = job.kind === "install" ? job.payload : undefined;
		const source = install?.source ?? "plugin";
		switch (job.status) {
			case "queued":
				return {
					message: `Queued install of ${source} on ${siteName}.`,
					type: "running",
				};
			case "running":
				return {
					message: `Installing ${source} on ${siteName}…`,
					type: "running",
				};
			case "interrupted":
				return {
					message: `Install of ${source} on ${siteName} was interrupted by a jman-api restart. Check the site's plugins.`,
					type: "error",
				};
		}
		const r = job.results[0];
		if (job.status === "failed" || r?.status === "failed") {
			return {
				message: `Failed to install ${source} on ${siteName}: ${truncate(job.error || r?.error || "Unknown error")}`,
				type: "error",
			};
		}
		const name =
			r?.name && r.name !== source ? `${r.name} (${source})` : source;
		const version = r?.new_version ? ` ${r.new_version}` : "";
		const activated = install?.activate ? " and activated" : "";
		return {
			message: `Installed${activated} ${name}${version} on ${siteName}.`,
			type: "success",
		};
	}

	function describeZipUpdate(
		install: { plugin?: string; source: string; old_version?: string },
		job: UpdateJob,
		siteName: string,
	): { message: string; type: NotificationType } {
		const plugin = install.plugin ?? install.source;
		switch (job.status) {
			case "queued":
				return {
					message: `Queued update of ${plugin} from ${install.source} on ${siteName}.`,
					type: "running",
				};
			case "running":
				return {
					message: `Updating ${plugin} from ${install.source} on ${siteName}…`,
					type: "running",
				};
			case "interrupted":
				return {
					message: `Update of ${plugin} on ${siteName} was interrupted by a jman-api restart. Check the site's plugins.`,
					type: "error",
				};
		}
		const r = job.results[0];
		if (job.status === "failed" || r?.status === "failed") {
			return {
				message: `Failed to update ${plugin} on ${siteName}: ${failureText(job, r)}`,
				type: "error",
			};
		}
		if (r?.status === "Up to date") {
			return {
				message: `${plugin} on ${siteName} is still ${r.new_version || "the same version"} after installing ${install.source}.`,
				type: "success",
			};
		}
		const from = r?.old_version || install.old_version;
		const versions = r?.new_version
			? from
				? ` ${from} → ${r.new_version}`
				: ` to ${r.new_version}`
			: "";
		return {
			message: `Updated ${plugin}${versions} on ${siteName}.`,
			type: "success",
		};
	}

	function describePlugins(
		job: UpdateJob,
		siteName: string,
	): { message: string; type: NotificationType } {
		const requested = jobPlugins(job)
			.map((p) => p.name)
			.join(", ");
		if (job.status === "queued") {
			return {
				message: `Queued update of ${requested} on ${siteName}.`,
				type: "running",
			};
		}
		if (job.status === "running") {
			return {
				message: `Updating ${requested} on ${siteName}…`,
				type: "running",
			};
		}

		const names = (status: string) =>
			job.results
				.filter((r) => r.status === status)
				.map((r) => r.name)
				.join(", ");
		const updated = names("Updated");
		// Each failed plugin with why, when its output says.
		const failed = job.results
			.filter((r) => r.status === "failed")
			.map((r) => {
				const cause = failureCauseLabel(r);
				return cause ? `${r.name} (${cause})` : r.name;
			})
			.join(", ");
		const heldBack = names("Skipped (locked)");
		// Notes flag locked plugins left vulnerable by the held-back update.
		const notes = job.results
			.filter((r) => r.note)
			.map((r) => `${r.name}: ${r.note}.`)
			.join(" ");
		const lockInfo =
			(heldBack ? ` Held back by update locks: ${heldBack}.` : "") +
			(notes ? ` ${notes}` : "");

		if (job.status === "interrupted") {
			return {
				message: `Plugin update on ${siteName} was interrupted by a jman-api restart. Check the site's plugin versions.`,
				type: "error",
			};
		}
		if (failed) {
			const alsoUpdated = updated ? ` Updated: ${updated}.` : "";
			return {
				message: `Failed to update ${failed} on ${siteName}.${alsoUpdated}${lockInfo}`,
				type: "error",
			};
		}
		if (job.error) {
			// Every plugin succeeded but something needs attention (e.g. the
			// site was left in maintenance mode).
			return {
				message: `${siteName}: ${job.error}${lockInfo}`,
				type: "error",
			};
		}
		if (notes) {
			// A vulnerable plugin was held back: flag it rather than
			// reporting a plain success.
			const done = updated ? ` Updated: ${updated}.` : "";
			return {
				message: `${siteName}:${done}${lockInfo}`,
				type: "info",
			};
		}
		if (updated) {
			return {
				message: `Updated ${updated} on ${siteName}.${lockInfo}`,
				type: "success",
			};
		}
		if (heldBack) {
			return {
				message: `No fix releases to install on ${siteName}.${lockInfo}`,
				type: "success",
			};
		}
		return {
			message: `Plugins on ${siteName} were already up to date.`,
			type: "success",
		};
	}

	function syncNotification(job: UpdateJob, notify: boolean) {
		notifications.upsertTask(
			{
				jobId: job.id,
				siteId: job.site_id,
				createdBy: job.created_by,
				// A status of its own while the text diff runs, so its
				// result pops up like a job finishing.
				status: textDiffRunning(job)
					? `${job.status}:checking`
					: job.status,
				active: isBusy(job),
				review: hasTextDiffFindings(job),
				output: !!job.has_output,
				priority: job.priority,
				position: job.status === "queued" ? job.position : undefined,
				createdAt: Date.parse(job.created_at) || Date.now(),
				...describeJob(job),
			},
			notify,
		);
	}

	function merge(incoming: UpdateJob[]) {
		const byId = new Map(jobs.value.map((j) => [j.id, j]));
		for (const job of incoming) {
			byId.set(job.id, job);
			if (isActive(job)) {
				watched.add(job.id);
			} else if (watched.delete(job.id)) {
				handleFinished(job);
			}
			if (isBusy(job)) {
				busyWatched.add(job.id);
				syncNotification(job, true);
			} else if (busyWatched.delete(job.id)) {
				syncNotification(job, true);
				reportFinished(job);
			} else {
				syncNotification(job, false);
			}
		}
		jobs.value = [...byId.values()].sort((a, b) => a.id - b.id);
		const me = authStore.user?.username;
		desktopNotify.ownBusy(
			jobs.value.filter((j) => j.created_by === me && isBusy(j)).length,
		);
	}

	/** Hands a job of yours this tab saw finish to the desktop notifications. */
	function reportFinished(job: UpdateJob) {
		if (job.created_by !== authStore.user?.username) return;
		const { title, message, type } = describeJob(job);
		desktopNotify.jobFinished({
			jobId: job.id,
			failed: type === "error",
			review: hasTextDiffFindings(job),
			title,
			message,
			site: dataStore.getSiteById(job.site_id)?.domain ?? job.site_id,
		});
	}

	async function fetchJobs() {
		const res = await apiFetch(`${BASE_URL}/update-jobs`);
		if (!res.ok) await handleErrorResponse(res);
		const listed: UpdateJob[] = await res.json();

		// A watched job missing from the list finished longer ago than the
		// API's recent window (e.g. the tab was asleep); fetch it directly.
		const listedIds = new Set(listed.map((j) => j.id));
		const missing = [...new Set([...watched, ...busyWatched])].filter(
			(id) => !listedIds.has(id),
		);
		const fetched = await Promise.all(
			missing.map(async (id) => {
				const r = await apiFetch(`${BASE_URL}/update-jobs/${id}`);
				if (r.status === 404) {
					watched.delete(id);
					busyWatched.delete(id);
					return null;
				}
				return r.ok ? ((await r.json()) as UpdateJob) : null;
			}),
		);
		merge([
			...listed,
			...fetched.filter((j): j is UpdateJob => j !== null),
		]);
	}

	function schedulePoll() {
		if (pollTimer || busyJobs.value.length === 0) return;
		pollTimer = setTimeout(async () => {
			pollTimer = null;
			try {
				await fetchJobs();
			} catch (e) {
				console.error("Failed to poll update jobs", e);
			}
			schedulePoll();
		}, POLL_INTERVAL_MS);
	}

	/** Loads the current jobs, e.g. on app start, and polls if any are active. */
	async function initialize() {
		try {
			await fetchJobs();
		} catch (e) {
			console.error("Failed to load update jobs", e);
		}
		schedulePoll();
	}

	async function postJobs<T>(path: string, body: unknown): Promise<T> {
		const res = await apiFetch(`${BASE_URL}${path}`, {
			method: "POST",
			headers: {
				"Content-Type": "application/json",
			},
			body: JSON.stringify(body),
		});
		if (!res.ok) await handleErrorResponse(res);
		return (await res.json()) as T;
	}

	/**
	 * Queues updates: one job per site, each updating all its plugins in one
	 * WP-CLI call. Update-locked plugins only get fix releases, unless a
	 * single-plugin request sets allow_major (after the user confirmed).
	 */
	async function enqueue(
		requests: {
			site_id: string;
			plugins: string[];
			allow_major?: boolean;
		}[],
	): Promise<UpdateJob[]> {
		const created = await postJobs<UpdateJob[]>("/plugin-update-jobs", {
			jobs: requests,
		});
		merge(created);
		schedulePoll();
		return created;
	}

	/** Queues activating, deactivating, deleting or uninstalling plugins. */
	async function enqueueAction(
		siteId: string,
		action: PluginActionKind,
		plugins: string[],
	): Promise<UpdateJob> {
		const job = await postJobs<UpdateJob>(
			`/sites/${siteId}/plugin-actions`,
			{
				action,
				plugins,
			},
		);
		merge([job]);
		schedulePoll();
		return job;
	}

	/** Queues installing a plugin from a slug, a ZIP URL or a ZIP upload. */
	async function enqueueInstall(
		siteId: string,
		install: InstallSource,
	): Promise<UpdateJob> {
		let job: UpdateJob;
		if ("file" in install) {
			const form = new FormData();
			form.append("file", install.file);
			form.append("activate", String(install.activate));
			const res = await apiFetch(
				`${BASE_URL}/sites/${siteId}/plugin-install`,
				{
					method: "POST",
					// No Content-Type: the browser sets the multipart boundary.
					body: form,
				},
			);
			if (!res.ok) await handleErrorResponse(res);
			job = (await res.json()) as UpdateJob;
		} else {
			job = await postJobs<UpdateJob>(
				`/sites/${siteId}/plugin-install`,
				install,
			);
		}
		merge([job]);
		schedulePoll();
		return job;
	}

	/**
	 * Sends a plugin ZIP (a file, or a URL jman-api downloads) to jman-api,
	 * which checks it and holds it for enqueueZipUpdate.
	 */
	async function stagePluginZip(
		zip:
			| { file: File }
			| { url: string }
			| { site_id: string; plugin: string },
	): Promise<StagedPluginZip> {
		if (!("file" in zip)) {
			return postJobs<StagedPluginZip>("/plugin-zips", zip);
		}
		const form = new FormData();
		form.append("file", zip.file);
		const res = await apiFetch(`${BASE_URL}/plugin-zips`, {
			method: "POST",
			// No Content-Type: the browser sets the multipart boundary.
			body: form,
		});
		if (!res.ok) await handleErrorResponse(res);
		return (await res.json()) as StagedPluginZip;
	}

	/** The URL prefixes jman-api may download plugin ZIPs from. */
	async function fetchZipUrlPrefixes(): Promise<string[]> {
		const res = await apiFetch(`${BASE_URL}/plugin-zips/sources`);
		if (!res.ok) await handleErrorResponse(res);
		const body = (await res.json()) as { url_prefixes: string[] };
		return body.url_prefixes;
	}

	/** Whether plugins can be copied off each scanned site now. */
	async function fetchZipSourceSites(): Promise<ZipSourceSites> {
		const res = await apiFetch(`${BASE_URL}/plugin-zips/source-sites`);
		if (!res.ok) await handleErrorResponse(res);
		return (await res.json()) as ZipSourceSites;
	}

	/** Queues updating a plugin from a staged ZIP, one job per site. */
	async function enqueueZipUpdate(
		slug: string,
		zipId: string,
		siteIds: string[],
	): Promise<UpdateJob[]> {
		const created = await postJobs<UpdateJob[]>(
			`/plugins/${encodeURIComponent(slug)}/zip-update`,
			{ zip_id: zipId, site_ids: siteIds },
		);
		merge(created);
		schedulePoll();
		return created;
	}

	/**
	 * Queues a WordPress core update on a site. A major update on an
	 * update-locked site needs allowMajor (after the user confirmed).
	 */
	async function enqueueCore(
		siteId: string,
		target: "minor" | "major",
		allowMajor = false,
	): Promise<UpdateJob> {
		const job = await postJobs<UpdateJob>(`/sites/${siteId}/core-update`, {
			target,
			allow_major: allowMajor,
		});
		merge([job]);
		schedulePoll();
		return job;
	}

	/** Queues reading how a site sends mail. It changes nothing on the site. */
	async function enqueueMailRead(siteId: string): Promise<void> {
		const { jobs: created } = await postJobs<{ jobs: UpdateJob[] }>(
			"/mail-inventory",
			{ sites: [siteId] },
		);
		merge(created);
		schedulePoll();
	}

	/**
	 * Queues creating a WordPress user. jman-api keeps the password in
	 * memory until the job runs; the job itself never holds it.
	 */
	async function enqueueUserCreate(
		siteId: string,
		user: NewSiteUser,
	): Promise<UpdateJob> {
		const job = await postJobs<UpdateJob>(`/sites/${siteId}/users`, user);
		merge([job]);
		schedulePoll();
		return job;
	}

	/**
	 * Queues deleting a WordPress user. reassign is the login or email of
	 * the user who gets its posts; without it, a user with posts is refused.
	 */
	async function enqueueUserDelete(
		siteId: string,
		userId: number,
		reassign = "",
	): Promise<UpdateJob> {
		const query = reassign
			? `?reassign=${encodeURIComponent(reassign)}`
			: "";
		const res = await apiFetch(
			`${BASE_URL}/sites/${siteId}/users/${userId}${query}`,
			{ method: "DELETE" },
		);
		if (!res.ok) await handleErrorResponse(res);
		const job = (await res.json()) as UpdateJob;
		merge([job]);
		schedulePoll();
		return job;
	}

	/**
	 * Changes a queued job's priority, e.g. to high to run it before normal
	 * and low jobs. Urgent needs the admin level.
	 */
	async function setPriority(
		id: number,
		priority: UpdateJobPriority,
	): Promise<UpdateJob> {
		const res = await apiFetch(`${BASE_URL}/update-jobs/${id}`, {
			method: "PATCH",
			headers: { "Content-Type": "application/json" },
			body: JSON.stringify({ priority }),
		});
		if (!res.ok) await handleErrorResponse(res);
		const job = (await res.json()) as UpdateJob;
		merge([job]);
		return job;
	}

	/** One job with its full text diff and wp-cli output. */
	async function fetchJob(id: number): Promise<UpdateJob> {
		const res = await apiFetch(`${BASE_URL}/update-jobs/${id}`);
		if (!res.ok) await handleErrorResponse(res);
		return (await res.json()) as UpdateJob;
	}

	/** Jobs of the last week with a text diff (summary only), newest first. */
	async function fetchTextDiffJobs(): Promise<UpdateJob[]> {
		const res = await apiFetch(`${BASE_URL}/update-jobs/text-diffs`);
		if (!res.ok) await handleErrorResponse(res);
		return (await res.json()) as UpdateJob[];
	}

	function reset() {
		if (pollTimer) clearTimeout(pollTimer);
		pollTimer = null;
		watched.clear();
		busyWatched.clear();
		jobs.value = [];
		lastFinishedBySite.value = {};
	}

	return {
		jobs,
		activeJobs,
		busyJobs,
		lastFinishedBySite,
		pendingAction,
		activeInstalls,
		activeCoreJob,
		initialize,
		enqueue,
		enqueueAction,
		enqueueInstall,
		stagePluginZip,
		fetchZipUrlPrefixes,
		fetchZipSourceSites,
		enqueueZipUpdate,
		enqueueCore,
		enqueueMailRead,
		enqueueUserCreate,
		enqueueUserDelete,
		setPriority,
		fetchJobs,
		fetchJob,
		fetchTextDiffJobs,
		reset,
	};
});
