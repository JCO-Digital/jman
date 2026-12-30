package models

import (
	"net/mail"
	"slices"
	"strings"
	"time"
)

// SiteMail is how a WordPress site sends mail, as read by a mail_inventory
// job (internal/wpcli/mail_setup.php).
type SiteMail struct {
	Multisite bool `json:"multisite"`
	// Blogs has one entry, or one for each site of a multisite network, up
	// to 100. BlogCount is how many there are.
	Blogs     []SiteMailBlog `json:"blogs"`
	BlogCount int            `json:"blog_count"`
	// Code lists files in must-use plugins and themes, below wp-content,
	// that set the sender or the mailer. CodePartial means there were too
	// many files to look through.
	Code        []string `json:"code"`
	CodePartial bool     `json:"code_partial,omitempty"`
}

// SiteMailBlog is the mail setup of one site.
type SiteMailBlog struct {
	URL     string           `json:"url"`
	Plugins []string         `json:"plugins"` // active plugins, by slug
	Mailers []SiteMailer     `json:"mailers"`
	Senders []SiteMailSender `json:"senders"`
	Errors  []string         `json:"errors,omitempty"`
	// Viesti is set when jcore-viesti, the mail router's plugin, is active.
	Viesti *SiteMailViesti `json:"viesti,omitempty"`
}

// SiteMailViesti is the state of jcore-viesti on a site. Enabled means it
// sends the site's mail; otherwise it's in standby.
type SiteMailViesti struct {
	Enabled bool `json:"enabled"`
	HasKey  bool `json:"has_key"`
}

// SiteMailer is a mail plugin's settings. Keys are never read, only whether
// there is one.
type SiteMailer struct {
	Plugin  string `json:"plugin"`
	Enabled bool   `json:"enabled"`
	HasKey  bool   `json:"has_key"`
	Method  string `json:"method"`
	Region  string `json:"region,omitempty"`
	// Domain is the Mailgun domain the site sends through.
	Domain string `json:"domain,omitempty"`
	// ForceFrom means every mail gets the plugin's own From address.
	ForceFrom bool `json:"force_from,omitempty"`
}

// SiteMailSender is a From address and what uses it. Source "wordpress" is
// WordPress's default address, used when nothing else sets one.
type SiteMailSender struct {
	Source  string `json:"source"`
	Address string `json:"address"`
	// Name is the sender name a mail plugin sets.
	Name string `json:"name,omitempty"`
}

// Email returns the bare address, or "" when a form fills it in, such as
// "{Email:3}".
func (s SiteMailSender) Email() string {
	address := s.Address
	if a, err := mail.ParseAddress(address); err == nil {
		address = a.Address
	} else if i := strings.LastIndex(address, "<"); i >= 0 {
		address = strings.TrimSuffix(address[i+1:], ">")
	}
	local, domain, ok := strings.Cut(address, "@")
	if !ok || strings.ContainsAny(local+domain, "{}[]% ") {
		return ""
	}
	return local + "@" + strings.ToLower(domain)
}

// Domain returns the address's domain, or "" when a form fills in the
// address.
func (s SiteMailSender) Domain() string {
	_, domain, _ := strings.Cut(s.Email(), "@")
	return domain
}

