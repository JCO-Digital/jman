<script setup lang="ts">
import { computed, watch } from "vue";
import { useRouter } from "vue-router";
import { useAuthStore } from "../stores/auth";
import ViewHeader from "../components/ViewHeader.vue";
import RouteTabs, { type RouteTab } from "../components/RouteTabs.vue";
import IgnoreManager from "../components/settings/IgnoreManager.vue";
import BackportManager from "../components/settings/BackportManager.vue";
import UserManagement from "../components/settings/UserManagement.vue";
import AgentTokenManagement from "../components/settings/AgentTokenManagement.vue";
import SiteManagement from "../components/settings/SiteManagement.vue";
import OnCallSettings from "../components/settings/OnCallSettings.vue";
import PagingSimulation from "../components/settings/PagingSimulation.vue";

// /settings/<tab>: jman-wide settings, for editors and admins. Everyone's
// own settings are under /account, where /settings without a tab goes
// (the router's legacySettings), as it used to open My Account.
const props = defineProps<{
	tab?: string;
}>();

const router = useRouter();
const authStore = useAuthStore();

const ALL_TABS: { key: string; label: string; level: "edit" | "admin" }[] = [
	{ key: "ignored", label: "Ignore List", level: "edit" },
	{ key: "backports", label: "Backports", level: "edit" },
	{ key: "sites", label: "Sites", level: "edit" },
	{ key: "oncall", label: "On Call", level: "edit" },
	{ key: "users", label: "Users", level: "admin" },
	{ key: "agent-tokens", label: "Agent Tokens", level: "admin" },
	{ key: "paging", label: "Simulate Paging", level: "admin" },
];

const tabs = computed<RouteTab[]>(() =>
	ALL_TABS.filter((t) =>
		t.level === "edit" ? authStore.canEdit : authStore.canAdmin,
	).map((t) => ({
		key: t.key,
		label: t.label,
		to: { name: "settings", params: { tab: t.key } },
	})),
);

const activeTab = computed(() =>
	tabs.value.some((x) => x.key === props.tab) ? props.tab : undefined,
);

// A tab this session can't see (an old link, a lower level) opens the
// first one instead; with none, Account, where On Call has the schedule.
watch(
	[() => props.tab, tabs],
	() => {
		if (activeTab.value) return;
		const first = tabs.value[0];
		if (first) {
			router.replace(first.to);
		} else {
			router.replace({
				name: "account",
				params: { tab: props.tab === "oncall" ? "oncall" : "" },
			});
		}
	},
	{ immediate: true },
);
</script>

<template>
	<div class="view-container">
		<ViewHeader title="Settings">
			<template #tabs>
				<RouteTabs
					:tabs="tabs"
					:active="activeTab ?? ''"
					label="Settings"
				/>
			</template>
		</ViewHeader>

		<main class="content">
			<div class="settings-content">
				<IgnoreManager v-if="activeTab === 'ignored'" />
				<BackportManager v-else-if="activeTab === 'backports'" />
				<SiteManagement v-else-if="activeTab === 'sites'" />
				<OnCallSettings v-else-if="activeTab === 'oncall'" />
				<UserManagement v-else-if="activeTab === 'users'" />
				<AgentTokenManagement
					v-else-if="activeTab === 'agent-tokens'"
				/>
				<PagingSimulation v-else-if="activeTab === 'paging'" />
			</div>
		</main>
	</div>
</template>
