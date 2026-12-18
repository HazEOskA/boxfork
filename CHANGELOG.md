# Changelog

This page lists the changes of each release of boxfork that a user sees. It is for a person who installs, upgrades or uses boxfork.
Each release has these parts, when it has items for them: Added, Changed, Fixed and Security.
The notes of each release on [GitHub Releases](https://github.com/mvplab-ai/boxfork/releases) list each commit.

To upgrade a machine, run the install command again. [docs/self-hosting.md](docs/self-hosting.md#upgrade) gives the steps.

## Unreleased

These changes are planned for release 0.5.1.

### Changed

- `boxfork exec` now exits with 128 plus the number of the signal that ended the command.
  That is the `exit_code` of the API, and the status of `boxfork shell`.
  It exited with 1 before. A script that tests for 1 must test for the new value.
  The words `the command was ended by signal` stay on the standard error output.

### Fixed

- A default volume made by `--volume` at a daemon's start now gets its nonempty `boxfork.daemon` mark.
  Before, `New` made the volume before it read the mark. A second daemon then treated it as unmarked and permitted its deletion.
  The start saves a changed mark with all loaded records before it makes a volume.
  Existing volumes keep their labels and deletion rules. The volumes and network remain shared; see [default volumes](docs/internals/volumes.md#at-the-start-of-the-daemon).
- The CLI follows terminal size changes before it enters raw mode, and reads the size again after the session opens.
  A change while the daemon answers no longer leaves the old size in the session. Size flags keep their values.
- For a run through a pipe, a second signal ends the command even when the first signal canceled the request to open its session.
  The command keeps the sandbox, as it does when a signal stops an open session.

## 0.5.0 - 16 December 2026

Read these items before you upgrade:

- The container of a sandbox no longer has the ID of the sandbox in its name. A script that finds a container by its name must use the label `boxfork.id`. See "Changed".
- On Kubernetes, apply the custom resources of the chart before `helm upgrade`. See "Security".
- A cluster behind `boxfork-control` gets a port bridge or a terminal session only after its daemon or API service has this release. See "Added".
- Releases 0.4.0 and 0.4.1 have a defect in the process isolation mode: a removed sandbox can leave a process that runs. Upgrade a daemon of that mode. See "Security".

### Added

- A client can ask for an empty line in the stream of a command after each 15 seconds without output, with the new header `X-Boxfork-Beat`.
  A proxy or a load balancer that ends a connection with no traffic then keeps the stream, and the command continues. For example, nginx ends such a connection after 60 seconds.
  The SDKs and the CLI of this release ask on each stream. A stream without the header is as before, so a client of 0.4.1 or earlier gets no empty line.
  Behind a proxy with a limit of idle time, upgrade such a client.
- The field `mark` of `GET /v1/info`, and a line of `boxfork info`: the mark of the daemon, which is on each container that it makes. It is not a secret.

- HTTPS for a domain with one option of the installer: `install.sh --tls-domain box.example.com` ([#63](https://github.com/mvplab-ai/boxfork/issues/63)).
  The installer installs certbot of the distribution, gets a certificate through port 80 and turns on `certbot.timer`, which renews it.
  The API then listens on `0.0.0.0:443`, unless you give `--listen`. `--tls-email` gives an e-mail for the account at the authority.
  `--tls-acme-server` gives a different ACME directory, for example the staging service of Let’s Encrypt, which has high limits.

  Before it asks the authority, the installer does a check of the name and of port 80. If the check fails, it gives the cause and changes nothing of boxfork.
  The first-boot script takes `BOXFORK_TLS_DOMAIN`. [Over HTTPS](docs/install.md#over-https) gives the steps, and [decision 42](docs/decisions.md#42-https-for-a-domain-certbot-of-the-distribution-gets-the-certificate-and-the-daemon-reads-a-renewed-certificate-with-no-restart) gives the reason.
- A plugin for Claude Code ([#151](https://github.com/mvplab-ai/boxfork/issues/151)). This command gives Claude Code the MCP server `boxfork mcp` and the skill for the agent:

  ```sh
  claude plugin install boxfork --marketplace mvplab-ai/boxfork
  ```

  The plugin needs the client on the `PATH`, and `BOXFORK_URL` and `BOXFORK_API_KEY` in the environment. It installs nothing, uses no `sudo` and holds no key.
  Each window of Claude Code is a session of its own. [The plugin for Claude Code](docs/reference/mcp-and-tools.md#the-plugin-for-claude-code) gives the steps, and [decision 41](docs/decisions.md#41-the-plugin-for-claude-code-is-the-folder-of-the-skill-and-takes-its-settings-from-the-environment) gives the reasons.

- An OpenAPI file of the HTTP API, [docs/reference/openapi.json](docs/reference/openapi.json), in OpenAPI 3.1 JSON ([#152](https://github.com/mvplab-ai/boxfork/issues/152)).
  It gives each route of `/v1` with the fields of its request and of its answer, the statuses, the error codes and the API key.
  A program can make a client from it, and an agent can read it. The site serves it at <https://boxfork.dev/openapi.json>, and `llms.txt` links to it.
  A test makes the file from the code and fails when the two differ. A second test holds it against the answers of a test daemon, and `make docs-check` holds it against the reference page.
- `boxfork run` works with a daemon of the process isolation mode ([#155](https://github.com/mvplab-ai/boxfork/issues/155)).
  The agent is a program of the container of the daemon, and the command installs nothing and runs nothing as root.
  If the program is not on the `PATH` of the sandbox, the command stops before the copy and says what to install in the container.
  The project goes to `work` in the folder of the sandbox, and a setup line runs as the user of the sandbox.

  The snapshot of a setup is a copy of the folder. The first line of such a run says that the sandbox shares the kernel of the container.
  [A run in the process isolation mode](docs/reference/cli.md#a-run-in-the-process-isolation-mode) gives each flag, and [decision 40](docs/decisions.md#40-boxfork-run-in-the-process-isolation-mode-an-agent-of-the-container-the-project-in-work-of-the-folder-and-a-launcher-that-enters-a-directory-and-finds-a-program) gives the reason.
- In the process isolation mode, a terminal session starts in its `cwd`. It finds a program by its name on the `PATH` of the sandbox.
  `boxfork shell --cwd <dir>` and `boxfork shell <id> -- <program>` thus work in that mode as well.
  The launcher does both as the user of the sandbox, after Landlock. For this, the helper of this release is version 8.

- Environments for reinforcement learning and evaluation in the Python SDK: `Env` with `reset()` and `step(action)` on a sandbox, and `VecEnv` for N environments at the same time ([#15](https://github.com/mvplab-ai/boxfork/issues/15)).
  You give a function that brings a fresh sandbox to the start state, and a function that runs one action and returns a `Step`.
  `Step` has the order of Gymnasium: observation, reward, terminated, truncated, info. `AsyncEnv` and `AsyncVecEnv` are the same for `asyncio`.
  A reset creates a new sandbox, or with `reuse=True` it resets the sandbox to a snapshot with the daemon.

  A vector does not raise for one environment. A failure truncates the episode of that environment, with the error in `info["error"]`, and a reset brings it back.
  `close()`, the end of a `with` block and Ctrl-C kill each sandbox of the environments. The SDK keeps no dependency.
  [sdk/python/examples/env_eval.py](sdk/python/examples/env_eval.py) evaluates 32 environments at the same time, and [sdk/python/examples/gymnasium_env.py](sdk/python/examples/gymnasium_env.py) is an adapter for Gymnasium.
  See [the Python SDK reference](docs/reference/python-sdk.md#environments-for-reinforcement-learning-and-evaluation).
- `LeftBehind` takes the keyword arguments `by` and `marked`, so that `close()` of an environment raises it too. The message of `run_steps` is the same.
- The client for macOS in each release: `boxfork-darwin-arm64.tar.gz` for an Apple chip and `boxfork-darwin-amd64.tar.gz` for an Intel chip ([#150](https://github.com/mvplab-ai/boxfork/issues/150)).
  The program is the CLI and the MCP server `boxfork mcp`. A coding agent on a Mac can now use a daemon on a Linux machine with no build from the source.
  This command puts it in `~/.local/bin`, without `sudo`, and installs no daemon:

  ```sh
  curl -fsSL https://github.com/mvplab-ai/boxfork/releases/latest/download/install-client.sh | sh
  ```

  `install-client.sh` contains the checksums of the two archives of its release, and installs no archive with a different checksum.
  The release workflow installs each archive on a Mac of its chip type, and `boxfork version` and `boxfork mcp` must answer before it publishes.
  The program has no signature of Apple. [Install the client on a Mac](docs/install.md#install-the-client-on-a-mac) tells what to do with a file that a browser downloaded.
- The TypeScript SDK has the calls of the Python SDK ([#55](https://github.com/mvplab-ai/boxfork/issues/55)).
  New are the pool calls, `Volume.create` with a placement, and the port bridge: `Sandbox.forward`, `Sandbox.openPort` and `BridgeCut`.
  Under Bun over HTTPS, a port bridge has no end of an input.
- The TypeScript SDK has `runSteps`, with `StepFailed`, `TooManyRestarts` and `LeftBehind`. `runSteps` takes an `AbortSignal` to stop a task.
  Its tool kit refuses a negative `gpu` at the start.
- [The reference page of the TypeScript SDK](docs/reference/typescript-sdk.md) gives each call, and the tests run each example of that page.
- A limit of terminal sessions and port bridges for one sandbox: `--max-sessions` of the daemon and of the API service, and `api.maxSessions` of the chart.
  The default is the limit of processes of a sandbox divided by 32, thus 128. The chart gives 32 on Kubernetes, where one sandbox ended at 43 bridges on kind.
  The next session gets 429 with the code `limit_reached` and `Retry-After: 5`. A session keeps its place until its processes in the sandbox are gone.

  Before, many bridges to one sandbox took its processes, and then no command started in it. On Kubernetes such a sandbox ended.
- A port bridge and a terminal session on Kubernetes 1.30 and later ([#99](https://github.com/mvplab-ai/boxfork/issues/99)).
  `boxfork port-forward`, `boxfork shell`, and `forward` and `open_port` of the Python SDK now work against the API service of a cluster.
  Each session is one exec of the API server over a WebSocket, which carries each byte.
  For this, the helper got the mode `session` in its version 7. A sandbox from a pod made before the upgrade gives the code `helper_too_old`.

  The helper of a session carries the program in frames, and it ends only after the API service read the status of the program.
  Thus a client that pauses after the program ended still gets each byte and the status.
  A client that reads nothing for 45 seconds, while the port has more to send, gets a cut. The API service cuts the session before client-go ends its WebSocket, which leaves nothing behind.
  A sandbox that ends on its own cuts its sessions after 5 seconds.

  Decision 36 in [docs/decisions.md](docs/decisions.md) gives the design.
  The routes are the same as on a daemon, so `Sandbox.forward` and `Sandbox.openPort` of the TypeScript SDK reach a cluster too.
  They did not run against one.
- A trusted isolation level for one sandbox: a plain container without gVisor and without Linux capabilities, for your own code only ([#16](https://github.com/mvplab-ai/boxfork/issues/16)).
  A create, a fork and a pool ask for it with the field `isolation`, the CLI flag `--isolation trusted` and the SDK parameter `isolation="trusted"`.
  The daemon refuses it with 403 and the new code `not_permitted` unless the administrator starts it with `--allow-trusted`. The flag is off by default.
- A model can ask for a trusted sandbox through the argument `isolation` of `sandbox_create`, where the daemon permits it.
  The code of that model then runs without gVisor. [docs/security.md](docs/security.md#the-trusted-level-of-one-sandbox) gives what the level does not protect.
- A daemon of 0.4.1 or earlier has no trusted level. It refuses a request of this client for one with 400 `invalid_request`, `unknown field "isolation"`, and makes no sandbox of a different level.
- A trusted sandbox starts only from an image or from a snapshot of a trusted sandbox. Each snapshot and each pool reports its `isolation`.
  After a restart without the flag, the trusted sandboxes that exist stay, and the daemon makes no new container without gVisor for them.
- `GET /v1/info` has `allow_trusted`. `boxfork info` has a line for it, and `boxfork ls`, `boxfork snapshots` and `boxfork pools` have a column `ISOLATION`.
- A sandbox has the field `stuck` when the daemon cannot bring it back, with the reason and what to do. An example is a trusted sandbox after a start without `--allow-trusted`.
  `boxfork ls` gives the reason under the table, and the SDKs give it as `stuck`. The line of the sandbox in the tool kit ends with it.
- A port bridge and a terminal session through `boxfork-control` ([#99](https://github.com/mvplab-ai/boxfork/issues/99)).
  `boxfork port-forward` and `boxfork shell` work with the address and the key of a control service.
  So do `forward` and `open_port` of the Python SDK, and `forward` and `openPort` of the TypeScript SDK.
  The control service carries each session on one connection that the cluster of the sandbox opened, so no machine opens a port for it.
  It passes on each end as it came. A bridge that did not end on its own gets a reset, and a terminal session gets a cut frame with the reason.

  Decision 37 in [docs/decisions.md](docs/decisions.md) gives the design, and [docs/clusters.md](docs/clusters.md#port-bridges-and-terminal-sessions) gives the use.

  Each cluster must run a daemon or an API service of this release. A cluster of 0.4.1 or earlier gets no session.
  The control service answers 501 `unsupported`, and the message names the cluster and the version to upgrade to.
- `boxfork-control serve --max-sessions`, 1024 by default: the most port bridges and terminal sessions open through the control service at one time.
  One more gets 429 `limit_reached` with `Retry-After: 5`.
- `boxfork-control serve --max-opening`, 32 by default: the most port bridges and terminal sessions that wait at one time for the answer of one cluster.
  One more gets 503 `cluster_busy` with `Retry-After: 5`. A cluster that does not answer the opening in 10 seconds gives 504 `cluster_not_answering`.
  So a cluster that stalls holds at most 32 places of `--max-sessions`, for 10 seconds each. The sessions to the other clusters keep the rest.
- A port bridge and a terminal session leave one idle connection of their cluster for the ordinary calls. So a burst of sessions does not hold up a create or a get of the same cluster.
  A session that finds only that connection idle for 10 seconds gets 503 `cluster_busy`, and the message says that it needs a second one.
- The reason of a cut terminal session names no address of a computer.
  The control service, the daemon and the API service give a fixed reason for each kind of cut.
  The error itself goes to their log.
- A connection of a session that the system ended because the other end gave no answer is said as a timeout. The CLI then does not blame the sandbox.
- `GET /v1/clusters` of the control service gives `sessions` for each cluster: the port bridges and terminal sessions that the control service carries to it now.
  It also gives `opening`: the sessions that wait for the answer of the cluster.
- The code `control_stopping`, with the status 503: a control service that stops opens no session.
  The stop ends each terminal session with a cut frame that gives the reason, and each port bridge with a reset.

### Changed

- The Python SDK, the Go client, the CLI and `boxfork mcp` give a new text when a connection ends after a request went out.
  The text says that the connection was lost before the answer came. It also says that the client sets no time limit, and that the daemon or a proxy ended it.
  Before, the text said that the daemon was not reachable.
  A stream that ends early says the same in each client. An answer 502, 503 or 504 that is not an error of the daemon says that something on the way gave it.
- The container of a sandbox has a random name, for example `boxfork-k3z5x2m7q4wb9t1a`, and no longer `boxfork-<sandbox ID>` ([#173](https://github.com/mvplab-ai/boxfork/issues/173)).
  The name server of Docker gives the name of a container to the other containers of its network, and a trusted sandbox can ask it. The ID is now in the label `boxfork.id` only.
  **Change your scripts:** find the container of a sandbox with `docker ps -a --filter label=boxfork.id=<sandbox ID>`, not by its name.
  At its start, the daemon renames each container of 0.4.1 or earlier that has the ID of its sandbox in its name. The sandboxes continue to run.

  On Kubernetes, the API service gives its new Sandbox objects and their pods such names too. The ID of the sandbox is in `spec.labels` of the Sandbox object.
- At its start, the daemon removes a container without a record only when the container has the mark of this daemon. The mark is in the new label `boxfork.daemon`.
  It leaves a container of a different daemon, or of 0.4.1 or earlier, and writes a warning with its ID and the two marks. Before, it removed each such container, also those of a second daemon on the same engine.
  The state file keeps the mark with the identity of the data directory, so a copy of the directory gets a mark of its own. Without the state file, the next start removes none of the containers of before: remove them by hand.

  A start that drops a sandbox because its container stopped also removes that container. The trial containers of the checks of gVisor have the mark, so a start removes those that a daemon left.
  A container that the daemon leaves can hold a volume, a snapshot or a GPU. The refusal of the call then names it and the command that removes it.

  A daemon of 0.4.1 or earlier keeps the sandboxes of its state file after this build. It removes each container that it does not know.
  [Go back to 0.4.1 or earlier](docs/self-hosting.md#go-back-to-041-or-earlier) says what a downgrade loses.
  [Decision 43](docs/decisions.md#43-the-name-of-a-container-holds-no-id-of-a-sandbox-and-a-start-removes-only-the-containers-with-the-mark-of-its-daemon) gives the reasons.
- A daemon refuses to delete a volume that a different daemon on the same Docker made ([#32](https://github.com/mvplab-ai/boxfork/issues/32)).
  `DELETE /v1/volumes/{name}` and `boxfork rmvolume` answer `409 foreign`, with the mark of that daemon and the command `docker volume rm`. Before, `boxfork rmvolume` on a second daemon deleted the volume of the first one with its data.

  A new volume has the label `boxfork.daemon` with the mark of its daemon, and its name stays `boxfork-vol-<name>`.
  A volume of 0.4.1 or earlier has no mark, and each daemon deletes it as before. Two daemons still list and mount the volumes of each other: they are one trust domain.
  You do nothing at the upgrade. [Decision 46](docs/decisions.md#46-a-daemon-does-not-delete-a-volume-that-another-daemon-made-and-the-ownership-of-volumes-waits) gives the reasons.
- A daemon that sees the mark of a different daemon on a container or a volume of its Docker writes one warning at its start. It changes nothing.
- A second daemon on the same data directory does not start, and says why. Before, the two had one mark and removed the sandboxes of each other.
- A second daemon of `--isolation process` in the same container does not start, and says why: the two gave their sandboxes the same Linux users.
  Two containers that share `/run` also refuse each other. Run one daemon of this mode in each container.

- The daemon reads the files of `--tls-cert` and `--tls-key` again at the first connection after they change, and serves the new certificate with no restart.
  A renewal thus keeps the terminal sessions, the port bridges and the commands that stream. Until the key and the certificate agree, the daemon serves the certificate from before.
  The hook `systemctl restart boxfork` after a renewal is no longer necessary. An uninstall says which certificate of certbot stays, and how to remove it.
  The daemon also sees a copy in place with `cp -p`, and it warns of a key and a certificate that disagree only after 10 seconds.
- The daemon writes a warning when its certificate ends within 14 days, and an error when it ended. It writes the line again each day.
  `GET /v1/info` gives `certificate_not_after`, and `boxfork info` gives the line `certificate of the API`.
  A client that pins a certificate with `BOXFORK_PIN_CERT` refuses it outside its dates.
- `boxfork mcp` starts also when it finds no API key ([#151](https://github.com/mvplab-ai/boxfork/issues/151)). Before, it stopped with status 1, and an agent showed only that the server closed.
  Now `tools/list` works, and each tool call gives the error and the variable to set. The log has the same text.
- When no `--url` and no `BOXFORK_URL` give an address, the error of a missing key or of a daemon that does not answer names `BOXFORK_URL`.
- The answer 502 `cluster_unavailable` of the control service, for a connection to a cluster that broke during a call, names the cluster. The error of the connection, with the addresses of the computers on the way, goes to the log alone.
- The message of `port_closed` names the port, and not the error of the dial in the sandbox, which goes to the log of the daemon. A command that a move on Kubernetes cuts names its pod, and not the node: on EKS a name of a node holds its address.
- An MCP session, and a tool kit of the Python SDK or the TypeScript SDK, shows and accepts only its own sandboxes and snapshots ([#61](https://github.com/mvplab-ai/boxfork/issues/61)).
  Before, an agent saw and used each sandbox of its daemon, and it was able to kill each one. Now a call that names a different sandbox or snapshot gets the answer for one that does not exist.
  `sandbox_list` lists only the sandboxes of the session, and `gpu_list` writes `a sandbox of another session` in the place of a different identifier.
- For the old behavior, start `boxfork mcp --all-sandboxes`, or give `all_sandboxes=True` or `allSandboxes: true` to the tool kit.
  The rule of the session is not a wall: one API key still opens each sandbox through the HTTP API. See [the sandboxes of a session](docs/reference/mcp-and-tools.md#the-sandboxes-of-a-session).
- The session puts its name in the metadata of what it makes, in the key `boxfork.session`. `boxfork mcp --session <name>`, or `BOXFORK_SESSION`, gives the name.
  A session with a name takes back the sandboxes and snapshots of an earlier session with that name, its own sandbox included. Thus an agent that restarts finds its work again.
  On a daemon of this release, a session with a name does not kill its sandboxes at its end: they expire when unused. `--keep=false` kills them.
- `boxfork mcp --max-gpus <n>`, and `max_gpus` and `maxGPUs` of the tool kits, limit the GPUs that the sandboxes of one session hold ([#60](https://github.com/mvplab-ai/boxfork/issues/60)).
  The default, 0, gives no limit. A suspended sandbox keeps its GPUs in the count.
- The tools `sandbox_create`, `sandbox_snapshot` and `sandbox_fork` take `metadata`, and `GET /v1/tools` gives `takes_metadata` for them. No input schema shows it to a model.
- `boxfork mcp` and the tool kits also work with a daemon of 0.4.1, which does not keep the name. The rule and the limit of GPUs still apply there.
  A session with a name then cannot find its sandboxes after a restart. It says so one time in its log, and it kills its sandboxes at its end unless `--keep` is given.
  `boxfork mcp` of 0.4.1 works with this daemon as before, with no rule of a session.
- On a Mac, `install.sh` of a release gives the command of `install-client.sh` of the same release. As before, it installs nothing on a Mac.
- A fork keeps the model and minimum memory of the original GPU request. A count
  without a model or memory requirement for `gpu` asks for any free GPU.
- A failed GPU check answers with 502 `gpu_check_failed`. No sandbox remains after
  a create or fork. A failed reset keeps the sandbox as it was; a failed wake
  leaves it suspended with its files. `run_steps` gives the error to its caller
  instead of treating the sandbox as ended (pull request [#165](https://github.com/mvplab-ai/boxfork/pull/165)).
- A snapshot or a fork of a suspended sandbox does not wake it. The snapshot gets the files that the daemon saved at the suspension, and the sandbox stays suspended.
  Thus it needs no container and no GPU. It works also for a sandbox that cannot wake, for example a trusted sandbox on a daemon without `--allow-trusted`.
  On Kubernetes, the daemon wakes the sandbox first, as before.
- Under Bun, or Node with `NODE_USE_ENV_PROXY=1`, the TypeScript SDK still sends nothing to a local daemon when a proxy is set.
  Its error now gives the line to start the program with, with the host of the daemon in it, for example `NO_PROXY=127.0.0.1` ([#64](https://github.com/mvplab-ai/boxfork/issues/64)).
- A daemon or an API service that is killed, with `SIGKILL` for example, now resets each port bridge, also on a direct connection.
  It sets a linger of 0 on the connection of each bridge right after the upgrade. It puts an ordinary close back only before the ordinary end.
  Before, the system closed the connections of a killed daemon in the ordinary way. A client over HTTP then read a part of an answer as a whole answer.
  A crash of a machine still sends nothing.
- Over HTTPS, `boxfork-control` speaks HTTP/1.1 only, and not HTTP/2. A port bridge and a terminal session are upgrades of HTTP/1.1.
  A client that offers HTTP/2, as `curl` does over TLS, lost the headers of its upgrade on the way.
- The text of `BridgeCut` in the two SDKs, of `client.ErrBridgeCut` in Go and of the CLI names a control service.
  It now says "the daemon or a control service on the way stopped", where it said "the daemon stopped".

### Fixed

- A daemon that is killed while it opens a terminal session or a port bridge leaves no program of it in the sandbox.
  The engine starts the program once it answers the start, also when the daemon is gone before it reads that answer.
  The daemon now puts the mark of the session in its state file before it asks the engine.
  So its next start sends the hangup to that program too.
  Before, such a program ran until the timeout of the sandbox.
- A control service gives a free connection of a cluster to the ordinary call that waits first, before any port bridge or terminal session.
  The sessions then get theirs in the order they came. Before, each waiter raced for each connection that arrived.
- The TypeScript SDK waits for a command as long as the daemon runs it ([#171](https://github.com/mvplab-ai/boxfork/issues/171)).
  The `fetch` of Node and of Bun stopped a request that got no byte for 300 seconds. So a command that printed nothing for 5 minutes failed, and the daemon stopped it.
  This was so with a stream and without one, in the tool kit and in `runSteps`.

  Under Node, the SDK now sends each request with the two timeouts of `fetch` off. Under Bun, it gives `timeout: false`.
  If a later Node hides the dispatcher of its `fetch` from the SDK, `run` without a callback asks for a stream with the empty line. The result is the same.
  The SDK of this release has no such limit also with a daemon of 0.4.1. [Decision 44](docs/decisions.md#44-no-client-stops-the-wait-for-a-command-and-the-stream-of-a-silent-command-gets-an-empty-line-each-15-seconds) gives the reasons.
- `boxfork mcp` gives the 502, 503 or 504 of a proxy without the words `The boxfork daemon refused the call`.
- The examples of the documentation run as printed on a daemon with its defaults, and close what they make.
  The examples of the TypeScript SDK use `finally` in place of `await using`, which Node 20 and Node 22 cannot parse.
  Each example names an image that has the programs that it runs, and a folder that exists or that it makes.
  The proof script [scripts/proof/docs_examples.py](scripts/proof/docs_examples.py) runs each marked example against a real daemon, with Python, Node 20, the newest Node and Bun.
- The first command of the skill for agents runs on the default image `ubuntu:24.04`. The skill says what that image has and does not have.
- The steps to install the Python SDK use a virtual environment. On Ubuntu 24.04, `pip install` outside one stops with `externally-managed-environment`.
- The package of the TypeScript SDK carries the file `LICENSE`, as the two Python packages do.
- `boxfork run --out` and `boxfork cp` of a directory follow no link of the sandbox.
  Before, a program in the sandbox changed a file to a link after the listing.
  The copy then got the file that the link named.
  The routes `GET /v1/sandboxes/{id}/files` and `GET /v1/sandboxes/{id}/files/list` take the new parameter `within` for that rule.
  A sandbox that an earlier build made keeps its helper, which follows such a link.
- `boxfork run --out` and `boxfork cp` of a directory leave a file or a directory whose name holds a control character in the sandbox.
  Before, `ls` printed such a name on your terminal as it was, and the name set the title and the colors of the terminal.
- `boxfork run --out` and `boxfork cp` of a directory leave a name that is not UTF-8 in the sandbox, and go on.
  Before, such a name stopped the copy, and the printed command that gets the work stopped the same way.
- `boxfork cp` copies a volume of a sandbox of the process isolation mode from the path of its mount.
- In the process isolation mode, the daemon stops a sandbox for a copy of its folder in one step that a fork cannot race.
  Before, a program that started a new process at each step ran on through the copy. A sandbox that does not stop within 1 second is not copied.
  The copy keeps the time of each file, directory and link.
- In the process isolation mode, a snapshot, a fork, a reset and a wake copy the folder of a sandbox without a link.
  Before, a process that ran past the stop changed a directory to a link in the middle of the copy.
  The copy then followed the link as root.
- In the process isolation mode, the launcher refuses a spec with a field that it does not know, and starts nothing.
  A session and a command start in no folder of the engine that is not the folder of the sandbox or one of its volumes.
  It tries the next program on the `PATH` where Landlock refuses one.
- The async Python client read an end of a bridge with a reset right after it as an ordinary end. That end is a FIN, or over HTTPS an end without the goodbye of TLS.
  It now asks for the state of the connection at the end, as the sync client does, in `recv` and in `forward`.
- A signal sometimes made `boxfork shell` print `boxfork: context canceled`, when it came before the answer of the daemon.
  `boxfork exec` and `boxfork run` printed the same after a signal.
  Now each client command prints `boxfork <command> was asked to stop`, and what happens to its work where it knows it, with status 1.
  A signal while the session of `boxfork run` opens keeps the sandbox, as a signal during the session does, because the program can already run.
- A client that sent on a port bridge while the bridge was cut read a clean end of a short stream at times.
  The system gives a reset to the first call after it. A send can take it, and the read after it then gets an ordinary end.
  At the end of the stream, the Go client, the CLI and the sync Python client now ask for the state of the connection.
  A connection that the other side reset is a cut (`BridgeCut`), on Linux and macOS. The forward of the Python SDK then resets its local client.

  In the sync Python client a failure of TLS on an open bridge is a cut. So is a read with a broken pipe.
  Through a control service, 8 kills of a sandbox in 8, with bytes in each direction, were a cut after this. Before it, 1 in 8 was.
- The async Python client read a cut as a broken pipe on macOS, where a send after a reset fails with one.
  `recv` raised `BrokenPipeError`, and the forward ended its local client in the ordinary way.
  Now a broken pipe is a cut there too: `BridgeCut`, and a reset of the local client.
  A `close()` after the `BridgeCut` of `recv` over HTTPS raises nothing more.
- Under Bun, a send of the TypeScript SDK that took the reset of a cut made `recv` read a short answer as a whole one.
  On Linux, Bun gives such a send as a write of no byte and a drain again and again. The read then ends in the ordinary way.
  Over HTTPS Bun closes the socket with no error.
  Now the wire of Bun reads these as a cut, and the send loop no longer spins. Node needed no change.

  We ran 10 rounds on Linux for each case, directly and through a control service.
  Before, 8 and 7 rounds over HTTP were an ordinary end, and 2 and 7 over HTTPS. After, none were.
- The helper in a sandbox sometimes read a reset of a program as the end of its stream, in each release since 0.3.0.
  A program that closes its connection with input unread resets it, and the system drops what the program did not send yet.
  The helper's write of the client's bytes can take that reset. Its read of the port then gets an ordinary end.
  The helper then ended with 0, and the client read a short answer as a whole one.
  Now a write that failed with `ECONNRESET` makes that end a cut ([internal/guest/bridge.go](internal/guest/bridge.go)).

  We ran a program that sends 8 MiB and closes with the input of its client unread, while the client sends: 50 rounds for each case, directly and through a control service.
  Before, these ends were ordinary and short of bytes:

  | Where | Directly | Through a control service |
  |---|---|---|
  | A daemon, gVisor | 42 of 50 | 41 of 50 |
  | A daemon, runc | 50 of 50 | 50 of 50 |
  | A daemon, the process mode | 49 of 50 | 50 of 50 |
  | Kubernetes, gVisor | 41 of 50 | 46 of 50 |
  | Kubernetes, runc | 50 of 50 | 50 of 50 |

  After, each of the 500 rounds was a cut.
- On Kubernetes, the helper of a session and its program stayed in the pod after some ends of the session.
  Two of them are a kill of the API service, and a client that was killed while output waited.
  They held tasks of the sandbox for as long as it ran. Now the helper ends the processes of its session and then itself within 5 seconds after its exec ends.
  It does the same when the API service sends it no beat for 60 seconds. The hangup of a session now reaches the helper too.
- A daemon or an API service that was killed left the programs of its open sessions running. The next start now sends their hangups.
  A session that ended on its own is not in that list, so the jobs that it left in the background stay.
- A terminal session that ends without the exit status of its program says why.
  The reason can be a kill or a reset of the sandbox, or a stop of the daemon. On Kubernetes it can be a pause of 45 seconds of the client.
  The daemon sends the reason in a new last frame, and `boxfork shell` prints it. The text of `BridgeCut` and of the CLI for a cut bridge names the pause of 45 seconds too.
- On Kubernetes, a proxy in front of the API server can refuse the WebSocket of a session. That gave an error of its own, and not 501 `unsupported`.
  A command did not fall back to SPDY where the WebSocket was refused. The engine read the errors of client-go with a type of another package.
- On Kubernetes, each sandbox left a goroutine of client-go in the API service, with a connection to the API server.
  Its connection for commands closes after a minute without a command, and the end of its input then timed out.
  The goroutine logged `Websocket Ping failed` each 5 seconds until the API service stopped. Now such an exec is cut without the end of its input.
- Under Bun, the TypeScript SDK sent a command, a write or another request that changes something two times or more, with no error.
  This occurred when the daemon closed the kept connection of the request before the answer ([#168](https://github.com/mvplab-ai/boxfork/issues/168)).
  Now the SDK sends each such request one time, under Bun and under Node. A `GET` keeps the kept connection.
  If the connection closes before the answer, `DaemonUnreachable` says that the daemon can have done the request.
- On Linux, `close()` of a port bridge lost bytes that `sendAll` or `sendall` had taken, with no error ([#176](https://github.com/mvplab-ai/boxfork/issues/176)).
  This was so in the TypeScript SDK and in both clients of the Python SDK.
  A close with an answer of the port unread is a reset on Linux. The reset dropped the bytes that the system did not send yet.
  A kill of the sandbox right after `close()` cut the bytes that were still on their way. The program in the sandbox read an ordinary end of a short input.

  Now `close()` ends the input, reads and drops the answer, and waits a maximum of 2 seconds for the program to close its side.
  It throws `BridgeCut` for a cut, and the new `CloseNotConfirmed` for a program that does not close its side in that time.
  The async Python client over HTTPS also raises `CloseNotConfirmed` when the program sends while `close()` waits.
  Under Bun over HTTPS, `close()` cannot know that the bytes arrived, so it throws `CloseNotConfirmed` unless the program closed its side first.
  At the end of a Python `with` block that raised, the error of the block goes out, and no error of the close hides it.
- The installer stopped when `apt-get update` failed for a package source that boxfork does not use ([#180](https://github.com/mvplab-ai/boxfork/issues/180)).
  It tried again for 2 minutes before it stopped. On a runner of GitHub, the server of Microsoft answered 403, and the job of the provider of OpenEnv failed on `main`.

  Now the installer updates the package lists of only the sources that it needs, and continues. A warning gives each source that failed, with its file.
  The sources that it needs are those of the distribution, of Docker, of gVisor and of NVIDIA. If one of them fails, the installer stops, and the message names the source.
  The installer now waits only while a different program holds the package lists. The script of Docker also reads only the needed sources in that case.

### Security

- In the process isolation mode, a kill, a removal, a reset or a timeout of a sandbox now ends each of its processes ([decision 47](docs/decisions.md#47-a-sandbox-of-the-process-isolation-mode-ends-with-one-kill-as-its-own-user-and-a-removal-that-leaves-a-process-fails)).
  Releases 0.4.0 and 0.4.1 have this defect. A program that started a new process at each step and let the old one end ran on after its sandbox was removed.
  It kept the network of that sandbox. The daemon now ends the processes with one `kill(-1, SIGKILL)` as the user of the sandbox.
  If a process still runs after 30 seconds, the removal fails, and the user and the folder go to no other sandbox.

  A pause now stops such a program too.
- In the process isolation mode, a removal now also removes the System V IPC objects of the sandbox.
  These are its shared memory, its semaphores and its message queues.
  Releases 0.4.0 and 0.4.1 left them, and the next sandbox with the same user owned them. A user now goes to a later sandbox only when no such object of it is left.
- In the process isolation mode, a daemon that starts and finds a sandbox whose first process is gone now ends its other processes.
- The chart holds the right of the API service on `pods/exec` to the pods of its sandboxes, with a ValidatingAdmissionPolicy ([#99](https://github.com/mvplab-ai/boxfork/issues/99)).
  Before, a person who controlled the API service was able to run a program in the pod of the operator.
  That program had the rights of the operator.

  The value `execPolicy.enabled` is on by default, and it needs Kubernetes 1.30. On an older cluster the chart refuses to install until you set it to `false`.
  The policy reads the new custom resource `SandboxPodSet`. Before `helm upgrade`, run `kubectl apply --server-side -f operator/chart/crds/`.
  The list holds a maximum of 20,000 pods. A sandbox whose pod the full list leaves out gets 429 with the code `limit_reached` for each exec.
- The helper reads the mark of a hangup from its input, so the audit log of the API server of Kubernetes does not keep it.
- The API service takes no frame of the helper of a session larger than 32 KiB.
  Before, a program in a sandbox wrote the header of a large frame to the output of its helper. The API service then kept that much memory for the session.
  A larger header now cuts the session at once, and so does a frame that stays unfinished for 45 seconds.
- A sandbox keeps its isolation ([#169](https://github.com/mvplab-ai/boxfork/issues/169)). Before, a daemon that started again with `--isolation container` reset or woke a sandbox under gVisor in a plain container.
  That sandbox still reported `gvisor`. Now the daemon gives a sandbox no container of another isolation, in the two directions.
  A reset or a wake of such a sandbox gets 409 `sandbox_stuck`, and the sandbox stays as it was.
- The files of a snapshot start a sandbox only through the field `snapshot`. The field `image` gets 400 for them, by a name, an ID, a part of an ID, a digest or a tag.
  Before, a request named the image of a snapshot by its ID. The sandbox then did not count as a user of the snapshot.
- A body that gives one field more than one time gets 400 `invalid_request`, also in different cases of letters, for example `isolation` and `Isolation`.
  Before, the daemon took the last value, and the control service sent the daemon a body with the fields in a different sequence.
  Thus `{"isolation": "trusted", "Isolation": "gvisor"}` gave a sandbox under gVisor from a daemon, and a trusted sandbox through the control service.
  Now the daemon and the control service refuse such a body with the same answer.

## 0.4.1 - 11 December 2026

### Fixed

- In the process isolation mode, a sandbox with a GPU now uses its GPU ([#156](https://github.com/mvplab-ai/boxfork/issues/156)).
  In 0.4.0 Landlock refused to open `/dev/nvidiactl` and the file of the GPU to write, so `nvidia-smi` said `Failed to initialize NVML: Unknown Error`.
  A sandbox now opens the control files of the driver and the file of each of its GPUs, and no file of a different GPU.
  A sandbox without a GPU opens none of them, also to read. A GPU whose file is not in the container is refused with `gpu_unavailable`.

  The daemon sets `CUDA_VISIBLE_DEVICES` and `NVIDIA_VISIBLE_DEVICES` of each sandbox to its own GPUs, and refuses `--gpu-driver cdi` with the mode.
  [The GPUs of a sandbox](docs/security.md#the-gpus-of-a-sandbox) gives what the rules do not hold.

  This build ran in a Pod of Runpod with two NVIDIA A40. Each GPU sandbox used its own GPU and was refused the other.
- In the process isolation mode, no sandbox gets the user or the group of an account of the machine ([#156](https://github.com/mvplab-ai/boxfork/issues/156)).
  In 0.4.0, in a container of 65,536 users, the first sandbox got user 1000.
  That was the account `ubuntu` of the image, so the sandbox owned the files of that account.
  In such a container the users of sandboxes now come from 40000 to 59999.
  In each container, the daemon gives no number that `/etc/passwd` or `/etc/group` gives to an account.

  The proof script puts accounts there to measure it, and stops at its start where a sandbox cannot run its probe.
  In the Pod with two NVIDIA A40, the sandboxes of this build ran as users from 40000 up.
- A command whose input the helper takes during a pause, a resume or a snapshot no longer fails with "the sandbox's helper stopped taking what it was sent".
  This occurred when the daemon wrote its state file for longer than 10 seconds at that moment, for example on a slow disk.
  The daemon waited for that write to know whether the sandbox was frozen, and then ended the connection although the helper had taken the input.

## 0.4.0 - 11 December 2026

### Added

- `boxfork timeout <sandbox> <duration>` changes how long a sandbox lives from now. The command refuses a negative duration ([#50](https://github.com/mvplab-ai/boxfork/issues/50), pull request [#129](https://github.com/mvplab-ai/boxfork/pull/129)).
- A guide to host boxfork yourself: [docs/self-hosting.md](docs/self-hosting.md), and a section of the README (pull request [#148](https://github.com/mvplab-ai/boxfork/pull/148)).
- For an agent: the site serves `llms.txt` and `/skill.md`. The source of the skill is [skills/boxfork/SKILL.md](skills/boxfork/SKILL.md).
- [AGENTS.md](AGENTS.md) gives the bar and the commands to a coding agent that changes this repository.
- The error tables of the HTTP API and of the tools say which errors are safe to send again, and what to do.
- [SECURITY.md](SECURITY.md) takes reports by email too, and gives an answer within 7 days. [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) gives the rules of behavior.
- `--isolation process`, a third isolation mode for a container that you rent, where Docker and gVisor do not run ([#79](https://github.com/mvplab-ai/boxfork/issues/79), pull request [#153](https://github.com/mvplab-ai/boxfork/pull/153)).
  A sandbox is a folder and a Linux user of its own.
  That user, Landlock, a seccomp filter, no new privileges and a limit of processes keep two sandboxes apart.
  It is for your own code only, and `--isolation auto` never selects it. [docs/security.md](docs/security.md#the-process-isolation-mode) gives what it does not protect.
- `--pids-limit` of `boxfork serve`, and `--pass-env`, which gives a variable of the environment of the daemon to each sandbox of the process mode.
- Each sandbox reports `workdir`, the directory where a command starts when it names none. In the process mode it is the folder of the sandbox.
- `GET /v1/info` and `boxfork info` report `kernel` in the process mode.
  It gives the release, the Landlock ABI, whether the kernel holds a sandbox to its ports, and the window of ports.
- The provider of OpenEnv runs an environment in a sandbox of the process mode.

### Changed

- `boxfork ls` has a column `WORKDIR` at the end, in each mode.
- The sandbox helper is version 6. The daemon puts its own helper on the machine when it starts in the process mode.
- The provider of OpenEnv asks a sandbox that is a container for nothing before it starts the server, and uses port 8000 and `/tmp` there.

### Fixed

- The documentation said that nothing ran on a GPU, on x86_64 or on a cloud account, and that no release existed. It now says what ran.
- The trial container of the gVisor check at the start of the daemon gets `NVIDIA_VISIBLE_DEVICES=void`. Thus it does not see the GPUs of the machine ([#52](https://github.com/mvplab-ai/boxfork/issues/52), pull request [#128](https://github.com/mvplab-ai/boxfork/pull/128)).

## 0.3.1 - 10 December 2026

### Added

- `run_steps` in the Python SDK, for the sync client and the async client. It runs a long task in steps and makes a snapshot after each step.
  When a sandbox ends, it continues in a new sandbox from the last snapshot ([#135](https://github.com/mvplab-ai/boxfork/issues/135), pull request [#145](https://github.com/mvplab-ai/boxfork/pull/145)).
- The package `boxfork-openenv` on PyPI: a provider of OpenEnv, so that each environment of a training run is a sandbox. It has an example for TRL (pull requests [#141](https://github.com/mvplab-ai/boxfork/pull/141) and [#144](https://github.com/mvplab-ai/boxfork/pull/144)).
- The guide tells you what ends a sandbox and how to continue a long task (pull request [#138](https://github.com/mvplab-ai/boxfork/pull/138)).
  The README has a security model (pull request [#139](https://github.com/mvplab-ai/boxfork/pull/139)).

### Changed

- A release publishes two Python packages to PyPI: `boxfork` and `boxfork-openenv`.

## 0.3.0 - 9 December 2026

### Added

- A port bridge: a client reaches a TCP port in a sandbox through the API, and the sandbox publishes no port.
  It is `boxfork port-forward`, `forward()` and `open_port()` in the Python SDK, and the route `POST /v1/sandboxes/{id}/ports/{port}` (pull request [#104](https://github.com/mvplab-ai/boxfork/pull/104)).

### Changed

- The control service refuses a connection to a port of a sandbox.
- The daemon answers `helper_too_old` only for a helper that does not know the command.

## 0.2.0 - 9 December 2026

### Added

- `boxfork run` puts a coding agent in a fresh sandbox, with a copy of a directory. The recipes are `claude` and `codex` (pull request [#94](https://github.com/mvplab-ai/boxfork/pull/94)).
- `boxfork shell` opens a terminal in a sandbox, through the route `POST /v1/sandboxes/{id}/shell`. A session without a terminal takes input from a pipe (pull request [#92](https://github.com/mvplab-ai/boxfork/pull/92)).
- `boxfork cp` copies a directory into a sandbox or out of it.
- `boxfork info` and `GET /v1/info` give the name servers that a new sandbox gets, and where they come from (pull request [#95](https://github.com/mvplab-ai/boxfork/pull/95)).

### Fixed

- A sandbox under gVisor on a machine with systemd-resolved, such as a default Ubuntu machine, resolves names. The daemon gives it the name servers of the machine (pull request [#95](https://github.com/mvplab-ai/boxfork/pull/95)).

### Security

- `boxfork run` and `boxfork cp` do not trust what comes out of a sandbox. The copy out has bounds, follows no link that arrives after the walk, and leaves each git repository of the sandbox behind (pull request [#94](https://github.com/mvplab-ai/boxfork/pull/94)).
- A message about a refused `--env` gives the name of the variable and not its value.

## 0.1.1 - 7 December 2026

### Added

- The Python SDK is on PyPI: `pip install boxfork` (pull requests [#85](https://github.com/mvplab-ai/boxfork/pull/85) and [#88](https://github.com/mvplab-ai/boxfork/pull/88)).

### Changed

- The Helm chart uses the images of the release from GHCR by default (pull request [#84](https://github.com/mvplab-ai/boxfork/pull/84)).

## 0.1.0 - 6 December 2026

The first release.

### Added

- One daemon on one Linux machine. It runs sandboxes under gVisor, with commands, files, timeouts, pause and resume.
- Snapshot and fork, and a reset to a snapshot under the same ID.
- Pools of started sandboxes, and the kept connection for commands.
- Volumes, and a read-only model cache for all sandboxes.
- GPU sandboxes with a check at creation, and an idle suspend with a wake.
- The CLI, and the Python SDK with a sync client and an async client.
- The TypeScript SDK.
- The MCP server with ten tools, and the tool kit for a model that calls tools.
- The installer, the first-boot script for a cloud machine, and the daemon as a container image.
- Kubernetes: a Helm chart, an operator, and the resources `Sandbox` and `SandboxSnapshot`.
  A node agent saves snapshots, and the operator moves the sandboxes of a node that drains.
- `boxfork-control`: many daemons and Kubernetes clusters behind one address, with a placement by labels.
- Releases on GitHub Releases and GHCR, with attestations that Sigstore signs. The archives and the images are for x86_64 and arm64.

### Security

- A firewall rule keeps sandboxes from the metadata service of a cloud.
