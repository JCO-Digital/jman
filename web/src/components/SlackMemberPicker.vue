<script setup lang="ts">
import { computed } from "vue";
import SearchableSelect from "./SearchableSelect.vue";
import AppIcon from "./AppIcon.vue";
import type { SlackUser } from "../types";

// Slack-only team members: people in the Slack workspace who aren't jman
// users. They are invited to the incident's channel and their messages
// come to the timeline, but they can't open the incident in jman.

const props = defineProps<{
	users: SlackUser[];
	/** Their Slack user IDs. */
	modelValue: string[];
	/** Names for IDs no longer in the user list. */
	names?: Record<string, string>;
}>();
const emit = defineEmits<{ (e: "update:modelValue", ids: string[]): void }>();

const label = (u: SlackUser) =>
	u.real_name && u.real_name !== u.name
		? `${u.real_name} (@${u.name})`
		: `@${u.name}`;

const options = computed(() =>
	props.users
		.filter((u) => !props.modelValue.includes(u.id))
		.map((u) => ({ value: u.id, label: label(u) }))
		.sort((a, b) => a.label.localeCompare(b.label)),
);

const chosen = computed(() =>
	props.modelValue.map((id) => {
		const u = props.users.find((x) => x.id === id);
		return { id, name: u ? label(u) : (props.names?.[id] ?? id) };
	}),
);

function add(id: string | number | null) {
	if (id && !props.modelValue.includes(String(id)))
		emit("update:modelValue", [...props.modelValue, String(id)]);
}
function remove(id: string) {
	emit(
		"update:modelValue",
		props.modelValue.filter((x) => x !== id),
	);
}
</script>

<template>
	<div class="slack-picker">
		<ul v-if="chosen.length" class="slack-chips">
			<li v-for="c in chosen" :key="c.id" class="slack-chip">
				{{ c.name }}
				<button
					type="button"
					class="chip-remove"
					:title="`Remove ${c.name}`"
					@click="remove(c.id)"
				>
					<AppIcon name="x" size="12" />
				</button>
			</li>
		</ul>
		<SearchableSelect
			:model-value="null"
			:options="options"
			placeholder="Add someone from Slack…"
			@update:model-value="add"
		/>
	</div>
</template>

<style scoped>
.slack-picker {
	display: flex;
	flex-direction: column;
	gap: 8px;
}

.slack-chips {
	display: flex;
	flex-wrap: wrap;
	gap: 6px;
	list-style: none;
	margin: 0;
	padding: 0;
}

.slack-chip {
	display: inline-flex;
	align-items: center;
	gap: 4px;
	padding: 2px 4px 2px 10px;
	border-radius: 9999px;
	background: var(--badge-default-bg);
	color: var(--badge-default-text);
	font-size: 13px;
}

.chip-remove {
	display: inline-flex;
	background: transparent;
	border: none;
	padding: 2px;
	border-radius: 50%;
	color: inherit;
	cursor: pointer;

	&:hover {
		background: var(--bg-hover);
	}
}
</style>
