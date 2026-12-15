<script setup lang="ts">
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import type { Plugin, Site } from "../types";
import { useDataStore } from "../stores/data";
import { compareVersions } from "../utils/vulnList";
import { environmentGroup, isLinkableEnvironment } from "../utils/siteLinks";

// A site's environments: its production site and the staging, development
// and archived sites linked to it, with their WordPress, PHP and plugin
// versions side by side; the site being viewed is highlighted. Links are
// edited in SiteEnvironmentModal.
const props = defineProps<{ site: Site }>();

const dataStore = useDataStore();

function formatDate(d: string): string {
	return new Date(d).toLocaleString("de-DE", {
		dateStyle: "short",
		timeStyle: "short",
	});
}

/** The group's sites, production first. */
const group = computed<Site[]>(() =>
	environmentGroup(props.site, dataStore.sites),
);

/** A link the environments no longer fit, e.g. a staging site made production. */
function linkMismatch(s: Site, i: number): string {
	if (i === 0) {
		return s.environment === "production" ? "" : "No longer production";
	}
	return isLinkableEnvironment(s)
		? ""
		: "Now " + (s.environment ?? "unclassified");
}

// --- Version comparison ---

const onlyDifferences = ref(true);

interface DiffCell {
	/** The site of the cell's column. */
	siteId: string;
	text: string;
	/** Compared with production: newer, older, missing or the same. */
	cls: string;
	title?: string;
}

interface DiffRow {
	key: string;
	label: string;
	isPlugin: boolean;
	cells: DiffCell[];
	differs: boolean;
}

function compareCell(
	value: string | undefined,
	base: string | undefined,
): string {
	if (!value) return "text-muted";
	if (!base || value === base) return "";
	return compareVersions(value, base) > 0 ? "text-success" : "text-warning";
}

function versionRow(
	key: string,
	label: string,
	siteIds: string[],
	values: (string | undefined)[],
	isPlugin = false,
	titles: (string | undefined)[] = [],
): DiffRow {
	const base = values[0];
	const cells = values.map((v, i) => ({
		siteId: siteIds[i] ?? "",
		text: v || "—",
		cls: i === 0 ? (v ? "" : "text-muted") : compareCell(v, base),
		title:
			titles[i] ??
			(i > 0 && v && base && v !== base
				? compareVersions(v, base) > 0
					? "Newer than production"
					: "Older than production"
				: undefined),
	}));
	const present = values.filter(Boolean);
	// Unknown everywhere is no difference.
	const differs =
		present.length > 0 &&
		(present.length !== values.length || new Set(present).size > 1);
	return { key, label, isPlugin, cells, differs };
}

const diffRows = computed<DiffRow[]>(() => {
	const sites = group.value;
	if (sites.length < 2) return [];
	const ids = sites.map((s) => s.id);

	const rows: DiffRow[] = [
		versionRow(
			"core",
			"WordPress",
			ids,
			sites.map((s) => s.wp_core?.version),
		),
		versionRow(
			"php",
			"PHP",
			ids,
			sites.map((s) => s.php_version || undefined),
		),
	];

	const pluginMaps = sites.map(
		(s) =>
			new Map<string, Plugin>(
				dataStore.getPluginsBySiteId(s.id).map((p) => [p.name, p]),
			),
	);
	const names = [...new Set(pluginMaps.flatMap((m) => [...m.keys()]))].sort();
	for (const name of names) {
		const plugins = pluginMaps.map((m) => m.get(name));
		const row = versionRow(
			"plugin:" + name,
			name,
			ids,
			plugins.map((p) => p?.version),
			true,
			plugins.map((p) => (p ? `Status: ${p.status}` : "Not installed")),
		);
		// An inactive copy is worth seeing even at the same version.
		row.cells.forEach((cell, i) => {
			const p = plugins[i];
			if (p && p.status !== "active" && p.status !== "must-use") {
				cell.text += ` (${p.status})`;
			}
		});
		if (new Set(plugins.map((p) => p?.status ?? "")).size > 1) {
			row.differs = true;
		}
		rows.push(row);
	}
	return rows;
});

const visibleDiffRows = computed(() =>
	onlyDifferences.value
		? diffRows.value.filter((r) => r.differs)
		: diffRows.value,
);
const differenceCount = computed(
	() => diffRows.value.filter((r) => r.differs).length,
);
</script>

<template>
	<section class="card mt-4">
		<div class="card-header">
			<h2>Environments</h2>
		</div>
		<div class="table-container">
			<table class="data-table">
				<thead>
					<tr>
						<th>Environment</th>
						<th>Domain</th>
						<th>Server</th>
						<th>WordPress</th>
						<th>PHP</th>
						<th>Last update</th>
					</tr>
				</thead>
				<tbody>
					<tr
						v-for="(s, i) in group"
						:key="s.id"
						:class="{ 'is-current': s.id === site.id }"
					>
						<td>
							<span
								class="status-badge badge-sm"
								:class="s.environment"
								>{{ s.environment ?? "unclassified" }}</span
							>
							<span
								v-if="linkMismatch(s, i)"
								class="text-warning ml-4"
								:title="
									'The link no longer fits: ' +
									linkMismatch(s, i)
								"
								>⚠ {{ linkMismatch(s, i) }}</span
							>
						</td>
						<td class="font-medium">
							<span v-if="s.id === site.id">{{ s.domain }}</span>
							<RouterLink
								v-else
								:to="{
									name: 'site-detail',
									params: { id: s.id, tab: 'environments' },
								}"
								>{{ s.domain }}</RouterLink
							>
						</td>
						<td class="text-muted">{{ s.server_name || "—" }}</td>
						<td>{{ s.wp_core?.version || "—" }}</td>
						<td>{{ s.php_version || "—" }}</td>
						<td class="text-muted">
							{{
								s.last_update
									? formatDate(s.last_update.updated_at)
									: "—"
							}}
						</td>
					</tr>
				</tbody>
			</table>
		</div>
	</section>

	<section v-if="diffRows.length" class="card mt-4">
		<div class="card-header">
			<h2>
				Version differences
				<span class="text-muted">({{ differenceCount }})</span>
			</h2>
			<label class="checkbox-label">
				<input v-model="onlyDifferences" type="checkbox" />
				Only differences
			</label>
		</div>
		<div v-if="visibleDiffRows.length" class="table-container">
			<table class="data-table">
				<thead>
					<tr>
						<th></th>
						<th
							v-for="s in group"
							:key="s.id"
							:class="{ 'is-current': s.id === site.id }"
						>
							<span
								class="status-badge badge-sm"
								:class="s.environment"
								>{{ s.environment }}</span
							>
							<div class="sub-text">{{ s.domain }}</div>
						</th>
					</tr>
				</thead>
				<tbody>
					<tr v-for="row in visibleDiffRows" :key="row.key">
						<td class="font-medium">
							<RouterLink
								v-if="row.isPlugin"
								:to="{
									name: 'plugin-detail',
									params: { name: row.label },
								}"
								>{{ row.label }}</RouterLink
							>
							<template v-else>{{ row.label }}</template>
						</td>
						<td
							v-for="cell in row.cells"
							:key="cell.siteId"
							:class="[
								cell.cls,
								{ 'is-current': cell.siteId === site.id },
							]"
							:title="cell.title"
						>
							{{ cell.text }}
						</td>
					</tr>
				</tbody>
			</table>
		</div>
		<div v-else class="empty-state">
			WordPress, PHP and plugin versions match across the environments.
		</div>
	</section>
</template>
