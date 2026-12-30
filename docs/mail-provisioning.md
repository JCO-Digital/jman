# Moving sites to the mail router

`jman mail provision` moves a WordPress site from its SMTP2GO or Mailgun
plugin to our mail router (`viesti-router`). The `jcore-viesti` plugin then
sends the site's mail, and only the router has provider credentials.

```sh
jman mail provision <target> --dry-run   # what would be done; changes nothing
jman mail provision <target>             # do it
jman mail rollback <target>              # go back to the old plugin
jman mail list                           # moved sites show "router"
jman mail check                          # moved sites with a problem
```

## Setup

jman-api needs a router token that can only create and change jman's own
sites:

```sh
mailctl token add jman --scope provision
```

```toml
viestiRouterUrl = "https://viesti.jcore.fi"
viestiRouterToken = "mra_..."
viestiTestAddress = "someone@jco.fi"   # gets each move's test mail
```

## What a job does

`internal/updatejobs/mail_provision.go`, one job per site:

1. **Check.** Reads the site's mail setup again and asks the router for its
   domains. The job stops here, with nothing changed, if
   - the site has no environment in jman;
   - it's a multisite network, or a mail plugin other than SMTP2GO or Mailgun
     is active (move those by hand);
   - the site's PHP is older than `jcore-viesti` needs. WP-CLI can run on a
     newer PHP than the website, so a working test mail proves nothing. The
     version comes from jman; without one, WP-CLI's is used and the result
     says so;
   - the site's front page doesn't load as it is;
   - it's a production site and the router doesn't deliver for the domain it
     sends from. Add it with `mailctl domain route`, or use `--from`.
   For a production site it also warns when the domain seems to lead to another
   copy: the site's uptime check passes, but jman-agent never sees it arrive
   (`docs/probe-seen.md`). That's normal for a new copy whose DNS hasn't
   changed yet, so it doesn't stop the job. Without jman-agent, or with the
   uptime check paused, it says that it can't tell. Then look up where the
   domain leads before moving the site. It also warns if jman has another site
   with the same domain.
2. **Register.** Creates the site in the router under its jman UUID, with its
   URL, environment, default sender and that sender's domain. Every site may
   also send from the router's shared domains (`mailctl domain set <domain>
   --shared`). Other domains found on the site are only reported, since a
   copied site can still have another client's address in a form: mail from
   them gets the default sender, with the original in Reply-To. If one belongs
   to the site, allow it with `mailctl site set <site> --domain`, which
   replaces the site's list. New sites get the router's default policy,
   `rewrite`. When the job is repeated, a sender, domains or policy changed in
   the router stay as they are.
3. **Install** the latest `jcore-viesti`, which starts in standby, and load
   the front page. If the site stopped loading, the plugin is deactivated
   again and the job fails. The page is loaded once more after the switch. A
   4xx answer (a login wall or bot check) proves nothing, so the result says
   when jman can't tell.
4. **Connect.** The router gives a one-time code, valid for 15 minutes, that
   the plugin trades for its key. jman never sees the key, and removes the
   code from the recorded WP-CLI output.
5. **Test.** The site sends a mail through the router. Until the provider has
   accepted it, or the router held it (not a production site), the old plugin
   keeps sending.
6. **Switch.** Turns the plugin on, deactivates the old one and checks that
   nothing else takes the mail. If that fails, the old plugin is activated
   again.

After 3 failures in a row, the request's remaining sites are skipped. Sites
stopped by the first step don't count.

The old plugins stay installed, with their settings, for a rollback. jman only
rolls back sites it moved itself. A rollback also works when `jcore-viesti`
has been deactivated or deleted by hand. Its settings then stay, so activating
it by hand later makes the site send through the router again.

## The daily check

At 06:00 server time jman-api reads the sites on the router again and
compares them with the router and with jman
(`internal/updatejobs/mail_check.go`). It posts to `slackChannel` only when
something is wrong, and repeats it every day until it's fixed:

- jman moved the site, but it isn't in the router, or is disabled there;
- it has no working key, in the router or on the site;
- its URL or environment differs from the router's, so its mail may be held;
- `jcore-viesti` is inactive or in standby, or another mail plugin is active;
- it couldn't be read;
- jman registered the site in the router, but no longer has it as a live site.

A site that is registered but not moved, or was rolled back, sends with its
old plugin and isn't reported. The check changes nothing. It's off when the
router isn't configured. `jman mail check` shows the same list, using each
site's latest read.

## In the web UI

The Mail page shows what every site sends its mail with, the daily check's
problems and the router's domains. A site's Mail tab explains how its mail is
sent, what the router does with each sender address found on it, and the
`jman mail` commands to use. Both only read (`GET /api/mail-overview`); "Read
again" on the tab queues a new read of the site. `senderOutcome` in
`internal/updatejobs/mail_overview.go` repeats the router's sender rules, so
change it with them.
