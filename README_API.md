# jman-api

`jman-api` is the backend of jman: it keeps the SpinupWP, plugin and vulnerability data, runs plugin and core updates as jobs, monitors uptime, and serves all of it to the web UI and the `jman` CLI over a REST API.

All data endpoints require JWT authentication. The API will refuse to start unless a valid `users.toml` configuration file is present.

## Running the API

You can build and run the API using:

```bash
make build
JMAN_API_PORT=8080 ./bin/jman-api
```

The API listens on the port specified by the `JMAN_API_PORT` environment variable (default: `8080`).

## CLI Helpers

`jman-api` includes built-in subcommands for managing users and credentials. Run `jman-api --help` to see all available commands.

### `useradd` — Add a new user

Creates a new user entry in `users.toml`. Prompts for a password interactively (with echo disabled). If `users.toml` does not yet exist, a new file is created with a randomly generated JWT secret.

```bash
jman-api useradd --username admin --display-name "Admin User"
```

| Flag             | Required | Description                   |
| ---------------- | -------- | ----------------------------- |
| `--username`     | Yes      | Username for the new user     |
| `--display-name` | Yes      | Display name for the new user |
| `--level`        | No       | `basic` (default), `edit`, `admin` or `execute` |
| `--password-stdin` | No     | Read the password from the first line of stdin instead of prompting (for scripts) |

The command will:

1. Create `users.toml` with a generated JWT secret if it doesn't exist.
2. Reject duplicate usernames.
3. Prompt for the password twice (with confirmation).
4. Hash the password with bcrypt (cost factor 12).
5. Append the `[[users]]` entry and save with `0600` permissions.

### `hashpw` — Hash a password

A standalone utility that prompts for a password and prints the bcrypt hash to stdout. Useful for manually constructing or editing `users.toml` entries.

```bash
jman-api hashpw
```

### `agent-token` — Create a jman-agent token

Creates a token for a server's jman-agent, as the jman-ui Settings page does, and prints it to stdout once. The server is given by its UUID or exact name and must not be logical.

```bash
jman-api agent-token --server web-1 --description "provisioned by Ansible"
```

### `totp-setup` — Configure TOTP for a user

Generates a new TOTP secret for an existing user, prints the base32 secret and an `otpauth://` URI (suitable for QR code generation), and updates `users.toml`.

```bash
jman-api totp-setup --username admin
```

| Flag         | Required | Description                    |
| ------------ | -------- | ------------------------------ |
| `--username` | Yes      | Username to configure TOTP for |

The command will:

1. Load `users.toml` and find the specified user.
2. Warn and ask for confirmation if the user already has a TOTP secret.
3. Generate a new secret compatible with standard authenticator apps (Google Authenticator, Authy, etc.).
4. Print the base32 secret and `otpauth://` URI to stdout.
5. Save the updated `users.toml`.

Once configured, the user must provide a valid TOTP code at login. If the `totpSecret` field is empty or omitted, TOTP is not required for that user.

## Authentication Setup

### 1. Create `users.toml`

The quickest way to get started is with the `useradd` command:

```bash
jman-api useradd --username admin --display-name "Admin User"
```

This creates `~/.config/jman/users.toml` automatically. You can also create it manually with the following structure:

```toml
# Secret used to sign and verify JWT tokens.
# Generate with: openssl rand -hex 32
jwtSecret = "your_64_char_hex_string_here"

# Lifetime of the short-lived access token (JWT) in minutes (default: 15)
accessTokenLifetimeMinutes = 15

# How long a login session lasts without being used, in days (default: 30).
# Each refresh restarts this window.
refreshTokenLifetimeDays = 30

[[users]]
username = "admin"
passwordHash = "$2a$12$..."  # bcrypt hash
displayName = "Admin User"
totpSecret = ""              # empty = TOTP not required

[[users]]
username = "readonly"
passwordHash = "$2a$12$..."
displayName = "Read-Only User"
totpSecret = "JBSWY3DPEHPK3PXP"  # base32-encoded TOTP secret
```

