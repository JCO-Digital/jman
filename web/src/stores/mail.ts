import { ref } from "vue";
import { defineStore } from "pinia";
import type { MailOverview } from "../types";
import { BASE_URL, apiFetch, handleErrorResponse } from "../utils/api";

/** How the sites send mail, and what the mail router has. */
export const useMailStore = defineStore("mail", () => {
	const overview = ref<MailOverview | null>(null);
	const isLoading = ref(false);
	const error = ref<string | null>(null);

	async function getOverview(query = ""): Promise<MailOverview> {
		const res = await apiFetch(`${BASE_URL}/mail-overview${query}`);
		if (!res.ok) await handleErrorResponse(res);
		return res.json();
	}

	async function fetchOverview() {
		if (isLoading.value) return;
		isLoading.value = true;
		error.value = null;
		try {
			overview.value = await getOverview();
		} catch (e) {
			error.value = e instanceof Error ? e.message : String(e);
		} finally {
			isLoading.value = false;
		}
	}

	/** One site's part; its `sites` is empty for a site that isn't live. */
	const fetchSite = (siteId: string) =>
		getOverview(`?site=${encodeURIComponent(siteId)}`);

	return { overview, isLoading, error, fetchOverview, fetchSite };
});
