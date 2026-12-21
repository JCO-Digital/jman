<script setup lang="ts">
import { onMounted, ref, watch } from "vue";
import { useToastStore } from "../../stores/toast";
import { pagingApi, useOnCall } from "../../composables/useOnCall";
import LoadingSpinner from "../LoadingSpinner.vue";
import OnCallSchedule from "./OnCallSchedule.vue";

// Account → On Call (docs/paging.md): your phone number for paging calls,
// and who is on call. The rotation, overrides and policy are in
// Settings → On Call.
const toast = useToastStore();
const { state, loading, error, load, displayName } = useOnCall();

onMounted(load);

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
</script>

<template>
	<div class="content mt-4">
		<div v-if="loading && !state" class="loading-state">
			<LoadingSpinner message="Loading on-call..." />
		</div>
		<div v-else-if="error" class="feedback error">{{ error }}</div>

		<template v-else-if="state">
			<section class="card">
				<h2>My Phone Number</h2>
				<p class="sub-text mb-4">
					Paging calls this number when you're on call, and reads the
					alert aloud. Press 1 on the call to acknowledge. Save the
					number calls come from as a contact and let it through Do
					Not Disturb, so night calls ring.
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

			<OnCallSchedule :state="state" :display-name="displayName" />
		</template>
	</div>
</template>
