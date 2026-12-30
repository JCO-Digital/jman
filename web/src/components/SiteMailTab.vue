<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { Site, SiteMailOverview } from "../types";
import { useAuthStore } from "../stores/auth";
import { useMailStore } from "../stores/mail";
import { useToastStore } from "../stores/toast";
import { useUpdateJobsStore } from "../stores/updateJobs";
import {
	describeMail,
	formatMailDate,
	isMailHeld,
	mailName,
	outcomeClass,
	outcomeText,
	senderSourceName,
} from "../utils/mail";
import InfoCard, { type InfoItem } from "./InfoCard.vue";
import LoadingSpinner from "./LoadingSpinner.vue";

// How a site sends mail. Moving it to the mail router is done with
// "jman mail", so the only action here is reading the site again.
const props = defineProps<{ site: Site }>();

const authStore = useAuthStore();
const mailStore = useMailStore();
const jobsStore = useUpdateJobsStore();
const toast = useToastStore();

const mail = ref<SiteMailOverview | null>(null);
const sharedDomains = ref<string[]>([]);
const routerError = ref("");
const isLoading = ref(false);
const error = ref("");

async function load(id: string, quiet = false) {
	if (!quiet) {
		mail.value = null;
		isLoading.value = true;
	}
	error.value = "";
	try {
		const data = await mailStore.fetchSite(id);
		if (id !== props.site.id) return; // another site was opened meanwhile
		mail.value = data.sites[0] ?? null;
		sharedDomains.value = data.domains
			.filter((d) => d.shared)
			.map((d) => d.domain);
		routerError.value = data.router_error ?? "";
	} catch (e) {
		if (id !== props.site.id) return;
		error.value = e instanceof Error ? e.message : String(e);
	} finally {
		if (id === props.site.id) isLoading.value = false;
	}
}

watch(
	() => props.site.id,
	(id) => load(id),
	{ immediate: true },
);
// A read or a move finished.
watch(
	() => jobsStore.lastFinishedBySite[props.site.id],
	(finished) => {
		if (finished) load(props.site.id, true);
	},
);

const isReading = computed(() =>
	jobsStore.activeJobs.some(
		(j) => j.site_id === props.site.id && j.kind === "mail_inventory",
	),
);
const isQueuing = ref(false);

async function readAgain() {
	isQueuing.value = true;
	try {
		await jobsStore.enqueueMailRead(props.site.id);
	} catch (e) {
		toast.addToast(
			"Failed to read the mail setup: " +
				(e instanceof Error ? e.message : String(e)),
			"error",
		);
	} finally {
		isQueuing.value = false;
	}
}

const held = computed(() => !!mail.value && isMailHeld(mail.value));

const policyText: Record<string, string> = {
	log: "Log senders that aren't allowed",
	rewrite: "Replace senders that aren't allowed",
	reject: "Refuse senders that aren't allowed",
};

const statusItems = computed<InfoItem[]>(() => {
	const m = mail.value;
	if (!m) return [];
	const items: InfoItem[] = [];
	if (m.router) {
		items.push(
			{
				label: "Key in the router",
				value: m.router.has_key ? "Yes" : "No working key",
			},
			{
				label: "Policy",
				value: policyText[m.router.policy] ?? m.router.policy,
			},
			{
				label: "Environment in the router",
				value: m.router.environment,
			},
		);
	}
	if (m.moved) {
		items.push(
			{
				label: "Moved to the router",
				value: formatMailDate(m.moved.switched_at),
			},
			{
				label: "Replaced",
				value:
					m.moved.replaced?.map(mailName).join(", ") ||
					"No mail plugin",
			},
		);
	}
	items.push(
		{
			label: "Active mail plugins",
			value: m.mail_plugins?.map(mailName).join(", ") || "—",
		},
		{
			label: "2FA",
			value: m.two_factor_plugins?.map(mailName).join(", ") || "—",
		},
		{ label: "Read", value: formatMailDate(m.read_at) },
	);
	return items;
});

