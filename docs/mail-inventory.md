# Mail inventory

Before sites move from the SMTP2GO and Mailgun plugins to our mail router
(`viesti-router`, with the `jcore-viesti` plugin on the sites), we need to
know how each of them sends mail today. `docs/mail-provisioning.md` is about the
move itself.

```sh
jman mail read <target>     # read sites over WP-CLI, as jobs
jman mail list [target]     # show what was found
jman mail list --json       # everything, with each address and its source
```

`mail list` also shows sites without WP-CLI, which need a manual setup. To
see which sender domains are verified at a provider, give it the domain
lists from `mailctl` (`jman mail list --help`).

## What is read

A `mail_inventory` job (`internal/updatejobs/mail_inventory.go`) runs
`internal/wpcli/mail_setup.php` with `wp eval`, and the result is kept in
`site_mail` in `api.db`. It changes nothing on the site. Plugins and themes
aren't loaded, so their settings are read from the database and constants:

- **Mail plugins** and their settings. Provider keys and passwords never
  leave the site; the job only reports whether one is set.
- **Sender addresses** from the mail plugin, WooCommerce, active Gravity
  Forms notifications and Contact Form 7, and WordPress's default.
- **2FA plugins.** The router delivers login codes from staging sites, but
  `jcore-viesti` only recognizes Two Factor's. Others are noted.
- **Own code** in must-use plugins and themes that sets the sender or the
  mailer. Only file names are reported; someone has to read the files.

On multisite this covers up to 100 sites of the network.

## Limits

Addresses that a plugin's own code sets aren't found, so the sender domains
can be incomplete. That's why the router starts out logging senders that
aren't allowed.
