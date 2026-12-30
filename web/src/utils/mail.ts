import type {
	MailSenderOutcome,
	SiteMailOverview,
	SiteMailSenderUse,
} from "../types";

const names: Record<string, string> = {
	router: "Mail router",
	wordpress: "No mail plugin",
	smtp2go: "SMTP2GO",
	mailgun: "Mailgun",
	"wp-mail-smtp": "WP Mail SMTP",
	"two-factor": "Two Factor",
	woocommerce: "WooCommerce",
	gravityforms: "Gravity Forms",
	"contact-form-7": "Contact Form 7",
};

/** The name of a plugin, a provider or what sends a site's mail. */
export function mailName(slug: string | undefined): string {
	return slug ? (names[slug] ?? slug) : "";
}

/** The name of what uses a sender address on a site. */
export function senderSourceName(source: string): string {
	return source === "wordpress" ? "WordPress default" : mailName(source);
}

export function mailBadge(sendsWith: string): string {
	if (sendsWith === "router") return "active";
	return sendsWith === "wordpress" ? "warning" : "";
}

export const outcomeText: Record<MailSenderOutcome, string> = {
	kept: "Sent as it is",
	unlisted: "Sent as it is, but the domain isn't on the site's list",
	default: "Sent from the default sender",
	replaced: "Sent from the default sender, with this address in Reply-To",
	rejected: "Refused",
	staging: "Sent from the shared staging address, if it's delivered",
};

export function outcomeClass(sender: SiteMailSenderUse): string {
	if (sender.outcome === "rejected") return "text-error";
	return sender.outcome === "unlisted" ? "text-warning" : "";
}

/** Whether the router holds the site's mail: all but production's. */
export function isMailHeld(m: SiteMailOverview): boolean {
	return (
		m.sends_with === "router" &&
		!!m.router &&
		m.router.environment !== "production"
	);
}

/**
 * How the site's mail is sent, in sentences. shared are the router's domains
 * that every site may send from.
 */
export function describeMail(m: SiteMailOverview, shared: string[]): string[] {
	const from = m.default_from ? `, from ${m.default_from}` : "";
	if (m.sends_with === "") {
		return ["jman hasn't read how this site sends mail yet."];
	}
	if (m.sends_with === "wordpress") {
		return [
			`No mail plugin is in use: WordPress hands mail to the web server${from}.`,
		];
	}
	if (m.sends_with !== "router") {
		return [
			`Mail is sent by the ${mailName(m.sends_with)} plugin on the site${from}. It doesn't go through the mail router.`,
		];
	}
	const r = m.router;
	if (!r) return ["The site sends its mail to the mail router."];
	if (r.disabled) {
		return [
			"The site is disabled in the mail router, which refuses its mail.",
		];
	}
	if (isMailHeld(m)) {
		return ["The site sends its mail to the mail router."];
	}

	const out = m.provider ? ` and out through ${mailName(m.provider)}` : "";
	const text = [`Mail goes through the mail router${out}${from}.`];
	const domains = [...new Set([...(r.domains ?? []), ...shared])];
	if (domains.length) {
		text.push(`It may send from: ${domains.join(", ")}.`);
	}
	switch (r.policy) {
		case "reject":
			text.push("Mail from other domains is refused.");
			break;
		case "log":
			text.push(
				"Mail from another domain that the router can send from goes out unchanged, but is logged. Any other sender is replaced with the default, with the original address in Reply-To.",
			);
			break;
		default:
			text.push(
				"Other senders are replaced with the default, with the original address in Reply-To.",
			);
	}
	return text;
}

export function formatMailDate(d: string | null | undefined): string {
	if (!d) return "—";
	return new Date(d).toLocaleString("de-DE", {
		dateStyle: "short",
		timeStyle: "short",
	});
}
