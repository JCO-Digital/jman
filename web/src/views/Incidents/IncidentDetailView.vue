<script setup lang="ts">
import { computed, reactive, ref, watch } from "vue";
import ViewHeader from "../../components/ViewHeader.vue";
import AppIcon from "../../components/AppIcon.vue";
import IncidentReportModal from "../../components/IncidentReportModal.vue";
import SlackMemberPicker from "../../components/SlackMemberPicker.vue";
import IncidentActionItems from "../../components/IncidentActionItems.vue";
import { discardReportDraft } from "../../composables/useReportDraft";
import {
	useMajorIncidentStore,
	type MajorIncidentChanges,
} from "../../stores/majorIncidents";
import { useUserStore } from "../../stores/user";
import { useAuthStore } from "../../stores/auth";
import { useToastStore } from "../../stores/toast";
import { useConfirm } from "../../composables/useConfirm";
import { useNow } from "../../composables/useNow";
import { usePageTitle } from "../../composables/usePageTitle";
import type {
	MajorIncidentDetail,
	MajorIncidentEvent,
	MajorIncidentReport,
	MajorIncidentSeverity,
} from "../../types";
import {
	alertLabel,
	formatDateTime,
	formatDurationMs,
	fromLocalInput,
	incidentRef,
	openDurationMs,
	SEVERITY_OPTIONS,
	severityClass,
	toLocalInput,
} from "../../utils/majorIncident";

const props = defineProps<{ id: string }>();

const store = useMajorIncidentStore();
const userStore = useUserStore();
const authStore = useAuthStore();
const toast = useToastStore();
const { confirm } = useConfirm();

const inc = ref<MajorIncidentDetail | null>(null);
const loadError = ref<string | null>(null);
const isLoading = ref(false);

const isOpen = computed(() => !!inc.value && inc.value.status !== "closed");
const now = useNow(isOpen, 60_000);

usePageTitle(() =>
	inc.value ? `${incidentRef(inc.value)} ${inc.value.title}` : undefined,
);

async function load() {
	isLoading.value = true;
	loadError.value = null;
	try {
		inc.value = await store.fetchIncident(Number(props.id));
	} catch (e) {
		loadError.value = e instanceof Error ? e.message : String(e);
		inc.value = null;
	} finally {
		isLoading.value = false;
	}
}
watch(() => props.id, load, { immediate: true });
userStore.ensureUsers();

/** Runs a change, then shows the incident as the API returns it. */
async function run(
	fn: () => Promise<MajorIncidentDetail | unknown>,
	done?: string,
) {
	try {
		const res = await fn();
		if (res && typeof res === "object" && "events" in res) {
			inc.value = res as MajorIncidentDetail;
		} else {
			await load();
		}
		if (done) toast.addToast(done, "success");
		return true;
	} catch (e) {
		toast.addToast(e instanceof Error ? e.message : String(e), "error");
		return false;
	}
}

function update(changes: MajorIncidentChanges, done?: string) {
	return run(() => store.updateIncident(inc.value!.id, changes), done);
}

// --- Details -------------------------------------------------------------

const editingDetails = ref(false);
const details = reactive({ title: "", description: "", impact: "" });
function editDetails() {
	if (!inc.value) return;
	Object.assign(details, {
		title: inc.value.title,
		description: inc.value.description,
		impact: inc.value.impact,
	});
	editingDetails.value = true;
}
async function saveDetails() {
	if (await update({ ...details })) editingDetails.value = false;
}

// --- Team ----------------------------------------------------------------

