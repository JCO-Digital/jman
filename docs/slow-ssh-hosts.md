# Slow SSH hosts (WP Engine)

Some hosts, notably WP Engine's SSH gateway (`*.ssh.wpengine.net`), are slow over SSH. Each WP-CLI call can take tens of seconds before WordPress has even started. jman makes several WP-CLI calls per plugin update, and each opens its own SSH connection. On these hosts that adds up to timeouts.

There are two independent fixes: reuse SSH connections, and give those hosts longer WP-CLI timeouts.

## 1. Reuse SSH connections

WP-CLI's `--ssh` runs the system `ssh`, which reads `~/.ssh/config`. That makes connection reuse a pure SSH setting, with no jman code involved.

It helps on every host, not only slow ones. Each WP-CLI call opens its own SSH connection, and jman-api makes several calls per site: about six on each slow tick of the refresh for a site without jman-agent, and several per plugin update. With reuse, the calls to a site share one connection. Add this to the SSH config of the jman-api service user on the server:

```
Host *
    ControlMaster auto
    ControlPath ~/.ssh/cm-%C
    ControlPersist 10m
    ServerAliveInterval 30
```

Put it after any more specific `Host` blocks: ssh takes the first value it finds for each option. For your own user's laptop CLI use, limit it to the slow hosts with `Host *.ssh.wpengine.net` instead, if you'd rather not keep connections open to every host you use.

- `ControlMaster auto` makes the first connection to a host a master. Later `ssh` processes reuse it instead of doing a new handshake and authentication. If several start at once before a master exists, one becomes the master and the others connect on their own; nothing fails.
- `ControlPath ~/.ssh/cm-%C` names the socket after a hash of the connection details, so each site user gets its own master. Keep it in a directory only that user can read (`~/.ssh`, mode 700): anyone who can open the socket can use the connection.
- `ControlPersist 10m` keeps the master open for 10 minutes after the last command. The calls of one slow tick, or a batch of updates to one site, then share a single connection.
- `ServerAliveInterval 30` stops a gateway or firewall dropping an idle master.

To check it, run the same command twice against one site and compare timings, or look for `~/.ssh/cm-*` sockets during a refresh:

```bash
time wp --ssh=<user>@<user>.ssh.wpengine.net --path=<path> core version
time wp --ssh=<user>@<user>.ssh.wpengine.net --path=<path> core version
ssh -O check <user>@<user>.ssh.wpengine.net   # "Master running"
```

To undo it, remove the block and run `ssh -O exit <target>` for any open masters.

On a slow host, this only helps if the handshake is the slow part. If the second run is no faster, the time goes into WordPress starting up on WP Engine's side, and only longer timeouts help.

## 2. Longer WP-CLI timeouts

jman uses two timeouts:

- Reads (plugin lists, version checks): 1 minute.
- Writes (plugin and core installs, updates, removals): 10 minutes. Killing a write midway can leave a plugin half-installed or the site in maintenance mode, so a long wait is the safer failure.

`wpcliHostTimeouts` in `config.toml` raises the timeout, in minutes, for every WP-CLI call to matching SSH hosts. Matching uses a shell glob on the host, ignoring the user and port. Each entry raises timeouts and never lowers them, so writes keep at least 10 minutes.

```toml
[[wpcliHostTimeouts]]
host = "*.ssh.wpengine.net"
minutes = 5
```

Plugin and core updates from the web UI run as background jobs, so their duration isn't limited by HTTP or proxy timeouts.

## When an update fails or times out

After a failed plugin update, jman checks the site:

- the installed version of each plugin it tried to update (`wp plugin list --skip-plugins --skip-themes`)
- whether the site is in maintenance mode (`wp maintenance-mode is-active`)

The job result and the site update ledger record what the check found. A plugin whose version changed counts as updated even if the batch as a whole failed or timed out.

A site left in maintenance mode shows its maintenance page until WordPress ignores the `.maintenance` file, 10 minutes after the update started. Once you're sure the update has stopped, `wp maintenance-mode deactivate` clears it immediately.

## Command quoting

WP Engine's gateway parses the remote command twice: it splits it into words, joins them back with spaces and runs the result with `bash -c`. jman detects `*.ssh.wpengine.net` hosts and quotes every WP-CLI and SSH argument once more for them (`reparsesCommand` in `internal/wpcli/wpcli.go`), so arguments with spaces or shell characters, such as the `--exec` PHP used for premium plugin updates, reach `wp` intact. A WP Engine site reached through an `~/.ssh/config` alias instead of its `*.ssh.wpengine.net` hostname isn't detected.
