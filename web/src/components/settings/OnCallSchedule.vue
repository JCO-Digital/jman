<script setup lang="ts">
import { formatDateTime } from "../../composables/useOnCall";
import type { OnCallState } from "../../types";

// Who is on call now and in the coming weeks (docs/paging.md), shown in
// Account → On Call and Settings → On Call.
const props = defineProps<{
	state: OnCallState;
	displayName: (username: string) => string;
}>();

function hasPhone(username: string): boolean {
	return !!props.state.users.find((u) => u.username === username)?.has_phone;
}
</script>

<template>
	<section class="card">
		<h2>On Call Now</h2>
		<p class="font-medium text-main">
			{{ displayName(state.now.oncall) }}
			<span v-if="state.now.override" class="status-badge info badge-sm"
				>override</span
			>
		</p>
		<p class="sub-text">Backup: {{ displayName(state.now.backup) }}</p>
		<p class="help-text mt-2">
			Paging runs in <strong>simulation</strong>: real alerts still page
			through PagerDuty, and only alerts simulated by an admin call people
			from this rotation. Calls go through
			<strong>{{ state.provider }}</strong
			>.
		</p>
	</section>

	<section class="card">
		<h2>Schedule</h2>
		<div v-if="state.shifts.length" class="table-container">
			<table class="data-table">
				<thead>
					<tr>
						<th>From</th>
						<th>Until</th>
						<th>On call</th>
					</tr>
				</thead>
				<tbody>
					<tr v-for="s in state.shifts" :key="s.start + s.username">
						<td>{{ formatDateTime(s.start) }}</td>
						<td>{{ formatDateTime(s.end) }}</td>
						<td>
							{{ displayName(s.username) }}
							<span
								v-if="s.override"
								class="status-badge info badge-sm"
								>override</span
							>
							<span
								v-if="s.username && !hasPhone(s.username)"
								class="status-badge warning badge-sm"
								>no phone</span
							>
						</td>
					</tr>
				</tbody>
			</table>
		</div>
		<p v-else class="text-muted">Nobody is in the rotation.</p>
	</section>
</template>
