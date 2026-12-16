# Install boxfork on a Linux machine

This page is for you if you have one Linux machine (x86_64 or arm64) and want sandboxes on it.
At the end, the daemon runs as a service that starts at boot, a test sandbox passed, and you have the API key.
It takes about 10 minutes. If you build the release yourself, it takes some minutes more.
The page also tells you how to change the settings, serve the API to other machines, and remove boxfork.

For the client on a Mac, the CLI and `boxfork mcp`, read [Install the client on a Mac](#install-the-client-on-a-mac).
For a container that you rent, and not a machine, read [In a container that you rent](#in-a-container-that-you-rent).
For a Kubernetes cluster, read [On Kubernetes](#on-kubernetes).
For a few Linux machines without Kubernetes, read [k3s.md](k3s.md).
For a cloud machine, the [AWS](aws.md) and [Google Cloud](gcp.md) guides add the steps of the cloud.
To compare all ways to host boxfork, and to operate the service after the installation, read [self-hosting.md](self-hosting.md).

## In short

- Install a release from [GitHub Releases](https://github.com/mvplab-ai/boxfork/releases) with one command, or build a release with `make dist`.
- The installer installs Docker if it is missing, gVisor, the NVIDIA Container Toolkit on a GPU machine, the `boxfork` binary and a service.
- The API listens only on the machine itself. Reach it through an SSH tunnel with the key in `/var/lib/boxfork/api-key`.
- Run the installer again to upgrade boxfork or to change a setting. Run it with `--uninstall` to remove boxfork.

## Before you start

You need these items:

- a virtual machine or a physical machine with Linux, x86_64 or arm64, and `sudo` on it (see [What cannot host it](#what-cannot-host-it))
- Docker Engine from docker.com as the systemd service `docker.service`, or no Docker: then the installer installs it
- on a GPU machine, the NVIDIA driver: start from a machine image that includes it
- a computer with Go 1.26 or later, only if you build the release yourself

[What we tested](#what-we-tested) tells you on which systems these steps ran.

## 1. Get a release

Each release is on the page [GitHub Releases](https://github.com/mvplab-ai/boxfork/releases) of the repository.
A release contains these files:

| File | What it is |
|---|---|
| `boxfork-linux-amd64.tar.gz`, `boxfork-linux-arm64.tar.gz` | the program `boxfork` for Linux, for each chip type: the daemon, the CLI and the MCP server |
| `boxfork-darwin-amd64.tar.gz`, `boxfork-darwin-arm64.tar.gz` | the program `boxfork` for macOS, for an Intel chip and for an Apple chip: the client. From release 0.5.0. |
| `install.sh` | the installer of the daemon on Linux. It contains the address of its release. |
| `install-client.sh` | the installer of the client on a Mac, with the address of its release and the checksums of the two archives for macOS in it. From release 0.5.0. |
| `cloud-startup.sh` | a script for a cloud's "run at first boot" field, with the address and the checksums of this release in it |
| `*.sha256` | the checksum of each archive, of `install.sh` and of `install-client.sh`, one file for each |
| `SHA256SUMS` | the checksums of the archives, `install.sh`, `install-client.sh` and `cloud-startup.sh` |
| `boxfork-<version>.sigstore.json` | the attestation of the files, signed with Sigstore |

Release 0.4.1 and the releases before it have no program for macOS and no `install-client.sh`.

### Install the latest release with one command

Run this command on the machine:

```sh
curl -fsSL https://github.com/mvplab-ai/boxfork/releases/latest/download/install.sh | sudo sh
```

The installer downloads the archive of its release for the chip type of the machine.
It gets the checksum of the archive from the release over HTTPS, and it installs only an archive with that checksum.
Then it does the steps of [2. Install](#2-install).

To give options to the installer, put them after `sh -s --`, for example `| sudo sh -s -- --isolation gvisor`.
To install a specific release, replace `latest/download` with `download/<tag>`, for example `download/v0.1.0`.

If the page GitHub Releases has no release, build a release yourself, as [Build a release yourself](#build-a-release-yourself) tells.

### Verify a release

The command above runs the installer before you can read it.
To make sure that the files are the files that the project built, download them and verify them first.

1. Download the files for the machine:

   ```sh
   TAG=v0.1.0
   for f in install.sh boxfork-linux-amd64.tar.gz SHA256SUMS; do
     curl -fsSLO "https://github.com/mvplab-ai/boxfork/releases/download/$TAG/$f"
   done
   ```

2. Make sure that the checksums match:

   ```sh
   sha256sum -c SHA256SUMS --ignore-missing
   ```

3. Make sure that the release workflow of `mvplab-ai/boxfork` built each file from the tag, with the [GitHub CLI](https://cli.github.com):

   ```sh
   for f in boxfork-linux-amd64.tar.gz install.sh; do
     gh attestation verify "$f" --repo mvplab-ai/boxfork \
       --signer-workflow mvplab-ai/boxfork/.github/workflows/release.yml \
       --source-ref "refs/tags/$TAG"
   done
   ```

   The command shows the workflow and the commit that built the file.
   It fails if no attestation of the file comes from the workflow `.github/workflows/release.yml` of `mvplab-ai/boxfork`, in a run for the tag `$TAG`.
   Keep the options `--signer-workflow` and `--source-ref`. Without them, the command also accepts an attestation from a different workflow of the repository, or from a run for a different branch or tag.
4. Install from the files that you verified:

   ```sh
   sudo sh install.sh --from ./boxfork-linux-amd64.tar.gz
   ```

To verify the client for a Mac, do the same steps on the Mac, with these changes:

- In step 1, download `install-client.sh`, `SHA256SUMS` and the archive for the chip of the Mac: `boxfork-darwin-arm64.tar.gz` for an Apple chip, `boxfork-darwin-amd64.tar.gz` for an Intel chip.
- In step 2, use `shasum -a 256 -c SHA256SUMS --ignore-missing`.
- In step 3, verify `install-client.sh` and the archive.
- In step 4, install without `sudo`: `sh install-client.sh --from ./boxfork-darwin-arm64.tar.gz`. The script compares the checksum again, and it downloads nothing.

Step 3 reads the attestations from GitHub. To use the attestation file of the release, download `boxfork-<version>.sigstore.json` and add `--bundle boxfork-<version>.sigstore.json` to the command.
The images on GHCR have attestations too:

```sh
gh attestation verify oci://ghcr.io/mvplab-ai/boxfork-operator:0.1.0 --repo mvplab-ai/boxfork \
  --signer-workflow mvplab-ai/boxfork/.github/workflows/release.yml \
  --source-ref refs/tags/v0.1.0
```

### Build a release yourself

Run this command on a computer that has Go 1.26 or later:

```sh
make dist VERSION=0.1.0
```

Then `dist/` contains all that a machine needs: the same files as a release, without `SHA256SUMS` and the attestation.
The two archives for macOS and `install-client.sh` are in it too. Any computer with Go builds all of them.

If you plan to serve the release from an address, give the address.
The build then writes it into `install.sh`, `install-client.sh` and `cloud-startup.sh`:
`make dist VERSION=0.1.0 RELEASE=https://example.com/boxfork/0.1.0`.

## 2. Install

If you used the command of [Install the latest release with one command](#install-the-latest-release-with-one-command), the installer did these steps already.
To install from files on the machine:

1. Copy the installer and the archive for the chip type of the machine to the machine.
2. Run the installer on the machine:

   ```sh
   sudo sh install.sh --from ./boxfork-linux-amd64.tar.gz
   ```

The installer does these steps:

1. If Docker is missing, it installs Docker with the script from Docker.
2. On a machine with an NVIDIA GPU and driver, it installs the NVIDIA Container Toolkit and tells Docker about it.
3. It installs gVisor and registers gVisor with Docker.
   It also does a check that gVisor supports the version of the GPU driver.
4. It installs the binary and a systemd service.
5. It starts a test sandbox, runs a command in the sandbox and removes the sandbox.

At the end, the installer prints what the daemon found: the isolation, the GPUs, and if snapshots work.
It also prints each warning from the run.
Run `sh install.sh --help` to see the options.

The installer does not install the NVIDIA *driver* itself, so start from a machine image that includes the driver.

When you run the installer again, it upgrades boxfork in place: the sandboxes continue to run with their files, and the service keeps its settings.
The restart of the daemon ends each open terminal session, each connection of a port bridge, and each command that runs at that time.
After the upgrade, open the terminal session again. [Restarts and upgrades](self-hosting.md#restarts-and-upgrades) gives each case.

If the service that the installer set up does not answer, the installer gives a warning and still ends with success.
If a script must know about this condition, add `--require-daemon`: with it, a service that does not answer is a failure.

### When a package source fails

On a system with `apt`, the installer runs `apt-get update` before it installs a package.
A package source is a line of `/etc/apt/sources.list`, or a file in `/etc/apt/sources.list.d`.
`apt-get update` fails when the server of one source refuses, for example with the status 403, or when apt cannot trust the source.
A source that apt cannot connect to does not stop `apt-get update`: apt gives a warning and continues, and the installer also continues.

The installer needs these sources:

- the sources of the distribution: `/etc/apt/sources.list`, `ubuntu.sources` and `debian.sources`
- the source of Docker: `docker.list` or `docker.sources`
- the source of gVisor: `gvisor.list`
- the source of NVIDIA: `nvidia-container-toolkit.list`

If `apt-get update` fails for a different source, the installer does these steps:

1. It runs `apt-get update` again, for the needed sources only. The package lists of the other sources stay as they are.
2. It gives a warning with the address and the file of each source that failed, for example `"apt-get update" failed for https://packages.microsoft.com/ubuntu/24.04/prod (in /etc/apt/sources.list.d/microsoft-prod.list), which boxfork does not need`.
3. It continues the install. Until the end of the run, apt reads only the needed sources. The script of Docker also reads only those.

If a needed source fails, the installer stops. The message starts with `"apt-get update" keeps failing` and gives the address of the source.
If a different program holds the package lists, the installer tries again each 6 seconds, for a maximum of 20 tries. This occurs often right after the first start of a machine.

Repair or remove a source that failed. Until then, `apt-get update` fails on the machine for each other program too.

The installer knows the sources of a distribution only by these file names. A distribution that keeps its sources in a file with a different name is not in the list.
On such a machine, after a different source fails, apt cannot find the packages of the distribution, and the installer stops.

The installer reads the needed sources only through a file that the environment variable `APT_CONFIG` names.
The file sets `Dir::Etc::sourceparts` to a temporary directory with links to the needed files, and `APT::Get::List-Cleanup` to `false`.
Without `List-Cleanup`, apt deletes the package lists of the sources that it does not read.
The installer does not change the files of a source, because each source belongs to a different program. The cost: the package lists of a source that failed stay old.
The function is `apt_update` in [scripts/install.sh](../scripts/install.sh).

## 3. Use it

The API listens only on the machine itself (`127.0.0.1:7070`), and it needs the API key that the daemon wrote to `/var/lib/boxfork/api-key`.

To use the API from your own computer, open a tunnel, and set the CLI or an SDK to use it:

```sh
ssh -N -L 7070:127.0.0.1:7070 <user>@<machine> &
export BOXFORK_URL=http://127.0.0.1:7070
export BOXFORK_API_KEY=<the key>
boxfork info
```

On a Mac, install the client first, as the next section tells.

### Install the client on a Mac

From release 0.5.0, a release has the program `boxfork` for macOS, for an Apple chip and for an Intel chip.
On a Mac, the program is the client: the CLI, and the MCP server `boxfork mcp` that a coding agent starts.
The daemon stays on the Linux machine. Release 0.4.1 and the releases before it have no program for macOS. With them, build it from the source with `make build`.

Run this command on the Mac, without `sudo`:

```sh
curl -fsSL https://github.com/mvplab-ai/boxfork/releases/latest/download/install-client.sh | sh
```

The script does these steps:

1. It writes the steps that it will do: the address of the archive, the checksum and the folder.
2. It downloads the archive for the chip of the Mac from its own release.
   A shell under Rosetta on an Apple chip also gets the program for the Apple chip.
3. It compares the SHA-256 of the archive with the checksum that the script contains. The release workflow wrote that checksum into the script.
   If the two are different, the script stops and installs nothing.
4. It puts the program in `~/.local/bin/boxfork`. It replaces a `boxfork` that is there already.

The script installs no daemon and starts nothing. It does not use `sudo`, and it changes no file other than the program: also no file of your shell.
Run it again to upgrade the client.
To see the steps and change nothing, add `--dry-run` after `sh -s --`, for example `| sh -s -- --dry-run`.
To put the program in a different folder, add `--bin-dir <folder>`. `sh install-client.sh --help` gives all options, and [scripts/install-client.sh](../scripts/install-client.sh) has the code.

If `~/.local/bin` is not on your `PATH`, the script tells you, and it gives this command for `zsh`, the shell of macOS:

```sh
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zprofile
```

Open a new terminal, and make sure that the client runs:

```sh
boxfork version
```

If a different `boxfork` comes first on your `PATH`, for example a build from the source, the script gives a warning with its path.
Then set `BOXFORK_URL` and `BOXFORK_API_KEY`, as [3. Use it](#3-use-it) tells, and run `boxfork info`.
[Connect an agent](reference/mcp-and-tools.md#connect-an-agent) tells how a coding agent on the Mac starts `boxfork mcp`.
To remove the client, delete `~/.local/bin/boxfork`.

For Claude Code, one command installs the plugin `boxfork`, which gives the MCP server and the skill. See [The plugin for Claude Code](reference/mcp-and-tools.md#the-plugin-for-claude-code).

#### A file that a browser downloaded

The program for macOS has no signature of Apple, and Apple did not notarize it. This is a limit of the release.
A browser puts the quarantine mark of macOS on a file that it downloads. The system can refuse to open a program with that mark.
`curl` puts no mark on a file, so the command above needs no more steps.

If a browser downloaded the archive, use one of these ways:

- Install the archive with `install-client.sh` of the same release. The script compares the checksum, and it downloads nothing:

  ```sh
  sh install-client.sh --from ~/Downloads/boxfork-darwin-arm64.tar.gz
  ```

- Unpack the archive with `tar` in a terminal: `tar -xzf boxfork-darwin-arm64.tar.gz`.
  On macOS 26.5, `tar` did not copy the quarantine mark of the archive to the program.
- If you opened the archive in the Finder, the program has the mark. Make sure that the checksum matches, as [Verify a release](#verify-a-release) tells.
  Then remove the mark: `xattr -d com.apple.quarantine boxfork`.

**Caution:** Remove the quarantine mark only from a file whose checksum you compared with the release. The mark tells macOS to examine a downloaded program before the first start.

#### The daemon on a Mac

The program for macOS also has `boxfork serve`, as a build from the source has. On a Mac, the daemon runs each sandbox as a plain container in Docker or Podman, because gVisor does not run on macOS.
A plain container shares the kernel of the Linux VM of Docker or Podman. Use that daemon for development and for code that you trust only.
On a Mac, `--isolation process` stops with `the process isolation mode needs Linux on amd64 or arm64`.

## Serving the API to other machines

The safe default is the tunnel above, but there are two other ways.

### Over a private network

Make the daemon listen on the private address of the machine, and let the firewall of the cloud control who can reach the port.

**Caution:** Use this way only where you trust the network between the machines.
It is plain HTTP, so the API key goes through the network without encryption.

```sh
sudo sh install.sh --from ./boxfork-linux-amd64.tar.gz --listen 10.0.0.5:7070
```

### Over HTTPS

One option of the installer, `--tls-domain`, gets a certificate for a domain name and sets HTTPS to on.
The program [certbot](https://certbot.eff.org) gets the certificate from [Let’s Encrypt](https://letsencrypt.org) and renews it.
The installer installs certbot from the packages of the distribution.

Before you start, make sure of these items:

- A DNS record (A or AAAA) points the name to the public address of the machine.
- Port 80 is open to the internet. No other program on the machine uses it.
  On port 80, certbot answers the check of the authority (HTTP-01) itself, at the first issue and at each renewal.
- Port 443 is open to each client of the API.

**Caution:** With `--tls-domain`, you accept the terms of the certificate authority, and the installer asks the authority for a certificate.
Let’s Encrypt limits the number of certificates for one name, and the number of failed requests.
Thus do a test with its staging service first. [Rate limits](https://letsencrypt.org/docs/rate-limits/) gives the limits.

1. Get a test certificate from the staging service:

   ```sh
   sudo sh install.sh --from ./boxfork-linux-amd64.tar.gz --tls-domain box.example.com \
     --tls-acme-server https://acme-staging-v02.api.letsencrypt.org/directory
   ```

2. When the installer ends with success, get the real certificate:

   ```sh
   sudo sh install.sh --from ./boxfork-linux-amd64.tar.gz --tls-domain box.example.com \
     --tls-acme-server https://acme-v02.api.letsencrypt.org/directory
   ```

3. On each client, set `BOXFORK_URL=https://box.example.com`.

Step 2 is necessary, because a client does not trust a certificate of the staging service.
In step 2, certbot replaces the test certificate with a certificate of the authority that you give.
Without `--tls-acme-server`, the first request goes to Let’s Encrypt.
Any other ACME service works in the same way, if the machine trusts the certificate of its HTTPS address.

The installer does these steps for `--tls-domain`, before it changes anything of boxfork:

1. If the API moves to a different address, it says so. It stops if a different program uses the port of that address.
2. It installs `certbot` and `curl` with `apt`, if they are not on the machine.
3. It does a check of the name. If the check fails, the installer stops and gives the cause. See [When the check of the name fails](#when-the-check-of-the-name-fails).
4. It says that the run accepts the terms of service of the authority in your name. It gives the address of the authority.
5. It runs `certbot certonly --standalone` for the name. Without `--tls-email`, certbot makes the account at the authority without an e-mail address.
   Then the installer says that the authority can write to nobody.
6. It turns on the timer of certbot, `certbot.timer`, which runs `certbot renew` two times each day.

Then it sets the certificate and the key of the service to the files of certbot: `/etc/letsencrypt/live/<name>/fullchain.pem` and `privkey.pem`.
If you do not give `--listen`, and the address of the API is on the loopback interface, the API listens on `0.0.0.0:443`.
The installer says this before it asks the authority, and again at the end.
The API is then open to the internet, and each holder of the API key can use it.

The installer writes the name and the address from before in `/etc/boxfork/boxfork.env`, as `BOXFORK_TLS_DOMAIN` and `BOXFORK_TLS_MOVED_FROM`.
A later run with `--no-tls` puts the API back on that address.
Thus the API does not stay on plain HTTP on an address that the installer selected.
An address that you give with `--listen` stays.

The installer does a check of the result. It sends a request to the daemon over HTTPS from the machine itself, and it trusts only that certificate, and only between its dates.
It also starts a test sandbox in the same way.
If the daemon does not answer with the new settings, the installer puts the settings from before back. Then it starts the service again and stops with an error.

When you run the installer again, it keeps the certificate. Then `certbot renew` renews the certificate only if it ends within the window of certbot.
A run without `--tls-domain` does the same for the certificate that the service has.
It asks for a new certificate only for a different `--tls-acme-server`.

HTTPS stays on when you run the installer again with other settings. Only `--no-tls` or a certificate of your own sets it to off.
The installer refuses `--tls-domain` together with `--tls-cert` and `--tls-key`.

#### Renewal

The version of certbot in the distribution renews the certificate when 30 days or less remain.
A renewal writes new files, and then certbot changes the links in `/etc/letsencrypt/live/<name>`.
The daemon reads the two files again at the first connection after they change. It does not restart.
Thus the sandboxes, the commands that stream and the terminal sessions continue during a renewal.
Until the key and the certificate agree, the daemon continues to serve the certificate from before.

The daemon sees a change of the file, of its time or size, and of the time at which its inode changed. Thus it also sees a copy in place with `cp -p`.
If the key and the certificate do not agree for more than 10 seconds, the daemon writes a warning.
The type is `tlsFiles` in [cmd/boxfork/main.go](../cmd/boxfork/main.go).
A certificate of your own that you renew in its files gets the same treatment.

#### When a renewal fails

A renewal can fail, for example when the authority is down or a firewall closes port 80.
Without `--tls-email`, the authority cannot tell you. These items tell you:

- `boxfork info` gives the line `certificate of the API` with the end of the certificate. It marks a certificate that ends within 14 days, and one that ended.
- The daemon writes a warning to its log when the certificate ends within 14 days, and an error when it ended. It writes the line again each day: `journalctl -u boxfork`.
- `journalctl -u certbot.service` gives the message of each renewal, and `sudo certbot certificates` gives the end of each certificate.

To renew by hand, correct the cause, then run `sudo certbot renew`. The daemon serves the new certificate from the next connection.
A run of the installer also renews a certificate that is due.

#### Who can read the key

The daemon runs as root, and it reads the key of certbot where certbot keeps it.
The installer makes no copy of the key. It changes no permission in `/etc/letsencrypt`.
certbot makes the directories `live` and `archive` readable by root only (`0700`), and each key file `0600`.

#### When the check of the name fails

Each request that fails at the authority counts against the limits of the authority.
Thus the installer does a check of the name before it asks.
For the check, it starts a small server on port 80, on IPv6 and IPv4, and it stops that server before certbot starts.
The server stops by itself after 60 seconds, also if the installer is killed.

The installer asks for its token at each address of the name, A and AAAA, as the machine sees them.
The check shows only that this machine answers for the name from itself. Only the authority can see if the internet reaches port 80.
If a firewall of the machine (`ufw`, nftables or iptables) clearly keeps port 80 closed, the installer gives a warning before it asks the authority.

| Message | Cause | What to do |
|---|---|---|
| `<name> has no address: DNS gives no A or AAAA record for it` | The name has no DNS record. | Make an A or AAAA record for the name with the public address of the machine. When `getent hosts <name>` gives that address, run the installer again. |
| `port 80 of this machine is taken by <program> (process <n>)` | A different server, for example nginx, uses port 80. | Stop that server, or move it to a different port. certbot needs port 80 at each renewal too. |
| `the server for the check on port 80 did not start` | The small server failed for a different cause, which the message gives. | Correct that cause. |
| `the A record of <name> gives <address>, and the server that answers there on port 80 is not this machine` | That record (A or AAAA) gives the address of a different machine. | Correct that DNS record. |
| `port 443 of this machine is taken by <program> (process <n>), so the API cannot listen on 0.0.0.0:443` | A different server uses the port of the new address. | Stop that server, or give `--listen` with a different address. |
| `certbot got no certificate for <name>` | The authority refused. The message of certbot comes before it, for example `Timeout during connect (likely firewall problem)`. | If the installer also says that nothing answered on port 80, a firewall closes port 80. Open port 80 to the internet in the firewall of the cloud, in the router or in `ufw`. |

If no server answers on port 80 at the address of the name, the installer cannot know the cause.
Some networks do not let a machine reach its own public address. Thus the installer continues, and the authority decides.

After each of these failures, the machine is as it was before the run, but for the package `certbot`.
The installer changed nothing of boxfork, and the next run starts again from the beginning.

The installer stops its small server and removes its temporary directory `boxfork-install.<letters>` also when Ctrl-C, `kill` or a hangup stops it.
After `kill -9`, the next run stops a small server that the killed run left, and removes the directory.

#### On a machine that the first-boot script installed

The first-boot script keeps the installer that it used at `/etc/boxfork/install.sh`.
On such a machine, use this command to set HTTPS to on:
`sudo sh /etc/boxfork/install.sh --from /usr/local/bin/boxfork --tls-domain box.example.com`.
The first-boot script can also do it at the first start of the machine, with `BOXFORK_TLS_DOMAIN` in the script.
Then the name must point to the address of the machine before the machine starts.

#### A certificate of your own

To use a certificate that you have, give its two files:

```sh
sudo sh install.sh --from ./boxfork-linux-amd64.tar.gz --listen 0.0.0.0:443 \
  --tls-cert /etc/boxfork/tls/fullchain.pem --tls-key /etc/boxfork/tls/privkey.pem
```

When you put a renewed certificate and key in place of the two files, the daemon serves them from the next connection.

#### Behind a reverse proxy

If a web server, for example Caddy or nginx, already uses ports 80 and 443 on the machine, do not use `--tls-domain`.
Let that server get the certificate, and let it send the requests for the name to the daemon at `127.0.0.1:7070`.
The proxy must pass on the upgrade of a connection, because terminal sessions and port bridges use it.
Nobody tested boxfork behind a proxy.

**Caution:** Also with HTTPS, open the port only to the addresses that need it.
One API key gives full control of all sandboxes.

## Other settings

Put more flags for the daemon in `--extra-args`, for example:

```sh
sudo sh install.sh --from ./boxfork-linux-amd64.tar.gz \
  --extra-args "--max-sandboxes 50 --gpu-idle-suspend 15m"
```

`boxfork serve --help` lists the flags.
`--extra-args` replaces the extra flags that you gave before.
The address, the isolation and HTTPS are separate settings, and the installer keeps them.
To read the log of the service, use `journalctl -u boxfork`.

The settings are in `/etc/boxfork/boxfork.env`, which systemd reads.
You can edit the file, and then run `systemctl restart boxfork`.
The installer also uses the values that it finds in the file:

- It keeps your own lines as they are, for example a proxy for the pull of images.
- It reads its five settings in the same way as systemd: if a setting is in the file two times, the last line applies.
  The next installation writes each setting one time, with that value.
- A value can be in quotation marks.
  The installer refuses a backslash, and it refuses a setting that continues on the next line.
  Put each setting on one line.

## The cloud's metadata service

A cloud machine can ask a fixed address, `169.254.169.254`, about itself.
The answer includes the start-up script of the machine.
If the machine has a role (AWS) or a service account (Google Cloud), the answer also includes credentials for it.
The traffic of a sandbox goes out through the machine, so code in a sandbox can also ask.

The service that the installer sets up prevents this: the daemon adds a rule to the firewall of the machine.
The rule is a chain with the name `BOXFORK-METADATA`, and the `DOCKER-USER` chain of Docker goes to it.
It refuses the traffic of sandboxes to that address and to the addresses near it.
The daemon sets the rule again each half minute, in case something removed it.

Name lookups (port 53) stay permitted, because on some clouds the name server is at the same address.
`boxfork info` shows the result:

```
sandboxes kept from the cloud metadata service  yes
```

- The installer gives a warning when the answer is `no`, and the log of the daemon gives the cause.
  These are the usual causes:
  - The daemon does not run as root.
  - The configuration of Docker uses nftables and not iptables.
  - The daemon runs as a container.
- With `--extra-args "--block-metadata require"`, the daemon does not start where it cannot set the rule.
  It also sets the rule again before each sandbox that goes on the network, and refuses the sandbox where it cannot.
  The cost is a small number of firewall commands for each sandbox.
  Without this setting, the daemon repairs a firewall that something reset in less than half a minute.
  Sandboxes that a client creates in that interval can reach the service.
- `--extra-args "--block-metadata off"` removes the rule, also the rule that an earlier run of the daemon set.
- The daemon keeps the rule first in the `DOCKER-USER` chain of Docker.
  If a rule of yours must come before it, the daemon moves your rule behind it at the next half minute.
  To let sandboxes reach these addresses, use `off`.
- The rule is one layer of protection.
  Do not give the machine a role or a service account that it does not need.
  The [AWS](aws.md) and [Google Cloud](gcp.md) guides show how to do this.

## Name servers

Under gVisor, a sandbox cannot reach the name server that Docker runs for its networks.
Thus the daemon gives each new sandbox name servers that the sandbox can reach.
It takes them from the first of these three sources:

1. The addresses of `--dns`, when you give the flag.
2. The name servers that Docker itself asks.
3. The name servers of the machine.

Source 3 covers a default Ubuntu machine, and needs no flag.
Such a machine runs systemd-resolved, and its file `/etc/resolv.conf` names only the stub at `127.0.0.53`.
For a sandbox that address is the sandbox itself, so Docker gives the daemon no address that a sandbox can use.
The daemon then reads the file `/run/systemd/resolve/resolv.conf`, which names the name servers that the stub asks.
A machine without systemd-resolved names its name servers in `/etc/resolv.conf`, and the daemon reads them there.

The daemon reads the two files once, at its start, and writes one line that gives the result.
The line gives the name servers and the file that they come from.
After a change to the files, run `systemctl restart boxfork`.
The restart also replaces the sandboxes that wait in a pool, because they hold the name servers from before.

If the line says that names will not resolve, give the name servers yourself with `--extra-args "--dns 10.0.0.2 --dns 1.1.1.1"`.
The daemon refuses a loopback address and the unspecified address, because for a sandbox those addresses are the sandbox itself.
See [troubleshooting.md](troubleshooting.md#a-sandbox-does-not-resolve-names) when a sandbox does not resolve a name.

## One shared directory for all sandboxes

To give each sandbox one shared, read-only directory, for example for model weights, add `--volume`:

```sh
sudo sh install.sh --from ./boxfork-linux-amd64.tar.gz \
  --extra-args "--volume models:/models:ro"
```

The daemon creates the volume on the first start and keeps it during upgrades.
[One model cache for every sandbox](guide.md#one-model-cache-for-every-sandbox) in the guide shows how to fill it.
The volume is in the storage of Docker, so the disk of that storage needs the space, and `docker volume inspect boxfork-vol-models` shows the location.

## As a container

For machines on which all software runs in containers, the daemon is also a container image.
It controls the Docker of the machine through the socket of Docker.
Because gVisor is a part of the machine and not of the image, set up gVisor first.
`--engine-only` does this, and does not install the daemon or a service:

```sh
sudo sh install.sh --engine-only
sudo docker run -d --name boxfork --restart unless-stopped \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v /var/lib/boxfork:/var/lib/boxfork \
  -p 127.0.0.1:7070:7070 ghcr.io/mvplab-ai/boxfork:0.5.0
sudo cat /var/lib/boxfork/api-key
```

Each release publishes the image `ghcr.io/mvplab-ai/boxfork:<version>` for x86_64 and arm64.
To use your own build, run `sudo docker build -t boxfork .` in the source tree, and use the name `boxfork` in the command.

- A program that can reach the Docker socket controls the machine, so this container has the same trust as root on the machine.
- If the machine does not have gVisor, the daemon tells you that the sandboxes are plain containers.
- From a container, the daemon cannot set the firewall of the machine.
  Thus sandboxes can reach the metadata service of the cloud, and `boxfork info` shows this.
  On a cloud machine, add the rule yourself after the daemon starts, and give the machine no role or service account.
  The rule stays until the machine restarts.

  ```sh
  subnet=$(docker network inspect boxfork --format '{{(index .IPAM.Config 0).Subnet}}')
  for dst in 169.254.0.0/16 168.63.129.16 100.100.100.200 192.0.0.192; do
    sudo iptables -I DOCKER-USER -s "$subnet" -d "$dst" -p tcp ! --dport 53 -j REJECT
    sudo iptables -I DOCKER-USER -s "$subnet" -d "$dst" -p udp ! --dport 53 -j REJECT
  done
  ```

  These are the addresses to which the rule of the daemon applies, for TCP and UDP.
  The rule of the daemon also refuses all other kinds of traffic to these addresses.
  If something makes the `boxfork` network again, it can get a different range, and then you must set the rule again for that range.
- The image has no NVIDIA tools and gives no GPUs, so on a GPU machine, use the installer.
- The log of the daemon gives a warning that the API is on plain HTTP outside the machine.
  The cause is that the daemon sees the address of the container, not the `-p 127.0.0.1:` in front of it.
- **Caution:** Run only one daemon for each Docker.
  The two daemons share the volumes and the network `boxfork`. A daemon of 0.4.1 or earlier also removes the sandboxes of the other daemon when it starts.

## In a container that you rent

Some services rent a container and not a machine.
Such a container is a container of a cloud, a pod of Kubernetes without privileges, or a runner of a build service.
Docker and gVisor do not run there, because such a container cannot make new namespaces.
For that case, start the daemon with `--isolation process`.
That mode makes no container: each sandbox is a folder and a Linux user of its own.
Its programs are plain processes of your container.

**Caution:** Run only your own code in that mode.
The kernel of the machine is open to each sandbox, and one sandbox can take the memory of all the others.
Read [The process isolation mode](security.md#the-process-isolation-mode) before you use it.

The container needs these items:

- Linux with Landlock that the kernel enforces, and with seccomp. Landlock came in kernel 5.13.
- The root user inside the container. The daemon gives each sandbox a Linux user, and that needs root.
- `/proc` mounted. The daemon finds the processes of a sandbox there.
- A directory that lives as long as the container, for the data of the daemon.

The daemon refuses the mode at its start when one item is missing, and the message names it.

A sandbox of that mode has no image: it runs the programs of your container.
So put what a sandbox needs in the image of the container itself.
A create request names the image `process:local`, or no image at all, and each sandbox reports the image `process:local`.

These steps run in any such container, and they name no provider.
Run them as the root user of the container.
They take the latest release. For this mode, use release 0.5.0 or later, because the releases before it have defects of the mode ([The process isolation mode](security.md#the-process-isolation-mode)).

1. Install the binary for the chip type of the container.
   `uname -m` gives `x86_64` for amd64 and `aarch64` for arm64, and these lines select the archive from that:

   ```sh
   case "$(uname -m)" in
     x86_64) arch=amd64 ;;
     aarch64) arch=arm64 ;;
   esac
   curl -fsSL "https://github.com/mvplab-ai/boxfork/releases/latest/download/boxfork-linux-$arch.tar.gz" \
     | tar -xzf - -C /usr/local/bin boxfork
   ```

   Many containers that you rent are arm64.

2. Start the daemon:

   ```sh
   boxfork serve --isolation process --data-dir /var/lib/boxfork --block-metadata off
   ```

3. In a second shell of the container, read the key and ask the daemon what it found:

   ```sh
   export BOXFORK_API_KEY="$(cat /var/lib/boxfork/api-key)"
   boxfork info
   ```

4. Create a sandbox, run a command in it, and remove it:

   ```sh
   sbx="$(boxfork create --timeout 10m)"
   boxfork exec "$sbx" 'echo "I am $(id -un) in $PWD"'
   boxfork kill "$sbx"
   ```

`boxfork info` reports the isolation `process`, the release of the kernel, the Landlock ABI, and if the kernel holds each sandbox to its own ports.
The command of step 4 prints the user of the sandbox and its folder, which is its home and its working directory.
`boxfork ls` shows that folder in the column `WORKDIR`.

More rules for such a container:

- Run the daemon as the first process of the container, or under an init that collects orphaned processes.
  A sandbox leaves processes behind, and something must collect them.
- The sandboxes outlive a restart and a crash of the daemon.
  Each process of a sandbox is a child of the daemon, but it starts in a session of its own.
  Nothing ties it to the life of the daemon.
  The sandboxes do not outlive the container.
  Keep the data directory as long as the container.
  The daemon writes the folder, the user and the first process of each sandbox there, and reads them again at its next start.
- The API listens on `127.0.0.1:7070`, which is this container alone.
  To reach it from outside, read [Serving the API to other machines](#serving-the-api-to-other-machines).
- The daemon refuses `--dns`, `--docker-host`, `--default-image`, `--block-metadata require`, `--gpu-check require` and `--gpu-driver cdi` with this mode.
  [reference/configuration.md](reference/configuration.md#isolation) gives the reason for each one.
- A sandbox writes files only in its folder and in its writable volumes.
- `boxfork run` works with this mode. The agent must be a program of the container, on the `PATH` of the daemon, because a sandbox installs nothing as root.
  For example, install Claude Code with `npm install -g @anthropic-ai/claude-code@latest` before you run `boxfork run claude`.
  The project goes to `work` in the folder of the sandbox. [A run in the process isolation mode](reference/cli.md#a-run-in-the-process-isolation-mode) gives each difference.
- The daemon sets no limit on memory or CPU in this mode, and it refuses a sandbox that asks for one.
- Keep the container itself away from the metadata service of the cloud, and give it no role and no service account.
  The sandboxes are on the network of the container, so a rule for their traffic is a rule for the traffic of the daemon.
- In a GPU container, `boxfork create --gpu 1` gives a sandbox a GPU of the container, and the sandbox opens only the device files of that GPU.
  A sandbox without `--gpu` opens no GPU.
  [The GPUs of a sandbox](security.md#the-gpus-of-a-sandbox) gives the rules and what they do not hold.
- The users of sandboxes are not the users of the accounts of the image.
  [The users of sandboxes](security.md#the-users-of-sandboxes) gives the range of users.

## On Kubernetes

This section is for you if you have a Kubernetes cluster and want each sandbox as a pod.
At the end, the API service answers the same HTTP API as a daemon, and the network policies keep the sandboxes apart.
On kind, the steps take about 30 minutes, most of it for the build of the images.

On a Kubernetes cluster, boxfork is a Helm chart with these parts:

- the operator, which makes one pod for each `Sandbox` object
- the API service, which speaks the HTTP API of boxfork
- the node agent on each node, which saves the files of a sandbox for snapshots, forks and suspensions
- a registry for the images of the snapshots, or a registry of your own

Thus the SDKs, the CLI and the MCP server work with no change, and a team can also create sandboxes with `kubectl` and GitOps.
For a few Linux machines without Kubernetes, see [k3s.md](k3s.md). It makes a cluster with k3s and installs boxfork on it.
[internals/kubernetes.md](internals/kubernetes.md) describes how the parts work, and what is not proven.
[What we tested on Kubernetes](#what-we-tested-on-kubernetes) tells you where these steps ran.

### What the cluster needs

- gVisor on each node that runs sandboxes, with two containerd runtimes and two RuntimeClasses:

  | RuntimeClass | Handler | Settings of `runsc` | Use |
  |---|---|---|---|
  | `gvisor` | `runsc` | `overlay2 = "none"` | All sandboxes with a network |
  | `gvisor-offline` | `runsc-offline` | `overlay2 = "none"`, `network = "none"` | Sandboxes without network. They have only the device `lo`. |

  [scripts/kind-gvisor.sh](../scripts/kind-gvisor.sh) shows the files and the settings.
  With `--set runtimeClass.create=true`, the chart makes the two RuntimeClasses. The nodes still need the runtimes.
- A network plugin that enforces network policies. See "If the network plugin ignores network policies".
- The address ranges of the pods, the services and the nodes of the cluster. See "Give the address ranges of the cluster".
- A default storage class, for the state of the API service, for volumes and for the registry.
- containerd on each node, for snapshots. The node agent uses its socket, `/run/containerd/containerd.sock` by default.
- For the registry of the chart: kube-proxy in the mode `iptables`, the default. See "Snapshots and the registry".
- Helm and `kubectl`. We used Helm 4.3 and `kubectl` 1.37.

### Try it on kind

1. Make a kind cluster with gVisor on each node:

   ```sh
   KUBECONFIG_OUT=$HOME/.kube/kind-boxfork sh scripts/kind-gvisor.sh
   export KUBECONFIG=$HOME/.kube/kind-boxfork
   ```

   With Podman, set `KIND_EXPERIMENTAL_PROVIDER=podman` first.
   For two worker nodes, set `WORKERS=2`, so that a snapshot can start again on the other node.
2. Do the procedure in "Install the chart". In step 1, load the images into the nodes and do not push them:

   ```sh
   docker save -o boxfork-operator.tar boxfork-operator:dev
   docker save -o boxfork-helper.tar boxfork-helper:dev
   kind load image-archive --name boxfork boxfork-operator.tar
   kind load image-archive --name boxfork boxfork-helper.tar
   ```

   With Podman, use `podman` in place of `docker`.
   Podman gives the images the names `localhost/boxfork-operator` and `localhost/boxfork-helper`, so give these names to the chart in step 2.

[scripts/proof/k8s-phase1.sh](../scripts/proof/k8s-phase1.sh) does all of these steps and checks the result.
[scripts/proof/k8s-phase2.sh](../scripts/proof/k8s-phase2.sh) does them too, and checks snapshots, forks and pools on two worker nodes.

### Install the chart

Each release publishes the two images of the chart on GHCR, for x86_64 and arm64: `ghcr.io/mvplab-ai/boxfork-operator` and `ghcr.io/mvplab-ai/boxfork-helper`.
The chart uses them by default, with the version of the release as the tag.

1. This step is optional. To use your own images, build them in the source tree.
   Then push them to a registry that the cluster can use:

   ```sh
   docker build -f operator/Dockerfile -t boxfork-operator:dev .
   docker build -f operator/helper.Dockerfile -t boxfork-helper:dev .
   ```

2. Make the namespace, and let it admit only pods of the Pod Security level `baseline`.
   The operator makes pods there, and a pod with a `hostPath` is root on its node. Sandboxes run as root, so do not use `restricted`:

   ```sh
   kubectl create namespace boxfork
   kubectl label namespace boxfork pod-security.kubernetes.io/enforce=baseline
   ```

   `helm install` refuses a namespace without this label.
   The operator also checks the namespace at its start, and stops if it admits a `hostPath`.
3. Install the chart.
   If you built your own images, give their names and tags: `--set image.repository=...`, `--set image.tag=...`, `--set helperImage.repository=...` and `--set helperImage.tag=...`.
   Give the address ranges of the cluster. These are the values for kind on Podman:

   ```sh
   helm install bf operator/chart -n boxfork \
     --set 'networkPolicy.podCIDRs={10.244.0.0/16}' \
     --set 'networkPolicy.serviceCIDRs={10.96.0.0/16}' \
     --set 'networkPolicy.nodeCIDRs={10.89.0.0/24}'
   ```

4. Wait until the API service is ready.
   It first starts test sandboxes to check gVisor and the network, which can take some minutes on a new node.

   ```sh
   kubectl -n boxfork rollout status deploy/bf-api --timeout=5m
   ```

5. Make sure that the API service saw the network keep sandboxes apart.
   Find the line "boxfork API service is serving" in the log of the API service:

   ```sh
   kubectl -n boxfork logs deploy/bf-api | grep 'is serving'
   ```

   It must give `"network_isolated":true`, and `"snapshots":true` for snapshots, forks and suspensions.

The chart makes an API key in the Secret `bf-api-key`, and it keeps the key at each upgrade.
To use a key of your own, put it in a Secret and give `--set api.apiKey.existingSecret=<name>`.
With `helm template`, as GitOps tools use it, the chart makes a new key and new logins of the registry each time.
Thus for GitOps, make these Secrets yourself, as "Snapshots and the registry" shows.

The node agent and the registry run in the namespace `boxfork-bf-system`, which the chart makes and in which the API service has no rights.

These values limit the disk:

| Value | Default | Meaning |
|---|---|---|
| `operator.sandboxEphemeralStorage` | `10Gi` | The most that each sandbox writes to the disk of its node, with its logs. The kubelet evicts a sandbox that writes more. |
| `snapshots.maxSize` | `4Gi` | The largest new layer of a snapshot, compressed. A larger snapshot fails with the reason. |
| `snapshots.agent.tempSize` | `10Gi` | The temporary space of the agent. Give at least two times `snapshots.maxSize`, because the agent saves two snapshots at the same time. |

The file [operator/chart/values.yaml](../operator/chart/values.yaml) gives all settings, for example the default image and the timeout.

### Give the address ranges of the cluster

A sandbox must not reach the cluster itself: the API service, the operator, the Kubernetes API server, the kubelets and the pods of other namespaces.
The network policy of the sandboxes blocks the address ranges that you give in three values:

| Value | Addresses | On kind |
|---|---|---|
| `networkPolicy.podCIDRs` | The pods | `10.244.0.0/16` |
| `networkPolicy.serviceCIDRs` | The services | `10.96.0.0/16` |
| `networkPolicy.nodeCIDRs` | The nodes | The IPv4 range of the network `kind`, for example `10.89.0.0/24` on Podman or `172.18.0.0/16` on Docker |

On kind, get the ranges with these commands:

```sh
kubectl -n kube-system get configmap kubeadm-config -o jsonpath='{.data.ClusterConfiguration}' | grep -E 'podSubnet|serviceSubnet'
docker network inspect kind | grep Subnet
```

On a cloud cluster, get the ranges from the settings of the cluster and of its network.
A list can contain IPv4 and IPv6 ranges.

Some network plugins send pod traffic between nodes through a tunnel, for example flannel with VXLAN in k3s.
Then a node reaches the registry on a different node from the address of its tunnel, which is in the range of the pods.
Add the tunnel address of each node to `networkPolicy.nodeCIDRs`. If not, a fork or a move to a different node fails with `ErrImagePull`.
[k3s.md](k3s.md#4-install-the-chart) shows how to find these addresses with flannel.
With empty values, a sandbox can reach the cluster, and the API service reports the network as not isolated.

### If the network plugin ignores network policies

Some network plugins ignore network policies, and then these items are true:

- A sandbox with a network can reach the other sandboxes, the metadata service of the cloud and the cluster.
- The API service starts, but it logs a warning and gives `network_isolated` and `metadata_blocked` as `false` in `GET /v1/info`.
- A sandbox without network still has no network, because it uses the RuntimeClass `gvisor-offline`.
- Without the RuntimeClass `gvisor-offline`, the API service refuses a sandbox without network with the error `unsupported`.

The same is true when you install the chart with `--set networkPolicy.enabled=false`.
Use such a cluster only for code that you trust.

### Connect a client

1. Make the API service available on your computer:

   ```sh
   kubectl -n boxfork port-forward svc/bf-api 7070:7070
   ```

2. In a different terminal, give the address and the key to the client:

   ```sh
   export BOXFORK_URL=http://127.0.0.1:7070
   export BOXFORK_API_KEY=$(kubectl -n boxfork get secret bf-api-key -o jsonpath='{.data.api-key}' | base64 -d)
   ```

3. Use the SDK as on one machine:

   ```python
   from boxfork import Sandbox

   with Sandbox.create("ubuntu:24.04") as sbx:
       print(sbx.run("uname -r").stdout)   # 4.19.0-gvisor
   ```

Each sandbox is a `Sandbox` object and a pod in the namespace `boxfork`:

```sh
kubectl -n boxfork get sandboxes
```

### Create a sandbox with kubectl

1. Write the object to a file, for example `sandbox.yaml`:

   ```yaml
   apiVersion: boxfork.dev/v1alpha1
   kind: Sandbox
   metadata:
     name: my-sandbox
     namespace: boxfork
   spec:
     image: ubuntu:24.04
     cpu: "1"
     memoryMB: 1024
   ```

2. Apply the file, and wait until the phase is `Running`:

   ```sh
   kubectl apply -f sandbox.yaml
   kubectl -n boxfork wait sandbox/my-sandbox --for=jsonpath='{.status.phase}'=Running --timeout=3m
   ```

3. Use the sandbox from a client. Its ID is the name of the object:

   ```python
   sbx = Sandbox.connect("my-sandbox")
   print(sbx.run("hostname").stdout)   # my-sandbox
   ```

The API service finds the object some seconds after its phase is `Running`.
It waits until the operator sees the network policy in effect on the pod: the condition `NetworkPolicy` is `True`.
A sandbox that `kubectl` made has no timeout, so delete it with `kubectl delete`, or kill it from a client.
If the sandbox does not start, `kubectl -n boxfork get sandbox my-sandbox -o wide` shows the cause in the column `Message`.

### Snapshots and the registry

Snapshots, forks, pools and suspensions work as on one machine. The SDK does not change:

```python
sbx = Sandbox.create("ubuntu:24.04")
snap = sbx.snapshot()
copies = sbx.fork(3)                       # on different nodes, when the scheduler can
other = Sandbox.create(snapshot=snap.id)   # on any node
```

The node agent saves the files of a sandbox as an image in a registry.
A sandbox from a snapshot pulls that image on its node.
Each snapshot is also a `SandboxSnapshot` object: `kubectl -n boxfork get sandboxsnapshots`.

By default, the chart runs a registry in the namespace of the agent, with a volume of 10 GiB and two logins.
The agent pushes and deletes with one login, in the cluster only. The nodes pull with the other login, which only reads.

The nodes pull at `localhost:30500`, which needs kube-proxy in the mode `iptables` to send a node port on `localhost` to the registry.
The node port is open on each address of each node, so keep it from outside the cluster with a firewall.
Give `networkPolicy.nodeCIDRs`, so that only the nodes reach the registry at that port.

For GitOps, make the Secrets of the two logins yourself, and give their names:

| Value | Secret |
|---|---|
| `snapshots.registry.loginSecret` | The push login: the keys `username`, `password` and `htpasswd`, in the namespace of the agent |
| `snapshots.registry.pullLoginSecret` | The pull login: the key `htpasswd`, in the namespace of the agent |
| `snapshots.registry.pullSecret` | The pull login for `localhost:30500`, of the type `kubernetes.io/dockerconfigjson`, in the namespace `boxfork` |

The agent fetches the layers of an image that its node deleted, as on kind, from the registry of that image.
It connects only to public addresses for this, so for a registry in your network, give its name in `snapshots.agent.originAllow`.

If the cluster does not have kube-proxy in the mode `iptables`, or you want a registry of your own, do these steps:

1. Make a Secret with the keys `username` and `password` in the namespace of the agent. The agent pushes with it.
2. Make a Secret of the type `kubernetes.io/dockerconfigjson`, for the nodes to pull with, in the namespace `boxfork`.
3. Install the chart with these values:

   ```sh
   --set snapshots.registry.create=false \
   --set snapshots.registry.pull=registry.example.com/boxfork \
   --set snapshots.registry.loginSecret=<first Secret> \
   --set snapshots.registry.pullSecret=<second Secret>
   ```

The agent pushes to `https://` and the host of `pull`, unless you give `snapshots.registry.endpoint`.
Some nodes delete the layers of an image after they unpack them, as kind does.
The agent then gets the layers of the image of the sandbox again from its registry, without a login.
A private image there makes a snapshot fail.
The registry does not free the space of a deleted snapshot by itself, so run its garbage collection from time to time.

To install without snapshots, give `--set snapshots.enabled=false`: the chart then has no node agent, no registry and no namespace for them.

### Join a control service

The API service can join a control service, `boxfork-control`, as one cluster.
Then one address serves the sandboxes of this cluster, of other clusters and of daemons.
The API service opens the connections to the control service.
Thus the cluster needs no open port, no Ingress and no change to its network policies.
Give the address, the name and the labels of the cluster in the values `join.*`.
Give the join token in a Secret, never as a value:

```sh
kubectl -n boxfork create secret generic bf-join --from-file=token=k8s-eu.token
helm upgrade bf operator/chart -n boxfork --reuse-values \
  --set join.control=https://control.example.com:7443 \
  --set join.clusterName=k8s-eu --set join.labels.cloud=gcp \
  --set join.tokenSecret.name=bf-join
```

The page [clusters.md](clusters.md#join-a-kubernetes-cluster) gives all the steps, also for a certificate authority of your own.
The script [scripts/proof/control-k8s.sh](../scripts/proof/control-k8s.sh) joins two kind clusters to one control service and checks the result.

### Drain a node, and upgrade boxfork

When a node goes out of use, the operator moves each running sandbox on it to a different node.
The node agent saves the files of the sandbox, and the next pod starts from them with the same sandbox ID.
The processes of the sandbox stop, because a move keeps the files only, as a snapshot does.

The sandbox is paused from the save to the end of the move. A command that runs at that time fails, and a new command waits for the move.
A write that the client saw end is not lost.
The process of a command that failed because of a move continues if the move fails. Thus the client must run such a command again only if that is safe.

The operator starts a move when the node is cordoned, or when the cluster autoscaler or Karpenter marks the node to remove it.
Each sandbox has a PodDisruptionBudget, so an eviction waits until the sandbox moved.
The budget also stops the cluster autoscaler and Karpenter: they do not mark its node for a scale-down, a consolidation or a drift.
To drain a node, do these steps:

1. Drain the node. The flags are necessary because the sandbox pods use `emptyDir` volumes and the node agent is a DaemonSet:

   ```sh
   kubectl drain <node> --ignore-daemonsets --delete-emptydir-data --timeout=10m
   ```

2. If the drain does not end, read the move of each sandbox on the node:

   ```sh
   kubectl -n boxfork get sandboxes -o wide
   kubectl -n boxfork get sandbox <name> -o jsonpath='{.status.move}'
   ```

3. If a move has the step `Failed`, read its message. A move fails for one of these reasons:
   - The save fails 3 times, or takes more than `snapshots.saveTimeout`.
   - No node agent runs on the node.
   - The next pod does not run in `snapshots.moveStartTimeout`, 5 minutes by default.

   The sandbox then continues on its node.
   While the node stays cordoned, the move starts again after 30 seconds, 1 minute and 2 minutes.
4. If the move is still `Failed` after 3 tries, delete the sandbox, or uncordon the node to keep it there.
5. When the work on the node is done, uncordon it:

   ```sh
   kubectl uncordon <node>
   ```

**Caution:** Do not use `kubectl drain --disable-eviction` or `kubectl delete pod` on a sandbox pod. The sandbox loses its files.

A cordon alone also moves the sandboxes of the node.
To turn the moves off, give `--set snapshots.moveOnDrain=false`.
The operator then deletes the PodDisruptionBudgets that it made, and ends each move under way.
A drain then evicts the sandbox pods, and the sandboxes lose their files.

During a move, the next pod starts before the operator deletes the old pod, so these limits apply:

- A ResourceQuota of the namespace must have space for one more sandbox pod.
- A sandbox with a `ReadWriteOnce` volume cannot move: the next pod on a different node cannot attach the volume. The move fails, and the drain waits.
- A sandbox with a volume on storage that only its node reaches, such as `local-path`, cannot move. The move fails, and the drain waits.

The node agent must run on each node where sandboxes run, and it tolerates the taint `nvidia.com/gpu`.
If your nodes have other taints, add them to `snapshots.agent.tolerations`.

**Caution:** Do not turn the snapshots off while a sandbox moves. The node agent then stops, and the sandbox that it holds paused stays paused.
If this occurs, turn the snapshots on again. The node agent resumes the sandbox at its start.

A `helm upgrade` replaces the node agent on one node at a time.
A stopped agent ends the save that it is in, for a maximum of `snapshots.agent.stopGracePeriodSeconds`, 330 seconds by default.
Give it at least the time of your largest save.

The cluster autoscaler adds a GPU node for the pod of a sandbox that waits for a GPU. It does not remove a node with a sandbox, and Karpenter removes one only for a forced disruption.
To remove a GPU node, drain it. [internals/kubernetes.md](internals/kubernetes.md#gpu-node-pools) gives the details.

### What we tested on Kubernetes

We ran each step of this section on kind clusters with gVisor: arm64, Kubernetes 1.37.0, on Podman.
One cluster had one node. One cluster had a control plane and two workers, for the snapshots across nodes and for a drain of a node with 4 sandboxes.
The two clusters also joined one control service on the same computer.
Nothing ran on a cloud cluster or on a node with a GPU.

### What does not work on Kubernetes yet

- Pause and resume. The API gives the error `unsupported`.
- A terminal session and a port bridge before Kubernetes 1.30. The API gives the error `unsupported`.
  From 1.30 they work, through the exec of the API server. The chart's exec policy needs 1.30 too: on an older cluster, install with `--set execPolicy.enabled=false`.
- A terminal session and a port bridge through a control service to an API service of 0.4.1 or earlier. The control service gives the error `unsupported`.
  Upgrade the chart: an API service of a later release takes them through a control service as a daemon does.
  No run of this section carried a session through a control service to a cluster.
- A port bridge or a terminal in a sandbox from a pod made before the upgrade to this release: the error is `helper_too_old`. Create the sandbox again.
- A cut of a port bridge through `kubectl port-forward`. The reset of the API service reaches the client as an ordinary end, and `kubectl port-forward` stops.
  Reach the API service through a NodePort, a load balancer or an ingress that passes an upgrade.
- A client of a terminal session or a port bridge that reads nothing for 45 seconds, while output waits for it. The API service cuts the session.
- More than 32 terminal sessions and port bridges of one sandbox at once, by default. Each takes tasks from the limit of tasks of the pod on its node, and a sandbox at that limit ends.
  Set `api.maxSessions` after you read that limit: see [internals/kubernetes.md](internals/kubernetes.md#the-cost-of-a-session).
- More than 20,000 sandboxes of one release with an exec. The list of the exec policy holds no more, and a sandbox that it leaves out gets the error `limit_reached`.
  While the operator does not run, a new sandbox gets no exec: the policy refuses it after 10 seconds.

**Caution:** Before a `helm upgrade` to a release with the exec policy, apply the CRDs. Helm does not change them at an upgrade.
Without the CRD of `SandboxPodSet`, the operator cannot write its list, and the policy refuses each exec of the API service:

```sh
kubectl apply --server-side --force-conflicts -f operator/chart/crds/
```
- Snapshots on nodes without containerd, for example with CRI-O.
- GPUs through the HTTP API. A `Sandbox` object can ask for GPUs with `gpus: 1`, but nothing ran on a node with a GPU.
  For the same reason, the API service reports no GPUs to a control service.
- More than one replica of the API service.

## Remove it

```sh
sudo sh install.sh --uninstall
```

This command removes the service and the binary, and keeps these items:

- the sandboxes that run
- the data in `/var/lib/boxfork`
- the settings
- Docker
- gVisor
- a certificate that `--tls-domain` got, and its renewal by certbot

A machine that the first-boot script installed stays without boxfork at later boots.

The command gives the name of a certificate of certbot that the service used.
certbot continues to renew it, and each renewal needs port 80.
To remove the certificate and stop its renewal, run `sudo certbot delete --cert-name <name>`.
The timer `certbot.timer` is a part of the package `certbot`, and `sudo apt-get remove certbot` removes the two.
The key of your account at the authority stays in `/etc/letsencrypt/accounts`. `sudo certbot unregister` closes the account.
A later run of the installer with `--no-tls` or a certificate of your own says the same.

## What it assumes about the machine

- **No other person has an account on the machine.** A person who can use Docker on the machine has the same power as root and can read the API key.
  With plain HTTP, there is one more risk: a local user can take the port of the API while the daemon does not run.
  Then the next `boxfork` command that runs on the machine sends the API key to that user.
  With HTTPS, that command examines the certificate first.
- **A machine image that you make from the machine is a copy of the machine.** The copy includes the API key, so each machine that starts from the image answers to it.
  Before you make an image, do these steps:

  1. Stop the service.
  2. Delete `/var/lib/boxfork/api-key`.

  Then each new machine writes its own API key when the service starts for the first time.

## What cannot host it

The steps of this page need a virtual machine or a physical machine.
Docker and gVisor do not run in a container that you rent, because such a container cannot make new namespaces.

A container that you rent runs the daemon in one mode: `--isolation process`, which makes no container for a sandbox.
That mode is for your own code only.
[In a container that you rent](#in-a-container-that-you-rent) gives the steps, and [security.md](security.md#the-process-isolation-mode) gives what the mode does not protect.

The installer also needs Docker as the systemd service `docker.service`, which the packages from Docker set up.
If Docker comes from a snap package, or a different engine answers to the `docker` command, the installer tells you and changes nothing.
In that case, install Docker Engine from docker.com first.

## What we tested

We ran these items on a new Ubuntu 24.04 system (arm64) with Docker 29 and gVisor:

- the installer
- an upgrade
- the first-boot script
- HTTPS
- the container image

On 6 December 2026, the installer ran on a Google Cloud VM: x86_64, Ubuntu 24.04, an NVIDIA L4 with driver 580.178.04, Docker 29.10.1.
It found the GPU, set up gVisor with `--nvproxy`, and its test sandbox passed.
[gcp.md](gcp.md#what-ran-on-a-real-project) gives the record.

In CI, on GitHub-hosted x86_64 runners, the workflow `e2e` installs each pull request with the installer.
The workflow `release` installs each release with its install command, and verifies an archive and an image with `gh attestation verify`.
The other parts of this page did not run on x86_64 or on a real cloud account.
On a system without `apt` (Fedora, RHEL and related systems), the steps of the installer ran only against stand-ins.
We wrote the cloud guides ([AWS](aws.md), [Google Cloud](gcp.md)) from the documentation of the providers, and the guides say this.

On 13 December 2026, [When a package source fails](#when-a-package-source-fails) ran with the real `apt` in containers of Ubuntu 24.04, Ubuntu 22.04 and Debian 12 (arm64).
Each container had the source of Microsoft that a runner of GitHub has. A local server then answered 403 for it, with the messages that the runner got.

- The installer of `main` stopped after 20 tries, in 2 to 3 minutes. The installer with the change installed `runsc` from the source of gVisor, and ended with success. The package lists of Microsoft stayed.
- With the source of the distribution on that server too, the installer stopped in less than 2 seconds, and its message gave that source.
- On Ubuntu 24.04 without Docker, the script of Docker installed `docker-ce` from the source of Docker. The installer of `main` stopped after 3 tries of that script.

In the other runs, a stand-in answered for Docker, because a container cannot run the engine. No real runner of GitHub is part of this record.

On 14 December 2026, the installer with `--tls-domain` ran in containers of Ubuntu 24.04, Ubuntu 22.04 and Debian 12 (arm64) with systemd.
The authority was [Pebble](https://github.com/letsencrypt/pebble), a test ACME service, which gave certificates for 7 days. Docker answered names on a network of containers.

- The installer installed certbot of the distribution, got a certificate through port 80, and turned on `certbot.timer`.
  A client on a different container ran `boxfork info` over `https://<name>`, with the root certificate of Pebble as its only trust.
- `systemctl start certbot.service`, the unit that `certbot.timer` starts, renewed the certificate.
  The client then got a certificate with a different serial number. The daemon kept its process, and a command that streamed across the renewal ended with all its output.
- The key stayed `0600` for root, in directories for root only.
- On Ubuntu 24.04, the check stopped the installer in three cases, before a request to the authority.
  The cases were a name without an address, port 80 in use, and a name of a different server.
  For a name without a server on port 80, Pebble refused, and the installer said that nothing answered on port 80.
  After the four failures, the machine had no file of boxfork, and the next run ended with success.

In these runs, a stand-in answered for Docker, and the daemon used `--isolation process`, because a container cannot run the engine.
These items did not run: Let’s Encrypt itself, its staging service, a renewal that the timer started at its time, and a real machine with a public address.

For the client on a Mac, these items ran on 13 December 2026, on a Mac with an Apple chip and macOS 26.5:

- `make dist` built the two archives for macOS, and a second build gave the same bytes.
- `install-client.sh` of that folder installed the arm64 program, through `curl`, after it compared the checksum.
  `boxfork version` gave the version of the build, and `boxfork mcp` answered `initialize` and listed its ten tools.
- The amd64 program, unpacked from its archive, gave the same answers under Rosetta.
- [scripts/install_client_test.sh](../scripts/install_client_test.sh) runs the script against a stand-in Mac with `sh` and `dash`.

From release 0.5.0, the workflow `release` does the same checks before it publishes. It uses a GitHub runner with an Apple chip and a runner with an Intel chip.
After it publishes, it installs the client with the command of the release notes on the two runners.
These items did not run:

- the client for macOS against a daemon
- a program with the quarantine mark
- `boxfork serve` of the program for macOS with a container engine