const commands = computed<InfoItem[]>(() => {
	const m = mail.value;
	if (!m) return [];
	const item = (label: string, command: string): InfoItem => ({
		label,
		value: `jman mail ${command} ${m.domain}`,
		copyable: true,
	});
	if (m.sends_with === "router") {
		const list = [item("Show the mail setup", "list")];
		if (m.moved) list.push(item("Go back to the old plugin", "rollback"));
		return list;
	}
	if (m.blockers?.length) return [item("Show the mail setup", "list")];
	const check = item("Check a move to the router", "provision");
	check.value += " --dry-run";
	return [check, item("Move to the router", "provision")];
});
</script>

<template>
	<LoadingSpinner v-if="isLoading" message="Loading the mail setup..." />
	<div v-else-if="error" class="error-banner">
		<p><strong>Error loading the mail setup:</strong> {{ error }}</p>
	</div>
	<section v-else-if="!mail" class="card">
		<h2>Mail</h2>
		<p class="text-muted">jman only reads the mail setup of live sites.</p>
	</section>
	<template v-else>
		<section class="card">
			<div class="card-header">
				<h2>How mail is sent</h2>
				<button
					v-if="authStore.canExecute && site.can_wp_cli"
					type="button"
					class="btn btn-outline btn-sm"
					:disabled="isReading || isQueuing"
					@click="readAgain"
				>
					{{ isReading ? "Reading…" : "Read again" }}
				</button>
			</div>
			<p v-for="line in describeMail(mail, sharedDomains)" :key="line">
				{{ line }}
			</p>
			<p v-if="held" class="confirm-option-warning">
				This isn't a production site, so its mail is held. Only login
				codes and mail to approved addresses are delivered, from the
				shared staging address.
			</p>
			<p v-if="routerError" class="confirm-option-warning">
				The mail router's information is missing: {{ routerError }}
			</p>
			<p v-if="mail.error" class="confirm-option-warning">
				The last read failed, so this may be out of date:
				{{ mail.error }}
			</p>
			<template v-if="mail.problems?.length">
				<h3>Problems</h3>
				<ul>
					<li v-for="p in mail.problems" :key="p" class="text-error">
						{{ p }}
					</li>
				</ul>
			</template>
			<template v-if="mail.blockers?.length || !mail.environment">
				<h3>Before it can be moved to the router</h3>
				<ul>
					<li v-if="!mail.environment">
						Set the site's environment in jman
					</li>
					<li v-for="b in mail.blockers" :key="b">
						Needs a manual move: {{ b }}
					</li>
				</ul>
			</template>
			<template v-if="mail.notes?.length">
				<h3>Notes</h3>
				<ul>
					<li v-for="n in mail.notes" :key="n">{{ n }}</li>
				</ul>
			</template>
		</section>

		<InfoCard title="Status" :items="statusItems" />

		<section class="card">
			<h2>Sender addresses on the site</h2>
			<div v-if="mail.senders?.length" class="table-container">
				<table class="data-table">
					<thead>
						<tr>
							<th>Used by</th>
							<th>Address</th>
							<th v-if="mail.sends_with === 'router'">
								In the router
							</th>
						</tr>
					</thead>
					<tbody>
						<tr
							v-for="s in mail.senders"
							:key="s.source + ' ' + s.address"
						>
							<td>{{ senderSourceName(s.source) }}</td>
							<td class="font-medium">{{ s.address }}</td>
							<td
								v-if="mail.sends_with === 'router'"
								:class="outcomeClass(s)"
							>
								{{ s.outcome ? outcomeText[s.outcome] : "—" }}
							</td>
						</tr>
					</tbody>
				</table>
			</div>
			<p v-else class="text-muted">None found.</p>
		</section>

		<InfoCard title="Commands" :items="commands" />
	</template>
</template>

<style scoped>
h3 {
	margin: var(--space-4) 0 var(--space-2);
	font-size: 14px;
}

ul {
	margin: 0;
	padding-left: var(--space-5);
}
</style>
