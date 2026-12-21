<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { useAuthStore } from "../../stores/auth";
import { useToastStore } from "../../stores/toast";
import { useConfirm } from "../../composables/useConfirm";
import {
	formatDateTime,
	pagingApi,
	useOnCall,
} from "../../composables/useOnCall";
import LoadingSpinner from "../LoadingSpinner.vue";
import type {
	OnCallOverride,
	OnCallRotation,
	PagingPolicy,
	PagingStep,
} from "../../types";

// Settings → On Call (docs/paging.md): who is on call, your phone
// number, overrides (edit), and the rotation and escalation policy
// (admin).
const authStore = useAuthStore();
const toast = useToastStore();
const { confirm } = useConfirm();
const { state, loading, error, load, displayName } = useOnCall();

onMounted(load);

// ─── My phone number ─────────────────────────────────────────────────────────

const phone = ref("");
const phoneSaving = ref(false);
const testCalling = ref(false);

watch(
	() => state.value?.my_phone,
	(v) => (phone.value = v ?? ""),
);

async function savePhone() {
	phoneSaving.value = true;
	try {
		const res = await pagingApi<{ phone: string }>("PUT", "/oncall/phone", {
			phone: phone.value,
		});
		phone.value = res.phone;
		toast.addToast(
			res.phone ? "Phone number saved" : "Phone number removed",
			"success",
		);
		await load();
	} catch (e: any) {
		toast.addToast(e.message || "Failed to save the phone number", "error");
	} finally {
		phoneSaving.value = false;
	}
}

async function testCall() {
	testCalling.value = true;
	try {
		const res = await pagingApi<{ provider: string }>(
			"POST",
			"/oncall/test-call",
		);
		toast.addToast(
			res.provider === "fake"
				? "Test call logged (no calling provider is configured)"
				: "Calling you now",
			"success",
		);
	} catch (e: any) {
		toast.addToast(e.message || "The test call failed", "error");
	} finally {
		testCalling.value = false;
	}
}

// ─── Overrides ───────────────────────────────────────────────────────────────

const ovUser = ref("");
const ovStart = ref("");
const ovEnd = ref("");
const ovNote = ref("");
const ovSaving = ref(false);

async function addOverride() {
	if (!ovUser.value || !ovStart.value || !ovEnd.value) return;
	ovSaving.value = true;
	try {
		await pagingApi("POST", "/oncall/overrides", {
			username: ovUser.value,
			starts_at: new Date(ovStart.value).toISOString(),
			ends_at: new Date(ovEnd.value).toISOString(),
			note: ovNote.value,
		});
		toast.addToast("Override added", "success");
		ovStart.value = ovEnd.value = ovNote.value = "";
		await load();
	} catch (e: any) {
		toast.addToast(e.message || "Failed to add the override", "error");
	} finally {
		ovSaving.value = false;
	}
}

async function removeOverride(o: OnCallOverride) {
	if (
		!(await confirm(
			`Remove ${displayName(o.username)}'s override from ${formatDateTime(o.starts_at)}?`,
			{ danger: true, confirmLabel: "Remove" },
		))
	)
		return;
	try {
		await pagingApi("DELETE", `/oncall/overrides/${o.id}`);
		toast.addToast("Override removed", "success");
		await load();
	} catch (e: any) {
		toast.addToast(e.message || "Failed to remove the override", "error");
	}
}

// ─── Rotation (admin) ────────────────────────────────────────────────────────

const rotation = ref<OnCallRotation | null>(null);
const rotationAdd = ref("");
const rotationSaving = ref(false);

watch(
	() => state.value?.rotation,
	(r) => (rotation.value = r ? { ...r, users: [...(r.users ?? [])] } : null),
);

const notInRotation = computed(() =>
	(state.value?.users ?? []).filter(
		(u) => !rotation.value?.users.includes(u.username),
	),
);

