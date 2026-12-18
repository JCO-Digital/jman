<script setup lang="ts">
import { computed, reactive, ref } from "vue";
import AppIcon from "./AppIcon.vue";
import { useMajorIncidentStore } from "../stores/majorIncidents";
import { useUserStore } from "../stores/user";
import { useToastStore } from "../stores/toast";
import { useConfirm } from "../composables/useConfirm";
import type {
	AIIncidentActions,
	MajorIncidentAction,
	MajorIncidentDetail,
} from "../types";

// An incident's action items: things to do, each with a done box and an
// optional assignee from the team. The team adds them by hand or from the
// incident-actions agent's suggestions. Every change is also a timeline
// entry and goes to the Slack channel, which the parent reloads for.

const props = defineProps<{ incident: MajorIncidentDetail }>();
const emit = defineEmits<{ (e: "changed"): void }>();

const store = useMajorIncidentStore();
const userStore = useUserStore();
const toast = useToastStore();
const { confirm } = useConfirm();

const canWrite = computed(() => props.incident.access.write);
const openCount = computed(
	() => props.incident.actions.filter((a) => !a.done).length,
);

// --- Assignees: team members, by "u:<username>" or "s:<slack id>" --------

const assigneeOptions = computed(() =>
	props.incident.members
		.map((m) =>
			m.username
				? {
						key: `u:${m.username}`,
						name: userStore.resolveDisplayName(m.username),
					}
				: { key: `s:${m.slack_user_id}`, name: m.name },
		)
		.sort((a, b) => a.name.localeCompare(b.name)),
);

function assigneeKey(a: {
	assignee?: string;
	assignee_slack_user_id?: string;
}): string {
	if (a.assignee) return `u:${a.assignee}`;
	if (a.assignee_slack_user_id) return `s:${a.assignee_slack_user_id}`;
	return "";
}

function assigneeFields(key: string) {
	return {
		assignee: key.startsWith("u:") ? key.slice(2) : "",
		assignee_slack_user_id: key.startsWith("s:") ? key.slice(2) : "",
	};
}

function assigneeName(a: MajorIncidentAction): string {
	const key = assigneeKey(a);
	if (!key) return "";
	return (
		assigneeOptions.value.find((o) => o.key === key)?.name ??
		(a.assignee ? userStore.resolveDisplayName(a.assignee) : "")
	);
}

async function attempt(fn: () => Promise<unknown>, done?: string) {
	try {
		await fn();
		if (done) toast.addToast(done, "success");
		emit("changed");
		return true;
	} catch (e) {
		toast.addToast(e instanceof Error ? e.message : String(e), "error");
		return false;
	}
}

// --- Adding --------------------------------------------------------------

const newItem = reactive({ text: "", assignee: "" });
const adding = ref(false);
async function add() {
	if (!newItem.text.trim()) return;
	adding.value = true;
	const ok = await attempt(() =>
		store.addAction(props.incident.id, {
			text: newItem.text.trim(),
			...assigneeFields(newItem.assignee),
		}),
	);
	adding.value = false;
	if (ok) Object.assign(newItem, { text: "", assignee: "" });
}

// --- Changing ------------------------------------------------------------

function toggle(a: MajorIncidentAction) {
	attempt(() =>
		store.updateAction(props.incident.id, a.id, { done: !a.done }),
	);
}

const editing = ref<number | null>(null);
const edit = reactive({ text: "", assignee: "" });
function startEdit(a: MajorIncidentAction) {
	editing.value = a.id;
	Object.assign(edit, { text: a.text, assignee: assigneeKey(a) });
}
async function saveEdit(a: MajorIncidentAction) {
	const changes: Parameters<typeof store.updateAction>[2] = {};
	if (edit.text.trim() !== a.text) changes.text = edit.text.trim();
	if (edit.assignee !== assigneeKey(a))
		Object.assign(changes, assigneeFields(edit.assignee));
	if (
		!Object.keys(changes).length ||
		(await attempt(() =>
			store.updateAction(props.incident.id, a.id, changes),
		))
	)
		editing.value = null;
}

async function remove(a: MajorIncidentAction) {
	if (
		!(await confirm(`Remove the action item "${a.text.split("\n")[0]}"?`, {
			confirmLabel: "Remove",
			danger: true,
		}))
	)
		return;
	attempt(() => store.deleteAction(props.incident.id, a.id));
}

