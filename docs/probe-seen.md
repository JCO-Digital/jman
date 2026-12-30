# Do our probes reach our server?

Customers sometimes move a site away without telling us. The uptime check
keeps passing, because the new host answers it. Comparing IP addresses doesn't
show this: some sites are behind Bunny CDN or our edge load balancer.

Instead, jman-agent looks for jman's own requests in each site's access log.
They go through public DNS, so if a site answers them and none reach the log
on our server, the site is probably hosted somewhere else.

## What is recorded

jman's requests are those with a `jman/` user agent or the
`jman_cache_bypass` parameter: uptime checks and update text diffs. The agent
leaves them out of the traffic numbers, but keeps the time of the newest one
and reports it as `last_probe_seen_at`. `""` means the logs hold none. The
field is left out when the agent didn't read the live log to its end, e.g.
because the site has no `access.log`.

jman-api stores it in `site_probe_seen`, and `GET /api/sites` returns it as
`probe_seen`:

| Field | |
|---|---|
| `last_seen_at` | When the newest request was made, `null` if none has been seen |
| `first_checked_at` | When the agent first reported having looked |
| `checked_at` | When it last did |

`jman mail provision` uses it to warn when it would move a copy that the
domain doesn't lead to (`internal/updatejobs/mail_live.go`). Nothing else acts
on it: no alerts and nothing in the UI.

## Reading it

An old or missing `last_seen_at` only means the site has moved if, since then:

- `checked_at` is recent (the agent is still reading the log),
- the site's uptime check isn't paused, and got HTTP responses. During an
  outage a missing probe proves nothing,
- the probe isn't answered from a cache in front of the server. With Bunny,
  `monitorCacheBypass` (or the check's own setting) must be on, and the pull
  zone must include the query string in its cache key,
- the site's access log is on.

Sites without an agent (bojaco sites, SSH-only servers) have no `probe_seen`.