### 2. Generate a JWT Secret

If you used `jman-api useradd` to create the first user, a JWT secret was generated automatically. To generate one manually:

```bash
openssl rand -hex 32
```

The secret must be at least 32 characters long.

### 3. Generate Password Hashes

The easiest way is with the built-in `hashpw` command:

```bash
jman-api hashpw
```

You can also use external tools. For example, with `htpasswd`:

```bash
htpasswd -nbBC 12 "" 'your_password' | cut -d: -f2
```

Or with Python:

```bash
python3 -c "import bcrypt; print(bcrypt.hashpw(b'your_password', bcrypt.gensalt(12)).decode())"
```

### 4. Set File Permissions

The `users.toml` file contains sensitive credentials. Files created by the CLI helpers already have `0600` permissions. If you created the file manually, restrict its permissions:

```bash
chmod 600 ~/.config/jman/users.toml
```

The API will log a warning at startup if permissions are more open than `0600`.

### 5. TOTP (Optional)

The easiest way to configure TOTP is with the built-in command:

```bash
jman-api totp-setup --username admin
```

This generates a secret, updates `users.toml`, and prints the base32 secret and `otpauth://` URI for your authenticator app.

If a user has a `totpSecret` configured, they must provide a valid TOTP code at login. If the `totpSecret` field is empty or omitted, TOTP is not required for that user.

## Authentication Endpoints

### `POST /api/auth/login`

Authenticate with username and password to receive a short-lived access token (JWT). The response also sets the refresh token as a `jman_refresh` cookie (`HttpOnly`, `Secure`, `SameSite=Strict`, `Path=/api/auth`).

**Request:**

```json
{
	"username": "admin",
	"password": "your_password",
	"totp": "123456"
}
```

The `totp` field is only required if the user has a `totpSecret` configured.

**Success Response (`200 OK`):**

```json
{
	"token": "eyJhbGciOiJIUzI1NiIs...",
	"expiresAt": "2025-01-16T14:30:00Z",
	"user": {
		"username": "admin",
		"displayName": "Admin User"
	}
}
```

**Error Responses:**

| Status | Condition                        | Body                                                    |
| ------ | -------------------------------- | ------------------------------------------------------- |
| 400    | Malformed JSON or missing fields | `{"error": "Invalid request body"}`                     |
| 401    | Wrong username or password       | `{"error": "Invalid credentials"}`                      |
| 401    | TOTP required but not provided   | `{"error": "TOTP code required"}`                       |
| 401    | TOTP code invalid                | `{"error": "Invalid TOTP code"}`                        |
| 429    | Too many failed attempts         | `{"error": "Too many login attempts, try again later"}` |

### `POST /api/auth/refresh`

Exchange the `jman_refresh` cookie for a new access token. No `Authorization` header is needed, so this works after the access token has expired. The refresh token is rotated: the response sets a new cookie, and the old one stops working. Presenting an already rotated refresh token more than 30 seconds after its rotation revokes the whole session, since it suggests the token was copied.

**Success Response (`200 OK`):**

```json
{
	"token": "eyJhbGciOiJIUzI1NiIs...",
	"expiresAt": "2025-01-17T14:30:00Z",
	"user": {
		"username": "admin",
		"displayName": "Admin User",
		"level": "admin"
	}
}
```

