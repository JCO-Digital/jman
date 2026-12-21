import { ref } from "vue";
import { BASE_URL, apiFetch, handleErrorResponse } from "../utils/api";
import type { OnCallState } from "../types";

// pagingApi sends a JSON request to jman-api's on-call and paging routes
// (docs/paging.md) and returns the JSON answer.
export async function pagingApi<T = any>(
	method: string,
	path: string,
	body?: unknown,
): Promise<T> {
	const res = await apiFetch(`${BASE_URL}${path}`, {
		method,
		headers:
			body === undefined
				? undefined
				: { "Content-Type": "application/json" },
		body: body === undefined ? undefined : JSON.stringify(body),
	});
	if (!res.ok) await handleErrorResponse(res);
	if (res.status === 204) return undefined as T;
	return res.json();
}

// useOnCall loads who is on call, the rotation, overrides and policy.
export function useOnCall() {
	const state = ref<OnCallState | null>(null);
	const loading = ref(false);
	const error = ref("");

	async function load() {
		loading.value = true;
		error.value = "";
		try {
			state.value = await pagingApi<OnCallState>("GET", "/oncall");
		} catch (e: any) {
			error.value = e.message || "Failed to load on-call";
		} finally {
			loading.value = false;
		}
	}

	function displayName(username: string): string {
		if (!username) return "nobody";
		const u = state.value?.users.find((x) => x.username === username);
		return u?.display_name || username;
	}

	return { state, loading, error, load, displayName };
}

// formatDateTime shows a time as the settings pages do.
export function formatDateTime(d?: string | null): string {
	if (!d) return "—";
	return new Date(d).toLocaleString("de-DE", {
		dateStyle: "short",
		timeStyle: "short",
	});
}
