# Incidents

Planned 2026-12-16. Bigger incidents are handled today with a Slack workflow
that creates a channel and invites people. jman takes this over: an incident
is opened by a person, worked in jman and its own Slack channel, and closed
with a report.

All four phases are built: incidents in jman, Slack channels, the nag
and the AI agents. This document is the plan; update it as phases land.

## Terms

jman's `incidents` table already holds **alerts**: uptime, security and
Alertmanager incidents that open and resolve themselves. The new feature is
called **incidents** in the UI and `major_incidents` in the code and
database. The existing ones are renamed **alerts** in the UI only; the
`incidents` table and its API keep their names.

## Decisions

- **Always opened by a person.** Anyone with the `edit` level or higher
  starts one, from scratch or by escalating an alert. Nothing opens an
  incident automatically.
- **Escalation links alerts.** "Escalate" on an alert opens the incident form
  filled in from the alert and links the two. Several alerts can link to one
  incident (a server dies and ten sites go down). An alert can also be linked
  to an incident that is already open.
- **Visible to the incident's team and admins.** The team is the lead, the
  members and whoever opened it. Other users don't see the incident; an alert
  linked to one shows only that it was escalated.
- **Every incident gets a Slack channel.** The channel ID ties Slack messages
  to the incident, so people can work in Slack or in jman and both count.
  Inviting the team is optional. The channel is private, matching the
  visibility above.
- **The channel is archived on close** and unarchived on reopen.
- **Three severities** (decided 2026-12-17), lowest first:
  - `warning`: limited reach: degraded or partly broken with a
    workaround, one non-critical feature, a non-production site, a risk
    not yet harmful, or already contained.
  - `major`: one important site down or badly broken, or a key function
    partly broken. Needs work now, but isn't all hands.
  - `critical`: many sites, or a key function such as checkout, login or
    data, down for clients now. The team drops everything.

  Alerts keep their own scale (`warning`/`critical`). Escalating sets the
  form's severity from the alert: a site down is `major`, a critical
  security finding `major`, a critical Alertmanager alert `critical`
  (it may be a whole server), anything else `warning`.
- **Incidents never page PagerDuty automatically**, whatever their
  severity. They are opened by people who are already responding; PagerDuty
  stays with alerts, and an alert escalated to an incident keeps its own
  page as it is.
- **The lead is a jman user.** Slack is reached through each user's
  `slack_id` setting. Without one, jman falls back to mentioning the user by
  name in the incident channel.
- **The team can include people who aren't jman users.** They are added as
  Slack members of the workspace, picked from a Slack user search. They are
  invited to the channel and their messages come to the timeline, but they
  can't open the incident in jman: visibility in jman is for jman users on
  the team, and admins.
- **The clock is two timeline markers.** `opened` and `closed` entries have
  an editable time, so "it actually started at 02:10" is recorded by moving
  the marker. They don't have to be the first and last entries. Time to
  closure is `closed` minus `opened`.
- **Reopening is allowed.** It adds another `opened`/`closed` pair. Time to
  closure is the sum of the open periods; the report shows each period.
- **Markers stay in order.** The API refuses a marker time that breaks the
  sequence: markers alternate `opened`, `closed`, `opened`…, starting with
  `opened`, and open periods don't overlap. Only the newest period may be
  without its `closed`.
- **The lead is nagged when nothing happens.** After X minutes without
  activity jman sends the lead a direct message in Slack, or with no
  `slack_id` an @mention in the incident channel. X is a setting per
  severity: 15 minutes for critical, 30 for major, 60 for warning. Any
  timeline entry from jman or any message in the channel is activity.
- **Monitoring nags once a day.** While the status is `monitoring`, the nag
  comes at the lead's `slack_reminder_time` (the task reminder setting in
  Account settings, default 10:00), and only when there has been no activity
  in the last 24 hours.
- **The report is a template**, filled in at close, and exported as PDF.
  It goes to customers and partners, so its timeline is written for them:
  by hand or drafted by AI, never copied from the incident's timeline. The
  incident keeps the actual record.
- **Web UI only.** The `jman` CLI gets no incident commands.
- **AI is advisory** and goes through the AI gateway (`docs/ai-gateway.md`):
  its agents suggest and draft, people decide. Channel messages can hold
  personal data, so these agents are never batched.

## Data

All in `api.db`.

### `major_incidents`