**Error Responses:** `401` with `Session expired` (missing, unknown or expired cookie), `Session revoked` (rotated token reused, or the user's password or 2FA changed) or `User no longer exists`. The cookie is cleared.

### `POST /api/auth/logout`

Ends the session named by the `jman_refresh` cookie and clears the cookie. Returns `204 No Content`. Access tokens already issued remain valid until they expire.

## Data Endpoints

All data endpoints require a valid JWT in the `Authorization` header:

```
Authorization: Bearer <token>
```

- `GET /api/plugins` — Returns all cached WordPress plugins across all sites.
- `GET /api/plugininfo` — Returns enriched information for all cached plugins (author, description, etc.).
- `GET /api/servers` — Returns cached SpinupWP servers.
- `GET /api/sites` — Returns cached SpinupWP sites.
- `POST /api/sites/batch` — Edit level. Creates up to 500 external sites from `{"sites": [...]}`, each entry shaped like the `POST /api/sites` body. Entries are created independently; the response lists the created sites in `created` and the skipped ones (missing or duplicate domain) in `errors`, each with its `index` in the request.
- `GET /api/vulns?plugin=<slug>` — Returns cached vulnerability data for a specific plugin.

### Ignore List Endpoints

- `GET /api/ignore?type=...` — Returns all ignore entries (optional filter by type).
- `POST /api/ignore` — Adds a new ignore entry. Requires JSON body: `{"type": "site", "target": "123", "reason": "...", "use_for_monitor": true, "use_for_vuln": true}`.
- `PATCH /api/ignore/{id}` — Updates an existing ignore entry.
- `DELETE /api/ignore/{id}` — Removes an ignore entry.

### jman CLI Endpoints

The jman CLI authenticates with a per-device token (`Authorization: Bearer jman_cli_…`) instead of a JWT. It is issued through the browser: `jman login` opens `<webUrl>/cli-login`, the logged-in user approves it, and the CLI exchanges the resulting one-time code (with a PKCE verifier) for the token. A CLI token has its user's current level, including the downgrade without 2FA, and expires after 90 days without use.

- `POST /api/cli/authorize` — Approves a CLI login for the logged-in web user and returns a one-time code. Web sessions only. Body: `{"challenge": "<S256 PKCE challenge>", "device_name": "..."}`.
- `POST /api/cli/token` — Public. Exchanges `{"code", "verifier"}` for a CLI token.
- `GET /api/cli/tokens` — The user's CLI tokens; `?all=true` lists everyone's (admin).
- `DELETE /api/cli/tokens/{id}` — Revokes one of the user's tokens (admins: anyone's).
- `DELETE /api/cli/token` — Revokes the token the request is made with (`jman logout`).
- `GET /api/cli/snapshot` — Servers, sites (with SSH details, core version and update locks), plugins and plugin names in one document, for the CLI's local copy. Supports `If-None-Match` and gzip. A manually added site replaces a SpinupWP site with the same domain.
- `POST /api/refresh` — Execute level. Refreshes servers and sites from SpinupWP and returns when done; a refresh that finished less than a minute ago is reused (`"skipped": true`).

Every response carries `X-Jman-Latest-CLI-Version` and, if configured, `X-Jman-Min-CLI-Version`. The CLI refuses to run below the minimum and suggests `jman update` when a newer release exists.

Related settings in jman-api's `config.toml`:

```toml
webUrl = "https://jman.example.com"  # the web UI's address, where CLI logins are approved (required for `jman login`)
minCliVersion = "6.12.0"             # oldest CLI allowed (optional)
latestCliVersion = "6.12.0"          # newest CLI release (optional, defaults to jman-api's version)
```

### Monitoring & Incident Endpoints

- `GET /api/monitor/history?hours=48` — Returns aggregated status history for all sites.
- `GET /api/monitor/status?domain=...` — Returns current status for a specific site (or all sites if domain is omitted).
- `GET /api/incidents?filter=active` — Returns open and acknowledged incidents with total count and active count (filters: `active`, `resolved`, `closed`, `history`, `all`). `?type=` picks `uptime` (the default), `security` or `all`; `active_by_type` splits the active count by type.
- `POST /api/incidents/{id}/acknowledge` — Acknowledges an active incident, notifies Slack, and cancels any pending/active PagerDuty alert.
- `POST /api/incidents/{id}/close` — Closes an incident manually and resets monitoring state for that domain. Closing a security incident closes its open findings (see File Scans in docs/API_SPECS.md).
- `POST /api/incidents/{id}/ignore` — Adds the site to the monitor ignore list, closes the incident, and cancels PagerDuty.

