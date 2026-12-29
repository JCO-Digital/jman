# jman-agent

`jman-agent` is a lightweight sidecar service that runs directly on each server managed by `jman`. It collects data that can't be pulled from SpinupWP or over SSH — per-site disk usage, whether a site is running WordPress Multisite, whether `DISALLOW_FILE_MODS` is set, and hourly visitor traffic from access logs — plus each WordPress site's plugins and core version, which `jman-api` would otherwise read over SSH, and pushes it to `jman-api` on a schedule.

Unlike `jman-api` and `jman-monitor`, `jman-agent` does **not** need `jman` installed alongside it. It runs standalone, on the managed server itself, with only a small config file and its own binary.

## How it Works

On each collection cycle, `jman-agent`:

1. Calls `GET /api/agent/manifest` on `jman-api` (authenticated with its own per-server token) to find out which sites live on this server and where.
2. Collects, locally and without SSH:
   - **Disk usage** per site, via `du -sb` (falling back to a manual directory walk if `du` isn't available), at most once an hour.
   - **WordPress flags** per site, by reading `wp-config.php` directly for the `MULTISITE` and `DISALLOW_FILE_MODS` constants.
   - **Visitor traffic** per site, by tailing its nginx access logs — see [Visitor Traffic Analytics](#visitor-traffic-analytics) below.
   - **WordPress data** (installed plugins, core version and available updates) per WordPress site, with wp-cli run as the site's owner, about once an hour — see [WordPress Data](#wordpress-data) below.
3. Sends everything back in one batched `POST /api/agent/report` request.

It also checks for and installs its own updates on a schedule — see [Self-Updating](#self-updating) below.

## Installation

### Option A: Download a prebuilt binary (recommended)

1. Open the latest release page: https://github.com/JCO-Digital/jman/releases/latest
2. Download `jman-agent` for the server's OS/architecture, along with `jman-agent.minisig`.
3. Move it into place and make it executable:

   ```bash
   sudo mv jman-agent /usr/local/bin/jman-agent
   sudo chmod +x /usr/local/bin/jman-agent
   ```

### Option B: Build from source

```bash
git clone https://github.com/JCO-Digital/jman.git
cd jman
make build
# The binary will be available at ./bin/jman-agent
```

## Generating a Server Token

`jman-agent` authenticates to `jman-api` with a per-server token, not a human login. Admins create and revoke tokens on the jman-ui Settings page, or create one on the jman-api host with `jman-api agent-token --server <uuid-or-name>`.

A new token (`<id>.<secret>`) is shown **once** — it cannot be retrieved again, only revoked and replaced. Copy it into the agent's config file (below).

## Configuration

Create a config file on the managed server at `/etc/jman-agent/config.toml` (or `$XDG_CONFIG_HOME/jman-agent/config.toml` if not running as root):

```toml
apiUrl = "https://jman.example.com/api"
token = "3.q1w2e3r4t5y6..."   # from the jman-ui Settings page

# Optional — defaults shown
reportIntervalMinutes = 15
selfUpdateEnabled = true
selfUpdateCheckIntervalHours = 24
```

The file must not be readable by group or others (it contains the server's API token) — `jman-agent` refuses to start otherwise:

```bash
sudo chmod 600 /etc/jman-agent/config.toml
```

| Key                            | Default | Description                                                             |
| :------------------------------ | :------ | :----------------------------------------------------------------------- |
| `apiUrl`                         | -       | Base URL of `jman-api`, e.g. `https://jman.example.com/api`.              |
| `token`                          | -       | This server's agent token, from the jman-ui Settings page.               |
| `reportIntervalMinutes`          | `15`    | How often to collect and push data.                                      |
| `selfUpdateEnabled`              | `true`  | Whether the agent checks for and installs its own updates.               |
| `selfUpdateCheckIntervalHours`   | `24`    | How often to check for a new version.                                    |
| `stateDir`                       | `/var/lib/jman-agent` (root) or XDG state dir | Where per-site log-tailing state (byte offsets, processed-rotation markers) is kept. Local only, never sent to jman-api. |

`apiUrl` and `token` can also be set via the `JMAN_AGENT_API_URL` and `JMAN_AGENT_TOKEN` environment variables, which take precedence over the file — useful for container/secret-manager based deployments.

## Usage

### Service Mode (Recommended)

```bash
jman-agent --service
```

Runs continuously: an initial collection on startup, then one on every `reportIntervalMinutes` tick, plus a periodic self-update check.

### One-off Mode

Run a single collection-and-report cycle and exit — useful for testing, or driving the agent from an external cron instead of the built-in scheduler:

```bash
jman-agent --once
```

### Flags

- `-s`, `--service`: Run as a continuous background service.
- `--once`: Run a single collection cycle and exit.
- `--check-wp`: Collect each WordPress site's plugins and core as the service would, print the result (path, the user wp-cli ran as, and the data or why the site was refused), and exit without reporting anything. Exits non-zero if any site failed.
- `--check-scan`: Scan each site's files as the service would and print what the rules flag, without reporting anything or changing any baseline. A site without a baseline shows what its first scan would report. Exits non-zero if any site failed. With `--wporg`, core and plugin checksums come straight from wordpress.org rather than through jman-api.
- `--site <domain>`: With `--check-wp` or `--check-scan`, only check this site.
- `--scan-site <dir>`: Internal. The agent runs itself with this flag, as a site's owner, to scan the site's files (see File Scanning).
- `--config <path>`: Path to `config.toml` (default: `/etc/jman-agent/config.toml`, or `$XDG_CONFIG_HOME/jman-agent/config.toml` if not root).
- `-v`, `--verbose`: Enable verbose output.
- `-d`, `--debug`: Enable debug output.

## Running as a Service (systemd)

A systemd unit file is provided in the repository. To install it:

1. Copy the binary to `/usr/local/bin/jman-agent`.
2. Create and secure the config file at `/etc/jman-agent/config.toml` (see [Configuration](#configuration)).
3. Copy `jman-agent.service` to `/etc/systemd/system/`.
4. Reload and start:
   ```bash
   sudo systemctl daemon-reload
   sudo systemctl enable jman-agent
   sudo systemctl start jman-agent
   ```

The service runs as `root` by default (see the comments in `jman-agent.service`) since the agent needs read access to every site's files to measure disk usage and check `wp-config.php`, and write access to its own binary to self-update.

As a service, the agent lowers its own CPU priority (nice 10) and I/O priority (the lowest best-effort level) at startup, and everything it starts (`du`, wp-cli, scans) inherits them, so it yields to the sites on a busy server. No change to the unit file is needed.

## WordPress Data

About once an hour (`agentWpDataInterval` in jman-api's config; the agent has no setting of its own), the agent runs `wp plugin list` and `wp core check-update` for each WordPress site, as the site's owner, and reads the core version from `wp-includes/version.php` as `wp core version` does (falling back to running it). Sites on the same WordPress version and package locale share one `wp core check-update` for an hour, since its answer depends on nothing else. `wp plugin list` runs with the site's plugins loaded (themes skipped), because premium plugins report their updates only when loaded; if that fails, for example because of a broken plugin, it runs again with `--skip-plugins`. The other commands always run with plugins and themes skipped (`--skip-plugins --skip-themes`), so site code beyond WordPress core doesn't run for them.

The agent runs as root, but **never runs wp-cli as root**. Each call runs as the Unix user that owns the site's directory (`/sites/<domain>/files`), with that user's primary group, no supplementary groups, a fixed `PATH`, and a fresh environment that doesn't include the agent's own (which holds its token). A site is skipped, and the reason reported to jman-api, if:

- its directory is a symlink, owned by root, or owned by a user without an account or whose primary group is root;
- the site user jman-api knows exists locally but isn't the directory's owner;
- the domain isn't a valid hostname.

The agent only runs a `wp` binary found in a system directory (`/usr/local/bin`, `/usr/bin`, …) that is owned by root and not writable by group or others; otherwise WordPress data collection is off and every site reports why. Each call is limited to 2 minutes (the whole process group is killed after that), its output to 4 MiB, and it runs at a lower CPU priority.

To try it on a server before (or after) jman-api enables it, run `sudo jman-agent --check-wp` (optionally with `--site example.com`): it uses the server's manifest but ignores whether jman-api has enabled collection, reports nothing and doesn't self-update. If the installed agent self-updates, test a newer build with `selfUpdateEnabled = false` in a separate config (`--config`), since a development build's version (e.g. `v6.6.0-7-g79e5220`) sorts below the release it's based on.

Data is only sent in full when it changed: the manifest carries a hash of what jman-api holds for each site, and the agent sends just its own hash when they match. That small report still tells jman-api the site was collected, which is what its staleness warnings are based on. Once the agent has collected a site, jman-api stops reading it over SSH in its periodic refresh.

## File Scanning

About once an hour (`agentScanInterval` in jman-api's config), the agent scans each site's directory for signs of compromise and reports what changed since the last scan. The scan runs as the site's owner, like wp-cli: the agent starts its own binary again with `--scan-site` under that user (it refuses to scan as root), and compares what it prints with the site's baseline.

The rules flag:

| Rule               | Severity | What                                                                                            |
| ------------------ | -------- | ----------------------------------------------------------------------------------------------- |
| `uploads-php`      | high     | A new or changed PHP file (`.php`, `.phtml`, `.phar`, …) under `wp-content/uploads`. Empty files, placeholders with nothing but comments (`<?php // Silence is golden.`) and data files whose first statement is `exit` or `die` (as Sucuri keeps its logs) aren't flagged until that changes. WPML's compiled templates (`uploads/cache/wpml/twig/`) are flagged like any other PHP file: a cache directory that's rewritten anyway is a good place to hide a shell. |
| `auto-prepend`     | high     | A new or changed `.user.ini` or `.htaccess` that sets `auto_prepend_file` or `auto_append_file` |
| `mu-plugin-change` | medium   | A new or changed file directly in `wp-content/mu-plugins` (not in its subdirectories)          |
| `dropin-change`    | medium   | A new or changed drop-in (`object-cache.php`, `advanced-cache.php`, `db.php`, …)                |
| `config-change`    | medium   | `wp-config.php` or the site root's `.htaccess` changed; the snippet is a diff with secrets redacted |
| `foreign-owner`    | medium   | A file or directory owned by someone other than the site's owner, except root-owned symlinks    |
| `stray-file`       | low      | A database dump, archive, backup or editor swap file, `.env`, or a `.git`/`.svn` directory. Zip files in uploads aren't flagged, except zipped database dumps, and in plugins and themes only `.env` and `.git` are. |
| `unreadable`       | low      | A file or directory the site's owner can't read                                                 |
| `core-modified`    | high     | A WordPress core file (outside `wp-content`) that differs from wordpress.org's checksum for the site's version and locale |
| `core-unknown-file`| high     | A file in `wp-admin` or `wp-includes` that core doesn't have (medium unless it's PHP), or a PHP file in the site directory other than core's and `wp-config.php` |
| `core-truncated`   | low      | A copy of a core file under its name cut to 100 bytes (with `wordpress/`). `wp core download` unpacks wordpress.org's tarballs this way with wp-cli 2.12 or older: PHP's PharData ignores the long names, which the tarballs keep in pax headers since WordPress 6.7.2. The site is missing core files rather than compromised; reinstalling core (e.g. from the .zip) fixes it. Once it has, and every core file the name cuts short is there under its full name and matches its checksum, the scan removes the leftover copy (see below). A file under such a name that isn't one of those core files stays `core-unknown-file` |
| `plugin-modified`  | high     | A PHP file of a plugin in `wp-content/plugins` that differs from wordpress.org's checksum for the plugin's version |
| `plugin-unknown-file` | high  | A PHP file in such a plugin that its release doesn't have. Empty files and data files that exit first aren't flagged, as in uploads. |
| `suspicious-code` | by pattern | A PHP file containing code malware uses (rule set 6): `eval-decoded` (eval of base64_decode, gzinflate, …), `exec-request` (request input passed to system, exec, assert, eval, …), `request-call` (`$_POST['f'](…)`), `preg-replace-eval` (the `/e` modifier), `include-non-php` (including an .ico, image or text file), `webshell` (FilesMan, b374k, WSO, …), `encoded-call` (hex escapes or a `chr()` chain that decodes to such a call or request input), `encoded-payload` (a base64 string of 100+ characters that decodes to PHP code or such calls), and pairs that are each common alone (rule set 7): `exec-decoded-input` (base64-decoded request input and a variable run with eval, shell_exec, system, …), `eval-remote` (something fetched over HTTP and a variable eval'd), `include-remote` (something fetched over HTTP, a temporary file, and a variable included within 2 KB after the fetch; rule set 8, as elFinder does all three far apart), `hardcoded-credential` (request input checked against a bcrypt hash with password_verify, or a hashed request value against a hex digest with hash_equals), `split-strings` (nine or more string pieces of up to four characters joined, like `'goo'.'gle'.'bot'`), and `login-bypass` (rule set 13: `wp_set_auth_cookie` with request input in a file that picks the account itself, by a user ID written in, the administrator role or a login written in, and checks nothing about the visitor: no nonce, password, token, capability or identity provider call). All are high; the finding quotes where each matched. Encoded data that isn't code, such as the fonts, images and barcodes libraries embed, isn't flagged. Since rule set 16 `known-ioc` matches indicators of published compromises, such as the backdoor plugin and second-stage host of Popup Maker's notice feed compromise (`internal/agent/scan/iocs.go`). |
| `persistence` | high | The site user's crontab or a shell startup file in its home directory (`.profile`, `.bashrc`, …) runs something hidden or fetched: base64-decoded or downloaded shell, `/dev/tcp`, `exec -a`, a reverse shell, an inline script, or gsocket's markers (rule set 9) |
| `startup-change` | medium | The site user's crontab or a shell startup file changed since the last scan |
| `home-binary` | high | A program (ELF) in the site user's home directory, outside the site's files, `logs/` and caches. Low for a remote editor's server (`~/.vscode-server`, `~/.vscode-remote-containers`, `~/.cursor-server`, `~/.windsurf-server`), which VS Code and its forks install when a developer connects over SSH as the site user |
| `disguised-process` | high | A process of the site user named like a kernel thread (`[kaluad]`), or running a program from its home directory, `/tmp`, `/var/tmp`, `/dev/shm`, or one that was deleted. Low for a connected editor's server, unless it's named like a kernel thread |
| `page-code-change` | medium | Page code in the database that appeared or changed since the last scan (rule set 13): what themes and plugins print on every page from their settings, where a skimmer needs no file. Read with wp-cli as the site's owner: Divi's Theme Options → Integration fields, Text and Custom HTML widgets, and WPCode's global header, body and footer. The path is `db/<option>/<field>`, such as `db/et_divi/divi_integration_body`. Since rule set 16 Popup Maker's cached notice feed is read too (`db/pum_plugin_notices/<id>`), but its vendor changes it, so its notices are never page-code-change findings |
| `page-code-suspicious` | high | Page code with what skimmers use and tracking snippets don't (rule set 13): `encoded-script-loader` (a script element built with `atob()`), `padded-script` (a `<script>` below 20 or more blank lines), `charcode-script`, `eval-code`, `encoded-write` (`document.write` of decoded text) and `card-exfiltration` (card fields read and sent with `fetch`, `sendBeacon`, `XMLHttpRequest` or an image). Since rule set 16 also `known-ioc` (see `suspicious-code`), and in Popup Maker's cached notices `notice-script` (a script element, an event handler attribute or a `javascript:` URL: its notices are announcements, with links at most). A state rule: reported on a first scan too |

Only changes are reported: a file is flagged when it appears or changes, not on every scan. The baseline lives in `<stateDir>/scan/<site>.json`, readable only by root, and is saved only after the report holding the scan has been sent. With no baseline (the first scan, or after it was lost) the agent records one and only reports `stray-file`, `foreign-owner` and `unreadable`, which describe a state rather than a change; jman-api notes the re-baseline. Findings include the start of the file, except for `wp-config.php`. The agent also reports what the baseline flagged that no longer holds (a file removed or replaced, an owner fixed, a file readable again), so jman-api can show findings as cleared; `--check-scan` prints these as `cleared:`.

The scan also looks outside the site's files for how an attacker with the site user's shell stays in. The scan child, as the site user, walks its home directory (not the site's files, `logs/` or caches such as `.cache` and `.wp-cli/cache`) for shell startup files and programs. The agent, as root, reads the user's crontab from cron's spool directory and the process list. These paths show as `~/…`, `crontab` and `process/<name>`. The first scan with them checks what's there for persistence but doesn't report every crontab and startup file as new.

With the users, the agent reads their application passwords (name, UUID, created, last used and from where; never the hashes) in one `wp eval` query of the user meta, so jman-api can flag new ones.

Core files are checked against wordpress.org's checksums for the WordPress version and package locale in `wp-includes/version.php` at the previous scan, which the baseline remembers, and the PHP files of each plugin against the checksums of the version in its header at the previous scan. The agent gets them through jman-api (and remembers for 6 hours that a plugin has none) and passes them to the scan child on its stdin. So the checks start with a site's second scan, and after an update core or the plugin is skipped for one scan, keeping the findings it had; it's also skipped when more than 50 of its files differ, as in the middle of an update. A plugin without checksums on wordpress.org isn't checked, and neither is one whose `Update URI` header points elsewhere (or is `false`), or one with more than 20 PHP files its release doesn't have: both are premium builds that reuse a wordpress.org slug. The content rules (`suspicious-code`) search every PHP file the scan reads anyway (uploads, mu-plugins, drop-ins, unverified core and plugin files) and the files they flagged before, every scan. Once a day (`agentContentScanInterval` in jman-api's config), between midnight and 06:00 server time, the scan searches every PHP file in `wp-content` and the site directory, except plugin files that match their checksums and data files that exit first. A flagged file is searched again every scan after that, so cleaning it clears the finding. `--check-scan --content` runs the full search.

The scan changes nothing on a site, with one exception: a `core-truncated` copy left behind after core was reinstalled or updated. When every core file whose name starts with the cut-short one is there under its full name and matches its checksum, the scan child (as the site's owner, never root) checks the copy's hash again and removes it, and the agent reports its findings cleared as "removed by jman-agent". A site still missing one of those files keeps the finding, since only reinstalling core fixes it. jman-api turns this off with `agentTruncatedCoreCleanupDisabled`; `--check-scan` never removes anything.

`--check-scan` checks right away, and says which plugins it couldn't check and why; add `--wporg` to get the checksums straight from wordpress.org, before jman-api serves them.

Scans never follow symlinks or open anything but regular files, hash files up to 16 MiB, are limited to 10 minutes per site and run at a lower CPU priority. Walking a 40 GB site with about 75,000 files takes around a second.

Core and plugin files checked against checksums aren't read again while they're unchanged: the agent keeps each one's hash with its inode, size, mtime and ctime in its root-only state directory (`scan/<site>.hashes.json`) and passes them to the scan child, which reuses a hash only while all of these match. An edit always moves the ctime, which the site's owner can't set back, and a file changed within 2 seconds of a scan is read again next time. Tracked files (uploads PHP, mu-plugins, drop-ins, config files) are still hashed on every scan.

## Self-Updating

`jman-agent` checks GitHub Releases for a newer version two ways:

- **Periodic ticker**: on its own schedule (`selfUpdateCheckIntervalHours`, jittered by a few minutes so a fleet of agents doesn't all check at once).
- **Manifest-triggered fast path**: every `GET /api/agent/manifest` response includes `jman-api`'s own running version. Since every binary in this repo is built from one shared version per release, a newer `jman-api` implies a newer `jman-agent` release exists too — so on every collection cycle (`reportIntervalMinutes`, default 15) the agent compares that against its own version, and if it's behind, checks GitHub immediately rather than waiting for the next ticker fire. This comparison is local (no extra network call); GitHub is only actually contacted once a real version gap is detected.

Neither depends on `jman` or `jman update` being present on the server at all.

When an update is found, the same Ed25519 signature verification used by `jman`/`jman-api`/`jman-monitor` applies: the new binary and its `.minisig` are downloaded, the signature is checked against the hardcoded public key, and only a valid, signed binary is installed. The agent then **re-executes itself in place** (replacing its own running process image, same PID) to pick up the update immediately — it does not rely on `systemctl restart` or the service manager noticing the file changed, so this works correctly under systemd, under a plain process supervisor, or run by hand.

Set `selfUpdateEnabled = false` in `config.toml` to manage updates manually instead (e.g. via your own configuration management).

## Visitor Traffic Analytics

`jman-agent` tails each site's nginx access logs at `/sites/<domain>/logs/nginx/access.log` and reports hourly visitor stats: total/human/bot request counts, unique visitors, and top pages/referrers. SpinupWP keeps them in `/var/log/spinupwp/<domain>` and links that directory in as `logs/nginx`; on servers still on the older layout, without `logs/nginx`, they are read from `/sites/<domain>/logs` itself.

**Log rotation**: the live log is always `access.log`; rotated logs are immediately compressed as `access.log-YYYYMMDD.gz` (no numbered `.1`/`.2` intermediates). Rotated files are immutable once they exist, so each is parsed exactly once and never revisited; the live file is tailed incrementally by byte offset, advancing only past complete lines so a line still being written is picked up whole on the next cycle.

**Traffic classification**:
- Requests from jman's own synthetic traffic — jman-monitor's uptime checks (user agent `jman/1.0 ...`, or a `jman_cache_bypass` query parameter) — are excluded entirely, not counted as either human or bot, since they aren't real visitors and would otherwise inflate every site's numbers by however often jman-monitor pings it. Only the time of the newest one is kept and reported (`last_probe_seen_at`), to tell whether the site's domain still points to this server; see [docs/probe-seen.md](docs/probe-seen.md).
- Everything else is classified as bot (a static, dependency-free user-agent substring list — `bot`, `crawl`, `spider`, `facebookexternalhit`, etc.) or human. This is a simple v1: it won't catch a bot spoofing a real browser's user agent.

**Hourly close-then-send model**: an hour's data is only sent once it's fully elapsed (the wall clock has moved past it) — not incrementally every report cycle. This means jman-api can store each hour with a plain replace-style upsert (no merge logic needed) and unique-visitor counts are exact *within* an hour, at the cost of a delay of up to one report interval past the hour's end before that hour's data appears in jman-ui. The **daily** rollup shown in jman-ui is derived by summing/re-merging each day's hourly rows — its `unique_visitors` is therefore an approximate upper bound (a visitor active across multiple hours is counted once per hour), not a true daily-distinct count, and its top pages/referrers are merged from each hour's already-truncated top-20 lists rather than the day's full raw counts.

**Geo-IP / country breakdown is not implemented** — deferred pending a decision on distributing a MaxMind GeoLite2 database (which requires a license key and can't be bundled with the agent binary).

**Historical backlog on first deployment**: on the very first collection cycle for a site, there's often a backlog to work through — existing `access.log-*.gz` files (SpinupWP keeps months of rotated logs), and/or simply however many hours have already elapsed *today* in the not-yet-rotated live `access.log` (rotation only happens once a day, so this alone can be several hours' worth the first time the agent runs). The agent doesn't process all of it in one report: each cycle finalizes only up to a bounded number of hours, shared across every site on the server, keeping the request comfortably under jman-api's 1MB body limit regardless of backlog size. Any remainder is picked up on later cycles.

**Recent data is prioritized**: within that per-cycle budget, today's live log is always processed before any rotated backlog, and rotated days are walked most-recent-first. This means current/recent traffic should show up within the first few cycles even on a server with a huge historical backlog — you don't need to wait for months of old logs to drain before seeing today's numbers. Older history still backfills in the background at whatever rate the budget allows.

**Catch-up scheduling**: when a collection cycle (in `--service` mode) had to defer backlog because it hit the per-report budget, the agent schedules its *next* cycle after a short catch-up interval (30 seconds) instead of waiting the full `reportIntervalMinutes` — so a large backlog drains in minutes rather than potentially days, without ever risking an oversized report. Once a cycle finds nothing left to defer, it reverts to the normal interval. A cycle that fails to send (e.g. `jman-api` unreachable) always waits the normal interval before retrying, regardless of backlog, since `POST /api/agent/report` already retries with its own backoff — this avoids compounding a real outage with rapid retries. Running `jman-agent --once -v` by hand will also tell you if backlog remains ("Backlog remains uncollected — run again soon...").

**Fairness across sites**: the traffic budget is shared across every site on the server, consumed in order. Without care, a site with a perpetually large backlog could exhaust the whole budget every single cycle before sites later in the list ever got a turn — not just delayed, starved indefinitely. To prevent that, which site is first in line rotates by one position every cycle, so every site cycles through the front of the queue over time and none can be permanently starved by another.

## Troubleshooting

The jman-ui Settings token table shows both **Last Seen** and the reporting agent's **version**. These update at different points, which makes them useful together for diagnosing a silent agent:

- **Last Seen** updates on *any* authenticated request, including the manifest fetch at the start of every collection cycle.
- **Version** only updates after a full, successfully parsed `POST /api/agent/report` — so it doubles as confirmation that reports are actually getting through, not just that the token is valid.

If a site's **Plugin & Core Data** (on its page in jman-ui) says "last attempt failed", the reason shown is the agent's: typically a refusal to run wp-cli as the site's owner (see [WordPress Data](#wordpress-data)) or wp-cli's own error, such as a database connection failure.

If **Last Seen** is recent but **Version** never appears (or stops updating), the agent is authenticating fine but its reports aren't landing — check `journalctl -u jman-agent` on that server for collection or network errors. Per-site collection failures (e.g. a `du`/`wp-config.php` read failing for a specific site) are logged at normal verbosity by default, no `--debug` flag needed.

A site missing from the manifest (no data reported, no error either) usually means it isn't fully `deployed` on SpinupWP yet — e.g. a staging site mid-clone. `jman-api` excludes such sites from the manifest; they'll appear automatically once deployment finishes and jman's local cache next refreshes (`jman fetch sites`).

If a site *is* in the manifest but its disk usage/wp-flags never show up, check for a "no valid site path found" error in the log — the agent looks for the site first at SpinupWP's standard `/sites/<domain>/files` layout, falling back to the home directory of `site_user` (if it resolves to a real local Unix account) for servers provisioned with a dedicated user per site. If neither exists, the site is skipped and logged. Note this deliberately ignores SpinupWP's own `public_folder` field, which describes the web-server-exposed docroot (sometimes nested for security) rather than where the WordPress install itself lives.

Traffic data specifically assumes logs live at `/sites/<domain>/logs/nginx` (or `/sites/<domain>/logs` without it) — this path is fixed, not resolved via the same user-home fallback as disk usage/wp-flags. A "failed to read logs directory" error means that path doesn't exist on this server (traffic is simply skipped for that site; other collected data is unaffected).

## API Endpoints

`jman-api` exposes these endpoints for `jman-agent` (authenticated via the `X-Agent-Token` header, not JWT):

- `GET /api/agent/manifest`: Returns the list of sites this server's token is scoped to, along with each site's domain and (optionally) Unix user — the agent resolves the actual filesystem path itself, since site layouts vary by hosting provisioning convention.
- `POST /api/agent/report`: Accepts a batch of collected data for those sites. Reports for sites outside the calling server's own token are rejected.
- `GET /api/agent/core-checksums?version=&locale=`: The MD5 checksums of a WordPress release outside `wp-content`, which jman-api fetches from wordpress.org and caches (404 when wordpress.org has none; that's remembered for 6 hours).
- `GET /api/agent/plugin-checksums?slug=&version=`: The SHA-256 checksums of a plugin release (each file's list of accepted hashes), cached the same way. For J&Co Digital's `jcore-*` plugins, which aren't on wordpress.org, jman-api builds them from the plugin's GitHub release zip and tag. Premium and custom plugins get a 404.

And for admins managing tokens (JWT, admin level):

- `GET /api/agent-tokens`: List all agent tokens.
- `POST /api/agent-tokens`: Create a new token for a server (returns the plaintext token once).
- `DELETE /api/agent-tokens/{id}`: Revoke a token.

And for jman-ui to display the collected data (JWT, basic level):

- `GET /api/sites/{id}/traffic?period=hourly|daily&days=N`: Returns a site's aggregated visitor traffic (default `period=hourly`, `days=7`, capped at 90 days).
