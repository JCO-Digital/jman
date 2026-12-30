<script setup lang="ts">
import { computed, onMounted } from "vue";
import { RouterLink, useRouter } from "vue-router";
import type { SiteMailOverview } from "../types";
import { useMailStore } from "../stores/mail";
import { useListState } from "../composables/useListState";
import { useClientList } from "../composables/useClientList";
import { formatMailDate, mailBadge, mailName } from "../utils/mail";
import ViewHeader from "../components/ViewHeader.vue";
import ListToolbar from "../components/ListToolbar.vue";
import SortableTh from "../components/SortableTh.vue";
import Pagination from "../components/Pagination.vue";
import LoadingSpinner from "../components/LoadingSpinner.vue";

// How the sites send mail and what the mail router has. Read-only: sites
// are moved with "jman mail" (docs/mail-provisioning.md).
const router = useRouter();
const mailStore = useMailStore();
onMounted(() => mailStore.fetchOverview());

const sites = computed(() => mailStore.overview?.sites ?? []);
const domains = computed(() => mailStore.overview?.domains ?? []);
const problems = computed(() => mailStore.overview?.problems ?? []);
const liveIds = computed(() => new Set(sites.value.map((s) => s.site_id)));

// What sends a site's mail, as the summary counts it.
const groups = [
	{ key: "router", label: "Mail router" },
	{ key: "smtp2go", label: "SMTP2GO" },
	{ key: "mailgun", label: "Mailgun" },
	{ key: "other", label: "Other mail plugin" },
	{ key: "wordpress", label: "No mail plugin" },
	{ key: "unread", label: "Not read" },
] as const;

function groupOf(s: SiteMailOverview): string {
	if (!s.sends_with) return "unread";
	return groups.some((g) => g.key === s.sends_with) ? s.sends_with : "other";
}

const summary = computed(() =>
	groups.map((g) => {
		const members = sites.value.filter((s) => groupOf(s) === g.key);
		return {
			...g,
			count: members.length,
			production: members.filter((s) => s.environment === "production")
				.length,
		};
	}),
);

const views = {
	"not-moved": {
		label: "Not moved yet",
		match: (s: SiteMailOverview) => s.sends_with !== "router",
	},
	problem: {
		label: "Has a problem",
		match: (s: SiteMailOverview) => !!s.problems?.length,
	},
	manual: {
		label: "Needs a manual move",
		match: (s: SiteMailOverview) => !!s.blockers?.length,
	},
	"no-environment": {
		label: "No environment",
		match: (s: SiteMailOverview) => !s.environment,
	},
	failed: {
		label: "Couldn't be read",
		match: (s: SiteMailOverview) => !!s.error,
	},
};
type ViewKey = keyof typeof views;

const environments = ["production", "staging", "development", "archived"];

// /mail?q=&sort=&dir=&page=&per=&show=&with=&env=
const list = useListState({
	sortKeys: [
		"domain",
		"environment",
		"sends_with",
		"default_from",
		"read_at",
	],
	defaultSort: "domain",
	descFirst: ["read_at"],
	filters: {
		show: Object.keys(views),
		with: groups.map((g) => g.key),
		env: environments,
	},
});

const rows = useClientList(sites, list, {
	search: (s, q) =>
		[s.domain, s.server_name, s.default_from, ...(s.router?.domains ?? [])]
			.join(" ")
			.toLowerCase()
			.includes(q),
	filter: (s) => {
		const f = list.filters.value;
		return (
			(!f.show || views[f.show as ViewKey].match(s)) &&
			(!f.with || groupOf(s) === f.with) &&
			(!f.env || s.environment === f.env)
		);
	},
	sortValue: (s, key) => (key === "sends_with" ? mailName(s[key]) : s[key]),
});

/** What someone should know before moving the site, or after. */
function notesOf(s: SiteMailOverview): string {
	return [...(s.blockers ?? []), ...(s.notes ?? [])].join("; ");
}