### On-call & Paging Endpoints

jman's own on-call and phone calls, replacing PagerDuty; until the switch only simulated alerts page (see `docs/paging.md`).

- `GET /api/oncall` — Who is on call now and the backup, the shifts of the next 6 weeks, the rotation, overrides and escalation policy, every user with whether they have a phone number, and your own number.
- `PUT /api/oncall/phone` — Sets your phone number (`{"phone": "+358401234567"}`, E.164; `""` removes it). The generic settings routes refuse the `oncall_phone` key.
- `POST /api/oncall/test-call` — Calls your own number to check it (one a minute).
- `POST /api/oncall/overrides`, `DELETE /api/oncall/overrides/{id}` — Someone else on call from `starts_at` to `ends_at` (edit level).
- `PUT /api/oncall/rotation`, `PUT /api/oncall/policy` — The rotation and the escalation policy (admin).
- `POST /api/paging/simulate` — Pages a simulated alert (`kind` uptime, security or alert; `subject`; optional `summary`, read aloud) through the real rotation and policy, with real calls (admin).
- `GET /api/paging/pages`, `GET /api/paging/pages/{id}` — Simulated pages, one with its calls; `POST /api/paging/pages/{id}/ack` and `/resolve` act on one as the alert would (admin).
- `POST /api/paging/notifications/{id}/keypress` — With the fake caller, presses 1 (`{"digit":"1"}`) or nothing on a call (admin).

**Authentication error responses:**

| Status | Condition         | Body                                   |
| ------ | ----------------- | -------------------------------------- |
| 401    | No token provided | `{"error": "Authentication required"}` |
| 401    | Invalid token     | `{"error": "Invalid token"}`           |
| 401    | Expired token     | `{"error": "Token expired"}`           |

## Public Endpoints

These endpoints do not require authentication:

- `GET /api/health` — API health status, version and `webUrl`.