const editingTeam = ref(false);
const team = reactive({
	lead: "",
	members: [] as string[],
	slack_members: [] as string[],
});
function editTeam() {
	if (!inc.value) return;
	team.lead = inc.value.lead;
	team.members = inc.value.members
		.map((m) => m.username)
		.filter((u): u is string => !!u);
	team.slack_members = inc.value.members
		.filter((m) => !m.username && m.slack_user_id)
		.map((m) => m.slack_user_id!);
	if (inc.value.slack_enabled) store.fetchSlackUsers().catch(() => undefined);
	editingTeam.value = true;
}
/** Names of the Slack-only members, for the picker. */
const slackNames = computed(() =>
	Object.fromEntries(
		(inc.value?.members ?? [])
			.filter((m) => !m.username && m.slack_user_id)
			.map((m) => [m.slack_user_id!, m.name]),
	),
);
function toggleMember(username: string, on: boolean) {
	team.members = on
		? [...team.members, username]
		: team.members.filter((m) => m !== username);
}
async function saveTeam() {
	const changes: MajorIncidentChanges = {
		lead: team.lead,
		members: team.members,
	};
	if (inc.value?.slack_enabled) changes.slack_members = team.slack_members;
	if (await update(changes)) editingTeam.value = false;
}
const sortedUsers = computed(() =>
	[...userStore.users].sort((a, b) =>
		a.displayName.localeCompare(b.displayName),
	),
);

// --- Timeline ------------------------------------------------------------

const newUpdate = reactive({ text: "", at: "" });
const posting = ref(false);
async function postUpdate() {
	if (!inc.value || !newUpdate.text.trim()) return;
	posting.value = true;
	const ok = await run(() =>
		store.addUpdate(
			inc.value!.id,
			newUpdate.text.trim(),
			fromLocalInput(newUpdate.at),
		),
	);
	posting.value = false;
	if (ok) Object.assign(newUpdate, { text: "", at: "" });
}

// --- Status summary (incident-summary agent) ----------------------------

// The AI drafts a summary, the user edits it and posts it; it goes to the
// timeline and the Slack channel by them.
const summary = reactive({ open: false, drafting: false, text: "", runId: "" });
const postingSummary = ref(false);
async function draftSummary() {
	if (!inc.value) return;
	summary.open = true;
	summary.drafting = true;
	try {
		const d = await store.draftSummary(inc.value.id);
		summary.text = d.text;
		summary.runId = d.runId;
	} catch (e) {
		toast.addToast(e instanceof Error ? e.message : String(e), "error");
		if (!summary.text) summary.open = false;
	} finally {
		summary.drafting = false;
	}
}
async function postSummary() {
	if (!inc.value || !summary.text.trim()) return;
	postingSummary.value = true;
	const ok = await run(
		() =>
			store.postSummary(
				inc.value!.id,
				summary.text.trim(),
				summary.runId,
			),
		inc.value.slack_channel_url
			? "Summary posted to the timeline and Slack"
			: "Summary added to the timeline",
	);
	postingSummary.value = false;
	if (ok) Object.assign(summary, { open: false, text: "", runId: "" });
}

const editingEvent = ref<number | null>(null);
const eventEdit = reactive({ text: "", at: "" });
const me = computed(() => authStore.user?.username ?? "");

function canEditEvent(e: MajorIncidentEvent): boolean {
	if (!inc.value) return false;
	if (e.kind === "opened" || e.kind === "closed")
		return inc.value.access.manage;
	if (e.kind === "update")
		return inc.value.access.manage || e.author === me.value;
	return false;
}
function startEditEvent(e: MajorIncidentEvent) {
	editingEvent.value = e.id;
	eventEdit.text = e.text;
	eventEdit.at = toLocalInput(e.occurred_at);
}
async function saveEvent(e: MajorIncidentEvent) {
	const changes: { text?: string; occurred_at?: string } = {};
	if (e.kind === "update" && eventEdit.text.trim() !== e.text)
		changes.text = eventEdit.text.trim();
	if (eventEdit.at !== toLocalInput(e.occurred_at))
		changes.occurred_at = fromLocalInput(eventEdit.at);
	if (Object.keys(changes).length === 0) {
		editingEvent.value = null;
		return;
	}
	if (await run(() => store.editEvent(inc.value!.id, e.id, changes)))
		editingEvent.value = null;
}

/** Newest first, as people read a timeline during an incident. */
const timeline = computed(() => [...(inc.value?.events ?? [])].reverse());

