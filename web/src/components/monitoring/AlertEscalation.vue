<script setup lang="ts">
import { ref } from "vue";
import { useAuthStore } from "../../stores/auth";
import IncidentFormModal from "../IncidentFormModal.vue";
import type { Incident } from "../../types";
import { incidentRef } from "../../utils/majorIncident";

// An alert's escalation: the incident it was escalated to, or (edit level
// and up) a button that escalates it. Only the incident's team sees more
// than its ID.

const props = defineProps<{ alert: Incident }>();
const emit = defineEmits<{ (e: "escalated"): void }>();

const authStore = useAuthStore();
const showForm = ref(false);

function saved() {
	showForm.value = false;
	emit("escalated");
}
</script>

<template>
	<RouterLink
		v-if="props.alert.major_incident_id"
		:to="{
			name: 'incident',
			params: { id: props.alert.major_incident_id },
		}"
		class="status-badge badge-sm info"
		title="Escalated to an incident"
	>
		{{ incidentRef(props.alert.major_incident_id) }}
	</RouterLink>
	<button
		v-else-if="authStore.canEdit"
		class="btn btn-sm btn-outline"
		title="Open an incident for this alert, or add it to an open one"
		@click="showForm = true"
	>
		Escalate
	</button>
	<IncidentFormModal
		v-if="showForm"
		:alert="props.alert"
		@close="showForm = false"
		@saved="saved"
	/>
</template>
