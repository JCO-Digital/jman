package updatejobs

import (
	"slices"
	"strings"

	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/viesti"
)

// listMailRouterDomains is a seam for tests.
var listMailRouterDomains = func() ([]viesti.Domain, error) {
	c, err := viesti.FromConfig()
	if err != nil {
		return nil, err
	}
	return c.Domains()
}

// MailOverview returns how every live WordPress site sends mail, or only
// siteID when it isn't "". It asks the router, but uses each site's latest
// read. Without the router it returns what jman knows, and why.
func MailOverview(siteID string) (*models.MailOverview, error) {
	out := &models.MailOverview{Domains: []models.MailRouterDomain{}, Sites: []models.SiteMailOverview{}, Problems: []models.SiteMailProblem{}}
	listed, routerErr := listMailRouterSites()
	var domains []viesti.Domain
	if routerErr == nil {
		domains, routerErr = listMailRouterDomains()
	}
	if routerErr != nil {
		out.RouterError = routerErr.Error()
		listed, domains = nil, nil
	}
	state, err := newMailState(listed)
	if err != nil {
		return nil, err
	}

	for _, d := range domains {
		entry := models.MailRouterDomain{Domain: d.Domain, Provider: d.Provider, Active: d.Active, Verified: d.Verified, Shared: d.Shared}
		for _, r := range state.router {
			if slices.Contains(r.Domains, d.Domain) {
				entry.Sites++
			}
		}
		out.Domains = append(out.Domains, entry)
	}
	slices.SortFunc(out.Domains, func(a, b models.MailRouterDomain) int { return strings.Compare(a.Domain, b.Domain) })

	if routerErr == nil && siteID == "" {
		out.Problems = append(out.Problems, state.problems()...)
	}
	for id := range state.sites {
		if siteID == "" || id == siteID {
			out.Sites = append(out.Sites, state.overview(id, domains, routerErr == nil))
		}
	}
	slices.SortFunc(out.Sites, func(a, b models.SiteMailOverview) int { return strings.Compare(a.Domain, b.Domain) })
	return out, nil
}

// overview describes one live site. Without the router's answer
// (routerKnown false) it reports no problems, since every site would seem to
// be missing there.
func (s *mailState) overview(id string, domains []viesti.Domain, routerKnown bool) models.SiteMailOverview {
	site, record := s.sites[id], s.mail[id]
	o := models.SiteMailOverview{
		SiteID: id, Domain: site.Domain, ServerName: site.ServerName, Environment: s.environment(id),
		ReadAt: record.ReadAt, Error: record.Error,
	}
	if m, ok := s.moved[id]; ok {
		o.Moved = &m
	}
	reg, registered := s.router[id]
	if registered {
		o.Router = &models.SiteMailRouterState{Domains: reg.Domains, DefaultFrom: reg.DefaultFrom, Policy: reg.Policy,
			Environment: reg.Environment, HasKey: reg.HasKey, Disabled: reg.Disabled}
	}
	if routerKnown {
		o.Problems = s.siteProblems(id)
	}
	var mail models.SiteMail
	if record.Mail != nil {
		mail = *record.Mail
		o.MailPlugins, o.TwoFactorPlugins, o.Notes = mail.MailPlugins(), mail.TwoFactorPlugins(), mail.Notes()
	}

	if s.usesRouter(id) {
		o.SendsWith = models.SendsWithRouter
		if registered {
			o.DefaultFrom = reg.DefaultFrom
			from := models.SiteMailSender{Address: reg.DefaultFrom}.Domain()
			for _, d := range domains {
				if d.Domain == from {
					o.Provider = d.Provider
				}
			}
		}
	} else {
		if record.Mail != nil {
			o.SendsWith = sendsWith(mail)
			o.DefaultFrom = mail.DefaultFrom().Sender()
			if slices.Contains(replaceableMailPlugins, o.SendsWith) {
				o.Provider = o.SendsWith // named after the service
			}
		}
		o.Blockers = mailMoveBlockers(site, mail)
	}

	seen := map[models.SiteMailSenderUse]bool{}
	for _, b := range mail.Blogs {
		for _, sender := range b.Senders {
			use := models.SiteMailSenderUse{Source: sender.Source, Address: sender.Address}
			if o.SendsWith == models.SendsWithRouter && registered {
				use.Outcome = senderOutcome(sender, reg, domains)
			}
			if !seen[use] {
				seen[use] = true
				o.Senders = append(o.Senders, use)
			}
		}
	}
	return o
}

// sendsWith returns the mail plugin that sends the site's mail. One that is
// turned off leaves it to WordPress.
func sendsWith(mail models.SiteMail) string {
	for _, p := range mail.MailPlugins() {
		off := false
		for _, b := range mail.Blogs {
			for _, m := range b.Mailers {
				off = off || m.Plugin == p && !m.Enabled
			}
		}
		if !off {
			return p
		}
	}
	return models.SendsWithWordPress
}

// mailMoveBlockers is why the site can't be moved with "jman mail provision",
// apart from a missing environment, which is easy to set. mail is empty for a
// site that wasn't read.
func mailMoveBlockers(site models.ManagedSite, mail models.SiteMail) []string {
	var list []string
	if !site.CanWPCLI {
		list = append(list, "no WP-CLI access")
	}
	if mail.Multisite {
		list = append(list, "multisite network")
	}
	for _, p := range mail.MailPlugins() {
		if !slices.Contains(replaceableMailPlugins, p) {
			list = append(list, p+" isn't replaced by jman")
		}
	}
	return list
}

// senderOutcome is what the router does with mail from a sender. It follows
// the rules in viesti-router (internal/policy).
func senderOutcome(sender models.SiteMailSender, reg viesti.Site, domains []viesti.Domain) string {
	domain := sender.Domain() // "" when a form's visitor fills it in
	switch {
	case reg.Environment != string(models.SiteEnvironmentProduction):
		return models.SenderStaging
	case sender.Source == "wordpress" && reg.DefaultFrom != "":
		return models.SenderDefault
	case domain != "" && (slices.Contains(reg.Domains, domain) || slices.ContainsFunc(domains, func(d viesti.Domain) bool { return d.Domain == domain && d.Shared })):
		return models.SenderKept
	case reg.Policy == "reject":
		return models.SenderRejected
	case reg.Policy == viesti.PolicyLog && slices.ContainsFunc(domains, func(d viesti.Domain) bool { return d.Domain == domain && d.Active }):
		return models.SenderUnlisted
	}
	return models.SenderReplaced
}