// --- AI suggestions (incident-actions agent) -----------------------------

type Suggestion = AIIncidentActions["actions"][number] & { pick: boolean };
const suggesting = ref(false);
const suggestions = ref<Suggestion[] | null>(null);
async function suggest() {
	suggesting.value = true;
	try {
		const out = await store.suggestActions(props.incident.id);
		suggestions.value = out.actions.map((s) => ({ ...s, pick: true }));
		if (!out.actions.length)
			toast.addToast("The AI has nothing to add to the list.", "info");
	} catch (e) {
		toast.addToast(e instanceof Error ? e.message : String(e), "error");
	} finally {
		suggesting.value = false;
	}
}
const addingSuggestions = ref(false);
async function addSuggestions() {
	const picked = (suggestions.value ?? []).filter((s) => s.pick);
	addingSuggestions.value = true;
	let added = 0;
	for (const s of picked) {
		try {
			await store.addAction(props.incident.id, {
				text: s.text,
				assignee: s.assignee ?? "",
				assignee_slack_user_id: s.assignee_slack_user_id ?? "",
			});
			added++;
		} catch (e) {
			toast.addToast(e instanceof Error ? e.message : String(e), "error");
		}
	}
	addingSuggestions.value = false;
	if (added) {
		toast.addToast(
			added === 1 ? "Action item added" : `${added} action items added`,
			"success",
		);
		emit("changed");
	}
	suggestions.value = null;
}
</script>

<template>
	<section class="card actions-card">
		<div class="actions-head">
			<h2>
				Action items
				<span v-if="incident.actions.length" class="sub-text">
					{{ openCount }} open
				</span>
			</h2>
			<button
				v-if="canWrite && incident.ai_enabled && !suggestions"
				class="btn btn-outline btn-sm"
				:disabled="suggesting"
				title="Suggest action items from the incident's record with AI; you pick which to add"
				@click="suggest"
			>
				{{ suggesting ? "Thinking…" : "✨ Suggest" }}
			</button>
		</div>

		<div v-if="suggestions?.length" class="suggestions">
			<p class="sub-text text-xs">Suggested with AI: pick what to add</p>
			<label v-for="(s, i) in suggestions" :key="i" class="suggestion">
				<input v-model="s.pick" type="checkbox" />
				<span>
					<span class="item-text">{{ s.text }}</span>
					<span v-if="s.assignee_name" class="assignee-chip">
						{{ s.assignee_name }}
					</span>
					<span class="sub-text text-xs suggestion-reason">
						{{ s.reason }}
					</span>
				</span>
			</label>
			<div class="form-actions">
				<button
					type="button"
					class="btn btn-outline btn-sm"
					@click="suggestions = null"
				>
					Dismiss
				</button>
				<button
					type="button"
					class="btn btn-primary btn-sm"
					:disabled="
						addingSuggestions || !suggestions.some((s) => s.pick)
					"
					@click="addSuggestions"
				>
					Add selected
				</button>
			</div>
		</div>

		<ul v-if="incident.actions.length" class="action-list">
			<li
				v-for="a in incident.actions"
				:key="a.id"
				class="action-item"
				:class="{ done: a.done }"
			>
				<form
					v-if="editing === a.id"
					class="action-form"
					@submit.prevent="saveEdit(a)"
					@keydown.ctrl.enter.prevent="saveEdit(a)"
					@keydown.meta.enter.prevent="saveEdit(a)"
				>
					<textarea
						v-model="edit.text"
						rows="2"
						aria-label="Action item"
					></textarea>
					<div class="action-form-foot">
						<select v-model="edit.assignee" aria-label="Assignee">
							<option value="">No one</option>
							<option
								v-for="o in assigneeOptions"
								:key="o.key"
								:value="o.key"
							>
								{{ o.name }}
							</option>
						</select>
						<button
							type="button"
							class="btn btn-outline btn-sm"
							@click="editing = null"
						>
							Cancel
						</button>
						<button
							type="submit"
							class="btn btn-primary btn-sm"
							:disabled="!edit.text.trim()"
						>
							Save
						</button>
					</div>
				</form>
				<template v-else>
					<input
						type="checkbox"
						:checked="a.done"
						:disabled="!canWrite"
						:aria-label="
							a.done ? 'Mark as not done' : 'Mark as done'
						"
						@change="toggle(a)"
					/>
					<div class="action-body">
						<span class="item-text">{{ a.text }}</span>
						<span v-if="assigneeName(a)" class="assignee-chip">
							{{ assigneeName(a) }}
						</span>
						<span
							v-if="a.done && a.done_by"
							class="sub-text text-xs"
						>
							done by
							{{ userStore.resolveDisplayName(a.done_by) }}
						</span>
					</div>
					<div v-if="canWrite" class="action-tools">
						<button
							class="icon-btn"
							title="Edit"
							@click="startEdit(a)"
						>
							<AppIcon name="edit" size="14" />
						</button>
						<button
							class="icon-btn"
							title="Remove"
							@click="remove(a)"
						>
							<AppIcon name="x" size="14" />
						</button>
					</div>
				</template>
			</li>
		</ul>
		<p v-else-if="!canWrite" class="sub-text">No action items.</p>

		<form
			v-if="canWrite"
			class="action-form"
			@submit.prevent="add"
			@keydown.ctrl.enter.prevent="add"
			@keydown.meta.enter.prevent="add"
		>
			<textarea
				v-model="newItem.text"
				rows="2"
				placeholder="Add an action item: what needs to be done"
				aria-label="New action item"
			></textarea>
			<div class="action-form-foot">
				<select v-model="newItem.assignee" aria-label="Assignee">
					<option value="">No one</option>
					<option
						v-for="o in assigneeOptions"
						:key="o.key"
						:value="o.key"
					>
						{{ o.name }}
					</option>
				</select>
				<button
					type="submit"
					class="btn btn-primary btn-sm"
					:disabled="adding || !newItem.text.trim()"
				>
					Add
				</button>
			</div>
		</form>
	</section>