function eventIcon(e: MajorIncidentEvent): string {
	switch (e.kind) {
		case "opened":
			return "🔴";
		case "closed":
			return "🟢";
		case "update":
			return "💬";
		case "slack_message":
			return "💭";
		case "alert_linked":
		case "alert_unlinked":
			return "🔗";
		case "nag":
			return "⏰";
		case "ai_draft":
			return "✨";
		case "action":
			return "☑️";
		default:
			return "•";
	}
}

function authorName(e: MajorIncidentEvent): string {
	return userStore.resolveDisplayName(e.author);
}

// --- Alerts --------------------------------------------------------------

async function unlink(alertId: number, label: string) {
	if (
		!(await confirm(`Unlink "${label}" from the incident?`, {
			confirmLabel: "Unlink",
		}))
	)
		return;
	await run(
		() => store.unlinkAlert(inc.value!.id, alertId),
		"Alert unlinked",
	);
}

// --- Slack ---------------------------------------------------------------

const creatingChannel = ref(false);
async function createChannel() {
	creatingChannel.value = true;
	await run(
		() => store.createSlackChannel(inc.value!.id),
		"Slack channel created",
	);
	creatingChannel.value = false;
}

// --- Close, reopen, report -----------------------------------------------

const reportModal = ref<null | "close" | "edit">(null);
const reportSaving = ref(false);
const reportError = ref<string | null>(null);

async function saveReport(report: MajorIncidentReport, closedAt?: string) {
	if (!inc.value) return;
	reportSaving.value = true;
	reportError.value = null;
	try {
		inc.value =
			reportModal.value === "close"
				? await store.closeIncident(inc.value.id, report, closedAt)
				: await store.saveReport(inc.value.id, report);
		discardReportDraft(inc.value.id);
		toast.addToast(
			reportModal.value === "close" ? "Incident closed" : "Report saved",
			"success",
		);
		reportModal.value = null;
	} catch (e) {
		reportError.value = e instanceof Error ? e.message : String(e);
	} finally {
		reportSaving.value = false;
	}
}

async function reopen() {
	if (
		!(await confirm("Reopen the incident? A new open period starts now.", {
			confirmLabel: "Reopen",
		}))
	)
		return;
	await run(() => store.reopenIncident(inc.value!.id), "Incident reopened");
}

const hasReport = computed(
	() => !!inc.value && Object.values(inc.value.report).some((v) => v.trim()),
);
const openFor = computed(() =>
	inc.value
		? formatDurationMs(openDurationMs(inc.value.periods, now.value))
		: "",
);
</script>

