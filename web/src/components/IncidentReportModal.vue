<script setup lang="ts">
import { onMounted, onUnmounted, watch } from "vue";
import AppIcon from "./AppIcon.vue";
import type { AIIncidentReportDraft, MajorIncidentReport } from "../types";
import {
	formatDateTime,
	fromLocalInput,
	incidentRef,
} from "../utils/majorIncident";
import { useConfirm } from "../composables/useConfirm";
import {
	reportDraft,
	requestAIReportDraft,
} from "../composables/useReportDraft";

// The incident report's sections: filled in when closing the incident
// (closing adds the closed marker) or edited later. The report goes to
// customers and partners, so its timeline is written for them, not copied
// from the incident's. What is written is a draft kept outside the modal
// (useReportDraft), so closing the modal doesn't lose it.

const props = defineProps<{
	report: MajorIncidentReport;
	/** Closing: asks when the incident ended too. */
	closing?: boolean;
	saving?: boolean;
	error?: string | null;
	/** The incident, and whether AI may draft the report. */
	incidentId: number;
	aiEnabled?: boolean;
}>();

const emit = defineEmits<{
	(e: "close"): void;
	(e: "save", report: MajorIncidentReport, closedAt?: string): void;
}>();

const draft = reportDraft(props.incidentId, props.report);
const form = draft.report;
onMounted(() => (draft.open = true));
onUnmounted(() => (draft.open = false));

/** Starts again from the saved report; the draft is then dropped from
 * storage as it holds nothing new. */
function discard() {
	Object.assign(draft, {
		base: { ...props.report },
		closedAt: "",
		gaps: [],
		pendingAI: null,
		restored: false,
		draftError: null,
	});
	Object.assign(form, props.report);
}

const sections: {
	key: keyof MajorIncidentReport;
	label: string;
	hint: string;
	rows: number;
}[] = [
	{
		key: "summary",
		label: "Summary",
		hint: "What happened, in a few sentences.",
		rows: 3,
	},
	{
		key: "impact",
		label: "Impact",
		hint: "Who and what was affected, and for how long.",
		rows: 3,
	},
	{
		key: "timeline",
		label: "Timeline",
		hint: 'The main events, written for the report\'s readers: one per line, e.g. "02:10 Sites stopped responding".',
		rows: 6,
	},
	{
		key: "root_cause",
		label: "Root cause",
		hint: "Why it happened.",
		rows: 3,
	},
	{ key: "resolution", label: "Resolution", hint: "What fixed it.", rows: 3 },
	{
		key: "follow_ups",
		label: "Follow-ups",
		hint: "What we'll do so it doesn't happen again.",
		rows: 3,
	},
];

// --- AI draft (incident-report agent) ----------------------------------

const { confirm } = useConfirm();

function askAI() {
	requestAIReportDraft(
		props.incidentId,
		draft,
		incidentRef(props.incidentId),
	);
}

/** Fills the empty sections with the AI's draft, and the written ones too
 * if the user agrees. */
async function applyAI(d: AIIncidentReportDraft) {
	draft.pendingAI = null;
	const written = sections.filter(
		(s) => form[s.key].trim() && d[s.key].trim(),
	);
	const replace =
		written.length > 0 &&
		(await confirm(
			`The AI's draft is ready. ${written.map((s) => s.label).join(", ")} already ${written.length === 1 ? "has" : "have"} text. Replace ${written.length === 1 ? "it" : "them"} with the AI's draft too? Cancel keeps ${written.length === 1 ? "it" : "them"} and fills only the empty sections.`,
			{ confirmLabel: "Replace" },
		));
	for (const s of sections) {
		if (!form[s.key].trim() || replace) form[s.key] = d[s.key];
	}
	draft.gaps = d.gaps;
}

// The AI's draft, when it arrives with the modal open or arrived while it
// was closed.
watch(
	() => draft.pendingAI,
	(d) => {
		if (d) applyAI(d);
	},
	{ immediate: true },
);

function save() {
	emit(
		"save",
		{ ...form },
		props.closing ? fromLocalInput(draft.closedAt) : undefined,
	);
}
</script>

<template>
	<Teleport to="body">
		<div class="modal-overlay" @click.self="emit('close')">
			<form
				class="modal-content modal-lg card"
				@submit.prevent="save"
				@keydown.ctrl.enter.prevent="save"
				@keydown.meta.enter.prevent="save"
			>
				<div class="modal-header">
					<h2>
						{{ closing ? "Close the incident" : "Edit the report" }}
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

				<div
					v-if="draft.restored"
					class="report-restored"
					role="status"
				>
					<span>
						Your unsaved draft{{
							draft.savedAt
								? ` from ${formatDateTime(draft.savedAt)}`
								: ""
						}}
						is restored.
					</span>
					<button
						type="button"
						class="btn btn-outline btn-sm"
						title="Throw the draft away and start from the saved report"
						@click="discard"
					>
						Discard draft
					</button>
				</div>

				<div class="report-intro">
					<p class="sub-text">
						The report goes to customers and partners: keep it clear
						and leave out internal detail. The incident's own
						timeline keeps the full record.
					</p>
					<button
						v-if="aiEnabled"
						type="button"
						class="btn btn-outline btn-sm"
						:disabled="draft.drafting"
						title="Draft the sections from the incident's record with AI; you review them before saving"
						@click="askAI"
					>
						{{
							draft.drafting
								? "Drafting… (up to a minute or two)"
								: "✨ Draft with AI"
						}}
					</button>
				</div>
				<p v-if="draft.draftError" class="form-error">
					{{ draft.draftError }}
				</p>
				<div v-if="draft.gaps.length" class="report-gaps" role="status">
					<strong>Check before sending (from the AI draft):</strong>
					<ul>
						<li v-for="g in draft.gaps" :key="g">{{ g }}</li>
					</ul>
				</div>

				<div v-if="closing" class="form-group">
					<label for="report-closed-at">Ended</label>
					<input
						id="report-closed-at"
						v-model="draft.closedAt"
						type="datetime-local"
						title="When the incident ended; empty is now"
					/>
				</div>

				<div v-for="s in sections" :key="s.key" class="form-group">
					<label :for="`report-${s.key}`">{{ s.label }}</label>
					<textarea
						:id="`report-${s.key}`"
						v-model="form[s.key]"
						:rows="s.rows"
						:placeholder="s.hint"
					></textarea>
				</div>

				<p v-if="error" class="form-error">{{ error }}</p>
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
						:disabled="saving"
					>
						{{ closing ? "Close incident" : "Save report" }}
					</button>
				</div>
			</form>
		</div>
	</Teleport>
</template>

<style scoped>
textarea {
	resize: vertical;
}

.report-intro {
	display: flex;
	gap: 16px;
	align-items: flex-start;
	justify-content: space-between;

	button {
		flex-shrink: 0;
	}
}

.report-restored {
	display: flex;
	gap: 12px;
	align-items: center;
	justify-content: space-between;
	margin-bottom: 12px;
	padding: 8px 12px;
	border-radius: 6px;
	background: var(--bg-hover);
}

.report-gaps {
	margin-bottom: 12px;
	padding: 8px 12px;
	border-radius: 6px;
	background: var(--bg-hover);

	ul {
		margin: 4px 0 0;
		padding-left: 20px;
	}
}
</style>
