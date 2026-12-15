<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { Site, SiteEnvironment } from "../types";
import { useDataStore } from "../stores/data";
import { useToastStore } from "../stores/toast";
import SearchableSelect from "./SearchableSelect.vue";
import AppIcon from "./AppIcon.vue";
import {
	isLinkableEnvironmentType,
	linkTargets,
	suggestLinkedSites,
	suggestProductionSites,
} from "../utils/siteLinks";

/**
 * Edits a site's environment, its tier (production) and its links: the
 * staging, development and archived sites linked to a production site, or
 * the production site a copy is linked to. Nothing changes until Save.
 */
const props = defineProps<{
	modelValue: boolean;
	site: Site;
}>();

const emit = defineEmits<{
	(e: "update:modelValue", value: boolean): void;
}>();

const dataStore = useDataStore();
const toast = useToastStore();

const environmentDraft = ref<SiteEnvironment | "">("");
const tierDraft = ref<number | "">("");
/** The production site the site is linked to. */
const parentDraft = ref<string | null>(null);
/** The sites linked to the site, when it's production. */
const childrenDraft = ref<string[]>([]);
const pickerValue = ref<string | number | null>(null);
const saving = ref(false);

const savedChildren = computed(() =>
	dataStore.sites
		.filter((s) => s.production_site_id === props.site.id)
		.map((s) => s.id),
);

watch(
	() => props.modelValue,
	(open) => {
		if (!open) return;
		environmentDraft.value = props.site.environment ?? "";
		tierDraft.value = props.site.tier ?? "";
		parentDraft.value = props.site.production_site_id ?? null;
		childrenDraft.value = [...savedChildren.value];
		pickerValue.value = null;
	},
	{ immediate: true },
);

const close = () => emit("update:modelValue", false);

// Picking a site adds it to the links to save.
watch(pickerValue, (id) => {
	if (id) add(String(id));
});

const isProduction = computed(() => environmentDraft.value === "production");
const isLinkable = computed(() =>
	isLinkableEnvironmentType(environmentDraft.value),
);

const tierOptions = computed(() => {
	const tiers = [...dataStore.siteTiers];
	const current = props.site.tier;
	if (current && !tiers.some((t) => t.id === current)) {
		tiers.push({ id: current, name: dataStore.tierName(current) });
	}
	return tiers;
});

const siteById = (id: string) => dataStore.getSiteById(id);

const children = computed(() =>
	childrenDraft.value
		.map(siteById)
		.filter((s): s is Site => !!s)
		.sort((a, b) => a.domain.localeCompare(b.domain)),
);
const parent = computed(() =>
	parentDraft.value ? siteById(parentDraft.value) : undefined,
);

const productionTargets = computed(() =>
	linkTargets(dataStore.sites).filter((s) => s.id !== props.site.id),
);

const suggestions = computed<Site[]>(() => {
	if (isProduction.value) {
		return suggestLinkedSites(props.site, dataStore.sites).filter(
			(s) => !childrenDraft.value.includes(s.id),
		);
	}
	if (isLinkable.value && !parentDraft.value) {
		return suggestProductionSites(props.site, productionTargets.value);
	}
	return [];
});

const pickerOptions = computed(() => {
	const sites = isProduction.value
		? dataStore.sites.filter(
				(s) =>
					s.id !== props.site.id &&
					isLinkableEnvironmentType(s.environment) &&
					!s.production_site_id &&
					!childrenDraft.value.includes(s.id),
			)
		: productionTargets.value;
	return sites
		.map((s) => ({
			value: s.id,
			label: isProduction.value
				? `${s.domain} (${s.environment})`
				: s.domain,
		}))
		.sort((a, b) => a.label.localeCompare(b.label));
});

function add(id: string) {
	if (isProduction.value) {
		if (!childrenDraft.value.includes(id)) childrenDraft.value.push(id);
	} else {
		parentDraft.value = id;
	}
	pickerValue.value = null;
}

function remove(id: string) {
	if (isProduction.value) {
		childrenDraft.value = childrenDraft.value.filter((c) => c !== id);
	} else {
		parentDraft.value = null;
	}
}

// The links the saved environment allows: changing the environment drops
// the ones it no longer does.
const finalChildren = computed(() =>
	isProduction.value ? childrenDraft.value : [],
);
const finalParent = computed(() =>
	isLinkable.value ? parentDraft.value : null,
);

/** Links the environment change drops, to warn about before saving. */
const droppedLinks = computed(() => {
	const dropped: string[] = [];
	if (!isProduction.value) {
		for (const id of childrenDraft.value) {
			const s = siteById(id);
			if (s) dropped.push(s.domain);
		}
	}
	if (!isLinkable.value && parent.value) dropped.push(parent.value.domain);
	return dropped;
});

