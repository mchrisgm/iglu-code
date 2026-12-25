# Local editors over SSH

People can connect their own VS Code or terminal to a running igloo. The
connection goes through Iglu's **SSH gateway**: Iglu checks the person's key, the igloo and the
policy, then carries the connection to the igloo itself. No igloo can be reached over SSH
from the network.

How people use it is in the [user guide](../user-guide.md#your-own-editor-or-terminal).

## Turn it on

1. Let people reach TCP port 2222 of the Iglu host. If Iglu's address leads to a reverse
   proxy on another machine, see [Behind a reverse proxy](#behind-a-reverse-proxy).
2. Set **Local editor** (`sync.local_ide`) to `ssh_gateway` in the policy of the people who may
   use it. It is off by default.
3. Leave **File upload** and **File download** on in the same policy. SSH copies files both
   ways, so where either is off or needs approval, Iglu keeps this off too.
4. Build and publish a new [template version](templates.md). The SSH server is part of the
   template, so igloos from an older one say that they need the newest.

Each igloo has its own switch, **Local editor** in its settings, which is off until its owner
turns it on. While it is on, the igloo's agent runs an SSH server and Iglu opens port 22 of the
igloo to Iglu's own address. Both close when the switch goes off or the policy changes.

| Variable | Default | Meaning |
|---|---|---|
| `SSH_GATEWAY_PORT` | `2222` | The port Iglu listens on for SSH. `off` runs Iglu without the gateway. |

If the port is taken, Iglu logs `ssh.listen_failed` and runs without the gateway. Port 22 works
too, once the host's own SSH server is on another port.

### Behind a reverse proxy

People connect to the host name of `IGLU_BASE_URL`. If that is a proxy on another machine, the
proxy has to pass port 2222 on, as plain TCP. In nginx that goes outside the `http` block:

```nginx
stream {
    server {
        listen 2222;
        proxy_pass 10.0.5.20:2222;
        proxy_timeout 1h;
    }
}
```

The audit log then has the proxy's address in place of the person's, and everyone shares the
limit of ten connections that are signing in at once. A firewall that forwards the port and
keeps the source address has neither drawback.

## What Iglu checks

- **The key.** People register public keys on their profile: Ed25519 or ECDSA, five at most,
  each for a year at most. Adding one needs a sign-in from the last ten minutes. There are no
  passwords.
- **The igloo.** It has to be the person's own and running, with its switch on, and not
  quarantined or under an emergency stop. Admins cannot connect to other people's igloos.
- **The policy**, when the connection opens and every 30 seconds after that. The key and the
  igloo are checked again every 5 seconds. A connection that is no longer allowed closes, and
  the terminal says why. If Iglu cannot make those checks for a minute, it closes them all.

A person's key never reaches the igloo. For each connection the igloo's agent lets one new key
sign in once as `dev`, and drops it after a minute. Iglu also learns the igloo's host key
from the agent each time, so a reset igloo needs no attention.

One person can have 20 connections open. Terminals, commands, `scp` and SFTP work. Ports can
be forwarded to the person's computer (`ssh -L`), within the ports their policy lets igloos host
sites from (`hosting.ports`). Forwarding from the computer into the igloo (`ssh -R`), agent
forwarding, X11 and forwarded sockets are refused.

## VS Code

VS Code's **Remote - SSH** needs two things from the policy:

- **Its server.** It downloads one inside the igloo from `update.code.visualstudio.com` and
  `vscode.download.prss.microsoft.com`. If the igloo's [egress](network.md) does not allow
  those, VS Code downloads it on the person's computer and copies it over.
- **A port.** Its server listens on a random port, which `hosting.ports` most likely does not
  allow. People tell VS Code which ports to use, in their own settings:

  ```json
  "remote.SSH.serverPickPortsFromRange": { "iglu-risk-model": "8000-8999" }
  ```

  Iglu's own tests use OpenSSH's `ssh` and `scp`, so try this with your version of VS Code
  before you announce it.

Extensions that people install this way come from the Microsoft marketplace through their own
VS Code, so the igloo's extension policy does not see them. Where
that matters, keep local editors off.

VS Code's Remote Tunnels and other relays that go through a third party stay blocked at the
egress proxy, because they would let people around every check on this page.

## Windows igloos

The igloo's agent answers SSH in Windows, as the igloo's user. Windows' own SSH server stays off. For the person this is different:

- A terminal opens PowerShell in `C:\Users\iglu`, with the drives, variables and secrets of the desktop. A command given to `ssh` runs in Windows' command
  processor (`cmd.exe`), so `ssh iglu-my-igloo powershell -File report.ps1` starts a script.
- `scp` and SFTP begin in `C:\Users\iglu` as well.
- VS Code asks once which system the igloo has. The answer is **Windows**.

It comes with the template, so build it again for igloos you made before. It was tried on Windows Server 2025, with Iglu's gateway but without VS Code.

## See and close connections

The [live console](live-console.md) counts SSH connections and lists them in an igloo's drawer.
**Close connection** needs `igloos.control`. The person can connect again, so to keep them out,
turn the policy off or suspend them. An emergency stop, a quarantine and removing the key close
connections within seconds.

The audit log has `ssh_key.add` and `ssh_key.remove`, and `ssh_session.open`,
`ssh_session.close` and `ssh_session.kill`, with the igloo, the key, and at the end the reason
and how many bytes went each way. What passes through is not recorded by the gateway. A
connection counts as activity while data moves, so an igloo in use does not stop for being
idle. The gauge `iglu_ssh_sessions_active` counts the open ones.

## The gateway's own key

Computers remember the key of the server they reach. Iglu makes the gateway's once and keeps it
encrypted in its database, so it survives restarts and upgrades and is the same on every Iglu
server. People see its fingerprint on their profile, with the line for their
`known_hosts` file.
