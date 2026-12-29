package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/JCO-Digital/jman/internal/models"
	"github.com/JCO-Digital/jman/internal/search"
	"github.com/JCO-Digital/jman/internal/verb"
	"github.com/spf13/cobra"
)

var (
	mailJSON    bool
	mailDomains map[string]string
	mailDryRun  bool
	mailTestTo  string
	mailFrom    string
)

var mailCmd = &cobra.Command{
	Use:   "mail",
	Short: "See how sites send mail, and move it to the mail router.",
	Long:  "Shows how WordPress sites send mail, and moves it from their SMTP2GO and Mailgun plugins to the mail router. Only provision and rollback change a site.",
}

var mailReadCmd = &cobra.Command{
	Use:               "read <target>",
	Short:             "Read how target sites send mail.",
	Long:              "Reads the mail plugins, sender addresses and 2FA plugins of target sites, as jman-api jobs. It changes nothing on the sites, and provider keys are never read.",
	Args:              usageArgs,
	ValidArgsFunction: completeMailSites,
	RunE: func(cmd *cobra.Command, args []string) error {
		sites, _, err := promptSites(cmd, args[0], readOnly)
		if err != nil {
			return err
		}
		if len(sites) == 0 {
			fmt.Println("Operation cancelled or no sites matched.")
			return nil
		}
		c, err := apiClient()
		if err != nil {
			return err
		}
		ctx, stop := jobContext(cmd)
		defer stop()

		ids := make([]string, len(sites))
		for i, s := range sites {
			ids[i] = s.ID
		}
		var resp struct {
			Jobs []models.UpdateJob `json:"jobs"`
		}
		if err := c.Post(ctx, "/mail-inventory", map[string]any{"sites": ids}, &resp); err != nil {
			if fatal := fatalAPIError(err); fatal != nil {
				return fatal
			}
			return err
		}
		verb.Printf(verb.Normal, "Queued: read the mail setup of %d site(s)\n", len(resp.Jobs))
		return waitForJobs(ctx, c, resp.Jobs, sites, func(site models.CliSite, job models.UpdateJob) {
			if r, ok := firstResult(job); !ok || r.Status == models.UpdateFailed {
				verb.Printf(verb.Normal, "Error reading %s: %s\n", verb.Blue(site.Name), verb.Red(jobError(job, r)))
				return
			}
			verb.Printf(verb.Normal, "%s Read %s\n", verb.Green("✓"), verb.Blue(site.Name))
		})
	},
}

var mailListCmd = &cobra.Command{
	Use:   "list [target]",
	Short: "List how sites send mail.",
	Long: `Lists what "jman mail read" found, for all sites or those matching target.

Add the domains each provider has to see which sender domains are missing there. The files are mailctl's output:

  mailctl --json provider domains mailgun > mailgun.json
  mailctl --json provider domains smtp2go > smtp2go.json
  jman mail list --domains mailgun=mailgun.json,smtp2go=smtp2go.json`,
	Args:              usageArgs,
	ValidArgsFunction: completeMailSites,
	RunE: func(cmd *cobra.Command, args []string) error {
		verified, err := readProviderDomains(mailDomains)
		if err != nil {
			return err
		}
		c, err := apiClient()
		if err != nil {
			return err
		}
		var entries []models.SiteMailEntry
		if err := c.Get(cmd.Context(), "/mail-inventory", &entries); err != nil {
			return err
		}
		if len(args) > 0 {
			entries = filterMailEntries(entries, args[0])
		}
		if mailJSON {
			return printJSON(entries)
		}
		if len(entries) == 0 {
			fmt.Println("No sites matched.")
			return nil
		}
		return printMailEntries(os.Stdout, entries, verified)
	},
}

