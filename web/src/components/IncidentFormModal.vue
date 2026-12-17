<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref } from "vue";
import { useRouter } from "vue-router";
import { useMajorIncidentStore } from "../stores/majorIncidents";
import { useAuthStore } from "../stores/auth";
import { useUserStore } from "../stores/user";
import { useToastStore } from "../stores/toast";
import { useAIStore } from "../stores/ai";
import AppIcon from "./AppIcon.vue";
import SlackMemberPicker from "./SlackMemberPicker.vue";
import type {
	AIIncidentSeverity,
	Incident,
	MajorIncident,
	MajorIncidentSeverity,
} from "../types";
import {
	alertLabel,
	fromLocalInput,
	incidentRef,
	SEVERITY_OPTIONS,
	severityForAlert,
	toLocalInput,
} from "../utils/majorIncident";

// Starts an incident, from scratch or by escalating an alert. Escalating
// can also link the alert to an incident that is already open.

const props = defineProps<{
	/** The alert being escalated. */
	alert?: Incident | null;
}>();

const emit = defineEmits<{
	(e: "close"): void;
	(e: "saved", id: number): void;
}>();

const store = useMajorIncidentStore();
const authStore = useAuthStore();
const userStore = useUserStore();
const toast = useToastStore();
const router = useRouter();
const aiStore = useAIStore();

const mode = ref<"new" | "link">("new");
const openIncidents = ref<MajorIncident[]>([]);
const linkTo = ref<number | "">("");

const alert = props.alert ?? null;
const me = authStore.user?.username ?? "";
const form = reactive({
	title: alert ? alertLabel(alert) : "",
	description: alert?.error_message ?? "",
	impact: "",
	severity: (alert
		? severityForAlert(alert)
		: "major") as MajorIncidentSeverity,
	lead: me,
	members: [] as string[],
	slack_members: [] as string[],
	invite_team: true,
	// Escalating starts the clock when the alert did.
	opened_at: alert ? toLocalInput(alert.down_since) : "",
});

const isSaving = ref(false);
const saveError = ref<string | null>(null);
const titleInput = ref<HTMLInputElement | null>(null);

onMounted(async () => {
	userStore.ensureUsers();
	nextTick(() => titleInput.value?.focus());
	// Slack-only members and the invite need Slack channels.
	store.fetchSlackUsers().catch(() => undefined);
	aiStore.fetchStatus().catch(() => undefined);
	if (alert) {
		try {
			openIncidents.value = await store.fetchActive();
		} catch {
			openIncidents.value = [];
		}
	}
});

// The lead and the creator are always on the team.
const otherUsers = computed(() =>
	[...userStore.users]
		.filter((u) => u.username !== form.lead && u.username !== me)
		.sort((a, b) => a.displayName.localeCompare(b.displayName)),
);

const slackEnabled = computed(() => !!store.slack?.enabled);

// --- Severity suggestion (incident-severity agent) -----------------------

const aiEnabled = computed(() => !!aiStore.status?.enabled);
const suggesting = ref(false);
const suggestion = ref<AIIncidentSeverity | null>(null);
const suggestionError = ref<string | null>(null);

async function suggestSeverity() {
	suggesting.value = true;
	suggestion.value = null;
	suggestionError.value = null;
	try {
		suggestion.value = await store.suggestSeverity({
			title: form.title,
			description: form.description,
			impact: form.impact,
			alert_ids: alert ? [alert.id] : [],
		});
	} catch (e) {
		suggestionError.value = (e as Error).message;
	} finally {
		suggesting.value = false;
	}
}

function toggleMember(username: string, on: boolean) {
	form.members = on
		? [...form.members, username]
		: form.members.filter((m) => m !== username);
}