| Column | Notes |
| --- | --- |
| `id` | Integer; shown as `INC-<id>` |
| `title`, `description`, `impact` | Text |
| `severity` | `warning`, `major` or `critical` |
| `status` | `open`, `monitoring` or `closed` |
| `lead` | jman username |
| `slack_channel_id` | Empty until the channel is created |
| `report_*` | The report fields (see Report) |
| `created_by`, `created_at`, `updated_at` | |

`major_incident_members (incident_id, username, slack_user_id, name)` holds
the team. A jman user has `username` (and `slack_user_id` from their
setting, when set); a Slack-only member has only `slack_user_id` and the
`name` Slack gave. The lead and the creator are always members.

### `major_incident_events`: the timeline

| Column | Notes |
| --- | --- |
| `id`, `incident_id` | |
| `kind` | `opened`, `closed`, `update`, `slack_message`, `status`, `severity`, `lead`, `member`, `details` (title, description or impact changed), `alert_linked`, `alert_unlinked`, `nag`, `ai_draft`, `action` (an action item added, assigned, done, reopened or removed) |
| `occurred_at` | When it happened; editable for `opened`, `closed` and `update` |
| `recorded_at` | When jman stored it; never changes |
| `author` | jman username, or the Slack user for `slack_message` |
| `text` | |
| `slack_ts` | The Slack message `ts` for `slack_message`, empty otherwise |
| `data` | JSON for the kind: old and new value, alert ID; for `action` the item's `action_id` and the assignee's Slack ID as `mention` |

A unique index on `(incident_id, slack_ts)` where `slack_ts` isn't empty
finds a message for its edits and deletions and keeps it from being stored
twice when history is fetched again.

The last activity, which the nag counts from, is the newest `recorded_at`
of a person's entry (not `nag`).

### `major_incident_actions`: action items

| Column | Notes |
| --- | --- |
| `id`, `incident_id` | Deleted with the incident |
| `text` | Multi-line |
| `assignee` | A team member's jman username, or empty |
| `assignee_slack_user_id` | A Slack-only team member, when `assignee` is empty |
| `done`, `done_by`, `done_at` | |
| `created_by`, `created_at`, `updated_at` | |

Action items are the things to do for the incident: a list the team keeps
on the incident page, each with a done box and optionally one team member
it is assigned to. Anyone on the team adds, edits, ticks and removes them.
Adding, assigning, ticking, reopening and removing are timeline entries
(`action`) and go to the Slack channel, which @mentions the assignee; text
edits are only stored. An assignee who leaves the team keeps the item but
is no longer shown.

### Alerts

The `incidents` table gets `major_incident_id`, `0` when not escalated.

## Flow

1. **Start.** The form takes title, description, impact, severity, lead,
   team and "invite the team to the channel". Escalating fills it in from the
   alert. Saving:
   - creates the incident and its `opened` marker;
   - creates the private channel `inc-<id>-<slug of title>` and posts the
     summary with a link to jman; invites the team when asked, and always the
     lead;
   - announces the incident in the security alerts channel
     (`slackSecurityChannel`, or `slackChannel` when unset): its ID, severity and
     lead only, with no title or details, because of the visibility rule.
2. **Work.** Updates written in jman go to the timeline and are posted to
   the channel. Messages in the channel come to the timeline as
   `slack_message`. Status, severity, lead and team changes are logged as
   entries and posted. People added to the team, and a new lead, are
   invited to the channel. The channel keeps its name when the title changes.
3. **Nag** when nothing happens for X minutes, repeated every X minutes until
   there's activity or the incident is closed. In `monitoring`, once a day at
   the lead's reminder time instead.
4. **Close.** Fill in the report; the `closed` marker is added and the
   channel archived. Linked alerts stay as they are; they
   resolve on their own.
5. **Reopen.** A new `opened` marker, the channel is unarchived, the nag
   restarts.

## Report

Sections, each a text field filled in at close:

- Summary
- Impact
- Timeline: written for the report's readers, by hand or from the
  `incident-report` draft; not a copy of the incident's timeline
- Root cause
- Resolution
- Follow-ups

Plus the header: ID, title, severity, lead, team, open periods and time to
closure.

What is written in the close or report form is a draft kept in the
browser (localStorage, per incident) until the report is saved, so closing
the form doesn't lose it; reopening the form restores it, with a Discard
button. An `incident-report` draft that arrives after the form was closed
waits in it too: a toast says it's ready, and it is applied when the form
is opened again. Logging out removes the drafts.