async function save() {
	const site = props.site;
	saving.value = true;
	try {
		// Unlink first: a site other sites are linked to can't be linked
		// itself, and the links of a changed environment no longer fit.
		for (const id of savedChildren.value) {
			if (!finalChildren.value.includes(id)) {
				await dataStore.setProductionSite(id, null);
			}
		}
		const savedParent = site.production_site_id ?? null;
		if (savedParent && savedParent !== finalParent.value) {
			await dataStore.setProductionSite(site.id, null);
		}

		if ((site.environment ?? "") !== environmentDraft.value) {
			await dataStore.setSiteEnvironment(site.id, environmentDraft.value);
		}
		// A site made production again gets its stored tier back, so
		// compare with the site as it is now.
		if (isProduction.value && (site.tier ?? "") !== tierDraft.value) {
			await dataStore.setSiteTier(site.id, tierDraft.value || null);
		}

		for (const id of finalChildren.value) {
			if (!savedChildren.value.includes(id)) {
				await dataStore.setProductionSite(id, site.id);
			}
		}
		if (finalParent.value && finalParent.value !== savedParent) {
			await dataStore.setProductionSite(site.id, finalParent.value);
		}
		toast.addToast("Environment saved.", "success");
		close();
	} catch (e) {
		toast.addToast(
			"Failed to save environment: " +
				(e instanceof Error ? e.message : String(e)),
			"error",
		);
	} finally {
		saving.value = false;
	}
}
</script>

<template>
	<div v-if="modelValue" class="modal-overlay" @click.self="close">
		<div class="modal-content card">
			<div class="modal-header">
				<h2>Environment of {{ site.domain }}</h2>
				<button class="modal-close" aria-label="Close" @click="close">
					<AppIcon name="x" size="20" />
				</button>
			</div>
			<form class="form-layout" @submit.prevent="save">
				<div class="form-row">
					<div class="form-group">
						<label for="env-environment">Environment</label>
						<select id="env-environment" v-model="environmentDraft">
							<option value="">Unclassified</option>
							<option value="production">Production</option>
							<option value="staging">Staging</option>
							<option value="development">Development</option>
							<option value="archived">Archived</option>
						</select>
					</div>
					<div v-if="isProduction" class="form-group">
						<label for="env-tier">Tier</label>
						<select id="env-tier" v-model="tierDraft">
							<option value="">No tier</option>
							<option
								v-for="tier in tierOptions"
								:key="tier.id"
								:value="tier.id"
							>
								{{ tier.name }}
							</option>
						</select>
					</div>
				</div>

				<div v-if="isProduction || isLinkable" class="form-group">
					<label>
						{{
							isProduction
								? "Linked environments"
								: "Production site"
						}}
					</label>

					<div
						v-if="isProduction ? children.length : parent"
						class="table-container"
					>
						<table class="data-table">
							<tbody>
								<tr
									v-for="s in isProduction
										? children
										: [parent!]"
									:key="s.id"
								>
									<td class="font-medium">
										{{ s.domain }}
										<span
											class="status-badge badge-sm ml-4"
											:class="s.environment"
											>{{ s.environment }}</span
										>
									</td>
									<td class="text-right">
										<button
											type="button"
											class="btn btn-text danger"
											@click="remove(s.id)"
										>
											Unlink
										</button>
									</td>
								</tr>
							</tbody>
						</table>
					</div>

					<template v-if="isProduction || !parent">
						<div
							v-for="s in suggestions"
							:key="s.id"
							class="flex-row gap-3"
						>
							<span class="text-muted">
								Suggested:
								<span
									v-if="isProduction"
									class="status-badge badge-sm"
									:class="s.environment"
									>{{ s.environment }}</span
								>
								<strong>{{ s.domain }}</strong>
							</span>
							<button
								type="button"
								class="btn btn-outline btn-sm"
								@click="add(s.id)"
							>
								Link
							</button>
						</div>
						<SearchableSelect
							v-model="pickerValue"
							:options="pickerOptions"
							:placeholder="
								isProduction
									? 'Link a staging, dev or archived site…'
									: 'Link to a production site…'
							"
						/>
					</template>
				</div>
				<p v-else class="help-text mb-4">
					Only production sites and their staging, development and
					archived copies can be linked.
				</p>

				<p v-if="droppedLinks.length" class="text-warning">
					Saving unlinks {{ droppedLinks.join(", ") }}.
				</p>

				<div class="form-actions">
					<button
						type="button"
						class="btn btn-outline"
						@click="close"
					>
						Cancel
					</button>
					<button
						type="submit"
						class="btn btn-primary"
						:disabled="saving"
					>
						Save
					</button>
				</div>
			</form>
		</div>
	</div>
</template>