const siteRoute = (id: string) => ({
	name: "site-detail",
	params: { id, tab: "mail" },
});

const setFilter = (name: "show" | "with" | "env", e: Event) =>
	list.setFilter(name, (e.target as HTMLSelectElement).value);
</script>

<template>
	<div class="view-container">
		<ViewHeader title="Mail" />

		<div v-if="mailStore.error" class="error-banner">
			<p>
				<strong>Error loading the mail overview:</strong>
				{{ mailStore.error }}
			</p>
		</div>
		<div v-if="mailStore.overview?.router_error" class="error-banner">
			<p>
				<strong>The mail router's information is missing:</strong>
				{{ mailStore.overview.router_error }}. Problems and domains
				aren't shown.
			</p>
		</div>

		<LoadingSpinner
			v-if="mailStore.isLoading && !mailStore.overview"
			message="Loading the mail overview..."
		/>

		<template v-if="mailStore.overview">
			<div class="mail-summary">
				<button
					v-for="g in summary"
					:key="g.key"
					type="button"
					class="card mail-summary-item"
					:aria-pressed="list.filters.value.with === g.key"
					@click="
						list.setFilter(
							'with',
							list.filters.value.with === g.key ? '' : g.key,
						)
					"
				>
					<span class="mail-summary-count">{{ g.count }}</span>
					<span>{{ g.label }}</span>
					<span class="sub-text">{{ g.production }} production</span>
				</button>
			</div>

			<section v-if="problems.length" class="card mt-4">
				<h2>
					Problems
					<span class="text-muted">({{ problems.length }})</span>
				</h2>
				<ul class="mail-problems">
					<li v-for="p in problems" :key="p.site_id">
						<RouterLink
							v-if="liveIds.has(p.site_id)"
							:to="siteRoute(p.site_id)"
							>{{ p.name }}</RouterLink
						>
						<strong v-else>{{ p.name }}</strong
						>: {{ p.problems.join("; ") }}
					</li>
				</ul>
			</section>
			<p
				v-else-if="!mailStore.overview.router_error"
				class="sub-text mt-4"
			>
				No problems found on the sites that use the mail router.
			</p>

			<ListToolbar
				:list="list"
				class="mt-4"
				placeholder="Search by site, server or sender"
			>
				<select
					:value="list.filters.value.show"
					aria-label="Show"
					@change="setFilter('show', $event)"
				>
					<option value="">All sites</option>
					<option v-for="(v, key) in views" :key="key" :value="key">
						{{ v.label }}
					</option>
				</select>
				<select
					:value="list.filters.value.with"
					aria-label="Sends with"
					@change="setFilter('with', $event)"
				>
					<option value="">Sends with anything</option>
					<option v-for="g in groups" :key="g.key" :value="g.key">
						{{ g.label }}
					</option>
				</select>
				<select
					:value="list.filters.value.env"
					aria-label="Environment"
					@change="setFilter('env', $event)"
				>
					<option value="">All environments</option>
					<option v-for="e in environments" :key="e" :value="e">
						{{ e }}
					</option>
				</select>
			</ListToolbar>

			<main class="table-container">
				<table class="data-table mail-sites">
					<thead>
						<tr>
							<SortableTh :list="list" sort-key="domain">
								Site
							</SortableTh>
							<SortableTh :list="list" sort-key="environment">
								Environment
							</SortableTh>
							<SortableTh :list="list" sort-key="sends_with">
								Sends with
							</SortableTh>
							<SortableTh :list="list" sort-key="default_from">
								Default sender
							</SortableTh>
							<th>2FA</th>
							<th>Notes</th>
							<SortableTh :list="list" sort-key="read_at">
								Read
							</SortableTh>
						</tr>
					</thead>
					<tbody>
						<tr v-if="rows.pageItems.value.length === 0">
							<td colspan="7" class="empty-state">
								No sites found.
							</td>
						</tr>
						<tr
							v-for="s in rows.pageItems.value"
							:key="s.site_id"
							class="clickable-row"
							@click="router.push(siteRoute(s.site_id))"
						>
							<td class="truncate">
								<RouterLink
									:to="siteRoute(s.site_id)"
									class="row-link font-medium"
									@click.stop
									>{{ s.domain }}</RouterLink
								>
							</td>
							<td>
								<span
									v-if="s.environment"
									class="status-badge badge-sm"
									:class="s.environment"
									>{{ s.environment }}</span
								>
								<span v-else class="text-warning">Not set</span>
							</td>
							<td>
								<span
									v-if="s.sends_with"
									class="status-badge badge-sm"
									:class="mailBadge(s.sends_with)"
									>{{ mailName(s.sends_with) }}</span
								>
								<span v-else class="text-muted">Unknown</span>
								<div
									v-if="
										s.sends_with === 'router' && s.provider
									"
									class="sub-text"
								>
									via {{ mailName(s.provider) }}
								</div>
							</td>
							<td
								class="mail-sender truncate"
								:title="s.default_from"
							>
								{{ s.default_from || "—" }}
							</td>
							<td>
								{{
									s.two_factor_plugins
										?.map(mailName)
										.join(", ") || "—"
								}}
							</td>
							<td class="mail-notes">
								<div
									v-if="s.problems?.length"
									class="text-error"
								>
									{{ s.problems.join("; ") }}
								</div>
								{{ notesOf(s) }}
							</td>
							<td class="text-muted">
								{{ formatMailDate(s.read_at) }}
								<div
									v-if="s.error"
									class="text-error"
									:title="s.error"
								>
									Last read failed
								</div>
							</td>
						</tr>
					</tbody>
				</table>
				<Pagination
					:list="list"
					:page="rows.page.value"
					:total="rows.total.value"
				/>
			</main>

			<section v-if="!mailStore.overview.router_error" class="card mt-4">
				<h2>Domains in the mail router</h2>
				<div class="table-container">
					<table class="data-table">
						<thead>
							<tr>
								<th>Domain</th>
								<th>Provider</th>
								<th>Status</th>
								<th class="text-right">Sites</th>
							</tr>
						</thead>
						<tbody>
							<tr v-if="domains.length === 0">
								<td colspan="4" class="empty-state">
									No domains.
								</td>
							</tr>
							<tr v-for="d in domains" :key="d.domain">
								<td class="font-medium">{{ d.domain }}</td>
								<td>{{ mailName(d.provider) }}</td>
								<td>
									<span
										class="status-badge badge-sm"
										:class="
											d.active && d.verified
												? 'active'
												: 'warning'
										"
										>{{
											!d.active
												? "Turned off"
												: d.verified
													? "Verified"
													: "Not verified"
										}}</span
									>
								</td>
								<td class="text-right">
									{{ d.shared ? "All" : d.sites }}
								</td>
							</tr>
						</tbody>
					</table>
				</div>
			</section>
		</template>
	</div>
</template>

<style scoped>
.mail-summary {
	display: grid;
	grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
	gap: var(--space-4);
}

.mail-summary-item {
	display: flex;
	flex-direction: column;
	align-items: flex-start;
	margin-top: 0;
	font: inherit;
	color: inherit;
	text-align: left;
	cursor: pointer;

	&:hover,
	&[aria-pressed="true"] {
		border-color: var(--primary);
	}
}

.mail-summary-count {
	font-size: 1.5rem;
	font-weight: 700;
	line-height: 1.2;
}

.mail-problems {
	margin: var(--space-3) 0 0;
	padding-left: var(--space-5);
}

.mail-sites {
	font-size: 14px;
}

.mail-sender {
	max-width: 260px;
}

.mail-notes {
	min-width: 200px;
	white-space: normal;
}
</style>