**PDF** comes from a print-styled report page in the web UI, saved as PDF by
the browser. No new dependencies, and the PDF matches the page. If jman has
to produce PDF files itself later (email, API), the options are a Go PDF
library or headless Chromium.

## Slack

jman's Slack today only posts messages (`internal/slack`, `slack-go`). This
needs the bot to create channels and read their messages.

- **Socket Mode** (`slack-go/socketmode`): jman opens a websocket to Slack
  and receives events over it. No public events endpoint, no request
  signing. Needs an app-level token (`xapp-…`, scope `connections:write`),
  a new config `slackAppToken`.
- **Bot scopes added:** `groups:write` (create, invite, archive private
  channels), `groups:history` (read their messages), `chat:write` (has it),
  `im:write` (direct messages to the lead), `users:read`.
- **Events:** `message.groups`, for channels the bot is in. Messages in a
  channel that belongs to an incident become timeline entries; edits and
  deletions update them. Bot messages (jman's own) are skipped.
- **Catching up:** Socket Mode doesn't replay events missed while jman-api
  was down or reconnecting. On every (re)connect jman reads each open or
  monitoring incident's channel with `conversations.history` from its newest
  stored `slack_ts` and adds what's missing.
- **Channel name:** `inc-<id>-<slug>`, lowercase and cut to Slack's 80
  characters. It is set once and kept when the title changes.
- **Only one jman runs Socket Mode**, the API server.
- **Built in** `internal/incidentslack`, started by jman-api when both
  `slackToken` and `slackAppToken` are set; without them incidents have no
  channels and everything else works. Channel changes run one at a time,
  in order, after the change in jman is saved; a failure is logged and
  doesn't undo it. A channel that couldn't be created can be created
  again from the incident.
- **Posted to the channel:** the summary when it's created, updates, and
  status, severity, lead, team and detail changes, closing (with a link to
  the report) and reopening.
- **From the channel:** messages people write, by the team member with
  that Slack ID or by their Slack name, with @mentions and links made
  readable and the common emoji codes (`:+1::skin-tone-2:`) turned into
  emoji (`internal/slackemoji`; custom workspace emoji stay as codes). Edits change the entry; a deletion keeps it with the text
  "(message deleted in Slack)". Catching up after a reconnect reads the
  channel's history, which has no thread replies: those come only as
  events while connected.
- **Slack IDs:** users without `slack_id` keep working through the fallback.
  Slack-only team members are found with `users.list` (cached) and stored
  by Slack user ID.
  `users.toml` has no email addresses, so automatic lookup
  (`users.lookupByEmail`, scope `users:read.email`) would need an email field
  on users first: left for later.

## AI

Agents in `internal/ai/agents/incident`, run through the gateway
(`docs/ai-gateway.md`) on the incident's record: its details, team, open
periods, linked alerts and timeline (nags and deleted Slack messages left
out) and action items, in the server's time zone. They suggest and draft; people review
before anything is used.

- `incident-severity` (effort low): a ✨ Suggest button next to severity
  in the start form suggests warning, major or critical from the title,
  description, impact and escalated alerts, with a reason. One click
  applies it.
- `incident-report` (effort high): ✨ Draft with AI in the report form
  (lead, admins) drafts the six sections for customers and partners:
  without team members' names, chatter, internal hostnames or anything not
  established, which goes to a "check before sending" list instead. It
  fills the empty sections, and asks before replacing written ones.
- `incident-summary` (effort medium): ✨ Status summary on the timeline
  (the team) drafts a short summary for the channel. The person edits it
  and posts it; it becomes an `ai_draft` entry by them (activity for the
  nag) and is posted to the Slack channel. Open action items show what is
  planned.
- `incident-actions` (effort medium): ✨ Suggest on the action items (the
  team) suggests up to ten items not on the list yet, each with a reason
  and, when the record makes it clear, a team member to assign it to. The
  person picks which to add. The report draft's follow-ups start from the
  open action items that matter to customers.

The record holds names and Slack messages, so these agents are
**private** (`Spec.Private`) and never batched: they run only through the
incident routes below, which check the team, and the general AI endpoints
refuse to start them, leave their runs out of lists and answer 404 for
them. The prompts are `severity.md`, `report.md`, `summary.md` and
`actions.md` beside
the agents; the severity definitions in `severity.md` are the team's to
tune. With `aiFake` (local development) they give canned answers.

## Access

| Action | Who |
| --- | --- |
| See an incident and its report | Its team, admins |
| Start an incident, escalate an alert | `edit` and higher |
| Write updates, change details, status and severity, link and unlink alerts, keep the action items | Its team, admins |
| Edit an update | Its author, the lead, admins |
| Change lead or team, close, reopen, edit markers, edit the report | The lead, admins |

Changes to an incident are checked against its team on every request, not
just in the UI. To anyone else an incident looks like it doesn't exist
(404).

## API

Under `/api/major-incidents` (`internal/api/major_incident_handlers.go`):

| Route | |
| --- | --- |
| `GET /` | The incidents the user sees; `filter` is `active` (default), `closed` or `all` |
| `POST /` | Start one: title, description, impact, severity, lead, members, `alert_ids`, `opened_at` |
| `GET /{id}` | The incident with its timeline, linked alerts, action items (`actions`) and the user's `access` |
| `PATCH /{id}` | Title, description, impact, severity, status (`open`/`monitoring`), lead, members |
| `POST /{id}/events` | An update: text and an optional `occurred_at` |
| `PATCH /{id}/events/{eventId}` | An update's text or time, a marker's time |
| `POST /{id}/alerts`, `DELETE /{id}/alerts/{alertId}` | Link and unlink an alert |
| `POST /{id}/close` | The report and an optional `closed_at` |
| `POST /{id}/reopen` | An optional `opened_at` |
| `PUT /{id}/report` | The report's sections |
| `POST /{id}/actions` | Add an action item: `text`, and `assignee` (username) or `assignee_slack_user_id` (team) |
| `PATCH /{id}/actions/{actionId}` | Its `text`, `done`, assignee (both empty unassigns) (team) |
| `DELETE /{id}/actions/{actionId}` | Remove it (team) |
| `POST /{id}/slack-channel` | Create the Slack channel when opening the incident didn't |
| `POST /severity-suggestion` | `incident-severity` on title, description, impact, `alert_ids` (edit level) |
| `POST /{id}/report-draft` | `incident-report` (lead, admins) |
| `POST /{id}/summary-draft` | `incident-summary` (the team) |
| `POST /{id}/summary` | Post a reviewed summary: `text`, `run_id` |
| `POST /{id}/actions-draft` | `incident-actions` (the team) |
| `GET /ai-runs/{runId}` | An incident agent's run: the incident's team, the requester of a severity suggestion, admins |

The AI routes wait up to 60 seconds and answer 200 with the finished run,
or 202 with the run still going, which the UI then polls.

`GET /api/slack/users` lists the Slack workspace's people for Slack-only
team members. `POST /` and `PATCH /{id}` take them as `slack_members`
(Slack user IDs), and `POST /` takes `invite_team`.

Escalating fills the form's start time from the alert's `down_since`. The
web UI has the list (`/incidents`), the incident (`/incidents/<id>`) and the
print-styled report (`/incidents/<id>/report`).

## Phases

0. **Before this (done):** heartbeat checks with the heartbeat off, for
   alert sources that have no heartbeat, and alerts on paused checks
   ignored. Separate change.
1. **Incidents in jman (built):** the tables, the API, start and escalate, the
   timeline, close and reopen, the report page with PDF via print,
   announcements in the security alerts channel. Usable on its own.
2. **Slack channel (built):** Socket Mode, channel create, invite and archive,
   Slack-only team members,
   channel messages in the timeline with history caught up on reconnect,
   updates posted to the channel. Needs the
   Slack app's new scopes and the app-level token.
3. **Nag loop (built):** `internal/incidentslack/nag.go`, checked every
   minute. The intervals are the jman-api settings
   `incidentNagCriticalMinutes` (default 15), `incidentNagMajorMinutes`
   (default 30) and `incidentNagWarningMinutes` (default 60); 0 turns the nag off for open incidents of that severity.
   The once-a-day nag in `monitoring` follows the lead's reminder time in
   the server's time zone, as task reminders do. Each nag is a `nag` entry
   on the timeline. It runs with the Slack channels, so it needs
   `slackAppToken` too; without a Slack ID or a channel there is nowhere to
   nag the lead, and nothing is recorded.
4. **AI agents (built):** severity suggestion, report draft and status
   summary, private to the incident's team.

## Open questions

None at the moment. Answered 2026-12-16: the nag in `monitoring`, the
default intervals, the announcement (ID, severity and lead) and Slack-only
team members. Answered 2026-12-17: the report's own timeline, Slack
history catch-up, channel name and invites on change, marker order, web UI
only.
