import { ref } from "vue";
import { defineStore } from "pinia";
import type {
	AIIncidentActions,
	AIIncidentReportDraft,
	AIIncidentSeverity,
	AIIncidentSummary,
	AIRun,
	MajorIncident,
	MajorIncidentAction,
	MajorIncidentDetail,
	MajorIncidentEvent,
	MajorIncidentReport,
	MajorIncidentStatus,
	MajorIncidentSeverity,
	NewMajorIncident,
	SlackUser,
} from "../types";
import { BASE_URL, apiFetch, handleErrorResponse } from "../utils/api";

// Incidents opened by people (major incidents in the API). The API returns
// only those whose team the user is on, or all of them for admins.

export type MajorIncidentFilter = "active" | "closed" | "all";

export interface MajorIncidentChanges {
	title?: string;
	description?: string;
	impact?: string;
	severity?: MajorIncidentSeverity;
	status?: Exclude<MajorIncidentStatus, "closed">;
	lead?: string;
	members?: string[];
	slack_members?: string[];
}

const URL = `${BASE_URL}/major-incidents`;

async function send<T>(
	method: string,
	path: string,
	body?: unknown,
): Promise<T> {
	const res = await apiFetch(`${URL}${path}`, {
		method,
		headers:
			body === undefined
				? undefined
				: { "Content-Type": "application/json" },
		body: body === undefined ? undefined : JSON.stringify(body),
	});
	if (!res.ok) await handleErrorResponse(res);
	return res.json();
}

const FINISHED = ["succeeded", "failed", "refused", "canceled"];

/** Waits for an incident AI run started by start, polling it, and returns
 * its output. Throws when it doesn't succeed. */
async function aiOutput<T>(start: Promise<AIRun<T>>): Promise<T> {
	let run = await start;
	const deadline = Date.now() + 10 * 60 * 1000;
	while (!FINISHED.includes(run.status)) {
		if (Date.now() > deadline)
			throw new Error("The AI is taking long; try again later.");
		await new Promise((r) => setTimeout(r, 3000));
		run = await send<AIRun<T>>("GET", `/ai-runs/${run.id}`);
	}
	if (run.status === "refused")
		throw new Error("The AI declined to answer this one.");
	if (run.status !== "succeeded" || !run.output)
		throw new Error(run.error || `The AI run ${run.status}.`);
	return run.output;
}

