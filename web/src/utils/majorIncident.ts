import type {
	Incident,
	MajorIncident,
	MajorIncidentPeriod,
	MajorIncidentSeverity,
} from "../types";

// Helpers for incidents (major incidents in the API) and the alerts they
// escalate.

/** The incident's display ID, INC-<id>. */
export function incidentRef(inc: Pick<MajorIncident, "id"> | number): string {
	return `INC-${typeof inc === "number" ? inc : inc.id}`;
}

/** The time to closure: the open periods summed, the last up to now. */
export function openDurationMs(
	periods: MajorIncidentPeriod[],
	now = Date.now(),
): number {
	let total = 0;
	for (const p of periods) {
		const start = new Date(p.opened_at).getTime();
		const end = p.closed_at ? new Date(p.closed_at).getTime() : now;
		if (end > start) total += end - start;
	}
	return total;
}

/** A duration such as "2d 3h", "1h 05m" or "12m". */
export function formatDurationMs(ms: number): string {
	const min = Math.floor(ms / 60000);
	const d = Math.floor(min / 1440);
	const h = Math.floor((min % 1440) / 60);
	const m = min % 60;
	if (d > 0) return `${d}d ${h}h`;
	if (h > 0) return `${h}h ${String(m).padStart(2, "0")}m`;
	return `${m}m`;
}

export function formatDateTime(iso: string | undefined | null): string {
	if (!iso) return "—";
	return new Date(iso).toLocaleString(undefined, {
		year: "numeric",
		month: "short",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
	});
}

/** An ISO time as a datetime-local input's value, in local time. */
export function toLocalInput(iso: string | undefined | null): string {
	if (!iso) return "";
	const d = new Date(iso);
	const pad = (n: number) => String(n).padStart(2, "0");
	return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** A datetime-local input's value as an ISO time; "" is undefined. */
export function fromLocalInput(value: string): string | undefined {
	return value ? new Date(value).toISOString() : undefined;
}

/** What an alert is about, for titles and lists. */
export function alertLabel(alert: Incident): string {
	if (alert.type === "alert")
		return `${alert.alert_name || "Alert"} on ${alert.domain}`;
	if (alert.type === "security") return `Security alert on ${alert.domain}`;
	return `${alert.domain} down`;
}

/** The incident severity an alert suggests. */
export function severityForAlert(alert: Incident): MajorIncidentSeverity {
	// One site down is major; critical is for wider outages.
	if (alert.type === "uptime") return "major";
	if (alert.severity !== "critical") return "warning";
	// A critical security finding is on one site; a critical
	// Alertmanager alert may be a whole server.
	return alert.type === "security" ? "major" : "critical";
}

/** The status-badge class for a severity: red, amber, blue. */
export function severityClass(severity: MajorIncidentSeverity): string {
	return { critical: "error", major: "warning", warning: "info" }[severity];
}

/** The severities, highest first, for selects. */
export const SEVERITY_OPTIONS: {
	value: MajorIncidentSeverity;
	label: string;
}[] = [
	{ value: "critical", label: "Critical" },
	{ value: "major", label: "Major" },
	{ value: "warning", label: "Warning" },
];