Every response also carries the running version in an `X-Jman-Version` header. The web UI reloads itself when it changes, so open tabs pick up a new deploy.
- `POST /api/auth/login` — Authentication.
- `POST /api/auth/refresh` — Authenticated by the refresh token cookie.
- `POST /api/auth/logout` — Ends the session in the refresh token cookie.
- `POST /api/paging/sinch/callback` — Sinch Voice API callbacks (a call's keypress and its end), checked against Sinch's signature with `sinchApplicationSecret`.

## Usage Example

```bash
# 1. Login to get a token; the refresh token cookie goes into cookies.txt
TOKEN=$(curl -s -c cookies.txt -X POST https://jman.example.com/api/auth/login \
  -H "Content-Type: application/json" \
  -d '{"username":"admin","password":"your_password"}' \
  | jq -r '.token')

# 2. Use the token to access protected endpoints
curl -s https://jman.example.com/api/servers \
  -H "Authorization: Bearer $TOKEN" | jq .

# 3. Get a new access token with the (rotated) refresh token cookie
NEW_TOKEN=$(curl -s -b cookies.txt -c cookies.txt -X POST https://jman.example.com/api/auth/refresh \
  | jq -r '.token')
```

## Rate Limiting

The login endpoint is rate-limited to prevent brute-force attacks:

- **Limit:** 5 failed attempts per username within a 15-minute window.
- **Lockout:** After 5 failures, the username is locked out for 15 minutes.
- **Reset:** A successful login resets the failure counter.

## Data Refresh

`jman-api` refreshes its own cached data in the background — it no longer depends on an
external `jman fetch` cron job. Two independent schedulers run inside the API process:

- A **fast tick** (default every 5 minutes) refreshes the SpinupWP servers/sites cache.
- A **slow tick** (default every 30 minutes) refreshes installed plugins, plugin metadata,
  plugin vulnerabilities, and WordPress core versions/vulnerabilities — the more expensive
  work, since it fans out over SSH/wp-cli to every managed site. On success, it syncs
  vulnerability exposures (one per site running a vulnerable plugin or core version, see
  `GET /vulns/exposures` in `docs/API_SPECS.md`) and posts one-off Slack alerts
  (`slackChannel`), for plugins and WordPress core:
  - a **new plugin vulnerability** with CVSS >= `cvssThreshold`, listing the sites it is
    on. One that lifts a mute is alerted whatever its score, with the site marked "mute
    lifted".
  - **new WordPress core vulnerabilities**, whatever their scores (the core feed scores
    few of them), one message per core version: how many, the highest CVSS and how many
    need no login, the most serious five, and the sites running it with their update.
  - **newly affected sites**: an already alerted vulnerability with CVSS >= `cvssThreshold`
    reaching another site (the plugin was installed or downgraded there), one message per
    plugin or core version.

  Alerts are tracked per vulnerability (`vuln_alerts`) and per site (`vuln_alert_sites`).
  A site's records are forgotten a day after it stops being affected, so a later reinstall
  or downgrade is alerted again. On the first run after upgrading, existing exposures are
  recorded without alerting.

If you have an external cron or systemd-timer job running `jman fetch` or
`jman vuln sites --slack` against this host, remove it: `jman-api` refreshes the data
itself, and current `jman` versions no longer have either. There is no daily per-site
vulnerability report any more, and no vulnerability Tasks are created automatically.

Configuration (in `config.toml` or as `JMAN_*` environment variables):

| Key                   | Env var                    | Default | Description                      |
| --------------------- | -------------------------- | ------- | -------------------------------- |
| `refreshDisabled`     | `JMAN_REFRESHDISABLED`     | `false` | Disable both refresh schedulers. |
| `refreshFastInterval` | `JMAN_REFRESHFASTINTERVAL` | `5`     | Fast-tick interval, in minutes.  |
| `refreshSlowInterval` | `JMAN_REFRESHSLOWINTERVAL` | `30`    | Slow-tick interval, in minutes.  |
| `vulnDueCriticalDays` | `JMAN_VULNDUECRITICALDAYS` | `2`     | Days before a fix-available exposure with CVSS ≥ 9 is overdue. |
| `vulnDueHighDays`     | `JMAN_VULNDUEHIGHDAYS`     | `7`     | Same, for CVSS ≥ 7. |
| `vulnDueMediumDays`   | `JMAN_VULNDUEMEDIUMDAYS`   | `14`    | Same, for CVSS ≥ 4 and unscored. |
| `vulnDueLowDays`      | `JMAN_VULNDUELOWDAYS`      | `30`    | Same, for CVSS < 4. |

### Agent collection

On servers running `jman-agent`, the agent collects each WordPress site's plugins and core
version itself, running wp-cli locally as the site's owner (see
[README_AGENT.md](README_AGENT.md#wordpress-data)). Once the agent has collected a site,
the slow tick no longer reaches it over SSH; jobs, "Check for updates" and the refresh after
an update still use SSH. A site the agent hasn't collected yet (an older agent, or a failure
on the first attempt) stays on the SSH refresh.

Whichever way a site's plugins and core version are read, jman compares them with what it
knew and records changes it didn't make itself (updates in wp-admin, WordPress
auto-updates, installs, removals, activations and deactivations, and major core changes) in
the site's update ledger with the status `detected`. Must-use plugins, drop-ins and minor
core changes are left out, and a read that suddenly lacks most of a site's plugins is only
believed once it's seen twice.

Agent health is checked every 5 minutes and reported to Slack (`slackMonitorChannel`, or
`slackChannel`): once when an agent stops calling in, once when a site's WordPress data
hasn't been collected for a while (sites that went stale together share one message), with
a daily reminder while it lasts and a message when it recovers.

