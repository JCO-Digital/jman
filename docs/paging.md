# Paging

Planned 2026-12-21. jman replaces PagerDuty: it keeps the on-call rotation
and escalation itself and wakes people with a phone call that reads the
alert aloud. It is built and tested in **simulation mode**, then replaces
PagerDuty in one switch. The two never page at once.

Phases 1 and 2 are built (simulation). The switch, the heartbeat and an
optional Android app are still to come. This document is the plan; update
it as phases land.

## Today (PagerDuty)

`internal/pagerduty` sends Events API v2 trigger and resolve events for
uptime checks (after `pagerdutyEscalationMinutes`), security incidents
(`scanPagerDutySeverity`) and critical Alertmanager alerts. Acknowledging or
closing the alert in jman resolves the PagerDuty alert. PagerDuty decides who
is on call, escalates and calls.

## On call

- **Rotation:** jman users take turns, one shift each (7 days by default),
  handing over at a time of day in a time zone (09:00 Europe/Helsinki by
  default). Shifts are counted in calendar days, so the handoff time holds
  across daylight saving changes. Stored as the system setting
  `oncall_rotation`.
- **Overrides:** someone on call instead of the rotation from one time to
  another (`oncall_overrides`). Where overrides overlap, the newest wins.
  Edit users add and remove them.
- **Backup:** the next person in the rotation after whoever is on call. When
  an override puts someone outside the rotation on call, the backup is the
  rotation's own person.
- **Phone numbers:** each user sets their own in Account → On Call
  (`oncall_phone`, E.164), with a "Test call me" button. Someone without one
  is skipped, and the skip is logged on the page.

Account → On Call (everyone) shows who is on call now and the next 6
weeks, with your own phone number. Settings → On Call (editors and
admins) shows them with the overrides, the rotation and the policy;
editors add overrides, admins edit the rotation and the policy.

## Escalation

The policy (`paging_policy`) is a list of steps, each at a number of
minutes after the alert: call the on-call person, the backup, or everyone
in the rotation. After the last step, that step repeats every
`repeat_minutes` (0: never) until someone acknowledges the alert or it
resolves. The default:

1. at 0 minutes, call the on-call person
2. at 5, call them again
3. at 10, call the backup
4. at 20, call everyone, and repeat every 10 minutes

A **page** (`pages`) is one alert being paged. Every call is a row in
`page_notifications`, with the provider's call ID, its result and the
keypress. A loop in jman-api runs due steps every 10 seconds. Its state is
in the database, so a restart picks up where it left off.

A page ends when someone acknowledges it (by pressing 1 on a call, or in
jman) or when it resolves. Calls already ringing carry on, and pressing 1
on one of them says who acknowledged first.

## The call

Sinch's Voice API in Europe (`calling-euc1.api.sinch.com`), English
text-to-speech, from `sinchCallerId`. Sinch accepts a call without a caller
ID but never connects it.

A custom callout connects the number (ICE `connectPstn`) and, when it is
answered, runs a menu (ACE `runMenu`): "This is a test. jman alert. Site
example.fi is down. Triggered at 02:10. Press 1 to acknowledge. Press 2 to
hear this again." The menu repeats twice. The keypress (PIE) and the call's
end (DiCE) come to `POST /api/paging/sinch/callback`, which checks Sinch's
signature: an HMAC-SHA256 with the application secret over the method, the
body's MD5, the content type, `x-timestamp` and the path. Callbacks more than
10 minutes old are refused. If a proxy changes the path, the signature no
longer matches.

A call that is answered without a keypress counts as not answered, and the
policy moves on.

`internal/caller` holds the Sinch client and a fake that only logs. It has
no database, so jman-heartbeat can share it. Without
`sinchApplicationKey`, jman-api uses the fake. In local-dev, the Simulate
Paging tab then has "Press 1" and "No keypress" buttons on each call.

**SMS is left out for now.** Sinch's SMS REST API (batches) is closed to new
integrations, and new ones go through its Conversation API. The call reads
the alert, and jman shows the details.

### Setting up Sinch

1. Create a Voice application in the Sinch dashboard and rent or verify a
   number to call from.
2. Set the application's callback URL to
   `https://<jman-api>/api/paging/sinch/callback`.
3. Set `sinchApplicationKey`, `sinchApplicationSecret` (base64, as the
   dashboard shows it) and `sinchCallerId` in jman-api's config, and
   restart it.
4. Use "Test call me" in Account → On Call, then simulate an alert in
   Settings → Simulate Paging and press 1.

Sinch's documentation recommends its Voice API v2 for new projects. jman
uses the v1 callout, which works for a new account: on 2026-12-21 a test
call, and a simulated alert acknowledged by pressing 1, went through
end to end. Both callbacks (the keypress and the call's end) arrived signed
and passed the check, with the secret as the dashboard shows it.

A **trial account** calls only the number it signed up with: verifying
another number isn't enough, and calls to it fail with `40300 Destination
is forbidden`. It calls from a Sinch test number. Production needs an
upgraded account (top-up from €10, the first payment checked by hand) and
a rented number as `sinchCallerId`.

For a local test, run `make local-dev` with the Sinch keys in
`.local-dev.toml`, expose jman-api with `cloudflared tunnel --url
http://localhost:8080`, and set the tunnel's URL plus
`/api/paging/sinch/callback` as the app's callback URL.

On-call people should save the caller ID as a contact and let it through
Do Not Disturb (Emergency Bypass on iPhone, starred contacts on Android).

## Simulation mode

`pagingMode` is `simulation` (the default). Real alerts go to PagerDuty
exactly as before and never page through jman. `live` is accepted but does
nothing yet, apart from a log line.

Settings → Simulate Paging (admin) creates a simulated alert (site down,
security incident or alert, about a site or server, with optional words to
read aloud). It pages through the real rotation and policy with real calls,
which start with "This is a test". Each page shows its calls: who was called
when, at which number, and the provider's result and keypress. Admins can
acknowledge or resolve a page as the alert would. The tab stays after the
switch, for testing later.

## Phases

1. **Built:** rotation, overrides, escalation policy, settings UI, pages
   and the escalator, with a fake caller.
2. **Built and tested with a trial account:** the Sinch caller and its
   signed callback, "Test call me", the Simulate Paging tab. Still to do:
   upgrade the account, rent a number, and test with real calls in
   production.
3. **Switch:** `pagingMode = live`. The three callers page through jman:
   uptime after `pagerdutyEscalationMinutes` (renamed), security incidents
   at `scanPagerDutySeverity` (renamed), and critical Alertmanager alerts.
   Acknowledging or closing the alert acknowledges or resolves its page, and
   pressing 1 acknowledges the alert. `internal/pagerduty`, its config keys
   and the `pd_*` names go.
4. **Heartbeat:** a small binary (`cmd/jman-heartbeat`) on one of our other
   servers, without a database, keeping the last heartbeat in memory and a
   file. Every minute jman-api sends it a heartbeat with a shared token,
   carrying the current on-call person's name and phone number. After 5
   minutes without one, it calls that person once ("jman is not
   responding"), with a plain call and no menu, since the menu's keypress
   would go to jman-api. It has its own Sinch credentials.
5. **Android app** with alarm-stream alerts, only if calls aren't enough.

## Not in scope

Incidents (`major_incidents`) never page automatically. A "page the on-call
person" button on an incident may come later.