// Sender returns the address with its name, if it has one:
// "Client Oy" <info@client.fi>.
func (s SiteMailSender) Sender() string {
	name := strings.Join(strings.Fields(s.Name), " ")
	if name == "" || s.Email() == "" {
		return s.Email()
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `" <` + s.Email() + ">"
}

// mailPlugins are plugins that take over a site's mail.
var mailPlugins = []string{
	"easy-wp-smtp", "easy-wp-smtp-pro", "fluent-smtp", "gravitysmtp", "mailgun", "mailin", "post-smtp",
	"postmark-approved-wordpress-plugin", "sendgrid-email-delivery-simplified", "site-mailer", "smtp-mailer",
	"smtp2go", "sparkpost", "suremails", "wp-mail-smtp", "wp-mail-smtp-pro", "wp-offload-ses",
	"wp-offload-ses-lite", "wp-ses",
}

// twoFactorPlugins are plugins that can ask for a second factor at login.
// Some are security suites where it's optional.
var twoFactorPlugins = []string{
	"all-in-one-wp-security-and-firewall", "better-wp-security", "duo-wordpress", "google-authenticator",
	"ithemes-security-pro", "miniorange-2-factor-authentication", "really-simple-ssl", "solid-security-pro",
	"two-factor", "two-factor-authentication", "two-factor-authentication-premium", "wordfence",
	"wordfence-login-security", "wp-2fa", "wp-2fa-premium",
}

// TwoFactorPlugin is the only 2FA plugin whose mailed codes jcore-viesti
// recognizes.
const TwoFactorPlugin = "two-factor"

// MailPlugins returns the active plugins that take over mail.
func (m SiteMail) MailPlugins() []string { return m.activePlugins(mailPlugins, nil) }

// TwoFactorPlugins returns the active plugins that can ask for a second
// factor, including unknown ones whose name says so.
func (m SiteMail) TwoFactorPlugins() []string {
	return m.activePlugins(twoFactorPlugins, []string{"2fa", "two-factor", "2-factor", "authenticator"})
}

func (m SiteMail) activePlugins(known, parts []string) []string {
	found := []string{}
	for _, b := range m.Blogs {
		for _, p := range b.Plugins {
			if slices.Contains(known, p) || slices.ContainsFunc(parts, func(s string) bool { return strings.Contains(p, s) }) {
				found = append(found, p)
			}
		}
	}
	slices.Sort(found)
	return slices.Compact(found)
}

// SenderDomains returns the domains the site sends from.
func (m SiteMail) SenderDomains() []string {
	domains := []string{}
	for _, b := range m.Blogs {
		for _, s := range b.effectiveSenders() {
			domains = append(domains, s.Domain())
		}
	}
	slices.Sort(domains)
	return slices.Compact(domains)
}

// DefaultFrom returns the sender the site uses when nothing else sets one:
// the mail plugin's, else WordPress's.
func (m SiteMail) DefaultFrom() SiteMailSender {
	if len(m.Blogs) == 0 {
		return SiteMailSender{}
	}
	b := m.Blogs[0]
	senders := b.effectiveSenders()
	for _, mailer := range b.Mailers {
		for _, s := range senders {
			if s.Source == mailer.Plugin {
				return s
			}
		}
	}
	for _, s := range senders {
		if s.Source == "wordpress" {
			return s
		}
	}
	return SiteMailSender{}
}

// effectiveSenders returns the senders that are really used. WordPress's
// default address only counts where no mail plugin sets another, a forced
// address replaces all others, and a plugin that is turned off sends nothing.
func (b SiteMailBlog) effectiveSenders() []SiteMailSender {
	forced, replaced := "", false
	var off []string
	for _, mailer := range b.Mailers {
		if !mailer.Enabled {
			off = append(off, mailer.Plugin)
			continue
		}
		own := slices.IndexFunc(b.Senders, func(s SiteMailSender) bool { return s.Source == mailer.Plugin && s.Domain() != "" })
		if own < 0 {
			continue
		}
		replaced = true
		if mailer.ForceFrom {
			forced = mailer.Plugin
		}
	}
	var senders []SiteMailSender
	for _, s := range b.Senders {
		if s.Domain() == "" || slices.Contains(off, s.Source) || (forced != "" && s.Source != forced) || (replaced && s.Source == "wordpress") {
			continue
		}
		senders = append(senders, s)
	}
	return senders
}

// Notes lists what someone should look at before the site moves to the mail
// router.
func (m SiteMail) Notes() []string {
	var notes []string
	add := func(format string) {
		if !slices.Contains(notes, format) {
			notes = append(notes, format)
		}
	}
	if len(m.MailPlugins()) > 1 {
		add("several mail plugins")
	}
	for _, p := range m.TwoFactorPlugins() {
		if p != TwoFactorPlugin {
			add("check 2FA in " + p)
		}
	}
	if m.BlogCount > len(m.Blogs) {
		add("not every site of the network was read")
	}
	for _, b := range m.Blogs {
		for _, mailer := range b.Mailers {
			switch {
			case !mailer.Enabled:
				add(mailer.Plugin + " is turned off")
			case !mailer.HasKey:
				add(mailer.Plugin + " has no key")
			}
		}
		for _, s := range b.Senders {
			if s.Domain() == "" {
				add(s.Source + " sends as the visitor")
			}
		}
		if len(b.Errors) > 0 {
			add("read with errors")
		}
	}
	if len(m.Code) > 0 {
		add("own code sets the sender or mailer")
	}
	if m.CodePartial {
		add("own code only partly checked")
	}
	return notes
}

// SiteMailRecord is a site's stored mail setup.
type SiteMailRecord struct {
	SiteID string `json:"site_id"`
	// Mail and ReadAt are from the last read that worked, nil if none did.
	Mail   *SiteMail  `json:"mail"`
	ReadAt *time.Time `json:"read_at"`
	// Error is why the latest read failed, "" if it worked.
	Error string `json:"error,omitempty"`
}

// SiteMailRouter says that jman moved a site's mail to the mail router.
type SiteMailRouter struct {
	// Replaced are the mail plugins it deactivated, for a rollback.
	Replaced   []string  `json:"replaced"`
	SwitchedAt time.Time `json:"switched_at"`
}

// SiteMailEntry is one site in the mail inventory.
type SiteMailEntry struct {
	SiteMailRecord
	Domain      string              `json:"domain"`
	ServerName  string              `json:"server_name,omitempty"`
	Environment SiteEnvironmentType `json:"environment"`
	// CanWPCLI is false for sites jman can't provision, which need a manual
	// setup.
	CanWPCLI bool `json:"can_wp_cli"`
	// Router is set once jman moved the site to the mail router.
	Router *SiteMailRouter `json:"router,omitempty"`
	// Set from Mail, when there is one.
	MailPlugins      []string `json:"mail_plugins,omitempty"`
	TwoFactorPlugins []string `json:"two_factor_plugins,omitempty"`
	SenderDomains    []string `json:"sender_domains,omitempty"`
	Notes            []string `json:"notes,omitempty"`
}

// SiteMailProblem is a site whose mail doesn't go through the mail router as
// it should (docs/mail-provisioning.md, "The daily check").
type SiteMailProblem struct {
	SiteID   string   `json:"site_id"`
	Name     string   `json:"name"`
	Problems []string `json:"problems"`
}

// MailOverview is how every site sends mail, for the web UI. RouterError is
// why the mail router's part is missing, "" when it isn't.
type MailOverview struct {
	RouterError string             `json:"router_error,omitempty"`
	Domains     []MailRouterDomain `json:"domains"`
	Sites       []SiteMailOverview `json:"sites"`
	// Problems is the daily check's list, empty when one site is asked for.
	Problems []SiteMailProblem `json:"problems"`
}

// MailRouterDomain is a sender domain the router delivers for. Sites counts
// the sites that may send from it.
type MailRouterDomain struct {
	Domain   string `json:"domain"`
	Provider string `json:"provider"`
	Active   bool   `json:"active"`
	Verified bool   `json:"verified"`
	// Shared lets every site send from it; Sites then only counts those that
	// list it themselves.
	Shared bool `json:"shared"`
	Sites  int  `json:"sites"`
}

// What a site sends its mail with, besides the slugs of mail plugins.
const (
	SendsWithRouter    = "router"
	SendsWithWordPress = "wordpress" // no mail plugin that works
)

// SiteMailOverview is how one site sends mail.
type SiteMailOverview struct {
	SiteID      string `json:"site_id"`
	Domain      string `json:"domain"`
	ServerName  string `json:"server_name,omitempty"`
	Environment string `json:"environment"`
	// SendsWith is SendsWithRouter, SendsWithWordPress or a mail plugin's
	// slug; "" when the site hasn't been read.
	SendsWith string `json:"sends_with"`
	// Provider delivers the default sender's mail, "" when it isn't known.
	Provider    string `json:"provider,omitempty"`
	DefaultFrom string `json:"default_from,omitempty"`
	// Blockers is why the site needs a manual move to the router.
	Blockers         []string             `json:"blockers,omitempty"`
	Problems         []string             `json:"problems,omitempty"`
	Notes            []string             `json:"notes,omitempty"`
	MailPlugins      []string             `json:"mail_plugins,omitempty"`
	TwoFactorPlugins []string             `json:"two_factor_plugins,omitempty"`
	Senders          []SiteMailSenderUse  `json:"senders,omitempty"`
	Router           *SiteMailRouterState `json:"router,omitempty"`
	Moved            *SiteMailRouter      `json:"moved,omitempty"`
	ReadAt           *time.Time           `json:"read_at"`
	Error            string               `json:"error,omitempty"`
}

// SiteMailRouterState is a site as the mail router has it.
type SiteMailRouterState struct {
	Domains     []string `json:"domains"`
	DefaultFrom string   `json:"default_from"`
	Policy      string   `json:"policy"`
	Environment string   `json:"environment"`
	HasKey      bool     `json:"has_key"`
	Disabled    bool     `json:"disabled"`
}

// SiteMailSenderUse is a sender found on a site, and what the router does
// with it (Sender* below; "" for a site that doesn't use the router).
type SiteMailSenderUse struct {
	Source  string `json:"source"`
	Address string `json:"address"`
	Outcome string `json:"outcome,omitempty"`
}

const (
	SenderKept     = "kept"     // an allowed domain
	SenderUnlisted = "unlisted" // not allowed, but sent as it is in log mode
	SenderDefault  = "default"  // WordPress's made-up address; the default is used
	SenderReplaced = "replaced" // the default is used, with this as Reply-To
	SenderRejected = "rejected" // refused by the site's policy
	SenderStaging  = "staging"  // the shared staging address is used
)
