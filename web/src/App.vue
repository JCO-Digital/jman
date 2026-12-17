<script setup lang="ts">
import { watch, onUnmounted } from "vue";
import { RouterView, useRoute } from "vue-router";
import { useDataStore } from "./stores/data";
import { useAuthStore } from "./stores/auth";
import { useSettingsStore } from "./stores/settings";
import { useIncidentStore } from "./stores/incidents";
import { useMajorIncidentStore } from "./stores/majorIncidents";
import { useDesktopNotifyStore } from "./stores/desktopNotify";
import { useVulnStore } from "./stores/vulns";
import { useUserStore } from "./stores/user";
import { useUpdateJobsStore } from "./stores/updateJobs";
import { useNotificationStore } from "./stores/notifications";
import { createPoller } from "./utils/poller";
import AppSidebar from "./components/AppSidebar.vue";
import AppTopbar from "./components/AppTopbar.vue";
import { useSidebar } from "./composables/useSidebar";
import ToastContainer from "./components/ToastContainer.vue";
import TaskCenter from "./components/TaskCenter.vue";
import ConfirmModal from "./components/ConfirmModal.vue";
import CommandPalette from "./components/CommandPalette.vue";
import TaskModalHost from "./components/TaskModalHost.vue";

const dataStore = useDataStore();
const authStore = useAuthStore();
const settingsStore = useSettingsStore();
const userStore = useUserStore();
const updateJobsStore = useUpdateJobsStore();
const notificationStore = useNotificationStore();

authStore.initialize();

const incidentStore = useIncidentStore();
const majorIncidentStore = useMajorIncidentStore();
const desktopNotify = useDesktopNotifyStore();
const vulnStore = useVulnStore();

// The badges (active incidents, overdue vulnerabilities) and the data
// lists only matter to a visible tab, so they pause while it's hidden and
// catch up when it's shown. Desktop notifications are for hidden tabs, so
// their incident poll keeps going.
const badgePoller = createPoller(
	() => {
		incidentStore.fetchActiveCount();
		majorIncidentStore.fetchActiveCount();
		vulnStore.fetchSummary();
	},
	() => settingsStore.monitorRefreshInterval * 1000,
	{ pauseWhenHidden: true },
);
const notifyPoller = createPoller(
	() => desktopNotify.pollIncidents(),
	() => settingsStore.monitorRefreshInterval * 1000,
);
const dataPoller = createPoller(
	() => dataStore.refreshData(),
	() => settingsStore.dataRefreshInterval * 1000,
	{ pauseWhenHidden: true },
);

const startIntervals = () => {
	stopIntervals();
	if (!authStore.isAuthenticated) return;

	// Initial active incidents and overdue vulnerabilities fetch
	incidentStore.fetchActiveCount();
	majorIncidentStore.fetchActiveCount();
	vulnStore.fetchSummary();

	badgePoller.start();
	notifyPoller.start();
	dataPoller.start();
};

const stopIntervals = () => {
	badgePoller.stop();
	notifyPoller.stop();
	dataPoller.stop();
};

// Load data whenever the user becomes authenticated and handle intervals.
// The else branch also fires on auto-logout (401 responses), so all cleanup
// lives here rather than being duplicated in handleLogout.
watch(
	() => authStore.isAuthenticated,
	(authenticated) => {
		settingsStore.initialize();
		if (authenticated) {
			dataStore.initData();
			notificationStore.initialize();
			desktopNotify.initialize();
			updateJobsStore.initialize();
			startIntervals();
		} else {
			stopIntervals();
			dataStore.clearCache();
			userStore.clearCache();
			updateJobsStore.reset();
			notificationStore.reset();
			desktopNotify.reset();
		}
	},
	{ immediate: true },
);

// Restart intervals if interval settings change
watch(
	[
		() => settingsStore.monitorRefreshInterval,
		() => settingsStore.dataRefreshInterval,
	],
	() => {
		if (authStore.isAuthenticated) {
			startIntervals();
		}
	},
);

onUnmounted(() => {
	stopIntervals();
});

const route = useRoute();
const { collapsed } = useSidebar();

const handleLogout = () => {
	authStore.logout(); // watcher handles interval/cache cleanup
};
</script>

<template>
	<div
		class="app-shell"
		:class="{
			'has-nav': authStore.isAuthenticated,
			'is-collapsed': collapsed,
		}"
	>
		<AppSidebar v-if="authStore.isAuthenticated" />
		<div class="app-main">
			<AppTopbar
				v-if="authStore.isAuthenticated"
				@logout="handleLogout"
			/>
			<main
				class="main-content"
				:data-width="route.meta.width ?? 'default'"
			>
				<RouterView />
			</main>
		</div>
	</div>
	<ToastContainer />
	<TaskCenter v-if="authStore.isAuthenticated" />
	<TaskModalHost v-if="authStore.isAuthenticated" />
	<ConfirmModal />
	<CommandPalette v-if="authStore.isAuthenticated" />
</template>
