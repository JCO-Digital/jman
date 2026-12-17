<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useMajorIncidentStore } from "../../stores/majorIncidents";
import { useUserStore } from "../../stores/user";
import { usePageTitle } from "../../composables/usePageTitle";
import type { MajorIncidentDetail, MajorIncidentReport } from "../../types";
import {
	formatDateTime,
	formatDurationMs,
	incidentRef,
	openDurationMs,
} from "../../utils/majorIncident";

// The incident report as a page made to print: the browser saves it as
// PDF. The header comes from the incident; the sections are the report's.

const props = defineProps<{ id: string }>();

const store = useMajorIncidentStore();
const userStore = useUserStore();
const inc = ref<MajorIncidentDetail | null>(null);
const error = ref<string | null>(null);

watch(
	() => props.id,
	async (id) => {
		error.value = null;
		try {
			inc.value = await store.fetchIncident(Number(id));
		} catch (e) {
			error.value = e instanceof Error ? e.message : String(e);
		}
	},
	{ immediate: true },
);
userStore.ensureUsers();

usePageTitle(() =>
	inc.value ? `${incidentRef(inc.value)} report` : undefined,
);

const sections: { key: keyof MajorIncidentReport; label: string }[] = [
	{ key: "summary", label: "Summary" },
	{ key: "impact", label: "Impact" },
	{ key: "timeline", label: "Timeline" },
	{ key: "root_cause", label: "Root cause" },
	{ key: "resolution", label: "Resolution" },
	{ key: "follow_ups", label: "Follow-ups" },
];

const team = computed(() =>
	(inc.value?.members ?? [])
		.filter((m) => m.username !== inc.value?.lead)
		.map((m) =>
			m.username ? userStore.resolveDisplayName(m.username) : m.name,
		)
		.join(", "),
);
function printReport() {
	window.print();
}

const duration = computed(() =>
	inc.value ? formatDurationMs(openDurationMs(inc.value.periods)) : "",
);
</script>

<template>
	<div class="view-container report-page">
		<div class="report-toolbar no-print">
			<RouterLink
				v-if="inc"
				:to="{ name: 'incident', params: { id: inc.id } }"
				class="back-btn"
			>
				&larr; {{ incidentRef(inc) }}
			</RouterLink>
			<button v-if="inc" class="btn btn-primary" @click="printReport">
				Print or save as PDF
			</button>
		</div>

		<div v-if="error" class="error-banner">
			<p><strong>Error:</strong> {{ error }}</p>
		</div>

		<article v-if="inc" class="report">
			<header>
				<p class="report-kicker">
					Incident report · {{ incidentRef(inc) }}
				</p>
				<h1>{{ inc.title }}</h1>
				<p v-if="inc.status !== 'closed'" class="report-draft">
					Draft: the incident is still {{ inc.status }}.
				</p>
				<dl class="report-facts">
					<div>
						<dt>Severity</dt>
						<dd class="capitalize">{{ inc.severity }}</dd>
					</div>
					<div>
						<dt>Lead</dt>
						<dd>{{ userStore.resolveDisplayName(inc.lead) }}</dd>
					</div>
					<div v-if="team">
						<dt>Team</dt>
						<dd>{{ team }}</dd>
					</div>
					<div>
						<dt>
							{{
								inc.periods.length > 1 ? "Open periods" : "Open"
							}}
						</dt>
						<dd>
							<div v-for="(p, i) in inc.periods" :key="i">
								{{ formatDateTime(p.opened_at) }} –
								{{
									p.closed_at
										? formatDateTime(p.closed_at)
										: "ongoing"
								}}
							</div>
						</dd>
					</div>
					<div>
						<dt>Time to closure</dt>
						<dd>{{ duration }}</dd>
					</div>
				</dl>
			</header>

			<section v-for="s in sections" :key="s.key">
				<h2>{{ s.label }}</h2>
				<p v-if="inc.report[s.key]" class="prewrap">
					{{ inc.report[s.key] }}
				</p>
				<p v-else class="report-empty">Not written yet.</p>
			</section>
		</article>
	</div>
</template>

<style scoped>
.report-page {
	max-width: 820px;
	margin: 0 auto;
}

.report-toolbar {
	display: flex;
	justify-content: space-between;
	align-items: center;
	margin-bottom: 20px;
}

.report {
	background: var(--bg-card);
	border: 1px solid var(--border-color);
	border-radius: 8px;
	padding: 40px 48px;
	line-height: 1.55;

	& h1 {
		margin: 4px 0 16px;
		font-size: 1.6rem;
	}
	& h2 {
		font-size: 1.05rem;
		margin: 28px 0 6px;
		border-bottom: 1px solid var(--border-color);
		padding-bottom: 4px;
	}
}

.report-kicker {
	margin: 0;
	font-size: 12px;
	letter-spacing: 0.06em;
	text-transform: uppercase;
	color: var(--text-muted);
}

.report-draft {
	color: var(--badge-drop-in-text);
	font-weight: 600;
}

.report-facts {
	display: grid;
	grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
	gap: 12px 24px;
	margin: 0;

	& dt {
		font-size: 12px;
		color: var(--text-muted);
	}
	& dd {
		margin: 2px 0 0;
	}
}

.capitalize {
	text-transform: capitalize;
}

.prewrap {
	white-space: pre-wrap;
	overflow-wrap: anywhere;
}

.report-empty {
	color: var(--text-muted);
	font-style: italic;
}

@media print {
	.report-page {
		max-width: none;
		padding: 0;
	}
	.report {
		border: none;
		padding: 0;
		background: none;
		color: #000;
	}
	.report-kicker,
	.report-facts dt,
	.report-empty {
		color: #444;
	}
	.report h2 {
		break-after: avoid;
	}
}
</style>