function moveUser(i: number, d: number) {
	const users = rotation.value!.users;
	const j = i + d;
	if (j < 0 || j >= users.length) return;
	const moved = users.splice(i, 1);
	users.splice(j, 0, ...moved);
}

function addRotationUser() {
	if (!rotationAdd.value) return;
	rotation.value!.users.push(rotationAdd.value);
	rotationAdd.value = "";
}

async function saveRotation() {
	rotationSaving.value = true;
	try {
		await pagingApi("PUT", "/oncall/rotation", rotation.value);
		toast.addToast("Rotation saved", "success");
		await load();
	} catch (e: any) {
		toast.addToast(e.message || "Failed to save the rotation", "error");
	} finally {
		rotationSaving.value = false;
	}
}

// ─── Escalation policy (admin) ───────────────────────────────────────────────

const policy = ref<PagingPolicy | null>(null);
const policySaving = ref(false);

watch(
	() => state.value?.policy,
	(p) =>
		(policy.value = p
			? { ...p, steps: p.steps.map((s) => ({ ...s })) }
			: null),
);

const targetLabels: Record<PagingStep["target"], string> = {
	oncall: "Call the on-call person",
	backup: "Call the backup",
	everyone: "Call everyone in the rotation",
};

function addStep() {
	const steps = policy.value!.steps;
	const last = steps[steps.length - 1];
	steps.push({
		after_minutes: (last?.after_minutes ?? -5) + 5,
		target: "everyone",
	});
}

async function savePolicy() {
	policySaving.value = true;
	try {
		await pagingApi("PUT", "/oncall/policy", policy.value);
		toast.addToast("Escalation policy saved", "success");
		await load();
	} catch (e: any) {
		toast.addToast(e.message || "Failed to save the policy", "error");
	} finally {
		policySaving.value = false;
	}
}
</script>

