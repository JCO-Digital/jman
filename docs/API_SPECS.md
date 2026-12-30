# jman-api REST Specification

This document provides a comprehensive technical specification for the `jman-api` REST service. It is designed to be used as a reference for implementing client libraries or frontend applications.

## General Information

- **Base URL**: `http://<host>:<port>/api`
- **Content-Type**: `application/json`
- **Authentication**: JWT Bearer Token required for all protected endpoints.
- **User Levels**:
  - `basic`: Read-only access to most data.
  - `edit`: Read/Write access to database records (Organizations, Assets, etc.).
  - `execute`: Execution of maintenance commands on sites.
  - `admin`: Full system access, including user management.
- **Password Strength**:
  - Enforced using an entropy-based calculation: `poolSize ^ length`.
  - Required minimum variations: 200,000,000,000,000.
  - Pool sizes: Lowercase (26), Uppercase (26), Numbers (10), Special characters (16).
- **Date Format**: ISO 8601 / RFC 3339 (`YYYY-MM-DDTHH:MM:SSZ`)
- **Caching and compression**: a successful JSON response to a `GET` has an `ETag` and `Cache-Control: private, no-cache`; send it back in `If-None-Match` to get `304 Not Modified` while the data is unchanged. Responses of 1 KB or more are gzip-compressed for clients that accept it.

---

## Authentication

### Login

`POST /auth/login`

Authenticates a user and returns a short-lived access JWT. Also sets the `jman_refresh` refresh token cookie (`HttpOnly`, `Secure`, `SameSite=Strict`, `Path=/api/auth`).

**Request Body**
| Field | Type | Required | Description |
| :--- | :--- | :--- | :--- |
| `username` | string | Yes | |
| `password` | string | Yes | |
| `totp` | string | No | Required if user has TOTP enabled |

**Success Response (200 OK)**

```json
{
	"token": "string",
	"expiresAt": "datetime",
	"user": {
		"username": "string",
		"displayName": "string",
		"level": "string"
	}
}
```

### Token Refresh

`POST /auth/refresh` (Public, authenticated by the `jman_refresh` cookie)

Exchanges the refresh token cookie for a new access JWT and rotates the cookie. Reusing a rotated refresh token after a 30-second grace period revokes the session. Returns `401` if the session is missing, expired or revoked.

**Success Response (200 OK)**

```json
{
	"token": "string",
	"expiresAt": "datetime",
	"user": {
		"username": "string",
		"displayName": "string",
		"level": "string"
	}
}
```

### Logout

`POST /auth/logout` (Public)

Revokes the session in the `jman_refresh` cookie and clears the cookie. Returns `204 No Content`.

---

## User Management

### List All Users

`GET /users` (Protected: `basic`)

Returns a list of all users in the system. To prevent data leakage, sensitive fields like `level` and `has2FA` are only returned for users with the **`admin`** level.

**Response (200 OK - Admin)**

```json
[
	{
		"username": "admin",
		"displayName": "Administrator",
		"level": "admin",
		"has2FA": true
	}
]
```

**Response (200 OK - Basic)**

```json
[
	{
		"username": "admin",
		"displayName": "Administrator"
	}
]
```

### Create User

`POST /users` (Protected: `admin`)

**Request Body**
| Field | Type | Required | Description |
| :--- | :--- | :--- | :--- |
| `username` | string | Yes | |
| `password` | string | Yes | Must meet entropy requirements |
| `displayName` | string | Yes | |
| `level` | string | No | `basic`, `edit`, `admin`, or `execute` (default: `basic`) |

### Update User

`PATCH /users/{username}` (Protected: `admin`)

**Request Body**
| Field | Type | Required | Description |
| :--- | :--- | :--- | :--- |
| `displayName` | string | No | |
| `level` | string | No | |
| `password` | string | No | Must meet entropy requirements |

### Delete User

`DELETE /users/{username}` (Protected: `admin`)

Deletes a user. Cannot delete self or the last administrator.

---

## Task Management

Tasks represent units of work or reminders and can be linked to Sites, Servers, Organizations, or Plugins.

### List Tasks

`GET /tasks` (Protected: `basic`)

Returns a list of tasks matching the provided filters.

**Query Parameters**
| Parameter | Type | Description |
| :--- | :--- | :--- |
| `status` | string | Filter by status (`pending`, `in_progress`, `completed`, `skipped`, `overdue`) |
| `priority` | string | Filter by priority (`low`, `medium`, `high`) |
| `assigned_to` | string | Filter by assigned username |
| `completed_by` | string | Filter by user who completed the task |
| `site_id` | integer | Filter by linked Site ID |
| `organization_id` | integer | Filter by linked Organization ID |
| `server_id` | integer | Filter by linked Server ID |
| `search` | string | Search in title or description |

**Response (200 OK)**

```json
[
	{
		"id": 1,
		"type": "one-time",
		"status": "completed",
		"priority": "high",
		"title": "Security Vulnerabilities - example.com",
		"description": "...",
		"site_id": 123,
		"assigned_to": "niklas",
		"metadata": "{\"vuln_uuids\":[\"...\"]}",
		"due_date": "2024-03-20T12:00:00Z",
		"reminder_date": "2024-03-13T12:00:00Z",
		"created_at": "2024-03-13T12:00:00Z",
		"completed_at": "2024-03-14T09:00:00Z",
		"updated_at": "2024-03-14T09:00:00Z",
		"created_by": "system",
		"completed_by": "niklas",
		"checklist_total": 3,
		"checklist_done": 1
	}
]
```

Each task carries its checklist progress (`checklist_total`, `checklist_done`) and, for a repeating or dynamic task created by completing another, `previous_task_id`.

### Get Task

`GET /tasks/{id}` (Protected: `basic`)

Also returns the task's `checklist` (items in order: `id`, `text`, `done`, `done_by`, `done_at`, `ref_type`, `ref_id`, ...) and `watchers` (usernames). Both are left out when empty. Create, update and complete answer with the task in this form too.

### Create Task

`POST /tasks` (Protected: `edit`)

**Request Body**
| Field | Type | Required | Description |
| :--- | :--- | :--- | :--- |
| `type` | string | No | `one-time` (default), `repeating`, `dynamic` |
| `status` | string | No | Default: `pending` |
| `priority` | string | No | Default: `medium` |
| `title` | string | Yes | |
| `description` | string | No | |
| `site_id` | integer | No | |
| `server_id` | integer | No | |
| `organization_id` | integer | No | |
| `plugin_slug` | string | No | |
| `assigned_to` | string | No | Username |
| `interval` | string | No | e.g., `30d`, `1w`, `1m`, `1y` (required for repeating/dynamic) |
| `due_date` | datetime | No | |
| `reminder_date` | datetime | No | |
| `metadata` | string | No | JSON string |
| `checklist` | array | No | Items to start the checklist with: `{"text": ..., "ref_type": ..., "ref_id": ...}` (see Task Checklist) |

The creator starts watching the task.

### Update Task

`PATCH /tasks/{id}` (Protected: `edit`)

Updates the fields given: `title`, `description`, `type`, `status`, `priority`, `interval`, `assigned_to`, `due_date`, `reminder_date`, `site_id`, `server_id`, `organization_id`, `plugin_slug`, `metadata`. The checklist and watchers have their own endpoints.

### Complete Task

`POST /tasks/{id}/complete` (Protected: `edit`)

Marks a task as completed. If the task is `repeating` or `dynamic`, a new task instance is automatically generated based on the `interval`.

### Delete Task

`DELETE /tasks/{id}` (Protected: `edit`)

Also deletes the task's checklist, watchers and notes.

### Task Checklist

Each endpoint answers with the task's whole checklist, in order.

- `POST /tasks/{id}/checklist` (Protected: `edit`): appends `{"items": [{"text": "...", "ref_type": "site", "ref_id": "<uuid>"}]}`. `text` is required (at most 1000 characters). `ref_type` (`site`, `server`, `plugin`, `inventory_item`) and `ref_id` are optional and make the item stand for that record; `text` is then its name when added, so the item still reads right once the record is gone. Answers `201`.
- `PATCH /tasks/{id}/checklist/{itemId}` (Protected: `edit`): `{"text": "...", "done": true}`, either or both. Ticking records `done_by` and `done_at`.
- `PUT /tasks/{id}/checklist/order` (Protected: `edit`): `{"ids": [3, 1, 2]}`, the items in their new order.
- `DELETE /tasks/{id}/checklist/{itemId}` (Protected: `edit`).

### Watch Task

`PUT /tasks/{id}/watch` and `DELETE /tasks/{id}/watch` (Protected: `basic`) start and stop watching the task as the signed-in user, and answer with the task's watchers.

### Task Notes

Notes on a task use the generic notes endpoints with `parent_type: "Task"` and the task's ID as `parent_id`. `POST /notes` for a task takes `"watch": false` to keep the author from starting to watch it (by default they do), and tells the task's assignee and watchers about the note.

---

## User Self-Service

These endpoints allow any authenticated user to manage their own account.

### Get Profile

`GET /user/profile` (Protected: `basic`)

Returns the profile information for the logged-in user.

**Response (200 OK)**

```json
{
	"username": "string",
	"displayName": "string",
	"level": "string",
	"has2FA": boolean
}
```

### Update Profile

`PATCH /user/profile` (Protected: `basic`)

**Request Body**
| Field | Type | Required | Description |
| :--- | :--- | :--- | :--- |
| `displayName` | string | No | |

### Change Password

`POST /user/password` (Protected: `basic`)

**Request Body**
| Field | Type | Required | Description |
| :--- | :--- | :--- | :--- |
| `currentPassword` | string | Yes | |
| `newPassword` | string | Yes | Must meet entropy requirements |

### 2FA Setup

`POST /user/2fa/setup` (Protected: `basic`)

Generates a temporary TOTP secret and QR code URI.

**Response (200 OK)**

```json
{
	"secret": "string",
	"uri": "otpauth://..."
}
```

### 2FA Activation

`POST /user/2fa/activate` (Protected: `basic`)

Verifies a setup code and enables 2FA for the current user.

**Request Body**
| Field | Type | Required | Description |
| :--- | :--- | :--- | :--- |
| `secret` | string | Yes | The secret from the setup step |
| `code` | string | Yes | 6-digit TOTP code |

### 2FA Deactivation

`POST /user/2fa/deactivate` (Protected: `basic`)

Disables 2FA for the current user. Requires a valid TOTP code.

