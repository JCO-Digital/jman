<script setup lang="ts">
import { reactive, ref } from "vue";
import AppIcon from "./AppIcon.vue";
import type { MajorIncidentReport } from "../types";
import { fromLocalInput } from "../utils/majorIncident";

// The incident report's sections: filled in when closing the incident
// (closing adds the closed marker) or edited later. The report goes to
// customers and partners, so its timeline is written for them, not copied
// from the incident's.

const props = defineProps<{
	report: MajorIncidentReport;
	/** Closing: asks when the incident ended too. */
	closing?: boolean;
	saving?: boolean;
	error?: string | null;
}>();

const emit = defineEmits<{
	(e: "close"): void;
	(e: "save", report: MajorIncidentReport, closedAt?: string): void;
}>();

const form = reactive<MajorIncidentReport>({ ...props.report });
const closedAt = ref("");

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

function save() {
	emit(
		"save",
		{ ...form },
		props.closing ? fromLocalInput(closedAt.value) : undefined,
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

				<p class="sub-text">
					The report goes to customers and partners: keep it clear and
					leave out internal detail. The incident's own timeline keeps
					the full record.
				</p>

				<div v-if="closing" class="form-group">
					<label for="report-closed-at">Ended</label>
					<input
						id="report-closed-at"
						v-model="closedAt"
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
</style>
