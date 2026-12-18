import { effectScope, reactive, watch } from "vue";
import type { AIIncidentReportDraft, MajorIncidentReport } from "../types";
import { useMajorIncidentStore } from "../stores/majorIncidents";
import { useToastStore } from "../stores/toast";
import { REPORT_DRAFT_PREFIX, reportDrafts } from "../utils/reportDrafts";

// An incident report being written, kept apart from the report modal so
// closing the modal (Cancel, a click outside, leaving the page) doesn't
// lose it: one draft per incident, in memory and in localStorage until the
// report is saved or the draft discarded. An AI draft asked for in the
// modal is kept here too: when it arrives with the modal closed, it waits
// as pendingAI and the modal applies it when opened again.

interface Stored {
	/** The report as it was when the draft started. */
	base: MajorIncidentReport;
	report: MajorIncidentReport;
	/** Closing: when the incident ended, as a datetime-local value. */
	closedAt: string;
	/** The AI draft's "check before sending" list. */
	gaps: string[];
	/** An AI draft not applied to the report yet. */
	pendingAI: AIIncidentReportDraft | null;
	savedAt: string;
}

export interface ReportDraft extends Stored {
	/** Loaded from localStorage: the modal says so. */
	restored: boolean;
	drafting: boolean;
	draftError: string | null;
	/** The modal is showing it. */
	open: boolean;
}

const drafts = reportDrafts as Map<number, ReportDraft>;

function key(id: number) {
	return REPORT_DRAFT_PREFIX + id;
}

function same(a: MajorIncidentReport, b: MajorIncidentReport) {
	return (Object.keys(a) as (keyof MajorIncidentReport)[]).every(
		(k) => (a[k] ?? "").trim() === (b[k] ?? "").trim(),
	);
}

/** Whether the draft has anything the report doesn't. */
function worthKeeping(d: ReportDraft) {
	return (
		!same(d.report, d.base) ||
		d.closedAt !== "" ||
		d.gaps.length > 0 ||
		d.pendingAI !== null
	);
}

function persist(id: number, d: ReportDraft) {
	try {
		if (!worthKeeping(d)) {
			localStorage.removeItem(key(id));
			return;
		}
		const stored: Stored = {
			base: d.base,
			report: d.report,
			closedAt: d.closedAt,
			gaps: d.gaps,
			pendingAI: d.pendingAI,
			savedAt: new Date().toISOString(),
		};
		localStorage.setItem(key(id), JSON.stringify(stored));
	} catch {
		// Storage unavailable or full: the draft lives only in memory.
	}
}

function load(id: number): Stored | null {
	try {
		const raw = localStorage.getItem(key(id));
		return raw ? (JSON.parse(raw) as Stored) : null;
	} catch {
		return null;
	}
}

/** The incident's report draft: the one in memory or localStorage, or a
 * new one from report, the incident's report now. */
export function reportDraft(
	id: number,
	report: MajorIncidentReport,
): ReportDraft {
	const have = drafts.get(id);
	if (have && (have.drafting || worthKeeping(have))) return have;

	const stored = load(id);
	const d = reactive<ReportDraft>({
		base: { ...(stored?.base ?? report) },
		report: { ...report, ...stored?.report },
		closedAt: stored?.closedAt ?? "",
		gaps: stored?.gaps ?? [],
		pendingAI: stored?.pendingAI ?? null,
		savedAt: stored?.savedAt ?? "",
		restored: stored !== null,
		drafting: false,
		draftError: null,
		open: false,
	});
	drafts.set(id, d);
	// Detached: the modal that first asks for the draft mustn't stop this
	// when it closes, as an AI draft may still arrive.
	effectScope(true).run(() =>
		watch(
			() => [d.report, d.closedAt, d.gaps, d.pendingAI],
			() => {
				if (drafts.get(id) === d) persist(id, d);
			},
			{ deep: true },
		),
	);
	return d;
}

/** Forgets the incident's draft, after saving the report or on Discard. */
export function discardReportDraft(id: number) {
	drafts.delete(id);
	try {
		localStorage.removeItem(key(id));
	} catch {
		// Ignore unavailable storage.
	}
}

/** Asks the incident-report agent for a draft. It lands in pendingAI,
 * where the modal picks it up, now or when opened again; with the modal
 * closed, a toast says it's ready. */
export async function requestAIReportDraft(
	id: number,
	d: ReportDraft,
	ref: string,
) {
	const store = useMajorIncidentStore();
	d.drafting = true;
	d.draftError = null;
	try {
		d.pendingAI = await store.draftReport(id);
		if (!d.open)
			useToastStore().addToast(
				`The AI draft of ${ref}'s report is ready: open the report to review it.`,
				"info",
			);
	} catch (e) {
		d.draftError = e instanceof Error ? e.message : String(e);
		if (!d.open)
			useToastStore().addToast(
				`The AI draft of ${ref}'s report failed: ${d.draftError}`,
				"error",
			);
	} finally {
		d.drafting = false;
	}
	// The draft may have been discarded meanwhile; keep this one anyway.
	if (!drafts.has(id)) {
		drafts.set(id, d);
		persist(id, d);
	}
}