| Key                       | Env var                        | Default | Description                                                                                       |
| ------------------------- | ------------------------------ | ------- | ------------------------------------------------------------------------------------------------- |
| `agentWpDataInterval`     | `JMAN_AGENTWPDATAINTERVAL`     | `60`    | How often agents collect each site's plugins and core, in minutes. Negative turns it off.         |
| `agentScanInterval`       | `JMAN_AGENTSCANINTERVAL`       | `60`    | How often agents scan each site's files for signs of compromise, in minutes. Negative turns it off. |
| `agentContentScanInterval` | `JMAN_AGENTCONTENTSCANINTERVAL` | `1440` | How often a site's scan searches all its PHP files for malicious code, in minutes. Daily or rarer scans run between midnight and 06:00 server time. Negative turns it off. |
| `agentTruncatedCoreCleanupDisabled` | `JMAN_AGENTTRUNCATEDCORECLEANUPDISABLED` | `false` | Stops jman-agent removing the core files a site has left under cut-short names (`core-truncated`) once its core is whole again. |
| `scanSlackSeverity`       | `JMAN_SCANSLACKSEVERITY`       | `high`  | Lowest scan finding severity that alerts in Slack (`low`, `medium`, `high`, `critical` or `off`). |
| `scanPagerDutySeverity`   | `JMAN_SCANPAGERDUTYSEVERITY`   | `critical` | Lowest scan finding severity that pages in PagerDuty, or `off`.                                |
| `slackSecurityChannel`    | `JMAN_SLACKSECURITYCHANNEL`    |         | Slack channel for security alerts. Defaults to `slackChannel`, where vulnerability reports go.                             |
| `scanSnippetRetentionDays` | `JMAN_SCANSNIPPETRETENTIONDAYS` | `90` | Days a scan finding keeps its snippet and detail after it was closed, allowlisted or acknowledged. Negative keeps them. |
| `trustedAdminDomains`     |                                |         | Email domains (e.g. `["jco.fi"]`) whose administrators added outside jman are medium (no Slack alert) rather than high. |
| `agentServerStaleMinutes` | `JMAN_AGENTSERVERSTALEMINUTES` | `30`    | Warn when a server's agent hasn't called in for this long.                                        |
| `agentSiteStaleMinutes`   | `JMAN_AGENTSITESTALEMINUTES`   | `180`   | Warn when an agent site's WordPress data hasn't been collected successfully for this long.        |

For an ad-hoc refresh of servers and sites, use `jman refresh` (execute level) or the
SpinupWP sync in the web UI.

## Plugin Management and Core Updates

Plugin updates, plugin activation, deactivation, deletion and installs, and WordPress core updates run as background jobs inside jman-api. The web UI polls `GET /api/update-jobs` while any job is queued or running and shows them in its task list.