<template>
	<div class="view-container">
		<ViewHeader
			:title="inc ? `${incidentRef(inc)} · ${inc.title}` : 'Incident'"
			:back="{ label: 'Incidents', to: { name: 'incidents' } }"
		>
			<template v-if="inc" #subtitle>
				<span
					class="status-badge badge-sm"
					:class="severityClass(inc.severity)"
				>
					{{ inc.severity }}
				</span>
				<span
					class="status-badge badge-sm"
					:class="{
						warning: inc.status === 'open',
						info: inc.status === 'monitoring',
					}"
				>
					{{ inc.status }}
				</span>
				<span class="sub-text">
					{{
						inc.status === "closed" ? "Time to closure" : "Open for"
					}}
					{{ openFor }} · lead
					{{ userStore.resolveDisplayName(inc.lead) }}
				</span>
			</template>
			<template v-if="inc" #actions>
				<div class="incident-actions">
					<select
						v-if="inc.access.write && inc.status !== 'closed'"
						:value="inc.status"
						aria-label="Status"
						@change="
							update({
								status: ($event.target as HTMLSelectElement)
									.value as 'open' | 'monitoring',
							})
						"
					>
						<option value="open">Open</option>
						<option value="monitoring">Monitoring</option>
					</select>
					<a
						v-if="inc.slack_channel_url"
						class="btn btn-outline"
						:href="inc.slack_channel_url"
						target="_blank"
						rel="noopener"
						title="The incident's Slack channel"
					>
						Slack channel
					</a>
					<button
						v-else-if="
							inc.slack_enabled &&
							inc.access.manage &&
							inc.status !== 'closed'
						"
						class="btn btn-outline"
						:disabled="creatingChannel"
						title="Opening the incident didn't create its Slack channel; try again"
						@click="createChannel"
					>
						Create Slack channel
					</button>
					<RouterLink
						class="btn btn-outline"
						:to="{
							name: 'incident-report',
							params: { id: inc.id },
						}"
					>
						Report
					</RouterLink>
					<button
						v-if="inc.access.manage && inc.status !== 'closed'"
						class="btn btn-primary"
						@click="reportModal = 'close'"
					>
						Close incident
					</button>
					<button
						v-if="inc.access.manage && inc.status === 'closed'"
						class="btn btn-outline"
						@click="reopen"
					>
						Reopen
					</button>
				</div>
			</template>
		</ViewHeader>

		<div v-if="loadError" class="error-banner">
			<p><strong>Error:</strong> {{ loadError }}</p>
		</div>
		<p v-else-if="isLoading && !inc" class="loading-state">Loading…</p>

		<div v-if="inc" class="incident-layout">
			<div class="incident-main">
				<IncidentActionItems :incident="inc" @changed="load" />
				<section class="card timeline-card">
					<div class="timeline-head">
						<h2>Timeline</h2>
						<button
							v-if="
								inc.access.write &&
								inc.ai_enabled &&
								!summary.open
							"
							class="btn btn-outline btn-sm"
							title="Draft a status summary from the record with AI; you edit it before posting"
							@click="draftSummary"
						>
							✨ Status summary
						</button>
					</div>

					<div v-if="summary.open" class="summary-draft">
						<p v-if="summary.drafting" class="sub-text">
							Drafting a status summary…
						</p>
						<template v-else>
							<label for="summary-text" class="sub-text text-xs">
								Status summary drafted with AI: check and edit
								it before posting
							</label>
							<textarea
								id="summary-text"
								v-model="summary.text"
								rows="8"
							></textarea>
							<div class="form-actions">
								<button
									type="button"
									class="btn btn-outline btn-sm"
									@click="
										Object.assign(summary, {
											open: false,
											text: '',
											runId: '',
										})
									"
								>
									Discard
								</button>
								<button
									type="button"
									class="btn btn-outline btn-sm"
									@click="draftSummary"
								>
									Draft again
								</button>
								<button
									type="button"
									class="btn btn-primary btn-sm"
									:disabled="
										postingSummary || !summary.text.trim()
									"
									@click="postSummary"
								>
									{{
										inc.slack_channel_url
											? "Post to timeline and Slack"
											: "Add to timeline"
									}}
								</button>
							</div>
						</template>
					</div>

					<form
						v-if="inc.access.write"
						class="update-form"
						@submit.prevent="postUpdate"
						@keydown.ctrl.enter.prevent="postUpdate"
						@keydown.meta.enter.prevent="postUpdate"
					>
						<textarea
							v-model="newUpdate.text"
							rows="3"
							placeholder="Write an update: what was found, what was done"
						></textarea>
						<div class="update-form-foot">
							<label class="sub-text text-xs">
								Happened at
								<input
									v-model="newUpdate.at"
									type="datetime-local"
									title="When it happened; empty is now"
								/>
							</label>
							<button
								type="submit"
								class="btn btn-primary btn-sm"
								:disabled="posting || !newUpdate.text.trim()"
							>
								Add update
							</button>
						</div>
					</form>

					<ol class="timeline">
						<li
							v-for="e in timeline"
							:key="e.id"
							:class="['timeline-entry', `kind-${e.kind}`]"
						>
							<span class="timeline-icon" aria-hidden="true">{{
								eventIcon(e)
							}}</span>
							<div class="timeline-body">
								<div class="timeline-meta">
									<time
										:datetime="e.occurred_at"
										:title="`Recorded ${formatDateTime(e.recorded_at)}`"
										>{{
											formatDateTime(e.occurred_at)
										}}</time
									>
									<span v-if="e.author" class="sub-text">
										· {{ authorName(e) }}</span
									>
									<span
										v-if="e.kind === 'ai_draft'"
										class="sub-text"
										>· status summary, drafted with AI</span
									>
									<span
										v-if="e.kind === 'slack_message'"
										class="sub-text"
										>· in Slack{{
											e.data?.edited ? " (edited)" : ""
										}}</span
									>
									<button
										v-if="
											canEditEvent(e) &&
											editingEvent !== e.id
										"
										class="btn-icon"
										:title="
											e.kind === 'update'
												? 'Edit the update'
												: 'Move the marker'
										"
										@click="startEditEvent(e)"
									>
										<AppIcon name="edit" size="13" />
									</button>
								</div>

								<form
									v-if="editingEvent === e.id"
									class="event-edit"
									@submit.prevent="saveEvent(e)"
								>
									<textarea
										v-if="e.kind === 'update'"
										v-model="eventEdit.text"
										rows="3"
									></textarea>
									<div class="update-form-foot">
										<input
											v-model="eventEdit.at"
											type="datetime-local"
											required
										/>
										<button
											type="button"
											class="btn btn-outline btn-sm"
											@click="editingEvent = null"
										>
											Cancel
										</button>
										<button
											type="submit"
											class="btn btn-primary btn-sm"
										>
											Save
										</button>
									</div>
								</form>
								<p v-else class="timeline-text">{{ e.text }}</p>
							</div>
						</li>
					</ol>
				</section>
			</div>

			<aside class="incident-side">
				<section class="card">
					<div class="card-head">
						<h2>Details</h2>
						<button
							v-if="inc.access.write && !editingDetails"
							class="btn-icon"
							title="Edit"
							@click="editDetails"
						>
							<AppIcon name="edit" size="14" />
						</button>
					</div>
					<form v-if="editingDetails" @submit.prevent="saveDetails">
						<div class="form-group">
							<label for="d-title">Title</label>
							<input
								id="d-title"
								v-model="details.title"
								required
							/>
						</div>
						<div class="form-group">
							<label for="d-desc">Description</label>
							<textarea
								id="d-desc"
								v-model="details.description"
								rows="4"
							></textarea>
						</div>
						<div class="form-group">
							<label for="d-impact">Impact</label>
							<textarea
								id="d-impact"
								v-model="details.impact"
								rows="3"
							></textarea>
						</div>
						<div class="form-actions">
							<button
								type="button"
								class="btn btn-outline btn-sm"
								@click="editingDetails = false"
							>
								Cancel
							</button>
							<button
								type="submit"
								class="btn btn-primary btn-sm"
							>
								Save
							</button>
						</div>
					</form>
					<dl v-else class="details">
						<dt>Severity</dt>
						<dd>
							<select
								v-if="inc.access.write"
								:value="inc.severity"
								aria-label="Severity"
								@change="
									update({
										severity: (
											$event.target as HTMLSelectElement
										).value as MajorIncidentSeverity,
									})
								"
							>
								<option
									v-for="o in SEVERITY_OPTIONS"
									:key="o.value"
									:value="o.value"
								>
									{{ o.label }}
								</option>
							</select>
							<span v-else>{{ inc.severity }}</span>
						</dd>
						<dt>Description</dt>
						<dd class="prewrap">{{ inc.description || "—" }}</dd>
						<dt>Impact</dt>
						<dd class="prewrap">{{ inc.impact || "—" }}</dd>
						<dt>Opened by</dt>
						<dd>
							{{ userStore.resolveDisplayName(inc.created_by) }},
							{{ formatDateTime(inc.created_at) }}
						</dd>
					</dl>
				</section>

				<section class="card">
					<div class="card-head">
						<h2>Team</h2>
						<button
							v-if="inc.access.manage && !editingTeam"
							class="btn-icon"
							title="Change the lead or team"
							@click="editTeam"
						>
							<AppIcon name="edit" size="14" />
						</button>
					</div>
					<form v-if="editingTeam" @submit.prevent="saveTeam">
						<div class="form-group">
							<label for="t-lead">Lead</label>
							<select id="t-lead" v-model="team.lead">
								<option
									v-for="u in sortedUsers"
									:key="u.username"
									:value="u.username"
								>
									{{ u.displayName }}
								</option>
							</select>
						</div>
						<div class="member-picker">
							<label
								v-for="u in sortedUsers"
								:key="u.username"
								class="checkbox-label"
							>
								<input
									type="checkbox"
									:checked="
										team.members.includes(u.username) ||
										u.username === team.lead ||
										u.username === inc.created_by
									"
									:disabled="
										u.username === team.lead ||
										u.username === inc.created_by
									"
									@change="
										toggleMember(
											u.username,
											($event.target as HTMLInputElement)
												.checked,
										)
									"
								/>
								{{ u.displayName }}
							</label>
						</div>
						<p class="sub-text text-xs">
							The lead and whoever opened the incident are always
							on the team. People added are invited to the Slack
							channel.
						</p>
						<div v-if="inc.slack_enabled" class="form-group">
							<label>People from Slack</label>
							<SlackMemberPicker
								v-model="team.slack_members"
								:users="store.slack?.users ?? []"
								:names="slackNames"
							/>
						</div>
						<div class="form-actions">
							<button
								type="button"
								class="btn btn-outline btn-sm"
								@click="editingTeam = false"
							>
								Cancel
							</button>
							<button
								type="submit"
								class="btn btn-primary btn-sm"
							>
								Save
							</button>
						</div>
					</form>
					<ul v-else class="plain-list">
						<li
							v-for="m in inc.members"
							:key="m.username || m.slack_user_id"
						>
							{{
								m.username
									? userStore.resolveDisplayName(m.username)
									: m.name
							}}
							<span
								v-if="m.username === inc.lead"
								class="status-badge badge-sm info"
								>lead</span
							>
							<span v-if="!m.username" class="sub-text text-xs"
								>Slack only</span
							>
						</li>
					</ul>
				</section>

				<section class="card">
					<h2>Open periods</h2>
					<ul class="plain-list">
						<li v-for="(p, i) in inc.periods" :key="i">
							{{ formatDateTime(p.opened_at) }} –
							{{
								p.closed_at
									? formatDateTime(p.closed_at)
									: "now"
							}}
						</li>
					</ul>
					<p class="sub-text">
						{{
							inc.status === "closed"
								? "Time to closure"
								: "Open for"
						}}:
						<strong>{{ openFor }}</strong>
					</p>
				</section>

				<section class="card">
					<h2>Alerts</h2>
					<p v-if="inc.alerts.length === 0" class="sub-text">
						No alerts linked. Escalate one from Monitoring to link
						it.
					</p>
					<ul v-else class="plain-list">
						<li
							v-for="a in inc.alerts"
							:key="a.id"
							class="alert-row"
						>
							<span>
								{{ alertLabel(a) }}
								<span class="sub-text text-xs">
									· {{ a.status }} · since
									{{ formatDateTime(a.down_since) }}
								</span>
							</span>
							<button
								v-if="inc.access.write"
								class="btn-icon"
								title="Unlink"
								@click="unlink(a.id, alertLabel(a))"
							>
								<AppIcon name="x" size="13" />
							</button>
						</li>
					</ul>
				</section>

				<section v-if="hasReport || inc.access.manage" class="card">
					<div class="card-head">
						<h2>Report</h2>
						<button
							v-if="inc.access.manage"
							class="btn-icon"
							title="Edit the report"
							@click="reportModal = 'edit'"
						>
							<AppIcon name="edit" size="14" />
						</button>
					</div>
					<p class="sub-text">
						{{
							hasReport
								? inc.report.summary ||
									"The report has no summary yet."
								: "Filled in when the incident is closed."
						}}
					</p>
				</section>
			</aside>
		</div>

		<IncidentReportModal
			v-if="inc && reportModal"
			:report="inc.report"
			:incident-id="inc.id"
			:ai-enabled="inc.ai_enabled"
			:closing="reportModal === 'close'"
			:saving="reportSaving"
			:error="reportError"
			@close="
				reportModal = null;
				reportError = null;
			"
			@save="saveReport"
		/>
	</div>