export const useMajorIncidentStore = defineStore("majorIncidents", () => {
	const incidents = ref<MajorIncident[]>([]);
	/** Open and monitoring incidents the user sees, for the nav badge. */
	const activeCount = ref(0);
	const isLoading = ref(false);
	const error = ref<string | null>(null);

	async function fetchIncidents(filter: MajorIncidentFilter = "active") {
		isLoading.value = true;
		error.value = null;
		try {
			incidents.value = await send<MajorIncident[]>(
				"GET",
				`?filter=${filter}`,
			);
			if (filter === "active") activeCount.value = incidents.value.length;
			else if (filter === "all")
				activeCount.value = incidents.value.filter(
					(i) => i.status !== "closed",
				).length;
		} catch (e) {
			error.value = e instanceof Error ? e.message : String(e);
		} finally {
			isLoading.value = false;
		}
	}

	async function fetchActiveCount() {
		try {
			const list = await send<MajorIncident[]>("GET", "?filter=active");
			activeCount.value = list.length;
		} catch {
			// The badge just stays as it was.
		}
	}

	/** The open incidents the user can link an alert to. */
	function fetchActive() {
		return send<MajorIncident[]>("GET", "?filter=active");
	}

	function fetchIncident(id: number) {
		return send<MajorIncidentDetail>("GET", `/${id}`);
	}

	async function createIncident(body: NewMajorIncident) {
		const created = await send<MajorIncidentDetail>("POST", "", body);
		activeCount.value++;
		return created;
	}

	function updateIncident(id: number, changes: MajorIncidentChanges) {
		return send<MajorIncidentDetail>("PATCH", `/${id}`, changes);
	}

	function addUpdate(id: number, text: string, occurredAt?: string) {
		return send<MajorIncidentEvent>("POST", `/${id}/events`, {
			text,
			occurred_at: occurredAt,
		});
	}

	function editEvent(
		id: number,
		eventId: number,
		changes: { text?: string; occurred_at?: string },
	) {
		return send<MajorIncidentEvent>(
			"PATCH",
			`/${id}/events/${eventId}`,
			changes,
		);
	}

	function linkAlert(id: number, alertId: number) {
		return send<MajorIncidentDetail>("POST", `/${id}/alerts`, {
			alert_id: alertId,
		});
	}

	function unlinkAlert(id: number, alertId: number) {
		return send<MajorIncidentDetail>("DELETE", `/${id}/alerts/${alertId}`);
	}

	async function closeIncident(
		id: number,
		report: MajorIncidentReport,
		closedAt?: string,
	) {
		const closed = await send<MajorIncidentDetail>("POST", `/${id}/close`, {
			report,
			closed_at: closedAt,
		});
		activeCount.value = Math.max(0, activeCount.value - 1);
		return closed;
	}

	async function reopenIncident(id: number, openedAt?: string) {
		const reopened = await send<MajorIncidentDetail>(
			"POST",
			`/${id}/reopen`,
			{ opened_at: openedAt },
		);
		activeCount.value++;
		return reopened;
	}

	function saveReport(id: number, report: MajorIncidentReport) {
		return send<MajorIncidentDetail>("PUT", `/${id}/report`, report);
	}

	/** The incident-severity agent's suggestion for the start form. */
	function suggestSeverity(input: {
		title: string;
		description?: string;
		impact?: string;
		alert_ids?: number[];
	}) {
		return aiOutput(
			send<AIRun<AIIncidentSeverity>>(
				"POST",
				"/severity-suggestion",
				input,
			),
		);
	}

	/** The incident-report agent's draft of the report. */
	function draftReport(id: number) {
		return aiOutput(
			send<AIRun<AIIncidentReportDraft>>("POST", `/${id}/report-draft`),
		);
	}

	/** The incident-summary agent's status summary, with its run, which
	 * postSummary records. */
	async function draftSummary(id: number) {
		let runId = "";
		const out = await aiOutput(
			send<AIRun<AIIncidentSummary>>("POST", `/${id}/summary-draft`).then(
				(run) => {
					runId = run.id;
					return run;
				},
			),
		);
		return { text: out.summary, runId };
	}

	/** Posts a reviewed status summary to the timeline and Slack. */
	function postSummary(id: number, text: string, runId: string) {
		return send<MajorIncidentEvent>("POST", `/${id}/summary`, {
			text,
			run_id: runId,
		});
	}

	/** A change to an action item; the assignee is a username or, for a
	 * Slack-only member, a Slack user ID; both empty unassigns it. */
	interface ActionChanges {
		text?: string;
		done?: boolean;
		assignee?: string;
		assignee_slack_user_id?: string;
	}

	function addAction(id: number, changes: ActionChanges & { text: string }) {
		return send<MajorIncidentAction>("POST", `/${id}/actions`, changes);
	}

	function updateAction(
		id: number,
		actionId: number,
		changes: ActionChanges,
	) {
		return send<MajorIncidentAction>(
			"PATCH",
			`/${id}/actions/${actionId}`,
			changes,
		);
	}

	async function deleteAction(id: number, actionId: number) {
		const res = await apiFetch(`${URL}/${id}/actions/${actionId}`, {
			method: "DELETE",
		});
		if (!res.ok) await handleErrorResponse(res);
	}

	/** The incident-actions agent's suggestions. */
	function suggestActions(id: number) {
		return aiOutput(
			send<AIRun<AIIncidentActions>>("POST", `/${id}/actions-draft`),
		);
	}

	function createSlackChannel(id: number) {
		return send<MajorIncidentDetail>("POST", `/${id}/slack-channel`);
	}

	/** The Slack workspace's people, fetched once per page load. */
	const slack = ref<{ enabled: boolean; users: SlackUser[] } | null>(null);
	async function fetchSlackUsers() {
		if (slack.value) return slack.value;
		const res = await apiFetch(`${BASE_URL}/slack/users`);
		if (!res.ok) await handleErrorResponse(res);
		slack.value = await res.json();
		return slack.value!;
	}

	return {
		incidents,
		activeCount,
		isLoading,
		error,
		fetchIncidents,
		fetchActiveCount,
		fetchActive,
		fetchIncident,
		createIncident,
		updateIncident,
		addUpdate,
		editEvent,
		linkAlert,
		unlinkAlert,
		closeIncident,
		reopenIncident,
		saveReport,
		createSlackChannel,
		addAction,
		updateAction,
		deleteAction,
		suggestActions,
		suggestSeverity,
		draftReport,
		draftSummary,
		postSummary,
		slack,
		fetchSlackUsers,
	};
});