</template>

<style scoped>
.actions-head {
	margin-bottom: 12px;
	display: flex;
	align-items: center;
	justify-content: space-between;
	gap: 12px;

	h2 {
		font-size: 1rem;
		margin: 0;
		padding: 0;
		border-bottom: none;
	}

	h2 .sub-text {
		font-size: 13px;
		font-weight: 400;
		margin-left: 6px;
	}
}

.action-list {
	list-style: none;
	margin: 0 0 12px;
	padding: 0;
}

.action-item {
	display: flex;
	align-items: flex-start;
	gap: 10px;
	padding: 8px 0;
	border-bottom: 1px solid var(--border-color);

	> input[type="checkbox"] {
		margin-top: 3px;
	}

	&.done .item-text {
		text-decoration: line-through;
		color: var(--text-muted);
	}

	&:hover .action-tools {
		opacity: 1;
	}

	> .action-form {
		flex: 1;
	}
}

.action-body {
	flex: 1;
	display: flex;
	flex-wrap: wrap;
	align-items: baseline;
	gap: 4px 8px;
	min-width: 0;
}

.item-text {
	white-space: pre-wrap;
	overflow-wrap: anywhere;
}

.assignee-chip {
	padding: 0 8px;
	border-radius: 9999px;
	background: var(--badge-default-bg);
	color: var(--badge-default-text);
	font-size: 12px;
	white-space: nowrap;
}

.action-tools {
	display: flex;
	gap: 2px;
	opacity: 0;
	transition: opacity 0.1s;

	&:focus-within {
		opacity: 1;
	}

	@media (hover: none) {
		opacity: 1;
	}
}

.icon-btn {
	display: inline-flex;
	padding: 4px;
	border: none;
	border-radius: 4px;
	background: transparent;
	color: var(--text-muted);
	cursor: pointer;

	&:hover {
		background: var(--bg-hover);
		color: var(--text-main);
	}
}

.action-form {
	display: flex;
	flex-direction: column;
	gap: 8px;

	textarea {
		resize: vertical;
	}
}

.action-form-foot {
	display: flex;
	justify-content: flex-end;
	gap: 8px;

	select {
		margin-right: auto;
		max-width: 220px;
	}
}

.suggestions {
	display: flex;
	flex-direction: column;
	gap: 8px;
	margin-bottom: 12px;
	padding: 12px;
	border-radius: 6px;
	background: var(--bg-hover);

	.form-actions {
		margin: 0;
	}
}

.suggestion {
	display: flex;
	align-items: flex-start;
	gap: 10px;
	cursor: pointer;

	input {
		margin-top: 3px;
	}

	> span {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 4px 8px;
	}
}

.suggestion-reason {
	flex-basis: 100%;
}
</style>