</template>

<style scoped>
.timeline-head {
	display: flex;
	align-items: center;
	justify-content: space-between;
	gap: 12px;
}

.summary-draft {
	display: flex;
	flex-direction: column;
	gap: 8px;
	margin-bottom: 16px;
	padding: 12px;
	border-radius: 6px;
	background: var(--bg-hover);

	textarea {
		resize: vertical;
	}

	.form-actions {
		margin: 0;
	}
}

.incident-layout {
	display: grid;
	grid-template-columns: minmax(0, 1fr) 360px;
	gap: 20px;
	align-items: start;

	@media (max-width: 960px) {
		grid-template-columns: 1fr;
	}
}

.incident-main {
	display: flex;
	flex-direction: column;
	gap: 16px;
	min-width: 0;

	& .card {
		margin: 0;
	}
}

.incident-side {
	display: flex;
	flex-direction: column;
	gap: 16px;

	& .card {
		margin: 0;
	}
}

.incident-actions {
	display: flex;
	flex-wrap: wrap;
	align-items: center;
	gap: 8px;
}

.card h2 {
	font-size: 1rem;
	margin: 0 0 12px;
	border-bottom: none;
	padding-bottom: 0;
}

.card-head {
	display: flex;
	justify-content: space-between;
	align-items: center;
	margin-bottom: 12px;

	& h2 {
		margin: 0;
	}
}

