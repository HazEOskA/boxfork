# Roadmap

boxfork runs sandboxes for AI agents on Linux: one machine with one binary, or many machines with Kubernetes or `boxfork-control`.
This page says what is built, what is not proven, and what comes next.

Each open item on this page is an issue on GitHub. The number after an item is the number of its issue.
The issue gives the goal, the reason, the place in the code and the condition for "done".
The project board "boxfork roadmap" shows the same items with their status.

If you want to work on an item, write a comment on its issue first. See [CONTRIBUTING.md](CONTRIBUTING.md).

## The stages

| Stage | Goal | State |
|---|---|---|
| Version 1 | A GPU sandbox that works on one machine | Built. The GPU path ran on one NVIDIA L4 on Google Cloud (x86_64) on 6 December 2026. Other proofs in the next table are open. |
| Proof of version 1 | Run version 1 on real hardware and real cloud accounts, and measure it | Open |
| Version 2 | Faster and complete | Started. The speed work is built. |
| Version 3 | Clusters: Kubernetes, and more than one cluster or cloud | Built. All 5 steps are done and pass their live proofs. Step 3 ran on real machines with k3s. Not proven: GPU nodes on Kubernetes, a managed cloud cluster. |
| Later | A microVM backend, a hosted service, CI/CD | Not started |

## Version 1: a GPU sandbox that works on one machine

All six steps are written. Each step has tests, and each step ran on a real engine.

| Step | Content | State |
|---|---|---|
| 1 | Daemon, CPU and GPU sandboxes, commands, files, timeouts, pause and resume | Built |
| 2 | Snapshot and fork (files only) | Built |
| 3 | Python SDK, CLI, MCP server (local), tool kit for all models | Built |
| 4 | GPU check at creation, GPU health, idle suspend and wake | Built |
| 5 | Volumes and a shared read-only model cache | Built |
| 6 | Installer, first-boot script, container image, guides for AWS and Google Cloud | Built |

Proven on a real machine: Docker with gVisor on Ubuntu 24.04 (arm64, a nested virtual machine), Podman on macOS, and an NVIDIA L4 on Google Cloud (x86_64, 6 December 2026).

## Proof of version 1

Two items in this list are done. The open items need hardware or accounts that the project does not have. Nothing in this list needs new features.
If you have the hardware or the account, you can do the item with the procedure in its issue.