var mailCheckCmd = &cobra.Command{
	Use:   "check",
	Short: "List sites whose mail doesn't go through the mail router as it should.",
	Long:  `Compares the mail router's sites with jman and with what the latest read of each site found. jman-api does this every morning, after reading the sites again, and posts problems to Slack. After fixing a site, run "jman mail read" on it first.`,
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := apiClient()
		if err != nil {
			return err
		}
		var problems []models.SiteMailProblem
		if err := c.Get(cmd.Context(), "/mail-check", &problems); err != nil {
			return err
		}
		if len(problems) == 0 {
			fmt.Println("No problems found.")
			return nil
		}
		for _, p := range problems {
			fmt.Printf("%s: %s\n", p.Name, strings.Join(p.Problems, "; "))
		}
		return nil
	},
}

var mailProvisionCmd = &cobra.Command{
	Use:   "provision <target>",
	Short: "Move target sites' mail to the mail router.",
	Long: `Installs jcore-viesti on target sites, connects them to the mail router, sends a test mail and then deactivates their SMTP2GO or Mailgun plugin, as jman-api jobs.

The old plugin keeps sending until the test mail has gone through, and is activated again if a later step fails. After 3 failures in a row the remaining sites are skipped. It's safe to run again. Start with --dry-run, which changes nothing.`,
	Args:              usageArgs,
	ValidArgsFunction: completeMailSites,
	RunE: func(cmd *cobra.Command, args []string) error {
		if mailDryRun {
			return provisionMail(cmd, args[0], models.MailProvisionCheck, readOnly, "check")
		}
		return provisionMail(cmd, args[0], models.MailProvisionSwitch, changesSite, "move mail to the router on")
	},
}

var mailRollbackCmd = &cobra.Command{
	Use:               "rollback <target>",
	Short:             "Go back to the mail plugins target sites used before.",
	Long:              "Activates the mail plugins that \"jman mail provision\" deactivated on target sites and stops sending through the mail router.",
	Args:              usageArgs,
	ValidArgsFunction: completeMailSites,
	RunE: func(cmd *cobra.Command, args []string) error {
		return provisionMail(cmd, args[0], models.MailProvisionRollback, changesSite, "go back to the old mail plugin on")
	},
}

// provisionMail queues a mail_provision job for each target site and waits
// for them.
func provisionMail(cmd *cobra.Command, target, action string, access siteAccess, what string) error {
	sites, _, err := promptSites(cmd, target, access)
	if err != nil {
		return err
	}
	if len(sites) == 0 {
		fmt.Println("Operation cancelled or no sites matched.")
		return nil
	}
	c, err := apiClient()
	if err != nil {
		return err
	}
	ctx, stop := jobContext(cmd)
	defer stop()

	ids := make([]string, len(sites))
	for i, s := range sites {
		ids[i] = s.ID
	}
	body := map[string]any{"sites": ids, "action": action}
	if mailTestTo != "" && action == models.MailProvisionSwitch {
		body["test_to"] = mailTestTo
	}
	if mailFrom != "" && action != models.MailProvisionRollback {
		body["from"] = mailFrom
	}
	var resp struct {
		Jobs []models.UpdateJob `json:"jobs"`
	}
	if err := c.Post(ctx, "/mail-provision", body, &resp); err != nil {
		if fatal := fatalAPIError(err); fatal != nil {
			return fatal
		}
		return err
	}
	verb.Printf(verb.Normal, "Queued: %s %d site(s)\n", what, len(resp.Jobs))
	failed := 0
	err = waitForJobs(ctx, c, resp.Jobs, sites, func(site models.CliSite, job models.UpdateJob) {
		r, ok := firstResult(job)
		if !ok || r.Status == models.UpdateFailed {
			failed++
			verb.Printf(verb.Normal, "%s %s: %s\n", verb.Red("✗"), verb.Blue(site.Name), jobError(job, r))
			return
		}
		verb.Printf(verb.Normal, "%s %s: %s\n", verb.Green("✓"), verb.Blue(site.Name), r.Note)
	})
	if err == nil && failed > 0 {
		return fmt.Errorf("%d of %d site(s) failed", failed, len(resp.Jobs))
	}
	return err
}

func completeMailSites(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) == 0 {
		return getSiteCompletions()
	}
	return nil, cobra.ShellCompDirectiveNoFileComp
}

