package main

import (
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/JCO-Digital/jman/internal/ai"
	"github.com/JCO-Digital/jman/internal/ai/agents"
	"github.com/JCO-Digital/jman/internal/api"
	"github.com/JCO-Digital/jman/internal/backup"
	"github.com/JCO-Digital/jman/internal/config"
	"github.com/JCO-Digital/jman/internal/db"
	"github.com/JCO-Digital/jman/internal/incidentslack"
	"github.com/JCO-Digital/jman/internal/monitor"
	"github.com/JCO-Digital/jman/internal/paging"
	"github.com/JCO-Digital/jman/internal/refresh"
	"github.com/JCO-Digital/jman/internal/tasks"
	"github.com/JCO-Digital/jman/internal/updatejobs"
	"github.com/JCO-Digital/jman/internal/wpcli"
	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "jman-api",
	Short: "REST API server and admin tools for jman",
	Long: `jman-api serves cached jman data over a REST API with JWT authentication.

Run without a subcommand to start the API server.
Use subcommands (useradd, hashpw, totp-setup) to manage users and credentials.`,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		if err := config.Init(); err != nil {
			return err
		}
		if err := db.CheckSplitState(); err != nil {
			return err
		}
		if err := db.InitInventory(); err != nil {
			return err
		}
		// Cache sites' admin user IDs for WP-CLI calls in inventory.db.
		wpcli.AdminUsers = db.AdminUserCache{}
		return db.InitAPI()
	},
	RunE: runServe,
}

func runServe(cmd *cobra.Command, args []string) error {
	// Load users config (fatal if missing or invalid — authentication is mandatory).
	usersCfg, err := config.LoadUsersConfig(config.RunData.ConfigDir)
	if err != nil {
		return fmt.Errorf("failed to load users config: %w", err)
	}

	// A tier's id is what sites store, so refuse a siteTiers list that
	// doesn't give every tier a unique one.
	if _, err := api.SiteTiers(); err != nil {
		return fmt.Errorf("invalid siteTiers configuration: %w", err)
	}

	port := os.Getenv("JMAN_API_PORT")
	if port == "" {
		port = "8080"
	}

	mux := http.NewServeMux()

	// Register API routes from the internal/api package
	api.RegisterHandlers(mux, config.AppVersion, usersCfg, config.Cfg.BehindProxy)

	// Wrap mux with middleware
	handler := api.LoggingMiddleware(
		api.SecurityHeadersMiddleware(
			api.VersionMiddleware(config.AppVersion,
				api.CorsMiddleware(
					api.MaxBodyMiddleware(
						api.JsonMiddleware(api.ConditionalJSONMiddleware(mux)),
					),
				),
			),
		),
	)

	// Start the database backup scheduler
	backup.StartScheduler(cmd.Context())

	// Start the task scheduler
	tasks.StartScheduler(cmd.Context())

	// Start the data refresh scheduler (replaces the external `jman fetch` cron job)
	refresh.StartScheduler(cmd.Context())

	// Start the background update job runner (plugin and core updates)
	if err := updatejobs.Start(cmd.Context()); err != nil {
		return err
	}
	// Nightly core and plugin updates by each site's policies (off unless
	// nightlyCoreUpdates or nightlyPluginUpdates is set).
	updatejobs.StartNightly(cmd.Context())
	// Daily check of the sites on the mail router (off without
	// viestiRouterUrl and viestiRouterToken).
	updatejobs.StartMailCheck(cmd.Context())

	// Start the AI gateway (off unless aiEnabled is set)
	if err := ai.Start(cmd.Context(), agents.All()...); err != nil {
		return err
	}

	// Give incidents Slack channels (off without slackAppToken). A Slack
	// that can't be reached leaves incidents without channels rather than
	// keeping jman-api down.
	if err := incidentslack.Start(cmd.Context()); err != nil {
		log.Printf("Incident Slack channels are off: %v", err)
	}

	// On-call paging: simulated alerts only until the switch from
	// PagerDuty (docs/paging.md).
	paging.Start(cmd.Context())

	// Start the site-monitoring scheduler
	if !config.Cfg.MonitorDisabled {
		if err := monitor.StartScheduler(cmd.Context()); err != nil {
			return err
		}
	}

	// Move per-site acknowledgements of plugins to the allowlist.
	api.MovePluginPathAcks()
	// Put scan findings stored before security incidents existed in one.
	api.TriagePendingScanFindings()
	// Make backups that aren't code informational, as rule set 14 does.
	api.DowngradeMinorStrayFindings()
	// Remove snippets of findings triaged long ago, now and daily.
	api.StartScanRetention(cmd.Context())
	// Check every site's plugins for ones of unknown origin, now and daily.
	api.StartUnknownPluginSweep(cmd.Context())

	log.Printf("Starting jman-api (version: %s) on :%s", config.AppVersion, port)
	return http.ListenAndServe(":"+port, handler)
}

func main() {
	os.Exit(run())
}

// run executes the root command and returns the process exit code. Unlike
// calling os.Exit directly from main, this lets deferred cleanup (closing
// the database) run before the process exits on an error path.
func run() int {
	defer db.Close()
	if err := rootCmd.Execute(); err != nil {
		return 1
	}
	return 0
}
