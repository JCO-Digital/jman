<script setup lang="ts">
import { ref, computed, onMounted } from "vue";
import { useRouter } from "vue-router";
import { useDataStore } from "../stores/data";
import { useIgnoreStore } from "../stores/ignore";
import { useAssetStore } from "../stores/assetStore";
import { useAuthStore } from "../stores/auth";
import { usePluginUpdatesStore } from "../stores/pluginUpdates";
import { useToastStore } from "../stores/toast";
import { usePluginSiteUpdates } from "../composables/usePluginSiteUpdates";
import { availablePluginUpdate, blockedPluginUpdate } from "../utils/format";
import ViewHeader from "../components/ViewHeader.vue";
import LoadingSpinner from "../components/LoadingSpinner.vue";
import PluginInfoCard from "../components/PluginInfoCard.vue";
import PluginVulnerabilityList from "../components/PluginVulnerabilityList.vue";
import PluginRowActions from "../components/PluginRowActions.vue";
import PluginZipUpdateModal from "../components/PluginZipUpdateModal.vue";
import PluginHistoryCard from "../components/PluginHistoryCard.vue";
import AppIcon from "../components/AppIcon.vue";
import NotesWidget from "../components/NotesWidget.vue";
import { usePageTitle } from "../composables/usePageTitle";

const props = defineProps<{
	name: string;
}>();

const router = useRouter();
const dataStore = useDataStore();
const ignoreStore = useIgnoreStore();
const assetStore = useAssetStore();
const authStore = useAuthStore();
const pluginUpdatesStore = usePluginUpdatesStore();
const toast = useToastStore();

onMounted(() => {
	assetStore.fetchAssets();
	ignoreStore.fetchIgnoreEntries();
});

const assetTemplate = computed(() => {
	return assetStore.assets.find(
		(a) => a.identifier === props.name && a.type === "Plugin",
	);
});

const {
	info,
	sitesWithPlugin,
	manageableSites,
	updatableSites,
	vulnerableUpdatable,
	updateSites,
} = usePluginSiteUpdates(() => props.name);

// --- Plugin management ---
const showActions = computed(() => manageableSites.value.length > 0);

const showZipUpdate = ref(false);

// "done/total" while a check across sites runs.
const checkProgress = ref<string | null>(null);

async function checkForUpdates() {
	const siteIds = manageableSites.value.map((s) => s.site_id);
	if (siteIds.length === 0) return;
	checkProgress.value = `0/${siteIds.length}`;
	try {
		const { failed } = await pluginUpdatesStore.checkSites(
			siteIds,
			(done, total) => (checkProgress.value = `${done}/${total}`),
		);
		const available = updatableSites.value.length;
		if (failed.length) {
			toast.addToast(
				`Checked ${props.name} on ${siteIds.length - failed.length} of ${siteIds.length} sites; ${failed.length} failed. ${available} update${available === 1 ? "" : "s"} available.`,
				"error",
			);
		} else {
			toast.addToast(
				available
					? `${props.name}: ${available} site${available === 1 ? "" : "s"} can be updated.`
					: `${props.name} is up to date on all sites.`,
				available ? "info" : "success",
			);
		}
	} finally {
		checkProgress.value = null;
	}
}

const goToSite = (siteId: string) => {
	router.push({ name: "site-detail", params: { id: siteId } });
};

usePageTitle(() => info.value?.name || props.name);

const manageAssetTemplate = () => {
	router.push({
		name: "asset-templates",
		query: !assetTemplate.value
			? {
					create: "true",
					type: "Plugin",
					identifier: props.name,
					name: info.value?.name || props.name,
				}
			: {
					q: props.name,
				},
	});
};
</script>