**Request Body**
| Field | Type | Required | Description |
| :--- | :--- | :--- | :--- |
| `code` | string | Yes | 6-digit TOTP code |

---

## Core Data (Read-Only)

These endpoints require at least **`basic`** level.

### List Servers / Sites / Plugins

`GET /servers` (Protected: `basic`)
`GET /sites` (Protected: `basic`)
`GET /plugins` (Protected: `basic`)
`GET /plugininfo` (Protected: `basic`)

### Site Environments and Tiers

Staging, development and archived sites can be linked to their production site, and production sites have a tier. `GET /sites` reports both: `production_site_id` on a linked site and `tier` (a tier id) on a production site. See [site-environments-tiers.md](site-environments-tiers.md).

`GET /site-tiers` (Protected: `basic`): the tiers, lowest first, as `[{"id": 10, "name": "Basic"}, …]`.
Setting a WordPress site's environment also queues a `wp_environment` job that sets its `WP_ENVIRONMENT_TYPE` (archived sites get `staging`), unless `wp_flags.wp_environment_type` already matches; jman-agent reports find drift the same way. See "WP_ENVIRONMENT_TYPE" in [site-environments-tiers.md](site-environments-tiers.md).

`PUT /sites/{id}/tier` (Protected: `edit`): `{"tier": 30}` sets a production site's tier; `null` or `0` clears it. Unknown tiers and non-production sites get 400. It answers with the tier the site now reports and its default core and plugin update policies, `{"tier": 30, "core_update_default": "vuln_minor", "plugin_update_default": "vuln"}`; so does `PATCH /sites/{id}/environment`, since a site outside production reports no tier.
`PUT /sites/{id}/production-site` (Protected: `edit`): `{"production_site_id": "<uuid>"}` links a staging, development or archived site to a production site, replacing any earlier link. Links don't chain: the parent must be production and not linked itself, and a site others are linked to can't be linked (400).
`DELETE /sites/{id}/production-site` (Protected: `edit`): removes the link.

### Nightly Core Update Policy

Every site has a nightly core update policy (see "Nightly updates" in `README_API.md`): `vuln_minor`, `minor` or `major`. `GET /sites` reports `core_update_default`, the policy from the site's environment and tier, and `core_update_policy`, the site's override, when it has one.

`PUT /sites/{id}/core-update-policy` (Protected: `edit`): `{"policy": "major"}` sets the override; `""` or `null` clears it, so the default applies. An unknown policy gets 400, a site not in the inventory 404.

### Nightly Plugin Update Policy

Every site also has a nightly plugin update policy (see "Nightly updates" in `README_API.md`): `none`, `vuln` or `all`. `GET /sites` reports `plugin_update_default` (`vuln` for now) and `plugin_update_policy`, the site's override, when it has one.

`PUT /sites/{id}/plugin-update-policy` (Protected: `edit`): `{"policy": "all"}` sets the override; `""` or `null` clears it. An unknown policy gets 400, a site not in the inventory 404.

`GET /nightly-core-updates` (Protected: `basic`): `{"enabled": false, "plugins_enabled": false, "start_hour": 3}`, whether the nightly core update (`nightlyCoreUpdates`) and the nightly plugin update (`nightlyPluginUpdates`) run, and the hour they start at. The WordPress Core and Installed Plugins cards say when theirs is off.

### WordPress Users of Sites

These are the managed sites' WordPress users, not jman's own users (see User Management). Subscribers and WooCommerce customers aren't listed, only counted by role. At most 1000 users are kept per site (`truncated` is set when a site has more). Users are collected with the plugin data, by jman-agent or over SSH.

`GET /site-users` (Protected: `basic`)

Every site's users, ordered by site and user ID, with one summary per site whose users were read.

`post_count` is how many posts of any type and status (revisions and attachments included) the user authored, which is what deleting the user deletes unless their content is reassigned. It's absent when it isn't known, e.g. for users reported by an older jman-agent.

```json
{
  "users": [
    {
      "site_id": "…",
      "id": 1,
      "login": "admin",
      "email": "admin@example.com",
      "display_name": "Admin",
      "roles": "administrator",
      "registered": "2020-01-02 03:04:05",
      "post_count": 12
    }
  ],
  "summaries": [
    {
      "site_id": "…",
      "excluded_counts": { "subscriber": 1200, "customer": 0 },
      "updated_at": "2026-10-17T08:00:00Z"
    }
  ]
}
```

`GET /sites/{id}/users` (Protected: `basic`)

One site's users: `{"users": [...], "excluded_counts": {...}, "truncated": false, "updated_at": "…"}`. `updated_at` is empty if the site's users were never read.

#### Create a User

`POST /sites/{id}/users` (Protected: `execute`)

Queues a background job (see Plugin Update Operations) that creates a WordPress user on the site, and returns it with `202 Accepted`. `role` defaults to `administrator`.

```json
{ "login": "jco", "email": "jco@example.com", "role": "administrator", "password": "at least 12 characters" }
```

The password is only held in jman-api's memory until the job runs. It's never stored, logged or returned, so a job queued when jman-api restarts fails, and the user has to be created again. The site's user list is refreshed after the job.

- `400`: the login (up to 60 letters, digits, spaces and `_ . - @`), email, role or password (at least 12 characters, no control characters) is invalid.
- `404`: the site isn't reachable over WP-CLI.
- `409`: the site's user list already has the login or email. The job also fails if WordPress finds one.

#### Delete a User

`DELETE /sites/{id}/users/{userId}?reassign=<login or email>` (Protected: `execute`)

Queues a background job that deletes a user from the site's user list, and returns it with `202 Accepted`. `reassign` names the user who gets the deleted user's content, by exact login or email. Without it, a user who has posts isn't deleted. Before deleting, the job checks on the site that:
- the user still has the listed login and email;
- it has no posts, or the reassign target matches exactly one other user.

The site's user list is refreshed after the job.

- `400`: the user ID is invalid, or `reassign` is the user being deleted.
- `404`: the user isn't in the site's user list, or the site isn't reachable over WP-CLI.
- `409`: the site is a multisite (not supported), or the user has posts and no `reassign` is given.

---

### Plugin History

`GET /plugins/{slug}/history` (Protected: `basic`)

A plugin's changes on every site, newest first, taken from the site update ledgers: updates (including ZIP updates), installs, activations, deactivations, deletions and uninstalls made through jman, and changes jman-agent or a refresh found that jman didn't make.

`?limit=` caps how many ledger entries are read (default 100, at most 500); one entry can hold several events, e.g. a detected downgrade and activation. `?before=<ledger id>` continues from `next_before`, which is `null` at the end.

```json
{
  "events": [
    {
      "ledger_id": 15,
      "site_id": "<site uuid>",
      "site_name": "example.com",
      "at": "2026-11-16T12:09:53Z",
      "by": "alice",
      "action": "update",
      "outcome": "success",
      "old_version": "6.0",
      "new_version": "6.0.2",
      "note": "Copied from other.example.com"
    }
  ],
  "next_before": null
}
```

- `action`: `update`, `install`, `activate`, `deactivate`, `delete` or `uninstall`.
- `outcome`: `success`, `failed` (with `error`), `skipped` (held back by an update lock, or the update needs a newer WordPress or PHP than the site has) or `unchanged` (an update that left the version as it was).
- `detected: true` marks changes made outside jman; `by` is then `detected (agent)` or `detected (ssh)`.
- `source` is the ZIP or slug an install installed. `site_name` is empty for sites jman no longer knows.

---

### Mu-plugin Installs

`POST /mu-plugins` (Protected: `execute`)

Writes the bojaco mu-plugin (`bojaco.php`) or a bojaco-compat plugin (`compat-<slug>.php`) into `wp-content/mu-plugins` on a set of sites, as one `mu_install` job per site. jman-api gets the file itself and adds its SHA-256 to the scan allowlist before queueing, so the file scan doesn't raise a security incident for the change; open findings with the hash are marked allowlisted.

```json
{ "sites": ["<site uuid>", "…"], "plugin": "bojaco" }
{ "sites": ["<site uuid>"], "plugin": "bojaco", "source": "https://github.com/JCO-Digital/bojaco-mu-plugin/releases/download/v2.0.0/bojaco.php" }
{ "sites": ["<site uuid>"], "plugin": "compat", "slug": "woocommerce" }
```

- `bojaco` without `source` installs the latest release's `.php` asset; a `source` must be a release asset of JCO-Digital/bojaco-mu-plugin. It can also be uploaded as `multipart/form-data` with `sites` (comma-separated), `plugin=bojaco` and the file in `file`.
- `compat` downloads `compat-<slug>.php` from the bojaco-compat repository's `main` branch, or `master`.
- The file must start with `<?php` and be at most 1 MB; at most 1000 sites per request.

Returns `202 Accepted`:

```json
{ "file": "bojaco.php", "source": "https://github.com/…/bojaco.php", "sha256": "9f2c…", "jobs": [ { "id": 12, "kind": "mu_install", "…": "…" } ] }
```

The job writes the file under a temporary name next to it and renames it, then refreshes the site's plugin list and compares the site's pages like other update jobs. The ledger entry has `update_type` `mu-plugin`.

- `400`: invalid sites, plugin, slug or source.
- `404`: the compat file doesn't exist.
- `422`: the file doesn't start with `<?php`.
- `502`: the file couldn't be downloaded.

---

### DISALLOW_FILE_MODS Changes

`POST /file-mods` (Protected: `execute`)

Sets `DISALLOW_FILE_MODS` in the `wp-config.php` of a set of sites, as one `file_mods` job per site (`wp config set --raw DISALLOW_FILE_MODS true|false`). `true` stops plugin, theme and core changes from wp-admin.

```json
{ "sites": ["<site uuid>", "…"], "disallow": true }
```

At most 1000 sites per request. Returns `202 Accepted` with `{ "jobs": [ { "id": 13, "kind": "file_mods", "…": "…" } ] }`. A finished job stores the new flag for the site and writes a ledger entry with `update_type` `config` and status `changed` (or `failed`).

- `400`: invalid sites, or `disallow` missing.

---

### Mail Inventory

How WordPress sites send mail, to prepare their move to the mail router (see `docs/mail-inventory.md`).

`GET /mail-inventory` (Protected: `basic`)

