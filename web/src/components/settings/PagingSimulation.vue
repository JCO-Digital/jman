<script setup lang="ts">
import { onMounted, onUnmounted, ref } from "vue";
import { useToastStore } from "../../stores/toast";
import { formatDateTime, pagingApi } from "../../composables/useOnCall";
import LoadingSpinner from "../LoadingSpinner.vue";
import type { PagingPage } from "../../types";

// Settings → Simulate Paging (admin; docs/paging.md): a simulated alert
// pages through the real rotation and policy, with real calls. Each
// page's timeline shows who was called, how the call went and the
// keypress.
const toast = useToastStore();

const pages = ref<PagingPage[]>([]);
const loading = ref(false);
const open = ref<Record<number, PagingPage>>({});

const kind = ref("uptime");
const subject = ref("");
const summary = ref("");
const sending = ref(false);

const kinds: Record<string, string> = {
	uptime: "Site down",
	security: "Critical security incident",
	alert: "Critical alert",
};

async function load() {
	loading.value = pages.value.length === 0;
	try {
		pages.value = await pagingApi<PagingPage[]>("GET", "/paging/pages");
		for (const id of Object.keys(open.value)) await refreshPage(+id);
	} catch (e: any) {
		toast.addToast(e.message || "Failed to load pages", "error");
	} finally {
		loading.value = false;
	}
}

async function refreshPage(id: number) {
	open.value[id] = await pagingApi<PagingPage>("GET", `/paging/pages/${id}`);
}

async function toggle(id: number) {
	if (open.value[id]) {
		delete open.value[id];
		return;
	}
	try {
		await refreshPage(id);
	} catch (e: any) {
		toast.addToast(e.message || "Failed to load the page", "error");
	}
}

async function simulate() {
	sending.value = true;
	try {
		const p = await pagingApi<PagingPage>("POST", "/paging/simulate", {
			kind: kind.value,
			subject: subject.value,
			summary: summary.value,
		});
		toast.addToast("Simulated alert is paging", "success");
		open.value[p.id] = p;
		await load();
	} catch (e: any) {
		toast.addToast(e.message || "Failed to simulate the alert", "error");
	} finally {
		sending.value = false;
	}
}

async function act(p: PagingPage, action: "ack" | "resolve") {
	try {
		open.value[p.id] = await pagingApi<PagingPage>(
			"POST",
			`/paging/pages/${p.id}/${action}`,
		);
		await load();
	} catch (e: any) {
		toast.addToast(e.message || "Failed", "error");
	}
}

async function fakeKeypress(
	pageId: number,
	notificationId: number,
	digit: string,
) {
	try {
		const res = await pagingApi<{ said: string }>(
			"POST",
			`/paging/notifications/${notificationId}/keypress`,
			{ digit },
		);
		toast.addToast(`The call said: ${res.said}`, "success");
		await refreshPage(pageId);
		await load();
	} catch (e: any) {
		toast.addToast(e.message || "Failed", "error");
	}
}

function statusClass(s: string) {
	switch (s) {
		case "acked":
		case "resolved":
			return "success";
		case "triggered":
		case "calling":
			return "warning";
		case "failed":
		case "no_answer":
		case "busy":
		case "no_ack":
		case "skipped":
			return "error";
	}
	return "info";
}

// Pages that are calling move on by themselves: refresh while one is open
// and triggered.
let timer: ReturnType<typeof setInterval> | undefined;
onMounted(() => {
	load();
	timer = setInterval(() => {
		if (pages.value.some((p) => p.status === "triggered")) load();
	}, 10000);
});
onUnmounted(() => clearInterval(timer));
</script>

