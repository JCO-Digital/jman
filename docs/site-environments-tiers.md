# Site environments and tiers

Two ways to organize sites beyond their environment classification
(`production`, `staging`, `development`, `archived`).

## Environment links

A staging, development or archived site can be linked to the production
site it's a copy of (`site_production_link` in inventory.db). A site has at
most one production site; a production site can have any number of linked
sites. Links don't chain:

- the linked site must be staging, development or archived,
- the production site must be production and not linked itself,
- a site that others are linked to can't be linked.

`GET /api/sites` reports a linked site's `production_site_id`. Changing a
site's environment later doesn't remove its links; the web UI marks a link
whose environments no longer fit (e.g. a staging site made production) so
it can be fixed by hand. Deleting a site from the inventory removes the
links to and from it.

### In the web UI

A site's environment, its tier (production sites) and its links are
edited together in the **Edit environment** modal, opened from the site
detail's header. Nothing changes until Save. An environment change that the
links no longer fit unlinks them on save, and the modal says which: a
production site made staging loses its linked sites, a staging site made
unclassified its production site.

The site detail's **Environments** tab, shown only when the site has linked
environments, lists the production site and its linked sites, from either
side, with each one's server, WordPress and PHP version and last update.
Below it, **Version differences** compares WordPress core, PHP and every
plugin across them, production first: a newer version than production is
green, an older one amber, a missing plugin "—", and an inactive copy is
marked. "Only differences" (on by default) hides the rows that match
everywhere.

The modal suggests links for unlinked sites from the domains, and the
site's overview says when there's a suggestion:

| Linked site | Production site |
| --- | --- |
| `staging.example.com`, `www.dev.example.com` | `example.com` |
| `staging-example.com`, `example-dev.com` | `example.com` |
| `sitename.dev.bojaco.com`, `sitename.staging.bojaco.com` | every production site named `sitename`: `sitename.fi`, `www.sitename.com` |

Names match ignoring case and hyphens (`site-name.dev.bojaco.com` →
`sitename.fi`). When several production sites match, the modal offers each.

The sites list shows "staging of example.com" under a linked site's domain.

## Tiers

Production sites can have a service tier (`site_tier` in inventory.db).
Other sites report no tier, even one stored from when they were production;
the site detail of a linked site shows its production site's tier instead.

The tiers are configured in jman-api's `config.toml`:

```toml
[[siteTiers]]
id = 10
name = "Basic"

[[siteTiers]]
id = 20
name = "Standard"
```

Without `siteTiers`, the defaults are Basic (10), Standard (20), Premium (30),
Enterprise (40) and Internal (90) (`models.DefaultSiteTiers`).

- **The id is the tier.** Sites store it, and it ranks the tiers: a higher
  id is a higher tier. Code that behaves differently by tier compares ids
  against the constants in `internal/models/site_tier.go`
  (`site.Tier >= models.TierPremium`), never names.
- **Names are display only** and can be renamed freely.
- **Leave gaps** between ids, so a new tier can go between two others
  (e.g. 25 between Standard and Premium) without renumbering.
- **Don't reuse an id** for a different tier. A removed tier's id stays on
  its sites and shows as "Tier <id>" until they're given another.

jman-api refuses to start if a tier has a non-positive or duplicate id or
an empty name. `GET /api/site-tiers` serves the list to the UI.

Tiers are a label and a filter (the sites list's Tier column and filter,
the site detail badge), and they set a site's default nightly core update
policy: production sites below Standard (`site.Tier < models.TierStandard`)
update to the latest WordPress version every night, as staging and
development sites do (`models.DefaultCoreUpdatePolicy`; see "Nightly
updates" in `README_API.md`). The nightly plugin update policy defaults to
updating vulnerable plugins on every site for now
(`models.DefaultPluginUpdatePolicy`).

## WP_ENVIRONMENT_TYPE

jman sets each WordPress site's `WP_ENVIRONMENT_TYPE` in `wp-config.php`
to match its environment (`models.WPEnvironmentTypeFor`):

| Environment | `WP_ENVIRONMENT_TYPE` |
| --- | --- |
| production | `production` |
| staging | `staging` |
| development | `development` |
| archived | `staging` (WordPress has no archived type) |
| unclassified | left alone |

WordPress treats an unset or unknown value as `production`, so a
production site whose `wp-config.php` doesn't set it is left as it is.
`WP_DEBUG` isn't touched: WordPress turns it on for `development` only
when `wp-config.php` doesn't define it, and SpinupWP's does.

**jman-agent reads, a job writes.** The agent reports the value in
`wp-config.php` with the other wp-config flags (`wp_flags.wp_environment_type`
in `GET /api/sites`: `""` when unset, `null` when unknown). A value set by
an expression (`getenv(…)`, or one define per branch of an `if`) is
reported as `wp_environment_computed` and never changed. When the value
doesn't match, jman-api queues a `wp_environment` job
(`internal/updatejobs/wp_environment.go`), which runs
`wp config set WP_ENVIRONMENT_TYPE <type> --type=constant` over SSH, checks
that `wp_get_environment_type()` now returns it (otherwise it's probably
defined somewhere else too, and the job fails), stores the value and writes
a `config` ledger entry.

- **On a change.** Setting a site's environment (`PATCH
  /sites/{id}/environment`, or the inventory edit) queues the job at high
  priority straight away, unless the stored value already matches. This
  also covers sites without an agent.
- **On drift.** An agent report that doesn't match queues it at low
  priority, as `environment-sync`. That catches a staging site cloned
  from production, and sites the auto-classifier sorted. It isn't queued
  again while one for the same value is queued or running, for an hour
  after one finished (the report may predate it), or for a day after one
  failed.

The jobs show in the job list and on the site's update history. The
agent's next file scan reports the `wp-config.php` change as a
`config-change` finding, informational when nothing else in the file
changed (rule set 15; see `docs/malware-scanning.md`), so it doesn't open
a security incident. `wpEnvironmentSyncDisabled = true` in jman-api's
`config.toml` turns the sync off.