Lists every live WordPress site, read or not: `site_id`, `domain`, `server_name`, `environment`, `can_wp_cli`, `router` (for sites jman moved to the mail router: the mail plugins it `replaced` and `switched_at`), `mail` (what the latest successful read found, or `null`), `read_at`, `error` (why the latest read failed), and the summary `mail_plugins`, `two_factor_plugins`, `sender_domains` and `notes`.

`POST /mail-inventory` (Protected: `execute`)

Queues one `mail_inventory` job per site, which reads the site over WP-CLI and changes nothing on it.

```json
{ "sites": ["<site uuid>", "…"] }
```

At most 1000 sites per request. Returns `202 Accepted` with `{ "jobs": [ … ] }`. One site is read at high priority, several at low. The jobs write no ledger entry.

- `400`: invalid sites.

`GET /mail-check` (Protected: `basic`)

Lists the sites whose mail doesn't go through the mail router as it should: `site_id`, `name` and `problems` (sentences). It asks the router, but uses each site's latest read. See "The daily check" in `docs/mail-provisioning.md`.

- `409`: the mail router isn't configured in jman-api.
- `502`: the mail router can't be reached, or refused.

`GET /mail-overview` (Protected: `basic`)

How every live WordPress site sends mail, for the web UI. `?site=<uuid>` returns one site. It combines the latest reads with what the mail router has, and never returns recipients or messages.