<template>
	<div class="view-container">
		<ViewHeader
			:title="info?.name || name"
			:back="{ label: 'Plugins', to: { name: 'plugins' } }"
		>
			<template v-if="authStore.canEdit" #actions>
				<button
					class="btn"
					:class="assetTemplate ? 'btn-outline' : 'btn-primary'"
					@click="manageAssetTemplate"
				>
					<AppIcon
						v-if="!assetTemplate"
						name="plus-circle"
						size="18"
					/>
					<AppIcon v-else name="tag" size="18" />
					{{
						assetTemplate
							? "View Asset Template"
							: "Create Asset Template"
					}}
				</button>
			</template>
		</ViewHeader>

		<main v-if="sitesWithPlugin.length > 0 || info" class="content">
			<div class="detail-layout detail-aside-first">
				<aside class="detail-aside">
					<PluginInfoCard
						:info="info"
						:installation-count="sitesWithPlugin.length"
					/>

					<NotesWidget parent-type="Plugin" :parent-id="name" />
				</aside>
				<div class="detail-main">
					<PluginVulnerabilityList
						v-if="
							info?.vulnerabilities &&
							info.vulnerabilities.length > 0
						"
						:vulnerabilities="info.vulnerabilities"
						:slug="name"
					/>

					<section class="card">
						<div class="card-header">
							<h2>Installed on Sites</h2>
							<div v-if="showActions" class="plugin-card-actions">
								<button
									class="btn btn-outline btn-sm"
									:disabled="!!checkProgress"
									@click="checkForUpdates"
								>
									<span
										v-if="checkProgress"
										class="spinner spinner-small"
									></span>
									{{
										checkProgress
											? `Checking ${checkProgress}…`
											: "Check for updates"
									}}
								</button>
								<button
									class="btn btn-outline btn-sm"
									title="Install a plugin ZIP over this plugin on selected sites"
									@click="showZipUpdate = true"
								>
									<AppIcon name="upload" size="14" />
									Update from ZIP
								</button>
								<button
									v-if="vulnerableUpdatable.length"
									class="btn btn-outline btn-sm"
									@click="
										updateSites(vulnerableUpdatable, true)
									"
								>
									Update vulnerable ({{
										vulnerableUpdatable.length
									}})
								</button>
								<button
									v-if="updatableSites.length"
									class="btn btn-primary btn-sm"
									@click="updateSites(updatableSites, false)"
								>
									Update all ({{ updatableSites.length }})
								</button>
							</div>
						</div>
						<div class="table-container">
							<table class="data-table">
								<thead>
									<tr>
										<th>Site Domain</th>
										<th>Version</th>
										<th>Status</th>
										<th>Vuln</th>
										<th
											v-if="showActions"
											class="text-right"
										>
											Actions
										</th>
									</tr>
								</thead>
								<tbody>
									<tr
										v-for="item in sitesWithPlugin"
										:key="item.site_id"
										class="clickable-row"
										@click="goToSite(item.site_id)"
									>
										<td class="font-medium">
											{{ item.site_domain }}
											<span
												v-if="item.locked"
												class="status-badge badge-sm warning"
												title="Update-locked: fix releases only"
											>
												<AppIcon
													name="lock"
													size="11"
												/>
												Locked
											</span>
										</td>
										<td>
											{{ item.version }}
											<span
												v-if="
													availablePluginUpdate(item)
												"
												class="plugin-update-available"
												:title="`Update available: ${availablePluginUpdate(item)}`"
											>
												→
												{{
													availablePluginUpdate(item)
												}}
											</span>
											<span
												v-else-if="
													blockedPluginUpdate(item)
												"
												class="plugin-update-blocked"
												:title="
													blockedPluginUpdate(item)!
														.reason
												"
											>
												→
												{{
													blockedPluginUpdate(item)!
														.version
												}}
												({{
													blockedPluginUpdate(item)!
														.label
												}})
											</span>
											<span
												v-if="
													item.update_no_package &&
													availablePluginUpdate(item)
												"
												class="plugin-update-no-package"
												title="WordPress has no download for this update. For a premium plugin that nearly always means its license isn't active on this site; the update will likely fail."
											>
												<AppIcon
													name="alert"
													size="11"
												/>
												no package
											</span>
										</td>
										<td>
											<span
												:class="[
													'status-badge',
													item.status.toLowerCase(),
												]"
											>
												{{ item.status }}
											</span>
										</td>
										<td>
											<span
												v-if="item.isVulnerable"
												class="status-badge"
												:class="
													item.suppressed
														? 'warning'
														: 'error'
												"
											>
												{{
													item.suppressed
														? "Suppressed"
														: "Yes"
												}}
											</span>
											<span v-else class="text-muted"
												>—</span
											>
										</td>
										<td v-if="showActions">
											<PluginRowActions
												v-if="item.canManage"
												:site-id="item.site_id"
												:site-name="item.site_domain"
												:plugin="item"
											/>
										</td>
									</tr>
								</tbody>
							</table>
						</div>
					</section>

					<PluginHistoryCard :slug="name" />
				</div>
			</div>
		</main>

		<main v-else class="content mt-4">
			<div class="card">
				<LoadingSpinner
					v-if="dataStore.isLoading"
					message="Loading plugin details..."
				/>
				<div v-else class="empty-state">
					<p>Plugin details not found.</p>
					<button
						class="back-btn mt-4"
						@click="router.push({ name: 'plugins' })"
					>
						Go back to plugins
					</button>
				</div>
			</div>
		</main>

		<PluginZipUpdateModal
			:visible="showZipUpdate"
			:slug="name"
			:plugin-name="info?.name || name"
			:sites="manageableSites"
			@close="showZipUpdate = false"
		/>
	</div>
</template>

<style scoped>
.btn {
	gap: 8px;
}
</style>
