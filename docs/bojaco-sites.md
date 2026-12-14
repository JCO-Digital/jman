# Sites on our own app servers (bojaco provider)

Besides SpinupWP, jman-api syncs the WordPress sites on our own app servers.
They are defined in bojaco-edge (`ansible/group_vars/all/sites.yml`, sites
with `server:`), which provisions them and publishes a site list on the edge.
jman reads that list on every servers/sites refresh (the scheduler's fast
tick, `POST /api/refresh`, "Sync now" in Site Management) and syncs it into
the `servers` and `sites` tables with provider `bojaco`.

bojaco-edge is the only place sites are added, changed and removed. jman
owns everything about managing them: environment, tier, update policies,
organizations, notes.

## Configuration (jman-api)

```toml
bojacoSitesUrl = "https://edge.bojaco.com/jman/sites.json"
bojacoSitesToken = "..."   # in bojaco-edge: tofu output -raw jman_sites_token
```

Or `JMAN_BOJACOSITESURL` and `JMAN_BOJACOSITESTOKEN`. Without a URL the
provider is off. The edge only serves the list to jman's IP addresses
(`jman_ips` in bojaco-edge) with the token, and answers 404 to anything else,
so a 404 means a wrong token, URL or source address.

## The list

```json
{
  "version": 1,
  "servers": [{"key": "app-01", "name": "edge-app-01", "ipv4": "5.222.62.67", "private_ip": "10.20.2.10", "ssh_port": 22}],
  "sites": [{
    "id": "wppilot", "server": "app-01",
    "domain": "wp-pilot.dev.bojaco.com", "additional_domains": [],
    "php_version": "8.4", "is_wordpress": true, "maintenance": false,
    "ssh_host": "5.222.62.67", "ssh_port": 22, "ssh_user": "wppilot",
    "home": "/sites/wp-pilot.dev.bojaco.com", "site_path": "files",
    "moved_from_spinupwp": null
  }]
}
```

`internal/fetch/bojaco` refuses a list of another version, or one that
doesn't hold together (a site on a server the list doesn't have, a site
twice, no SSH user, ...): a site missing from the list would be removed.

## What the sync does (`db.SyncBojacoIntoInventory`)

- **Servers**: provider `bojaco`, UUIDv5 of the key (`utils.BojacoServerUUID`),
  `provider_server_id` the key, the public IPv4 as `ip_address`.
- **Sites**: provider `bojaco`, `provider_site_id` the site's `id` (its name
  in sites.yml, which never changes), UUIDv5 of it (`utils.BojacoSiteUUID`).
  `connection_type` `ssh`, no agent; WP-CLI as the site user over SSH,
  `site_path` relative to the home. Status `active`.
- **Environment**: the `environment` column is only the fallback (inferred
  from the domain, else production); a dev or staging domain is
  auto-classified in `site_environment` like a new SpinupWP site.
- **Removed**: a bojaco site the list no longer has is marked `removed`
  (`db.SiteStatusRemoved`), as SpinupWP sites are. It drops out of
  `/api/sites`, the CLI, the agent manifest and monitoring (its checks are
  orphaned), and keeps what api.db links to it. A site listed again is
  active again. An empty list removes nothing. Servers are never removed.
- **Read-only**: like SpinupWP's, bojaco sites and servers can't be changed
  or deleted through `PUT`/`DELETE /api/sites/{id}` or `DELETE
  /api/servers/{id}` (409). Environment, tier and policies have their own
  endpoints and work as for any site.

## Sites moved from SpinupWP

A site moved to our servers has `moved_from_spinupwp` set to its SpinupWP
site ID. It then keeps the SpinupWP site's UUID (`db.BojacoSiteUUID`), so
jman keeps the site it already has, with its history, organization, notes
and checks, and only its provider and SSH details change. While SpinupWP
still lists the old site, the SpinupWP sync leaves that row alone
(`takenOverSpinupWPSites`), and the snapshot shows only the bojaco one.

Without `moved_from_spinupwp`, a move is a new site in jman, and the old one
is marked removed once it's deleted in SpinupWP.