- `router_error`: why the router's part is missing, when it can't be reached or isn't configured. The rest is still returned.
- `domains`: the router's sender domains: `domain`, `provider`, `active`, `verified`, `shared` (every site may send from it) and how many `sites` list it themselves.
- `problems`: the same list as `/mail-check`, empty with `?site`.
- `sites`: `site_id`, `domain`, `server_name`, `environment`, `sends_with` (`router`, `wordpress` for no mail plugin, a mail plugin's slug, or empty when the site hasn't been read), `provider`, `default_from`, `blockers` (why it needs a manual move), `problems`, `notes`, `mail_plugins`, `two_factor_plugins`, `router` (the site as the router has it: `domains`, `default_from`, `policy`, `environment`, `has_key`, `disabled`), `moved` (`replaced` and `switched_at`), `read_at`, `error`, and `senders`: each `source` and `address` found on the site and, for a site on the router, the `outcome`: `kept`, `unlisted` (not allowed, but sent as it is by the `log` policy), `default` (WordPress's own address, the default sender is used), `replaced` (with the original in Reply-To), `rejected` or `staging`.

`POST /mail-provision` (Protected: `execute`)

Queues one `mail_provision` job per site, which moves its mail to the mail router or back (see `docs/mail-provisioning.md`).

```json
{ "sites": ["<site uuid>", "…"], "action": "switch", "test_to": "me@example.com" }
```

- `action`: `check` (report what a switch would do, change nothing), `switch` or `rollback`.
- `test_to`: who gets the test mail of a switch. Default: `viestiTestAddress` in jman-api's config.
- `from`: the site's default sender address, instead of the one found on it. Only with one site.

At most 1000 sites per request. Returns `202 Accepted` with `{ "jobs": [ … ] }`. Each job has one result: its `note` says what was or would be done, its `error` why not. After 3 failures in a row the request's remaining jobs fail without starting. `switch` and `rollback` write a `config` ledger entry.

- `400`: invalid sites, action or address.
- `409`: the mail router isn't configured in jman-api.

---

### Plugin Updates from a ZIP

For plugins that don't update through WordPress (some paid plugins), a plugin ZIP can be installed over the plugin on many sites. It takes two calls: stage the ZIP, then queue the update.

#### Stage a ZIP

`POST /plugin-zips` (Protected: `execute`)

Either a `multipart/form-data` upload (field `file`, a `.zip` up to 64 MB) or JSON with a URL that jman-api downloads itself, e.g. a signed download link:

```json
{ "url": "https://github.com/JCO-Digital/jcore-turva/releases/download/v1.2.0/jcore-turva.zip" }
```

The URL must be under one of the URL prefixes in jman-api's `pluginZipUrlPrefixes` config, e.g. `["https://github.com/JCO-Digital/"]`. A prefix matches its path and everything under it, by whole path segments (`https://github.com/JCO-Digital` doesn't match `https://github.com/JCO-Digital-x/…`), and a prefix without a path matches the whole host. Scheme and host must match exactly (the host's case aside); URLs with user info, `.`/`..` segments or escaped slashes are refused. Redirects from an allowed URL are followed, as long as they stay on HTTPS (GitHub serves release assets from another host). With no prefixes configured, only uploads work.

`GET /plugin-zips/sources` (Protected: `execute`) returns the configured prefixes: `{"url_prefixes": ["https://github.com/JCO-Digital/"]}`.

jman-api reads the plugin's main file (the PHP file with a `Plugin Name` header) and returns `201 Created`:

```json
{
  "id": "9f2c…",
  "filename": "paid-plugin-2.1.0.zip",
  "size": 1048576,
  "plugin": { "slug": "paid-plugin", "name": "Paid Plugin", "version": "2.1.0" },
  "created_by": "alice",
  "expires_at": "2026-11-16T13:00:00Z"
}
```

`slug` is the directory WordPress installs the ZIP as. A staged ZIP is kept for an hour and can be used once, by the user who staged it.

- `400`: the file or URL isn't a ZIP, or the ZIP holds no plugin.
- `403`: the URL isn't under an allowed prefix, or none are configured.
- `413`: the ZIP is larger than 64 MB.
- `502`: the URL couldn't be downloaded.

##### Copy the plugin from a site

Instead of a file or URL, the JSON can name a site that already has the new version installed:

```json
{ "site_id": "<site uuid>", "plugin": "paid-plugin" }
```

jman-api finds the plugin's directory with `wp plugin path --dir`, streams it off the site with `tar` over SSH and zips it as `<slug>.zip`. Version control directories, `*.log` files, symlinks and other special files are left out; a symlink could point outside the plugin, e.g. at `wp-config.php`. Single-file plugins can't be copied.

The copied files are installed on every site the update picks, so the source site must be clean:

- its latest jman-agent malware scan succeeded and is recent (within twice `agentScanInterval`, at least 2 hours),
- it has no open scan findings (allowlisted, acknowledged and `info` ones are fine),
- and no copied file changed after that scan, so the version being copied has been scanned.

The response adds `source_site` (`id`, `name`, `scanned_at`, and `skipped`: up to 20 files that weren't copied). Update jobs from such a ZIP have `from_site` in their payload, and their ledger entry the note "Copied from <site>".

- `400`: invalid site or slug, the site doesn't have the plugin, or the plugin has more than 20,000 files or 512 MB.
- `404`: the site isn't reachable over WP-CLI.
- `409`: the site fails the scan checks above, or scanning is off.
- `413`: the zipped plugin is larger than 64 MB.
- `502`: the files couldn't be copied (WP-CLI or SSH failed).

`GET /plugin-zips/source-sites` (Protected: `execute`) says for every scanned site whether it passes the first two checks now, for the form's list of sites. Sites that aren't listed have never been scanned:

```json
{
  "scanning_off": false,
  "sites": {
    "<site uuid>": { "ready": false, "problem": "2 open findings (high)", "open_findings": 2, "severity": "high", "scanned_at": "2026-11-28T09:12:00Z" },
    "<site uuid>": { "ready": true, "open_findings": 0, "scanned_at": "2026-11-28T09:14:00Z" }
  }
}
```

`problem` is also `latest scan failed` or `scanned 5h ago`, followed by the open findings if there are any (`scanned 2d ago, 3 open findings (medium)`). A ready site can still be refused if the plugin's files changed after the scan.

#### Queue the Update

`POST /plugins/{slug}/zip-update` (Protected: `execute`)

```json
{ "zip_id": "9f2c…", "site_ids": ["<site uuid>", "…"] }
```

Queues one `install` job per site (see Plugin Update Operations), all installing the same ZIP with WP-CLI's `--force`, and returns them with `201 Created`. Their payload has `plugin` (the slug) and `old_version`. The plugin stays active or inactive as it was. Update locks don't apply: the ZIP's version is installed, even if it's older than the site's. Each job's result is `Updated`, `Up to date` (the version didn't change) or `failed`, and it's recorded in the update ledger like a plugin update.

- `400`: no sites, more than 500, the ZIP holds another plugin, or a site doesn't have the plugin (in its cached plugin list) or has it as a must-use plugin or drop-in.
- `404`: a site isn't reachable over WP-CLI, or the ZIP has expired or was already used.

---

### File Scans

jman-agent scans each site's files about once an hour (see README_AGENT.md) and reports what it flags. Basic level.

`GET /api/scan/findings` returns findings, most recently seen first. `?site_id=` limits them to one site, `?limit=` caps how many are returned (default 200, at most 1000).

```json
{
  "findings": [
    {
      "id": 12,
      "site_id": "…",
      "engine": "builtin",
      "rule": "uploads-php",
      "severity": "high",
      "path": "wp-content/uploads/2026/10/x.php",
      "sha256": "…",
      "snippet": "<?php eval($_POST['x']);",
      "detail": "new PHP file in uploads",
      "rule_set_version": "1",
      "first_seen_at": "2026-10-23T14:00:00Z",
      "last_seen_at": "2026-10-23T14:00:00Z",
      "incident_id": 41,
      "status": "open"
    }
  ]
}
```

A finding is identified by its site, rule, path and `sha256`, so reporting the same one again only updates `last_seen_at`. `engine` is `api` for findings jman-api raises itself: `baseline-reset` (low) when an agent lost its baseline for a site or compared against one other than it last reported.

Each finding also has a `status`: `open`, `closed` (dismissed, or its incident was closed), `allowlisted` (its hash is on the allowlist) or `acknowledged` (its path is acknowledged for the site), with `status_by` and `status_at`, and the `incident_id` of the security incident it's in. A closed finding reported again is open again.

`new-admin` (high, engine `api`) is jman-api's own: a user who became an administrator of a site (new, or promoted) since its users were last collected, that jman didn't create (no `created` user entry in the site's update ledger, and no user create job running for that login). Its path is `users/<login>` and its snippet describes the account. A site's first collected users are a baseline. It's medium instead of high when the account's email is in one of the `trustedAdminDomains` (or a subdomain), as for the agency's own staff. It can be acknowledged by path like a stray file; allowlisting doesn't apply.

`new-app-password` (engine `api`) is an application password that appeared on a site since its users were last collected: high on an administrator, medium on anyone else. jman never creates them. Application passwords log in to the REST API without two-factor authentication, and one on a real administrator survives deleting rogue accounts. The path is `users/<login>/app-passwords/<uuid>`; the detail says when its creation date is older than jman's previous look at the site's users, which means it was written by hand. The first users collected with their application passwords are a baseline.

`unknown-plugin` (engine `api`) is a regular plugin that isn't on wordpress.org and isn't one of J&Co Digital's `jcore-*` plugins. It's high when the plugin's name or author claims to be WordPress itself ("WordPress", "WordPress.org", "WordPress Contributors", …), medium when it appeared since the site's plugins were last collected without a jman job installing it, and low otherwise, as for a premium plugin that was already there; a finding keeps the highest severity it was reported with. The path is `wp-content/plugins/<slug>` and the hash is that of the slug, not of the files, so one allowlist entry covers a premium plugin on every site and in every version. It can also be acknowledged by path. jman-api checks each site's plugins whenever it stores a new plugin list, and every site's daily; it caches whether wordpress.org has a slug for 30 days (24 hours when it doesn't), and skips a slug it couldn't look up.

`cleared_at` and `cleared_detail` are set when the agent reports that the finding no longer holds: the file was `removed`, `replaced`, is `no longer flagged` (still on disk, such as a foreign-owned file given back to the site's owner), `now owned by the site's owner` or `now readable`. Clearing doesn't change the status or close anything; finding the file again unsets it. An incident's summary counts its cleared findings, such as "2 open findings: 2 uploads-php (1 cleared)".

`GET /api/scan/findings` takes these filters as well: `?incident_id=`, `?status=`, `?sha256=`, `?rule=`, `?path=` (exact) and `?unassigned=1` (findings without an incident).

`GET /api/scan/sites` returns the latest scan of every scanned site: `site_id`, `scanned_at`, `rule_set_version`, `entries` (files in the baseline), `omitted`, `duration_ms`, `error` (set when the last scan failed) and `rebaselined_at`.

#### Security incidents

Findings of medium severity and above are grouped into one security incident per site (`GET /api/incidents?type=security`). Low and `info` findings (severities are `info`, `low`, `medium`, `high` and `critical`) stay out of incidents; the web UI lists them with their site's incident. jman-api never resolves a security incident itself: a person closes it, which closes its open findings. A finding reported again goes back into the incident it was in, reopening it, and so does a new finding whose file hash was in a closed incident of the same site. Other findings join the site's active security incident, or open a new one. Findings stored before security incidents existed are assigned on startup, without alerts.

New findings alert by severity: `scanSlackSeverity` (default `high`) and above in Slack (`slackSecurityChannel`, or `slackChannel`), `scanPagerDutySeverity` (default `critical`) and above in PagerDuty, keyed `jman-scan:incident:<id>`. Acknowledging or closing the incident resolves its PagerDuty alert.

#### Triage (execute level)

`POST /api/scan/allowlist` with `{"finding_ids": [12, 13], "reason": "…", "close_matching": false}` (or one `finding_id`) trusts the findings' hashes on every site, and marks the findings allowlisted; it returns the `entries` and how many findings were `allowlisted`. A hash is a file's content, or for `unknown-plugin` the plugin's slug; other findings jman-api raises itself (`engine` `api`) can't be allowlisted, nor can an `unknown-plugin` finding of high severity (a plugin posing as WordPress), which an entry for its slug doesn't cover either. With `close_matching`, every open finding with those hashes is marked too. Findings of an allowlisted hash are marked when they're reported, and don't open incidents. Each entry records the reason, who added it and when, and the site, rule, path and snippet of the finding it came from. `GET /api/scan/allowlist` (basic level; `?include_removed=1` for removed entries) lists them; `DELETE /api/scan/allowlist/{id}` removes one, keeping it for the record with who removed it and when.

`POST /api/scan/acks` with `{"finding_ids": [12, 13], "reason": "…"}` acknowledges the paths of `stray-file`, `foreign-owner`, `unreadable`, `new-admin` and `new-app-password` findings on their sites (plugins are allowlisted instead): those rules don't flag the path there again, whatever the file holds. `GET /api/scan/acks` (basic level; `?site_id=`, `?include_removed=1`) and `DELETE /api/scan/acks/{id}` work as for the allowlist.

`POST /api/scan/findings/close` with `{"finding_ids": [12]}` dismisses findings.

`POST /api/scan/findings/redact` with `{"finding_ids": [12]}` removes the findings' `snippet` and `detail`, whatever their status, and sets `redacted_at` and `redacted_by`. They quote the files, which can hold personal data (a security plugin's log of failed logins, say); the rule, path and hash stay, so the history and reopening by hash still work. A finding reported again gets a fresh snippet. jman-api also removes them daily from findings closed, allowlisted or acknowledged longer ago than `scanSnippetRetentionDays` (`redacted_by` is then `jman-api`); open findings keep theirs.

Each of these closes the incidents it leaves without open findings.

## Reports (Read-Only)

Backend-defined tabular reports. The frontend renders the returned columns/rows
as a table and generates CSV export client-side — there is no separate export
endpoint.

### List Reports

`GET /reports` (Protected: `basic`)

Returns metadata for every registered report, including its input parameters.

```json
[
	{
		"id": "traffic",
		"name": "Traffic Analytics",
		"description": "Total visitor traffic per site for the selected date range.",
		"params": [
			{ "key": "range", "type": "daterange", "label": "Date range", "required": false }
		]
	},
	{
		"id": "asset-billing",
		"name": "Asset & Billing Ledger",
		"description": "Payments recorded against billable organization assets for the selected date range.",
		"params": [
			{ "key": "range", "type": "daterange", "label": "Date range", "required": false }
		]
	},
	{
		"id": "upcoming-billing",
		"name": "Upcoming Asset Billing",
		"description": "Active organization assets due to be billed by the selected date, including any already overdue.",
		"params": [
			{ "key": "end", "type": "enddate", "label": "Show billing due before", "required": false }
		]
	}
]
```

### Run a Report

`GET /reports/{id}/run` (Protected: `basic`)

Query parameters depend on the report's `params`:
- `daterange` takes `start`/`end` as `YYYY-MM-DD` (both optional — default to
  the trailing 30 days).
- `enddate` takes a single `end` as `YYYY-MM-DD` (optional — defaults to one
  month from today). There is no lower bound, so results already past due
  are always included alongside anything up to `end`.

Returns `400` for an unparseable or out-of-bounds range, `404` for an unknown
report ID.

`GET /reports/traffic/run?start=2026-01-01&end=2026-01-31`

```json
{
	"columns": [
		{ "key": "site", "label": "Site", "type": "text" },
		{ "key": "requests_total", "label": "Total Requests", "type": "number" },
		{ "key": "requests_human", "label": "Human Requests", "type": "number" },
		{ "key": "requests_bot", "label": "Bot Requests", "type": "number" },
		{ "key": "unique_visitors", "label": "Unique Visitors", "type": "number" }
	],
	"rows": [
		{ "site": "example.com", "requests_total": 3600, "requests_human": 2900, "requests_bot": 700, "unique_visitors": 950 }
	]
}
```

`GET /reports/asset-billing/run?start=2026-01-01&end=2026-01-31`

```json
{
	"columns": [
		{ "key": "organization", "label": "Organization", "type": "text" },
		{ "key": "identifier", "label": "Identifier", "type": "text" },
		{ "key": "asset_name", "label": "Asset", "type": "text" },
		{ "key": "asset_type", "label": "Type", "type": "text" },
		{ "key": "billing_freq", "label": "Billing Frequency", "type": "text" },
		{ "key": "status", "label": "Status", "type": "text" },
		{ "key": "amount", "label": "Amount", "type": "currency" },
		{ "key": "payment_date", "label": "Payment Date", "type": "date" },
		{ "key": "info", "label": "Info", "type": "text" }
	],
	"rows": [
		{ "organization": "Acme Inc", "identifier": "acme.example.com", "asset_name": "Yoast SEO", "asset_type": "Plugin", "billing_freq": "Monthly", "status": "active", "amount": 2000, "payment_date": "2026-01-15", "info": "January renewal" }
	]
}
```

`GET /reports/upcoming-billing/run?end=2026-02-28`

```json
{
	"columns": [
		{ "key": "organization", "label": "Organization", "type": "text" },
		{ "key": "identifier", "label": "Identifier", "type": "text" },
		{ "key": "asset_name", "label": "Asset", "type": "text" },
		{ "key": "asset_type", "label": "Type", "type": "text" },
		{ "key": "billing_freq", "label": "Billing Frequency", "type": "text" },
		{ "key": "price", "label": "Price", "type": "currency" },
		{ "key": "next_billing", "label": "Next Billing", "type": "date" },
		{ "key": "status", "label": "Status", "type": "text" }
	],
	"rows": [
		{ "organization": "Acme Inc", "identifier": "acme.example.com", "asset_name": "Yoast SEO", "asset_type": "Plugin", "billing_freq": "Monthly", "price": 2000, "next_billing": "2026-01-15", "status": "active" }
	]
}
```

---

## Organization Management (Read/Write)

### Organizations

`GET /organizations` (Protected: `basic`)
`GET /organizations/{id}` (Protected: `basic`)
`POST /organizations` (Protected: `edit`)
`PATCH /organizations/{id}` (Protected: `edit`)
`DELETE /organizations/{id}` (Protected: `edit`)

### Contacts

`GET /organizations/{id}/contacts` (Protected: `basic`)
`POST /contacts` (Protected: `edit`)
`PATCH /contacts/{id}` (Protected: `edit`)
`DELETE /contacts/{id}` (Protected: `edit`)

---

## Asset & Monitoring Management

### Asset Templates (billing)

The billing endpoints live under `/api/billing/*` (the web UI's billing
pages under `/assets/*`); the asset inventory described below owns
`/api/inventory/*` and `/inventory`.

`GET /api/billing/assets` (Protected: `basic`)
`POST /api/billing/assets` (Protected: `edit`)
`PATCH /api/billing/assets/{id}` (Protected: `edit`)
`DELETE /api/billing/assets/{id}` (Protected: `edit`)

### Organization Assets & Payments (billing)

`GET /api/billing/organization-assets` (Protected: `basic`)
`POST /api/organizations/{id}/assets` (Protected: `edit`)
`POST /api/billing/organization-assets/{id}/payments` (Protected: `edit`)
`DELETE /api/billing/asset-payments/{id}` (Protected: `edit`)

### Asset Inventory

CMDB-style registry of servers and domains (including ones unrelated to
WordPress hosting), manual at the core with optional links to external APIs
("providers", starting with SpinupWP). See `docs/inventory.md`. All IDs are
UUID strings.

`GET /api/inventory/types` (Protected: `basic`): known item types with their `details` template — `detail_fields` is a list of `{"key", "kind": "text"|"list", "hint"}` the UI renders as a form; fields left empty are not saved.
`GET /api/inventory/providers` (Protected: `basic`): registered provider names.
`GET /api/inventory/items?type=&status=&search=` (Protected: `basic`): items with their links; a domain item also has `domain_lookup` (as in `GET /api/inventory/items/{id}`) when it has been looked up under its current name.
`POST /api/inventory/items` (Protected: `edit`): create a manual item; domain names are reduced to the apex domain; answers `409` with `{"existing_item_id": "..."}` when an item with the same type+name exists.
`GET /api/inventory/items/{id}` (Protected: `basic`): one item plus undismissed `matches` (other items with the same type+name that have provider links — the link/dismiss prompt).
`PATCH /api/inventory/items/{id}` (Protected: `edit`): update manual fields; absent fields are kept, and `site_id`/`server_id` are cleared with `null`. `type`/`name` are read-only on provider-linked items (`409`). Renaming to the type+name of another item answers `409` with `existing_item_id`, like a create.
`DELETE /api/inventory/items/{id}` (Protected: `edit`): manual items only; provider-linked items answer `409`.
`POST /api/inventory/items/{id}/links` (Protected: `edit`): body `{"provider","provider_type","provider_id"}`; links an external entity to the item, moving the link off the auto-created item if it had one.
`DELETE /api/inventory/items/{id}/links/{provider}/{providerType}/{providerId}` (Protected: `edit`): unlink.
`POST /api/inventory/items/{id}/dismiss` (Protected: `edit`): body like the link payload; dismisses the match prompt.
`POST /api/inventory/items/{id}/lookup` (Protected: `edit`): looks a domain item up at its registry (RDAP, WHOIS for what RDAP leaves out) and answers with the stored lookup: `domain`, `nameservers`, `registrar`, `expires_at`, `source` (`rdap`, `whois`, `rdap+whois`), `error` (the last lookup failed; the data is then from `last_success_at`), `checked_at`. A lookup less than a minute old is returned without asking the registry again. `400` for other item types. `GET /api/inventory/items/{id}` includes the same object as `domain_lookup`.
`POST /api/inventory/sync/{provider}` (Protected: `edit`): run a provider sync now; answers with a `SyncResult` (`fetched`, `created`, `updated`, `links_added`, `links_removed`, `matched`, `removed`, `skipped`); `matched` counts new entities that joined another provider's item, e.g. a Hetzner server joining the SpinupWP server with the same IPv4 address. Providers are `spinupwp` and `hetzner` (`GET /api/inventory/providers`). `updated` counts the items that changed. For SpinupWP the servers/sites refresh before the sync is skipped when the last one is less than 60 seconds old.
`POST /api/inventory/import` (Protected: `edit`): imports domains from a CSV file. Body: `{"csv": "...", "domain_column": "Domain", "columns": {"Asiakas": "customer", "Hinnoittelu": ""}, "overwrite": false, "dry_run": true}`. The domain is read from the domain column (first column by default); other columns become `details` fields under their header, or the key `columns` maps them to (`""` skips the column). An existing domain gets the fields merged in: empty fields are filled, differing values are listed as `conflicts` and kept unless `overwrite`. Answers with the plan: `headers`, `domain_column`, `rows` (each with `lines`, `raw`, `domain`, `action` (`create`, `update`, `unchanged`, `skip`), `reason`, `item_id`, `details`, `changes`, `conflicts`), `summary`, and for a real import `created`/`updated`. `400` for an empty or unreadable file or an unknown column; at most 5000 rows and 8 MB.

**Inventory Item Object**

```json
{
	"id": "0199…",
	"type": "server",
	"name": "web1.internal",
	"origin": "manual",
	"status": "active",
	"description": "MariaDB host",
	"tags": ["infra"],
	"details": {"ip_addresses": ["10.0.0.5"], "access": "user: admin"},
	"provider_data": {
		"spinupwp": {"ip_address": "203.0.113.10"},
		"hetzner": {"ipv4": "203.0.113.10", "server_type": "cx32"}
	},
	"site_id": null,
	"server_id": null,
	"links": [
		{
			"id": 1,
			"item_id": "0199…",
			"provider": "spinupwp",
			"provider_type": "server",
			"provider_id": "678",
			"created_at": "datetime"
		}
	],
	"created_at": "datetime",
	"created_by": "username",
	"updated_at": "datetime",
	"updated_by": "username"
}
```

`details` is free-form per type and holds no secrets (at most usernames). Notes are not kept in `details`: attach them via the generic notes endpoints (`/api/notes`) with `parent_type: "InventoryItem"`;
`provider_data` is written only by provider syncs, one entry per linked provider (keyed by provider name). Domain-type items are
named by their apex (registrable) domain.

### Unified Ignore List

`GET /ignore` (Protected: `basic`)
`POST /ignore` (Protected: `edit`)
`PATCH /ignore/{id}` (Protected: `edit`)
`DELETE /ignore/{id}` (Protected: `edit`)

**Ignore Entry Object**

```json
{
	"id": 1,
	"type": "site",
	"target": "123",
	"reason": "Maintenance",
	"negated_site_ids": [456],
	"use_for_vuln": true,
	"created_at": "datetime",
	"created_by": "username",
	"updated_at": "datetime",
	"updated_by": "username"
}
```

### Monitoring

`GET /monitor/history` (Protected: `basic`): status history of the last `?hours=` (default 48), for every site or, with `?domain=`, one. Entries are kept for 90 days after their last check.
`GET /monitor/status` (Protected: `basic`)
`GET /monitor/checks` (Protected: `basic`): every monitor check, with the `domain` and `url` it checks and the names of its secret headers. Optional `?site_id=` filter.
`GET /monitor/checks/{id}` (Protected: `basic`)
`POST /monitor/checks` (Protected: `edit`): creates a check of its own (not a site's default check). Body below.
`PATCH /monitor/checks/{id}` (Protected: `edit`): edits a check; absent fields are kept. Changing anything the check probes (host, path, expectation, assertion, cache bypass) resolves its active incident with an "edited" Slack message and restarts its state. `site_id` can't change; a default check's host is its site's domain.
`POST /monitor/checks/{id}/reset` (Protected: `edit`): puts a site's default check back to `/`, expecting HTML, no assertion, global cache bypass.
`DELETE /monitor/checks/{id}` (Protected: `edit`): deletes a check with its history, incidents and secrets. A site's default check can only be deleted once orphaned.
`PUT /monitor/checks/{id}/secrets/{header}` (Protected: `edit`): body `{"value": "..."}`. Sets a header sent with the check's requests. Values are never returned; headers are dropped on redirects to another host.
`DELETE /monitor/checks/{id}/secrets/{header}` (Protected: `edit`)
`POST /monitor/checks/test` (Protected: `edit`): runs a check once and returns `{"up", "message", "status_code", "url", "duration_ms"}`, recording nothing. Takes the check body; with `"id"` it tests that stored check (with its secrets) with the body's fields applied on top. `"secret_headers": {"Name": "value"}` adds headers for this run only.

**Check body**

```json
{
	"name": "MCP health",
	"host": "mcp.example.com",
	"path": "/healthz",
	"expect": "json",
	"assert_path": "ok",
	"assert_op": "equals",
	"assert_value": true,
	"cache_bypass": null
}
```

- `expect`: `html` (default; the body must look like HTML) or `json` (the body must parse as JSON).
- One optional assertion on a JSON body: `assert_path` is dot-separated (`items.0.state`); `assert_op` is `equals` (with `assert_value`, compared as JSON, so `true` and `"true"` differ) or `exists`.
- `cache_bypass`: `true`/`false` override the global `monitorCacheBypass` setting; `null` follows it.
- A 2xx response is always required.

**Heartbeat checks (check-ins)**

A check with `"type": "heartbeat"` is told a job ran rather than probing anything. Create it with:

```json
{ "type": "heartbeat", "name": "Nightly backup", "interval_seconds": 86400, "grace_seconds": 3600, "fail_threshold": 1 }
```

- It goes down when no check-in finished within `interval_seconds` + `grace_seconds` of the last one, or after `fail_threshold` failed check-ins in a row (default 1). The next OK check-in brings it back up.
- A new check waits for its first check-in before it can alert.
- `interval_seconds` is required. `0` turns the heartbeat off (`grace_seconds` must then be 0): the check never misses a deadline and goes down only after `fail_threshold` failed check-ins. Use it for a source that only sends alerts (see Alertmanager alerts), or a job that reports only failures. Otherwise `interval_seconds` is 60 seconds to 366 days.
- The create response includes `token`, the check-in token, shown this once. Other responses only carry `token_prefix` and `token_created_at`.
- `POST /monitor/checks/{id}/token` (Protected: `edit`) issues a new token, replacing the old one, and returns it once.
- `name` is required. Host, path, expectation, assertion and cache bypass don't apply, and `type` can't be changed later.

### Check-ins (public)

`POST /checkin` or `POST /checkin/ok`: the job finished OK.
`POST /checkin/fail`: the job finished with an error. A plain-text body (up to 500 characters) becomes the incident and history message.
`POST /checkin/start`: the job started. Recorded as `last_started_at` in the check's status; it doesn't move the deadline.

Authenticate with `Authorization: Bearer <token>`; the token names the check. Responses are `{"ok": true, "accepted": true}`, with `accepted: false` for a paused or orphaned check. An invalid token returns 401, and repeated invalid tokens from one client return 429 for 15 minutes.

```sh
curl -fsS -X POST -H "Authorization: Bearer $TOKEN" https://jman.example.com/api/checkin/start
run-backup && s=ok || s=fail
curl -fsS -X POST -H "Authorization: Bearer $TOKEN" https://jman.example.com/api/checkin/$s --data "exit $?"
```
### Alertmanager alerts (public)

`POST /alerts/alertmanager` is a webhook receiver for Prometheus Alertmanager (notification version 4). Authenticate with a heartbeat check's check-in token, `Authorization: Bearer <token>`, like a check-in: normally the heartbeat check of the same monitoring, or for a system without a heartbeat, a check with the heartbeat off (`interval_seconds: 0`). Invalid tokens count towards the same rate limit as check-ins.

- Each firing alert opens an incident of type `alert`, or updates the message and severity of its active one. A resolved alert resolves it. Alerts are told apart by the token's check and the alert's `fingerprint`.
- Labels: `alertname` (the incident's `alert_name`); `severity`: `critical` also triggers PagerDuty (`jman-alert:incident:<id>`), `none` is ignored (for an always-firing heartbeat alert), anything else or missing is `warning` (Slack only); `host`, else `instance`, is what the alert is about (the incident's `domain`; else the check's name). The `summary` annotation, else `description`, is the message.
- A new incident and a resolved one post to the monitor Slack channel. Acknowledging stops the PagerDuty page. Closing an incident whose alert still fires opens a new one on Alertmanager's next notification of it (`repeat_interval`).
- Pausing the check mutes its source: firing alerts are ignored, while resolved alerts still resolve incidents opened before the pause. The response then has `"paused": true`.
- Response: `{"ok": true, "opened": 1, "updated": 0, "resolved": 0, "ignored": 0}`.

```yaml
# alertmanager.yml
receivers:
  - name: jman
    webhook_configs:
      - url: https://jman.example.com/api/alerts/alertmanager
        send_resolved: true
        http_config:
          authorization:
            credentials_file: /etc/prometheus/jman-heartbeat.token
```

`POST /monitor/checks/{id}/pause` (Protected: `edit`): pauses a check. An active incident is resolved, its PagerDuty alert resolved, and a "paused" message posted to Slack. Optional body `{"reason": "..."}`.
`POST /monitor/checks/{id}/resume` (Protected: `edit`)
`POST /incidents/{id}/pause` (Protected: `edit`): pauses the incident's check, resolving the incident.

Incidents have a `type`: `uptime`; `security` for a site's file scan findings (see File Scans), which also carry `site_id`, `severity` and, when it's critical because its findings correlate, `escalation` (why); or `alert` for an Alertmanager alert, with `alert_name` and `severity` (`warning` or `critical`). `GET /incidents` returns uptime incidents unless `?type=` names others (several separated by commas, e.g. `uptime,alert`) or is `all`, and `active_by_type` splits `active_count` by type.

Monitor history, statuses and incidents carry the `check_id` they belong to. Every site has a default check (path `/`, expecting HTML), created automatically; a check whose site is gone is marked `orphaned_at` and no longer runs (its active incident is resolved, as when pausing). PagerDuty alerts are keyed by check ID (`jman-monitor:check:<id>`).

---

## Settings Management

These endpoints allow users to store arbitrary key/value pairs for frontend configuration or personal preferences. Settings are private to each user.

### List All Settings

`GET /settings` (Protected: `basic`)

Returns all settings for the authenticated user.

**Response (200 OK)**

```json
[
	{
		"user_id": "username",
		"key": "theme",
		"value": { "dark": true },
		"created_at": "datetime",
		"updated_at": "datetime"
	}
]
```

### Get Setting

`GET /settings/{key}` (Protected: `basic`)

Returns a specific setting by key.

**Response (200 OK)**

```json
{
	"user_id": "username",
	"key": "theme",
	"value": { "dark": true },
	"created_at": "datetime",
	"updated_at": "datetime"
}
```

### Create or Replace Setting

`POST /settings/{key}` (Protected: `basic`)

Creates a new setting or completely replaces an existing one.

**Request Body**
Any valid JSON value.

### Merge Update Setting

`PATCH /settings/{key}` (Protected: `basic`)

Merges the provided JSON object with the existing setting. If both the current value and the new value are JSON objects (maps), they are merged. Otherwise, the value is replaced. Returns `404 Not Found` if the setting does not exist.

**Request Body**
Any valid JSON value.

### Delete Setting

`DELETE /settings/{key}` (Protected: `basic`)

Removes the setting with the specified key.

### Vulnerability Data

`GET /vulns` (Protected: `basic`)

Returns vulnerability reports for managed plugins.

**Query Parameters**
| Parameter | Type | Description |
| :--- | :--- | :--- |
| `plugin` | string | Filter by plugin slug. Returns detailed plugin metadata and all vulnerabilities. |

**Success Response (200 OK - No plugin parameter)**

```json
[
	{
		"plugin": "akismet",
		"slug": "akismet",
		"plugin_name": "Akismet Anti-Spam",
		"suppressed": false,
		"vulnerabilities": [
			{
				"uuid": "...",
				"name": "...",
				"impact": { "cvss": { "score": "7.5" } },
				"suppressed": false,
				"sites": [
					{
						"site_id": 123,
						"site_name": "example.com",
						"version": "5.0.0",
						"suppressed": false
					}
				]
			}
		]
	}
]
```

**Success Response (200 OK - With plugin parameter)**

Returns a single plugin report. Note that if active vulnerabilities are found, the structure matches a single item from the list above. If no active vulnerabilities are found after filtering, it returns the base plugin metadata.

```json
{
	"plugin": "akismet",
	"slug": "akismet",
	"plugin_name": "Akismet Anti-Spam",
	"suppressed": false,
	"vulnerabilities": [...]
}
```

**Notes on Suppression**

- Vulnerabilities ignored by their specific **UUID** are completely excluded from the response.
- If a **Plugin** is ignored, the root `"suppressed"` flag will be `true`.
- If a **Site** or **Server** is ignored, affected sites will be marked with `"suppressed": true`.
- A vulnerability is marked `"suppressed": true` if either the plugin is ignored or **all** affected sites are suppressed.

**Notes on Backport Rules**

- Sites whose installed version is covered by a [backport rule](#vulnerability-backport-rules) are not affected: they are listed in `"patched_sites"` instead of `"sites"`.
- A vulnerability whose affected sites are all patched is excluded from the response, so `"patched_sites"` only appears while some site is still affected.
- In `GET /vulns/core`, a vulnerability is excluded from a core version's report if a backport rule covers that version.

**Core vulnerability UUIDs**

The wpvulnerability.net core feed lists all of a version's vulnerabilities under one shared UUID, named after the version. jman gives each one its own `uuid`, derived from its source IDs, so the same vulnerability has the same `uuid` in every core version, and uses the first non-CVE source name as its `name`. The feed's UUID is kept in `feed_uuid`. Ignore entries and backport rules made with a `feed_uuid` still apply, to all of that version's vulnerabilities.

### Vulnerability Exposures

An exposure is one site running a vulnerable version of a plugin (or of WordPress core). jman-api syncs them on the refresh scheduler's slow tick: an exposure opens when a site runs an affected version and resolves when it no longer does (it updated, removed the plugin, or an ignore entry or backport rule now covers it). See `docs/vuln-workflow.md`.

`GET /vulns/exposures` (Protected: `basic`)

Returns exposures grouped by plugin, or by core version.

**Query Parameters**
| Parameter | Type | Description |
| :--- | :--- | :--- |
| `status` | string | `open` (default) or `resolved`. |
| `days` | int | For `resolved`: how many days back to list, 1–365 (default 30). |

**Response (200 OK)**

```json
[
	{
		"kind": "plugin",
		"slug": "gigpress",
		"name": "GigPress",
		"closed": true,
		"closed_reason": "security-issue",
		"closed_date": "2022-12-27",
		"last_updated": "2021-12-03T19:40:00Z",
		"max_cvss": 7.2,
		"fix_available_count": 1,
		"no_fix_count": 1,
		"overdue_count": 1,
		"vulnerabilities": [
			{ "uuid": "...", "name": "GigPress <= 2.3.10 - SQL Injection", "cvss": 7.2, "fixed_in": "2.3.11", "unfixed": false, "link": "https://..." }
		],
		"sites": [
			{
				"id": 12,
				"kind": "plugin",
				"slug": "gigpress",
				"site_id": "uuid",
				"site_name": "example.com",
				"version": "2.3.10",
				"vuln_uuids": ["..."],
				"max_cvss": 7.2,
				"fix_state": "fix_available",
				"fixed_in": "2.3.11",
				"fix_available_since": "datetime",
				"due_at": "datetime",
				"overdue": true,
				"first_seen_at": "datetime",
				"last_seen_at": "datetime",
				"resolved_at": null
			}
		]
	}
]
```

- Core groups have `kind` `core`, `slug` `wordpress` and the core `version`; there is one group per installed core version.
- `fix_state` is `fix_available` when every applicable vulnerability has a fixed version (for core: the site has a core update), with the lowest one in `fixed_in`. Otherwise it is `no_fix`, and `possible_fix_version` may name a newer available version outside every affected range, which may or may not fix them.
- A fix-available exposure is due `vulnDue*Days` after `fix_available_since`, by its highest CVSS (see `README_API.md`), and `overdue` after that. No-fix exposures are never due.
- `closed*` and `last_updated` come from the plugin's wpvulnerability.net record.
- Groups with overdue sites come first, then by highest CVSS; overdue sites come first in a group.

- An open exposure with a mute has it in `mute` (see below). A muted site never counts toward `overdue_count`, and the group's `muted_count` counts its muted sites.

`GET /vulns/exposures/summary` (Protected: `basic`)

Counts the open exposures, for badges. `overdue` and `no_fix` leave muted exposures out; `needs_review` counts mutes past their review date.

**Response (200 OK)**

```json
{ "groups": 14, "exposures": 52, "overdue": 3, "no_fix": 9, "muted": 4, "needs_review": 1 }
```

### Vulnerability Mutes

A mute accepts the risk of one plugin (or core) exposure on one site, with a reason: the exposure doesn't count as overdue. jman-api lifts a mute on its slow tick when:

- a vulnerability applies that wasn't there when it was muted or last confirmed,
- it was muted while there was no fix, and a fix (`fix_available`) or a new `possible_fix_version` shows up,
- the site is no longer affected (and wasn't resolved within the last 24 hours, so a site missing from one refresh keeps its mute).

90 days after it was made or last confirmed, an active mute becomes `needs_review`: it still keeps the exposure from counting as overdue until someone confirms it again or unmutes it. Lifted mutes are kept.

`GET /vulns/mutes` (Protected: `basic`)

Returns the open mutes (`active` and `needs_review`), soonest review first; with `?status=lifted`, the mutes lifted in the last `?days=` days (default 30, max 365), newest first.

**Mute Object**

```json
{
	"id": 3,
	"kind": "plugin",
	"slug": "gigpress",
	"site_id": "uuid",
	"reason": "Waiting for the client to test 2.3.11 on staging",
	"status": "active",
	"fix_state_at_mute": "fix_available",
	"vuln_uuids_at_mute": ["..."],
	"possible_fix_at_mute": "",
	"review_at": "datetime",
	"lifted_at": null,
	"lifted_reason": "",
	"created_at": "datetime",
	"created_by": "username",
	"updated_at": "datetime",
	"updated_by": "username",
	"site_name": "example.com",
	"name": "GigPress",
	"version": "2.3.10"
}
```

`site_name`, `name` and (for an open exposure) `version` are only set by this endpoint. `updated_by` is `system` when jman-api lifted the mute or put it up for review.

`POST /vulns/mutes` (Protected: `execute`)

Mutes the open exposure of a plugin (or core, slug `wordpress`) on a site.

**Request Body**

```json
{ "kind": "plugin", "slug": "gigpress", "site_id": "uuid", "reason": "..." }
```

Returns `201 Created` with the mute; `400` without a reason, `404` if the site has no open exposure for it, `409` if it is already muted.

`POST /vulns/mutes/{id}/confirm` (Protected: `execute`)

Keeps an open mute for another 90 days with a new `reason` (`{ "reason": "..." }`), recording the exposure as it is now. Returns the mute; `409` if the site is no longer affected.

`DELETE /vulns/mutes/{id}` (Protected: `execute`)

Lifts an open mute (`lifted_reason` "Unmuted by <user>"). Returns `204 No Content`; `404` if it isn't open.

### Vulnerability Backport Rules

`GET /vuln-backports` (Protected: `basic`)
`POST /vuln-backports` (Protected: `edit`)
`DELETE /vuln-backports/{id}` (Protected: `edit`)

A backport rule records that a vulnerability was fixed in a release the vulnerability database doesn't list: installed versions within `branch` that are at least `min_version` are not affected. A vulnerability can have one rule per branch. Rules can't be edited; delete and recreate them instead.

**Backport Rule Object**

```json
{
	"id": 1,
	"type": "plugin",
	"slug": "woocommerce",
	"vuln_uuid": "...",
	"branch": "11.1",
	"min_version": "11.1.2",
	"reason": "Fix backported in 11.1.2",
	"created_at": "datetime",
	"created_by": "username",
	"updated_at": "datetime",
	"updated_by": "username",
	"matched_sites": 3
}
```

- `type` is `plugin` or `core`; `slug` is required for plugin rules and empty for core rules.
- `matched_sites` is the number of sites whose installed version the rule currently matches.

**Create Request**

`type`, `slug`, `vuln_uuid`, `branch`, `min_version` and `reason` as above. `branch` and `min_version` are dotted numbers, and `min_version` must lie within `branch` and have more segments than it.

**Create Response (201 Created)**

```json
{
	"rule": { "...": "Backport Rule Object" },
	"warnings": ["Version 11.2.0 is outside the vulnerability's affected range, so the rule has no effect."]
}
```

Warnings flag rules that can't be verified against cached vulnerability data or look like they'd have no effect; the rule is saved anyway. A malformed rule returns `400`, and a second rule for the same vulnerability and branch returns `409`.

---

## AI Gateway

Advisory AI agents that run on Claude (see `docs/ai-gateway.md`). A run reads jman's data and returns an answer; it never changes anything. Runs are queued and run in the background, two at a time.

### Status

`GET /ai/status` (Protected: `basic`)

```json
{ "enabled": true, "fake": false, "daily_budget_usd": 10, "spent_today_usd": 0.42 }
```

`enabled` is false with a `reason` when the gateway is off (`aiEnabled`, `anthropicApiKey` or `aiZdrConfirmed` unset). `fake` is set in local development, where runs get canned answers. Spend is the estimated cost of today's runs (UTC).

### List Agents

`GET /ai/agents` (Protected: `basic`)

```json
[
	{
		"name": "vuln-rank",
		"version": "1",
		"description": "Ranks the open vulnerability exposure groups ...",
		"model": "claude-opus-5-5",
		"effort": "high",
		"tools": [],
		"input_schema": { "type": "object", "properties": { "keys": { "type": "array", "items": { "type": "string" } } } },
		"schedule_hours": 24,
		"batch": true
	}
]
```

### Run an Agent

`POST /ai/agents/{name}/runs` (Protected: `execute`)

**Query Parameters**
| Parameter | Type | Description |
| :--- | :--- | :--- |
| `wait` | int | Seconds to wait for the run to finish, 0–120 (default 0). |

**Request Body** (optional)
```json
{ "input": { "keys": ["plugin:contact-form-7", "core:6.4.1"] }, "batch": false }
```

`batch: true` sends the run through the Message Batches API: half price, but the result can take up to 24 hours. Only for agents whose `batch` is true in `GET /ai/agents` (agents whose requests hold no personal data); `400` otherwise. A batched request that looks like it holds personal data is sent through the regular API instead, and the run's `batch` is then false.

Answers `200 OK` with the finished run, or `202 Accepted` with the run still `queued` or `running`; poll `GET /ai/runs/{id}`. `400` for invalid input, `404` for an unknown agent, `503` when the gateway is off.

**Run object**
```json
{
	"id": "01a1a204-25d5-7d12-a4c5-a1837840e007",
	"agent": "vuln-rank",
	"agent_version": "1",
	"model": "claude-opus-5-5",
	"status": "succeeded",
	"input": {},
	"batch": false,
	"output": { "rankings": [ { "key": "plugin:contact-form-7", "rank": 1, "priority": "P1", "score": 92, "action": "update_now", "rationale": "In CISA KEV; unauthenticated SQL injection on 12 production sites.", "confidence": "high" } ] },
	"stop_reason": "end_turn",
	"turns": 1,
	"usage": { "input_tokens": 1800, "output_tokens": 6100, "cache_read_input_tokens": 0, "cache_creation_input_tokens": 2400 },
	"cost_micros": 141200,
	"requested_by": "alice",
	"trigger": "api",
	"created_at": "2026-11-03T15:25:33Z",
	"started_at": "2026-11-03T15:25:33Z",
	"finished_at": "2026-11-03T15:26:20Z"
}
```

`status` is `queued`, `running`, `succeeded`, `failed`, `refused` (the model declined; `refusal_category` says why) or `canceled`. `error` explains a failed or refused run. A batched run has `batch: true` and, once submitted, `batch_id`; it stays `running` until its batch ends. `reused_from` is set when the run reused the result of an identical recent request instead of calling the model. `cost_micros` is the estimated cost in millionths of a US dollar. `GET /ai/runs/{id}` adds `steps`, the tool calls of an agent with tools.

### List Runs

`GET /ai/runs` (Protected: `basic`)

Newest first, without `steps`.

**Query Parameters**
| Parameter | Type | Description |
| :--- | :--- | :--- |
| `agent` | string | Only this agent's runs. |
| `status` | string | Only runs with this status. |
| `limit` | int | 1–500 (default 50). |

### Get a Run

`GET /ai/runs/{id}` (Protected: `basic`)

### Cancel a Run

`POST /ai/runs/{id}/cancel` (Protected: `execute`)

Cancels a queued or running run and returns it. `409` when it has already finished.

## Plugin Update Operations

Plugin and core updates run as background jobs (`POST /plugin-update-jobs`, `POST /sites/{id}/core-update`; progress via `GET /update-jobs`). Queueing them requires the **`execute`** level.

Every job has `id`, `kind`, `site_id`, `status` (`queued`, `running`, `done`, `failed`, `interrupted`), `priority` (`low`, `normal`, `high`, `urgent`), `results`, `error`, `created_by` and the timestamps. Queued jobs from `GET /update-jobs` and `GET /update-jobs/{id}` also have `position`, their approximate place in the queue (1 runs next), and plugin update jobs that ran together in one WP-CLI call have `batch_id`, the first job's ID (see [Queue](#queue)). What the job changes is in `payload`, whose shape depends on `kind`:

| `kind` | `payload` |
| :--- | :--- |
| `plugins`, `activate`, `deactivate`, `delete`, `uninstall` | `{"plugins": [{"name": "akismet", "old_version": "5.0"}], "allow_major": false}` |
| `core` | `{"target": "minor", "allow_major": false}` |
| `install` | `{"source": "akismet", "activate": true}` |
| `user_create` | `{"login": "jco", "email": "jco@example.com", "role": "administrator"}` |
| `user_delete` | `{"user_id": 7, "login": "mainwp", "email": "mainwp@example.com", "reassign": "admin"}` |

After a plugin, ZIP or core job (or plugin update jobs that ran together) that updated something, jman-api deletes the site's cached rewrite rules and Polylang Pro's cached URL slugs (on every site of a multisite network), which WordPress rebuilds on the next page load, as re-saving Settings → Permalinks does: an update doesn't run a plugin's activation hook, so routes it adds or changes would otherwise 404. It runs before the update text diff's after fetch, which then finds URLs that are still broken. A failed reset is logged and doesn't fail the job.

`error` and each result's `error` are short messages: wp-cli's own `Error:` and `Warning:` lines, without the PHP notices and warnings it passes through from the site's code. When a plugin, ZIP or core update fails, or wp-cli reports an update whose version didn't change (the result keeps `Updated`, with the old version as `new_version` and a `note`), the job keeps the full output: `GET /update-jobs/{id}` returns it as `calls`, one entry per wp-cli command with `args` (without jman's global arguments), `stdout`, `stderr`, `error` and `duration_ms`, each stream capped at 256 KiB. `GET /update-jobs` leaves `calls` out and sets `has_output`. Plugin update jobs that ran together (`batch_id`) each get the output of their shared call. Every update attempt also goes in jman-api's update log (`docs/update-log.md`).

A failed plugin, ZIP or core update's result has `cause` when wp-cli's output says what went wrong, and sometimes `cause_detail`:

| `cause` | Meaning | `cause_detail` |
| :--- | :--- | :--- |
| `requirements` | The update needs a newer WordPress or PHP (normally skipped beforehand; see `update_blocked`) | `WordPress 7.0`, `PHP 8.0` |
| `no_package` | WordPress has no download for the update: for a premium plugin, nearly always a license that isn't active on the site | |
| `download_failed` | The download failed | The HTTP reason, e.g. `Unauthorized` |
| `site_error` | WordPress failed with a PHP fatal error, so nothing could be updated | Where it happened, e.g. `plugins/polylang-wc` |
| `files` | Files couldn't be written, copied or removed (permissions, disk space, a leftover directory) | |
| `bad_package` | The download isn't an installable plugin | |
| `update_locked` | WordPress was already running another update | |
| `timeout` | wp-cli didn't finish in time | |
| `connection` | The server couldn't be reached over SSH | |

One `wp plugin update` call updates all of a job's plugins, and wp-cli's warnings go to every plugin that failed in it. So when several plugins failed in one call, a requirement warning (`<slug>: This update requires …`) only counts for the plugin it names, and a download or install message only when the output holds one kind of them; with several kinds, the results get no `cause`. A timeout, a lost connection, a fatal error or WordPress's update lock stops the whole call, so it is every failed plugin's cause.

Updates and installs run with the WordPress messages this reads kept in English (an `--exec` `gettext` filter on just those strings). Output from before that, or from a wp-cli too old for the filter, is only read in English, plus the Finnish and Swedish "Update package not available."

### Queue

Jobs run one at a time per site, in the order they were queued, at most two at a time per server. Sites are ranked by the highest priority among their queued jobs; among equal ranks, servers take turns. Low jobs count as normal after 30 minutes. Plugin update jobs queued back to back on a site run together in one WP-CLI call. See `docs/update-queue.md`.

By default, a request for one site queues `high` jobs and a request for several sites `normal` jobs; the nightly core update is `low`. `POST /plugin-update-jobs` takes an optional `"priority"` for all its jobs (`urgent` needs `admin`, else `403`), and `"bulk": true` for one of many requests in an update of several sites, which gets the several-sites default. Without `"priority"`, a job whose site has an open vulnerability exposure for one of its plugins is `high`.

`PATCH /update-jobs/{id}` (Protected: `execute`) changes a queued job's priority: `{"priority": "high"}`. `urgent` needs `admin` (`403`). Returns the job, or `409` if it isn't queued (any more).

### Get Available Plugin Updates for a Site

`GET /sites/{id}/plugin-updates` (Protected: `execute`)

Calls WP-CLI live to fetch the current list of plugins that have updates available on the specified site.

**Path Parameters**
| Parameter | Type | Description |
| :--- | :--- | :--- |
| `id` | integer | Site ID |

**Response (200 OK)**

```json
[
	{
		"site_id": 123,
		"name": "akismet",
		"status": "active",
		"version": "5.0.0",
		"update": "5.1.0",
		"autoUpdate": false
	}
]
```

Returns an empty array if no updates are available.

A plugin whose update needs a newer WordPress or PHP than the site has (wp-cli's `update` field is `unavailable`) also has `update_blocked`, wp-cli's reason, e.g. `"This update requires WordPress version 7.0, but the version installed is 6.9.12."`. The PHP version is the one wp-cli runs on. Every plugin list (`GET /sites/{id}/plugins`, the agent's data) carries it. Update jobs don't pass such a plugin to wp-cli, which would refuse it: its result has status `"Skipped (requirements)"` and the reason (without its full stop) as its `note`. A core update job that changed the version refreshes the site's plugin list, so updates waiting for it become available.

A plugin whose update WordPress has no download for (wp-cli's `update_package` is empty) has `"update_no_package": true`. For a premium plugin that nearly always means its license isn't active on the site, and the update fails with the cause `no_package`. It's only a warning: some updaters supply the download only once it starts, so such updates are still run. The package URL itself, which often carries a license key, is never stored or sent on; with a wp-cli too old for `--fields` the flag is left out.


### Live Reads of a Site

These run WP-CLI on the site over jman-api's SSH, so they need `execute` and take a few seconds. A failed read returns `502`, an unknown site `404`.

- `GET /sites/{id}/plugins/live`: all of the site's plugins, in the format of `GET /sites/{id}/plugins`. They are stored as the refresh would store them, so changes made outside jman go to the update ledger.
- `GET /sites/{id}/plugins/details`: every plugin's `name` (slug), `title`, `version`, `status`, `author` and `update_version`, as `wp plugin list` reports them.
- `GET /sites/{id}/plugins/{slug}/info`: one plugin's `name`, `slug`, `version` and `author` as `wp plugin get` reports them; `404` if it isn't installed, `400` for an invalid slug.
- `GET /sites/{id}/users/live`: the site's users, in the format of `GET /sites/{id}/users`, stored as the refresh would store them.

### Update Locks

Sites that may not freely update can be **update-locked**: a site lock (empty `plugin`) covers WordPress core and every plugin on the site, a plugin lock covers one plugin on one site. Locked items only get **fix releases**:

- Plugins are updated with `wp plugin update --patch`: the newest stable release with the same `major.minor` version (9.3.0 → 9.3.3, even when 9.4.1 is the latest), looked up on WordPress.org. Only plugins whose pending update package comes from `downloads.wordpress.org` are updated this way; others (premium plugins, plugins with their own updater) are held back.
- Core only gets `minor` updates (6.6.1 → 6.6.2).

Locks are checked when a job runs, not when it is queued. A held-back plugin's job result has status `"Skipped (locked)"`; if it is still vulnerable, its `note` names the version the vulnerability database records as the fix.

A bigger update needs `"allow_major": true`: accepted on `POST /plugin-update-jobs` only for a single job with a single plugin (so bulk updates can't bypass locks), and on `POST /sites/{id}/core-update` with `"target": "major"`. Without it, a major core update on a locked site is refused with `409 Conflict`. The lock stays in place after such an update.

Locks only restrict jman's own updates. WordPress's automatic updates are reported so the UI can warn about them: the site's `wp_flags.auto_update_core` (`"true"` means major core updates are automatic; `""` means unknown) and each plugin's `autoUpdate`.

#### List Update Locks

`GET /update-locks` (Protected: `basic`)

Locks are also included in each site of `GET /sites` as `update_locks`.

```json
[
	{
		"id": 3,
		"site_id": "6467c171-4e72-5d82-b430-fb50868b9bf1",
		"plugin": "woocommerce",
		"comment": "Custom checkout, test updates on staging first",
		"created_by": "niklas",
		"created_at": "2026-10-08T12:00:00Z"
	}
]
```

#### Lock a Site or Plugin

`POST /sites/{id}/update-locks` (Protected: `execute`)

| Field | Type | Required | Description |
| :--- | :--- | :--- | :--- |
| `plugin` | string | No | Plugin slug; empty or missing locks the whole site |
| `comment` | string | No | Why it is locked (up to 1000 characters) |

Locking something already locked replaces the lock's comment and author. Returns the lock (`201 Created`), or `404` if the site isn't reachable over WP-CLI.

#### Remove a Lock

`DELETE /update-locks/{id}` (Protected: `execute`)

Returns `204 No Content`, or `404` if the lock doesn't exist. Removing a site lock leaves the site's plugin locks in place.

### Update Text Diff

Plugin update, plugin install (including ZIP update) and core update jobs compare the site's visible text before and after the change: the frontpage plus the site's extra pages, each fetched twice before the job (lines that differ between those two are noise) and once after, past the page cache. See `docs/update-text-diff.md`. The check only reports; it never fails or blocks a job.

`GET /update-jobs/{id}` returns the full diff as `text_diff`; `GET /update-jobs` leaves it out and gives `text_diff_summary` (`status`, `pages`, `changed`, `errors`, `no_baseline`). Other kinds of job have neither.

```json
"text_diff": {
	"status": "done",
	"pages": [
		{
			"path": "/",
			"outcome": "changed",
			"hunks": [
				{"lines": [
					{"kind": "context", "text": "Yhteystiedot"},
					{"kind": "removed", "text": "EN"},
					{"kind": "added", "text": "EN\" >"}
				]}
			],
			"hidden": 2
		},
		{"path": "/en/", "outcome": "error", "error": "WordPress error page (HTTP 500)"}
	]
}
```

`GET /update-jobs/text-diffs` (Protected: `basic`) lists the jobs with a text diff created in the last `?days=` days (1–7, default 7), newest first, with only `text_diff_summary`. The web UI's update review uses it.

- `status`: `running` (baseline taken; the job or the after fetch is still going), `done`, or `interrupted` (jman-api restarted first).
- `outcome`: `unchanged`, `changed` (text changed, or the URL after redirects did: `final_url_before`/`final_url_after`), `error` (worked before the update, not after) or `no_baseline` (couldn't be fetched before the update; `error` says why).
- `hidden`: changed lines left out as noise or by a mute.

#### Extra Pages

`GET /sites/{id}/text-diff-pages` (Protected: `basic`) lists them (`id`, `site_id`, `path`, `created_at`, `created_by`).

`POST /sites/{id}/text-diff-pages` (Protected: `execute`) adds one: `{"path": "/en/"}`. The path must start with `/` and stay on the site; the frontpage is always compared and can't be added. Up to 20 per site. Returns `201`, `409` if the site already has it, or `404` if the site isn't reachable over WP-CLI.

`DELETE /sites/{id}/text-diff-pages/{pageId}` (Protected: `execute`) returns `204`.

#### Mutes

A mute hides a changed line from a site's later diffs of one page, in one direction, until it expires.

`GET /sites/{id}/text-diff-mutes` (Protected: `basic`) lists the site's mutes, expired ones included; a mute is active while `expires_at` is in the future.

`POST /sites/{id}/text-diff-mutes` (Protected: `execute`)

| Field | Type | Required | Description |
| :--- | :--- | :--- | :--- |
| `path` | string | Yes | The page, e.g. `/` |
| `direction` | string | Yes | `added` or `removed` |
| `text` | string | Yes | The line as shown in the diff. Stored normalized (`line`): digits become `#` and month and weekday names `<d>`, so the mute still matches when only those change |
| `reason` | string | No | Up to 500 characters |
| `days` | integer | No | 1–365; defaults to the `textDiffMuteDays` setting (30) |

Returns the mute (`201 Created`).

`DELETE /text-diff-mutes/{id}` (Protected: `execute`) ends a mute now and keeps it for the record. Returns `204`.

---

## Error Handling

The API returns a standard error object for all non-2xx/3xx responses:

```json
{
	"error": "Descriptive error message"
}
```

### Common Status Codes

- `200 OK`: Success
- `201 Created`: Successfully created a record
- `204 No Content`: Successfully deleted a record
- `400 Bad Request`: Validation error or malformed JSON
- `401 Unauthorized`: Missing or invalid JWT token
- `403 Forbidden`: Insufficient user level (permissions error)
- `404 Not Found`: Record does not exist
- `409 Conflict`: Username already exists
- `429 Too Many Requests`: Login rate limit exceeded
- `500 Internal Server Error`: Server-side error