// filterMailEntries keeps the entries whose site matches target like other
// commands' targets do. Unlike those, it includes sites without WP-CLI.
func filterMailEntries(entries []models.SiteMailEntry, target string) []models.SiteMailEntry {
	sites := make([]models.CliSite, len(entries))
	for i, e := range entries {
		sites[i] = models.CliSite{ID: e.SiteID, Name: e.Domain, ServerName: e.ServerName}
	}
	keep := map[string]bool{}
	for _, s := range search.SearchSites(sites, target) {
		keep[s.ID] = true
	}
	return slices.DeleteFunc(entries, func(e models.SiteMailEntry) bool { return !keep[e.SiteID] })
}

// readProviderDomains reads the domain lists in files, by provider, and
// returns the providers where each domain is verified. It returns nil
// without files.
func readProviderDomains(files map[string]string) (map[string][]string, error) {
	if len(files) == 0 {
		return nil, nil
	}
	verified := map[string][]string{}
	for provider, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var domains []struct {
			Name     string `json:"name"`
			Verified bool   `json:"verified"`
		}
		if err := json.Unmarshal(data, &domains); err != nil {
			return nil, fmt.Errorf("%s is not a domain list from mailctl: %w", file, err)
		}
		for _, d := range domains {
			if d.Verified {
				name := strings.ToLower(d.Name)
				verified[name] = append(verified[name], provider)
				slices.Sort(verified[name])
			}
		}
	}
	return verified, nil
}

func printMailEntries(out io.Writer, entries []models.SiteMailEntry, verified map[string][]string) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SITE\tENV\tSENDS WITH\tSENDER DOMAINS\t2FA\tNOTES")
	read, manual := 0, 0
	for _, e := range entries {
		notes := slices.Clone(e.Notes)
		if e.Error != "" {
			notes = append([]string{"read failed: " + e.Error}, notes...)
		}
		if !e.CanWPCLI {
			manual++
			notes = append([]string{"no WP-CLI, needs manual setup"}, notes...)
		}
		plugins, domains, twoFactor := "?", "?", "?"
		if e.Mail != nil {
			read++
			plugins = orDash(e.MailPlugins)
			if len(e.MailPlugins) == 0 {
				plugins = "WordPress"
			}
			if e.Router != nil {
				plugins = "router"
				if len(e.MailPlugins) > 0 {
					notes = append([]string{"still has " + strings.Join(e.MailPlugins, ", ")}, notes...)
				}
			}
			twoFactor = orDash(e.TwoFactorPlugins)
			shown := slices.Clone(e.SenderDomains)
			if verified != nil {
				for i, d := range shown {
					where := "not verified"
					if len(verified[d]) > 0 {
						where = strings.Join(verified[d], "+")
					}
					shown[i] = d + " (" + where + ")"
				}
			}
			domains = orDash(shown)
		} else if e.Error == "" && e.CanWPCLI {
			notes = append(notes, "not read yet")
		}
		env := string(e.Environment)
		if env == "" {
			env = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", e.Domain, env, plugins, domains, twoFactor, strings.Join(notes, "; "))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "\n%d site(s), %d read, %d without WP-CLI.\n", len(entries), read, manual)
	return err
}

func orDash(list []string) string {
	if len(list) == 0 {
		return "-"
	}
	return strings.Join(list, ", ")
}

func init() {
	mailListCmd.Flags().BoolVar(&mailJSON, "json", false, "print JSON, with every sender address and setting")
	mailListCmd.Flags().StringToStringVar(&mailDomains, "domains", nil, "a provider's domain list from mailctl, as provider=file")
	mailProvisionCmd.Flags().BoolVar(&mailDryRun, "dry-run", false, "only show what would be done")
	mailProvisionCmd.Flags().StringVar(&mailTestTo, "test-to", "", "who gets the test mail (default: jman-api's viestiTestAddress)")
	mailProvisionCmd.Flags().StringVar(&mailFrom, "from", "", "the site's default sender address, instead of the one found on it (one site only)")
	mailCmd.AddCommand(mailReadCmd, mailListCmd, mailCheckCmd, mailProvisionCmd, mailRollbackCmd)
	rootCmd.AddCommand(mailCmd)
}