async function save() {
	saveError.value = null;
	isSaving.value = true;
	try {
		if (mode.value === "link") {
			if (linkTo.value === "" || !alert) {
				saveError.value = "Choose an incident.";
				return;
			}
			await store.linkAlert(linkTo.value, alert.id);
			toast.addToast(
				`Alert linked to ${incidentRef(linkTo.value)}`,
				"success",
			);
			emit("saved", linkTo.value);
			return;
		}
		if (!form.title.trim()) {
			saveError.value = "Title is required.";
			return;
		}
		const created = await store.createIncident({
			title: form.title.trim(),
			description: form.description.trim(),
			impact: form.impact.trim(),
			severity: form.severity,
			lead: form.lead,
			members: form.members.filter((m) => m !== form.lead),
			alert_ids: alert ? [alert.id] : [],
			opened_at: fromLocalInput(form.opened_at),
			slack_members: slackEnabled.value ? form.slack_members : [],
			invite_team: form.invite_team,
		});
		toast.addToast(`${incidentRef(created)} opened`, "success");
		emit("saved", created.id);
		router.push({ name: "incident", params: { id: created.id } });
	} catch (e) {
		saveError.value = e instanceof Error ? e.message : String(e);
	} finally {
		isSaving.value = false;
	}
}
</script>