<template>
	<div class="content mt-4">
		<section class="card">
			<h2>Simulate an Alert</h2>
			<p class="sub-text mb-4">
				Pages through the real rotation and escalation policy and makes
				real calls, which start with "This is a test". Real alerts don't
				page through jman until the switch from PagerDuty.
			</p>
			<div class="flex-row gap-2 sim-form">
				<div class="form-group">
					<label for="sim-kind">Kind</label>
					<select id="sim-kind" v-model="kind">
						<option v-for="(label, k) in kinds" :key="k" :value="k">
							{{ label }}
						</option>
					</select>
				</div>
				<div class="form-group">
					<label for="sim-subject">Site or server</label>
					<input
						id="sim-subject"
						v-model="subject"
						type="text"
						placeholder="example.fi"
						maxlength="200"
					/>
				</div>
				<div class="form-group sim-summary">
					<label for="sim-summary">Read aloud (optional)</label>
					<input
						id="sim-summary"
						v-model="summary"
						type="text"
						maxlength="300"
						:placeholder="`e.g. Site ${subject || 'example.fi'} is down`"
					/>
				</div>
			</div>
			<button
				class="btn btn-primary mt-2"
				:disabled="sending || !subject.trim()"
				@click="simulate"
			>
				{{ sending ? "Paging..." : "Simulate Alert" }}
			</button>
		</section>

		<section class="card">
			<h2>Simulated Pages</h2>
			<div v-if="loading" class="loading-state">
				<LoadingSpinner message="Loading pages..." />
			</div>
			<p v-else-if="pages.length === 0" class="text-muted">
				No simulated alerts yet.
			</p>
			<div v-else class="table-container">
				<table class="data-table">
					<thead>
						<tr>
							<th>Triggered</th>
							<th>Alert</th>
							<th>Status</th>
							<th class="text-right">Actions</th>
						</tr>
					</thead>
					<tbody>
						<template v-for="p in pages" :key="p.id">
							<tr>
								<td>{{ formatDateTime(p.triggered_at) }}</td>
								<td>
									<button
										class="btn btn-text btn-sm"
										:aria-expanded="!!open[p.id]"
										@click="toggle(p.id)"
									>
										{{ open[p.id] ? "▾" : "▸" }}
									</button>
									{{ p.summary }}
								</td>
								<td>
									<span
										class="status-badge badge-sm"
										:class="statusClass(p.status)"
										>{{ p.status }}</span
									>
									<span
										v-if="p.acked_by"
										class="text-muted font-sm"
									>
										by {{ p.acked_by }} ({{
											p.acked_via
										}})</span
									>
								</td>
								<td class="text-right">
									<button
										v-if="p.status === 'triggered'"
										class="btn btn-outline btn-sm"
										@click="act(p, 'ack')"
									>
										Acknowledge
									</button>
									<button
										v-if="p.status !== 'resolved'"
										class="btn btn-outline btn-sm"
										@click="act(p, 'resolve')"
									>
										Resolve
									</button>
								</td>
							</tr>
							<tr v-if="open[p.id]" class="timeline-row">
								<td colspan="4">
									<p
										v-if="
											!open[p.id]?.notifications?.length
										"
										class="text-muted"
									>
										No calls yet.
									</p>
									<ul v-else class="timeline">
										<li
											v-for="n in open[p.id]
												?.notifications ?? []"
											:key="n.id"
										>
											<span class="text-muted font-sm">{{
												formatDateTime(n.created_at)
											}}</span>
											Step {{ n.step + 1 }}:
											<strong>{{
												n.username || "nobody"
											}}</strong>
											<span
												v-if="n.phone"
												class="font-sm"
											>
												{{ n.phone }}</span
											>
											<span
												class="status-badge badge-sm"
												:class="statusClass(n.status)"
												>{{ n.status }}</span
											>
											<span
												v-if="n.detail"
												class="text-muted font-sm"
												>{{ n.detail }}</span
											>
											<template
												v-if="
													n.provider === 'fake' &&
													n.status === 'calling'
												"
											>
												<button
													class="btn btn-text btn-sm"
													@click="
														fakeKeypress(
															p.id,
															n.id,
															'1',
														)
													"
												>
													Press 1
												</button>
												<button
													class="btn btn-text btn-sm"
													@click="
														fakeKeypress(
															p.id,
															n.id,
															'',
														)
													"
												>
													No keypress
												</button>
											</template>
										</li>
									</ul>
									<p
										v-if="
											open[p.id]?.status ===
												'triggered' &&
											open[p.id]?.next_step_at
										"
										class="help-text"
									>
										Next step at
										{{
											formatDateTime(
												open[p.id]?.next_step_at,
											)
										}}.
									</p>
								</td>
							</tr>
						</template>
					</tbody>
				</table>
			</div>
		</section>
	</div>
</template>

<style scoped>
.sim-form {
	flex-wrap: wrap;
	align-items: flex-end;
}
.sim-summary {
	flex: 1 1 280px;
}
.timeline {
	list-style: none;
	margin: 0;
	padding: 0;
	display: flex;
	flex-direction: column;
	gap: 6px;
}
.timeline li {
	display: flex;
	flex-wrap: wrap;
	align-items: center;
	gap: 6px;
}
</style>