<template>
	<div class="content mt-4">
		<div v-if="loading && !state" class="loading-state">
			<LoadingSpinner message="Loading on-call..." />
		</div>
		<div v-else-if="error" class="feedback error">{{ error }}</div>

		<template v-else-if="state">
			<section class="card">
				<h2>On Call Now</h2>
				<p class="font-medium text-main">
					{{ displayName(state.now.oncall) }}
					<span
						v-if="state.now.override"
						class="status-badge info badge-sm"
						>override</span
					>
				</p>
				<p class="sub-text">
					Backup: {{ displayName(state.now.backup) }}
				</p>
				<p class="help-text mt-2">
					Paging runs in <strong>simulation</strong>: real alerts
					still page through PagerDuty, and only alerts simulated by
					an admin call people from this rotation. Calls go through
					<strong>{{ state.provider }}</strong
					>.
				</p>
			</section>

			<section class="card">
				<h2>My Phone Number</h2>
				<p class="sub-text mb-4">
					Paging calls this number when you're on call, and reads the
					alert aloud. Press 1 on the call to acknowledge.
				</p>
				<div class="form-group max-w-320">
					<label for="oncall-phone">Phone number</label>
					<input
						id="oncall-phone"
						v-model="phone"
						type="tel"
						placeholder="+358401234567"
						autocomplete="tel"
					/>
					<p class="help-text">
						International form, starting with + and the country
						code.
					</p>
				</div>
				<div class="flex-row gap-2">
					<button
						class="btn btn-primary"
						:disabled="phoneSaving"
						@click="savePhone"
					>
						{{ phoneSaving ? "Saving..." : "Save" }}
					</button>
					<button
						class="btn btn-outline"
						:disabled="testCalling || !state.my_phone"
						@click="testCall"
					>
						{{ testCalling ? "Calling..." : "Test call me" }}
					</button>
				</div>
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
							<tr
								v-for="s in state.shifts"
								:key="s.start + s.username"
							>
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
										v-if="
											s.username &&
											!state.users.find(
												(u) =>
													u.username === s.username,
											)?.has_phone
										"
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

			<section class="card">
				<h2>Overrides</h2>
				<p class="sub-text mb-4">
					Someone else on call for a while: a swap, a holiday, a night
					off.
				</p>
				<div v-if="state.overrides.length" class="table-container">
					<table class="data-table">
						<thead>
							<tr>
								<th>On call</th>
								<th>From</th>
								<th>Until</th>
								<th class="hide-mobile">Note</th>
								<th v-if="authStore.canEdit"></th>
							</tr>
						</thead>
						<tbody>
							<tr v-for="o in state.overrides" :key="o.id">
								<td class="font-medium text-main">
									{{ displayName(o.username) }}
								</td>
								<td>{{ formatDateTime(o.starts_at) }}</td>
								<td>{{ formatDateTime(o.ends_at) }}</td>
								<td class="hide-mobile">{{ o.note }}</td>
								<td v-if="authStore.canEdit" class="text-right">
									<button
										class="btn btn-text btn-sm"
										@click="removeOverride(o)"
									>
										Remove
									</button>
								</td>
							</tr>
						</tbody>
					</table>
				</div>
				<p v-else class="text-muted">No overrides.</p>

				<div v-if="authStore.canEdit" class="mt-4">
					<div class="flex-row gap-2 flex-wrap">
						<div class="form-group">
							<label for="ov-user">Who</label>
							<select id="ov-user" v-model="ovUser">
								<option value="" disabled>Choose…</option>
								<option
									v-for="u in state.users"
									:key="u.username"
									:value="u.username"
								>
									{{ u.display_name || u.username }}
								</option>
							</select>
						</div>
						<div class="form-group">
							<label for="ov-start">From</label>
							<input
								id="ov-start"
								v-model="ovStart"
								type="datetime-local"
							/>
						</div>
						<div class="form-group">
							<label for="ov-end">Until</label>
							<input
								id="ov-end"
								v-model="ovEnd"
								type="datetime-local"
							/>
						</div>
						<div class="form-group">
							<label for="ov-note">Note</label>
							<input
								id="ov-note"
								v-model="ovNote"
								type="text"
								maxlength="500"
							/>
						</div>
					</div>
					<button
						class="btn btn-primary mt-2"
						:disabled="ovSaving || !ovUser || !ovStart || !ovEnd"
						@click="addOverride"
					>
						{{ ovSaving ? "Adding..." : "Add Override" }}
					</button>
				</div>
			</section>

			<section v-if="rotation" class="card">
				<h2>Rotation</h2>
				<p class="sub-text mb-4">
					People take turns in this order, one shift each.
				</p>
				<ol v-if="rotation.users.length" class="rotation-list">
					<li v-for="(u, i) in rotation.users" :key="u">
						<span class="font-medium text-main">{{
							displayName(u)
						}}</span>
						<template v-if="authStore.canAdmin">
							<button
								class="btn btn-text btn-sm"
								:disabled="i === 0"
								aria-label="Move up"
								@click="moveUser(i, -1)"
							>
								↑
							</button>
							<button
								class="btn btn-text btn-sm"
								:disabled="i === rotation.users.length - 1"
								aria-label="Move down"
								@click="moveUser(i, 1)"
							>
								↓
							</button>
							<button
								class="btn btn-text btn-sm"
								@click="rotation.users.splice(i, 1)"
							>
								Remove
							</button>
						</template>
					</li>
				</ol>
				<p v-else class="text-muted">Nobody yet.</p>

				<template v-if="authStore.canAdmin">
					<div class="flex-row gap-2 mt-2">
						<select v-model="rotationAdd">
							<option value="" disabled>Add someone…</option>
							<option
								v-for="u in notInRotation"
								:key="u.username"
								:value="u.username"
							>
								{{ u.display_name || u.username }}
							</option>
						</select>
						<button
							class="btn btn-outline btn-sm"
							:disabled="!rotationAdd"
							@click="addRotationUser"
						>
							Add
						</button>
					</div>
					<div class="flex-row gap-2 flex-wrap mt-4">
						<div class="form-group">
							<label for="rot-start">First shift starts</label>
							<input
								id="rot-start"
								v-model="rotation.start"
								type="date"
							/>
						</div>
						<div class="form-group">
							<label for="rot-time">Handoff time</label>
							<input
								id="rot-time"
								v-model="rotation.handoff_time"
								type="time"
							/>
						</div>
						<div class="form-group">
							<label for="rot-days">Shift length (days)</label>
							<input
								id="rot-days"
								v-model.number="rotation.shift_days"
								type="number"
								min="1"
								max="28"
							/>
						</div>
						<div class="form-group">
							<label for="rot-tz">Time zone</label>
							<input
								id="rot-tz"
								v-model="rotation.timezone"
								type="text"
							/>
						</div>
					</div>
					<button
						class="btn btn-primary mt-2"
						:disabled="rotationSaving"
						@click="saveRotation"
					>
						{{ rotationSaving ? "Saving..." : "Save Rotation" }}
					</button>
				</template>
				<p v-else class="help-text">
					Shifts of {{ rotation.shift_days }} days change at
					{{ rotation.handoff_time }} ({{ rotation.timezone }}).
				</p>
			</section>

			<section v-if="policy" class="card">
				<h2>Escalation Policy</h2>
				<p class="sub-text mb-4">
					What happens after an alert pages, until someone
					acknowledges it or it resolves.
				</p>
				<div class="table-container">
					<table class="data-table">
						<thead>
							<tr>
								<th>After (minutes)</th>
								<th>Action</th>
								<th v-if="authStore.canAdmin"></th>
							</tr>
						</thead>
						<tbody>
							<tr v-for="(s, i) in policy.steps" :key="i">
								<td>
									<input
										v-if="authStore.canAdmin"
										v-model.number="s.after_minutes"
										type="number"
										min="0"
										class="max-w-160"
										:disabled="i === 0"
									/>
									<span v-else>{{ s.after_minutes }}</span>
								</td>
								<td>
									<select
										v-if="authStore.canAdmin"
										v-model="s.target"
									>
										<option
											v-for="(label, key) in targetLabels"
											:key="key"
											:value="key"
										>
											{{ label }}
										</option>
									</select>
									<span v-else>{{
										targetLabels[s.target]
									}}</span>
								</td>
								<td
									v-if="authStore.canAdmin"
									class="text-right"
								>
									<button
										v-if="i > 0"
										class="btn btn-text btn-sm"
										@click="policy.steps.splice(i, 1)"
									>
										Remove
									</button>
								</td>
							</tr>
						</tbody>
					</table>
				</div>
				<template v-if="authStore.canAdmin">
					<button
						class="btn btn-outline btn-sm mt-2"
						:disabled="policy.steps.length >= 10"
						@click="addStep"
					>
						Add Step
					</button>
					<div class="form-group max-w-320 mt-4">
						<label for="policy-repeat"
							>Then repeat the last step every (minutes, 0 =
							never)</label
						>
						<input
							id="policy-repeat"
							v-model.number="policy.repeat_minutes"
							type="number"
							min="0"
						/>
					</div>
					<button
						class="btn btn-primary"
						:disabled="policySaving"
						@click="savePolicy"
					>
						{{ policySaving ? "Saving..." : "Save Policy" }}
					</button>
				</template>
				<p v-else class="help-text">
					The last step repeats every
					{{ policy.repeat_minutes }} minutes.
				</p>
			</section>
		</template>
	</div>
</template>

<style scoped>
.rotation-list {
	margin: 0 0 0 1.25rem;
	display: flex;
	flex-direction: column;
	gap: 4px;
}
.rotation-list li > .btn {
	margin-left: 4px;
}
.flex-wrap {
	flex-wrap: wrap;
	align-items: flex-end;
}
</style>