- `POST /api/plugin-update-jobs` with `{"jobs": [{"site_id": "<uuid>", "plugins": ["akismet"]}]}` queues plugin updates, one job per site. Each job updates all of its plugins in a single `wp plugin update` call.
- `POST /api/sites/{id}/core-update` with `{"target": "minor"|"major"}` queues a core update and returns `202` with the job. It returns `409` if a core update is already queued or running for the site. When the job finishes, its `core` field holds the refreshed core version state.
- `GET /api/update-jobs` lists queued and running jobs of both kinds (`kind`: `plugins` or `core`), plus jobs that finished in the last 10 minutes. `GET /api/update-jobs/{id}` returns one job. `GET /api/plugin-update-jobs[/{id}]` is kept as an alias.
- `POST /api/sites/{id}/plugin-actions` with `{"action": "activate"|"deactivate"|"delete"|"uninstall", "plugins": ["akismet"]}` queues a plugin management job and returns `202`. `delete` removes the plugin's files only; `uninstall` runs its uninstall routine, which usually also removes its settings and data. Active plugins must be deactivated before they're deleted or uninstalled. Must-use plugins and drop-ins can't be managed.
- `POST /api/sites/{id}/plugin-install` queues installing one plugin and returns `202`. Send `{"source": "<slug or https ZIP URL>", "activate": true}` as JSON, or upload a ZIP (up to 64 MB) as `multipart/form-data` with fields `file` and `activate`. Uploaded ZIPs are copied to the site's server over SSH (to `/tmp`, or on WP Engine, where each connection has its own `/tmp`, to the site's directory under a random name) and removed afterwards. A slug that's already installed returns `409`.
- `GET /api/sites/{id}/plugins` returns a site's cached plugins. `GET /api/sites/{id}/plugin-updates` checks the site live and refreshes that cache.
- Up to four sites update at once, and a site never has two jobs running.
- Each finished job writes one entry to the site's update ledger, with one of these statuses:
  - `full`: the site was brought up to date. Every update succeeded and no plugin updates are left.
  - `vuln`: the job updated vulnerable plugins, and no plugin with an update left is vulnerable (ignored vulnerabilities don't count), but other updates remain.
  - `partial`: the requested updates succeeded but updates remain, or a plugin action worked for only some of its plugins.
  - `failed`: nothing in the job succeeded (for updates: any plugin failed).
  - `activated`, `deactivated`, `deleted` (deleting files or a full uninstall; the entry's data says which), `installed`: a plugin action that worked for every plugin.
  - Core updates keep their existing statuses: `full` when updated, `partial` when already at the latest version, `failed` on error.
- A site's `last_update` (in `GET /api/sites`) is its latest ledger entry that isn't a plugin action, so activating or installing a plugin doesn't count as updating the site.
- Jobs are stored in `api.db`, so they survive page reloads. If jman-api restarts mid-update, the running job is marked interrupted and still-queued jobs run again.

### Nightly updates

With `nightlyCoreUpdates` on, jman-api updates WordPress core once a night, as each site's policy says:

| Policy       | Nightly update                                                                                                        |
| ------------ | --------------------------------------------------------------------------------------------------------------------- |
| `vuln_minor` | To the latest minor version, when the site has an open core exposure (Monitoring → Vulnerabilities) that isn't muted. |
| `minor`      | To the latest minor version.                                                                                          |
| `major`      | To the latest version, major or minor.                                                                                |

- The default is `major` for staging and development sites and for production sites on a tier below Standard (20), and `vuln_minor` for the rest: higher tiers, production sites without a tier, and archived sites. The WordPress Core card on the site's page shows it and sets an override for the site (`PUT /api/sites/{id}/core-update-policy`).
- Under `vuln_minor`, muting the exposure keeps the site out, and a site with only a major update waits for someone to update it.
- At the start hour (server local time), jman-api queues a core update job for each site with an update to make, the same job as `POST /api/sites/{id}/core-update` with `{"target": "minor"}` or `{"target": "major"}`, with `nightly` as its user in the job list and the update ledger. An update-locked site is held to minor updates under `major`, and left alone when it only has a major one: the nightly run never overrides a lock. Sites with a core update already queued or running are skipped.

With `nightlyPluginUpdates` on, the same run updates plugins, as each site's plugin policy says:

| Policy | Nightly update                                                                                                   |
| ------ | ---------------------------------------------------------------------------------------------------------------- |
| `none` | None.                                                                                                            |
| `vuln` | The plugins with an update and an open exposure (Monitoring → Vulnerabilities) that isn't muted.                 |
| `all`  | Every plugin with an update. Update-locked plugins are left out unless they are vulnerable, as under `vuln`.      |

- The default is `vuln` for every site (`models.DefaultPluginUpdatePolicy`). The Installed Plugins card on the site's page shows it and sets an override for the site (`PUT /api/sites/{id}/plugin-update-policy`).
- Each site gets one plugin update job (more past 50 plugins), the same job as "Update vulnerable" queues, with `nightly` as its user. Which plugins have an update comes from the cached plugin list; updates the site can't take (they need a newer WordPress or PHP) are left out, and plugins with a job already queued or running are skipped. The job never sets `allow_major`, so an update-locked plugin only gets a fix release.

Both:

- Run once a night. If jman-api was down at the start hour, they run later, up to three hours after it.
- Post a summary to `slackChannel` when their jobs have finished, one for core and one for plugins: what was updated (with old and new version), failed, held back or already up to date. Nothing is posted on a night with nothing to update.

| Key                     | Env var                      | Default | Description                                                   |
| ----------------------- | ---------------------------- | ------- | ------------------------------------------------------------- |
| `nightlyCoreUpdates`    | `JMAN_NIGHTLYCOREUPDATES`    | `false` | Turn the nightly core update on.                              |
| `nightlyPluginUpdates`  | `JMAN_NIGHTLYPLUGINUPDATES`  | `false` | Turn the nightly plugin update on.                            |
| `nightlyCoreUpdateHour` | `JMAN_NIGHTLYCOREUPDATEHOUR` | `3`     | The hour (0–23, server local time) the nightly run starts at. |

`make local-dev` leaves both off, as they would update the deliberately outdated WordPress and plugins of the test sites. To try them there, add `nightlyCoreUpdates = true` and/or `nightlyPluginUpdates = true`, and `nightlyCoreUpdateHour = <the current hour>`, to `.local-dev.toml` and restart.

## Slow SSH Hosts

For hosts that are slow over SSH, such as WP Engine, see [docs/slow-ssh-hosts.md](docs/slow-ssh-hosts.md). It covers SSH connection reuse, per-host WP-CLI timeouts, and what jman reports when an update fails.

## Site Monitoring & Incident Management

`jman-api` runs the automated uptime-monitoring scheduler in-process.

- **Downtime Detection**: Performs HTTP health checks against cached WordPress sites. When a site fails multiple consecutive checks, it transitions to Alert Mode.
- **Incident Creation**: Creates an incident record in the database and sends an immediate Slack alert.
- **Acknowledgment**: Any authenticated user can acknowledge the incident via the web UI. Acknowledging posts an audit note to Slack and cancels/suppresses PagerDuty alerting.
- **PagerDuty Escalation**: If an outage remains unacknowledged and open after 10 minutes (configurable via `pagerdutyEscalationMinutes`), a critical incident is sent to PagerDuty to page the on-call person.
- **Recovery**: When the site comes back up, `jman-api` automatically marks the incident resolved, notifies Slack, and resolves PagerDuty.
- **jman's own network problems**: When sites on 5 or more different addresses all fail to connect (timeouts, refused connections, DNS errors) within 5 minutes, the problem is taken to be jman's own network or its provider's, not the sites'. One Slack message says so, and while it lasts those connection failures don't count towards any site's outage: no per-site down alerts, incidents or PagerDuty, and they're left out of the uptime history. Sites that answer with an HTTP error are still alerted on. A second message follows when jman can connect again. After 30 minutes failures count again, so a real outage of many servers is still alerted on. Sites on one server share an address, so a server going down is alerted on as before.
- **Disabling**: Set `monitorDisabled = true` (or `JMAN_MONITORDISABLED=true`) in config if you wish to disable uptime checks.

## Security Notes

- The API does not handle TLS directly. It should be run behind a reverse proxy (nginx, Caddy, etc.) that terminates TLS.
- Passwords are never stored or logged in plaintext — only bcrypt hashes.
- Error messages for wrong username vs. wrong password are intentionally identical to prevent user enumeration.
- JWT tokens are signed with HS256 (HMAC-SHA256) using the `jwtSecret` from `users.toml`.
- Access tokens are stateless and short-lived (default: 15 minutes). The web UI keeps them in memory only.
- Refresh tokens are random, stored only as SHA-256 hashes in `api.db`, and rotated on every use. Logging out, changing a password, or changing 2FA revokes them.
- The refresh token cookie is `Secure`, so the web UI must be served over HTTPS (or `localhost`). If the web UI runs on a different origin than the API, list that origin explicitly in `allowedOrigins`; a `*` wildcard can't carry cookies.
