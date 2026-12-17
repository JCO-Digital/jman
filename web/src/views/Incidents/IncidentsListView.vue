<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import ViewHeader from "../../components/ViewHeader.vue";
import IncidentFormModal from "../../components/IncidentFormModal.vue";
import {
	useMajorIncidentStore,
	type MajorIncidentFilter,
} from "../../stores/majorIncidents";
import { useAuthStore } from "../../stores/auth";
import { useUserStore } from "../../stores/user";
import { useNow } from "../../composables/useNow";
import {
	formatDateTime,
	formatDurationMs,
	incidentRef,
	openDurationMs,
} from "../../utils/majorIncident";

// The incidents the user's on the team of (all of them for admins).
// /incidents?filter=closed|all; open and monitoring ones by default.

const store = useMajorIncidentStore();
const authStore = useAuthStore();
const userStore = useUserStore();
const route = useRoute();
const router = useRouter();
const now = useNow(ref(true), 60_000);

const showForm = ref(false);

const filter = computed<MajorIncidentFilter>(() => {
	const f = route.query.filter;
	return f === "closed" || f === "all" ? f : "active";
});

function setFilter(e: Event) {
	const value = (e.target as HTMLSelectElement).value;
	router.replace({
		query: {
			...route.query,
			filter: value === "active" ? undefined : value,
		},
	});
}

watch(filter, (f) => store.fetchIncidents(f), { immediate: true });
userStore.ensureUsers();

const rows = computed(() =>
	store.incidents.map((inc) => ({
		inc,
		openedAt: inc.periods[0]?.opened_at,
		duration: formatDurationMs(openDurationMs(inc.periods, now.value)),
	})),
);
</script>

<template>
	<div class="view-container">
		<ViewHeader title="Incidents">
			<template #actions>
				<div class="incident-actions">
					<select
						:value="filter"
						aria-label="Status"
						@change="setFilter"
					>
						<option value="active">Open and monitoring</option>
						<option value="closed">Closed</option>
						<option value="all">All</option>
					</select>
					<button
						v-if="authStore.canEdit"
						class="btn btn-primary"
						@click="showForm = true"
					>
						Start an incident
					</button>
				</div>
			</template>
		</ViewHeader>

		<div v-if="store.error" class="error-banner">
			<p><strong>Error:</strong> {{ store.error }}</p>
		</div>

		<main class="table-container">
			<table class="data-table">
				<thead>
					<tr>
						<th>ID</th>
						<th>Title</th>
						<th>Severity</th>
						<th>Status</th>
						<th>Lead</th>
						<th>Opened</th>
						<th>Open for</th>
					</tr>
				</thead>
				<tbody>
					<tr v-if="store.isLoading && rows.length === 0">
						<td colspan="7" class="loading-state">
							Loading incidents…
						</td>
					</tr>
					<tr v-else-if="rows.length === 0">
						<td colspan="7" class="empty-state">
							No incidents.
							<span class="sub-text">
								You see the incidents whose team you're on.
							</span>
						</td>
					</tr>
					<tr
						v-for="{ inc, openedAt, duration } in rows"
						:key="inc.id"
						class="clickable-row"
						@click="
							router.push({
								name: 'incident',
								params: { id: inc.id },
							})
						"
					>
						<td class="font-medium nowrap">
							<RouterLink
								:to="{
									name: 'incident',
									params: { id: inc.id },
								}"
								@click.stop
							>
								{{ incidentRef(inc) }}
							</RouterLink>
						</td>
						<td class="max-w-320 truncate">{{ inc.title }}</td>
						<td>
							<span
								class="status-badge badge-sm"
								:class="
									inc.severity === 'critical'
										? 'error'
										: 'warning'
								"
							>
								{{ inc.severity }}
							</span>
						</td>
						<td>
							<span
								class="status-badge badge-sm"
								:class="{
									warning: inc.status === 'open',
									info: inc.status === 'monitoring',
								}"
							>
								{{ inc.status }}
							</span>
						</td>
						<td>{{ userStore.resolveDisplayName(inc.lead) }}</td>
						<td class="nowrap">{{ formatDateTime(openedAt) }}</td>
						<td class="nowrap">{{ duration }}</td>
					</tr>
				</tbody>
			</table>
		</main>

		<IncidentFormModal v-if="showForm" @close="showForm = false" />
	</div>
</template>

<style scoped>
.incident-actions {
	display: flex;
	align-items: center;
	gap: 8px;
}

.nowrap {
	white-space: nowrap;
}
</style>