| Item | What it needs |
|---|---|
| Prove the GPU path on a machine with an NVIDIA GPU ([#1](https://github.com/mvplab-ai/boxfork/issues/1)) | Done on 6 December 2026: an NVIDIA L4 on Google Cloud. [gcp.md](docs/gcp.md#what-ran-on-a-real-project) gives the record. |
| Prove the daemon and the installer on x86_64 ([#2](https://github.com/mvplab-ai/boxfork/issues/2)) | Done on 6 December 2026: the installer and the daemon ran on the same Google Cloud VM as the GPU proof (Ubuntu 24.04.5, x86_64). [gcp.md](docs/gcp.md#what-ran-on-a-real-project) and [install.md](docs/install.md#what-we-tested) give the record. The upgrade, HTTPS, the first-boot script and the container image on that page ran on arm64 only. |
| Run the AWS guide on a real AWS account ([#3](https://github.com/mvplab-ai/boxfork/issues/3)) | An AWS account |
| Run the Google Cloud guide on a real project ([#4](https://github.com/mvplab-ai/boxfork/issues/4)) | A Google Cloud project |
| Prove the block of the metadata service on Docker with nftables ([#5](https://github.com/mvplab-ai/boxfork/issues/5)) | A Linux machine, Docker set to nftables |
| Prove the installer on a system without `apt` ([#6](https://github.com/mvplab-ai/boxfork/issues/6)) | Fedora or RHEL |
| Run the tool kit with a live model ([#7](https://github.com/mvplab-ai/boxfork/issues/7)) | An API key for a model |
| Measure the pool and the kept connection on real hardware ([#8](https://github.com/mvplab-ai/boxfork/issues/8)) | A Linux server that is not a nested virtual machine |
| Measure how many sandboxes one machine holds ([#58](https://github.com/mvplab-ai/boxfork/issues/58)) | A Linux server that is not a nested virtual machine |
| Prove the process isolation mode in a real container that a cloud rents, on a GPU, on an older kernel and in a pod of Kubernetes without privileges ([#156](https://github.com/mvplab-ai/boxfork/issues/156)) | Part done on 11 December 2026: release 0.4.0 ran in a GPU container of Runpod, on kernel 6.8 with Landlock ABI 4, and its proof passed 232 of 233 checks. The run found two defects, and release 0.4.1 corrects them: a sandbox now opens the device files of its own GPUs ([security.md](docs/security.md#the-gpus-of-a-sandbox)), and no sandbox gets the user of an account of the image ([security.md](docs/security.md#the-users-of-sandboxes)). The build of 0.4.1 then ran its proof in a Pod with two NVIDIA A40: 251 checks passed, each GPU sandbox used its own GPU and was refused the other, and the sandboxes ran as users from 40000 up. Open: the provider of OpenEnv there, a kernel with a Landlock ABI below 4, a pod of Kubernetes without privileges, MIG, and arm64 with a GPU. |

The GPU path ran on one machine with one NVIDIA L4, and the process isolation mode ran on two NVIDIA A40. With a container, machines with more than one GPU, other GPU models and other drivers are not proven.

## Version 2: faster and complete

The order comes from measurements. See [docs/performance.md](docs/performance.md).

### 1. Speed

| Item | State |
|---|---|
| Pool: the daemon keeps sandboxes started and hands them out at once | Built. A create took a median of 1.5 ms from a pool and 139 ms without a pool, on the test machine. |
| Kept connection: one open connection for the commands of a sandbox | Built. A command after the first took a median of 4 ms, and 13 ms without the kept connection, on the test machine. |
| Send file operations through the kept connection ([#9](https://github.com/mvplab-ai/boxfork/issues/9)) | Open |
| Open the kept connection of a waiting sandbox before the hand-out ([#10](https://github.com/mvplab-ai/boxfork/issues/10)) | Open |
| Measure a fork again and decrease its time ([#11](https://github.com/mvplab-ai/boxfork/issues/11)) | Open |
| Decrease the engine calls of a create ([#12](https://github.com/mvplab-ai/boxfork/issues/12)) | Open |
| Do not hold the lock of the manager while the state file goes to disk ([#44](https://github.com/mvplab-ai/boxfork/issues/44)) | Open. Measure first. |
| Measure and tune the settings of gVisor ([#56](https://github.com/mvplab-ai/boxfork/issues/56)) | Open. Measure first. |
| Pull the default image before the first create ([#57](https://github.com/mvplab-ai/boxfork/issues/57)) | Open |
| A pool for sandboxes with environment variables, volumes or a GPU ([#108](https://github.com/mvplab-ai/boxfork/issues/108)) | Open. Needs a design. These creates do not come from a pool now. Asked for by users. |
| A check in CI that fails when the start of a sandbox gets slower ([#109](https://github.com/mvplab-ai/boxfork/issues/109)) | Open. Measure first. Asked for by users. |

### 2. Kit for reinforcement learning (Python)

Many environments run at the same time, and each episode starts from the same state.
The kit gives boxfork as a provider of [OpenEnv](https://github.com/huggingface/OpenEnv), the shared contract of environments that TRL, SkyRL and other trainers use.

| Item | State |
|---|---|
| Reset a sandbox to a snapshot ([#13](https://github.com/mvplab-ai/boxfork/issues/13)) | Built on a daemon. Not built on Kubernetes: the API service refuses it. Not proven with a GPU. See [internals/reset.md](docs/internals/reset.md). |
| Async Python SDK ([#14](https://github.com/mvplab-ai/boxfork/issues/14)) | Built. `AsyncSandbox` has each call of `Sandbox`. 100 sandboxes from one thread took 7 to 12 s on a laptop, the same as 100 threads; the start of the containers is the limit. The tool kit stays sync only. See decision 22 in [decisions.md](docs/decisions.md). |
| A port bridge: a client reaches a port in a sandbox through the daemon, and never over the network | Built on a daemon: `boxfork port-forward`, and `forward` and `open_port` in the Python SDK. See decision 26 in [decisions.md](docs/decisions.md). It is in release 0.3.0. On Kubernetes from decision 36, and through `boxfork-control` from decision 37 ([#99](https://github.com/mvplab-ai/boxfork/issues/99)). |
| A provider of OpenEnv for boxfork ([#98](https://github.com/mvplab-ai/boxfork/issues/98)) | Built: the package `boxfork-openenv` in [integrations/openenv](integrations/openenv). The client of OpenEnv ran the echo environment in a sandbox under gVisor, and CI runs that proof. It is on PyPI from release 0.3.1: `pip install boxfork-openenv`. It also ran on a kind cluster and through `boxfork-control`, on one computer ([#99](https://github.com/mvplab-ai/boxfork/issues/99)). |
| The port bridge and terminal sessions on Kubernetes and through `boxfork-control` ([#99](https://github.com/mvplab-ai/boxfork/issues/99)) | Built on Kubernetes 1.30 and later: one exec of the API server over a WebSocket for each session, and an admission policy that holds the API service to the pods of its sandboxes. See decision 36 in [docs/decisions.md](docs/decisions.md). Built through `boxfork-control` too: the control service carries each session on one connection that the cluster opened, and passes on each end as it came. A cluster must run a release after 0.4.1. See decision 37 and [docs/clusters.md](docs/clusters.md#port-bridges-and-terminal-sessions). Through a control service it ran by hand to a daemon on Docker with gVisor, on one computer. An independent review found 6 defects: 5 are fixed, each with a test, and 1 is a limit of TCP that the references give. |
| Measure a few hundred environments of OpenEnv on one cluster ([#100](https://github.com/mvplab-ai/boxfork/issues/100)) | Open. The provider is built. It needs machines. |
| Environment wrapper with `reset()` and `step()`, for a user who does not use OpenEnv ([#15](https://github.com/mvplab-ai/boxfork/issues/15)) | Built in the Python SDK: `Env`, `VecEnv`, `AsyncEnv` and `AsyncVecEnv`, on the SDK and not on the provider of OpenEnv. See decision 39 in [decisions.md](docs/decisions.md). On Docker with gVisor, [env_eval.py](sdk/python/examples/env_eval.py) ran 32 environments at the same time: a reset of 32 took 3.2 to 3.4 s, and the steps ran at about 42 a second, which the 9 CPUs of the machine limit. No sandbox stayed. The checker of Gymnasium passed on the adapter in the examples. Not proven: a GPU, Kubernetes, a control service, more than 32 environments. Not in the TypeScript SDK. |
| A "trusted" isolation level for your own code, which the administrator must permit ([#16](https://github.com/mvplab-ai/boxfork/issues/16)) | Built on a daemon: `--allow-trusted`, and the field `isolation` of a create, a fork and a pool. Off by default. Not on Kubernetes. A proof script ran 122 checks on Docker with gVisor. Not proven with Podman or a GPU. See [decision 34](docs/decisions.md#34-a-trusted-level-of-one-sandbox-a-plain-container-without-gvisor-which-the-administrator-must-permit), [decision 35](docs/decisions.md#35-a-sandbox-keeps-its-isolation-the-daemon-gives-it-no-container-of-another-isolation) and [security.md](docs/security.md#the-trusted-level-of-one-sandbox). |
| Shared-GPU mode for trusted sandboxes ([#17](https://github.com/mvplab-ai/boxfork/issues/17)) | Open |
| Prove a simulator that uses the GPU, under gVisor and under the trusted level ([#59](https://github.com/mvplab-ai/boxfork/issues/59)) | Open. Needs a GPU machine and a choice of simulator. |

### 3. Product layers

| Item | State |
|---|---|
| Code interpreter: run Python step by step and keep the state ([#18](https://github.com/mvplab-ai/boxfork/issues/18)) | Open |
| Named templates ([#19](https://github.com/mvplab-ai/boxfork/issues/19)) | Open |
| Preview URLs for a port in a sandbox ([#20](https://github.com/mvplab-ai/boxfork/issues/20)) | Open |
| Dashboard in the binary ([#21](https://github.com/mvplab-ai/boxfork/issues/21)) | Open |
| Snapshots that agents make through MCP are never deleted ([#49](https://github.com/mvplab-ai/boxfork/issues/49)) | Open. Needs a design. |
| Limit the GPUs that one MCP session can take ([#60](https://github.com/mvplab-ai/boxfork/issues/60)) | Done in release 0.5.0. `boxfork mcp --max-gpus` and `max_gpus` and `maxGPUs` of the tool kits, 0 by default. A suspended sandbox keeps its share ([decision 33](docs/decisions.md#33-a-limit-of-gpus-for-one-session-in-which-a-suspended-sandbox-keeps-its-share)). Not proven on a real GPU. |
| Decide if an MCP session can see and use the sandboxes of other sessions ([#61](https://github.com/mvplab-ai/boxfork/issues/61)) | Done in release 0.5.0. A session shows and accepts only its own sandboxes and snapshots, marked with its name in their metadata. `--session` finds them again after a restart, and `--all-sandboxes` turns the rule off ([decision 32](docs/decisions.md#32-an-mcp-session-keeps-to-its-own-sandboxes-with-its-name-in-their-metadata)). It also works with a daemon of 0.4.1, without the mark. It is not a wall: the API key opens each sandbox. |
| An allowlist for what a sandbox can reach on the network ([#106](https://github.com/mvplab-ai/boxfork/issues/106)) | Open. Needs a design. Asked for by users. |
| An audit log: a record of what was done to each sandbox ([#107](https://github.com/mvplab-ai/boxfork/issues/107)) | Open. Needs a design. Asked for by users. |

### 4. Reach

| Item | State |
|---|---|
| Remote MCP endpoint ([#22](https://github.com/mvplab-ai/boxfork/issues/22)) | Open |
| Persistent desktop template ([#23](https://github.com/mvplab-ai/boxfork/issues/23)) | Open |
| More cloud guides: Azure, Hetzner, a GPU cloud ([#24](https://github.com/mvplab-ai/boxfork/issues/24)) | Open |
| Terraform templates for AWS and Google Cloud ([#25](https://github.com/mvplab-ai/boxfork/issues/25)) | Open |
| TypeScript SDK: bring it level with the Python SDK ([#55](https://github.com/mvplab-ai/boxfork/issues/55)) | Done. It has the pool calls, the port bridge, `runSteps` and a reference page, [docs/reference/typescript-sdk.md](docs/reference/typescript-sdk.md). That page gives what the Python SDK has and this SDK does not, with the reason for each. Under Bun over HTTPS a bridge has no end of an input, as the async Python client has none. No release puts the SDK on npm. |
| Client binaries for macOS: the CLI and the MCP server in a release ([#150](https://github.com/mvplab-ai/boxfork/issues/150)) | Done in release 0.5.0. A release has `boxfork-darwin-arm64.tar.gz` and `boxfork-darwin-amd64.tar.gz`, with checksums and attestations, and `install-client.sh` puts `boxfork` in `~/.local/bin` without `sudo` ([install.md](docs/install.md#install-the-client-on-a-mac)). Before the publication, the workflow installs each archive on a GitHub runner with macOS of that chip type, and `boxfork version` and `boxfork mcp` must answer. Not proven until a release ran those jobs. The program has no signature of Apple. A formula for Homebrew is a later step. |
| A plugin for coding agents that gives them sandboxes ([#151](https://github.com/mvplab-ai/boxfork/issues/151)) | Done in release 0.5.0, for Claude Code. `claude plugin install boxfork --marketplace mvplab-ai/boxfork` gives the MCP server `boxfork mcp` and the skill ([mcp-and-tools.md](docs/reference/mcp-and-tools.md#the-plugin-for-claude-code)). The folder of the skill is the plugin, so it has no copy, and `make docs-check` holds it to the source ([decision 41](docs/decisions.md#41-the-plugin-for-claude-code-is-the-folder-of-the-skill-and-takes-its-settings-from-the-environment)). It installs nothing, and the address and the key come from the environment. Claude Code 2.1.346 installed it, showed the skill and started the server against a test daemon. Not proven: the install from GitHub, a tool call that a model made, the desktop app. The Codex CLI reads the marketplace and starts the server, but it does not load the skill. |
| An OpenAPI file of the HTTP API ([#152](https://github.com/mvplab-ai/boxfork/issues/152)) | Done in release 0.5.0. [docs/reference/openapi.json](docs/reference/openapi.json) is OpenAPI 3.1 JSON, and a test makes it from the code of `internal/api` ([decision 38](docs/decisions.md#38-the-openapi-file-of-the-api-comes-from-the-code-through-a-test)). A second test holds it against the answers of a test daemon, and `make docs-check` against the reference page. The site serves it at `/openapi.json`. A client from `openapi-python-client` did a create, a command and a kill against the test server. Not proven: other generators, and a real engine. OpenAPI cannot describe the stream after the upgrade of a terminal session or a port bridge. |
| HTTPS with a certificate that the daemon gets by itself ([#63](https://github.com/mvplab-ai/boxfork/issues/63)) | Done in release 0.5.0. The daemon gets no dependency: `install.sh --tls-domain <name>` gets the certificate with certbot of the distribution, and `certbot.timer` renews it. The daemon serves a renewed certificate from the next connection, with no restart ([decision 42](docs/decisions.md#42-https-for-a-domain-certbot-of-the-distribution-gets-the-certificate-and-the-daemon-reads-a-renewed-certificate-with-no-restart)). Before it asks the authority, the installer does a check of the name and of port 80. It ran against Pebble, a test authority, on Ubuntu 24.04, Ubuntu 22.04 and Debian 12 in containers with systemd, and a renewal changed the serial number that a client saw. Not proven: Let's Encrypt itself, a renewal that the timer started at its time, a real machine. |
| Decide what the TypeScript SDK does under Bun when a proxy is set ([#64](https://github.com/mvplab-ai/boxfork/issues/64)) | Done. The SDK continues to send nothing to a local daemon through a proxy, and the error gives the line to start the program with, for example `NO_PROXY=127.0.0.1` ([decision 30](docs/decisions.md#30-the-typescript-sdk-refuses-a-proxy-for-a-local-daemon-and-names-the-line-that-goes-around-it)). |
| Examples: a short agent loop for each kind of model API ([#65](https://github.com/mvplab-ai/boxfork/issues/65)) | Open. Needs API keys for the models. |
| A mode for a machine that rents a container: sandboxes as plain processes with a Linux user, Landlock and seccomp ([#79](https://github.com/mvplab-ai/boxfork/issues/79)) | Done with pull request [#153](https://github.com/mvplab-ai/boxfork/pull/153), and in release 0.4.0. Use release 0.4.1 or later: it corrects two defects of the mode that a rented GPU container found ([#156](https://github.com/mvplab-ai/boxfork/issues/156)). `--isolation process` makes no container, and a sandbox is a folder and a Linux user of its own ([decision 28](docs/decisions.md#28-a-third-isolation-mode-a-sandbox-is-a-folder-and-a-linux-user-with-no-container), [docs/security.md](docs/security.md#the-process-isolation-mode)). It is for your own code, and `auto` never selects it. The proof script [process.sh](scripts/proof/process.sh) runs in a container with the default rights of Docker, and a job of CI runs it there. The seccomp filter permits only the sockets that Landlock governs, and the ranges of ports lie below the ports that the kernel picks for itself. Environments of OpenEnv ran in it. The build of 0.4.1 passed its proof in a Pod of Runpod with two NVIDIA A40. Not proven: an unprivileged pod of Kubernetes, a runner of a build service, a kernel with a Landlock ABI below 4. Limits: a sandbox reads the command lines of all sandboxes, and its UDP ports are not held to a range. `boxfork run` works in the mode since [#155](https://github.com/mvplab-ai/boxfork/issues/155). |
| `boxfork run` in the process isolation mode: the project goes to the `workdir` of the sandbox, and the agent is a program of the container ([#155](https://github.com/mvplab-ai/boxfork/issues/155)) | Done in release 0.5.0. The project goes to `work` in the folder of the sandbox, the command looks for the agent on the `PATH` of the sandbox before the copy, and it installs nothing as root. A setup line runs as the user of the sandbox, and its snapshot is a copy of the folder ([decision 40](docs/decisions.md#40-boxfork-run-in-the-process-isolation-mode-an-agent-of-the-container-the-project-in-work-of-the-folder-and-a-launcher-that-enters-a-directory-and-finds-a-program), [cli.md](docs/reference/cli.md#a-run-in-the-process-isolation-mode)). The part of [run.sh](scripts/proof/run.sh) for the mode runs in the job of CI of the mode. Not proven: a real agent in the mode, a run with a GPU, a rented container. |

## Health of the project

These items make the project easy to contribute to and safe to publish.

| Item | State |
|---|---|
| CI: run the tests and the documentation check for each pull request ([#26](https://github.com/mvplab-ai/boxfork/issues/26)) | Done. The workflow `fast` runs `make test` and `make docs-check` for each push and each pull request, and `e2e` installs boxfork with gVisor and runs the proof scripts ([docs/testing.md](docs/testing.md#what-ci-runs)). |
| Publish releases: where the archives live, and how a user verifies them ([#27](https://github.com/mvplab-ai/boxfork/issues/27)) | Done. A tag gives a GitHub Release, the images on GHCR, the Python SDK on PyPI and Sigstore attestations (decision 23, [docs/releasing.md](docs/releasing.md)). The first release was 0.1.0 on 6 December 2026. [CHANGELOG.md](CHANGELOG.md) gives each later release. A release publishes two packages to PyPI: `boxfork` and `boxfork-openenv`. |
| Choose the final name of the project ([#28](https://github.com/mvplab-ai/boxfork/issues/28)) | Done. The name is boxfork (decision 16 in [docs/decisions.md](docs/decisions.md)). |
| Make the repository public ([#29](https://github.com/mvplab-ai/boxfork/issues/29)) | Done on 5 December 2026. The project board is also public. |
| Keep the lists of break-it checks in the repository ([#30](https://github.com/mvplab-ai/boxfork/issues/30)) | Open |
| The tests of the Python SDK have no time limit, and an interrupted run leaves its test server ([#140](https://github.com/mvplab-ai/boxfork/issues/140)) | Open |
| Decide the future of the TypeScript SDK ([#31](https://github.com/mvplab-ai/boxfork/issues/31)) | Decided on 5 December 2026: it stays, and [#55](https://github.com/mvplab-ai/boxfork/issues/55) brings it level with the Python SDK. |
| Turn on private vulnerability reporting before the repository is public ([#54](https://github.com/mvplab-ai/boxfork/issues/54)) | Done on 5 December 2026. |
| The README says what isolates a sandbox and what an escape can reach ([#105](https://github.com/mvplab-ai/boxfork/issues/105)) | Done. The README has the section "Security model", and [docs/security.md](docs/security.md#keep-gvisor-current) says how to keep gVisor current. |

## Known limits that have an item

| Item | State |
|---|---|
| Refuse a second daemon on the same engine ([#32](https://github.com/mvplab-ai/boxfork/issues/32)) | Open. From release 0.5.0, a start removes only the containers with the mark of its daemon, so a second daemon leaves the containers of the first one ([decision 43](docs/decisions.md#43-the-name-of-a-container-holds-no-id-of-a-sandbox-and-a-start-removes-only-the-containers-with-the-mark-of-its-daemon)). Not released: a daemon refuses to delete a volume that the other daemon made, and a second daemon on one data directory does not start ([decision 46](docs/decisions.md#46-a-daemon-does-not-delete-a-volume-that-another-daemon-made-and-the-ownership-of-volumes-waits)). The two daemons still share the volumes, the GPUs and the network, and the ownership of volumes waits for a later issue. |
| A sandbox can reach services that listen on the Docker host ([#33](https://github.com/mvplab-ai/boxfork/issues/33)) | Open |
| Give a volume a size limit ([#34](https://github.com/mvplab-ai/boxfork/issues/34)) | Open |
| A kill of a sandbox fails while the daemon saves a snapshot of it ([#143](https://github.com/mvplab-ai/boxfork/issues/143)) | Open |
| Let a model make and mount a volume through the tools ([#35](https://github.com/mvplab-ai/boxfork/issues/35)) | Open |
| Decide if idle suspend is on by default for GPU sandboxes ([#36](https://github.com/mvplab-ai/boxfork/issues/36)) | Open. Needs a decision. |
| Check the version of the state file when the daemon starts ([#43](https://github.com/mvplab-ai/boxfork/issues/43)) | Open |
| Decide what happens when the state file cannot be saved ([#45](https://github.com/mvplab-ai/boxfork/issues/45)) | Open. Needs a decision. |
| A failed GPU check answers 500 internal ([#46](https://github.com/mvplab-ai/boxfork/issues/46)) | Open |
| A fork of a GPU sandbox asks only for the GPU count, not the model or the memory ([#47](https://github.com/mvplab-ai/boxfork/issues/47)) | Open |
| The MCP session cannot make its own sandbox on a host with `--max-timeout` under 30 minutes ([#48](https://github.com/mvplab-ai/boxfork/issues/48)) | Open |
| CLI: add a command to change the timeout of a sandbox ([#50](https://github.com/mvplab-ai/boxfork/issues/50)) | Built. `boxfork timeout <sandbox> <duration>`. |
| At a restart, a sandbox whose GPU another sandbox has in the state is removed with its files ([#51](https://github.com/mvplab-ai/boxfork/issues/51)) | Open. Needs a decision. |
| The trial container for gVisor does not hide the GPUs ([#52](https://github.com/mvplab-ai/boxfork/issues/52)) | Open. The change is built: the trial container gets `NVIDIA_VISIBLE_DEVICES=void`, and a test holds it. The check on a GPU machine remains. |
| Tool output: the count of the text left out is in bytes, but the text says characters ([#53](https://github.com/mvplab-ai/boxfork/issues/53)) | Open. Good first issue. |
| Decide if the saved files of a suspended sandbox show in the list of snapshots ([#62](https://github.com/mvplab-ai/boxfork/issues/62)) | Open. Needs a decision. |

## Long-running sandboxes

The goal: a sandbox can be the place for work of hours or days.
Work is not lost when a sandbox ends in the middle of a task.
The guide says what ends a sandbox now, what a client sees, and how to continue a task with what is built.
See [Long tasks](docs/guide.md#long-tasks-and-a-sandbox-that-ends-in-the-middle-of-one) in the guide.
The full plan and its order are in issue [#137](https://github.com/mvplab-ai/boxfork/issues/137).

| Item | State |
|---|---|
| Python SDK: a helper that runs a long task with checkpoints and continues after an end ([#135](https://github.com/mvplab-ai/boxfork/issues/135)) | Built. It is in release 0.3.1. `run_steps` makes a snapshot after each step and continues in a new sandbox after an end, for the sync and the async client. An end while the daemon saves the files of a step is an end too, so that step runs again. Each snapshot of a task carries the metadata `boxfork.run_steps`, and the cleanup deletes each snapshot of that mark, also one whose identifier it never read. A cleanup that cannot remove something gives the caller `LeftBehind`, which names the identifiers that stay, and holds the result when the task completed. Five live proofs on gVisor: a kill through the API, a container stopped with `docker kill`, a kill while the files were saved, Ctrl-C at that moment, and `SIGKILL` at that moment. The first three left nothing. The fourth left the sandbox that the engine had paused for the save, which `LeftBehind` named and the daemon removed within 25 seconds. The fifth left two snapshots, because no cleanup can run after `SIGKILL`, and the mark found both. It needed no change to the daemon. |
| A sandbox that ended: keep a record, and tell the client why ([#130](https://github.com/mvplab-ai/boxfork/issues/130)) | Open. Needs a design. |
| A job in a sandbox that does not need its client ([#131](https://github.com/mvplab-ai/boxfork/issues/131)) | Open. Needs a design. |
| A timeout that does not end a sandbox in the middle of a task ([#134](https://github.com/mvplab-ai/boxfork/issues/134)) | Open. Needs a decision. |
| Checkpoints: a snapshot of a sandbox on a schedule ([#132](https://github.com/mvplab-ai/boxfork/issues/132)) | Open. Needs a design. |
| Bring a sandbox back after it ended on its own, from its last checkpoint ([#133](https://github.com/mvplab-ai/boxfork/issues/133)) | Open. Needs a design. It needs the checkpoints. |
| Prove a sandbox that runs for days ([#136](https://github.com/mvplab-ai/boxfork/issues/136)) | Open. Needs a machine for a week. |
| A command that prints nothing for more than 300 seconds: the TypeScript SDK stopped the wait ([#171](https://github.com/mvplab-ai/boxfork/issues/171)) | Done on branch `fix/long-silent-command`, not released. The `fetch` of Node and of Bun stopped each request after 300 seconds without a byte, and the daemon then stopped the command. The SDK now turns that limit off, and the stream of a silent command gets an empty line each 15 seconds for a proxy on the way, for a client that asks ([decision 44](docs/decisions.md#44-no-client-stops-the-wait-for-a-command-and-the-stream-of-a-silent-command-gets-an-empty-line-each-15-seconds)). Commands of 330 seconds and of 20 minutes ran to their end through each client, directly and through a control service, against the test server. The SDKs and the CLI of each release from 0.1.0 ran against the new daemon. Not proven: a real engine, a real proxy, Kubernetes. |

## Security hardening

The goal: people try to break a sandbox, and they do not get through.
No sandbox is proven to have no defect.
So the plan is more than one layer, a safe default, and proof by attack.
The full plan and its order are in issue [#124](https://github.com/mvplab-ai/boxfork/issues/124), with the items of the other tables that belong to it.

| Item | State |
|---|---|
| The name of a container gives the ID of its sandbox to a trusted sandbox through the name server of Docker ([#173](https://github.com/mvplab-ai/boxfork/issues/173)) | Done in release 0.5.0. A container has a random name, and the ID is in the label `boxfork.id` only. A start renames the containers of 0.4.1. `trusted.sh` and `upgrade.sh` ran on Docker with gVisor. See [decision 43](docs/decisions.md#43-the-name-of-a-container-holds-no-id-of-a-sandbox-and-a-start-removes-only-the-containers-with-the-mark-of-its-daemon). |
| Secure by default: the daemon refuses where it now only warns ([#111](https://github.com/mvplab-ai/boxfork/issues/111)) | Open. Needs a decision. |
| Keep gVisor current: one tested version, a check at the start, a fast update ([#113](https://github.com/mvplab-ai/boxfork/issues/113)) | Open |
| An attack suite: CI tries to break a sandbox for each pull request ([#120](https://github.com/mvplab-ai/boxfork/issues/120)) | Open |
| Fuzz each piece of code that reads data from a sandbox ([#118](https://github.com/mvplab-ai/boxfork/issues/118)) | Open |
| CI checks the dependencies and the images for known vulnerabilities ([#119](https://github.com/mvplab-ai/boxfork/issues/119)) | Open |
| A second layer under gVisor: fewer capabilities, a user namespace and tighter profiles ([#112](https://github.com/mvplab-ai/boxfork/issues/112)) | Open. Needs a design. |
| The daemon runs with the least rights that its work needs ([#117](https://github.com/mvplab-ai/boxfork/issues/117)) | Open. Needs a design. |
| A limit on the disk of a sandbox ([#114](https://github.com/mvplab-ai/boxfork/issues/114)) | Open. Needs a design. |
| Images: a list of permitted registries, a pull by digest, and a design for signatures ([#115](https://github.com/mvplab-ai/boxfork/issues/115)) | Open. Needs a design. |
| Change the API key without a stop of the daemon ([#116](https://github.com/mvplab-ai/boxfork/issues/116)) | Open |
| Clear the memory of a GPU between two sandboxes ([#121](https://github.com/mvplab-ai/boxfork/issues/121)) | Open. Needs a GPU machine. |
| An independent security audit with a public report ([#122](https://github.com/mvplab-ai/boxfork/issues/122)) | Open. Needs a decision about the cost. It comes after the attack suite and the second layer. |
| A public challenge: anybody can try to break a sandbox, with a reward ([#123](https://github.com/mvplab-ai/boxfork/issues/123)) | Open. Needs a decision about the reward and the machine. It comes last. |

## Version 3: clusters and Kubernetes

Versions 1 and 2 run on one machine.
Steps 1 to 5 of version 3 are built: [internals/kubernetes.md](docs/internals/kubernetes.md) describes it. [k3s.md](docs/k3s.md) runs it on a few plain Linux machines.
Version 3 runs boxfork on Kubernetes, and joins more than one cluster or cloud.
The mode with one machine stays as it is: one binary, no database, no Kubernetes.
[Decision 17](docs/decisions.md#17-clusters-run-on-kubernetes-with-boxfork-resources-of-their-own) gives the design.

| Step | Item | State |
|---|---|---|
| 1 | The operator and the `Sandbox` resource: each sandbox is a gVisor pod with CPU and GPUs ([#71](https://github.com/mvplab-ai/boxfork/issues/71)) | Built. An independent review found 10 defects. All are fixed, each with a test. 38 live checks pass on one kind cluster with gVisor. GPUs on a real node are not proven. |
| 2 | Snapshots, forks and pools on Kubernetes: `SandboxSnapshot` and a node agent; pools stay in the manager ([#74](https://github.com/mvplab-ai/boxfork/issues/74)) | Built. An independent review found 9 defects. All are fixed, each with a test. 56 live checks pass on a kind cluster with two worker nodes. Not proven: a real or cloud cluster, large snapshots, network plugins other than kindnet. |
| 3 | A guide for a few plain machines with k3s ([#75](https://github.com/mvplab-ai/boxfork/issues/75)) | Written: [docs/k3s.md](docs/k3s.md). On 6 December 2026, all its steps ran on 3 Google Cloud VMs with k3s 1.37, and 46 live checks passed: gVisor on each node, the network policies of kube-router, a fork onto 3 nodes, and a drain that moved 2 sandboxes with their files. The run found two defects, both fixed: the network check took a rejected connection for a reached one, and flannel sends the pulls of the registry from tunnel addresses. Not proven: a run by a person other than the author, GPU nodes, arm64 nodes, other network plugins. |
| 4 | More than one cluster or cloud under one control service, with one SQLite file ([#38](https://github.com/mvplab-ai/boxfork/issues/38)) | Built: `boxfork-control`, the join of a daemon or of the API service of a Kubernetes cluster, `placement` ([docs/clusters.md](docs/clusters.md)). An independent review of the part for daemons found 8 defects, and a review of the join of a cluster found 5. All are fixed, each with a test. 21 checks pass with test servers. 32 checks pass with two kind clusters and a test server, all on one computer. From decision 37 it carries port bridges and terminal sessions too ([#99](https://github.com/mvplab-ai/boxfork/issues/99)). Not proven: two machines, a real network, a cloud cluster, GPUs. The API service of a cluster reports no GPUs. |
| 5 | The operator keeps sandboxes safe through node drains, upgrades and changes to GPU node pools ([#76](https://github.com/mvplab-ai/boxfork/issues/76)) | Built: a budget for each sandbox, and the operator moves the sandboxes of a cordoned node with their files ([decision 20](docs/decisions.md#20-a-drain-moves-the-sandboxes-of-a-node-a-budget-refuses-the-eviction-and-the-operator-moves-each-sandbox-when-the-node-is-marked)). Two independent reviews found 13 defects. All are fixed, each with a test. 60 live checks pass on a kind cluster with two worker nodes: `kubectl drain` moved 4 sandboxes in 15 seconds, and no write that the client saw succeed was lost. Not proven: a cloud cluster, the cluster autoscaler, Karpenter, GPU nodes, volumes, large sandboxes. |

Next for clusters:

| Item | State |
|---|---|
| Find the limits of one cluster and of the control service ([#101](https://github.com/mvplab-ai/boxfork/issues/101)) | Open. The largest test so far is a cluster with two workers, three VMs with k3s, and two daemons behind one control service. |
| A control service with more than one process ([#102](https://github.com/mvplab-ai/boxfork/issues/102)) | Open. Needs a design. |

## Later

None of these has a date. Some are a stage of their own. Each of the others waits for an item that the table names.

| Item | Why it is later |
|---|---|
| MicroVM backend behind the same API ([#37](https://github.com/mvplab-ai/boxfork/issues/37)) | Stronger isolation, snapshots that keep processes, Docker in a sandbox. It needs KVM. |
| Hosted service: more than one API key, limits and records of use for each key, sign-up, billing ([#39](https://github.com/mvplab-ai/boxfork/issues/39)) | It comes after the self-hosted version is proven. |
| CI/CD: a job layer with a queue, stored logs, artifacts and secrets ([#40](https://github.com/mvplab-ai/boxfork/issues/40)) | It was put aside to keep the first versions small. |
| SDKs for other languages ([#41](https://github.com/mvplab-ai/boxfork/issues/41)) | The HTTP API and the MCP server serve other languages now. |
| A proxy that gives a code interpreter to an OpenAI-style model endpoint ([#42](https://github.com/mvplab-ai/boxfork/issues/42)) | An idea. It is not in the plan. |
| Memory snapshots: a snapshot and a fork that keep the running processes ([#66](https://github.com/mvplab-ai/boxfork/issues/66)) | It needs the microVM backend. |
| Docker inside a sandbox ([#67](https://github.com/mvplab-ai/boxfork/issues/67)) | It needs the microVM backend. |
| A backend that starts sandboxes with the runtime directly, without Docker ([#68](https://github.com/mvplab-ai/boxfork/issues/68)) | Measure the cost of the engine API first ([#12](https://github.com/mvplab-ai/boxfork/issues/12)). |
| Machine images and marketplace listings for the clouds ([#69](https://github.com/mvplab-ai/boxfork/issues/69)) | It needs releases ([#27](https://github.com/mvplab-ai/boxfork/issues/27)). |
| A command that creates the machine in the user's own cloud account ([#70](https://github.com/mvplab-ai/boxfork/issues/70)) | The guides and Terraform templates come first. |
| A gate on what leaves a persistent desktop ([#72](https://github.com/mvplab-ai/boxfork/issues/72)) | It comes with the persistent desktop ([#23](https://github.com/mvplab-ai/boxfork/issues/23)) and the microVM backend. |
| Adapters for agent frameworks ([#73](https://github.com/mvplab-ai/boxfork/issues/73)) | The tool kit already works with any framework through plain tool definitions. |
| An engine for clouds that rent only containers, such as Runpod Pods: one sandbox is one container of the cloud ([#78](https://github.com/mvplab-ai/boxfork/issues/78)) | On such clouds boxfork cannot make namespaces, so gVisor cannot start ([test in #1](https://github.com/mvplab-ai/boxfork/issues/1#issuecomment-7452394546)). The design stays: a VM or bare metal with gVisor. Such a cloud now runs the daemon with `--isolation process`, which makes no container for a sandbox ([#79](https://github.com/mvplab-ai/boxfork/issues/79)). |

## Limits of the current build

- Run one daemon for one engine. A second daemon removes the sandboxes of the first when it starts.
- A sandbox can reach services that listen on the Docker host.
- The design assumes that the machine has no local users that you do not trust.
- A snapshot keeps files. It does not keep processes or memory.
- One API key: each client that has the key controls all sandboxes.
- A sandbox cannot run Docker.

## How this page stays correct

1. When you complete an item, change its state on this page in the same pull request.
2. Close the issue of the item with the pull request.
3. When you add an item, create its issue first. Then add the item and the number of the issue to this page.
4. When a measurement changes a plan, record the measurement in [docs/performance.md](docs/performance.md).
