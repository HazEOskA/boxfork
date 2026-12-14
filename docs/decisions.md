# Design decisions

This page is the record of the decisions that shape boxfork.
Each record gives the context, the decision, the reason and the cost.
Read a record before you change the part that it controls.

Add a record when you make a decision that is hard to change later.
Do not delete an old record. If a decision changes, add a new record and set the old record to "Replaced".

| Number | Decision | Status |
|---|---|---|
| 1 | Sandboxes for agents first, open source, on your own machine | Accepted |
| 2 | gVisor on a container engine first, a microVM backend later | Accepted |
| 3 | One Go binary, no database, no Kubernetes | Accepted for one machine. Decision 17 covers clusters. |
| 4 | The daemon speaks the Docker Engine API directly | Accepted |
| 5 | A helper in each sandbox, and no network connection into a sandbox | Accepted |
| 6 | One whole GPU for one sandbox | Accepted |
| 7 | A snapshot keeps files only | Accepted |
| 8 | One state file in JSON | Accepted |
| 9 | One API key for one daemon | Accepted for version 1 |
| 10 | No model in the daemon | Accepted |
| 11 | Python gets new features first, and TypeScript follows | Accepted. Changed on 5 December 2026. |
| 12 | A pool hands out sandboxes that already run | Accepted |
| 13 | One kept connection for the commands of a sandbox | Accepted |
| 14 | Version 1 and version 2, with a proof between them | Accepted |
| 15 | Documentation in Simplified Technical English, in the repository | Accepted |
| 16 | The name is boxfork | Accepted on 5 December 2026 |
| 17 | Clusters run on Kubernetes, with boxfork resources of their own | Accepted on 5 December 2026. Step 1 is built: the operator, `Sandbox` and the API service. Decision 19 changes the pools. |
| 18 | The control service: connections that the daemons open, and a module of its own | Accepted on 5 December 2026. Decision 37 adds sessions. |
| 19 | Snapshots on Kubernetes: a node agent and a registry. Pools stay in the API service | Accepted on 5 December 2026. Changed on 5 December 2026: a namespace for the agent, two logins of the registry. |
| 20 | A drain moves the sandboxes of a node: a budget refuses the eviction, and the operator moves each sandbox when the node is marked | Accepted on 5 December 2026 |
| 21 | A reset gives a sandbox a new container from the snapshot, under the same ID | Accepted on 6 December 2026. Built on a daemon, not on Kubernetes. |
| 22 | The async Python client has its own HTTP code on asyncio and the standard library. Both clients get their requests and answers from one module | Accepted on 6 December 2026 |
| 23 | Releases on GitHub Releases and GHCR, attested with the artifact attestations of GitHub | Accepted on 6 December 2026. Each release from 0.1.0 of 6 December 2026 uses it. |
| 24 | A terminal session is an exec of the engine on a terminal, over one upgraded connection with frames | Accepted on 7 December 2026. On a daemon, on Kubernetes with decision 36, and through a control service with decision 37. |
| 25 | One command puts an agent in a sandbox: a CLI feature, a snapshot as its cache, and the key only in the session | Accepted on 8 December 2026 |
| 26 | A port bridge is an exec of the helper on one connection with raw bytes | Accepted on 8 December 2026. On a daemon, on Kubernetes with decision 36, and through a control service with decision 37. |
| 28 | A third isolation mode: a sandbox is a folder and a Linux user, with no container | Accepted on 10 December 2026. For your own code only. Decision 40 adds `boxfork run`. |
| 29 | The client for macOS is an archive in the release, with an installer that holds the checksums | Accepted on 13 December 2026, for release 0.5.0 |
| 30 | The TypeScript SDK refuses a proxy for a local daemon and names the line that goes around it | Accepted on 13 December 2026 |
| 31 | The TypeScript SDK sends a request that changes something on a connection of its own under Bun | Accepted on 13 December 2026 |
| 32 | An MCP session keeps to its own sandboxes, with its name in their metadata | Accepted on 13 December 2026 |
| 33 | A limit of GPUs for one session, in which a suspended sandbox keeps its share | Accepted on 13 December 2026 |
| 34 | A trusted level of one sandbox: a plain container without gVisor, which the administrator must permit | Accepted on 6 December 2026. Built on 13 December 2026, on a daemon only. For your own code only. |
| 35 | A sandbox keeps its isolation: the daemon gives it no container of another isolation | Accepted on 13 December 2026 |
| 36 | A session on Kubernetes is an exec of the API server over a WebSocket, and the helper carries its program in frames | Accepted on 13 December 2026. Through a control service with decision 37. |
| 37 | A session through the control service: one tunnel of the cluster for each session, and a reset for each end that the session did not make | Accepted on 13 December 2026 |
| 38 | The OpenAPI file of the API comes from the code, through a test | Accepted on 13 December 2026 |
| 39 | Environments with `reset()` and `step()` in the Python SDK: a new sandbox for each episode, and a vector that truncates the episode of a failed environment | Accepted on 13 December 2026 |
| 40 | `boxfork run` in the process isolation mode: an agent of the container, the project in `work` of the folder, and a launcher that enters a directory and finds a program | Accepted on 13 December 2026. For your own code only. |
| 41 | The plugin for Claude Code is the folder of the skill, and takes its settings from the environment | Accepted on 14 December 2026 |
| 42 | HTTPS for a domain: certbot of the distribution gets the certificate, and the daemon reads a renewed certificate with no restart | Accepted on 14 December 2026 |
| 43 | The name of a container holds no ID of a sandbox, and a start removes only the containers with the mark of its daemon | Accepted on 14 December 2026 |
| 44 | No client stops the wait for a command, and the stream of a silent command gets an empty line each 15 seconds | Accepted on 14 December 2026 |
| 46 | A daemon does not delete a volume that another daemon made, and the ownership of volumes waits | Accepted on 14 December 2026 |
| 47 | A sandbox of the process isolation mode ends with one kill as its own user, and a removal that leaves a process fails | Accepted on 14 December 2026 |

## 1. Sandboxes for agents first, open source, on your own machine

**Context.** Hosted sandbox services are closed, or they have no GPU, or you cannot run them on your own machine.
The open-source projects that have a GPU are large platforms with many components.

**Decision.** boxfork is an open-source project with the Apache-2.0 licence.
The first stage is self-hosted: the user runs one binary on a machine that the user owns or rents.
A hosted service can come later. It will run the same open code.
Work for CI/CD is not in the plan now. The design leaves space for it.

**Reason.** The users that hosted services do not serve are these:

- Users who cannot send code or data to a third party.
- Users who already own or rent GPU machines.
- Users with constant, heavy use, for whom a price for each second is too high.

**Cost.** The user must operate one machine. A machine with a GPU costs money while it is on, also when no sandbox uses it.
With the Apache-2.0 licence, a different company can host the same code as a service.

## 2. gVisor on a container engine first, a microVM backend later

**Context.** A sandbox runs code that nobody trusts. The isolation must be stronger than a plain container.
The two common answers are a microVM (Firecracker, Cloud Hypervisor) and gVisor.

**Decision.** Version 1 runs each sandbox as a container under gVisor (`runsc`) when gVisor is installed.
A plain container is a fallback. The daemon marks it clearly as suitable only for code that you trust.
The engine is behind an interface, so that a microVM backend can come later with no change to the API.

**Reason.**

- A microVM needs KVM. Many cloud machines, and many rented GPU machines, do not give KVM. gVisor runs on a usual Linux machine.
- Firecracker has no support for a GPU. gVisor has support for NVIDIA GPUs.
- The same binary then runs on a laptop for development and on a cloud machine.

**Cost.**

- The boundary of gVisor is strong, but the boundary of a microVM is stronger.
- With a GPU, the code in the sandbox talks to the NVIDIA driver. gVisor protects less against a defect in that driver.
- A sandbox cannot run Docker.
- A snapshot cannot keep the memory of a sandbox. See decision 7.

## 3. One Go binary, no database, no Kubernetes

**Context.** The aim is a tool that one person can install with one command and understand in one day.

**Decision.** The daemon, the CLI and the MCP server are one Go binary, `boxfork`.
The helper is a second small Go binary. The build embeds it in the first.
The repository has no Go dependency outside the standard library.

**Reason.** Go gives one static file for each chip type, and the cross-build is one command.
The daemon holds many connections at the same time, and Go does that well with small code.
We measured where the time of a command goes: almost all of it was in the engine, not in the daemon.
A faster language does not change that.

**Cost.** One machine is the limit of version 1. Work for more than one machine is a later stage.
Without dependencies, the project must contain its own small clients for the Docker Engine API and for MCP.

## 4. The daemon speaks the Docker Engine API directly

**Decision.** The daemon sends HTTP requests to the socket of the engine. It does not use the Docker SDK.

**Reason.** The daemon uses a small part of the API. The direct client keeps the binary small and the build simple.
The same client works with Podman, which gives a compatible API.

**Cost.** We must follow changes in the Engine API ourselves.
Podman differs from Docker in some answers. [internals/engine.md](internals/engine.md) lists the differences that we found.

## 5. A helper in each sandbox, and no network connection into a sandbox

**Context.** The daemon must run commands and read and write files in a sandbox.
A common design puts a server in the sandbox, and the daemon connects to it over the network.

**Decision.** The daemon copies a small helper into each sandbox.
For each operation, the daemon asks the engine to run the helper.
The daemon talks to the helper through the input and the output of that process.
The daemon opens no network connection into a sandbox.

**Reason.**

- A sandbox with no network is fully controllable.
- A sandbox has no open port that other code can attack.
- An idle sandbox runs only its first process, so it uses almost no memory and no CPU.

**Cost.** Each new process that the engine starts costs time. Decision 13 removes most of that cost for commands.
The helper runs in the sandbox, so the code in the sandbox can kill it or stop it.
The daemon must not trust anything that the helper sends.

## 6. One whole GPU for one sandbox

**Decision.** A sandbox gets whole GPUs: one or more. Each GPU goes to a maximum of one sandbox. Two sandboxes never share a GPU.

**Reason.** Code that nobody trusts must not read the memory of the GPU of a different sandbox.
A whole device is also simple to count, to check and to release.

**Cost.** The number of GPU sandboxes on a machine is the number of GPUs in the machine.
A mode that shares a GPU between sandboxes that you trust is in the roadmap, as an option that the administrator must permit.

## 7. A snapshot keeps files only

**Decision.** A snapshot is the files of a sandbox. The engine saves them as an image while the sandbox is frozen.
A fork is a snapshot plus one or more new sandboxes from that snapshot.
A process that ran in the sandbox does not continue in the copy.

**Reason.** The engine already has copy-on-write layers, so a snapshot is fast and the copies share the data that did not change.
This covers the common pattern for an agent: prepare an environment one time, then make many copies of it.

**Cost.** The copy must start its processes again. Memory is lost, also the memory of a GPU.
A snapshot that keeps the memory needs the microVM backend.

## 8. One state file in JSON

**Decision.** The daemon keeps its records in one JSON file in its data directory. It writes the file again after each change.

**Reason.** The number of records on one machine is small. A file needs no database server, and a person can read it.
The engine is the second source of truth: each container and each image of boxfork has labels.
When the daemon starts, it compares the file with the engine and corrects the differences.

**Cost.** Each change writes the full file. This does not scale to many thousands of records.
Two daemons cannot share one file or one engine.

## 9. One API key for one daemon

**Decision.** In version 1 the daemon has one API key. It makes the key when it starts for the first time.

**Reason.** One user or one team operates one machine. More keys add work that only a hosted service needs.

**Cost.** Each client that has the key sees and controls all sandboxes.
More than one key, limits for each key and records of use belong to the hosted stage.

## 10. No model in the daemon

**Decision.** The daemon contains no code for a model and calls no model.
A model reaches a sandbox through one of four doors: the MCP server, the tool kit, the Python SDK or the HTTP API.

**Reason.** The same sandbox then works with all models, and also with no model.
The project has no account, no licence key and no telemetry, and it works on a network with no internet.

**Cost.** The project gives no agent of its own. The user brings the model and the loop.

## 11. Python gets new features first, and TypeScript follows