.update-form,
.event-edit {
	display: flex;
	flex-direction: column;
	gap: 8px;
	margin-bottom: 16px;

	& textarea {
		resize: vertical;
	}
}

.update-form-foot {
	display: flex;
	align-items: center;
	justify-content: flex-end;
	gap: 8px;

	& label {
		display: flex;
		align-items: center;
		gap: 6px;
		margin-right: auto;
	}
}

.timeline {
	list-style: none;
	margin: 0;
	padding: 0;
}

.timeline-entry {
	display: flex;
	gap: 10px;
	padding: 10px 0;
	border-top: 1px solid var(--border-color);

	&.kind-opened,
	&.kind-closed {
		font-weight: 600;
	}
	&.kind-status,
	&.kind-severity,
	&.kind-lead,
	&.kind-member,
	&.kind-details,
	&.kind-alert_linked,
	&.kind-alert_unlinked,
	&.kind-nag {
		color: var(--text-muted);
		font-size: 13px;
	}
}

.timeline-icon {
	width: 20px;
	text-align: center;
	flex-shrink: 0;
}

.timeline-body {
	flex: 1;
	min-width: 0;
}

.timeline-meta {
	display: flex;
	align-items: center;
	gap: 4px;
	font-size: 12px;
	color: var(--text-muted);
	font-weight: normal;
}

.timeline-text {
	margin: 2px 0 0;
	white-space: pre-wrap;
	overflow-wrap: anywhere;
}

.btn-icon {
	background: transparent;
	border: none;
	color: var(--text-muted);
	cursor: pointer;
	padding: 2px 4px;
	border-radius: 4px;

	&:hover {
		background: var(--bg-hover);
		color: var(--text-main);
	}
}

.details {
	margin: 0;

	& dt {
		font-size: 12px;
		color: var(--text-muted);
		margin-top: 10px;
	}
	& dd {
		margin: 2px 0 0;
	}
}

.prewrap {
	white-space: pre-wrap;
	overflow-wrap: anywhere;
}

.plain-list {
	list-style: none;
	margin: 0 0 8px;
	padding: 0;
	display: flex;
	flex-direction: column;
	gap: 6px;
}

.alert-row {
	display: flex;
	justify-content: space-between;
	gap: 8px;
}

.member-picker {
	display: flex;
	flex-direction: column;
	gap: 4px;
	max-height: 200px;
	overflow-y: auto;
	margin-bottom: 8px;
}
</style>
