// Where incident report drafts are kept (see composables/useReportDraft);
// apart from it, with no store imports, so the auth store can clear them on
// logout.

/** localStorage key prefix: one entry per incident. */
export const REPORT_DRAFT_PREFIX = "jman:incident-report-draft:";

/** The drafts in memory, by incident ID. */
export const reportDrafts = new Map<number, unknown>();

/** Forgets every report draft, on logout. */
export function discardAllReportDrafts() {
	reportDrafts.clear();
	try {
		for (let i = localStorage.length - 1; i >= 0; i--) {
			const k = localStorage.key(i);
			if (k?.startsWith(REPORT_DRAFT_PREFIX)) localStorage.removeItem(k);
		}
	} catch {
		// Ignore unavailable storage.
	}
}