<template>
	<Teleport to="body">
		<div class="modal-overlay" @click.self="emit('close')">
			<form
				class="modal-content card"
				@submit.prevent="save"
				@keydown.ctrl.enter.prevent="save"
				@keydown.meta.enter.prevent="save"
			>
				<div class="modal-header">
					<h2>
						{{ alert ? "Escalate alert" : "Start an incident" }}
					</h2>
					<button
						type="button"
						class="modal-close"
						title="Close"
						@click="emit('close')"
					>
						<AppIcon name="x" size="20" />
					</button>
				</div>

				<p v-if="alert" class="sub-text escalated-alert">
					{{ alertLabel(alert) }}
				</p>

				<div v-if="alert" class="mode-switch" role="radiogroup">
					<label class="checkbox-label">
						<input v-model="mode" type="radio" value="new" />
						New incident
					</label>
					<label class="checkbox-label">
						<input
							v-model="mode"
							type="radio"
							value="link"
							:disabled="openIncidents.length === 0"
						/>
						Add to an open incident
						<span
							v-if="openIncidents.length === 0"
							class="sub-text"
						>
							(none open)
						</span>
					</label>
				</div>

				<template v-if="mode === 'link'">
					<div class="form-group">
						<label for="inc-link">Incident</label>
						<select id="inc-link" v-model="linkTo" required>
							<option value="" disabled>Choose…</option>
							<option
								v-for="inc in openIncidents"
								:key="inc.id"
								:value="inc.id"
							>
								{{ incidentRef(inc) }} · {{ inc.title }}
							</option>
						</select>
					</div>
				</template>

				<template v-else>
					<div class="form-group">
						<label for="inc-title">
							Title <span class="text-error">*</span>
						</label>
						<input
							id="inc-title"
							ref="titleInput"
							v-model="form.title"
							type="text"
							maxlength="200"
							required
						/>
					</div>
					<div class="form-group">
						<label for="inc-desc">Description</label>
						<textarea
							id="inc-desc"
							v-model="form.description"
							rows="3"
							placeholder="What is happening?"
						></textarea>
					</div>
					<div class="form-group">
						<label for="inc-impact">Impact</label>
						<textarea
							id="inc-impact"
							v-model="form.impact"
							rows="2"
							placeholder="Who or what is affected?"
						></textarea>
					</div>
					<div
						v-if="suggestion || suggestionError"
						class="severity-suggestion"
						role="status"
					>
						<template v-if="suggestion">
							<p>
								AI suggests
								<strong>{{ suggestion.severity }}</strong>
								<span class="sub-text">
									({{
										suggestion.confidence
									}}
									confidence)</span
								>: {{ suggestion.rationale }}
							</p>
							<button
								v-if="suggestion.severity !== form.severity"
								type="button"
								class="btn btn-outline btn-sm"
								@click="form.severity = suggestion.severity"
							>
								Use {{ suggestion.severity }}
							</button>
						</template>
						<p v-else class="form-error">{{ suggestionError }}</p>
					</div>
					<div class="form-row">
						<div class="form-group">
							<label for="inc-severity">Severity</label>
							<div class="severity-field">
								<select
									id="inc-severity"
									v-model="form.severity"
								>
									<option
										v-for="o in SEVERITY_OPTIONS"
										:key="o.value"
										:value="o.value"
									>
										{{ o.label }}
									</option>
								</select>
								<button
									v-if="aiEnabled"
									type="button"
									class="btn btn-outline btn-sm"
									:disabled="suggesting || !form.title.trim()"
									title="Ask AI for a severity from the title, description and impact"
									@click="suggestSeverity"
								>
									{{
										suggesting ? "Thinking…" : "✨ Suggest"
									}}
								</button>
							</div>
						</div>
						<div class="form-group">
							<label for="inc-lead">Lead</label>
							<select id="inc-lead" v-model="form.lead">
								<option
									v-for="u in userStore.users"
									:key="u.username"
									:value="u.username"
								>
									{{ u.displayName }}
								</option>
							</select>
						</div>
						<div class="form-group">
							<label for="inc-opened">Started</label>
							<input
								id="inc-opened"
								v-model="form.opened_at"
								type="datetime-local"
								title="When the incident started; empty is now"
							/>
						</div>
					</div>
					<div class="form-group">
						<label>Team</label>
						<p class="sub-text text-xs">
							The lead and you are always on the team. Only the
							team and admins see the incident.
						</p>
						<div class="member-picker">
							<label
								v-for="u in otherUsers"
								:key="u.username"
								class="checkbox-label"
							>
								<input
									type="checkbox"
									:checked="form.members.includes(u.username)"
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
					</div>
					<template v-if="slackEnabled">
						<div class="form-group">
							<label>People from Slack</label>
							<p class="sub-text text-xs">
								Partners and others who aren't jman users: they
								join the incident's Slack channel but can't open
								it in jman.
							</p>
							<SlackMemberPicker
								v-model="form.slack_members"
								:users="store.slack?.users ?? []"
							/>
						</div>
						<label class="checkbox-label">
							<input v-model="form.invite_team" type="checkbox" />
							Invite the team to the incident's Slack channel (the
							lead always is)
						</label>
					</template>
				</template>

				<p v-if="saveError" class="form-error">{{ saveError }}</p>
				<div class="form-actions">
					<button
						type="button"
						class="btn btn-outline"
						@click="emit('close')"
					>
						Cancel
					</button>
					<button
						type="submit"
						class="btn btn-primary"
						:disabled="isSaving"
					>
						{{
							mode === "link"
								? "Link alert"
								: isSaving
									? "Opening…"
									: "Open incident"
						}}
					</button>
				</div>
			</form>
		</div>
	</Teleport>
</template>

<style scoped>
.escalated-alert {
	margin: -8px 0 12px;
}

.mode-switch {
	display: flex;
	gap: 20px;
	margin-bottom: 16px;
}

.member-picker {
	display: grid;
	grid-template-columns: repeat(auto-fill, minmax(160px, 1fr));
	gap: 6px 12px;
	max-height: 160px;
	overflow-y: auto;
	padding: 8px 10px;
	border: 1px solid var(--border-color);
	border-radius: 6px;
}

textarea {
	resize: vertical;
}

.severity-field {
	display: flex;
	gap: 8px;
	align-items: center;
}

.severity-suggestion {
	display: flex;
	gap: 12px;
	align-items: center;
	justify-content: space-between;
	margin-bottom: 12px;
	padding: 8px 12px;
	border-radius: 6px;
	background: var(--bg-hover);

	p {
		margin: 0;
	}
}
</style>