**Decision.** New features go into the Python SDK first.
The TypeScript SDK in `sdk/typescript` gets them after that. Issue [#55](https://github.com/mvplab-ai/boxfork/issues/55) keeps the list of the calls that it does not have yet.
On 5 December 2026 it had all calls except the pool calls.

The work of issue #55 then added the pool calls, the port bridge and `runSteps`.
[The reference page of the TypeScript SDK](reference/typescript-sdk.md#what-the-python-sdk-has-and-this-sdk-does-not) gives what it does not have, with the reason for each.

The first form of this decision was "Python is the only SDK that gets new work". The owner changed it on 5 December 2026 ([#31](https://github.com/mvplab-ai/boxfork/issues/31)).

**Reason.** The users of version 2 (reinforcement learning, evaluation) work in Python, so Python gets the features first.
TypeScript is the language of many agent applications, so its SDK stays and follows.
The HTTP API and the MCP server serve all other languages.

**Cost.** A user of TypeScript gets a new feature later than a user of Python. The project keeps two SDKs and two sets of tests.

## 12. A pool hands out sandboxes that already run

**Context.** We measured the time to create a sandbox. Almost all of it is the time that the engine needs to start a container.
gVisor adds almost nothing to it.

**Decision.** The daemon can keep a pool of started sandboxes for an image or a snapshot.
A create that matches a pool gets one of them at once. The daemon then fills the pool again.

**Reason.** On the test machine, a create took a median of 139 ms without a pool and 1.5 ms from a pool.

**Cost.** A waiting sandbox holds memory. A pool serves only a create with the same image, CPU count, memory and network setting.
A create with a GPU, with environment variables or with volumes of its own does not come from a pool.

## 13. One kept connection for the commands of a sandbox

**Context.** After decision 5, each command made the engine start a new process in the sandbox.
We first estimated that a kept connection had little to gain. The measurement showed that the estimate was wrong.
On the test machine a command took 13 ms, and the start of the process by the engine was almost 10 ms of that.

**Decision.** The first command in a sandbox starts the helper in its `serve` mode, and the daemon keeps that connection open.
The daemon sends each later command through the same connection. It closes a connection that nobody used for one minute.

**Reason.** On the test machine a command after the first took a median of 4 ms.
An idle sandbox still returns to only its first process, so decision 5 keeps its benefit.

**Cost.** While the connection is open, the helper holds about 15 MB of the memory of the sandbox.
The protocol has more states, and the daemon needs defences against a helper that code in the sandbox kills, stops or replaces.
Commands with streamed output and file operations do not use the kept connection now.

## 14. Version 1 and version 2, with a proof between them

**Decision.** Version 1 is a GPU sandbox that works on one machine. Version 2 makes it faster and complete.
Between them is a proof: version 1 must run on real hardware and on real cloud accounts, with measured times.

**Reason.** The measurements decide the order of the speed work. Decisions 12 and 13 came from them.

**Cost.** The proof needs hardware and accounts that the project does not have now.
The work on version 2 started before the proof was complete. [ROADMAP.md](../ROADMAP.md) lists what is not proven.

## 15. Documentation in Simplified Technical English, in the repository

**Decision.** All documentation follows the rules in [STYLE.md](STYLE.md). It lives in the repository.
The [wiki](https://github.com/mvplab-ai/boxfork/wiki) is only a guide: it has a home page, a FAQ and links into `docs/`.
The wiki has no documentation of its own, so that no page in it can become different from the code.

**Reason.** Many contributors and users do not have English as their first language.
A page in the repository changes in the same pull request as the code, and a reviewer sees both.

**Cost.** A page takes longer to write. The checker finds only the mechanical errors.

## 16. The name is boxfork

**Context.** The first name of the project was `agentbox`, as a temporary name.
On 5 December 2026 we checked 89 names on GitHub, PyPI and npm.
We also checked the monthly Google searches for the names and for the words of this field.

- Three active projects in the same field have the name `agentbox`. The most popular has 591 stars. The names `agentbox` on PyPI and on npm belong to other projects.
- Google gets about 5,400 searches each month for `agentbox`. These searches go to the other projects.
- `agent-sandbox` is the name of a Kubernetes project with 4,833 stars. The words "agent sandbox" get about 3,600 searches each month, and that project holds them.
- The words with the most searches in this field are "ai sandbox" (about 4,400 each month), "agent sandbox" (about 3,600) and "code interpreter" (about 3,600).

**Decision.** The name is `boxfork`: a box, which is the sandbox, and fork, which is its main feature.
The binary, the CLI, the Go module and the packages of the two SDKs use this name.
The variables `BOXFORK_*`, the labels, the paths and the repository also use it.

**Reason.** On 5 December 2026, no repository on GitHub had this name.
The name was free on PyPI and npm, and as a GitHub account.
The domains `boxfork.dev`, `boxfork.ai` and `boxfork.io` were free.

Nobody searched for the word, and the web pages with the word were not about software.
Thus a search for `boxfork` can find this project first.
A name that is also a common phrase cannot do this, because older pages hold that phrase.

The README, the description of the repository and its topics contain the words with the most searches: "AI sandbox", "agent sandbox" and "code interpreter".
That text, not the name, brings the searches for these words.

**Cost.** The change touched 118 files before the first release.
`boxfork.com` belongs to somebody else.
We did not do a trademark search.

## 17. Clusters run on Kubernetes, with boxfork resources of their own

**Context.** Versions 1 and 2 run on one machine. Users need more machines, Kubernetes, and machines in more than one cluster or cloud.
Kubernetes already places work on nodes, counts GPUs, applies quotas and controls access.

**Decision.**

- One machine: the binary of decision 3 does not change.
- Kubernetes: an operator, `boxfork-operator`, is a second binary in its own Go module.
  The core binary thus gets no Kubernetes libraries.
- The operator has its own custom resources in the API group `boxfork.dev`: `Sandbox`, `SandboxSnapshot` and `SandboxPool`.
- Each `Sandbox` is a pod with the `RuntimeClass` for gVisor. Its GPUs come from the resource `nvidia.com/gpu`.
- A network policy blocks traffic between sandboxes and to the metadata service of the cloud.
- A node agent saves the files of a sandbox as an image in a registry of the cluster.
  A fork is a snapshot and the sandboxes made from it.
- An API service in the cluster speaks the HTTP API of boxfork. The SDKs, the CLI, the MCP server and the tool kit thus work with no change.
- A few machines without Kubernetes: install k3s, then the operator.
- More than one cluster or cloud: a control service, `boxfork control`, has one instance and one SQLite file.
  The API service of each cluster connects out to it. The control service puts each sandbox in a cluster by its labels.

**Reason.** A scheduler of our own does again what Kubernetes does.
It also counts GPUs outside Kubernetes, which conflicts with the GPU plugin of Kubernetes.
Custom resources let a team use `kubectl`, its access rules and GitOps for sandboxes.

**Other choices.**

- A control service of our own with a daemon on each node, for machines without Kubernetes. Not selected: it does again what Kubernetes does.
- The `Sandbox` resource of [kubernetes-sigs/agent-sandbox](https://github.com/kubernetes-sigs/agent-sandbox), version 1.0.13 on 5 December 2026. The owner selected resources of our own: full control and no dependency on a different project.

**Cost.**

- A cluster needs Kubernetes, and the operator is a second binary to build, test and release.
- A pod starts slower than a container on Docker. Pools hide this time.
- Snapshots on Kubernetes need a registry.
- boxfork competes with kubernetes-sigs/agent-sandbox, which had 4,833 stars on 5 December 2026.
- The control service has one instance. If it stops, the sandboxes continue to run, but calls through it wait.


## 18. The control service: connections that the daemons open, and a module of its own

**Context.** Decision 17 gives one control service for many clusters. A cluster often has no address that the control service can reach, and an open port on a GPU machine is a risk.
The control service must keep its records in one SQLite file. The core binary has no dependencies outside the standard library of Go.

**Decision.**

- The control service is the binary `boxfork-control` in the Go module `boxfork/control`, in the directory `control/`. Only that module uses the SQLite driver `modernc.org/sqlite`, which is pure Go.
- A daemon joins with `boxfork serve --join <address>`. It opens connections to the control service and keeps 4 of them idle. It has no open port for the control service.
- Each connection carries one request and its answer. The daemon serves the request with its normal API handler. Then the two ends close the connection, and the daemon opens a new one.
- A join token for each cluster authenticates the connections. A request on such a connection needs no API key of the daemon.
- A create can give `placement`, the labels of a cluster. A daemon accepts the field and ignores it.

**Reason.** One request on one connection gives each request a full TCP connection. Thus a streamed command, a large file and an upgraded connection work as on a direct connection, with only the standard library.
A request does not wait for a different request on the same connection.
SQLite in a module of its own keeps the core binary without dependencies and without cgo.

**Other choices.**

- One connection with many requests in it, with HTTP/2 or a multiplexer such as yamux. Not selected: it needs a library or much code of our own, and a slow request can slow the others.
- The control service connects to each daemon. Not selected: each daemon then needs an address and an open port that the control service can reach.
- `boxfork control`, a command of the core binary. Not selected: the SQLite driver then goes into the core binary.

**Cost.**

- Each request needs a new TCP connection, and a TLS handshake with `https`. A burst of more than 4 requests at one time waits for new connections.
- The control service writes the report of a cluster for each new connection: one small write for each request.
- A program with a join token can take the place of its cluster and get the requests for that cluster.
- The control service has one instance and one file.

## 19. Snapshots on Kubernetes: a node agent and a registry. Pools stay in the API service

**Context.** Decision 17 gives a node agent, the resource `SandboxSnapshot` and the resource `SandboxPool`.
The manager already does snapshots, forks, suspensions and pools through the engine interface: `Commit`, `LocalImage`, `RemoveImage` and `Create`.
On Kubernetes, containerd keeps the files of a container on its node only. A pod from a snapshot can start on a different node.

**Decision.**

- A `SandboxSnapshot` object holds the files of one sandbox. The Kubernetes engine implements `Commit`, `LocalImage` and `RemoveImage` with these objects, so the manager does not change.
- The node agent is the mode `agent` of `boxfork-operator`, in a DaemonSet. It watches `SandboxSnapshot` objects and opens no port.
- The agent on the node of the pod saves the files through the socket of containerd. It pauses the container, gets the difference from containerd, and resumes the container.
- The agent puts the difference on the image of the container as one more layer, and pushes the image to a registry. A pod pulls it by digest on any node.
- The chart runs a registry, `registry:3` of the CNCF Distribution project, with two logins. The agent pushes and deletes with the push login, at a registry in the cluster only.
  The nodes pull with the pull login from a second, read-only registry on the same files, at `localhost` and its node port. A user can give a registry of their own.
- The agent and the registry run in a namespace of their own. The API service has no right there.
  The namespace of the release, where the operator makes pods, must have the Pod Security level `baseline`.
- Pools stay in the manager of the API service, on the Kubernetes engine. There is no `SandboxPool` resource.

**Reason.**

- The manager owns the state of each pool: which creates it serves, the limit for all pools, the refill and the record.
  A `SandboxPool` resource puts a second owner of the same state in a different process.
- The API service has one replica (decision 8), so one owner in it is sufficient.
- The agent has the socket of containerd, which is equal to root on the node. A watch needs no open port, so nothing on the network can call the agent.
- containerd pulls from `localhost` without TLS and without a change to the configuration of the node.
- containerd makes the difference itself. The agent needs no tool on the node, such as `nerdctl`, and no shell.

**Other choices.**

- A `SandboxPool` resource with a controller that keeps Sandbox objects ready. Not selected: two owners of the state of the pools, and a create through the HTTP API still goes through the manager.
- An agent with an HTTP port that the API service calls. Not selected: an open port on the part with the most rights.
- A copy of the files from node to node without a registry. Not selected: each agent then needs a port, and the kubelet pulls images only from a registry.
- `nerdctl commit` on the node, as in the spike of phase 2. Not selected: each node then needs `nerdctl`.
- One login of the registry for the agent and the nodes. Not selected: each node, and each person who reads the pull Secret, can then change or delete the image of a snapshot.
- A token server that gives each login its rights, or a proxy that lets only pulls through. Not selected: each is one more part to run and to keep safe.
  Two processes of the same image on the same volume need no new code.
- The agent and the registry in the namespace of the release. Not selected: the API service can run processes in each pod of that namespace, and the agent is root on its node.

**Cost.**

- The cluster needs a registry and storage for it. The registry does not free the space of deleted layers by itself.
- The agent can do all that containerd can do on its node. A fault in the agent is a fault with root rights.
- Some nodes delete the layers of an image after they unpack them (`discard_unpacked_layers`, as on kind).
  The agent then gets these layers again from the registry of the image. That needs an image that the agent can pull without a login.
- The pull from `localhost` needs node ports on `localhost`. The `iptables` mode of kube-proxy gives them by default.
- `kubectl` cannot make a pool.
- The registry pod has two containers. The node port is open on each address of each node: keep it from outside the cluster with a firewall.
- A cluster administrator must label the namespace of the release with the Pod Security level `baseline` before the install.

## 20. A drain moves the sandboxes of a node: a budget refuses the eviction, and the operator moves each sandbox when the node is marked

**Context.** Kubernetes empties a node for an upgrade, a repair, or a smaller node pool.
`kubectl drain`, the cluster autoscaler and Karpenter first mark the node: they cordon it, or they give it a taint.
Then they evict each pod through the eviction API. A sandbox pod that Kubernetes evicts loses the files of the sandbox.
The node agent of decision 19 can save these files, and a pod can start from them on a different node.

**Decision.**

- Each Sandbox object gets a PodDisruptionBudget with `minAvailable: 1` for its pod. The eviction API then refuses the eviction of a pod that runs, with the status 429.
  The budget does not count the next pod of a move until the move ends in it.
  `kubectl drain` tries again each 5 seconds.
- The operator watches the nodes. A marked node is cordoned, or it has the taint of the cluster autoscaler or of Karpenter for a node to remove.
- The operator moves each running sandbox off a marked node:
  1. It makes a SandboxSnapshot. The node agent pauses the sandbox, saves its files, and keeps it paused.
  2. It makes the next pod from the saved files. The next pod has the name `<sandbox>-m<moves>`. The pod that leaves stays, paused.
  3. When the next pod runs under the network policy, the operator deletes the pod that leaves. The drain then finds no pod of the sandbox on the node.
- A move that cannot end goes back: the operator deletes the next pod, and the agent resumes the sandbox in the pod that leaves.
  The move is then `Failed`, and the drain waits. Limits of time end a save or a start that does not end.
  A failed move starts again 3 times while the node stays marked.
- The Sandbox object, and thus the ID of the sandbox, does not change. The API service holds a command until the move ends.
  It stops each command in the pod that a move holds, so the client sees the failure.
- The processes of the sandbox do not move. As with snapshots, forks and suspensions, only the files move. See decision 7.
- With `snapshots.enabled=false` or `snapshots.moveOnDrain=false`, the operator makes no budget and moves nothing.
  It deletes the budgets that it made before, and ends each move under way.

**Reason.**

- The budget uses only what Kubernetes has. Each tool that empties a node uses the eviction API, and each one obeys a budget.
- Each of these tools marks the node before the first eviction. Thus the operator sees the drain in the node object, with a right to read nodes.
- The phase of the Sandbox stays `Running`. The node agent, the engine and `Manager.Adopt` see one sandbox through the move.
- The sandbox is paused from the save to the end of the move, so no write that a client saw end is lost.
- The pod that leaves goes only when the next pod runs. Thus a move never leaves the sandbox without a pod.
- The budget counts only the pod that the sandbox runs in. With two healthy pods in the budget, a drain can evict the pod that leaves before the move ends.
- One operator runs at a time, with the strategy `Recreate` and a lease. Two operators can each delete one of the two pods of a move.
- The next pod gets a new name because `kubectl drain` evicts a pod by its name, with no UID.
  A next pod with the old name on a different node gets the same eviction, and its budget refuses it for ever. We read the eviction loop in `k8s.io/kubectl/pkg/drain` to find this.

**Other choices.**

- A validating admission webhook on `pods/eviction`. It starts a move and refuses the eviction until the move ends.
  Not selected: the webhook needs a TLS certificate, a Service and a port on the operator, and the API server must reach that port.
  If the webhook does not answer, either each eviction of the namespace fails, or the sandboxes lose their files.
- The same name for the next pod. Not selected: see the reasons above.
- The delete of the pod that leaves before the start of the next pod. This order needs no space in a quota for one more pod, and lets a `ReadWriteOnce` volume move.
  Not selected: a next pod that cannot start then leaves the sandbox without a pod, and the move cannot go back.
- A move in the API service, with a suspension and a wake. Not selected: the manager has no record of a Sandbox object that kubectl made, and a wake makes a new Sandbox object.
- One budget for all sandbox pods. Not selected: for the pods of an owner that is not a workload, Kubernetes accepts only an integer `minAvailable`. That integer must then follow the number of sandboxes.

**Cost.**

- A cordon alone also moves the sandboxes of the node, and the sandboxes lose their processes. There is no cordon that keeps them where they are.
- A drain waits for the operator and the node agent. If the operator does not run, or the move fails, the drain waits until a person acts.
  `kubectl drain --disable-eviction` deletes the pods past the budget, and the sandboxes lose their files.
- The operator gets more rights: delete pods and PodDisruptionBudgets, and make PodDisruptionBudgets and SandboxSnapshots in the namespace of the release.
  It also reads nodes, and lists the pods of the node agent.
- The cluster autoscaler does not remove a node with a sandbox: the budget blocks it. Karpenter does not remove such a node for a consolidation or a drift.
  A GPU node with an idle sandbox stays until the sandbox ends or a person drains the node.
- Karpenter marks a node with a sandbox only for a forced disruption, such as the expiry of the node. It waits for the budget only until its `terminationGracePeriod`.
- During a move, the sandbox has two pods. A quota must have space for one more pod.
  A sandbox with a `ReadWriteOnce` volume cannot move: the next pod cannot attach the volume while the pod that leaves uses it.
- The node agent must run on each node where sandboxes run. A move off a node without an agent fails.
- Each move keeps a SandboxSnapshot, and its image in the registry, until the Sandbox is deleted.
- A command waits while the sandbox moves, for a maximum of `--start-timeout`. A command that runs when the move starts fails.
  Its process continues if the move fails, so the client must run it again only if that is safe.

## 21. A reset gives a sandbox a new container from the snapshot, under the same ID

**Context.** In reinforcement learning, each episode starts from the same state.
Before this decision, a client killed the sandbox and created a new one from a snapshot. The ID then changed for each episode.
Issue [#13](https://github.com/mvplab-ai/boxfork/issues/13) asks for a reset that keeps the ID.

**Decision.**

- `POST /v1/sandboxes/{id}/reset` with a `snapshot` gives the sandbox a new container, made from the snapshot. The sandbox keeps its record and its ID.
- Make before break: the sandbox moves into the new container only when it runs. Then the daemon removes the old container, before it answers.
  A reset that fails leaves the sandbox in its old container.
- The reset keeps the ID, the timeout, the settings, the metadata, the volumes, the network setting and the GPUs. It drops the files outside the volumes, the processes and the kept connection.
- A command or a file operation in progress fails with the code `sandbox_reset`. A command that arrives during the reset waits, and then runs in the new container.
  A download whose data started to arrive cannot get a code: its status 200 came first. It ends before `Content-Length` bytes arrive.
- The snapshot can be a snapshot of a different sandbox. The reset uses the settings of the sandbox and only the files of the snapshot.
- A reset of a suspended sandbox makes it run on the snapshot. A paused sandbox is refused: its frozen processes are the state of a client.
- A pool of the snapshot gives its container when the shape is the same and the sandbox has no GPU.
- The point of commit is the write of the state file. A daemon that stops before or after it has one container for the sandbox at its next start.
- On Kubernetes, the reset is not built. The API service refuses it with `unsupported`.

**Reason.**

- A container from the snapshot is the same path as a create from a snapshot and a wake. It has tests and proofs, and it gives the files of the snapshot exactly.
- A copy of the files into the old container does not remove the changes in directories that the snapshot does not have. It also does not stop the processes.
- Make before break keeps the old container until the new one runs. Thus a failed start, a failed GPU check or a full disk does not leave the sandbox without a container.
- The daemon removes the old container before it answers. Thus no process of the old container writes to the volumes or uses the GPUs after the reset.
  If the engine does not remove the old container, the daemon stops its processes and waits until the engine says that it does not run. If the engine does not stop it, the reset gives an error that says so.
- Each operation in progress gets a clear error. Thus a client never gets a success from a container that the sandbox no longer has.
- A snapshot of a different sandbox costs nothing more, and an RL trainer often prepares one sandbox and resets many sandboxes to its snapshot.

**Other choices.**

- Kill and create under the same ID. Not selected: the GPUs go back to the allocator between the two steps, and a different client can take them. A failed create also leaves no sandbox.
- A copy of the snapshot files into the container that runs. Not selected: see the reasons above.
- Removal of the old container after the answer. Not selected: the processes of the old container can then write to a shared volume after the client starts the next episode.

**Cost.**

- A reset without a pool takes the time of a container start from the snapshot, plus the removal of the old container. See [performance.md](performance.md#reset-a-sandbox).
- A reset from a pool removes the start of the container, but not the removal of the old container. The removal is the limit.
- During a reset, the sandbox has two containers. With a GPU, both have the same devices from the start of the new one to the removal of the old one.
  A process of the old container can use the GPU in that time, also during the GPU check of the new container.
- A container of a pool has no GPU and no environment variables. A reset with a GPU or with `env` does not use a pool.
- The leases of commands are more code than the count of uses that they replace.
- An old container that the engine does not remove or stop makes the reset fail with 500. The sandbox is in the new container all the same. The daemon removes the old container later.

## 22. The async Python client has its own HTTP code on asyncio and the standard library

**Context.** A trainer for reinforcement learning drives hundreds of sandboxes from one program.
With the sync client, each sandbox needs a thread. A thread that waits in `urllib` cannot be stopped. Thus its command continues on the daemon.
Issue [#14](https://github.com/mvplab-ai/boxfork/issues/14) asks for an async client with the same calls as the sync client.

The SDK uses only the standard library of Python. It has no dependencies.

**Decision.**

- `boxfork.aio` has `AsyncSandbox`, `AsyncSnapshot`, `AsyncVolume`, `AsyncPool`, `gpus`, `host_info` and `run_steps`. Each has the calls of its sync twin, with the same names and the same arguments.
- The async client has its own HTTP/1.1 client on asyncio streams, in [sdk/python/src/boxfork/_ahttp.py](../sdk/python/src/boxfork/_ahttp.py). It uses only the standard library: `asyncio`, `ssl`, `http.client` for the headers, and `urllib.request` for the proxy settings.
- It does only what the API of the daemon needs:
  - a request with a JSON body or a file body
  - an answer with a length, in chunks, or to the end of the connection
  - TLS, and an HTTP proxy for a daemon on a different machine.
- It keeps the rules of the sync client. It does not follow a redirect. It does not use a proxy for a local daemon. The API key does not go to a proxy.
- The calls of one event loop to one address share connections. At most `BOXFORK_MAX_CONNECTIONS` connections are open at one time, 100 if the variable is not set. A call above the limit waits for a free connection.
  A bridge to a port of a sandbox (decision 26) is outside that set.
  It opens a connection of its own, because it lasts as long as its client needs the port.
  A connection of the set that a bridge held is a connection no other call can have.
- A connection goes back to the shared set only when the client read its answer to the end. When no call is in progress, the client closes all connections.
- A cancelled call closes its connection. The daemon then stops the command of the call.
- [sdk/python/src/boxfork/_api.py](../sdk/python/src/boxfork/_api.py) is the one place for the shapes. It makes each request, reads each answer and changes each error answer into an exception, for the two clients. It does no input or output.
- The data classes are the same classes in the two clients: `SandboxInfo`, `CommandResult`, `Entry`, `Mount` and `GPU`.
- The `Toolkit` stays sync only.

**Reason.**

- A dependency such as `httpx` or `aiohttp` breaks the promise of no dependencies. As an optional extra, it gives a second set of proxy and redirect rules to keep the same as the rules of the sync client.
- The API of the daemon needs a small part of HTTP/1.1. The client is 447 lines, and the tests of both clients cover it.
- `asyncio.to_thread` around the sync client needs one thread for each call in progress. It also does not stop a cancelled call: the thread continues to wait.
- One module for the shapes makes it impossible for the two clients to send different requests or to raise different errors for the same answer.
  A test makes sure that the two clients have the same public calls with the same arguments.
- The limit of connections keeps a program with many sandboxes from opening one socket for each call. 100 is the default limit of `aiohttp` and `httpx`.
- The `Toolkit` does a few tool calls for each turn of a model, and it can be used from many threads. `asyncio.to_thread(kit.run_tool_call, call)` is enough. A second copy of its session rules gives two copies of the code that is most difficult to get correct.

**Other choices.**

- `httpx` as a dependency. Not selected: see the reasons above.
- `aiohttp` or `httpx` as an optional extra, for example `boxfork[async]`. Not selected: see the reasons above.
- An async client that calls the sync client in threads. Not selected: a cancel does not stop the call.
- One client that is async, with a sync wrapper. Not selected: the sync client then needs an event loop in each call. It then cannot run in a program that has a running loop.

**Cost.**

- We keep an HTTP client. It does not do HTTP/2, a redirect or a second try.
- A call on a connection that the daemon closes at the same time fails with `DaemonUnreachable`. The client does not send it again, because a second create or a second command is not safe. The daemon closes a connection after 2 minutes without a request.
- An `AsyncToolkit` is not built. An async program uses `asyncio.to_thread` for the tool kit.
- The tests of the sync client also run against the async client, through a bridge in [sdk/python/tests/clients.py](../sdk/python/tests/clients.py). The bridge is test code that we must keep.

## 23. Releases on GitHub Releases and GHCR, attested with the artifact attestations of GitHub

**Context.** `make dist` builds the archives, the installer and their checksums, but no public address had them.
Thus the install in the guides needed a build first (issue [#27](https://github.com/mvplab-ai/boxfork/issues/27)).
A user must be able to make sure that a file is the file that the project built.
A checksum from the address of the file does not prove this. A person who can change the file can also change the checksum.

**Decision.**

- A tag `vMAJOR.MINOR.PATCH` on `main` starts [.github/workflows/release.yml](../.github/workflows/release.yml). [releasing.md](releasing.md) gives the steps.
- The files go to a GitHub Release of the tag: the two archives and `install.sh`, each with a `.sha256` file. Also `cloud-startup.sh`, `SHA256SUMS` and the attestation bundle.
  `cloud-startup.sh` has no `.sha256` file, because a user often changes it before use. `SHA256SUMS` has its checksum.
  From release 0.5.0, the release also has the client for macOS: see [decision 29](#29-the-client-for-macos-is-an-archive-in-the-release-with-an-installer-that-holds-the-checksums).
- The images go to GHCR as `ghcr.io/mvplab-ai/<name>:<version>`, for amd64 and arm64: `boxfork`, `boxfork-operator`, `boxfork-helper` and `boxfork-control`.
- Each file and each image gets a provenance attestation from [actions/attest-build-provenance](https://github.com/actions/attest-build-provenance).
  The attestation is signed keyless with Sigstore: the certificate names the workflow, the commit and the tag. It goes to the public transparency log.
- The workflow tests before it publishes. It runs `fast` and `e2e`, and it installs each archive on a runner of its chip type. It runs each image on amd64 and on arm64.
  After the publication, it installs the release with the command of the release notes, and it verifies one archive and one image.
- The workflow publishes the files and images that it tested: it pushes the image file that the build wrote, and it does not build again. The push keeps the digest of the file, and the workflow compares it with the digest that the build recorded.
- The jobs that publish run in the GitHub environment `release`, which only tags `v*` can deploy to.
- A dry run builds and tests the same files and publishes nothing.

**Reason.**

- GitHub Releases and GHCR are free for a public repository, and they need no service of our own. The address of a file is fixed by its tag.
- An attestation says more than a signature. It names the repository, the workflow, the commit and the run that built the file. A signature with `cosign sign-blob` says only that the workflow signed it.
- One action attests the files and the images. `cosign` needs a second tool in the workflow and a second set of steps for the images.
- A user verifies with one command, `gh attestation verify` with `--repo`, `--signer-workflow` and `--source-ref`. The command then accepts only an attestation from `release.yml`, in a run for the tag. With `--repo` only, it also accepts an attestation from a different workflow or branch of the repository. The bundle in the release is a Sigstore bundle, so other Sigstore tools such as `cosign` can also verify it.
- The release copy of `install.sh` contains the address of its own release. Thus `curl .../install.sh | sudo sh` installs the archive of the same version, and it gets the checksum over HTTPS from GitHub.

**Other choices.**

- `cosign sign-blob` with a `.sig` and a `.pem` for each file. Not selected: see the reasons above.
- A GPG key of the project. Not selected: a key is a secret that we must keep, turn over and publish. Keyless signing has no key to lose.
- Our own server for the files, behind boxfork.dev. Not selected: it is one more service to run, and it gives no more trust than GitHub.
- A default release address in `scripts/install.sh` itself. Not selected: the installer in the repository has no release of its own. Its tests require that it asks for `--from`. `make dist RELEASE=...` writes the address into the copy in the release.

**Cost.**

- The trust is in GitHub and in Sigstore. A user who does not trust GitHub must build from the source.
- A dry run does not sign, so the steps that push and attest run only for a real release. The dry run pushes each image to a registry on the runner with the same `skopeo copy`, but not to GHCR.
- Only `vMAJOR.MINOR.PATCH` is a release. A tag such as `v1.0.0-rc.1` stops the workflow. A pre-release needs a change to the workflow.
- The workflow also runs `fast` and `e2e` for the tag. Thus a release cannot be faster than `e2e`. A dry run took 6 minutes on 6 December 2026.

## 24. A terminal session is an exec of the engine on a terminal, over one upgraded connection with frames

**Context.** A client ran a command in a sandbox and read its output. Nobody typed to a program in one.
A person who debugs wants a shell prompt. A coding agent that a person talks to needs the same thing.

Decision 5 put a helper in each sandbox, and decision 13 keeps one connection for commands.
The first question was thus whether a session goes that way.

**Decision.**

- The daemon asks the engine for an exec: `Engine.ExecTTY` on a terminal, and `Engine.ExecPipes` without one.
  Both are in [internal/engine/engine.go](../internal/engine/engine.go). The program in the sandbox is the user's own, and the helper is not in the path.
- A session runs with a terminal in the sandbox or without one, as `ssh` does with and without `-t`.
  The field `tty` of the request says which; absent it is a terminal.
  The CLI asks for a terminal exactly when its own input is one, and `--tty` or `--no-tty` says it outright.
- The route is `POST /v1/sandboxes/{id}/shell`. It answers `101 Switching Protocols` with `Upgrade: boxfork-shell`, and the connection becomes a stream of frames in both directions.
  One frame is a type byte, the length of the payload as four bytes with the biggest byte first, and the payload.
  The types are data, resize, exit, error output and end of input.
  The error output is for a session without a terminal. The end of input is for both kinds of session.
- A request without the headers of the upgrade gets 400 with the code `upgrade_required`, and the daemon starts nothing.
- The CLI puts the terminal of the person in raw mode exactly when the program in the sandbox has a terminal.
  With `--no-tty` at a keyboard the line discipline stays, as `ssh -T` leaves it.
  Thus it echoes, `Enter` sends a newline, `Ctrl-D` ends the input and `Ctrl-C` ends the CLI.
  A first build took the line discipline away in both kinds of session.
  It left no key that ended the session at all.
- A session takes a lease on the sandbox, as a command does ([internal/sandbox/suspend.go](../internal/sandbox/suspend.go)).
  Thus it wakes a suspended sandbox, and it keeps the sandbox from a suspension while it is open.
  The idle time starts again when it ends.
  The timeout of the sandbox still ends it, and a kill or a reset ends it.
- A control service refused a session with the code `unsupported`, until decision 37. A cluster on Kubernetes refused one too, until decision 36.
  An engine says beforehand that it holds no session (`engine.NoSessions`), so a suspended sandbox is not woken only to be refused.

**Reason.**

- **Not the helper.** The helper runs a command and frames its two outputs. A terminal has neither: it joins the outputs into one stream, and it turns `Ctrl-C` into a signal for the program.
  A helper in the path must carry a terminal through its own protocol, which is the work the engine already does.
  The cost of the exec, about 10 ms, is nothing for a session that a person keeps open.
- **Frames, not raw bytes.** The connection carries more than the terminal. The size of the terminal goes up it, and the exit code of the program comes down it.
  A terminal gives no exit status of its own, so the daemon reads it from the engine and sends it as the last frame.
- **Two kinds of session, not one.** A terminal joins the two outputs, makes a signal from a key, and has a size.
  A person at a terminal needs all three. None of them fits a client whose own input is a pipe.
  The end of a pipe is the end of an input. A terminal has no input to close: the end of one there is a character.

  A first build pushed that character into the terminal, again and again, for a shell that was still starting.
  A command that ran longer than those tries never saw the end of its input.
  A character that arrived after the end of the session made a reset of the connection.

  So the end of the input is one frame in both kinds of session, and the client sends it once.
  Without a terminal the daemon closes the write half of its connection to the exec, and the program reads a real end of file.
  With a terminal the daemon writes the end-of-file character once.
  That is where the character belongs: the terminal of the sandbox is what reads it as the end of an input.
- **The two outputs apart, without a terminal.** The engine puts them on one stream with a header on each chunk, and the daemon keeps that one stream.
  `ExecStream.Next` gives one chunk at a time with the output it came from, and one reader of the daemon carries both.
  A program has two outputs. `boxfork shell --no-tty sbx -- make 2> errors.txt` must keep them apart, as `ssh` without `-t` does.

  Two streams were the first build, fed by a goroutine of the engine driver. That goroutine had no way out.
  A client that left while the program wrote to its error output stopped that write for good.
  The other stream then stayed open, and the session never ended.
  The program kept running in the sandbox, and the handler and the socket of the client leaked.

  One stream with one reader has no such state.
  A session that closes frees its reader, whichever output the program writes to.
- **The input is a stream with backpressure.** The daemon drops nothing of what a client types.
  One goroutine reads the frames and writes them to the program.
  A program that does not read its input thus stops the reading of the connection.
  The connection fills up and the client waits, as it does with `ssh`.

  A queue of one frame was the first build, and it dropped what did not fit.
  It lost about a third of a paste of one mebibyte.
  A script of 300 KB on a pipe hung, because the frames with `exit` were among those it dropped.

  The cost of the simpler design is accepted and documented.
  While a program reads none of its input, and its input buffer is full, a resize waits behind the unread input.
  A client that goes away is seen when the program next reads, writes or ends, or at the timeout of the sandbox.
- **One connection, not two.** Two connections need an identifier for the session, and rules for the one that breaks first.
  One connection ends in one way: the person goes, and the program in the sandbox goes with the terminal.
- **The lease.** The rules of a command are already in the lease. A session that holds one needs no new rule for suspend, for a kill or for a reset.
- **101, not a WebSocket.** A WebSocket needs its own handshake, its own frames and its own ping.
  The project has no dependency outside the standard library (decision 3), so we write and test that code ourselves.
  An upgrade to our own protocol is 50 lines on each side.

**Cost.**

- Only the standard input of the CLI chooses the kind of session.
  Where its outputs go does not, and neither does a command on its line.
  `ssh` chooses the other way for the second one: a command on its line gives a session without a terminal.
  Thus a person at a keyboard gives `--no-tty` to keep the two outputs of a program apart.
  The same line without the flag has a terminal, which joins the two outputs, and a file for the error output stays empty.
  The examples in [guide.md](guide.md) and [reference/cli.md](reference/cli.md) give the flag, and a check of [../scripts/proof/shell.sh](../scripts/proof/shell.sh) runs the one with the file.
- The route is the one route that is not a request and an answer. `curl` cannot drive it, and a proxy in front of the daemon must pass an upgrade through.
- The SDKs do not have it. A client in a different language must speak the frames.
- A control service did not carry it, until decision 37. Each other call there is one request and one answer, which the service forwards or reads whole.
- A session does not use the kept connection, so each session costs one exec of the engine.
- A client that goes away does not end the program by itself.
  The engine keeps the terminal of the exec open after the daemon closes its connection to it, so nothing in the sandbox sees a hangup.
  Thus the daemon gives each session a name in the variable `BOXFORK_SESSION` and sends `SIGHUP` to the processes that carry it.
  That command goes through the helper, which is what the helper is for: a command that runs and ends.
  It is best effort: a program that ignores `SIGHUP` stays until the sandbox goes.
- The helper does the hangup itself, with the command `guest hangup <NAME>=<value>`.
  A line of shell needs `tr` and `grep`, which an image does not have to have.
  The first build reported a hangup in such an image that it did not do.
  A sandbox with a helper of an earlier build still gets the line of shell.
- The hangup finds a process by the environment and not by a terminal, so it reaches more than the hangup of a real terminal does.
  A process that the session started under `setsid`, or in a pane of `tmux`, carries the mark and gets the signal.
- Each way out of a session must send the hangup, and not only the one where the client closes.
  These also do: a connection that cannot be handed over, an upgrade that cannot be sent, and the stop of the daemon.
  So does an engine that started the program and gave back no stream for it.
  So does an engine that gives no exit status for a program whose stream ended.
  A paused sandbox takes no command, so the hangup of one named session waits for the resume of that sandbox.
- The daemon hangs up only the sessions that it knows.
  It keeps the mark of each session in its state file. A start of the daemon sends the hangup to each mark that it finds there.
  So after a daemon that was killed, and not stopped, the program of a session that was open runs on only until the next start.
  The daemon never signals a job that a user left in the background of a session that ended cleanly.
  The mark of that session left the state file when its program ended.

  The mark goes into the state file before the daemon asks the engine to start the program, and not after the engine answers.
  Docker starts the program of an exec once it has sent the answer of the start.
  It does so also when its client is gone before it reads that answer.
  A test with gVisor measured this: an exec whose client closed right after it sent the start did not start in 3 of 3 tries.
  An exec whose client closed after the answer started in 3 of 3, 35 ms after the close.

  With the mark written after the answer, a daemon killed between the two left a program that no start ended.
  Such a program is the likely cause of one failure in CI of [scripts/proof/shell.sh](../scripts/proof/shell.sh).
  The check there kills the daemon under three sessions.
  A mark whose program did not start is taken out of the state file again.
  One limit is left: the start sends each hangup one time.
  A program that the engine starts later than that stays until the timeout of the sandbox.

  A search at the start was the first build: it sent one hangup for every process with a `BOXFORK_SESSION` in each running sandbox.
  It killed the background job of a session that ended cleanly, because such a job carries the mark for as long as it runs.
  That contradicts "sandboxes keep running" across a restart.
  A hangup of it that failed was kept for the next resume.
  That resume then ended a live session of the running daemon.

  One sandbox whose exec the engine did not start held the whole start of the daemon.
  The search also ran on Kubernetes, where no session can exist, at one exec for each running pod.
- A client that reads slowly keeps its output and its exit status. The daemon puts no deadline on what it writes to a client.
  TCP keep-alive on the connection is what finds a client that is really gone.
  Go puts it on each connection that it accepts, with 15 seconds of idle time, 15 seconds between the probes, and 9 probes.
  The connection of a session keeps it after the hijack.
  A deadline of 30 seconds on the exit frame was the first build, and `boxfork shell sbx | less` lost the status of its program to it.
- The cost of no deadline is the time that a client which is gone holds a session.
  It is 150 seconds with nothing left to send, and about 15 minutes while output waits for its acknowledgement.
  Linux sends no keep-alive probe in the second case. `net.ipv4.tcp_retries2` bounds the retransmission timer instead.
  `TCP_USER_TIMEOUT` for that case is not selected: it also ends the connection of a slow reader.
  [security.md](security.md) and [reference/http-api.md](reference/http-api.md) give the numbers.
- A daemon that stops ends the sessions it has and opens no new one: the route answers 503 with `daemon_stopping`.
  A client that is connected sees the session cut short, with no exit status, because the program did not end by itself.
  The hangups get five seconds, and the requests that are still running get five seconds after that.
  Thus a sandbox that answers slowly does not take the grace of the ordinary requests.
  `stopServing` in [../cmd/boxfork/main.go](../cmd/boxfork/main.go) has the two steps in that order.
  One context for both was the first build: its five seconds ran while the hangups used theirs, so a slow sandbox cut the requests short.
- The daemon registers a session under the lock that the stop takes for its list of open sessions.
  A session is thus refused or known, and the stop misses none.
  A first build read the state of the stop at the start of the request.
  It registered the session much later, after the engine started the program.
  A stop in that window took a list without that session, and nothing ended the program.
- The daemon ends the connection of a session in an order that is not a reset.
  It closes its write half first, and then reads away what the client still sends.
  A connection that is closed while input on it is unread is a reset on the other side.
  A reset drops the end of the output and the exit frame.
- A session that the sandbox ended gets no exit frame, and the daemon asks the engine for no status.
  A kill, a reset and the timeout of a sandbox end a session that way.
  The exec went with its container, and a status the engine still answers with is the status of the kill.
- The engine must give the terminal its size after the exec starts, not only in the exec.
  Docker with gVisor gave the terminal no size from the exec alone: `stty size` in the sandbox said `0 0`.
  So [internal/engine/docker.go](../internal/engine/docker.go) asks `POST /exec/{id}/resize` once the exec runs, as the engine's own client does.

**Other choices.**

- A session through the helper, as a new command of its protocol. Not selected: the helper then carries a terminal that the engine already carries.
  The protocol of the helper must also stay compatible (see [../CONTRIBUTING.md](../CONTRIBUTING.md#the-protocol-of-the-helper)).
- A WebSocket. Not selected: see the reason above.
- Two routes, one for each direction. Not selected: see the reason above.
- The frames of the helper, [internal/guest/proto.go](../internal/guest/proto.go), for the session as well. Not selected: those types mean standard output, standard error and a signal, which a terminal does not have. One name for one thing (decision 15).

## 25. One command puts an agent in a sandbox: a CLI feature, a snapshot as its cache, and the key only in the session

**Context.** A person who finds boxfork has a project and an agent, and no sandbox.
The parts of the work exist: create, a setup command, a snapshot, a file copy and a session (decision 24).
Nobody put them together, so the first steps of a new user were five commands and a page of documentation.

The question is where that one command belongs, and what it is permitted to keep.

**Decision.**

- `boxfork run` is a command of the CLI and not a route of the daemon.
  It is the calls that exist, in one order.
  These are the calls: create, the setup, the snapshot, the file copy, the session, and the copy back.
  [../cmd/boxfork/run.go](../cmd/boxfork/run.go) is the whole feature. The HTTP API does not change.
- A recipe is a preset of three flags: `--image`, `--setup` and the program on the line.
  The table `recipes` in that file is the whole list, and it has `claude` and `codex`.
  `--image` with `--setup` and a program is the same mechanism with no name.
- The snapshot of the setup is the cache.
  The first run of an image and a setup line installs the program and keeps the sandbox as a snapshot.
  Each run after it creates its sandbox from that snapshot.
  The metadata `boxfork.run.setup` holds a hash of the image and the setup line, and `boxfork.run.recipe` holds the name.
  The command finds the cache by that metadata and never by a name or an identifier.
  `--fresh` ignores the snapshot that is there and keeps a new one.
- A value of `--env` goes into the request that starts the program and into no other request.
  It is not in the create, not in the setup, and not in the snapshot or its metadata.
  It is not in the state file of the daemon, and not in the log of the daemon.
  Nothing of the environment of the person reaches the sandbox unless `--env` names it.
- The sandbox is kept when the program ends.
  The command asks the daemon whether the sandbox is there, and it then writes the identifier of the sandbox.
  It writes the command that gets the work and the command that removes it.
  A sandbox that is gone, or one whose timeout passed, gets two lines instead and no command.
  `--out` copies `/work` to a directory of the machine, and `--rm` removes the sandbox.
- A run that was given no `--timeout` asks for four hours.
  A daemon that permits less gives the most it permits, and the command says so in one line.
- One copy brings a directory of a sandbox to the machine, and `--out` and `boxfork cp` both use it.
  Each answer of the sandbox is the answer of an attacker.
  So the copy writes through `os.Root`, and it refuses each name that is not the name of one file.
  It makes directories and regular files only.
  The modes are boxfork's own, and the bounds are bounds of the whole tree.
  A git repository needs `--with-git`.
  [security.md](security.md#what-comes-back-from-a-sandbox-is-not-trusted) gives each guarantee and each gap.
- The command never destroys work.
  A program that does not end by itself, and a copy back that fails, keep the sandbox whatever `--rm` says.
  A copy that left something behind does the same, because that work is in the sandbox only.
  The end then prints the command that gets it, with `--with-git`.
- A run that fails before the program started leaves nothing.
  A session that the daemon refuses is such a failure: the program never started, so the sandbox goes.
  A run that fails after the setup keeps the snapshot of that setup, because the setup finished and the cache is whole.
- Each signal that ends the command runs the same clean-up.
  These are the signals: `SIGINT`, `SIGTERM`, `SIGHUP` and `SIGQUIT`.
  A signal during the session puts the terminal of the person back and lets the command write where the sandbox is.
  A second signal then ends the command at once, with a terminal and without one.
  The clean-up is the one part that no second signal cuts, because it is what removes the sandbox.
- A closed output does not end the command.
  The command ignores `SIGPIPE`, so a write with no reader fails and each way out of the run still runs.
  The cost is that a run whose output nobody reads goes on to its end, and writes that end to nobody.

**Reason.**

- **A CLI feature, not a route.** Each part of a run is a route that exists, and the daemon needs none of the new knowledge.
  The directory to copy, the variables to pass and the place for the work are all on the machine of the person.
  A route must carry the files of the project up to the daemon before it can do any of this.
  The daemon also stays one small binary with no new state (decision 3), and a control service forwards each call as it is.
  The cost is that each client must write the order for itself; the Python SDK can add it later.
- **A snapshot as the cache, not an image.** The daemon keeps snapshots already, and it starts a sandbox from one in 139 ms.
  An image of the agent needs a build tool, a registry and a name that two people can collide on.
  A snapshot needs none of these, and the person removes it with `boxfork rmsnapshot`.
- **The metadata, not a name.** A name in a shared space is a collision and a trust problem.
  A snapshot of somebody else with the right name becomes the program that runs.
  A hash of the image and the setup line is the identity of the cache.
  The person cannot set it by mistake.
- **The cache before the project.** The command takes the snapshot before it copies the directory.
  Each later run of the recipe starts from that snapshot, so work of one person in it goes to the next run.
  The order makes that impossible.
- **The key in the session only.** The three other places are each a place that outlives the run or that a second person reads.
  A snapshot is shared by every later run of the recipe.
  The state file stays after the sandbox goes, and the log of the daemon goes to the journal of the machine.
  A value of the session exists in the memory of the daemon, while the session runs, and in the environment of the program.
  The sandbox itself does not get the value, so a command that runs in the same sandbox later does not see it.
- **The sandbox is kept.** The work of an agent is in the sandbox, and the person is the one who decides what to do with it.
  A command that removes the sandbox by default loses an hour of work to a wrong flag.
  The cost is a sandbox that waits for its timeout, which the end message names.
- **One session for `shell` and for `run`.** The program of a run is a program that a person talks to.
  Each rule of a session is thus a rule of a run.
  These are the rules: the terminal, the raw mode, the size, the piped input and the exit status.
  `session` in [../cmd/boxfork/shell.go](../cmd/boxfork/shell.go) is that code, and both commands call it.

**Cost.**

- The copy is one request for each file, as `boxfork cp` is.
  A directory of 10000 files or of 1 GiB is thus refused before the first file goes, and the message names `--dir` and `--no-copy`.
  A directory of a million files is a message and not a wait.
- The command makes `/work` itself, and the helper makes the directories of each file that arrives.
  An empty directory below the project is thus not in the sandbox, and a project with no file in it still gets its `/work`.
- A symlink is not copied and not followed, inward and outward.
  The copy in opens each file through one handle on the project, so a link that arrives after the walk is refused as well.
  A project that needs a link does not work in the sandbox.
  The gain is that a link to a key of the person puts no key in the sandbox.
  The directory of the project itself is the one link that the command follows, one time, because the person named it.
- The command that the end prints is `boxfork cp`, and it needs nothing in the image.
  A `tar` of the sandbox through a pipe into the `tar` of the person is not offered.
  `tar` in the sandbox is whatever the program in it made.
  The `tar` of the person then makes the links and the named pipes that the copy leaves behind.
  A run with `--no-copy` and no `--out` has no `/work`, so its end offers `boxfork shell` in the place of that command.
  A run that gave `--out` has one, because the copy out read it.
- The timeout of a run is four hours, which is a second default for one thing (decision 15).
  The first default, 5 minutes, ends the session of an agent in the middle of the work.
  A command that asks a person to give `--timeout` each time is a command that loses work.
  The cost is one more number in the code, and a run that must ask twice where a daemon permits less.
- No entry whose name is `.git` or `HEAD` comes out of a sandbox without `--with-git`.
  A directory needs one of these two names for git to use it as a repository.
  `is_git_directory` in `setup.c` of git reads the `HEAD` of the directory itself, and each way in which git finds a repository calls it.
  A `commondir` file moves `objects` and `refs` to another directory, and nothing moves `HEAD`.
  This is git 2.50.1, and the source of git 2.51.0 holds the same rule.
  The gain is that a git command in a directory of the work finds no repository of the sandbox.
- A person who wants the history of the work must give `--with-git`, and then read `.git/config` and `.git/hooks`.
  The cost is a file of the project that is named `HEAD` or `head`.
  It stays in the sandbox, and the summary names it.
  A directory which holds `HEAD`, `objects` and `refs` stays behind whole, as one thing that the summary counts.
  A bare repository that the person gave as the project is one of those directories.
  [security.md](security.md#what-comes-back-from-a-sandbox-is-not-trusted) gives the two names and their limits.
- The copy out refuses more than it cleans.
  A file that grows while the copy runs stops the copy.
  Two names that differ only in case stop it as well, on a file system that ignores case.
  The message names the file, and what is on the disk stays.
- No field of `GET /v1/info` gives the longest life that a daemon permits.
  The command reads it out of the refusal of the daemon, which names it.
  A daemon whose message changes costs a run its four hours and nothing else.
- A control service, and a cluster on Kubernetes before 1.30, hold no session (decisions 24 and 32).
  The command learns this only when it opens the session, which is after the setup.
  It then removes the sandbox and the snapshot that it made and writes the refusal of the daemon.
  The CLI cannot know it beforehand: no field of `GET /v1/info` says it, and a request that asks is a request that starts a session.
- Each `--fresh` keeps one more snapshot. The run after it uses the newest, and the person removes the others.
- The recipes name a floating image tag and the newest version of a package.
  A run of a recipe is thus not the same two weeks later, and a registry that is down stops the first run of it.
  The second run of the same recipe needs no registry at all.

**Other choices.**

- A route `POST /v1/runs` in the daemon. Not selected: see the reason above.
- A tar of the project in one request, which a command in the sandbox then unpacks.
  Not selected: it needs `tar` in the image for the copy in, which is the one step that must work in each image.
  The file copy of the daemon needs nothing in the sandbox.
- A request that asks whether the address holds a session, before the setup.
  Not selected: the route that opens a session is the only answer.
  A request to it with an identifier that nobody has can reach a sandbox of somebody else.
  An answer in `GET /v1/info` is a change of the HTTP API, which this feature does not need (see [../CONTRIBUTING.md](../CONTRIBUTING.md#the-http-api)).
- The setup through a session, for an earlier refusal on a control service.
  Not selected: a session gives no streamed output of two kinds and no timeout of its own.
  `boxfork exec` shows a command and its status to the person already.
- `--out` by default, or `--rm` by default. Not selected: the first writes to the directory of the person without a word, and the second destroys the work.
- An image for each agent, built by the project. Not selected: a build tool, a registry and a release of each image, for what one setup line does.

## 26. A port bridge is an exec of the helper on one connection with raw bytes

**Context.** boxfork is a provider of OpenEnv for reinforcement learning.
An environment of OpenEnv is a container image that serves `reset`, `step` and `state` over HTTP and over a WebSocket on port 8000.
A trainer must reach that port.

Decision 5 says that the daemon opens no network connection into a sandbox.
Thus nothing outside a sandbox reached a port inside one.
Decision 24 made a terminal session, which is the closest relative: one exec of the engine over one upgraded connection.

**Decision.**

- The helper gets the command `guest bridge <port>`.
  It dials the sandbox's own loopback, `127.0.0.1` and then `::1`, and copies bytes both ways between that connection and its own input and output.
  It answers one line first, `OK` or `ERR <reason>`.
  `Version` of the helper is now 4.
- Only a port. The helper refuses an address. A client that names a host reaches whatever the sandbox reaches, with the API key alone.
- The daemon runs that command with `Engine.ExecPipes`, the exec without a terminal, and splices the exec's input and output to the connection of the client.
  A port bridge and a terminal session are the two kinds of session.
  Each is one exec, one lease on the sandbox, and one mark that the hangup ends it by.
  `Manager.openSession` in [../internal/sandbox/shell.go](../internal/sandbox/shell.go) is the part they share.
- The route is `POST /v1/sandboxes/{id}/ports/{port}`.
  It answers `101 Switching Protocols` with `Upgrade: boxfork-port`, and the connection then carries the bytes of the port in both directions.
- Raw bytes, with no frames.
- The daemon reads the answer line of the helper before it answers `101`.
  A port that nothing listens on is thus 502 with the code `port_closed`, before the upgrade.
  A sandbox with a helper of an earlier build is 409 with the code `helper_too_old`, which says to make the sandbox again.
  The daemon knows that build by the words `unknown command` on the error output of the helper.
  A helper that answers nothing for another reason gives 500, with its own failure in the message.
  A sandbox at its limit of processes is such a reason.
- **The way the connection ends says whether the answer is whole.**
  An ordinary end of the stream means that the program in the sandbox closed its side.
  A reset means that the bridge did not end on its own.
  Six ends give it: a kill, a reset, the timeout of the sandbox, a daemon that stopped, a cut stream.
  A helper that did not end with the status 0 is the sixth.
  The daemon sets `SetLinger(0)` on the connection it hands over and closes it for those ends.
- **The exit status of the helper decides between the two ends.**
  The helper ends with 0 only where the program in the sandbox closed its side of the connection to the port.
  A program that reset its connection gives another status, and so do a killed helper and a container that died.
  The record of the sandbox says nothing about those three: the daemon ended none of them.
  So the daemon reads the status, with a bound of 5 seconds, before it ends a bridge in the ordinary way.
  A status that does not arrive is a reset as well.
- **The helper reads a reset that its own write took as a reset.**
  The system gives the reset of a connection to the first call after it, and the reads after that get an ordinary end.
  So the helper's write of the client's bytes can take the reset of a program.
  Its read of the port then gets an ordinary end.
  A write that failed with `ECONNRESET` makes that end a cut.

  A reset that comes after the program closed its side fails a write with `EPIPE`, and that end stays the program's own.
  The state of the connection (`tcpstate.Reset`) says whether a reset came at all, so an ordinary end does not wait for that write.
- **Over HTTPS the goodbye of TLS is the mark of an ordinary end.**
  An ordinary end sends it, with `tls.Conn.CloseWrite`.
  A reset closes the connection under TLS and sends none: a close of the connection of TLS itself sends one first.
  So a TLS stream that ends with no goodbye in it is the reset.
  Both clients of Python read it as that.
- **What the client sends after the program closed its side is read away.**
  The daemon reads it and drops it until the client closes its own side or 10 seconds pass, as a terminal session does (decision 24).
  A close while input is unread is a reset on the other side.
  That reset drops the last of an answer that the client did not read yet.
- **The close of a client waits for the end of the bridge** ([#176](https://github.com/mvplab-ai/boxfork/issues/176)).
  `close()` of an SDK ends the input after the last byte, and reads and drops what the port sends.
  It waits a maximum of 2 seconds for the end of the bridge.
  A cut while the close waits is an error, and so is a program that does not close its side in time.
  Nothing then says that the bytes arrived.

  The other way loses bytes on Linux. A close with unread input is a reset there, and a reset drops the bytes that the system did not send yet.
  The daemon then reads a client that went away, and the program reads an ordinary end of a short input.
- **The end of an input goes under TLS, and the async client of Python has none.**
  A client of HTTPS shuts the write side of the socket under TLS down and reads on.
  TLS has no half-close of its own in the standard library of Python or of Go.
  The daemon reads the end of the stream under TLS as the end of an input, at a boundary of a record.
  The CLI, the Go client and the sync client of Python do this.
  `asyncio` gives no way to do it, so the async client of Python refuses the call over HTTPS.
  [reference/python-sdk.md](reference/python-sdk.md#the-end-of-an-input-over-https) gives that limit.
- The bridge follows the rules of a session.
  It wakes a suspended sandbox, and it keeps the sandbox from a suspension while it is open.
  The timeout of the sandbox ends it, and a kill or a reset ends it.
  One sandbox takes many bridges at the same time.
- A control service refused the route with the code `unsupported`, as it refused a terminal session, until decision 37. A cluster on Kubernetes refused it too, until decision 36.
- The CLI has `boxfork port-forward`. The Python SDK has `Sandbox.forward` and `Sandbox.open_port`, in both clients.

**Reason.**

- **The helper, not a port of the engine.** The engine can publish a port of a container to the host.
  That opens a port of the machine for each sandbox, which decision 5 keeps closed.
  It also needs the number of the port at the moment the container is created.
  The helper needs nothing of the kind: the bridge is one more exec, as every other operation is.
- **Raw bytes, not frames.** A terminal session carries more than the terminal: the size goes up it and the exit status comes down it, so it has frames.
  A bridge carries one thing, and there is no size and no status.
  A client of a port speaks HTTP, a WebSocket or a protocol of its own, so each byte must arrive as it is.
  Frames also make every client of the route write and read them, and a program that speaks HTTP alone cannot.
- **The answer line before the upgrade.** A port with nothing on it is the first mistake that a user makes: the program in the sandbox is not started yet.
  An answer with a code says that. A connection that is handed over and closed says nothing, and the client cannot tell it from a program that answered nothing.
- **One command of the helper, not the existing `dial`.** `guest dial` takes a host and a port, and it has no half-close.
  The network checks of Kubernetes use it, and the protocol of the helper must stay compatible (see [../CONTRIBUTING.md](../CONTRIBUTING.md#the-protocol-of-the-helper)).
- **No path for a helper of an earlier build.** The hangup of decision 24 has one, a line of shell.
  A bridge has nothing of the kind: `nc` and `socat` are not in an image, and a line of shell carries no bytes.
  So the answer says to make the sandbox again, which gives it the helper of this build.
- **A lease, not a rule of its own.** The rules of a command are already in the lease.
- **The local listener in the SDK, not in the daemon.** `Sandbox.forward` listens on 127.0.0.1 of the machine of the client.
  A listener in the daemon is a port of the host for each sandbox, which is what decision 5 refuses.

**Cost.**

- **Half-close in one direction only, in the end.** The end of the input of the client is the end of the input of the program in the sandbox.
  That program can still answer.
  The end of what the program sends ends the whole bridge, and with it the other direction.
  A program that closes its write side and reads on does not get what the client sends after that.
  A client that is gone is the reason: the daemon then has nothing to put the bytes of the port into.
- **A client that goes away is not seen at once.** A close and a half-close of a TCP connection are the same thing to the side that reads: both are the end of the stream.
  So the daemon reads the end of the client's input as the end of an input, and the bridge stays open for the answer.
  The daemon finds a client that is really gone when it next writes to it, which is the first thing the port sends after it.
  Where the port sends nothing, the timeout of the sandbox ends the bridge.
  Decision 24 records the same limit for a terminal session.
- **A connection of a client that breaks reaches the program in the sandbox as the end of its input.**
  The daemon closes its end of the stream of the helper for such a client.
  That close is the end of the helper's own input.
  The helper cannot tell it from a client that said that its input ended, because the hangup of the daemon comes after that close.
  So a program that reads its input to the end and then answers can answer a request that is cut short.
  A protocol with a length or a terminator of its own, as HTTP and a WebSocket have, does not have this limit.
- **A bridge of the async client of Python takes no connection of the set that decision 22 bounds.**
  It opens a connection of its own, so a bridge that lasts for hours starves no other call.
  The number of bridges is bounded by nothing but the limits of the machine.
- **The async client of Python ends no input over HTTPS.**
  `asyncio` holds records of TLS that the transport under its TLS layer did not get yet, and that layer writes no end of a stream.
  An end written on the transport under it cuts those records off, and the program reads an input that is not whole.
  So the call raises over HTTPS, and a forward of the async client does not pass the end of a local client's input on.
  The bridge stays open and loses no byte.
  A program that answers only at the end of its input needs the sync client over HTTPS.
- **A local client of the async forward that closes its connection over HTTPS is the same case.**
  `asyncio` reads a close and a half-close of a local client as one thing, so neither is passed on.
  The bridge, the helper and the lease then stay until the program closes its side or writes to that connection.
  A close of the forward and the timeout of the sandbox end it as well.
  A server of HTTP ends an idle connection after a few seconds, and a WebSocket ends with its handshake.
  So both of those end the bridge in normal use.
  [reference/python-sdk.md](reference/python-sdk.md#sandboxforward) gives the four ends.
- **The helper of a bridge needs the hangup.** The helper waits in its read of the port, so the end of the daemon's stream does not always end it.
  The daemon sends `SIGHUP` to the mark of the bridge, as it does for a terminal session.
- **TCP only.** A port of UDP is not reached. OpenEnv needs none.
- **One exec for each connection.** A trainer that opens one connection for each step pays one exec for each step, about 10 ms.
  A client that keeps its connection open pays it once.
- **The route is not a request and an answer.** `curl` cannot drive it, and a proxy in front of the daemon must pass an upgrade through.
  A control service cannot carry it.
- **A bridge of the Python SDK does not go through an HTTP proxy.** A proxy named for the address of the daemon is refused with a message that says so.
  The other calls of the SDK go through one.
- **Anybody with the API key reaches any loopback port of any sandbox.**
  [security.md](security.md#a-port-bridge) gives what that means.

**Other choices.**

- A port of the container, published by the engine. Not selected: see the reason above.
- Frames, as a terminal session has. Not selected: see the reason above.
- A WebSocket for the route. Not selected: the project has no dependency outside the standard library (decision 3), and the clients of a port speak their own protocol already.
- `guest dial` with a half-close added. Not selected: the protocol of the helper must stay compatible.
- A route for each byte, such as a request that sends and reads. Not selected: a port is a stream, and a request for each piece gives no order and no end of input.
- A listener in the daemon, as `docker run -p` makes one. Not selected: see the reason above.

## 27. A long task in steps is one call of the Python SDK, with the policy in one module

**Context.** A sandbox is made for short work. A task of hours loses its sandbox at a timeout, at a kill, or when its container stops.
Issue [#135](https://github.com/mvplab-ai/boxfork/issues/135) asks for a helper that does such a task in steps.
The helper saves the files after each step, and continues in a new sandbox after an end.
The pattern is in [the guide](guide.md#long-tasks-and-a-sandbox-that-ends-in-the-middle-of-one), and each user of it writes the same code.

The daemon keeps no record of an end and gives no reason for one ([#130](https://github.com/mvplab-ai/boxfork/issues/130)).

**Decision.**

- `boxfork.run_steps(steps, *, max_restarts=3, **options)` runs the steps in one sandbox and gives a `StepsResult`.
  `boxfork.aio.run_steps` is the same call for `asyncio`.
- `**options` goes to `Sandbox.create`, and the helper does not copy its parameters or its checks.
  The helper reads the options one time, because `volumes` takes an iterable that can give its items one time.
- The policy is in [sdk/python/src/boxfork/_api.py](../sdk/python/src/boxfork/_api.py): `StepPlan`, `sandbox_ended`, `probe_ended`, `restart_options`, `task_options` and `steps_mark`.
  It does no input or output, as decision 22 asks, so the two clients cannot drift apart. Each client keeps its own loop.
- A step is done when its files are saved. `StepPlan.step_done` holds the result and `StepPlan.step_saved` makes it final.
- A 404 is an end. No answer is not an end. For each other error the helper asks the sandbox to run `true`.
  A 404, or the code `internal`, for that command is an end. Each other answer is the error of the step for the caller.
  A control service answers 502 or 503 `cluster_unavailable` for a cluster that it cannot reach, and that is not an end.
- The helper kills the sandbox that ended before it starts the next one, so the daemon frees its hold on the snapshot at once.
- There is no snapshot after the last step. A snapshot goes as soon as nothing needs it.
- Each snapshot of one task carries the metadata `boxfork.run_steps` with the identifier of that task.
  The cleanup deletes each snapshot with that mark, and not only the ones whose identifier it read.
- `StepFailed` is a `CommandError`. `TooManyRestarts` and `LeftBehind` are `BoxforkError`.
  After a task that completed, `LeftBehind` is what a cleanup error gives the caller, and it holds the result.
  After a task that failed, the error of the task wins and `LeftBehind` is its context.
- The cleanup runs under `except BaseException`, and not in a `finally`, so `KeyboardInterrupt` and `CancelledError` clean up and then reach the caller.

**Reason.**

- One call takes the work of about 40 lines from each user, and the policy is difficult to get correct one time, not six.
- The daemon says little about an end, so the helper must ask the sandbox. Only the sandbox tells a dead sandbox from a command that failed.
- A step that is counted as done before its files are saved is not safe. The work of the whole task goes when the sandbox ends during the save.
  The daemon gives the engine 15 minutes for a save, so that window is not small.
- The helper learns the identifier of a snapshot from the answer of the save. The daemon finishes a save also when its caller hung up.
  So a mark is the only way for the helper to find a snapshot of an answer that it never read.
- A caller that gets a bare `APIError` in place of its results loses the work of a task of hours. A caller that gets no word of a leak pays for a sandbox and a snapshot that nobody looks for.
- `**options` keeps one set of checks for a sandbox. The daemon reports a mistake such as an image and a snapshot together.

**Other choices.**

- One loop that the two clients share, with a callback for each call. Not selected: the sync and the async call are not the same shape, and a shared loop in `_api.py` then does input and output.
- A record of the end in the daemon, which the helper reads. Not selected for this change: that is #130, and the helper must work with the daemon of today.
- A `temporary` snapshot that the daemon deletes on its own. Not selected: a fork uses that flag, and a snapshot of a long task must stay until the step after it completes.
- A step that takes the arguments of `commands.run`, such as `cwd` and `timeout`. Not selected now: `**options` belongs to `Sandbox.create`, so a step needs an argument of its own. Nothing asked for it.

**Cost.**

- The loop is in each client: 42 lines that are not blank, and 71 more in the four helpers beside it. A change of the sequence must go in two files, and the tests of both clients find a drift.
- One case can leave a snapshot with no error for the caller. That is an interrupt during a save, when the daemon records the snapshot after the cleanup read the list. The mark finds it.
  A second interrupt during the cleanup, and a cluster that does not answer the list, can leave something too. Each of those gives the caller `LeftBehind`.
- The helper reads the list of the snapshots one time for each task. On a host with many snapshots that answer is large.
  Behind a control service that list can leave a cluster out, and then the cleanup reports `LeftBehind` in place of a complete removal.
- A sandbox that runs and gives 500 `internal` two times in sequence costs one new sandbox. This is safe, because a step can run two times.

## 28. A third isolation mode: a sandbox is a folder and a Linux user, with no container

**Context.** Some services rent a container and not a machine.
Such a machine is a container of a cloud, a pod of Kubernetes without privileges, or a runner of a build service.
It cannot make new namespaces, so Docker and gVisor do not run in it, and boxfork had no mode for it.
Issue [#79](https://github.com/mvplab-ai/boxfork/issues/79) asks for a mode for those machines.
Issue [#78](https://github.com/mvplab-ai/boxfork/issues/78) asks for an engine that makes one container of the cloud for each sandbox, which is a different item.

**Decision.**

- `--isolation process` selects a third engine, [internal/engine/process](../internal/engine/process). `--isolation auto` never selects it.
- A sandbox is a folder and a Linux user of its own.
  Its programs are plain processes of the container that the daemon runs in.
- What keeps two sandboxes apart is the Linux user, Landlock, a seccomp filter, no new privileges, and the limits of processes and of open files.
  The launcher `guest confine` applies each one between the fork and the exec, and it execs nothing when one step fails.
- The launcher reads its spec from a pipe, and not from its command line.
- The seccomp filter permits only the sockets that Landlock governs: Unix sockets, `NETLINK_ROUTE`, and plain TCP.
  A sandbox with a network also gets UDP and the sockets of `ping`.
  The filter also refuses `clone` with a flag that makes a namespace, answers `clone3` with `ENOSYS`, and refuses each call of the x32 ABI.
- The engine answers the `Engine` interface of [internal/engine](../internal/engine).
  So the `Manager`, the API, the CLI, the SDKs and the protocol of the helper do not change, with the exceptions below.
  It also answers the new interface `engine.SnapshotCheck`: an engine that makes the copy itself says if a snapshot holds the files of a sandbox.
- A sandbox has no image. The only image is `process:local`, and the daemon refuses another one with `unsupported`.
  It also refuses `--default-image` with the mode.
- The daemon refuses `cpus` and `memory_mb` in a create and in a pool, and a sandbox reports 0 for both, which means no limit.
- Paths are real paths. The home and the working directory of a sandbox are its folder, under the data directory.
  A snapshot is a copy of that folder, and a fork and a reset copy it back.
  A volume is a folder of the machine, which a sandbox reaches at the path of the mount through a link.
- A sandbox writes only in its folder and its writable volumes. Each sandbox, in each mode, reports `workdir`, the directory where a command starts.
  The daemon refuses a file request that writes outside those paths, and the message names the folder.
  `boxfork run` copies a project into `/work`, so the CLI refused it against a daemon of this mode until decision 40.
- Each sandbox gets a range of TCP ports of its own, and `BOXFORK_PORT`, `BOXFORK_PORT_MIN` and `BOXFORK_PORT_MAX` give it.
  A sandbox without a network connects to no TCP port at all.
- The daemon needs root in its container, Landlock that the kernel enforces, a seccomp filter and `/proc`.
  Without one of them it refuses the mode and says what is missing.
- The daemon refuses `--docker-host`, `--dns`, `--block-metadata require`, `--gpu-check require` and `--gpu-driver cdi` with the mode.
- Each process of a sandbox is a child of the daemon, in a session of its own.
  So the sandboxes outlive a restart and a crash of the daemon.
  The daemon writes the folder, the user and the first process of each sandbox to disk.
  At its next start it finds each sandbox again, and it drops one whose processes are gone.
- The daemon measures what the Landlock of the kernel really enforces, and reports it in `boxfork info` and `GET /v1/info`.

**Reason.**

- boxfork then runs where it ran on no machine before, and the mode has no code for one cloud.
- A Linux user is a boundary that such a container keeps. The kernel refuses a read of the files, a signal and a read of the environment of another user.
- The command line of a process is not such a boundary: each user reads it. So the spec of the launcher, with the environment of the sandbox, is never on one.
- Landlock governs plain TCP and nothing else. A sandbox that makes a socket of UDP, SCTP or multipath TCP is not held to its ports.
  So the filter reads the arguments of `socket`, and a range of ports then means something.
- A rule of Landlock names a port and no address.
  So a rule that lets a sandbox without a network connect to its own ports is a rule for those ports on each host.
- Landlock and a seccomp filter need no privilege and no new namespace, so they work in a container with the default rights of Docker.
- The `Engine` interface is the smallest seam for a mode of this size. Nothing above it knows that a sandbox is not a container.
- A snapshot of this engine is a copy that the daemon makes, so the daemon knows the answer about snapshots.
  It needs no trial sandboxes at its start.
- A kernel can report a Landlock ABI, take the rules without a word, and hold nothing to them.
  So the answer in `boxfork info` is a measurement, and not a number that was read off the ABI.

**Other choices.**

- One container of the cloud for each sandbox. Not selected here: that needs the API of one cloud, and this mode needs none. It stays as issue [#78](https://github.com/mvplab-ai/boxfork/issues/78).
- The name `trusted`. Not selected: issue [#16](https://github.com/mvplab-ai/boxfork/issues/16) uses that word for a plain container on a host that permits it.
- A user namespace for each sandbox. Not selected: such a container cannot make one, which is the reason for the mode.
- Landlock ABI 6, which scopes abstract Unix sockets. Not selected: with that scope the daemon cannot end what a terminal session left running.
- Limits on memory and on CPU through control groups. Not selected: the control groups of such a container are read-only.
- The spec of the launcher in its own environment. Not selected: a pipe that the launcher closes before the exec leaves nothing of the spec in `/proc`.
- A sandbox without a network that connects to its own ports. Not selected: that rule reaches the same ports on each other host.
- A mode that `auto` selects where gVisor and a container fail. Not selected: a weaker boundary must be a choice of the operator.

**Cost.**

- The mode is for your own code. Each sandbox calls the kernel of the machine directly.
  A defect in that kernel is a way out of the sandbox.
  The page [security.md](security.md#the-process-isolation-mode) gives the full list of what the mode does not protect.
- One sandbox can take the memory and the CPU of all the others, because there is no limit on either.
- All sandboxes share one network and the list of processes, so one sandbox sees that the others exist.
  From release 0.4.1, Landlock lets a sandbox open the device files of its own GPUs and of no other GPU.
  All GPU sandboxes share the control files of the driver.
- An operator puts what a sandbox needs in the container that the daemon runs in, because a sandbox has no image of its own.
- The engine is Linux and `amd64` or `arm64` only. A build for another system gets a stub that refuses the mode.
- A sandbox reads the command line of each process of the machine, also the arguments of the programs of the other sandboxes.
- The UDP ports of a sandbox with a network are not held to a range.
- The programs of a sandbox without a network talk to each other over Unix sockets, and not over TCP on the loopback.
- A program in a sandbox without a network cannot listen on port 0.
  In a sandbox with a network it can, and the kernel picks a port that no sandbox has. The port bridge does not reach that port.
- Where the kernel does not govern TCP ports, two sandboxes are not held to their own ranges.
  The daemon then refuses a sandbox without a network.
  On the kernel of this build the daemon measures that Landlock governs them.
  [security.md](security.md#whether-the-kernel-holds-a-sandbox-to-its-own-ports) gives that measurement.

## 29. The client for macOS is an archive in the release, with an installer that holds the checksums

**Context.** A usual setup is a coding agent on a Mac, with the daemon on a Linux machine. The agent starts `boxfork mcp` on the Mac.
Until release 0.4.1, a release had the program for Linux only. On a Mac, the CLI and `boxfork mcp` needed a build from the source with Go (issue [#150](https://github.com/mvplab-ai/boxfork/issues/150)).

**Decision.**

- `make dist` builds the same program for `darwin/arm64` and `darwin/amd64`, as `boxfork-darwin-<chip>.tar.gz`, in the form of the Linux archives. The program holds the helpers, as on Linux.
- `boxfork serve` on a Mac stays as it was: the daemon runs each sandbox as a plain container, for development. No check of the system stops it.
- The release has `install-client.sh`. `make dist` writes the address of the release and the checksums of the two archives for macOS into it.
  The script installs an archive only if its SHA-256 is one of those checksums, or the value of `--sha256`.
- The script puts the program in `~/.local/bin` by default, without `sudo`. It writes the steps before it does them. It changes no file of the shell. If the folder is not on the `PATH`, it gives the command that adds it.
- The release workflow installs each archive with that script on a GitHub runner with macOS of its chip type. `boxfork version` and `boxfork mcp` must answer before a publication.
  After the publication, the workflow installs the client from the release on the same two runners.

**Reason.**

- The checksums in the script work as `cloud-startup.sh` does. A person who can change the archives at the address of the release cannot make the script install them.
  The download of the script itself over HTTPS is the one place of trust, as for `install.sh`.
- `~/.local/bin` needs no `sudo`, and the native installer of Claude Code also uses it. On a Mac with Claude Code, it is often on the `PATH` already.
  `/usr/local/bin` needs `sudo` on a Mac with an Apple chip. `/opt/homebrew/bin` is the folder of Homebrew, and a file there that Homebrew did not install is a surprise for its user.
- A script that edits the files of the shell changes the machine of the person in a place that they do not expect. One printed command does the same work, and the person sees it.
- The issue said that `boxfork serve` must refuse on macOS. Not selected: a daemon on a Mac is a documented path for development, and the same program from the source runs it today.
- The check on a Mac sends `initialize` and `tools/list` to `boxfork mcp`. A run of `--help` does not show that the program serves MCP.

**Other choices.**

- Plain commands in the documentation: `curl`, `shasum`, `tar` and `mv`. Not selected: more steps, and a person can skip the check of the checksum.
- A formula for Homebrew. Not selected for now: it is a second step of issue #150.
- A signature of Apple and notarization. Not selected: they need a paid account of the Apple Developer Program and a secret in the workflow.
- A universal program for both chip types. Not selected: twice the size for each person, and the Linux archives have one program for one chip type.
- A client without `serve`. Not selected: it needs a second build of the program, and it takes the daemon for development away from the Mac.

**Cost.**

- The program has no signature of Apple. A browser puts the quarantine mark on a downloaded archive, and macOS can refuse to open a program from it.
  [Install the client on a Mac](install.md#install-the-client-on-a-mac) gives the steps for this case.
- The archive for an Intel chip is proven on a Mac only while GitHub has macOS runners with an Intel chip.
- A release has two more archives, and the release workflow needs two macOS runners before and two after the publication.

## 30. The TypeScript SDK refuses a proxy for a local daemon and names the line that goes around it

**Context.** Bun sends each request of `fetch` through the proxy that `http_proxy` or `HTTP_PROXY` names. Node does the same with `NODE_USE_ENV_PROXY=1`.
Neither runtime has a setting that sends one request around the proxy. Thus the proxy gets the API key of a daemon on the same machine (issue [#64](https://github.com/mvplab-ai/boxfork/issues/64)).
Before this decision, the SDK refused to send, and its error gave a general example of `NO_PROXY`.

**Decision.**

- For a daemon at `localhost`, `127.0.0.1` or `[::1]`, the SDK continues to send nothing when the runtime uses a proxy. It throws `BoxforkError`.
- The error gives the exact line to start the program with, with the host of the daemon in it, for example `NO_PROXY=127.0.0.1`.
- If `NO_PROXY` or `no_proxy` has a value that does not list the host, the line keeps that value and adds the host at its end.
  The runtimes go around the proxy only when each of the two variables with a value lists the host.
- The SDK does not get a connection of its own.

**Reason.**

- The refusal keeps the API key from the proxy in each case, and it is safe by default.
- A connection of its own needs an HTTP client on `node:net`: TLS, chunked bodies, streams and the upgraded connections of the port bridge.
  That is much code to keep correct for one runtime and one setting.
- The step for the person is one line, and the error gives that line. The person does not need the README.

**Other choices.**

- A connection of its own on `node:net` or `node:http`, with no proxy. Not selected, for the reasons above.
- Send the request through the proxy. Not selected: the proxy gets the API key.

**Cost.**

- Under Bun with a proxy in the environment, a program must start with the line before it can use a local daemon.
- The SDK has its own model of the rules of `NO_PROXY` in Bun and Node. An entry is the host, the host and the port, or `*`.
  We measured these rules on Bun 1.3.11 and Node 26.14.0. Bun does not accept `::1` for the host `[::1]`, and Node accepts both.
  If a runtime changes its rules, the model and the runtime can disagree.
- [sdk/typescript/src/http.ts](../sdk/typescript/src/http.ts) has the check. The tests start a program under Bun and under Node with the line of the error, and the program must reach the daemon directly.

## 31. The TypeScript SDK sends a request that changes something on a connection of its own under Bun

**Context.** Bun sends a request again when the kept connection that it took for the request closes before the answer (issue [#168](https://github.com/mvplab-ai/boxfork/issues/168)).
Thus the daemon can get a command, run it, lose the connection, and then get the same command again. The caller gets no error.
We measured this on macOS (arm64) with a server that counts each request and then closes the connection with no answer:

| Case | Bun 1.3.11 | Node 26.14.0 |
|---|---|---|
| A request on a new connection | One time | One time |
| A request on a kept connection | Two times: on the kept connection, then on a new connection | One time |
| A request when the runtime keeps N connections to the server | N + 1 times: on each kept connection, then on a new connection | One time |
| A request with `keepalive: false`, when a kept connection is free | One time, on a new connection | One time, on the kept connection |
| A request with the header `Connection: close`, on a kept connection | Two times | One time |
| A request with a body that is a stream, on a kept connection | One time with its body. Then the head again with no body, and the `fetch` does not end. | One time |

The results are the same for `GET`, `POST`, `PUT`, `PATCH` and `DELETE`, with and without a body, and over HTTP and HTTPS.
They are also the same when the server closes the connection and when it resets the connection.
The source of Bun 1.3.11 gives the reason. When Bun takes a kept connection for a request, it marks the request for one more try (`allow_retry` in `src/http/HTTPContext.zig`).

**Decision.**

- Each request of the SDK with a method other than `GET` and `HEAD` goes with the option `keepalive: false` of `fetch`.
  Bun then takes no kept connection for the request, and keeps no connection after it.
- A `GET` uses the kept connections of the runtime, as before.
- When the connection of such a request closes before the answer, the SDK throws `DaemonUnreachable`.
  The message says that the connection was lost and that the daemon can have done the request.
- If `fetch` failed before the request left the machine, the message says that the request did not reach the daemon. Examples are a refused connection, an unknown host and a failed TLS handshake.

**Reason.**

- The option is the smallest change at the root. Bun does not send a request again on a new connection, and Node never sends a request again.
- The source of Bun has no other setting that stops the second try and keeps the kept connection.
  The header `Connection: close` is too late: Bun reads it after it took the kept connection.
- A `GET` changes nothing. A second copy of it does no harm, so it keeps its kept connection.
- The daemon and the HTTP API stay as they are.

**Other choices.**

- A mark on each request, so that the daemon answers a second copy with the result of the first. Not selected: it changes the daemon and the API, and the option of `fetch` is sufficient.
- No kept connection for all requests. Not selected: a `GET` does not need it.
- A body that is a stream, which a runtime cannot send again. Not selected: Bun sends the head again with no body, and the `fetch` does not end.

**Cost.**

- Under Bun, each request that changes something opens a new connection. Over HTTPS it also does a TLS handshake.
  We sent 400 small `POST` requests to an HTTPS server on the same Mac.
  The median time was 0.31 ms on a new connection and 0.04 ms on a kept connection.
- When the connection of such a request is lost, the SDK cannot know if the daemon did the request. The caller must look at the state.
- The rule depends on how a runtime reads `keepalive: false`. Another version of Bun or Node can read it differently.
  The test [once.test.ts](../sdk/typescript/test/once.test.ts) runs under Bun and under Node, and it fails if a request comes two times.
- The Python SDK needs no change. Its sync client opens a connection for each request, and its async client sends each request one time.
  A test in [test_async.py](../sdk/python/tests/test_async.py) holds both clients.

## 32. An MCP session keeps to its own sandboxes, with its name in their metadata

**Context.** One API key opens each sandbox of a daemon (decision 9). Before this record, `boxfork mcp` let an agent list, use and kill each sandbox of its daemon.
Thus two agents on one daemon can destroy the work of each other by accident (issue [#61](https://github.com/mvplab-ai/boxfork/issues/61)).
The issue gave three choices: no change, a rule in the session, or a wait for more than one key (issue [#39](https://github.com/mvplab-ai/boxfork/issues/39)). The maintainer selected the rule in the session.

A coding agent starts `boxfork mcp` when its session starts, and again when it restarts. A session that knows only what its process made loses its sandboxes at each restart.

**Decision.**

- A session shows and accepts only its own sandboxes and snapshots. A call that names a different one gets the answer for one that does not exist, word for word.
  `sandbox_list` shows only the sandboxes of the session. `gpu_list` says `a sandbox of another session` in the place of a different identifier.
- The session puts its name in the metadata of each sandbox and snapshot that it makes: `boxfork.session`. The session sandbox also gets `boxfork.session_sandbox`.
  A sandbox or a snapshot with the name is of the session. The tools `sandbox_create`, `sandbox_snapshot` and `sandbox_fork` take `metadata` for this. No input schema shows it to a model.
- `--session <name>` or `BOXFORK_SESSION` gives the name. A session with a name takes back the session sandbox, the other sandboxes and the snapshots of an earlier session with that name.
  It does not kill its sandboxes at its end: they expire when the idle time passes with no use. `--keep=false` kills them all the same.
- Without a name, the session makes a random name. It kills its sandboxes at its end, as before.
- `--all-sandboxes` gives the agent all sandboxes of the daemon. A person who gives the agent one sandbox creates it with the metadata `boxfork.session` set to the session name.
- The tool kits of the Python SDK and of the TypeScript SDK apply the same rules, with the same keys and texts.
- A daemon of 0.4.1 or earlier refuses `metadata`. `GET /v1/tools` of a newer daemon gives `takes_metadata`, and the session reads it one time before its first create, fork or snapshot.
  Without it, the session sends no mark and knows its own from the identifiers that its calls gave back. The rule and the limit of GPUs still apply.
  A session with a name then writes one warning, and kills its sandboxes at its end unless `--keep` is given.

**Reason.**

- The metadata survives a restart of the agent, of `boxfork mcp` and of the daemon: the daemon keeps it in its state file. The daemon needs no change and knows nothing of sessions.
  `boxfork ls --json` shows the name of the session of each sandbox.
- The same answer as for an identifier that does not exist tells a session nothing of what other sessions have.
- A session with a name is one that a later session continues. If it killed its sandboxes at its end, a restart of the agent after a clean exit found nothing.
  Two agents with the same name share their sandboxes, and the end of one must not destroy the work of the other.
- A random name for a session without one keeps the old lifetime: the sandboxes end with the session. Nobody can give a name that is the same by accident.
- A model has no use for `metadata`. An argument in the schema is one more thing for the model to get wrong.
- The mark on a sandbox is also the way to hand one sandbox to an agent. It needs no new flag.
- `llms.txt` and the skill told an agent not to touch a sandbox that it did not create. The session now holds that rule itself.
- A client of a new release must work with a daemon of an earlier release (`AGENTS.md`). The client for macOS is installed apart from the daemon, so the two are often of different releases.
  The daemon says what its tools take, so the session reads no text of an error. The version in `GET /v1/info` is not enough: a build from the source gives `dev`.
- With a daemon of 0.4.1, a session with a name that left its sandboxes left them for nobody, because no later session can find them.
  Thus it kills them, as a session without a name does.

**Other choices.**

- The sandboxes of a session end with the session, with no name. Not selected: an agent that restarts loses its work.
- On a daemon of 0.4.1, read the refusal `invalid_request` with the field `metadata`, and send the call again without it. Not selected: the session must then read the text of an error, and each first call is sent two times.
- A list of sandboxes in a file on the machine of the agent. Not selected: an agent on a different machine does not find it, and the file can go out of step with the daemon.
- A rule in the daemon, with a session field in each request. Not selected: the maintainer put the change in the session, and keys of their own are issue #39.
- A flag that names single sandboxes for the agent. Not selected: the metadata does the same, and a person with the SDK or the HTTP API can set it.

**Cost.**

- The rule is not a wall. A program with the key, or an agent that reads the key, reaches each sandbox through the HTTP API. The metadata is not signed: a client with the key can put any name on a sandbox.
- On a daemon of 0.4.1 or earlier, a session with a name cannot find its sandboxes after a restart. A client for macOS can be newer than the daemon that it uses.
- A session of 0.4.1 or earlier applies no rule on a newer daemon. Its agent sees and uses all sandboxes.
- A session with a name leaves its sandboxes until they expire. A person who wants them gone at the end gives `--keep=false`.
- Each call that names a sandbox or a snapshot that the session does not know costs one more request to the daemon.
- `boxfork create` and `boxfork snapshot` of the CLI have no metadata flag. A person who hands a sandbox to an agent uses an SDK or the HTTP API.

## 33. A limit of GPUs for one session, in which a suspended sandbox keeps its share

**Context.** `boxfork mcp --max-sandboxes` limits the sandboxes of a session, but nothing limited its GPUs. One agent can take all GPUs of a host, and the other agents then get none (issue [#60](https://github.com/mvplab-ai/boxfork/issues/60)).
A suspended sandbox frees its GPUs (decision 6 and [suspend.go](../internal/sandbox/suspend.go)). Its next command takes GPUs again, inside that call.

**Decision.**

- `boxfork mcp --max-gpus <n>` limits the GPUs that the sandboxes of the session hold at one time. The tool kits have `max_gpus` and `maxGPUs`. The default is 0: no limit.
- The session counts the GPUs of a create or a fork before it sends the call. A copy without `gpu` counts the GPUs of its original.
- A call above the limit gets `limit_reached`, with the limit, the GPUs that the session holds and the sandboxes that hold them.
- A kill gives the GPUs back. Before a refusal, the session asks the daemon if each sandbox that holds GPUs still exists.
- A suspended sandbox keeps its GPUs in the count of the session.

**Reason.**

- The default of 0 is the issue's, and it keeps what an agent can do today. Most hosts have one GPU, and there a limit changes nothing.
  A default of 1 stops a single agent that uses more GPUs on purpose. The administrator who shares a host with many GPUs sets the limit.
- The session cannot see a wake coming: the daemon wakes the sandbox inside an ordinary command or file operation. A session that gave the share of a suspended sandbox to a new sandbox can then go above the limit on the next command.
  With its share kept, a wake never takes the session above the limit. The GPU itself is free for other clients while the sandbox is suspended.
- The count before the call is what the issue asked for. A count after the call cannot refuse.

**Other choices.**

- A suspended sandbox frees its share, and the session refuses a call that wakes one above the limit. Not selected: the session must ask the daemon for the state before each call.
  Also, the sweep can suspend the sandbox between the question and the call.
- A limit of GPUs in the daemon for each key. Not selected: the daemon has one key (decision 9).

**Cost.**

- With a suspended GPU sandbox, a session can be at its limit while it holds no GPU. The model must kill the suspended sandbox to start a different GPU sandbox. The refusal names the sandboxes that hold the GPUs.
- A suspended sandbox shows no GPUs. Thus a session that takes back a suspended sandbox from an earlier session counts 0 GPUs for it until it holds GPUs again.
- The limit is for one session. Many sessions together can still take all GPUs.

## 34. A trusted level of one sandbox: a plain container without gVisor, which the administrator must permit

**Context.** Some programs do not run under gVisor, or run too slowly there.
A simulator that draws with the GPU is an example, and so is a program that needs a system call that gVisor does not have.
For your own code a plain container is sufficient, but the default must stay gVisor.
Issue [#16](https://github.com/mvplab-ai/boxfork/issues/16) asks for such a level, and its design was accepted on 6 December 2026.

**Decision.**

- `trusted` is the level of one sandbox, and not a mode of the daemon. A create, a fork and a pool ask for it with the field `isolation`.
  The other sandboxes of the daemon keep its isolation.
- The level is off by default. The daemon refuses it with 403 and the new code `not_permitted` unless its administrator started it with `--allow-trusted`.
  The message names the flag.
- A trusted sandbox is a plain container under the default runtime of the engine, for example `runc`, and never under `runsc`.
  `boot` reads the runtime back from the engine, as it does for gVisor.
- A trusted sandbox drops all Linux capabilities. It keeps `no-new-privileges`, the default seccomp profile of the engine, the limits and the network rules of each sandbox.
- A trusted sandbox starts only from an image, or from a snapshot of a trusted sandbox. Each snapshot keeps the level of its sandbox.
  A sandbox under gVisor can start from a trusted snapshot.
- A fork keeps the level of its original unless the request names one. A reset keeps the level of the sandbox. A pool keeps sandboxes of one level.
- After a restart without the flag, the trusted sandboxes that exist stay, in the containers that they have.
  The daemon makes no new container without gVisor. It refuses a reset, a wake, a fork that keeps the level and the fill of a trusted pool.
- A model can ask for the level through the tools, on a daemon that permits it. The argument of `sandbox_create` says what the level gives up and when not to ask for it.
- The process isolation mode and the API service on Kubernetes have no trusted level. They answer a request for it with 501 `unsupported`.
- `GET /v1/info` reports `allow_trusted`, and each list reports the level of each sandbox, snapshot and pool.

**Reason.**

- A level of one sandbox keeps the rest of the daemon under gVisor. A mode of the whole daemon makes each sandbox weaker for one program.
- A wrong default is the worst failure of a security setting. Thus the daemon refuses the level, and only the person who starts the daemon can change that.
  The answer 403 tells a client that the daemon can do it but is not permitted to, which 501 does not say.
- Under gVisor a capability is one of the kernel of gVisor. In a plain container it is one of the host kernel.
  So the trusted sandbox gets none, and the attack surface of the host kernel is smaller.
- Code under gVisor can write a file that attacks a kernel. Under gVisor that file reaches the kernel of gVisor, and in a trusted sandbox it reaches the host kernel.
  So a trusted sandbox does not start from the files of a sandbox of another level.
- A kill of a sandbox deletes work that nobody can get back. So a restart without the flag keeps the trusted sandboxes, and a person decides to kill them.
  The daemon still makes no new container without gVisor, so the restart takes the permission away for each new container.
- A model must be able to use the level where the person permits it, or the person cannot give the model a simulator.
  The issue asks for this.

**Other choices.**

- A mode of the whole daemon, as `--isolation container`. Not selected: each sandbox then loses gVisor, also those that do not need to.
- The answer 501 `unsupported` for a level that the administrator did not permit. Not selected: the host can do it, and a client must know that a person can permit it.
- The default capabilities of Docker in a trusted sandbox. Not selected: they are capabilities of the host kernel, and a program for which the level is meant needs none of them.
- A trusted sandbox from any snapshot. Not selected: for the reason above.
- A removal of the trusted sandboxes at a restart without the flag. Not selected: it deletes work, and the decision is one for a person.
- A permission for each API key or each model. Not selected: the daemon has one API key (decision 9).
- The level on Kubernetes. Not in this step: a pod of a sandbox has one RuntimeClass, and nothing decided what a trusted one is.
- Models that cannot ask for the level. Not selected: the issue asks that a model can.

**Cost.**

- A trusted sandbox is not a safe wall against hostile code. A defect in the host kernel lets its code take over the machine, each other sandbox and the daemon.
- The permission is for the whole daemon. Each holder of the API key and each model that a client gives the tools can ask for a trusted sandbox.
  An administrator who permits the level for one program permits it for all of them.
- Root in a trusted sandbox cannot give a file to another user, and cannot change to another user. `apt-get` does not work, and the packages must be in the image.
  The helper cannot give a new volume to the user of the image. Thus an image that does not run as root cannot write to a new volume.
- A trusted sandbox cannot start from the snapshot of a sandbox under gVisor, also where a person knows that the files are safe.
- After a restart without the flag, a trusted sandbox keeps its exposure until a person kills it. A suspended one stays suspended and cannot wake.
- A volume carries files from a sandbox under gVisor to a trusted sandbox. The daemon keeps no record of who wrote a file in a volume.
- Kubernetes has no trusted level. Podman, `crun` and a GPU in a trusted sandbox are not proven.

Source: `level`, `startsFrom`, `trustedRefused` and `boot` in [internal/sandbox/manager.go](../internal/sandbox/manager.go), `DetectTrusted` in the same file. [security.md](security.md#the-trusted-level-of-one-sandbox) gives the threat model.

## 35. A sandbox keeps its isolation: the daemon gives it no container of another isolation

**Context.** The daemon can start again in another mode, by its administrator or because `--isolation auto` falls back to plain containers.
Before this decision, `boot` made each new container under the runtime that the daemon had at that time.
The record of the sandbox kept its old isolation.
A sandbox made under gVisor and woken or reset after a start with `--isolation container` then ran in a plain container and still reported `gvisor`.
A review found this on 13 December 2026, as issue [#169](https://github.com/mvplab-ai/boxfork/issues/169).

**Decision.**

- The isolation of a sandbox never changes, and each container that the daemon gives it has that isolation.
- `boot` refuses a new container for a sandbox of another isolation than the daemon has now.
  It also refuses one for a trusted sandbox where the level is not permitted.
  A reset gets 409 `sandbox_stuck` and keeps the container. A wake gets 409 `sandbox_stuck`, and the sandbox stays suspended with its files.
  The message names the mode that the daemon must have again.
- A pool gives a container only to a sandbox of the same isolation. A pool of the isolation of the daemon makes sandboxes in the mode that the daemon has now.
- The daemon does not suspend a sandbox that cannot wake.
- This applies in the two directions: from gVisor to plain containers, and from plain containers to gVisor.

**Reason.**

- What a sandbox reports must be what it runs under. A client and a model decide what code to run from that report.
- A sandbox under gVisor that gets a plain container loses its wall without a word.
- A sandbox of the isolation `container` that gets gVisor can stop to work, because its code can need what gVisor does not have. A silent change of its isolation is also a change that no client asked for.

**Other choices.**

- Give a sandbox of the isolation `container` a container under gVisor, and report `gvisor` from then on. Not selected: the isolation of a sandbox then changes without a request, and its code can stop to work.
- Remove the sandboxes of another mode at the start. Not selected: a removal deletes work (decision 34).

**Cost.**

- After a change of mode, a sandbox of the earlier mode cannot be reset or woken until the daemon has that mode again. A person must start the daemon in that mode, or kill the sandbox.

Source: `containerRefused`, `levelOf` and `boot` in [internal/sandbox/manager.go](../internal/sandbox/manager.go), `poolLike` in [internal/sandbox/pool.go](../internal/sandbox/pool.go). [security.md](security.md#a-sandbox-keeps-its-isolation) gives the rule.

## 36. A session on Kubernetes is an exec of the API server over a WebSocket, and the helper carries its program in frames

**Context.** Decisions 24 and 26 built terminal sessions and port bridges on a daemon.
On Kubernetes the API service refused both with 501 and the code `unsupported`.
Thus a trainer on a cluster did not reach port 8000 of an environment of OpenEnv.
Decision 5 still holds: nothing connects to a sandbox over the network, and no port of a sandbox is published.

**Decision.**

- The Kubernetes engine runs each session as one exec of the API server, `pods/exec`, over a WebSocket with the protocol `v5.channel.k8s.io`.
  A session does not use SPDY. The commands of decision 13 keep SPDY as a fallback.
- The exec runs the helper's command `guest session`, which version 7 of the helper adds. The exec has no terminal of its own.
  The command writes a first line, `BOXFORK-SESSION-READY`.
  Then it reads the program, its environment, its folder and the size of its terminal as one frame of its input.
  It writes a second line, `BOXFORK-SESSION-START`, and starts the program as its child.
- After the second line, the engine and the command talk in the frames of `guest run`.
  The input, its end, a new size of the terminal and `FrameExitRead` go to the command. The two outputs and the status come from it.
  A program that asks for a terminal gets one of the command, and its bytes go in frames too.
- The command ends only after the engine sends `FrameExitRead`, which says that the engine read the status.
  The end of the stream for the client is that status. An exec that ends without it is a cut.
- The session ends with the program, and not with a job that the program left in the background.
- The engine gives the stream to the manager after the second line.
  The routes, the frames, the codes, the lease, the mark of the session and the hangup are those of a daemon.
- The engine cuts a session whose bytes waited for 45 seconds in one direction.
  These are output that the client does not take, or input that the program does not take.
  The constant is `DefaultSessionStall`, and the setting `SessionStall` of the engine.
- A sandbox that is removed, or that ended on its own, cuts each of its sessions after 5 seconds. An exec that ended before is not cut.
- The helper of a session never outlives its engine:
  - The end of its input without `FrameExitRead` ends each process of the session, and then the helper, within 5 seconds.
  - The engine sends `FrameBeat` each 15 seconds. A helper that waits for a frame and gets none for 60 seconds ends in the same way.
  - The helper runs itself again after the handshake, with the variables of the session. Thus the mark of the session is in its environment, and the hangup ends it.

  The API service keeps the marks of its open sessions in its state file. After a kill, the next API service sends their hangups.
- The engine takes no frame of the helper larger than 32 KiB, `guest.MaxSessionFrame`. A larger header is a cut at once, and a frame that stays unfinished for 45 seconds is a cut.
- One sandbox has a maximum of 32 sessions at once by default on Kubernetes, the value `api.maxSessions` of the chart. A daemon keeps 128.
  A session keeps its place until its processes are gone. The refusal at the limit has `Retry-After: 5`.
- A terminal session that ends without the exit status of its program gets a last frame, `ShellCut`, with the reason in words.
  A bridge is cut with a reset, which carries nothing. So the text of the error of a cut names each cause, also the 45 seconds of a client that took nothing.
- A pod with a helper of an earlier build gets 409 with the code `helper_too_old`, and the message says to make the sandbox again.
- An API server before Kubernetes 1.30 gets 501 with the code `unsupported` before the manager touches the sandbox.
  An API server or a proxy that refuses the WebSocket gets the same answer at the first session.
- A move of the sandbox to another node cuts each of its sessions.
  The client of a bridge then reads a reset, and a terminal session ends without an exit frame.
- The chart holds the right of the API service on `pods/exec` to the pods of its sandboxes, with a ValidatingAdmissionPolicy.
  The value `execPolicy.enabled` turns it on, and it is on by default.
  The operator keeps the names of the pods of the sandboxes of its release in a `SandboxPodSet`, `<release>-sandbox-pods`, which the policy reads.
  `SandboxPodSet` is a custom resource of its own for that list.

  The list holds a maximum of 20,000 names and 1 MiB of names. A name of a pod that is gone always leaves the list.
  A pod that the full list leaves out gets 429 with the code `limit_reached` for a session or a command.

**Reason.**

- **The exec of the API server, not a connection to the pod.** This keeps decision 5 on Kubernetes: a sandbox without network has sessions too.
  The API service has had the right on `pods/exec` since the first phase on Kubernetes, for its commands. A session adds no right.
- **The exec is good enough for a bridge, if its end waits.** These are measurements on a kind cluster, Kubernetes 1.37, a pod under gVisor.
  - An exec opened in 19.9 ms at the median and 21.6 ms at the 90th percentile, of 30.
  - 4 MiB with each of the 256 byte values came back the same.
  - A writer to a program that read nothing stopped after about 18 MiB, the buffers on the way.
  - A process stayed in the pod after its client cut the exec, with a terminal and without one. Thus the mark and the hangup of decision 24 stay.
- **The end of the helper waits for the engine.** When the process of an exec ends, the API server drops what the exec still carries for a reader that is slow.
  Its stream to the node (`moby/spdystream`) has one queue for each kind of frame.
  The end of the process closes the queue of the output while that queue holds bytes.

  On the cluster, a client of client-go read nothing for 5 to 12 seconds after the program ended, and it lost part of 2 MiB.
  Over SPDY it then got a clean end with bytes missing. Over a WebSocket it got a cut.
  A program that did not end yet lost nothing in the same test. Thus the helper keeps the exec until the engine has each byte.
- **Frames, not the bytes of the program.** The end of the output must be a frame that the engine can find, and the bytes of a program can hold any value.
  The end of the input and the size of a terminal in frames do not depend on what an exec of the cluster passes on.
- **A terminal of the helper.** A terminal of the exec joins the output and the end into one stream with no frames.
  The terminal of the helper keeps the session and the status of the program in frames, with a terminal and without one.
- **The cut at 45 seconds.** client-go ends a WebSocket when no answer to its heartbeat comes in 61 seconds.
  It ends one too when one of its writes waits for 60 seconds. While the bytes of a session wait, its heartbeat does not move.
  After such an end, client-go keeps the goroutine of its heartbeat and its connection to the API server.
  It keeps them for as long as the API service runs, and the goroutine logs a failed ping each 5 seconds.
  A cut of the engine 16 seconds before that closes the connection, and with it each of those goroutines.

  For the same reason the close of a session ends the exec without the end of its input.
  The library client-go writes that end with the deadline of its last write of input. After a minute without input, that write timed out.
  A test with client-go and a WebSocket server counts the goroutines and the connections after each end of a session.
  One of those ends comes after a minute without input.
- **A WebSocket, not SPDY.** Over SPDY, the cancel of a stream whose program read no input did not return in 3 minutes.
  A dump of the goroutines showed the close of the connection of client-go in a write that the full connection did not take.
  Over a WebSocket the same cancel returned at once.
- **The spec on the input, not on the command line.** An exec of Kubernetes has no environment and no folder of its own.
  Its command line is a part of the request, and an audit log of the API server or a proxy can keep that request.
  A variable of a client can be a secret. A command of a client already goes in a frame of `guest run`, and the mark of a hangup goes on the input too.
- **A cut for a sandbox that ended.** An exec of a container that the limit of processes ended stayed open for about 10 minutes, and its client waited all that time.
- **A list that the operator keeps.** A role of Kubernetes cannot select pods by a label, so the right reaches each pod of the namespace, the operator's too.
  A person who controls the API service can then run a program in the pod of the operator and use the rights of the operator.
  A ValidatingAdmissionPolicy sees only the name of the pod of an exec, not the pod.
  The operator makes the pods, so it knows which pods are sandboxes, and the API service cannot write the list.
- **A wait for the policy.** The policy sees the list some time after the operator writes it.
  Thus an exec that the policy refuses runs again, for a maximum of 10 seconds.
- **The helper ends without its engine.** Only the engine reads what the helper writes.
  A review found helpers and their programs in the pod after a kill of the API service. Clients that were killed with output pending left them too.
  They held tasks of the sandbox for as long as the sandbox ran. The hangup did not reach the helper, whose environment had no mark.

  The beat is there because an exec can stay open on the side of the node after the API service is gone.
  The silence counts only while the helper waits for a frame. Thus a program that does not read its input does not end a session that is healthy.
- **A bound on a frame of the helper.** What answers runs in the sandbox, and a program there can write to the output of its helper.
  A forged header of 4 MiB made the engine keep 4 MiB for that session. Many such sessions fill the memory of the API service.
- **32 sessions on Kubernetes.** These are measurements on kind under gVisor. At 32 bridges, a bridge cost about 6 tasks of the node.
  An idle sandbox had about 50 tasks, and the scope of a container has 307.
  A sandbox ended at 43 bridges. At 32 it had 238 tasks and still ran a command and kept a file.

  Check 14 of `ports.sh` proves that in CI. A daemon keeps 128, because a sandbox there has its own limit of 4096 processes.

**Cost.**

- Each byte of a bridge and of a terminal goes through the API server and the kubelet. The API server carries that traffic and can read it.
  [security.md](security.md#a-port-bridge-and-a-terminal-on-kubernetes) gives what that means.
- One exec for each connection, about 20 ms. A client that keeps its connection open pays it once.
- Two processes of the helper for each session, its command and the program, where a daemon has one.
  The limit of sessions of one sandbox counts them: see `--max-sessions` in [reference/cli.md](reference/cli.md).
  The API service does not read the real limit of tasks of a pod. An administrator sizes `api.maxSessions` against it ([internals/kubernetes.md](internals/kubernetes.md#the-cost-of-a-session)).
- A session that is closed keeps its place for a few seconds, until its processes are gone. A client that opens and closes at the limit gets 429 for that time.
- A program of a session is ended 60 seconds after its engine fell silent. An exec that the node keeps open without the API service thus lasts a minute.
- A client that reads nothing for 45 seconds, while the program has more to send than the buffers on the way hold, gets a cut.
  After the program ended, that is the time too. A daemon has no such limit.
  The Python SDK reads the cut as `BridgeCut`, and the CLI says that the answer is not whole.
- A program that takes none of its input for 45 seconds gets its session cut too. That occurs only while the client has more to send than the buffers hold.
- No session on Kubernetes before 1.30, and none through a proxy in front of the API server that refuses a WebSocket.
- A sandbox from a pod made before the upgrade has no session. Make the sandbox again.
- While the operator does not run, a new pod is not on the list. The name of a pod that is gone stays on it.
  The policy then refuses an exec into the new pod. The API service says that the operator has not put the pod on the list.
- A `helm upgrade` does not change the custom resources of a chart. Before the upgrade to this release, apply `operator/chart/crds/`.
- The policy needs Kubernetes 1.30. The chart refuses an older cluster until `execPolicy.enabled` is `false`.
- The streaming server of containerd ends an exec that is idle for 4 hours by default.
  The library client-go and the API server send a ping each 5 seconds, which keeps an idle session open.
  That is from the source code: nobody waited 4 hours.
- Through `kubectl port-forward`, a reset of the API service reaches the client as an ordinary end, and `kubectl port-forward` stops.
  A check of a cut needs a path that passes a reset, such as a NodePort or a load balancer.
- A control service did not carry a session, until decision 37.

**Other choices.**

- SPDY as a fallback, as the commands have. Not selected: see the reason above.
- The environment in the command line, with `env` or `sh -c`. Not selected: the command line goes to the API server, and an image does not have to have `sh`.
- The bytes of the program on the exec, with the end of the program as the end of the session. This was the first build.
  Not selected: a client that paused for 5 seconds after the end of the program lost part of the output, as the reason above says.
- The terminal of the exec. This was the first build too. Not selected: its stream has no place for the frame of the end.
- A buffer in the API service for each session. Not selected: a buffer is bounded, and a client that pauses for longer than it holds loses the end again.
- A list of names by a form, or a list of names to refuse. Not selected: a Sandbox that kubectl makes has a name of its own choice, and a list to refuse leaves each other pod open.
- The list in a ConfigMap. Not selected: the API server reads such a parameter with its shared informer of ConfigMaps.
  When such a policy is deleted, the API server stops that informer. A policy made again then reads a list that never changes.

  On kind with Kubernetes 1.37, after `helm uninstall` and `helm install`, the policy refused the exec into each new sandbox.
  The list stayed old until the API server restarted. A custom resource gets an informer of its own for each policy.
- A namespace that holds only sandboxes. That is the right end state for the right on `pods/exec`.
  It is a later issue, because the operator, the API service and the network policies change with it.
- The mark of the hangup only on the program, as before. Not selected: the hangup then did not reach the helper, and a helper whose program ended in another way stayed.
- A time limit on an idle helper without a beat. Not selected: an idle session, such as a terminal that a person keeps open, must stay open for hours.
- A limit of sessions that the API service reads from the pod. That is better than a fixed number, and it is a later issue.

## 37. A session through the control service: one tunnel of the cluster for each session, and a reset for each end that the session did not make

**Context.** Decisions 24, 26 and 36 built terminal sessions and port bridges on a daemon and on Kubernetes.
The control service of decision 18 refused both with 501 and the code `unsupported`.
Thus a person who uses a fleet through its control service had no bridge and no terminal.
The provider of OpenEnv did not run on a fleet either.

A bridge carries raw bytes, so the end of its connection is all that it says (decision 26).
An ordinary end is the end that the program in the sandbox made, and a reset is each other end.

**Decision.**

- The control service serves `POST /v1/sandboxes/{id}/ports/{port}` and `POST /v1/sandboxes/{id}/shell`.
  It finds the cluster of the sandbox as for each other call, and takes one tunnel of that cluster with `Hub.Take`.
  It writes the request on the tunnel and reads the answer.
  [../control/internal/router/stream.go](../control/internal/router/stream.go) is the code.
- A refusal before the upgrade goes to the client as the daemon gave it, with its status, its code and its `Retry-After`.
  On 101 the control service takes over the connection of the client, writes its own 101, and copies the bytes in both directions.
- The tunnel carries that session alone. The daemon opens a new idle tunnel at once, as for each request of decision 18.
  Thus the join gets no new message, and no machine opens a port.
- An ordinary end of the tunnel goes to the client as an ordinary end, after the last byte. Each other end of the tunnel goes to the client as a reset.
- Each side sets a linger of 0 on the connection of a bridge from its start.
  It puts an ordinary close in its place only for an ordinary end.
  The daemon and the API service do this on their connection, and the control service on its two legs.
  So the system resets the connections of a process that is killed, and does not close them with an ordinary end.
- The tunnel gives the connection under it (`NetConn`). Thus the end of the write half and the reset of a daemon reach the socket under TLS and under the wrappers of the join.
- A write to the tunnel records its failure under a lock, and the reader of the tunnel takes that lock before it believes an end.
  The Go client and the sync Python client ask the system for the state of the connection at the end of the stream (`api.ResetSeen`, `_api.reset_seen`).
  The helper in the sandbox does the same with its own write to the port (decision 26).

  In asyncio and Node the failure of a send goes to the reader of the same connection. So the async Python client and the TypeScript SDK under Node need no such check.
  The async client reads a broken pipe as a cut as well: that is what a send after a reset gives on macOS.
  Bun gives no failure. Under Bun the SDK reads a write that takes no byte after a drain as a cut.
  It also reads an end, or a close with no error, while a write waits, as a cut.
- A terminal session goes to the client in whole frames. A tunnel that ends before the last frame gives the client `ShellCut` with the reason.
- The `Hello` of a daemon of this build has `sessions: true`. The control service sends no session to a cluster without it.
  Such a cluster gets 501 `unsupported` at once, with the version to upgrade to.
- `boxfork-control serve --max-sessions`, 1024 by default, is the most sessions open at once. One more gets 429 `limit_reached` with `Retry-After: 5`.
- `--max-opening`, 32 by default, is the most sessions that wait at one time for the answer of one cluster. One more gets 503 `cluster_busy` with `Retry-After: 5`.
  The wait for that answer has a maximum of 10 seconds, then 504 `cluster_not_answering`. `GET /v1/clusters` gives the waiting sessions of each cluster in `opening`.
- A session leaves one idle tunnel of its cluster for the ordinary requests (`sessionReserve` of the hub).
  The requests that wait for a tunnel are in a line: ordinary requests first, and the sessions in the order they came.
  A session waits as long as ordinary requests wait, and at most its own wait.
  A session that finds only that tunnel idle waits at most 10 seconds, the bound of an answer, not the 30 seconds of a call.
  It then gets 503 `cluster_busy`, which says that the session needs a second connection. A cluster that holds one connection at a time never has one.
- No timer of the control service or of the daemon ends a connection of a session whose peer takes no bytes. A slow reader is not a reader that is gone.
  TCP keep-alive finds a peer that is gone, as in decision 24. The only cut of a stall is the 45 seconds of the Kubernetes engine, and it gives its reason.
- The client of a terminal session gets a fixed reason for each kind of cut, with no address. The error goes to the log. An engine gives its own reasons as `engine.Said`.
  The same holds for the other texts that a client gets: `port_closed` names the port and not the error of the dial, and a move on Kubernetes names the pod and not the node.
- The system can end a connection because the other end gave no answer (ETIMEDOUT). That is said as a timeout: in each log, in the reason of the control service, and by the CLI.
  None of these says that the sandbox went: the sandbox can still run.
- A control service that stops ends its sessions as a daemon does.
  A terminal session gets `ShellCut` with the reason, and a bridge gets a reset.
  A new session then gets 503 with the code `control_stopping`.
- The daemon gets none of the headers of the client. The client gets nothing of the daemon but its refusal.
- The control service serves HTTP/1.1 alone. `GET /v1/clusters` counts the sessions of each cluster in `sessions`.

**Reason.**

- **A tunnel is already a connection of its own for each request.** It carries an upgraded connection as a direct connection does.
  A message on the join that asks the daemon for a new connection adds a protocol and gives nothing.
  The daemon replaces each tunnel that a request takes already.
- **A linger of 0 from the start.** A process that is killed sends no reset of its own: the system closes its connections with an ordinary end.
  A test kills a test server and a control service, each a process of its own, under a bridge and a session.
  Without the linger, the client of the bridge read `io.EOF` for each of the two kills.
- **The ends of the tunnel are the ends of the daemon.** Before this, the tunnel of the daemon gave neither the end of its write half nor a reset.
  A kill of the sandbox then reached the client through a control service as an ordinary end. A test failed that way without `NetConn`.
- **Only a cluster that says so.** A daemon of 0.4.1 has the routes, but its tunnel ends a cut and an ordinary end in the same way.
  We joined the test server of the tag v0.4.1 to a new control service.
  A bridge and a session each got 501 in 35 ms, and no request reached that daemon.
- **A lock on the writes to the tunnel.** The system gives the reset of a connection to the first call after it, a read or a write.
  The reads after that get the end of the stream. A client that sends while the daemon resets the tunnel can make the write of the control service take the reset.
  On Linux, 4 kills of the sandbox in 4, under bytes in each direction, then gave the client an ordinary end with bytes missing.
- **The state of the connection in the clients.** A client has the same race: a thread that sends can take the reset, and its read then gets an ordinary end.
  Through a control service the sync Python client read 7 kills in 8 that way. With the check of the state, 8 in 8 were a cut.
  A connection that the other side reset is closed.
  A connection that the other side ended in the ordinary way waits for this side to close it.
- **HTTP/1.1 alone.** curl offers HTTP/2 over TLS, and HTTP/2 has no upgrade.
  `ports.sh` through a control service over HTTPS got 400 `upgrade_required` for each refusal that it checks, before this.
- **A limit of the control service.** Each session holds two connections, three goroutines and one tunnel of its cluster.
  A test opens 12 bridges at the same time for 3 places: 3 open and 9 get 429, and each place comes back when its session ends.
- **A bound for each cluster.** A daemon under `SIGSTOP` keeps its tunnels open, so a tunnel comes at once and the answer never does.
  With `--max-sessions 5`, 5 opens to such a cluster held all 5 places with no answer, and a session to a second cluster got 429.
  With `--max-opening 2`, 2 of them waited and got 504 at 10 seconds, and 3 got 503 at once.
  A bridge to the second cluster opened in 0.03 seconds meanwhile.
- **One idle tunnel for the ordinary requests.** The daemon opens 4 new tunnels at a time, one for each of its round trips.

  We sent 500 bridges at once to one sandbox, with round trips of 50 ms on the path of the join.
  All the while we timed a get of that sandbox.
  Before, the worst get took 2.46 seconds. With one tunnel left idle for the ordinary requests, it took 0.10 seconds, and the bridges took 19.7 seconds in place of 13.7.
  With `--max-opening` at its default as well, the worst get took 0.15 seconds: 35 bridges opened and 465 got 503 within 1.9 seconds.
- **What a hostile cluster can do.** A program with the join token of one cluster sees and answers the sessions of the sandboxes of that cluster.
  It can report labels that it does not have and so get new sandboxes; `--label` on `token` stops that.
  It cannot join as another cluster, and it gets no session of a sandbox of another cluster.
  A test lists the sandbox of another cluster as its own and says that it has any sandbox: it gets no session.

**Cost.**

- The control service ends TLS on each leg. Thus it has each byte of each session in clear in its memory.
  [security.md](security.md) gives what that means.
- One hop more for each byte, and one tunnel of the cluster for the life of each session.
  We measured 3 turns of 100 requests over HTTP on one machine.
  A new bridge took 34.7 to 35.5 ms through the control service, and 33.9 to 34.0 ms on the daemon.
  A request on an open bridge took 0.2 ms more. A client over HTTPS also pays a handshake of TLS for each new bridge.
  While 16 environments of OpenEnv ran, the control service used 3 % of a core.
- A cluster of 0.4.1 or earlier gets no session. Upgrade each cluster to the release of the control service.
- A device on the way that ends a connection with an ordinary end, and not with a reset, gives the client an ordinary end.
- The check of the state of a connection is on Linux and macOS only.
  Under Bun, a reset can come after the SDK gave Bun each byte of a write. Bun then gives no sign, and the read after it can end in the ordinary way. No round of the tests did that.
  A program on the local port of a forward learns of a cut from the reset on its own connection. If it sends while it reads, its own write can take that reset, as with any peer of TCP.
- A path that drops each packet while bytes wait holds a session and its place for the time of the system: about 16 minutes. We measured 948 seconds.
  TCP sends unanswered bytes again for that long, and keep-alive does nothing while bytes wait.
  A path that dies while no byte waits is found by keep-alive in 150 seconds.
  The log of each service then says a timeout. An exact detector is an open issue: see "Other choices".
- On macOS, a reset that arrives on a loopback connection while its reader reads can be lost. The end then comes with TCP keep-alive, 15 seconds later.
  The tests of the control service on macOS kill a sandbox while the bridge is quiet for that reason.

**Other choices.**

- A message on the join that asks the daemon for a new connection for each session. Not selected: see the reason above.
- `httputil.ReverseProxy`, which passes an upgrade through. Not selected: it closes both legs when one direction ends.
  The end of the input of the client then ends the bridge.
  The proxy also cannot set a linger or tell a reset from an end.
- Frames on the tunnel for a bridge, with a mark for an ordinary end. Not selected: it changes the protocol of the daemon, and a copy of each frame costs each byte.
  The linger and the lock give the same answer for each cut that we measured. Frames add only the case of a device on the way that ends a connection with an ordinary end.
- The state of the connection in the control service, in place of the lock. Not selected: the control service ends the write half of the tunnel at the end of the input of the client.
  A connection whose two halves ended in the ordinary way is closed as well, so the state then says nothing.
- The reserve alone, with each request that waits woken for each tunnel that arrives. Built first, and then replaced by the line.
  The sessions then got their tunnels in any order. Of two tunnels that came together, a session can take one while an ordinary request waits.
  The test of the hub that failed now and then on the runners was not that case. The ordinary request had the tunnel, and the test lost the first bytes of its request.
- A user timeout of TCP of 60 seconds (`TCP_USER_TIMEOUT`) on each connection of a session. Built, and then taken out.
  A path that dropped each packet then cut a bridge after 60 seconds and a terminal session after 61 seconds, in place of 948 seconds.
  But Linux applies the user timeout also to bytes that a closed window holds back, while the reader answers each probe (tcp(7)).
  So it cut a reader that took nothing for 60 seconds. Decision 24 rejected it for that reason.

  On the runners of CI, a client of a daemon that read nothing for 75 seconds got a reset after 133120 of 268435456 bytes.
  On Kubernetes, the reason of the stall cut of 45 seconds waited behind the closed window, and the reset of the user timeout came first.
  A test now has a reader take nothing for 90 seconds while 8 MiB wait, on a daemon and through the control service.
  Each byte and an ordinary end come in each case. With the user timeout, Linux reset both.

  A detector that is exact is the open choice. It looks in `TCP_INFO` for bytes not acknowledged, and for no acknowledgement of any kind for 60 seconds.
  A reader with a closed window still answers each probe, so that detector does not cut it.
- More tunnels from the daemon, or a faster refill. Not tried: it changes each daemon, and the bounds above hold for daemons of this release as they are.

## 38. The OpenAPI file of the API comes from the code, through a test

**Context.** Issue [#152](https://github.com/mvplab-ai/boxfork/issues/152) asks for an OpenAPI file of the HTTP API that cannot be different from the code.
A program that makes a client and an agent that calls the API read it.
The module of the daemon has no dependency outside the standard library, and must keep none.

**Decision.**

- The file is [reference/openapi.json](reference/openapi.json), OpenAPI 3.1 in JSON. The tests read it with `encoding/json`, so no YAML library is necessary.
- A test of `internal/api` makes the file. It takes the routes from the list of the server, and the fields from the Go types.
  It takes the type of each JSON request from the call of `decode` in the handler, and the error codes from the calls of `WriteError`.
  A table in the test adds the words, the query parameters and the type of each answer.
- The test fails when the file in the repository is not what the code gives. `-update` writes it again.
- A second test holds the file against the answers of a test daemon, and `make docs-check` holds it against the reference page.
- The file describes the daemon. The API service of the Kubernetes operator runs the same code. The routes and the codes that only a control service has stay on the reference page.
- An error code is a string, and `x-boxfork-codes` gives each code of the daemon with its statuses. The file has no `enum` for it.

**Reason.**

- A file from the code cannot name a field or a code that the daemon does not have. A file that a person writes can.
- A test that makes the file is a tool that a reviewer runs again. It needs no program to install.
- The test of the answers finds what the types do not say: a field that is `null`, a status, a header, a required field.
- A client from the file talks to a control service and to a later daemon too. Those send codes that this file does not name, and a client that has an `enum` refuses such a code.

**Other choices.**

- A file that a person writes, and a test that only compares it with the code. Not selected: a person types each field again, and the test finds the mistakes only afterward.
- A generator program, such as one that reads comments of the code. Not selected: it is a dependency, or a tool that each contributor must install.
- One file for the daemon and the control service, with `x-` fields for the differences. Not selected: no test of the control service holds the file, so those parts can be wrong.

**Cost.**

- A change to a route, a field or an error code needs a run of the test with `-update`. It also needs a change to the reference page.
- A change to the words of the file is a change to the table in the test, not to the file.

Source: [internal/api/openapi_test.go](../internal/api/openapi_test.go), [internal/api/openapi_answers_test.go](../internal/api/openapi_answers_test.go) and [scripts/openapi_check.py](../scripts/openapi_check.py).
## 39. Environments with `reset()` and `step()` in the Python SDK: a new sandbox for each episode, and a vector that truncates the episode of a failed environment

**Context.** Trainers and evaluations expect an environment with `reset()` and `step(action)`, and a vector form for many environments.
Each user of boxfork wrote that wrapper on the SDK ([#15](https://github.com/mvplab-ai/boxfork/issues/15)).
On 8 December 2026, the provider of OpenEnv became the main path of reinforcement learning. This issue stayed for a user who does not use OpenEnv.

An environment of OpenEnv is a server on port 8000 in the image. Here, the environment is Python code of the user that drives a sandbox from the outside.

**Decision.**

- [sdk/python/src/boxfork/env.py](../sdk/python/src/boxfork/env.py) has `Env`, `VecEnv`, `AsyncEnv`, `AsyncVecEnv`, `Step` and `ResetFailed`. It uses only the SDK and the standard library.
  The classes are on the SDK, and not on the provider of OpenEnv: the provider needs a server in the image and the package `openenv`.
- The user gives two functions: `start(sandbox)` gives the first observation, and `act(sandbox, action)` gives a `Step`.
- `Step` is a named tuple in the order of Gymnasium: observation, reward, terminated, truncated, info. `act` can return a plain tuple of 3 to 5 items.
- A reset kills the sandbox and creates a new one with the options of `Sandbox.create`. `reuse=True` resets the sandbox to a snapshot with the daemon.
  A sandbox that is gone gets a new one in both modes.
- An `Env` raises each error of `start`, of `act` or of the daemon, and the episode ends. A reset starts a new one.
- A vector steps the environments at the same time, with a maximum of `max_parallel` calls at one time.
  `VecEnv` uses threads, and `AsyncVecEnv` uses a semaphore on one event loop.
  It steps only an environment whose episode runs, and gives `None` for each other one.
- A vector does not raise for one environment. A failed step gives a `Step` that truncates the episode at the last observation, with the error in `info["error"]`.
  A failed reset raises `ResetFailed` after the other environments reset. It holds the error of each one that failed and the observations of the others.
- Each sandbox carries the metadata `boxfork.env` with the identifier of its environment, or of its vector.
  `close()` kills the sandbox of each environment, and then each sandbox with that mark. A failed kill gives `LeftBehind`.
- `VecEnv.close()` kills first, then waits for its threads, then kills again. `AsyncVecEnv` starts no task of its own.

**Reason.**

- The order of Gymnasium is the interface that most trainers read now. A named tuple in that order needs no package of Gymnasium.
  An adapter returns the `Step` as it is. The checker of Gymnasium 1.4.0 passed on the adapter in [sdk/python/examples/gymnasium_env.py](../sdk/python/examples/gymnasium_env.py).
- The two modes of a reset took the same time on gVisor. Without a pool, the medians were 222.5 ms and 225.3 ms. With a pool, they were 125.6 ms and 123.9 ms.
  Both wait for the removal of a gVisor container ([performance.md](performance.md#environments-of-the-python-sdk)). So time does not decide.
- A new sandbox needs no snapshot, it gives each episode the full timeout, and it works on Kubernetes, where the API service refuses a reset.
- A truncated episode is what a trainer handles already, for example at a limit of steps. A trainer that resets each ended episode thus brings a failed environment back with no code of its own.
  An exception from a vector loses the results of the other environments of that step.
- A sandbox has the mark before the client knows its identifier. Thus `close()` finds a sandbox whose create answer never arrived, for example after Ctrl-C.
- `VecEnv.close()` kills before it waits, so a call that waits in its sandbox ends at once. Ctrl-C during a step of 8 environments with `sleep 120` ended the program in 0.3 s.

**Other choices.**

- A layer on the provider of OpenEnv, as the comment of 8 December 2026 on #15 said. Not selected: a user without OpenEnv has no server in the image, and the provider needs `openenv` and Python 3.10.
- The reset of the daemon as the default. Not selected: it needs a snapshot, it keeps the timeout of the sandbox, and Kubernetes refuses it. It is the same speed. It stays the choice for a sandbox with a GPU, with `reuse=True`.
- A vector that raises an exception that holds all results. Not selected: each trainer then needs a branch to get its results back.
- An automatic reset in the vector, as the vector environments of Gymnasium do. Not selected now: its rules for the last observation differ between versions, and a trainer can reset the ended environments with one call.
- A handler for SIGTERM in the SDK. Not selected: a library does not change the signal handlers of a program. The reference gives the one line for it.

**Cost.**

- The module has the sync and the async loop beside each other, about 200 lines each. A change of a rule must go in both, and the tests of both forms find a drift.
- The sync vector uses one thread for each call that runs. 32 threads used about 8 s of CPU in a run of 10 s, where the async form used 0.15 s. The steps a second were the same.
- The slowest environment sets the time of each step of a vector.
- `close()` waits for each call of `start` and `act` in progress. A call that does not use its sandbox, for example a call to a model, delays `close()`.
- A create whose answer never arrived can make its sandbox after `close()` read the list. That sandbox stays until its timeout.
- Each `close()` lists all sandboxes of the daemon one time.

## 40. `boxfork run` in the process isolation mode: an agent of the container, the project in `work` of the folder, and a launcher that enters a directory and finds a program

**Context.** Decision 28 made a mode for a container that you rent, and the CLI refused `boxfork run` against it.
A run installs the agent as root in an image, and it copies the project into `/work`.
In that mode a sandbox has no image and runs nothing as root. It writes only in its folder.

So a person on a rented GPU container did the three steps of a run by hand.
Issue [#155](https://github.com/mvplab-ai/boxfork/issues/155) asks for the command in that mode.

The engine of the mode had two more limits. Its launcher started each process in the folder of the sandbox.
It also started only a program that a path names.
So a terminal session with another `cwd`, or with a program by its name, was refused.
`boxfork shell <id> -- claude` was thus refused too, and the old refusal of a run told the person to use it.

**Decision.**

- The CLI reads the isolation from `GET /v1/info`. In the process isolation mode a recipe gets the image `process:local` and no setup line.
- The agent is a program of the container. Before the setup and the copy, the command runs `command -v` in the sandbox, as its user.
  If the program is not there, the command stops with status 1 and removes the sandbox.
  The message names the program and what to install in the container: for a recipe, its setup line.
- The project goes to `work` in the folder of the sandbox, which the sandbox reports as `workdir`.
  The session starts there, and `--out`, the end of the run and the printed `boxfork cp` read it.
- A setup line of the person runs as the user of the sandbox, in its folder.
  Its snapshot is a copy of the folder. The cache has the same mark as on a daemon with images, and the next run of the same line starts from it.
- The first line of such a run says that the sandbox shares the kernel of the container. A run on a daemon of another mode does not say it.
- The launcher `guest confine` gets the field `cwd` in its spec.
  After the user and Landlock, it enters that directory. Then it finds a program without a `/` on the `PATH` of the environment of the spec, as that user.
  The engine now refuses only a `cwd` that is not an absolute path, and a process with no program. The helper is version 8.
- The launcher uses the `cwd`, the name and the `PATH` only after all of its steps.
  These are the user, no new privileges, Landlock and the seccomp filter.
  It tries each program of that name on the `PATH` in turn, as `execvp` does.
  It refuses a spec with a field that it does not know.
- A session and a command keep to one rule for the directory to start in, after each link of its path.
  Below the folder of the engine, only the folder of the sandbox and its volumes are permitted. Each other directory is permitted.
- The command takes an answer of `command -v` only where the answer is an absolute path.
- Each copy of a folder of this mode follows no link: a snapshot, a fork, a reset, a wake and a copy that `Tag` makes.
  The copy opens each name through the descriptor of its directory, with `O_NOFOLLOW`, and it keeps the times of each entry.
- The daemon stops a sandbox for a copy in one step: a process of its user calls `kill(-1, SIGSTOP)`.
  A sandbox with a process that does not stop within 1 second is not copied, and each way out lets the sandbox carry on.
- The copy out of a sandbox, for `--out` and for `boxfork cp` of a directory, gives the directory of the work as `within`.
  It gives it to each listing and each read.
  The helper then follows no link at that directory or below it. A volume of this mode is the one link that it follows, at the top only.
  In each mode, the copy leaves a file or a directory in the sandbox whose name holds a control character or is not UTF-8.
- Each flag of a run works the same, or the daemon refuses it and says why: `--image` other than `process:local`, `--cpus` and `--memory-mb`.
  [reference/cli.md](reference/cli.md#a-run-in-the-process-isolation-mode) gives the table.

**Reason.**

- **The launcher, and not a shell in the CLI.** The two limits of the launcher had no reason in the mode.
  The launcher enters the directory and finds the program after the user and Landlock.
  So the directory and the search give the sandbox no access that it did not have.
  `boxfork shell --cwd` and `boxfork shell <id> -- <program>` then work in the mode as well.
- **`work`, and not the folder itself.** The folder is also the home of the program, and an agent keeps its login and its caches there.
  A copy of the project in the folder mixes the two, and `--out` then brings the login of the agent out with the work.
- **The check before the copy.** A program that the container does not have is the first failure of most people.
  The check says what to install before a large project is copied for nothing.
- **The check in the sandbox.** The session finds the program there, with the `PATH` of the sandbox and its rules, and not on the machine of the person.
- **The line one time, and first.** The person reads it before the agent can do anything. A daemon with gVisor needs no such line.
- **The order of the launcher.** A value that a client chose reaches the program only after the sandbox has all of its limits.
  The look-up then reaches no file that the sandbox cannot reach.
- **A rule for the directory, and not a read of it.** Landlock does not govern a change of directory, so a check is needed.
  A read under Landlock refused `/` and `/tmp`, which are on the way to the folder of the engine, and which a command can use.
  The rule keeps a program only out of the folders of the engine that are not the sandbox's own.
- **A strict spec.** A later field can make the confinement stronger, as `cwd` did. A launcher that dropped such a field without a word confines less than the daemon asked.
- **A stop in one step.** A list of the processes and a signal to each one is a step behind a program that starts a new process at each step.
  The kill to -1 of the kernel reaches each process of the user in one pass, and it undoes a fork that is under way.
  It runs as the user of the sandbox, so it reaches no other process.
- **A copy that does not depend on the stop.** A process can still run past the stop, for example one that waits for a disk.
  A copy by path then follows a link that such a process put in.
  So the API key of the daemon can get into a snapshot.
  A copy by descriptor holds whatever the processes do. The stop makes the copy a copy of one moment.
- **`within`, and not a read that never follows a link.** A client that reads `/etc/os-release` of an image gets the file that the link names, and many images have such links.
  So only the copy out asks for the rule, with a new parameter that an earlier daemon ignores.
- **A name with a control character stays.** `ls` and a shell print a name of the disk as it is.
  A name that sets the title of a terminal is thus a way from the sandbox to the terminal of the person.

**Cost.**

- The check needs `/bin/sh` in the container. Without it, the command stops and gives the reason.
- The command does not look for two programs, and the session finds them itself.
  The first is a path with a `/` that does not start at `/`, which is a program of the project.
  The second is each program of a run whose `--env` gives `PATH`.
  A value of `--env` goes into no other request.
  A program that the session does not find ends the session with the status 1 of the launcher, and not with 127.
- Each sandbox has a folder of its own. A path of the folder that a setup line wrote into a file is thus wrong in the next run.
  A program that the setup line installs in the folder is not on the `PATH` of the sandbox.
  The person names such a program by a path or through a shell.
- The snapshot of a setup holds each file that the setup wrote in the home, as on a daemon with images.
- A daemon of this mode refuses `--cpus` and `--memory-mb`, so a run cannot ask for either.
- A daemon and a launcher of two builds can disagree about the spec.
  Where the spec of the daemon has a field that the launcher does not know, the launcher starts nothing.
  They are one build in practice: the daemon puts its own launcher on the machine at its start, before the first process of any sandbox.
  Only a launcher that another hand put there meets the refusal.
- `within` needs the helper and the daemon of this build. A sandbox that an earlier build made keeps its helper, which follows each link.
- The cache of a setup line is shared. Each client with the API key can list it and remove it.
  Such a client can also make a snapshot with its mark, and the next run starts from that snapshot.
- A file whose name holds a control character or is not UTF-8 does not come out, also where the person wants it. `boxfork shell` and `boxfork exec` can rename it.
  A name that holds U+FFFD itself stays as well, because a listing gives a byte that is not UTF-8 as U+FFFD.
- A sandbox with a process in a long wait of the kernel cannot be copied until that wait ends.
- The copy keeps no extended attribute and no access control list.

**Other choices.**

- The project in the folder itself. Not selected: see the reason above.
- A shell around the program in the CLI, `sh -c 'cd work && exec "$@"'`, with no change of the engine.
  Not selected: it goes around two limits that have no reason in the mode, and `boxfork shell` keeps both.
- The CLI starts the path that `command -v` gives, with no search in the launcher.
  Not selected: a run with `--env PATH` then needs the value of `--env` in a second request.
- A setup line of a recipe that installs the agent as the user of the sandbox, for example `npm install --prefix`.
  Not selected: the issue asks for a program of the container, and the `PATH` of a sandbox does not hold its folder.
- A refusal of the run, as before. Not selected: the three steps by hand are the steps of the command, without its rules for the copy and the end.

## 41. The plugin for Claude Code is the folder of the skill, and takes its settings from the environment

**Context.** A person who used a coding agent added boxfork in three steps ([#151](https://github.com/mvplab-ai/boxfork/issues/151)).
The person installed the client, wrote the settings of `boxfork mcp` by hand, and gave the agent the skill.
A plugin of Claude Code can hold a skill and an MCP server, and a repository can be a marketplace of plugins.
The skill has one source, [skills/boxfork/SKILL.md](../skills/boxfork/SKILL.md). The site serves it at `/skill.md`.

**Decision.**

- The repository is a marketplace of Claude Code, with the file [.claude-plugin/marketplace.json](../.claude-plugin/marketplace.json) and one plugin, `boxfork`. The entry points at the folder `skills/boxfork`.
- That folder is the plugin. Claude Code loads a `SKILL.md` at the root of a plugin as its one skill, so the plugin has no copy.
  The folder also has `.claude-plugin/plugin.json`, with the name and the version, and `.mcp.json`, with the MCP server.
- The MCP server is `boxfork mcp` from the `PATH`, with no flag and no `env`. The address and the key come from the environment of Claude Code.
- The entry has no `--session`. Each window of Claude Code starts its own `boxfork mcp`, which makes a new session name.
- The version of the plugin is the version of the release. [scripts/set_version.sh](../scripts/set_version.sh) sets it.
- [scripts/plugin_check.py](../scripts/plugin_check.py), in `make docs-check`, holds the plugin to these rules. `sdk/python/tests/test_version.py` holds the version.
- `boxfork mcp` starts also with no API key, or with a different error in the settings of the client. Each tool call then gives the error and the variable to set.
- An error of the client at the default address names `BOXFORK_URL`.

**Reason.**

- With the folder of the skill as the plugin, no copy exists, so no copy can differ.
  Claude Code copies only the folder of a plugin into its cache. In a test install, the copy had three files, and the source file byte for byte.
- The environment, and not `userConfig`, holds the address and the key. Claude Code asks for a `userConfig` value, and keeps a sensitive value in its credential store.
  But a value that is not set goes to the server as an empty variable, and it replaces the variable of the person.
  With Claude Code 2.1.346, a `BOXFORK_URL` of the shell became empty in the server. Thus a plugin cannot take the settings from both places.
- The CLI and the SDKs that the agent runs read the environment, and not the store of Claude Code. With one place, `boxfork info` and the tools give the same answer.
- A fixed session name in a plugin goes to each window and each project of each person. Two windows then share their sandboxes and kill them for each other.
- The plugin gives no flag. A limit such as `--max-gpus` is a rule of the host, and a person cannot change the arguments of an installed plugin.
- Claude Code keeps an installed plugin at its version. Thus a person gets a new skill with the release of the client that the skill describes, and not with each commit.
- An agent does not show what a server writes before the protocol starts. For `boxfork mcp` with no key, Claude Code 2.1.346 showed only `Failed to connect — CONNECTION_CLOSED: Connection closed`.
  The agent then had no tools and no text. Now the first tool call gives the text to the agent, and the agent tells the person.

**Other choices.**

- A folder `plugins/boxfork` with a copy of the skill, and a check that compares the two. Not selected: each change of the skill then changes two files.
- The root of the repository as the plugin, with an entry that names `skills/boxfork`. Not selected: Claude Code copies the folder of the plugin into its cache, here the whole repository.
- A symbolic link to the skill. Not selected: Claude Code refuses a link that leads out of the folder of the plugin.
- `userConfig` for the address and the key. Not selected, for the reasons above.
- A hook at the start of a session that looks for the client. Not selected: the skill tells the agent to run `boxfork info`, and the result gives the next step.
- A `boxfork mcp` that stops at its start when it has no key, as before. Not selected, for the reason above.

**Cost.**

- `claude mcp list` shows `Connected` for a server with no key. The person learns of the missing key at the first tool call.
- A variable that the person sets after the start does not get to `boxfork mcp`. Each fix needs a new start of Claude Code.
- A new start of Claude Code does not find the sandboxes of the last start, because the session killed them at its end. `BOXFORK_SESSION` changes that for a person.
- An app that does not start from a shell does not get the `PATH` or the variables of a shell profile.
- The folder of the skill holds two files for Claude Code. A tool that copies the folder of the skill copies them too.
- The Codex CLI 0.177.4 reads the marketplace and starts the MCP server, but it does not load a skill at the root of a plugin.

## 42. HTTPS for a domain: certbot of the distribution gets the certificate, and the daemon reads a renewed certificate with no restart

**Context.** The design says that one setting turns on HTTPS for a domain that points to the machine.
Until this decision, a person got a certificate with certbot, gave `--tls-cert` and `--tls-key`, and made a hook that restarted the daemon after each renewal.
The daemon read the certificate only at its start.

A restart keeps the sandboxes, because they are containers of Docker and not processes of the service.
But a restart ends each terminal session and each port bridge of the daemon, and each command that streams to a client.
Issue [#63](https://github.com/mvplab-ai/boxfork/issues/63) asked for the one setting. The owner decided on 13 December 2026 that the daemon gets no ACME client.

**Decision.**

- The installer gets the option `--tls-domain <name>`. It installs `certbot` from the packages of the distribution and runs `certbot certonly --standalone` for the name.
  The service then gets the files of certbot as `--tls-cert` and `--tls-key`.
- The check of the authority is HTTP-01 on port 80. certbot answers it itself, at the first issue and at each renewal.
- Before it asks the authority, the installer does a check. It stops and gives the cause for each of these failures:
  - The name has no address.
  - A different program uses port 80.
  - A different server answers for the name on port 80.
- For the check, the installer puts a token on a small server on port 80 and requests the token through the name.
  The server is a short program of the installer for `python3 -I`, which comes with certbot. It answers on IPv6 and IPv4 and stops by itself after 60 seconds.
  The installer asks for the token at each A and AAAA address of the name, and it names the record that gives a different server.
- The installer runs as root, so it runs nothing that the person can put in its way. It removes each `PATH` entry that is not a full path, and it changes to `/` before it runs a program.
  Python with `-I` reads no variable and no module of the caller.
- A trap for INT, TERM and HUP stops the small server and removes the temporary directory. A later run removes what a `kill -9` left.
- If nothing answers through the name, the installer continues, and the authority decides. If certbot then fails, the message says that a firewall can be the cause.
- The certificate step comes before all other steps of the run. When it fails, the installer changed nothing of boxfork.
- `--tls-email` is not necessary. Without it, certbot makes the account with `--register-unsafely-without-email`.
- `--tls-acme-server <url>` gives a different ACME directory, for example the staging service of Let’s Encrypt.
  A different directory on a later run gets a new certificate in place of the old one, with `--force-renewal --break-my-certs`.
- `certbot.timer` of the package renews the certificate. The installer turns the timer on, because a package does not always start it.
  A later run of the installer runs `certbot renew` for the name, which renews only a certificate in the window of certbot.
- If the daemon does not answer with the settings of `--tls-domain`, the installer puts the settings from before back and stops with an error.
  Before it asks the authority, it stops if a different program uses the port of the new address.
- The daemon writes a warning when its certificate ends within 14 days, and an error when it ended. It does this at its start and once a day after.
  `GET /v1/info` gives the end.
- The daemon reads the files of the certificate again at the first handshake after one of them changes: a different file, time or size.
  It also compares the time at which the inode changed, which a copy in place with `cp -p` cannot keep.
  Until the key and the certificate agree, it serves the certificate from before. It writes a warning only if they disagree for more than 10 seconds, longer than the swap of certbot.
- The key stays where certbot puts it. The daemon runs as root and reads it there. The installer changes no permission in `/etc/letsencrypt`.
- The installer writes the name and the address that it moved the API from in the settings file, as `BOXFORK_TLS_DOMAIN` and `BOXFORK_TLS_MOVED_FROM`.
  The service does not read them. `--no-tls` puts the API back on that address, so plain HTTP does not stay on an address that the installer selected.
  An uninstall, or a run that turns HTTPS off, says that the certificate stays and gives `certbot delete --cert-name <name>`.

**Reason.**

- **No ACME client in the daemon.** The module of the daemon has no dependency from outside, and a person can see that in `go.mod`.
  An ACME client of our own is code of a security protocol that we must keep correct for all time.
- **A read of the files, and not a hook that restarts the daemon.** The read is a few dozen lines of the standard library.
  It keeps each session through a renewal, and it needs no hook, no service and no file of the installer in `/etc/letsencrypt`.
  A certificate of your own that you renew in its files gets the same benefit.
- **A check before the request.** Let’s Encrypt counts the failed requests for a name, and the message of a failed request is about the authority, not about the machine.
  The check finds the three causes that the machine itself can see, and it does not ask the authority.
- **No stop when nothing answers.** Some networks do not let a machine reach its own public address, for example a home router.
  A stop there blocks an installation that works.
- **The certificate step first.** A failed request then leaves no service that points to files that are not there.

**Cost.**

- Port 80 must be free on the machine at each renewal. A machine with a web server on port 80 must put the daemon behind that server, and the installer gives no help for it.
- certbot must reach the authority. The machine must trust the certificate of the HTTPS address of the ACME directory.
- The installer installs certbot only with `apt`. On a different system, the person installs certbot first.
- The daemon does two `stat` calls of the files for each new TLS connection.
- A failed run leaves the package `certbot`, and possibly an account of the authority in `/etc/letsencrypt/accounts`.
- The check needs `python3` and `curl`. Without `python3`, the installer does not do the check of port 80.

**Other choices.**

- The ACME client of `golang.org/x/crypto` in the daemon. Not selected: the first dependency of the module, in the program that holds the API key and controls Docker.
- A deploy hook of certbot that restarts the daemon. Not selected: each renewal ends the sessions and the commands that stream.
- A hook that copies the key to a directory of boxfork. Not selected: a second copy of the key, and a hook to keep correct. The daemon runs as root and can read the key of certbot.
- The name read back from the path of the certificate, with no record. Not selected: a later run must not guess whether the installer or a person selected the address.
## 43. The name of a container holds no ID of a sandbox, and a start removes only the containers with the mark of its daemon

**Context.** Before this decision, the container of a sandbox had the name `boxfork-<sandbox ID>`.
The name server of Docker at `127.0.0.11` gives the name of a container to each container on the network `boxfork` that asks.
A trusted sandbox (decision 34) can ask it, and so can each sandbox of a daemon with `--isolation container`.
A reverse question for an address thus gave the ID of the sandbox at that address. Issue [#173](https://github.com/mvplab-ai/boxfork/issues/173) asks for names without the ID.

The change touches the rule of the start too. The start removed each container with the label `boxfork.managed=true` and a name that starts with `boxfork-` that the state file did not know.
That rule also removed the sandboxes of a second daemon on the same engine.

**Decision.**

- The name of a new container is `boxfork-` and 16 characters from 10 random bytes of `crypto/rand`. The ID of the sandbox is in the label `boxfork.id` only.
- If the engine refuses a create because a different container has the name, `boot` tries a new name, three times at most.
  It never removes the container that has the name. Each engine says `ErrExists` for a name that a container has.
- At its start, the daemon finds the container of each record by the container ID in the state file, as before.
  It gives a new random name to each such container whose name has the ID of its sandbox. Docker then answers for the new name only.
- Each container of a sandbox has the label `boxfork.daemon` with the mark of its daemon. The daemon makes the mark at its first start and keeps it in the state file.
  The daemon reads the mark before its checks of gVisor, so the trial containers of those checks have it too.
- The state file keeps the identity of the data directory with the mark. That identity is the identity of the file system (`f_fsid` of `statfs`) and the inode of the directory.
  If the identity is not the one in the file, the directory is a copy. The daemon then makes a new mark and keeps the old one as `copied_from`.
  A state file of the first build with a mark has no identity: the daemon keeps the mark and writes the identity.
- At its start, the daemon removes a container without a record only when it has the mark of this daemon.
  It must also have the label `boxfork.managed=true` and a name that starts with `boxfork-`.
  It leaves each other one and writes a warning with the two marks. While such a container runs, the daemon gives its GPUs to no sandbox.
- A container that a record names is the daemon's own, also without a mark. When the start drops the record because the container stopped, it removes the container.
- Such a container can hold a volume, a snapshot or a GPU. The refusal of the delete or of the create then names it.
  The message says that the daemon does not remove it, and gives `docker rm -f`.
- `GET /v1/info` gives the mark in the field `mark`. The mark is not a secret.

**Reason.**

- A random name holds nothing for the name server to give away. A name from a hash of the ID is not random: a program that guesses an ID can make the name.
- The daemon cannot close `127.0.0.11` for a container, because it sets no firewall rule in the network of a container.
- The start found the containers by their IDs in the state file already, not by their names. Thus an upgrade finds each sandbox of 0.4.1, and a rename takes the ID out of the old names.
- A removal deletes work that nobody can get back (decision 34). A container without the mark can be one of a different daemon, so a person decides.
- A copy of a data directory is an ordinary thing: a backup, a restore, a test of an upgrade. With the mark alone, the copy had the mark of the original. It then removed the new sandboxes of the original.
  The identity of the directory tells the copy from the original. A rename keeps the inode, and a remount keeps the identity of the file system: ext4 and btrfs give their UUID there.
- A wrong guess of a copy costs a new mark and leftovers that stay, and removes nothing. A wrong guess of the same directory can remove the sandboxes of another daemon. So the identity holds more than it must.
- Ten random bytes make a second container with the same name improbable, but the engine can still refuse a name. A removal of the container that has the name removes the work of someone else.

**Other choices.**

- Keep the names, and keep a trusted sandbox from `127.0.0.11`. Not selected: the daemon sets no rule in the network of a container, and `--isolation container` has the same exposure.
- A network for each sandbox, so that the name server answers only about the sandbox itself. Not selected: each sandbox then needs a bridge and a range of addresses, and the firewall rules of the metadata service follow each network.
- A mark from the path of the data directory. Not selected: two daemons in two containers with the same path and one engine get the same mark.
- The device number and the inode of the data directory. Not selected: the device number of a file system can change at a remount or a restart. Examples are overlayfs, btrfs and a device mapper.
- A file with an identity in the data directory. Not selected: a copy of the directory copies the file too.
- A start that removes each container of 0.4.1 without a record, as before. Not selected: it can be the container of a different daemon.

**Cost.**

- A person does not find the container of a sandbox from its ID by the name. `docker ps --filter label=boxfork.id=<ID>` finds it.
  After a reset that took a container of a pool, the label has the ID of the waiting sandbox. Only the state file then has the container.
- A trusted sandbox still gets the address and the random name of each sandbox with network, and thus their number.
- Each script of a person that uses the name `boxfork-<ID>` must change.
- A leftover container of 0.4.1 without a record stays after an upgrade, and a person must remove it.
- A state file that is gone takes the mark with it. The next start then leaves each container, and a person must remove them.
- A copy of a data directory beside its original still holds the records of the sandboxes of before the copy. Two daemons then use those containers, so the documentation tells a person not to do it.
- On a file system that gives itself no stable identity, a remount gives the directory a new identity, and the daemon takes a new mark. It removes nothing, but the leftovers of the old mark stay.
- A daemon of 0.4.1 or earlier removes each container of another daemon on its engine. A downgrade keeps the sandboxes of its own state file, also those with the new names.
- Two daemons on one engine still share the volumes and the network. Issue [#32](https://github.com/mvplab-ai/boxfork/issues/32) stays open.
- The API service on Kubernetes uses the same manager, so its new Sandbox objects and their pods get the random names too.

Source: `containerName`, `rename`, `boot`, `leave`, `heldBy` and `New` in [internal/sandbox/manager.go](../internal/sandbox/manager.go). `Mark` and `settleMark` in [internal/sandbox/state.go](../internal/sandbox/state.go). `folderID` in [internal/sandbox/folder_linux.go](../internal/sandbox/folder_linux.go). `Create` and `Rename` in [internal/engine/docker.go](../internal/engine/docker.go). [security.md](security.md#limits-of-the-trusted-level) gives what a trusted sandbox can still learn.

## 44. No client stops the wait for a command, and the stream of a silent command gets an empty line each 15 seconds

**Context.** A command can print nothing for a long time, for example a step of training, a build or a test suite.
Issue [#171](https://github.com/mvplab-ai/boxfork/issues/171) asked how long each client waits for such a command.
We ran `sleep 330` and `sleep 1200` through each client, with and without a stream, to a test server directly and through a control service.
These are the results before this decision:

| Client | Runtime | What stopped the wait | What the caller got | The command |
|---|---|---|---|---|
| TypeScript SDK, each call | Node 26 | `fetch` after 300 seconds without the head of the answer, or between two pieces of its body | `DaemonUnreachable` with `UND_ERR_HEADERS_TIMEOUT`, or a `TypeError` `terminated` from a stream | The daemon stopped it, because its connection ended |
| TypeScript SDK, each call | Bun 1.3.11 | `fetch` after 300 seconds without a byte | `DaemonUnreachable` with the code `23`, or a `DOMException` `The operation timed out.` from a stream | The daemon stopped it |
| Python SDK, sync and async | Python 3.15 | Nothing | The result after 20 minutes | It ran to its end |
| CLI, `boxfork mcp` | Go | Nothing | The result after 20 minutes | It ran to its end |

The control service added no limit, and no client sent a command a second time.
A proxy in front of a daemon is a different case. For example, nginx ends a connection after 60 seconds without a byte from the server behind it.
A command without a stream gets its whole answer at its end, so the daemon sends nothing until then.

**Decision.**

- A command runs as long as its own `timeout` and the lifetime of its sandbox permit, also when it prints nothing. No client stops the wait before that.
- The TypeScript SDK turns off the limit of its runtime for each request:
  - Under Node, it sends each request through the dispatcher of Node's own `fetch`, with `headersTimeout` and `bodyTimeout` set to 0.
    It reads that dispatcher from the global that Node reads: `undici.globalDispatcher.2` for undici 8 (Node 26), `undici.globalDispatcher.1` before.
  - Under Bun, it gives `fetch` the option `timeout: false`.
- Under Node, where the SDK finds no such global, `run` without a callback asks for a stream, collects the output and gives the same result.
  A daemon that sends no empty line then loses a command that is silent past the limit of Node. The error names the limit and says to upgrade the daemon.
- A client that sends the header `X-Boxfork-Beat` gets an empty line in the stream of a command after each 15 seconds without an event.
  The answer has the header too, with the seconds of the beat. The SDKs and the CLI of this release send it on each stream.
- A stream without the header is as before: one JSON object on each line.
- A client sends a command one time. When the connection ends after the request went out, the error says three things:
  - the client sets no time limit
  - the daemon, or something between the two such as a proxy, ended the connection
  - the daemon stops a command whose connection ends
- An answer 502, 503 or 504 without an error of the daemon comes from something between the client and the daemon. The message says so.
- Where the SDK can turn the limit off, `run` without a callback asks for the whole answer at the end, as before.

**Reason.**

- **No limit in the client.** The daemon knows the timeout of the command and the lifetime of the sandbox. A limit of the client can only be the same or shorter.
  The Python SDK and the Go client had no limit before this decision.
- **The dispatcher of Node.** Node has no public setting for these two limits, and the SDK has no dependency.
  The global is the dispatcher that Node's `fetch` reads, so a dispatcher that the program sets, for example for a proxy, stays in use.
- **The empty line.** A client cannot make a proxy wait longer. A byte each 15 seconds keeps the connection active for a proxy with an idle time of 30 seconds or more.
- **Only for a client that asks.** A daemon with the empty line for each client ran a command that was silent for 40 seconds, then printed and exited with 3.
  These released clients gave the output, the exit code 3 and no error:
  - the Python SDK of 0.1.0 to 0.4.1, sync and async, with and without a stream, the tool kit, and `run_steps` from 0.3.1
  - `boxfork exec` of each of these releases, and `boxfork mcp` of 0.4.1
  - the TypeScript SDK of 0.1.0 and 0.4.1 under Bun

  The wheels on PyPI hold the same files as the tags, and 0.1.0 is not on PyPI, so the tags ran.
  But the HTTP API of 0.4.1 promised one JSON object on each line. A reader that parses each line as JSON stopped at the first empty line, and `jq` did not.
  So the empty line goes only to a client that asks. A header and not a field of the body, because a daemon of 0.4.1 refuses a field that it does not know.
- **The stream when Node keeps its limit.** The globals are not a promise of Node. A stream gets its head at once, and the empty lines keep its body active.
  So `run` still works when the globals are gone, at the cost of the kept connection.
- **No stream for each `run`.** A command without a stream goes on the kept connection (decision 13).
  That takes about 1 millisecond under gVisor, and an exec of the engine takes 10 or more.
  Also, Node and Bun stop a body that is silent for 300 seconds, so a stream alone does not remove their limits.
- **An error and not a second send.** The daemon stops a command whose connection ends. A second send runs the command two times.

**Cost.**

- A client waits as long as the daemon takes. If the daemon stops but its connection stays open, the client waits until TCP finds that the connection is dead.
- The dispatcher of Node comes from globals of undici that Node does not document. We measured them on Node 20, 22, 24 and 26.
  If a later Node changes them, `run` takes the stream. Each other call keeps the limit of 300 seconds, for example a call of the tool kit.
- Bun 1.3.11 has no way to lower its limit, so no fast test holds the change under Bun. `scripts/proof/long-command.sh` waits the 300 seconds for real.
- Without a stream, a proxy in front of the daemon must permit an idle time longer than the longest command. With a stream, 15 seconds is sufficient.
- A new client with a daemon of 0.4.1 has no limit of its runtime, so a command runs to its end. Behind a proxy, the stream of such a daemon gets no empty line.
- A client of 0.4.1 or earlier does not ask for the empty line. Behind a proxy with a limit of idle time, its user must upgrade it.
- The daemon holds one more goroutine and one timer for each streamed command.
- On Kubernetes, the exec of the API server carries each command. The kubelet ends an exec that is idle for `--streaming-connection-idle-timeout`, 4 hours by default. We did not measure it.

**Other choices.**

- A stream for each `run`, so that the head of the answer comes at once. Not selected: each command loses the kept connection, and Node and Bun still stop a silent body.
- The head of the answer without a stream at once, with spaces before the JSON. Not selected: an error after the start can then not have its status, and a daemon of 0.4.1 refuses a new field of the request.
- `node:http` in place of `fetch` under Node. Not selected: a second HTTP client in the SDK, with its own TLS, proxies and errors.
- A limit of the client from the `timeout` of the call. Not selected: a call without a timeout gives no limit, and the client does not know the lifetime of the sandbox.
- The empty line for each client. Not selected: a reader that took the promise of 0.4.1 word for word stops at it.
- A field of the body in place of the header. Not selected: a daemon of 0.4.1 refuses the request.

Source: `exec`, `DefaultStreamBeat` and `BeatHeader` in [internal/api/server.go](../internal/api/server.go). `untimed`, `untimedFetch` and `open` in [sdk/typescript/src/http.ts](../sdk/typescript/src/http.ts). `lost_message` and `api_error` in [sdk/python/src/boxfork/_api.py](../sdk/python/src/boxfork/_api.py). `lost` and `request` in [internal/client/client.go](../internal/client/client.go).

## 46. A daemon does not delete a volume that another daemon made, and the ownership of volumes waits

**Context.** One Docker can serve two daemons, each with a data directory of its own.
Decision 43 gave each daemon a mark, and a start removes only the containers with the mark of its daemon. The volumes had no mark.

A tester made a volume with daemon A and wrote a file in it through a sandbox. Daemon B listed the volume, and `boxfork rmvolume` on B gave the status 0. The data of A was gone.
Issue [#32](https://github.com/mvplab-ai/boxfork/issues/32) has the steps.

**Decision.**

- A volume that a daemon makes has the label `boxfork.daemon` with the mark of the daemon. Its name on the engine stays `boxfork-vol-<name>`.
- A delete of a volume with the mark of another daemon is refused: `409 foreign`. The message gives the mark and says that the volume is deleted through that daemon or with `docker volume rm`.
- A volume without a mark, of 0.4.1 or earlier, and a volume with the mark of this daemon are deleted as before.
- Nothing else changes. Each daemon of one engine lists and mounts each volume of boxfork on it. A create of a name that exists is refused as before. The start, the leftovers and the state file are as before.
- A daemon that sees the mark of another daemon on a container or a volume of its engine writes one warning at its start. It says that the two daemons share the volumes and are one trust domain, and that one daemon for each engine keeps them apart.
- A daemon locks its data directory (`daemon.lock`). A second daemon on the same directory does not start: the two had one mark, and each removed the sandboxes of the other.
- A daemon of the process isolation mode locks `/run/boxfork-process.lock`. A second one in the same container does not start.
  The daemons of the mode give their sandboxes Linux users from one range. Each one picks a user that no sandbox of its own has.
  A sandbox of a second daemon thus got the user of a sandbox of the first, and read its files.
- `save` refuses to write the state file before the start loads its records. No path of the start does that now; the guard keeps it so.

**What was tried and dropped.** A first design gave each daemon only its own volumes. A list, a mount and a delete of the volume of another daemon got `404`, and the name on the engine held the mark.
A volume of 0.4.1 has no mark, and Docker cannot add a label later. So the first start after an upgrade took over the old volumes, with a claim on the engine for each.
The flags `--adopt-volume`, `--release-volume` and `--adopt-volumes` handled the rest.

A file `mark.json` kept the mark when the state file was lost. Two reviews attacked it on Docker with gVisor:

- A start that failed after a state file came back from a backup wrote the state file without its records. The next start removed the containers of the sandboxes.
- Two idle daemons of 0.4.1 upgraded one after the other, and each took every old volume. The client of the second deleted a volume of the first. The claims on the engine closed this.
- `--adopt-volume` took the volume of a daemon that ran, and later the volume of a suspended sandbox of a daemon that ran. A flag that stayed in the settings took a volume back at a later restart.
- With `mark.json`, a lost state file made the containers of the sandboxes leftovers of the same mark: the second start removed them. In the process isolation mode, the folder of a sandbox went.
- The notes for two daemons, followed as written, gave the second daemon an empty `/models`. A downgrade with the new flags did not start.

Each round found a way for an ordinary daemon of one engine to lose sandboxes, in code that every start ran. Two daemons on one engine is a rare setup.
So this release has only the refused delete. A later issue keeps the full design problem.
Its parts are the old volumes after an upgrade, a lost state file, a copy of a data directory, and two daemons at one start.

**Reason.**

- The refused delete stops the loss that the tester found, and touches no other path. A machine with one daemon sees no change: each of its volumes has its own mark, or none.
- The label on the volume keeps the owner with the volume. It needs no record in the state file.
- The locks refuse a second daemon where it can only do harm. The kernel lets a lock go when its process ends, also after a kill.
  The review killed a daemon 200 times during its start, and no lock refused the next start.

**Other choices.** Each daemon with only its own volumes, as above. Not selected for this release: see what was tried.

**Cost.**

- Two daemons on one engine still share the volumes. A client of daemon B lists, mounts, reads and writes a volume of daemon A. Only the delete is refused.
- A volume of 0.4.1 or earlier has no mark, and each daemon deletes it.
- Two daemons on one engine still share the GPUs, the network `boxfork` and the pulled images.
  A daemon holds the GPUs only of the containers of the other daemon that it saw at its start. Thus two daemons can give one GPU to two sandboxes.
- Two containers that share `/run` cannot each run a daemon of the process isolation mode.
- The answer `409 foreign` gives the mark of the other daemon to a client. The mark is not a secret (decision 43).

Source: `DeleteVolume`, `createVolume` and `ForeignError` in [internal/sandbox/volume.go](../internal/sandbox/volume.go). `warnSecondDaemon` in [internal/sandbox/manager.go](../internal/sandbox/manager.go). `LockFolder` and `save` in [internal/sandbox/state.go](../internal/sandbox/state.go), and `Lock` in [internal/sandbox/lock_unix.go](../internal/sandbox/lock_unix.go). The proof script [two-daemons.sh](../scripts/proof/two-daemons.sh).

## 47. A sandbox of the process isolation mode ends with one kill as its own user, and a removal that leaves a process fails

**Context.** A review ran a fork chain in the setup of `boxfork run` on a daemon of the process isolation mode.
The daemon said that the sandbox of the setup was removed, and the chain still ran a minute later, with the network of the setup.
The daemon read the list of processes of the user in `/proc` and killed each process in it.
A program that starts a new process at each step and lets the old one end is always one step ahead of such a list.
A pass that saw only ended processes said that the user had none left.

Releases 0.4.0 and 0.4.1 have this defect. A pause had the same defect.
The System V IPC objects of a sandbox also stayed after its removal, and the next sandbox with the same user owned them.

**Decision.**

- Each place that ends the processes of a sandbox does it in one way: `killAll` in [internal/engine/process/engine_linux.go](../internal/engine/process/engine_linux.go).
  These places are a kill, a removal, a reset, a timeout, the removal of a sandbox of a pool, and a create that fails.
  A start of the daemon that finds a sandbox whose first process is gone is one more.
- The kill is `kill(-1, SIGKILL)` from a process of the user of the sandbox: the helper command `guest signal KILL`, started through the launcher.
  The daemon repeats it and reads `/proc` until no process of the user runs, for a maximum of 30 seconds.
  A pass that finds no process counts only after a kill in one step that worked.
- When a process still runs after that time, the removal fails with an error that says so.
  The record stays, so the user and the folder go to no other sandbox.
- After the kill, the helper command `guest ipcrm` removes the System V IPC objects that the user owns or made, as that user.
  A user that still has such an object goes to no other sandbox.
- A pause sends `SIGSTOP` in the same way, with `guest signal STOP`.

**Reason.**

- **One kill as the user.** The kernel gives a kill to -1 to each process of the caller's user in one pass.
  A fork that is under way does not complete.
  A list in `/proc` cannot do that. Decision 40 stops a sandbox for a copy in the same way.
- **As the user, and not as root.** A kill to -1 from root reaches each process of the container, the daemon too. The launcher refuses root.
- **A failure and not a success.** A removal that says done while a program runs on is the defect itself.
  An error keeps the sandbox in the list, and a later removal tries again.
- **The IPC objects as the user.** Root needs `CAP_SYS_ADMIN` to remove the object of another user. A container with the default rights of Docker does not have it.
  The owner and the maker of an object can remove it without a right.
- **No limit of IPC objects.** A seccomp rule that refuses System V IPC also refuses the programs that use it. The removal gives the same result as a container, whose IPC namespace goes with it.

**Cost.**

- Each kill, removal and pause starts one more process, the helper as the user of the sandbox. That takes a few milliseconds.
- A process in an uninterruptible wait of the kernel for more than 30 seconds makes the removal fail. The sandbox then stays until a later removal works.
- While a sandbox runs, its System V IPC objects are a channel to another sandbox. Their limits are for all sandboxes together.
  [docs/security.md](security.md#what-this-mode-does-not-protect) lists this.
