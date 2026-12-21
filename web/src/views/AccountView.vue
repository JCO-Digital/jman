<script setup lang="ts">
import { computed, watch } from "vue";
import { useRouter } from "vue-router";
import ViewHeader from "../components/ViewHeader.vue";
import RouteTabs, { type RouteTab } from "../components/RouteTabs.vue";
import AccountSettings from "../components/settings/AccountSettings.vue";
import GeneralSettings from "../components/settings/GeneralSettings.vue";
import CliTokenManagement from "../components/settings/CliTokenManagement.vue";
import MyOnCall from "../components/settings/MyOnCall.vue";

// /account[/<tab>]: everyone's own settings, from the user menu. The
// Account tab is the default and left out. jman-wide settings are under
// /settings.
const props = defineProps<{
	tab?: string;
}>();

const router = useRouter();

const ALL_TABS: { key: string; label: string }[] = [
	{ key: "account", label: "Account" },
	{ key: "preferences", label: "Preferences" },
	{ key: "cli-tokens", label: "CLI Tokens" },
	{ key: "oncall", label: "On Call" },
];

const tabs = computed<RouteTab[]>(() =>
	ALL_TABS.map((t) => ({
		key: t.key,
		label: t.label,
		to: {
			name: "account",
			params: { tab: t.key === "account" ? "" : t.key },
		},
	})),
);

const activeTab = computed(() => {
	const t = props.tab || "account";
	return ALL_TABS.some((x) => x.key === t) ? t : "account";
});

// An unknown tab (an old link) opens the default one instead.
watch(
	() => props.tab && activeTab.value !== props.tab,
	(unknown) => {
		if (unknown) router.replace({ name: "account" });
	},
	{ immediate: true },
);
</script>

<template>
	<div class="view-container">
		<ViewHeader title="Account">
			<template #tabs>
				<RouteTabs :tabs="tabs" :active="activeTab" label="Account" />
			</template>
		</ViewHeader>

		<main class="content">
			<div class="settings-content">
				<GeneralSettings v-if="activeTab === 'preferences'" />
				<CliTokenManagement v-else-if="activeTab === 'cli-tokens'" />
				<MyOnCall v-else-if="activeTab === 'oncall'" />
				<AccountSettings v-else />
			</div>
		</main>
	</div>
</template>
