# Security model

This page is for an operator who decides where to run the daemon, and for a person who changes the code.
It gives the threat model of boxfork: what the daemon trusts, what it does not trust and what it does not protect.
At the end, you know what a sandbox can and cannot do to your host, and which flags close some of the gaps.

An agent writes code and runs it, often before a person reads it.
That code can be wrong, and an attacker can change it with text that the agent reads.
Thus you must treat the code in a sandbox as code from an unknown source.
A set of boundaries keeps such code away from the host, the other sandboxes and the cloud account of the host.
This page gives each boundary, how the daemon makes sure that it holds, and where it does not hold.

To report a security problem, read [../SECURITY.md](../SECURITY.md). Do not open a public issue.

## In short

- The daemon does not trust the code that runs in a sandbox, and this includes the helper process there.
- The project trusts the host, the engine, the daemon and each holder of the API key.
- gVisor is the boundary between a sandbox and the host kernel. Without gVisor, a sandbox is a plain container.
- `--isolation process` makes no container at all: a sandbox is a folder and a Linux user of its own. That mode is for your own code.
- A trusted sandbox is one plain container without gVisor, for your own code only. A request gets one only where the administrator started the daemon with `--allow-trusted`. The flag is off by default.
- A sandbox gets no path of the host, no published port and no privileged mode.
- The daemon makes sure that the engine did what it asked. It does not rely on the answer of the engine to the request.
- With `boxfork run`, the key of the agent is inside the sandbox. The sandbox protects the machine from the agent, not the key.
- On Kubernetes, the API server carries each byte of a port bridge and of a terminal. An admission policy holds the API service to the pods of its sandboxes.
- A control service has each byte of each port bridge and terminal that it carries in clear in its memory. It ends TLS on each connection.
- An MCP session keeps its agent to the sandboxes of the session. That rule prevents accidents between agents, but it is not a wall: the API key opens each sandbox.
- The section "What is not protected" lists the gaps. Read it before you run code from an unknown source.

## Trusted and not trusted

The project trusts each party that controls the host or holds the API key, and it trusts nothing that comes from a sandbox:

| Party | Trusted | Reason |
|---|---|---|
| The host and its root user | Yes | The daemon and the engine run there. |
| Other users of the host | Yes | A user who can use the engine socket controls each container. The daemon does not defend against local users. |
| The engine | Yes | It makes the containers. The daemon checks its results for errors of configuration, not for an attack. |
| The daemon | Yes | It has the engine socket and the API key. |
| A holder of the API key | Yes | The key permits each operation on each sandbox. |
| The API server of Kubernetes and the kubelets | Yes | On Kubernetes they run each command of the API service, and they carry each byte of a port bridge and of a terminal. |
| A model that calls the tools | As the client that gives it the tools | The tools run with the API key of that client. Where the daemon permits trusted sandboxes, a model can ask for one. |
| An image | No | Its content runs only in a sandbox. |
| Each process in a sandbox | No | It runs the code of the agent. |
| The helper in a sandbox | No | Code in the sandbox can stop it, replace its file or write to its output. |

The daemon does not trust the helper, although it puts the helper in the sandbox.
It is the file `/.boxfork/guest`, and after the start the file belongs to the sandbox.
Thus the daemon reads each byte from a helper as data from the sandbox.

## Boundary 1: a sandbox and the host kernel

### The isolation

The isolation keeps the code of an agent away from the host kernel.
`Detect` in [internal/sandbox/manager.go](../internal/sandbox/manager.go) selects it at the start of the daemon:

| `--isolation` | Behavior |
|---|---|
| `auto` (default) | The daemon uses gVisor if it works. If not, it uses plain containers and writes a warning. |
| `gvisor` | The daemon starts only if gVisor works. |
| `container` | The daemon uses plain containers. |
| `process` | The daemon makes no container. A sandbox is a folder and a Linux user of its own. See [The process isolation mode](#the-process-isolation-mode). |

With gVisor, the engine runs each sandbox with the runtime `runsc`.
The system calls of the sandbox then go to the kernel of gVisor in user space, not directly to the host kernel.
Without gVisor, they go to the host kernel. A defect in that kernel is then a way out of the sandbox (see [What is not protected](#what-is-not-protected)).
The mode `process` is the exception in that table: it makes no container, so `Detect` refuses it and the daemon sets the mode up itself.

The flag `--isolation` sets the isolation of the whole daemon.
One request can also ask for the trusted level for one sandbox: a plain container without gVisor.
The daemon refuses that request unless its administrator started it with `--allow-trusted`.
See [The trusted level of one sandbox](#the-trusted-level-of-one-sandbox).

### How the daemon verifies the isolation

The daemon does not rely on the list of runtimes of the engine, because the list can be wrong.
An engine can list a `runsc` runtime that does not work, and an engine can also accept the name and then use a different runtime.
The API of Podman does this. Thus the daemon checks the runtime that each container got:

- At the start, `tryRuntime` starts a trial container with `runsc` and no network.
  The daemon then inspects the trial container and reads the runtime that the engine used.
- If the runtime is different, or the container stops immediately, gVisor does not work.
- At each create, `boot` inspects the new container again. If the runtime is not the expected one, the daemon removes the container and the create fails.
- For a trusted sandbox, the expected runtime is the plain runtime that the daemon selected for that level, for example `runc`.
  Thus a trusted sandbox is never a sandbox under gVisor that reports `trusted`.

Each path that starts a container uses `boot`: a create, a fork, the start of a waiting sandbox, a reset and a wake.
`boxfork info` and the HTTP route `/v1/info` report the isolation that is in use.

### A sandbox keeps its isolation

Each sandbox reports its isolation, and each container that the daemon gives it has that isolation.
The daemon never gives a sandbox a container of another isolation than the sandbox reports.
`containerRefused` in [internal/sandbox/manager.go](../internal/sandbox/manager.go) applies the rule in `boot`, before the daemon makes a container.

An administrator can start the daemon again in another mode, for example with `--isolation container` after `--isolation gvisor`.
The flag `--isolation auto` can also select another mode at a start, when gVisor stops to work.
A sandbox of the earlier mode then stays as it is:

- If it runs, it keeps its container, and it reports the isolation that it has.
- A reset of it gets 409 `sandbox_stuck`. It keeps its container. The reset takes no container from a pool either, because a pool gives a container only to a sandbox of the same isolation.
- A wake of a suspended sandbox gets 409 `sandbox_stuck`. It stays suspended with its files.
- The daemon does not suspend such a sandbox, because it cannot wake again.
- The message names the mode in which the daemon can reset or wake the sandbox, for example `--isolation gvisor`.

This applies in the two directions.
A sandbox under gVisor does not get a plain container, because that is less isolation than it reports.
A sandbox of the isolation `container` does not get gVisor either. Its code can need what gVisor does not have, and its report is then wrong.
To use such a sandbox again, start the daemon in its mode, or kill the sandbox.

A new sandbox gets the isolation of the daemon as it runs now, and reports it.
A fork of such a sandbox that names no level gives copies of the isolation of the daemon now. Each copy is a new sandbox and reports what it runs under.
A snapshot and a fork of a suspended sandbox of that kind also work. They use its saved files and make no container for it.

### Keep gVisor current

A defect in gVisor is a defect in the boundary, so the version of `runsc` on the host matters.

- The installer installs the newest release of gVisor on the day of the installation. It does not update gVisor later, and it does nothing if `runsc` is already there.
- `runsc --version` on the host shows the version. The releases of gVisor have their date as their name.
- On a system with `apt`, the installer adds the package repository of gVisor. Update the package with `apt-get update` and `apt-get install --only-upgrade runsc`.
- On a system without `apt`, the installer takes the archive of the newest release. To update, install the new release as [the documentation of gVisor](https://gvisor.dev/docs/user_guide/install/) says.
- A sandbox that runs keeps the gVisor that started it. To move it to the new version, kill it and create it again.
- A sandbox that waits in a pool is also started. Delete the pool with `boxfork rmpool` and make it again.

When gVisor publishes a fix for a way out of a sandbox, do this update on each host, and then replace the sandboxes that run.
The daemon does not check the version of `runsc` and does not warn about an old one. Issue [#113](https://github.com/mvplab-ai/boxfork/issues/113) is the item for a tested version, a check at the start and a tested update.

### Limits on each container

These limits apply with gVisor and without it.
`Create` in [internal/engine/docker.go](../internal/engine/docker.go) sends them for each sandbox:

| Setting | Effect |
|---|---|
| `no-new-privileges` | A process cannot get more privileges than it started with. |
| Capabilities `NET_RAW`, `MKNOD` and `AUDIT_WRITE` dropped | No raw sockets, no device nodes, no audit records. |
| All capabilities dropped, for a trusted sandbox only | Root in the sandbox has no capability of the host kernel. See [The trusted level of one sandbox](#the-trusted-level-of-one-sandbox). |
| CPU limit | The default is 2 CPUs. |
| Memory limit, with no swap above it | The default is 1024 MiB, or 8192 MiB for a sandbox with a GPU. |
| Process limit | The value of `--pids-limit`. The default is 4096 processes. |
| Mounts of the type `volume` only | The daemon does not send a bind mount. A sandbox cannot get a path of the host. |

The daemon does not ask for a privileged container and does not publish a port.
It accepts an image reference only if the reference matches a fixed pattern and does not contain `..`.

## The trusted level of one sandbox

A trusted sandbox is a plain container without gVisor.
It is the level of one sandbox, which a request asks for with `"isolation": "trusted"`.
The other sandboxes of the same daemon keep the isolation of the daemon, which is gVisor on a host that has it.
`IsolationTrusted`, `level` and `boot` in [internal/sandbox/manager.go](../internal/sandbox/manager.go) are the source.

**A trusted sandbox is not a safe wall against hostile code.** Run only code in it that you wrote or that you trust.

The level is off by default.
The daemon refuses a request for it with 403 `not_permitted` unless its administrator started it with `--allow-trusted`.
Thus, without the flag, no request gets a sandbox without gVisor on a daemon that has gVisor.
With the flag, the daemon writes a warning at its start.
`boxfork info` and the field `allow_trusted` of `GET /v1/info` tell a client if the daemon permits the level.

### It is not the process isolation mode

The two are different things, and one does not replace the other:

- `--isolation process` is a mode of the whole daemon. It is for a rented container that cannot make containers, and each sandbox there is a folder and a Linux user.
- `trusted` is the level of one sandbox on a daemon with a container engine. Each sandbox that does not ask for it keeps the isolation of the daemon.
- A daemon in the process isolation mode has no trusted level. It does not start with `--allow-trusted`, and it answers a request for `trusted` with 501 `unsupported`.

### What a trusted sandbox gives up

The system calls of a trusted sandbox go directly to the kernel of the host. gVisor does not stand between them.
A defect in the host kernel is then a way out of the sandbox.
Through such a defect, the code in the sandbox can take over the machine.
It then controls each other sandbox, the daemon, the API key and the engine.

The settings in the next section make the part of the kernel that the sandbox can reach smaller.
They are not a wall: a defect of the kernel that a process without capabilities can reach goes through them.

### What still holds

`boot` in [internal/sandbox/manager.go](../internal/sandbox/manager.go) and `Docker.Create` in [internal/engine/docker.go](../internal/engine/docker.go) give a trusted sandbox these settings:

| Setting | Effect |
|---|---|
| All Linux capabilities dropped (`CapDrop` `ALL`) | Root in the sandbox has no capability of the host kernel. A sandbox under gVisor drops only three, because there a capability is one of the kernel of gVisor. |
| `no-new-privileges` | A process cannot get more privileges than it started with, also through a program with the setuid bit. |
| The default seccomp profile of the engine | The daemon names no other profile. |
| The limits of CPU, memory, shared memory and processes | The same values as for each other sandbox. |
| The network `boxfork` and the firewall rules for the metadata service | The same rules as for each other sandbox. See [Boundary 4](#boundary-4-the-network). |
| No path of the host, no published port, no privileged mode | The same as for each other sandbox. |
| The check of the runtime | `boot` reads the runtime of the container back, and removes a container that did not get the plain runtime. |

The runtime of a trusted sandbox is the default runtime of the engine, for example `runc` on Docker, or `crun`.
The daemon knows a runtime of gVisor by its program, `runsc` or the containerd shim of `runsc`, also under another name such as `runsc-kvm`.
If the default runtime is one of gVisor, or the engine names no default, the daemon uses `runc`.
If the engine has no plain runtime that it names, the daemon does not start with `--allow-trusted`.

At its start, the daemon then starts one trial container without capabilities under the selected runtime.
If the engine does not run it under that runtime, the daemon does not start.
`DetectTrusted` in [internal/sandbox/manager.go](../internal/sandbox/manager.go) makes this selection and the trial.

Without capabilities, root in a trusted sandbox cannot do these operations.
The proof script tries each of them as root, and each one fails:

- give a file to another user, which `chown` does
- make a device node
- mount a file system
- open a raw socket, which `ping` uses
- set the clock of the machine
- make a limit of resources larger than its hard limit

Under gVisor, root can give a file to another user. In a trusted sandbox it cannot.
For the same reason, the helper cannot give a new empty volume to the user of the image ([Boundary 6](#boundary-6-volumes-and-the-model-cache)).
An image that runs as a user other than root then cannot write to a new volume. The daemon writes a warning to its log.

A program that changes to another user also fails, because root cannot change its groups.
`apt-get` is such a program: `apt-get update` and `apt-get install` fail in a trusted sandbox.
Put the packages that the sandbox needs in its image.
Root can still write files in the directories that root owns, so an install into such a directory works, for example with `pip`.

A trusted sandbox gets the same name servers as each other sandbox of the daemon, in its file `/etc/resolv.conf`.
On a daemon with gVisor these are the servers of `--dns`, or the servers to which the name server of Docker sends its questions.
Thus a name lookup in a trusted sandbox does not find the containers of the other sandboxes. The proof script tries it.

A program can still ask the name server of Docker directly. The name of a container holds no ID of a sandbox, so the answer gives no ID.
[Limits of the trusted level](#limits-of-the-trusted-level) gives what the answer gives.

### Who can use it, and who must not

The level is for a person or a team that runs its own code.
It is for code that does not run under gVisor, or that runs too slowly there.
A simulator is an example. A program that needs a system call that gVisor does not have is another example.

Do not use it for code from an unknown source. These are examples of such code:

- a downloaded program
- a package or a repository that nobody checked
- code that an agent wrote after it read text from others

**Caution:** Do not start the daemon with `--allow-trusted` where a client runs code that you do not trust.
The permission is for each client and each model of the daemon, as the next section says.

### A model can ask for a trusted sandbox

On a daemon with `--allow-trusted`, the tool `sandbox_create` accepts `"isolation": "trusted"`.
Thus a model that a client gives the tools can ask for a sandbox without gVisor, through MCP and through the tool kits.
The code of that model then runs directly on the kernel of the host.

The description of the argument tells the model to ask for the level only when the user asks for it.
It also tells the model never to ask for it for code from an unknown source.
A description is text for a model. It does not stop a model that an attacker steered with text that the model read.
[mcp-and-tools.md](reference/mcp-and-tools.md#the-isolation-of-a-sandbox) gives the argument and its description.

The permission is for the whole daemon. No setting gives it to one API key, one client or one model.
The daemon has one API key ([Boundary 2](#boundary-2-a-client-and-the-daemon)).
Thus an administrator who permits trusted sandboxes permits them to each holder of the key, and to each model that a client gives the tools.

### Snapshots, forks, resets and pools

A trusted sandbox starts only from an image, or from the files of another trusted sandbox.
The daemon refuses a trusted sandbox from a snapshot of a sandbox of another level with 400 `invalid_request`.
The reason is that code under gVisor can write each file of its sandbox, also a program that attacks a kernel.
Under gVisor that program reaches the kernel of gVisor. In a trusted sandbox the same file reaches the kernel of the host.
`startsFrom` in [internal/sandbox/manager.go](../internal/sandbox/manager.go) applies the rule.

These rules follow from it:

- Each snapshot keeps the level of its sandbox as `isolation`. A snapshot that a build before this level took has no level, and it cannot start a trusted sandbox.
- A snapshot starts a sandbox only through the field `snapshot`. The daemon refuses the files of a snapshot in the field `image` with 400, for each level.
  The engine finds an image by its ID, a part of its ID, a digest or a tag, so the name does not tell.
  Thus `fromSnapshot` in [internal/sandbox/snapshot.go](../internal/sandbox/snapshot.go) reads the image that the engine found.
  It refuses an image with the ID of a snapshot. It also refuses an image with the label `boxfork.managed`, which each image saved from a sandbox has.
  - An image that a person built `FROM` the image of a snapshot gets the labels of that image, thus also `boxfork.managed`. The daemon refuses it, because it holds the files of the snapshot, and code in a sandbox wrote them.
  - An image of your own with the label `boxfork.managed` gets the same refusal. The daemon cannot tell it from an image made from a snapshot. Remove the label from the image.
  - A pool of such an image gets the same refusal when you ask for the pool.
  - The check does not see an image that a person built from the files of a snapshot with a different value of the label. Only a person with access to the container engine of the host can build such an image, and that person chose those files. Do not start a trusted sandbox from such an image.
- A sandbox under gVisor can start from a trusted snapshot. That direction gives the code more walls, not fewer.
- A copy of a fork has the level of its original, unless the request names a level. A fork with `"isolation": "gvisor"` gives copies under gVisor, also of a trusted original.
- On a daemon that permits the level, a fork of a sandbox under gVisor that asks for `trusted` gets 400. The daemon refuses it before it saves a file.
- A reset keeps the level of the sandbox. A trusted sandbox cannot reset to a snapshot of a sandbox of another level.
- A pool keeps sandboxes of one level. A create gets a waiting sandbox only from a pool of its own level, and a reset takes a container only from such a pool.

No call changes the level of a sandbox that exists.

### A restart without the flag

The administrator can start the daemon again without `--allow-trusted`.
The trusted sandboxes that exist then stay. Each one keeps its container, still without gVisor, and runs its commands in it.
The daemon writes a warning at its start with the identifiers of those sandboxes.

The daemon makes no new container without gVisor after such a restart:

- A create of a trusted sandbox gets 403 `not_permitted`, also from a trusted snapshot. A create of the default level from a trusted snapshot works, under gVisor.
- A reset of a trusted sandbox gets 403. The sandbox keeps its container.
- A suspended trusted sandbox does not wake. A command gets 403, and the sandbox stays suspended with its files.
- The daemon does not suspend a trusted sandbox that runs, because it cannot come back.
- A fork that keeps the trusted level gets 403. A fork with `"isolation": "gvisor"` works.
- The waiting sandboxes of a trusted pool go at the next pass of the pools, and the daemon starts no new ones. The pool stays, with `ready` 0 and a `last_error` that names `--allow-trusted`.
- A snapshot of a trusted sandbox works, because it makes no container. A snapshot of a suspended trusted sandbox is a second name for its saved files, and the sandbox stays suspended.
- A snapshot of a trusted sandbox keeps the level `trusted`. A sandbox under gVisor can start from it. A trusted sandbox can start from it only when the daemon permits trusted sandboxes again.

The daemon does not kill those sandboxes, because a kill deletes work that nobody can get back.
A kill is a decision for a person: the administrator kills them with `boxfork kill`.
The cost is that each such sandbox keeps its exposure to the kernel of the host until a person kills it.
`New` and `containerRefused` in [internal/sandbox/manager.go](../internal/sandbox/manager.go) are the source.

### Limits of the trusted level

- **A volume carries files across the levels.** A trusted sandbox can mount a volume that a sandbox under gVisor wrote.
  The daemon keeps no record of which sandbox wrote a file in a volume. Do not run a program from such a volume in a trusted sandbox.
- **The name server of Docker answers a direct question.** Docker keeps its own name server at `127.0.0.11` in the network of each container on the network `boxfork`.
  The daemon cannot close that address, because it sets no firewall rule in the network of a container.
  A run on Docker 29.10.2 showed these answers to a trusted sandbox. Under gVisor, that address did not answer.
  - A reverse question (`PTR`) for an address gives the name of the container at that address, for example `boxfork-k3z5x2m7q4wb9t1a`.
    The daemon makes the part after `boxfork-` from random bytes. It holds no ID of a sandbox.
  - A question for that name gives the address of the container.
  - Thus a program can get the address and the name of the container of each sandbox with network, and so the number of these sandboxes.
    It does not see a sandbox without network, because such a sandbox is not on the network `boxfork`.
  - A question for the name `boxfork-<ID>` gets no address, because no container has that name.
  - The ID of a sandbox is in the label `boxfork.id` of its container. A sandbox cannot read the labels, because no sandbox has the socket of Docker.
  - The program gets no file of another sandbox. The rules of the network still stop a connection to the other sandbox.
  - Each sandbox of a daemon with `--isolation container` gets the same answers. Its file `/etc/resolv.conf` names `127.0.0.11` when `--dns` gives no server.
  - A daemon of 0.4.1 or earlier names a container `boxfork-<ID>`, and the answers then give the ID.
    At its start, a daemon of this build gives each such container of a sandbox in its state file a new name. Docker then answers only for the new name.
    The daemon writes a warning for a container that the engine does not rename. That container keeps its old name until a reset or a kill of its sandbox.
  - An ID opens nothing without the API key. Each call of the API needs the key, also a call with the ID of a sandbox.
- **One permission for the whole daemon.** No API key, client or model has a permission of its own.
- **Kubernetes.** The API service on Kubernetes has no trusted level. It answers a request for one with 501 `unsupported`.
- **A daemon of 0.4.1 or earlier.** It has no trusted level. A create, a fork or a pool with `isolation` gets 400 `invalid_request` with `invalid JSON body: unknown field "isolation"`. A tool call gets the same refusal as its result.
  The CLI, the SDKs, the tool kits and `boxfork mcp` of this build send `isolation` as you give it. Thus such a daemon refuses the request, and makes no sandbox of a different level.
- **A daemon with `--isolation container`.** Each sandbox there shares the host kernel already. The daemon accepts `--allow-trusted` there, and a trusted sandbox differs from the others in its capabilities: it has none.
- **Not proven.** Podman, `crun` and a GPU in a trusted sandbox are not proven. See [Not proven](#not-proven).

## The process isolation mode

`--isolation process` makes no container at all.
A sandbox is then a folder and a Linux user of its own.
Its programs are plain processes of the container that the daemon runs in.

The mode is for a machine where boxfork cannot make a container.
Such a machine is a container that you rent from a cloud, an unprivileged pod of Kubernetes, or a runner of a build service.
Docker and gVisor need new namespaces, and such a container cannot make them.
[install.md](install.md#in-a-container-that-you-rent) tells you how to run the daemon there.

**This mode is for your own code.** `--isolation auto` never selects it.
The kernel of the machine is open to each sandbox, and nothing stands in front of that kernel.
The daemon writes a warning at its start, and `boxfork info` reports the isolation `process`.

**Use release 0.5.0 or later for this mode.**
Releases 0.4.0 and 0.4.1 have a security defect, and 0.5.0 corrects it.
A sandbox that was killed, removed or reset left a process that ran, with the network of that sandbox.
This occurred for a program that started a new process at each step and let the old one end ([decision 47](decisions.md#47-a-sandbox-of-the-process-isolation-mode-ends-with-one-kill-as-its-own-user-and-a-removal-that-leaves-a-process-fails)).

Release 0.4.0 had two more defects of the mode, and 0.4.1 corrects both ([#156](https://github.com/mvplab-ai/boxfork/issues/156)):

- A sandbox with a GPU did not get the use of its GPU. See [The GPUs of a sandbox](#the-gpus-of-a-sandbox).
- A sandbox got the user of an account of the image in one run, and then it owned the files of that account. See [The users of sandboxes](#the-users-of-sandboxes).

The engine of the mode is [internal/engine/process](../internal/engine/process).
The confinement of each process is in [internal/guest/confine_linux.go](../internal/guest/confine_linux.go).

### What keeps two sandboxes apart

The daemon starts each process of a sandbox through the launcher of the helper, `guest confine`.
The launcher applies each layer below between the fork and the exec of the program.
It execs nothing when one layer fails, so a program that the daemon cannot confine does not run.
The engine starts a process in a sandbox in no other way.

| Layer | What it does |
|---|---|
| A Linux user for each sandbox | The kernel refuses a read of the files, a signal and a read of the environment of another user. The environment of a process is in `/proc/<pid>/environ`, and only the user of the process reads that file. No two sandboxes have the same user. A user goes to a later sandbox only after each process and each System V IPC object of the earlier one is gone. No sandbox gets the user or the group of an account of the machine. See [The users of sandboxes](#the-users-of-sandboxes). |
| Landlock | A sandbox writes only in its own folder and in the volumes that it mounts read-write. It reads the rest of the machine and runs the programs of the machine. Where the kernel governs ports, a sandbox listens only on the TCP ports of its own range, and a sandbox without a network connects to no TCP port. |
| A seccomp filter | The filter refuses the system calls that a sandbox does not need. It also reads the arguments of `socket`, `socketpair` and `clone`, so a sandbox makes only the sockets that Landlock governs and no namespace. [The seccomp filter](#the-seccomp-filter) gives each rule. |
| No new privileges | A program with the set-user-id bit gives no more rights. |
| A limit of processes | `--pids-limit` is the number of processes that the user of one sandbox can have at one time. The default is 4096. Linux counts each thread against it, and a library such as OpenBLAS starts a thread for each CPU. |
| A limit of open files | One process of a sandbox has a maximum of 8192 open files. |

### The users of sandboxes

Each sandbox gets a Linux user and a group with the same number.
`uidWindow` and `nextUID` in [internal/engine/process/alloc.go](../internal/engine/process/alloc.go) select the number.
The range comes from `/proc/self/uid_map`, the users that the container maps:

| The container maps | The users of sandboxes |
|---|---|
| Each user, as a container outside a user namespace does | 500000 to 1500000 |
| The users from 40000 to 59999, as a user namespace of 65,536 users does | 40000 to 59999 |
| Neither range in full | The widest range of mapped users, from user 1000 up |

An image keeps accounts of its own, and a sandbox with the user of an account owns the files of that account.
An image adds the accounts of people from user 1000 up, and the Linux distributions keep users from 60000 up, such as `nobody` with 65534.
So the range of a user namespace is between the two.

At each create, the daemon reads `/etc/passwd` and `/etc/group`.
It gives no number that an account has as its user, as its group, or that a group has.
The lines `boxfork<number>` that the daemon writes for its own sandboxes do not count.
It also gives no user that a process of the machine has.
Section 1 of [scripts/proof/process.sh](../scripts/proof/process.sh) puts an account at the start of each range, and measures that no sandbox gets it.

**Caution:** The daemon does not see a number that owns files and has no account.
The owner of the files of a volume of the host can be such a number.
Do not give such files a number in the range of the sandboxes.

Release 0.4.0 gave users from 1000 up in a container of 65,536 users, and did not read the lists of accounts.
In the first container of a cloud that ran it, the first sandbox got the user of the account `ubuntu` of the image.
Release 0.4.1 corrects this.

### What another sandbox reads of a process

The daemon gives the launcher its confinement spec on a pipe, descriptor 3, and not on its command line.
The launcher reads the spec and closes the pipe before it execs the program.
So no part of the spec is on a command line: not the environment, the user, the folder, the ports or the volumes.
The command line of a launcher is only `/.boxfork/guest confine -- <program> <arguments>`.

The command line of a process is not hidden.
Each sandbox reads the command line of each process of the machine, also the programs of the other sandboxes and their arguments.
This is a limit of the mode.
Do not put a secret in the arguments of a command. Give it in the environment of the sandbox or of the command.

Section 12 of [scripts/proof/process.sh](../scripts/proof/process.sh) measures this.
A watcher in one sandbox reads each command line and each environment that it can, again and again.
The script then makes a second sandbox with a secret in its environment.
In that sandbox it runs 40 commands, a session with a terminal, a session without one, and a port bridge.
The watcher sees the command lines of the launchers, and the secret is on none of them.

### The seccomp filter

The filter is in [internal/guest/confine_filter.go](../internal/guest/confine_filter.go), and the numbers of the calls are in [internal/guest/confine_calls.go](../internal/guest/confine_calls.go).
For most calls the filter is a list of refusals, and not a list of what is permitted.
The reason is that a sandbox runs your own programs: a compiler, a package manager, the runtime of a language.
Nobody can keep a list of the calls that those programs make.

The filter refuses these calls with `EPERM`:

- `ptrace`, `process_vm_readv` and `process_vm_writev`, which read or write another process.
- `mount`, `umount2`, `pivot_root`, `chroot`, `unshare`, `setns`, and the newer calls that mount a filesystem.
- The calls that load a kernel module or start another kernel, and `bpf` and `perf_event_open`.
- The keys of the kernel: `add_key`, `keyctl` and `request_key`.
- The calls for the swap, the clock, the accounting, the log and the restart of the machine.
- `name_to_handle_at` and `open_by_handle_at`, which open a file by its number and not by its path.
- `userfaultfd`, and the three calls of `io_uring`.
- On amd64 only: `iopl`, `ioperm` and `modify_ldt`.

The filter reads the arguments of these calls:

| Call | Answer of the filter |
|---|---|
| `socket`, `socketpair` | It permits only the sockets of the table in [The sockets that a sandbox can make](#the-sockets-that-a-sandbox-can-make). |
| `clone` | `EPERM` when the flags hold a `CLONE_NEW*` flag, which makes a namespace. A plain fork, a thread and `posix_spawn` go through. |
| `clone3` | `ENOSYS`, the answer for a call that the kernel does not have. The flags of `clone3` are behind a pointer, and a filter cannot read them. |
| `sendto`, `sendmsg`, `sendmmsg` | In a sandbox without a network: `EOPNOTSUPP` when the flags hold `MSG_FASTOPEN`. See [A sandbox without a network](#a-sandbox-without-a-network). |

#### The sockets that a sandbox can make

Landlock governs TCP and nothing else.
Its port rules do not govern UDP, SCTP or multipath TCP.
Multipath TCP is a protocol of its own in the family and the type of TCP.
A sandbox that makes such a socket is not held to its range of ports, and a sandbox without a network then reaches the network.
So the filter permits only these sockets:

| Family | Type | Protocol | Every sandbox | A sandbox with a network |
|---|---|---|---|---|
| `AF_UNIX` | Each type | 0 | Permitted | Permitted |
| `AF_NETLINK` | Each type | 0, which is `NETLINK_ROUTE` | Permitted | Permitted |
| `AF_INET`, `AF_INET6` | `SOCK_STREAM` | 0 or `IPPROTO_TCP` | Permitted | Permitted |
| `AF_INET`, `AF_INET6` | `SOCK_DGRAM` | 0, `IPPROTO_UDP`, and `IPPROTO_ICMP` or `IPPROTO_ICMPV6` for `ping` | Refused | Permitted |
| Each other socket | | | Refused | Refused |

`socketpair` makes only a pair of `AF_UNIX` sockets.
Neither amd64 nor arm64 has the call `socketcall`, so a program has no second way to make a socket.

The filter ignores the flags `SOCK_NONBLOCK` and `SOCK_CLOEXEC` in the type of a socket.
Each other flag in the type makes a type that the filter does not permit.
A refusal gives the answer that the kernel gives for a socket that it does not have:

- A family that the filter does not permit: `EAFNOSUPPORT`.
- A type that the filter does not permit: `ESOCKTNOSUPPORT`.
- A protocol that the filter does not permit: `EPROTONOSUPPORT`.

These answers matter for a program that tries a second kind of socket after a refusal.
`net.Listen` of Go asks for multipath TCP first, and it uses plain TCP after the answer `EPROTONOSUPPORT`.

So the filter refuses multipath TCP, SCTP, UDP-Lite, raw sockets, `AF_PACKET`, `AF_ALG`, `AF_VSOCK` and `AF_SMC`.
It also refuses the netlink protocol `sock_diag`, which lists the sockets of all sandboxes.
Section 6 of process.sh measures the refusal of multipath TCP, SCTP, `AF_PACKET`, `AF_ALG` and `sock_diag`.
It also measures that a `NETLINK_ROUTE` socket and a pair of `AF_UNIX` sockets are made, and that a pair of `AF_INET` sockets is refused.

#### `clone` and the namespaces

A process in a namespace of its own has capabilities in that namespace.
So the filter refuses `unshare` and `setns`, and it refuses `clone` when the flags make a namespace.
It answers `clone3` with `ENOSYS`, and the C library then uses `clone`.

A fork, a thread and `posix_spawn` work under the filter.
Section 5 of process.sh measures this for glibc and for Go: a fork, a thread, a program through `subprocess` and a program through `posix_spawn`.
A run by hand in the image `python:3.12-alpine` showed the same with musl.

A container with the default rights of Docker has the seccomp profile of Docker.
That profile refuses the namespace flags of `clone`, and `clone3`, before the filter does.
There the filter is the second layer, and a run in such a container cannot show what the filter alone refuses.
`TestTheFilterOfEachInstructionSetAnswersEveryCallAsItShould` in [internal/guest/confine_filter_test.go](../internal/guest/confine_filter_test.go) runs the program of the filter itself, for amd64 and for arm64.

#### Programs of another instruction set

A program of another instruction set makes its calls with other numbers.
So the filter refuses each call of such a program, and such a program does not run in a sandbox:

- On amd64, a 32-bit program for i386 does not run.
- On amd64, the calls of a program of the x32 ABI are refused as well.
  The kernel names an x32 call to the filter as an amd64 call, with the bit `0x40000000` in its number.
  The filter refuses each call with that bit.
- On arm64, a 32-bit program for AArch32 does not run.

### Where a sandbox writes files

A sandbox writes only in its own folder and in the volumes that it mounts read-write.
This holds for its programs, and it holds for a file that a client puts in the sandbox.
The sandbox reports the folder as `workdir`, and `boxfork ls` shows it in the column `WORKDIR`.
A command that names no directory starts there.

The folder changes at a reset and at a wake from a suspension, because the daemon then makes the sandbox again from a copy.
Read `workdir` again after each of them.

The daemon refuses a file request that writes outside those paths: a write, a new directory, a remove or a rename.
The answer is 403 with the code `permission_denied`, and the message names the folder and the writable volumes.
A read of a file outside the folder works where the user of the sandbox can read the file.

A terminal session can start in another directory, and it finds a program by its name on the `PATH` of the sandbox.
The launcher uses the directory, the name and the `PATH` only after all of its steps.
These steps are the user, no new privileges, Landlock and the seccomp filter.
Thus a session gets no access from them.

Landlock does not govern a change of directory. So a session and a command keep to one rule for the directory that they start in.
After the change of directory, the launcher, or the helper for a command, finds the directory that the path names after each link.
A directory below the folder of the engine starts nothing, except below the folder of the sandbox and below its volumes.
Thus a folder of another sandbox that its mode opens to each user is no place to start. Each other directory, `/` and `/tmp` too, is one.

`StartRule` in [internal/guest/confine.go](../internal/guest/confine.go) is the rule.
For a command, the helper checks the path before the start.
So a link that the sandbox changes in that moment can take the command to another directory, where the sandbox has no access either.

A file on the `PATH` can have a mode that lets the sandbox run it, where Landlock does not.
The launcher then tries the next one, as `execvp` does.

The launcher also refuses a spec with a field that it does not know, and then it starts nothing.
A field of a later build can make the confinement stronger, and a launcher that dropped it confines less.
The daemon puts its own launcher on the machine before it starts a process, so the two are one build.

Sections 1 and 2 of [scripts/proof/process.sh](../scripts/proof/process.sh) measure this.
The `workdir` of a sandbox is the directory in which its commands start.
A copy to `/tmp` is refused with the folder in the message, and a copy into the folder works.

Tests in [internal/engine/process/engine_linux_test.go](../internal/engine/process/engine_linux_test.go) start a session and a command in the folder of another sandbox.
They do it at the mode 0700 and at the mode 0777, and in `/`, `/tmp` and a volume.
The program does not start in either case. The tests also show that the look-up runs as the user of the sandbox.

### `boxfork run` in this mode

`boxfork run` works against a daemon in this mode. [cli.md](reference/cli.md#a-run-in-the-process-isolation-mode) gives the command.
These rules keep the run inside the rights that a sandbox of the mode has:

- **Nothing runs as root.** The agent is a program of the container, and the command installs nothing.
  A setup line runs as the user of the sandbox, in its folder.
- **The copy in writes as the user of the sandbox.** The copy writes each file through the helper, and the launcher started the helper with the rules of the sandbox.
  A link in the folder that points outside it thus takes the copy nowhere.
  A link in the project is not copied and not followed, as in each mode.
- **The copy out writes only below the directory of `--out`.** It is the copy of [What comes back from a sandbox is not trusted](#what-comes-back-from-a-sandbox-is-not-trusted).
  A link of the agent stays in the sandbox, and nothing of the file that it names comes out.

  The copy reads within `work` and follows no link there.
  So a file that the agent changes to a link after the listing brings nothing either.
  The copy out reads as the user of the sandbox. Thus it reads only files that the agent can read itself.
- **The cache is shared.** The snapshot of a setup line is the folder after that line: each file that the line wrote in the home of the program.
  It holds no file of the project. It is not kept apart for each project or each person.

  Each client with the API key can list it and remove it.
  Such a client can also make a snapshot with the mark of a run, and the next run of that line starts from it.
- **The command says the limit of the mode.** Its first line says that the sandbox shares the kernel of the container.
  A run on a daemon of another mode does not write that line.

The part of [scripts/proof/run.sh](../scripts/proof/run.sh) for this mode measures each rule in a container with the default rights of Docker.
A setup makes `work` a link to a folder outside the sandbox that each user can write.
The copy of the project then stops with `permission denied`, and that folder stays empty.
A project with a link to that folder puts nothing in it. An agent that makes links to `/etc` gets no link and no file of `/etc` back through `--out`.

A program that changes a file of `work` to a link to `/etc/passwd` while `--out` reads gets nothing of that file out in six rounds.
`TestAReadWithinTheWorkBringsNothingThroughALinkSwappedIn` in [internal/guest/within_linux_test.go](../internal/guest/within_linux_test.go) holds the rule over 3000 rounds.

### A snapshot and a volume in this mode

A snapshot of this mode is a copy of the folder of the sandbox.
A sandbox writes only in that folder, so the copy holds each change that the sandbox made, and nothing else.
With a container, a sandbox writes in each place of its filesystem that it owns.
The snapshot of such a container must catch all of it.

The copy keeps the content of each file and each directory, but not each property of them.
`copyTree` in [internal/engine/process/sys_linux.go](../internal/engine/process/sys_linux.go) makes it:

- The permission bits go through the umask of the daemon, so the copy does not always have the same bits.
- The set-user-id bit, the set-group-id bit and the sticky bit are not in the copy.
- A sparse file stays sparse where the filesystem copies the holes. On overlayfs over xfs, a file of 100 MiB with no data took no space in the copy.
  On tmpfs, the same file took 100 MiB in the copy. These two are measured.
- The copy keeps the time of the last change and the time of the last access of each file, directory and link.
- Extended attributes and access control lists are not in the copy.
- Two hard links to one file become two separate files.
- A socket, a named pipe and a device file are not in the copy.
- A symbolic link is copied as a link. The copy does not follow it.
- Each file of the copy belongs to the user of the sandbox that gets the copy.

The daemon stops each process of the sandbox before the copy, in one step.
A process of the user of the sandbox, which the launcher starts with the confinement of the sandbox, calls `kill(-1, SIGSTOP)`.
The kernel gives that signal to each process of the user in one pass.
A fork that is under way at that moment is undone and made again later.
So a program that starts a new process at each step and lets the old one end cannot run past the stop.
A list of the processes and a signal to each one is always one step behind such a program.

The daemon then waits until the kernel says that each process is stopped.
A process in an uninterruptible wait of the kernel counts as stopped where the stop waits for it.
Such a process runs no code of its own before it stops.
A process that does not stop within 1 second refuses the snapshot, the fork or the reset.
The error says that a program of the sandbox did not stop, and it names the first few.

Each way out, a refusal and a failure of the copy too, lets each process of the sandbox carry on.
A daemon that was killed during a copy lets each sandbox carry on at its next start.
It continues each sandbox whose record says that the user did not pause it.

The copy also reads nothing outside the folder where a process runs on, so the copy does not depend on the stop.
It opens each name through the descriptor of its directory, with `O_NOFOLLOW`.
A directory or a file that a program changes to a link is thus a link when the copy opens it.
The copy copies a link as a link.
Thus a file of the daemon, for example its API key, cannot get into a snapshot, a fork, a reset or a wake.

`TestACopyOfAFolderReadsNothingThroughALinkSwappedIntoIt` holds this over 3000 copies.
`TestASnapshotHoldsASandboxThatChangesItsProcessAtEachStep` takes 20 snapshots of a sandbox whose program starts a new process about 3000 times a second.
Each one is of a sandbox that stands still, and the program goes on after it.

A writable volume is not in a snapshot.
A volume is a folder of the machine that outlives the sandbox, and other sandboxes mount the same folder.
So what a sandbox wrote in a volume is not in a copy of its own folder.

Two sandboxes that mount one writable volume write there as their own users.
The folder of the volume has the mode 0777 and the sticky bit.
Each sandbox makes its own files there and reads the files of the other.
Neither one writes over a file that the other made.
The sticky bit keeps each one from a delete and from a rename of the files of the other.

The engine reads the mode back from the kernel after it sets it, and refuses the mount when the sticky bit is not there.
These answers are measured: section 11 of [scripts/proof/process.sh](../scripts/proof/process.sh) does each of the four actions.

A sandbox that wants a file that the others can change makes that file writable itself.

**Caution:** This is not the behavior of a volume with a container.
There each sandbox runs as the user of its image, which is the root user in most images.
Two such sandboxes write over the files of each other in a shared volume.

### When a sandbox of this mode ends

A kill, a removal, a reset and a timeout end each process of the sandbox in the same way.
A create that fails ends them in the same way.
So do the removal of a sandbox of a pool and a start of the daemon that finds a sandbox whose first process is gone.

1. The daemon starts the helper command `guest signal KILL` as the user of the sandbox, through the launcher.
   That process calls `kill(-1, SIGKILL)`. The kernel gives the signal to each process of the user in one pass.
   A fork that is under way at that moment does not complete. The launcher refuses root, so the kill never gets to a process of the daemon.
2. The daemon reads `/proc` until no process of the user runs, for a maximum of 30 seconds.
   A pass that finds no process counts only after a kill in one step that worked.
3. The daemon starts the helper command `guest ipcrm` as the same user. It removes the System V IPC objects of the user.
   Root cannot remove the object of another user without `CAP_SYS_ADMIN`.
   A container with the default rights of Docker does not have that right.

If a process of the user still runs after 30 seconds, the removal fails with an error that says so.
The sandbox then stays in the list, and its user and its folder go to no other sandbox.
The next removal tries again.

**Releases 0.4.0 and 0.4.1 have a defect here.** Their daemon read the list of processes in `/proc` and killed each process in it.
A program that starts a new process at each step and lets the old one end is always one step ahead of such a list.
Such a program ran on after the daemon said that the sandbox was removed. It kept the network of that sandbox.
Those releases also left the System V IPC objects of a sandbox, and the next sandbox with the same user owned them.

`TestARemovalEndsEveryProcessOfTheSandbox` in [internal/engine/process/engine_linux_test.go](../internal/engine/process/engine_linux_test.go) does 150 removals of sandboxes that run such programs.
With the way of 0.4.1, 59 of the 150 removals left a process that ran on. Now no removal does.
Section 8b of [scripts/proof/process.sh](../scripts/proof/process.sh) does the same against a daemon, with a kill, a reset, a pause and a timeout.

A pause sends `SIGSTOP` in the same way, with `guest signal STOP`. In 0.4.1, a pause of such a program did not stop it.

A removal removes these:

- Each process of the user of the sandbox.
- The folder of the sandbox, with its directory for temporary files.
- The shared memory segments, the sets of semaphores and the message queues of System V that the user owns or made.
- The line of the user in `/etc/passwd` and in `/etc/group`.

A removal leaves these:

- The files that the sandbox wrote in a volume. They belong to the number of its user, and a later sandbox with the same user owns them.
  With a container, each sandbox has the same user of its image, so each sandbox that mounts the volume owns them.
- A shared memory segment that a process of another user holds. It stays until that process lets it go.
  Until then, the user of the removed sandbox goes to no other sandbox.
- A file, a pipe or a socket that a process of another sandbox got from the removed sandbox, for example over an abstract Unix socket.
  The kernel keeps it while a process holds it, also after the daemon deleted the folder.

These are not there to remove:

- A POSIX message queue. Landlock refuses one to a sandbox. `TestARemovalLeavesNoIPCObjectOfTheSandbox` measures that refusal.
- A file in `/tmp` or `/dev/shm` of the machine. No sandbox writes there.
- An abstract Unix socket. It has no file, and it goes with the last process that holds it.
- A key of the kernel. The seccomp filter refuses `add_key`, `keyctl` and `request_key`.

The stop of the daemon ends no sandbox. Its processes continue, and the next start of the daemon finds them again.

### What the daemon needs for this mode

The daemon refuses the mode at its start, and says what is missing, in each of these cases:

- It is not the root user in its container. It gives each sandbox a Linux user of its own, and that needs root.
- The kernel has no Landlock.
- The kernel takes a Landlock ruleset and then holds a process to none of it. The daemon measures this and does not read it off the ABI.
- The kernel takes no seccomp filter.
- `/proc` is not mounted. The daemon finds the processes of a sandbox there.

### What this mode does not protect

Each item here is a gap of this mode. Read each one before you select the mode.

- **The kernel of the machine.** Each sandbox calls that kernel directly. A defect in it is a way out of the sandbox, as it is with `--isolation container`.
- **No limit on memory and no limit on CPU.** The control groups of a container that you rent are read-only, so the daemon sets no limit. One sandbox can take the memory of all the others.
  The daemon refuses a request for `cpus` or `memory_mb` with 400 `invalid_request`, and a sandbox reports 0 for both, which means no limit.
- **Resources that all sandboxes share.** One sandbox can use up each of these for all the others:
  - The table of processes. `--pids-limit` holds each sandbox, but nothing holds all sandboxes together. Many sandboxes add up against `pid_max` of the machine, and then no process starts.
  - The table of open files. One process of a sandbox has a maximum of 8192 open files, but nothing limits the open files of all processes together.
  - The disk. Nothing limits the size of the folder of a sandbox or of a volume, so one sandbox can fill the disk of the data directory.
  - The inodes. A sandbox can make small files until the filesystem has no inode left, while the disk still has space.
- **One network for all sandboxes.** The sandboxes are on the network of the container that the daemon runs in.
  A sandbox with a network connects to each TCP port that the container reaches, also to a port of another sandbox.
- **UDP ports.** Landlock governs TCP and not UDP. A sandbox with a network takes each free UDP port, also a port in the range of another sandbox.
  Section 6 of process.sh measures this.
- **The interfaces and the routes of the machine.** The filter permits a netlink socket of `NETLINK_ROUTE`, because the C library reads the names and the addresses of the interfaces over it.
  So a sandbox reads the interfaces, the addresses and the routes of the machine.
  A change to them needs `CAP_NET_ADMIN`, which a sandbox does not have.
- **The metadata service of the cloud.** The daemon cannot keep the sandboxes from it, because a rule for their traffic is a rule for its own traffic.
  Keep the container itself away from that service, and start the daemon with `--block-metadata off`.
- **The GPUs, in part.** Landlock holds a sandbox to the device files of its own GPUs.
  But all GPU sandboxes share the control files of the driver, and the memory of a GPU is not divided.
  [The GPUs of a sandbox](#the-gpus-of-a-sandbox) gives what Landlock holds and what it does not hold.
- **The list of processes.** A sandbox reads the processes of the other sandboxes in `/proc`, with their command lines.
  [What another sandbox reads of a process](#what-another-sandbox-reads-of-a-process) gives what is not on a command line.
- **Reads between sandboxes have two walls, and the second has a cost.** [Two walls for reads](#two-walls-for-reads) gives both.
- **The list of users.** A sandbox reads the list of users of the machine, so it sees that the other sandboxes exist.
- **System V IPC.** A sandbox makes shared memory segments, sets of semaphores and message queues of System V.
  The kernel has one set of these for the whole container. An object that its owner opens to each user is a channel from one sandbox to another.
  The limits of the kernel on these objects are for all sandboxes together, so one sandbox can use them up for the others.
- **Abstract Unix sockets.** The mode does not scope them, so such a socket is a channel from one sandbox to another.
  Landlock ABI 6 can scope them. The daemon does not ask for that scope, because the daemon then cannot end what a terminal session left running.
- **Shared memory of the machine.** `/dev/shm` is one directory for the whole machine, and no sandbox writes there.
  A sandbox that shares memory between its own programs does it in its own folder.
- **The environment of the daemon.** A sandbox gets only `PATH`, `LD_LIBRARY_PATH`, `LANG`, `LC_ALL`, `TZ`, the `NVIDIA_*` and `CUDA_*` variables, and the names of `--pass-env`.
  The daemon sets `CUDA_VISIBLE_DEVICES` and `NVIDIA_VISIBLE_DEVICES` of each sandbox itself, to the GPUs of that sandbox.
  The rest of that environment often holds a token of the owner of the container, so no other variable reaches a sandbox.
  Do not name a variable with a secret in `--pass-env`. Section 1 of process.sh measures that a token of the daemon does not reach a sandbox.
- **The `/tmp` of the machine.** Nothing writes there. Each sandbox gets a directory of its own for temporary files, and `TMPDIR` in the sandbox names it.
- **A program of another instruction set.** The seccomp filter refuses each call of such a program.
  So a 32-bit program for i386 or for AArch32 does not run in a sandbox.
  On amd64, each call of a program of the x32 ABI is refused as well.
- **A debugger.** The filter refuses `ptrace`, `process_vm_readv` and `process_vm_writev`, so a debugger cannot attach to a process.
  A program can still read and write the memory of a process of its own sandbox through `/proc/<pid>/mem`.
  The kernel can permit it, because the two processes have the same user.
  It cannot do that to a process of another sandbox.

The gaps of [What is not protected](#what-is-not-protected) hold for this mode as well.

### Two walls for reads

The Linux user is the first wall: the folder of each sandbox has the mode 0700.
Landlock is the second wall.
A sandbox reads each entry of `/` but one: the entry that leads on to the folder of the engine.
The same holds in each directory on the way to that folder.
In the folder of the engine, a sandbox reads only its own folder and the volumes that it mounts.

`readPaths` in [internal/engine/process/confine.go](../internal/engine/process/confine.go) makes this rule.
The same rule keeps each sandbox from the NVIDIA device files in `/dev`. See [The GPUs of a sandbox](#the-gpus-of-a-sandbox).

So a folder that its owner opens to all users stays closed to another sandbox.
A volume that a sandbox did not mount stays closed to it, also a file there that all users can read.
Section 3 and section 11 of [scripts/proof/process.sh](../scripts/proof/process.sh) measure both.

The daemon makes the link of a volume as root, at the path that the client gives.
A folder on that path can belong to a sandbox, such as a folder in a shared volume.
That sandbox can put a link in the place of its folder, and root then makes the link in a folder that the sandbox selects.
It can also put a link of its own in the place of the link of the volume.

So the daemon makes the link only in a folder that belongs to root and that only root can write.
A folder that all users can write is permitted if it has the sticky bit, such as the folder of a volume or `/tmp`.
The daemon opens the folder, examines it, and makes the link in that open folder.
Thus a change of the path between the two steps has no effect.
`mountFolder` in [internal/engine/process/engine_linux.go](../internal/engine/process/engine_linux.go) does this.

The rule of a volume is for the folder of the volume, and not for the path that the client mounts it at.
The launcher opens each path of its rules as root, before it changes to the user of the sandbox.
The kernel follows each link on that path, and the folder of the volume is a path that only root can change.
`volumeFolder` in [internal/engine/process/confine.go](../internal/engine/process/confine.go) makes this rule.
Section 11b of the proof mounts a volume in a folder of a sandbox, and the daemon refuses it.

This wall has a cost:

- A sandbox cannot list `/`, or a directory on the way to the folder of the engine. For the default data directory, `/var/lib` is such a directory.
  On a machine with NVIDIA device files, a sandbox cannot list `/dev` either.
- A program does not read an entry that the machine makes in such a directory after the program started. The next program reads it.
- The rule does not follow a link in such a directory. A link that leads to a place that no other entry gives is not readable.
- A second path to the folder of the engine, such as a bind mount, goes around this wall. There the user still holds.

### The GPUs of a sandbox

A program uses an NVIDIA GPU through device files.
These are the control files of the driver, such as `/dev/nvidiactl` and `/dev/nvidia-uvm`, and one file for each GPU, `/dev/nvidia<minor>`.
In a container that a cloud rents, each user can read and write these files.
So the user of a sandbox does not keep it from a GPU. Landlock does.
[internal/engine/process/gpu.go](../internal/engine/process/gpu.go) and `devices` in [confine.go](../internal/engine/process/confine.go) make these rules:

- The read rules of each sandbox leave out each file of `/dev` whose name starts with `nvidia`.
  Thus a sandbox without a GPU cannot open one of them, also to read.
- A sandbox with GPUs gets rules to read and write `nvidiactl`, `nvidia-uvm`, `nvidia-uvm-tools` and `nvidia-modeset`, and the file of each GPU that it got.
  The rules also permit an `ioctl` to these files where Landlock governs an `ioctl`, from ABI 5.
- A sandbox with one GPU of two has no rule for the file of the other GPU.

A read rule alone is not sufficient.
The driver takes its calls on a file that a program opened only to read, and Landlock below ABI 5 does not govern those calls.

The daemon knows a GPU by its UUID, as `nvidia-smi` and the GPU allocator give it.
The driver gives the UUID and the minor number of each GPU of the host in `/proc/driver/nvidia/gpus/<bus>/information`, as `GPU UUID` and `Device Minor`.
The file of the GPU is `/dev/nvidia<Device Minor>`.
The index of `nvidia-smi` is not that number.
In a container with the eighth GPU of a host, the index is 0 and the file is `/dev/nvidia7`.

The driver can leave out the UUID, or the file can be missing from the container.
Then the daemon refuses the GPU with 409 `gpu_unavailable` and the reason.
It does not give the sandbox each GPU instead.

The daemon sets `CUDA_VISIBLE_DEVICES` and `NVIDIA_VISIBLE_DEVICES` of each sandbox to the UUIDs of its GPUs.
A sandbox without a GPU gets an empty `CUDA_VISIBLE_DEVICES` and `NVIDIA_VISIBLE_DEVICES=void`.
The values of the container that the daemon runs in do not reach a sandbox, and a create request does not change them.

These rules do not hold all of a GPU:

- All GPU sandboxes share the control files, and send their calls through them to the one driver of the host.
- The memory of a GPU is not divided. A GPU has one sandbox at a time, and the daemon does not clear its memory between two sandboxes.
- A second device file of a GPU at a different path, outside `/dev`, goes around these rules. A sandbox cannot make one, because it has no `CAP_MKNOD`.
- No sandbox gets the files of `/dev/nvidia-caps`, so MIG and other capabilities of the driver do not work in a sandbox.
- The check of `--gpu-check` is `off` without the flag in this mode, and the daemon refuses `require`.
  The daemon finds the file of each GPU itself, before the create.
  A sandbox cannot list `/dev`, so where `nvidia-smi` is not in the container, the helper has no way to look at the GPUs.

These rules ran in a Pod of Runpod with two NVIDIA A40, on kernel 6.8 with Landlock ABI 4.
Two sandboxes with one GPU each ran a matrix product of 4096 by 4096 in PyTorch, one after the other and at the same time.
Each one saw one GPU, its own, with its own UUID. A sandbox without a GPU saw none.

`nvidia-smi` in a GPU sandbox listed only its own GPU, also with `NVIDIA_VISIBLE_DEVICES=all`.
A sandbox that set `CUDA_VISIBLE_DEVICES` to the UUID of the GPU of the other sandbox got no GPU.
So NVML and CUDA work when Landlock refuses the file of a different GPU and a sandbox cannot list `/dev`.

Release 0.4.0 permitted each sandbox to read the whole of `/dev`, and to write none of these files.
So a sandbox with a GPU did not get the use of it, and each sandbox opened the file of each GPU to read.
Release 0.4.1 corrects this.

### Whether the kernel holds a sandbox to its own ports

Each sandbox gets a range of 32 TCP ports of its own, and Landlock is what holds a sandbox to that range.
The seccomp filter holds a sandbox to the sockets that Landlock governs, which are the sockets of plain TCP.
A kernel can report a Landlock ABI, take the rules of a range without a word, and then hold nothing to them.
So the daemon measures this at its start and reports the answer as it is: the fields `kernel.landlock_abi`, `kernel.ports` and `kernel.ports_why` of `boxfork info` and `GET /v1/info`.

`Enforces` in [internal/guest/confine_linux.go](../internal/guest/confine_linux.go) does the measurement on one thread of the daemon, and it gives up that thread after.
It holds the thread to a Landlock ruleset that the code of a sandbox makes, with no path and no port permitted.
It also holds the thread to the seccomp filter of a sandbox with a network.
On that thread it tries four things on a port that no rule permits:

1. A `bind` call.
2. A listener of the Go library.
3. A `connect` call.
4. A connection of the Go library.

`kernel.ports` is `true` only when the kernel refuses all four, because a program in a sandbox uses whichever of them it likes.

The filter is a part of the measurement because of multipath TCP.
Landlock does not govern a socket of multipath TCP, and `net.Listen` of Go asks for one first.
Without the filter, a Go listener got through where a plain `bind` was refused, and the daemon reported that the kernel governs no port.
The filter refuses multipath TCP with `EPROTONOSUPPORT`, so Go uses plain TCP, which Landlock governs.

On the machine of this build, kernel 7.1.8 with Landlock ABI 9, the daemon measures that the kernel governs ports, and `kernel.ports` is `true`.
Section 6 of [scripts/proof/process.sh](../scripts/proof/process.sh) holds that report to the kernel in both directions.
With `true`, the kernel must refuse one sandbox a Go listener and a `bind` call on a port of the range of another sandbox.
With `false`, the daemon must give the reason, and the kernel must let that listener through.
A kernel with a Landlock ABI below 4 gets `false`, and `kernel.ports_why` says that Landlock governs TCP ports from ABI 4.

Where the kernel governs ports, these things hold:

- A sandbox listens only on the ports of its own range. A `bind` call and a Go listener on another port are refused. Section 6 of process.sh measures this.
- The ranges of all sandboxes come from a window below the ports that the kernel picks for itself, which `net.ipv4.ip_local_port_range` names.
  So the local port of an outgoing connection is never a port of the range of a sandbox.
  `kernel.ports_from` and `kernel.ports_to` give the window, and section 6 holds the window and each range below those ports.
- A sandbox with a network can also listen on port 0, which asks the kernel for a free port.
  A kernel of Jupyter and many test tools do that.
  Landlock has a rule for port 0 in such a sandbox, and the kernel picks the port from its own ports.
  So the port is in the range of no sandbox. The rule opens no other port, and section 6 measures both.
- The port bridge reaches only the range of the sandbox, so a client of the API cannot reach a server on port 0.
  A server that a client must reach takes a port of the range: `BOXFORK_PORT_MIN` and `BOXFORK_PORT_MAX` give it.
- A sandbox without a network cannot listen on port 0. Section 7b measures this.
- A sandbox with a network connects to each TCP port, as [What this mode does not protect](#what-this-mode-does-not-protect) says.
  Its UDP ports are not held to a range.
- The daemon makes a sandbox with its network off. [A sandbox without a network](#a-sandbox-without-a-network) gives what holds for it.

Where the kernel does not govern ports, these three things hold:

- A sandbox can listen on a port of the range of another sandbox.
- The daemon refuses a sandbox with its network off, and says why.
  What keeps the network from such a sandbox is Landlock, which refuses each TCP connection and each port but the sandbox's own.
- The port bridge stays inside the range. The daemon itself refuses a bridge to a port outside it.

A kernel that governs ports needs Landlock ABI 4 and real enforcement of it.

### A sandbox without a network

The daemon makes a sandbox with its network off only on a kernel that governs ports.
These things hold for such a sandbox:

- It connects to no TCP port at all, also not to a port of its own range.
  A rule of Landlock names a port and no address.
  So a rule for the ports of the sandbox is a rule for those ports on each host.
  A network that is off must be off.
- It makes no UDP socket and no socket for `ping`. The filter answers `ESOCKTNOSUPPORT`.
- A send with the flag `MSG_FASTOPEN` is refused with `EOPNOTSUPP`.
  TCP Fast Open connects a socket and sends data in one call, without a `connect` call, and Landlock holds a connection at the `connect` call.
  On kernel 7.1.8, Landlock refused a `connect` call to a port, and a send with that flag to the same port got through.
  A kernel without TCP Fast Open gives the same answer, so a program then uses a `connect` call, which Landlock refuses.
- It listens only on the ports of its own range, and the port bridge reaches it there.
- Its programs talk to each other over Unix sockets in its own folder.

Section 7b of [scripts/proof/process.sh](../scripts/proof/process.sh) measures each of these.
A `connect` call to the port of the daemon, to the server of another sandbox and to its own server is refused.
A connection of the Go library and a send with TCP Fast Open to the port of the daemon are refused as well.
A program of the container that is in no sandbox connects to the port of the daemon at the same time.

### The port bridge in this mode

A port bridge runs under a rule of its own, and not under the rule of its sandbox.
The bridge connects only to the ports of the range of its sandbox, it listens on no port, and it has no datagram socket.
The daemon also refuses a bridge to a port outside the range before it starts one.
The answer is 400 `invalid_request`, and the message names the range.
The check of the daemon holds on each kernel, and the rule of the bridge holds where the kernel governs ports.
`confineBridge` in [internal/engine/process/confine.go](../internal/engine/process/confine.go) makes the rule.

## Boundary 2: a client and the daemon

This boundary decides who can use the daemon.
Each client with the API key can do each operation, and a client without it can use only `/v1/health`.

### The API key

Each route but `/v1/health` needs the API key, and `auth` in [internal/api/server.go](../internal/api/server.go) does the check:

- The client sends the key as `Authorization: Bearer <key>` or as `X-API-Key`.
- The daemon calculates the SHA-256 of the two keys and compares the results with `subtle.ConstantTimeCompare`.
  Thus the time of the comparison does not show the key or its length.
- If the daemon has an empty key, it refuses each request.

`loadKey` in [cmd/boxfork/main.go](../cmd/boxfork/main.go) makes and reads the key:

- The key is `abx_` and 24 random bytes from the system, as 48 hex characters.
- The file is `api-key` in the data directory. The directory has mode 0700 and the file has mode 0600.
- The daemon makes the file with `O_EXCL`, so two daemons that start at the same time cannot each make a different key.
- The daemon does not start if other users can read the file, or if the key has less than 16 characters.
- The daemon prints a new key one time, and only if its output is a terminal. In a log it writes only the path of the file.

### The connection

- The default address is `127.0.0.1:7070`, so only programs on the host can connect.
- `--tls-cert` and `--tls-key` switch on HTTPS, with TLS 1.2 as the minimum.
  The daemon reads the two files again at the first connection after one of them changes. Until the key and the certificate agree, it serves the certificate from before.
- With `install.sh --tls-domain`, the private key is a file of certbot in `/etc/letsencrypt/archive/<name>/`, mode `0600` for root, in directories for root only.
  The daemon runs as root and reads it there. The installer makes no copy of the key and changes no permission of certbot. Root and certbot are the only holders of the key.
- The installer runs as root, so it runs nothing from the directory of the person or from a relative entry of `PATH`.
  It removes each `PATH` entry that is not a full path, and it changes to `/` before it runs a program. It starts Python with `-I`, which reads no variable and no module of the caller.
- If the address is not a loopback address and TLS is off, the daemon starts but writes a warning.
  On that connection, a person on the network can read the key and all data.
- The Go client and the Python SDK do not follow an HTTP redirect, so the API key does not go to a different server.
- `BOXFORK_PIN_CERT` makes a client accept only one certificate. `PinEnv` in [internal/client/client.go](../internal/client/client.go) has the details.

### Requests

- The daemon reads a maximum of 8 MiB for a JSON body and refuses a field that it does not know.
- A file upload has a maximum of 4 GiB.
- `--max-sandboxes`, `--max-snapshots`, `--max-volumes`, `--max-pooled` and `--max-timeout` limit what the holders of the key can use on one host.
  The default of the first three and of `--max-timeout` is 0, which means no limit.
- If a client closes the connection before a create finishes, the daemon kills the sandbox that nobody got.

### The sandboxes of an MCP session

`boxfork mcp` and the tool kits of the SDKs keep a model to the sandboxes and snapshots of its session. See [The sandboxes of a session](reference/mcp-and-tools.md#the-sandboxes-of-a-session).
The session puts its name in the metadata of what it makes. It gives the answer for an identifier that does not exist to a call that names a different sandbox or snapshot.
`--max-gpus` limits the GPUs that the sandboxes of one session hold. [scope.go](../internal/mcp/scope.go) and [session.go](../internal/mcp/session.go) have the code.

What the rule does:

- Two agents on one daemon do not see, use or kill the sandboxes of each other by accident.
- An agent does not learn the identifiers of the sandboxes of other sessions from `sandbox_list` or `gpu_list`.
- An agent cannot take all GPUs of the host when the session has `--max-gpus`.

What the rule does not do:

- It is in the session, which runs as the user of the agent. The daemon applies no rule for sessions, and it has one API key (decision 9 in [decisions.md](decisions.md#9-one-api-key-for-one-daemon)).
- A program with the key reaches each sandbox through the HTTP API or the CLI. This includes an agent that can read the key, for example from the configuration file of its MCP servers.
- The metadata is not signed. A holder of the key can put the name of a session on a sandbox, and that session then takes the sandbox as its own.
- Two sessions with the same name share their sandboxes. A session name is a label, not a secret.
- `--all-sandboxes` switches the rule off for one session.

To keep two agents apart against a deliberate attack, give each agent its own daemon and its own key.

## Boundary 3: what the daemon reads from a sandbox

All traffic between the daemon and a sandbox goes through the engine, as the input and the output of a helper process.
The daemon opens no network connection into a sandbox, and no port of a sandbox is necessary.

Code in the sandbox controls what the helper sends.
Thus each read from a sandbox has a limit of size, a limit of time, or both:

| What the daemon reads | Limit | Source |
|---|---|---|
| The one-line answer of a helper command such as `version`, `gpus` or `procs` | 16 KiB, and a time limit of 30 seconds by default | `askAs` in [manager.go](../internal/sandbox/manager.go) |
| The answer line of a file operation | 32 MiB | `maxAnswer` in [files.go](../internal/sandbox/files.go) |
| One frame of the command protocol | 4 MiB | `MaxFrame` in [proto.go](../internal/guest/proto.go) |
| The output of a command, not streamed | 4 MiB for each of the two streams, then the answer says `truncated` | `MaxOutput` in [server.go](../internal/api/server.go) |
| The error output of a helper process | 16 KiB | `maxStderr` in [docker.go](../internal/engine/docker.go) |
| The first answer on a kept connection | 15 seconds | `keptHello` in [kept.go](../internal/sandbox/kept.go) |
| A kept connection that does not take data. Time in which the engine freezes the sandbox does not count. | 10 seconds | `keptStall` in [kept.go](../internal/sandbox/kept.go) |
| The content of a file | The size that the helper gave in the header, and no more | `ReadFile` in [files.go](../internal/sandbox/files.go) |
| One frame of a terminal session, from the client | 1 MiB, then the daemon closes the session | `MaxShellFrame` in [shell.go](../internal/api/shell.go) |

A terminal session is the one read that has no limit of size.
What the terminal shows goes to the client as it comes, because a person watches it.
The next item of "What is not protected" gives what that means.

Other rules for this boundary:

- The daemon ignores a frame of a type that it does not know, and it does not stop.
- The daemon closes a terminal session on a frame of a type that it does not know, and on a frame above the limit.
  A client of a terminal session is a program of the project, and not a client that must keep working.
- A helper that is stopped or that lies can break only the commands of its own sandbox.
  The client then gets an error, and the daemon opens a new connection for the next command.
- The daemon starts a file operation as one helper process with arguments. It does not build a shell command from a path.
- The state file does not contain the environment variables of a sandbox.

## Boundary 4: the network

A sandbox with a network can try to reach other sandboxes, the host, the metadata service of a cloud and the internet.
This section gives what the daemon stops, and [What is not protected](#what-is-not-protected) gives what it does not stop.
`CheckNetwork` in [internal/sandbox/manager.go](../internal/sandbox/manager.go) makes the network `boxfork` at the start.

- **Between sandboxes.** The daemon makes the bridge with the option `com.docker.network.bridge.enable_icc=false`, and then it reads the network back.
  If the option is not there, it writes a warning, and `boxfork info` reports it. Docker supports the option, but Podman drops it.
- **No raw sockets.** Without `NET_RAW`, a sandbox cannot make packets with a false address on the bridge.
- **No network.** A sandbox that a client creates with `network: false` gets the network mode `none`.
- **Into a sandbox.** The daemon publishes no port.
- **The metadata service of a cloud.** [internal/hostfw](../internal/hostfw) sets firewall rules that block these addresses from the sandbox network:
  `169.254.0.0/16`, `168.63.129.16`, `100.100.100.200`, `192.0.0.192`, and the IPv6 addresses `fd00:ec2::254`, `fd20:ce::254` and `fd00:42::42`.
  Port 53 stays open, because some clouds give their name server on such an address: Google Cloud at `169.254.169.254`, and Azure at `168.63.129.16`.
- **Name servers.** The daemon refuses a `--dns` address that is a loopback address or the unspecified address.
  Where Docker asks a name server that a sandbox cannot reach, the daemon gives the name servers of the machine.
  It reads them from `/etc/resolv.conf`, and from `/run/systemd/resolve/resolv.conf` where that file names only loopback addresses.
  These files belong to the machine, so the daemon trusts them.
  The sandbox then asks directly what it asked through the forwarder of Docker before.

The rules for the metadata service need Linux, root, `iptables` and the `DOCKER-USER` chain of Docker.
The daemon sets them again each 30 seconds and before a sandbox goes on a new network range.
`--block-metadata` controls what the daemon does when it cannot set them:

| `--block-metadata` | Behavior if the daemon cannot set the rules |
|---|---|
| `auto` (default) | The daemon starts. On Linux it writes a warning. On a different system it writes an Info line. |
| `require` | The daemon does not start. Later, it refuses a sandbox with a network if the rules fail. |
| `off` | The daemon does not set the rules. |

## Boundary 5: GPUs

The GPU allocator in [internal/gpu/gpu.go](../internal/gpu/gpu.go) gives full GPUs only, and one GPU has one owner.

- A request gets all its GPUs or none.
- The daemon sets `NVIDIA_VISIBLE_DEVICES` itself, and a client cannot set this variable.
  A sandbox without a GPU gets the value `void`. On a host where the NVIDIA runtime is the default, the value `all` gives each GPU.
- After the start of a sandbox with GPUs, the daemon asks the helper which GPUs the container sees.
  If the list is not the list that the daemon gave, the daemon removes the container. `--gpu-check` controls this check.
- The daemon releases a GPU only when the engine confirms that the container is gone.
  If the removal fails, the GPU stays with the container, and the daemon tries again later.
- The daemon does not hand out a GPU on which a program outside boxfork uses more memory than `--gpu-busy-mb`.
- After a restart, the daemon reads the label `boxfork.gpus` of the containers that it cannot remove, and keeps their GPUs out of use.

The check that asks the helper is a check of the configuration of the engine: it finds an engine that gives the incorrect devices.
It is not a defense against a sandbox, because the helper is in the sandbox.

In the process isolation mode there is no container and no engine that attaches a device.
Landlock holds a sandbox to the device files of its GPUs, and [The GPUs of a sandbox](#the-gpus-of-a-sandbox) gives the rules.

## Boundary 6: volumes and the model cache

A volume stays when a sandbox goes, so its data can go from one sandbox to the next.
[internal/sandbox/volume.go](../internal/sandbox/volume.go) has the rules that limit volumes:

- A volume name must match `^[a-z0-9][a-z0-9_.-]{0,62}$`. The name on the engine is `boxfork-vol-<name>`.
- The daemon uses and deletes only volumes that have its labels and the correct name. It does not touch other volumes of the engine.
- It does not delete a volume with the mark of another daemon of the engine: the answer is `409 foreign`. A second daemon on the engine still lists and mounts that volume.
- A mount path must be absolute and clean. It cannot be `/`, and it cannot be at or below `/.boxfork`, `/proc`, `/sys` or `/dev`.
- A sandbox mounts a maximum of 16 volumes.
- The helper gives an empty volume to the user of the sandbox with `Lstat` and `Lchown`. It does not follow a symbolic link.
  In a trusted sandbox the helper has no capability for this, and the daemon writes a warning.

The model cache is a volume that the operator gives with the flag `--volume`, for example `--volume models:/models:ro`.
Each new sandbox then gets the volume at that path.
With `:ro` the mount is read-only, and the engine applies this.
Thus code in one sandbox cannot change the model files that the next sandbox reads.

The read-only rule applies to the default mount, not to the volume.
A holder of the API key can mount the same volume in a sandbox without `:ro` and write to it.

## Boundary 7: paths in file operations

A file operation names a path in the sandbox, and `runFS` in [internal/guest/fs.go](../internal/guest/fs.go) does the operation.
The risk is a path that leads out of the sandbox, and these rules stop it:

- The helper process runs in the container as the user of the image, so a path names only a file that the sandbox can see.
  A path with `..` or a symbolic link stays in the sandbox, because the process has no view of the host.
- The daemon sends the path as data in one argument. No shell reads it.
- `remove` refuses the path `/`.
- `read` opens only regular files, and it does not block on a named pipe. For a file that reports no size, the limit is 16 MiB.
- `write` writes a temporary file and then renames it, so a reader does not see half of a file.

The CLI command `cp` writes on the computer of the client, below the path that the user gave.
The helper says whether that path is a file or a directory, and this answer selects which copy runs.
For one file the sandbox selects the bytes, and the one bit of the mode that makes a file a program.
For a directory the sandbox selects each name below that path as well.
The next section gives the rules, and they hold for both copies.

## An agent in a sandbox

`boxfork run` puts a coding agent in a sandbox with a copy of a directory of the person.
The page [reference/cli.md](reference/cli.md#boxfork-run) gives the command, and [cmd/boxfork/run.go](../cmd/boxfork/run.go) is its source.
This section gives what such a run protects and what it does not protect.
The boundaries above apply to the sandbox of a run as they apply to each other sandbox.

- **The key of the agent is inside the sandbox, with the agent.**
  `--env` puts the value in the environment of the program, and a program reads its own environment.
  Thus the agent reads the key, and it can send that key to each address that the sandbox can reach.
  The sandbox protects the machine from the agent, not the key from the agent.
  Give a key that you can revoke, and give it the smallest access that the work needs.
- **A value of `--env` is in one request only.** It is in the request that starts the program.
  It is not in the request that creates the sandbox, not in the setup, and not in the snapshot or its metadata.
  It is not in the state file of the daemon, and not in the log of the daemon.
  The value exists in the memory of the daemon while the session runs, and in the environment of the program.
- **The network is on by default.** An agent calls its model over the network.
  The sandbox can also reach each address that the machine can reach, and [Boundary 4](#boundary-4-the-network) gives the rules.
  `--no-network` takes the network away, and an agent that calls a model then cannot work.
- **The copy of the project is a copy.** The command copies the files to `/work` of the sandbox.
  The agent changes the copy, and nothing of the directory of the person changes.
  Nothing goes back until `--out` copies `/work` to a directory of the machine.
- **A symlink of the project is not copied.** The copy carries the bytes of each file, and the command does not follow a link.
  Thus a link that points outside the project does not put that file in the sandbox.
  The walk of the project and the copy of its files are minutes apart on a first run.

  The copy opens each file through one handle on the project, which `os.Root` holds.
  A name that is a link by then is refused, also a link that points inside the project.
  So is a name that is no longer a regular file, for example a named pipe.
  A hard link is not covered: a hard link is the file itself, and its bytes go in.
- **The snapshot of the setup is shared.** The command keeps the result of the setup line as a snapshot.
  Each later run of the same recipe, or of the same image and setup line, starts from that snapshot.
  The command takes the snapshot before it copies the project.
  Thus the snapshot holds the program and nothing of the work of the person.
- **A run in the process isolation mode is for your own code and an agent that you trust.**
  The sandbox uses the kernel of the container, and the command says so in its first line.
  [`boxfork run` in this mode](#boxfork-run-in-this-mode) gives the rules of such a run.

The gaps of [What is not protected](#what-is-not-protected) apply to a run as well.
Three of them matter most for an agent.
These are one API key for all clients, the files of a snapshot, and the terminal of the person.

## A port bridge

A client with the API key opens a connection to a TCP port of a sandbox: `POST /v1/sandboxes/{id}/ports/{port}`.
The daemon runs the helper's bridge command in the sandbox.
The bytes pass through the input and the output of that process.
[decisions.md](decisions.md#26-a-port-bridge-is-an-exec-of-the-helper-on-one-connection-with-raw-bytes) gives the design.

What the bridge gives a holder of the API key:

- **Any loopback port of any sandbox.** There is no list of permitted ports and no port of a sandbox that the daemon keeps back.
  A program in a sandbox that listens on `127.0.0.1` is reached by each holder of the key.
  A port that a program in a sandbox opened to talk to itself is reached in the same way.
- **The bytes as they are.** The daemon reads nothing of the stream and changes nothing in it.
  A client of a port thus speaks whatever the program in the sandbox speaks.

What the bridge does not give:

- **No other host.** The helper refuses an address and takes a port.
  It dials `127.0.0.1` and then `::1`, so the bridge reaches the sandbox itself and nothing that the sandbox can reach.
  `TestABridgeReachesOnlyTheLoopbackOfTheSandbox` in [internal/guest/bridge_test.go](../internal/guest/bridge_test.go) is the test.
  It counts what a listener at the address it gives the helper accepts, which is nothing.
  It also checks that a port of another address of the machine is not reached.
- **No port of the host.** The daemon publishes no port of a container, and the bridge opens no port of the machine that the daemon runs on.
- **No way in without the key.** The route needs the API key, as every route does.

**Caution:** `boxfork port-forward` with an address that is not the loopback of your machine gives the port of the sandbox to everybody who reaches that address.
Such a client needs no API key: the local port is open to each of them.
The command prints one warning line for such an address.
Use the default, `127.0.0.1`, unless you mean to publish the port.

The reach of a sandbox does not change.
A sandbox that a client creates with `network: false` has no network.
The bridge works there all the same: the loopback of a sandbox is there without a network.

### A port bridge and a terminal on Kubernetes

On Kubernetes the API service opens a port bridge and a terminal with an exec of the API server.
The bytes go from the API service to the API server and then to the kubelet of the node.
From the kubelet they go to containerd and to the helper in the pod.
[internals/kubernetes.md](internals/kubernetes.md#sessions) gives the steps, and decision 36 gives the reasons.

What that means:

- **The API server and the kubelet carry each byte, and they can read it.** Each part of the path uses TLS, but the API server and the kubelet are ends of it.
  A person who controls the API server, a kubelet or containerd of the node can read and change the traffic of each bridge and terminal.
- **The audit log of the API server keeps nothing of a session.** The command line of each session is `/.boxfork/guest session`, and that of each hangup is `/.boxfork/guest hangup`.
  The program, its variables, its folder and the mark of the hangup go on the input of the exec, after the request.
  The audit log keeps the request, and not what goes through the stream.
- **A reset is a cut also on Kubernetes.** The client reads a reset where the exec ended without the status of its program.
  It reads one too where the bytes of the session waited for 45 seconds: the API service then cuts the session.
  Through `kubectl port-forward` a reset reaches the client as an ordinary end.
  Use a path that passes a reset, such as a NodePort or a load balancer.
- **A session cannot fill its sandbox with processes.** Each session and bridge is a process of the helper in the sandbox, two on Kubernetes.
  One sandbox has a maximum of 128 open at once on a daemon and 32 on Kubernetes (`--max-sessions`, the value `api.maxSessions` of the chart).
  The next one gets 429 with the code `limit_reached`.
  A sandbox at its limit of processes cannot start a command, and on Kubernetes such a sandbox ended.
  A session keeps its place until its processes in the sandbox are gone, so a client cannot open and close sessions faster than they end.
- **The helper of a session does not outlive the API service.** The exec of a session can end without the last frame of the engine.
  The helper then ends the processes of its session and then itself, within 5 seconds.
  The engine sends a beat each 15 seconds, and a helper that gets no frame for 60 seconds while it waits does the same.
  Thus an API service that was killed, or a stream that was lost, leaves no process of a session in the pod.
  The API service keeps the marks of its open sessions in its state file, and after a restart it sends their hangups.
- **What comes from the sandbox is as trusted as the code in it.** The output, the exit status and the end of each session and command come from the helper and the program in the sandbox.
  A program in the sandbox can write to the output of the helper, and so it can give any output and any exit status.
  The engine takes no frame of the helper larger than 32 KiB, the size in which a helper writes. A larger one is a cut at once, and so is a frame that stays unfinished for 45 seconds.
  Thus a sandbox cannot make the API service keep more than 32 KiB for a frame of one session.
- **The mark of a session is in the sandbox.** The helper and the program of a session carry the variable `BOXFORK_SESSION`, which the hangup looks for.
  A program in the sandbox can read the marks of the other sessions of its sandbox in `/proc`.
  That gives it nothing: it can already end each process of its own sandbox, and a mark reaches no other sandbox.

### What a person who controls the API service can do on Kubernetes

The API service has the right on `pods/exec` in the namespace of the release, for its commands since the first phase.
A role of Kubernetes cannot select pods by a label, so that right reaches each pod of the namespace.
The value `execPolicy.enabled` of the chart, on by default, adds a ValidatingAdmissionPolicy.
The policy permits an exec of the API service's account only into a pod on a list of the operator.
That list holds the pods of the sandboxes of the release.

With the policy, a person who controls the API service can do these things:

- Run a program in each sandbox of the release, and read and change the traffic of each of its bridges and terminals. The API service already does this for its commands.
- Make Sandbox objects, with any image and any RuntimeClass that the spec of a Sandbox takes. An empty RuntimeClass is the default runtime of the node, which is not gVisor.
- Make and delete claims, and make SandboxSnapshot objects: the node agent then saves the files of each sandbox of the namespace.

Without the policy, the same person can also run a program in the pod of the operator, and use the rights of the operator.
Those rights make, change and delete pods of the namespace at the Pod Security level `baseline`, with each service account of the namespace.
They also write the status of each Sandbox object, and delete the budgets of the moves.
The same person also reaches each other pod of the namespace, such as the pods of a second release.

The API service can read the list, to say why the policy refuses an exec, and it cannot change it.
The list holds a maximum of 20,000 pods. A pod that it leaves out gets no exec, and the name of a pod that is gone always leaves the list.
While the operator does not run, the list does not change: the name of a pod that is gone stays on it.
Someone else can make a pod with that name in the namespace. Until the operator runs again, a person who controls the API service can run a process in that pod.

In both cases, the node agent and the registry are in a namespace of their own.
The API service has no right in that namespace.
[scripts/proof/k8s-sessions.sh](../scripts/proof/k8s-sessions.sh) shows each of these refusals with the token of the API service's account.
It shows the exec into the pods of two sandboxes too.

### A port bridge and a terminal through a control service

A control service, `boxfork-control`, carries a port bridge and a terminal session to the cluster of the sandbox.
The page [clusters.md](clusters.md#port-bridges-and-terminal-sessions) tells a user how, and [internals/control.md](internals/control.md#port-bridges-and-terminal-sessions) gives the steps.

Who can read the traffic of such a session on its way:

- **TLS is for each connection, and the control service is an end of each.** The client connects to the control service with HTTPS when the control service has `--tls-cert`.
  The daemon or the API service connects to the control service with HTTPS when its `--join` address is `https`.
- **The control service has each byte in clear.** It ends TLS on the two connections of each session, so each byte of each bridge and terminal is in clear in its memory.
  It does not write those bytes to its log. A person who controls the machine of the control service can read and change them.
- **On Kubernetes, the API server and the kubelet can read them too.** See [A port bridge and a terminal on Kubernetes](#a-port-bridge-and-a-terminal-on-kubernetes).
- **A session needs the key of the control service.** The control service sends the daemon no header of the client.
  Of an answer of the daemon, the client gets only the status, the body, `Content-Type` and `Retry-After`.
  The key of a daemon and the join token never go to the client.
- **A join token gets the sessions of its cluster.** A program with the join token of a cluster can join in the place of that cluster.
  It then gets the sessions of the sandboxes of that cluster, as it gets its other requests. Keep each join token as secret as an API key.
- **A session goes only to the cluster of the record of its sandbox.** A cluster that says that it has the sandbox of another cluster does not get its sessions.
  Two clusters can say that they have a sandbox that the control service does not know. The answer is then 409 `cluster_conflict`, and the session goes to neither.
- **A kill of the control service is a cut for the client.** The control service sets a linger of 0 on each connection of a session from the start.
  Thus a client never reads the end of a killed control service as the end of the program's stream.
  The daemon reads a client that is gone, and it ends what the session ran in the sandbox.
- **A control service has a limit of sessions.** `--max-sessions`, 1024 by default, bounds the sessions that it carries at one time. One more gets 429 `limit_reached`.
  A cluster that does not answer holds at most `--max-opening` places, 32 by default, for 10 seconds each. One more session to it gets 503 `cluster_busy`.
- **What a hostile cluster can do at most.** A program with the join token of one cluster can do these things:
  - It sees each byte of each session and each request of the sandboxes of that cluster, and it can answer them as it likes.
  - It can report labels and GPUs that it does not have, and so get new sandboxes whose placement it matches. `--label` on `token` stops this.
  - It can say that it has the sandbox of another cluster. The control service keeps the cluster of the record, and the session goes there.
  It cannot do these things:
  - Join as another cluster. A `Hello` with the name of another cluster and its own token gets 401.
  - Get a request or a session of a sandbox of another cluster.
  - Read the key of the control service, which no daemon gets.
  A test tries each of these with a cluster that lists the sandbox of another as its own and says that it has any sandbox.
  It is `TestAHostileClusterGetsNoSessionOfAnother` in [control/internal/router/ports_test.go](../control/internal/router/ports_test.go).
- **The reason of a cut names no address.** The client of a terminal session gets a fixed reason for each kind of cut. The error, with the addresses of the computers on the way, goes to the log alone.
  So does the error of the dial of the helper for `port_closed`. So does the name of the node in the reason of a move on Kubernetes: on EKS a name of a node holds its address.

## What comes back from a sandbox is not trusted

`boxfork run --out <dir>` and `boxfork cp <sandbox>:<dir> <dir>` copy a directory of a sandbox to the machine of the person.
Each byte of that copy comes from the sandbox: the names, the types, the sizes, the modes, the number of entries and the contents.
A program in the sandbox selects all of them.
The helper is not trusted ([Boundary 7](#boundary-7-paths-in-file-operations)).
[cmd/boxfork/copyout.go](../cmd/boxfork/copyout.go) is the one copy that both commands use.

These things cannot happen:

- **A write outside the directory that the user gave.**
  Each write goes through `os.Root`, which is open on that directory.
  A name that leads out of the root is an error of the standard library and not a write.
- **A name that is not the name of one file.**
  The copy refuses a name that is empty, `.`, `..`, or that holds a path separator or a NUL.
  Such a name stops the copy, and the copy never makes a bad name into a good one.
- **A symlink, a device, a named pipe or a socket on the machine of the person.**
  The copy makes directories and regular files only.
  It counts each other entry, and the summary gives the first few names.
- **A write through a link in the directory of the work.**
  The copy creates each file with `O_CREATE` and `O_EXCL`, and each directory with `mkdir`.
  A name that exists is an error, so a link that arrives after the check of the directory is not followed.
- **A mode of the sandbox.**
  A file is `0644`, or `0755` when the sandbox says that the file is a program. A directory is `0755`.
  No set-uid bit, no set-gid bit and no sticky bit arrive, and no owner and no time of the sandbox arrive.
  This holds for one file and for each file of a directory.
- **A copy with no end.**
  The bounds are bounds of the whole copy: 1 GiB, 10000 entries and 64 directories of depth.
  One request of the copy waits a maximum of 2 minutes with nothing arriving.
  The copy counts the bytes of a file as they arrive, and not as the listing of the sandbox said.
  At a bound the copy stops, what is on the disk stays, and the message says that the copy is not complete.

  The bound on the bytes and the bound on the time hold for one file as well.
  The number of entries and the depth are bounds of a tree.
- **A copy into a directory that holds something.**
  The directory of the work must not exist, or it must hold nothing.
  The copy reads it through the same handle that each write goes through, immediately before the first write.
- **A line of boxfork that the sandbox wrote.**
  A name of the sandbox, and the message of an error of the helper, are quoted whole in a message of boxfork.
  Raw, such text clears the screen of the person and writes a line that reads as a line of boxfork.
  Each message of `boxfork run` and `boxfork cp` does this, and the first request of a copy does it too.
  Each other command of the CLI shows what moves the cursor, through `fatal` in
  [cmd/boxfork/main.go](../cmd/boxfork/main.go), which keeps a line break.
- **A name with a control character on the disk.**
  `ls` and a shell of the person print a name of the disk as it is, and the terminal reads the bytes in it.
  So a file or a directory whose name holds a control character of C0, `DEL` or C1 does not come out.
  The summary counts it and shows it escaped, and `--rm` keeps the sandbox.
  `unprintable` in [cmd/boxfork/copyout.go](../cmd/boxfork/copyout.go) is the rule.
- **A file that a link names, through a swap after the listing.**
  The listing and each read are requests apart.
  A program in the sandbox can change a file or a directory to a link between them.
  Each listing and each read of the copy names the directory of the work as `within`.
  The helper then opens each name below it through the descriptor of its directory, with `O_NOFOLLOW`, and refuses a link.
- **A git repository of the sandbox.**
  git runs the programs that the config and the hooks of a repository name.
  Without `--with-git`, the copy writes no entry whose name is `.git` or `HEAD`, at any depth.
  A directory needs one of these two names for git to use it as a repository.
  Therefore git finds no repository inside a tree that the copy wrote.
  These are the two names, and each one follows the source of git:
  - A name that a file system of a build target resolves to `.git`.
    This covers `.GIT` and each other case, and the code points that HFS+ ignores.
    It covers the short name `git~1` and a run of dots and spaces at the end of the name.
    It covers the name in front of a colon.
    The rules are `is_hfs_dotgit` in `utf8.c` and `is_ntfs_dotgit` in `path.c` of git 2.50.1.
  - A name that such a file system resolves to `HEAD`, whatever the type of the entry is.
    `is_git_directory` in `setup.c` of git reads the `HEAD` of the directory itself, through `validate_headref`, before it reads anything else.
    A `commondir` file in the directory moves `objects` and `refs` to another directory.
    `GIT_COMMON_DIR` and `GIT_OBJECT_DIRECTORY` move them as well, and nothing moves `HEAD`.
    `HEAD` has no short name of NTFS, because the short form of NTFS holds this name as it is.

  These are the ways in which git finds a repository, and each one calls `is_git_directory`:

  - The walk up for a `.git` directory, and for a directory that is a repository itself.
  - A `.git` file that names another directory, through `read_gitfile_gently`.
  - The git directory of a worktree, which a `.git` file of that worktree names.
  - `GIT_DIR` of the person, through `setup_explicit_git_dir`.
  - `resolve_gitdir_gently`, which a part of git uses for a path that must be a repository.
  - `enter_repo` in `path.c`, which the server side of git uses, for example `git daemon`.

  A repository in the reftable format has a `HEAD` as well.
  `reftable_be_create_on_disk` in `refs/reftable-backend.c` of git writes it, with the contents `ref: refs/heads/.invalid`.

  A directory whose listing holds `HEAD`, `objects` and `refs` stays in the sandbox whole, with each file in it.
  This is the shape that `is_git_directory` reads out of one directory, and `safe.bareRepository` is `all` by default.
  The shape is a convenience and not the guarantee.
  It keeps a repository of one directory in the sandbox as one thing, and not as a tree whose `HEAD` alone stayed behind.
  The guarantee is the two names above.
  The directory of the work itself is one of the places where a sandbox can put that shape, and nothing then comes back.

  The copy counts each repository and each `HEAD` that it left, and the summary names the first few places.
  A file of the project that is named `HEAD` or `head` stays in the sandbox for this reason.
  The summary names it, and `--with-git` brings it out.
  The rules are the rules of this one mechanism.
  `.gitmodules`, `.gitattributes` and `.mailmap` come back as the files they are,
  because none of them makes git run a program of the sandbox on `git status`.

The list above gives five things: where each file goes, what kind of file it is, its mode, and the bounds of the copy.
The fifth is that no entry named `.git` or `HEAD` comes back without `--with-git`.
Therefore git finds no repository in what came back.
The list does not say that what came back is safe to read with a tool, or safe to run.

These things can still happen. Only the person can stop them:

- **The contents of each file are the work of the agent.**
  Read a change before you run it.
  A `Makefile`, a script, a `package.json`, an `.envrc` or a test that came back is code that the agent wrote.
- **`--with-git` brings each repository and each `HEAD` back, and git then runs programs of the sandbox.**
  `git status` in such a directory runs what `.git/config` names, for example `core.fsmonitor`, `core.pager` or an alias.
  It also runs the hooks in `.git/hooks`.
  The copy writes one line of warning for `--with-git`. Read those files before you run git in that directory.
- **A tool that is not git can run a program of the sandbox.**
  The two names above are the names of git, and git is one tool.
  A tool that reads a file of the directory it starts in, and runs what that file names, runs code of the sandbox.
  Such a tool can be an editor, a build tool or a prompt of a shell.
  boxfork knows the rules of git only.
- **A later git with another rule.**
  The two names follow git 2.50.1, and the source of git 2.51.0 holds the same rule.
  A later git that takes a directory for a repository without a `HEAD` finds a repository that these names do not find.
  A file system with other rules can do the same.
- **A tree that you move, rename or edit.**
  The copy applies the rules one time, when the files go to the disk.
  You can rename a directory of the work to `.git`, or write a `HEAD` in a directory of the work.
  You can put the tree on a file system with other rules.
  The repository is then your own.
- **A repository of your own above the directory of the work.**
  A directory of the work inside a repository of your own is part of that repository.
  `git status` there reads your own config and your own hooks.
  It shows the files that came back as changes.
  The copy writes files into that repository, and it writes no `.git` and no `HEAD`.
- **A name with a mark of direction of Unicode is on the disk.**
  The copy leaves out each name with a control character, and a mark of direction is not a control character.
  Such a mark changes the order in which a terminal shows the letters of a name, so a name can look like another name.
  Use `ls -b` for a directory that came out of a sandbox.
- **A helper of an earlier build follows a link.** The rule of the links needs the helper of this build in the sandbox.
  A sandbox that an earlier build made keeps its helper until it is made again.
  That helper follows a link that a program swapped in.
- **A full disk.** The bound is 1 GiB for one copy. Ten copies write ten times as much.
- **A name that differs from another name only in case.**
  On a file system that ignores case, `A` and `a` of the sandbox are one name.
  The second one is then a name that exists, so the copy stops and says so.

A `tar` of the sandbox is not a way to get the work.
A command such as `boxfork exec <id> -- tar -C /work -cf - . | tar -xf - -C work` gives a stream of the sandbox to the `tar` of the person.
`tar` in the sandbox is whatever the program in it made.
The `tar` of the person then makes the links and the named pipes that this copy leaves behind.
As root it also restores owners, set-uid bits and devices.

It also writes each git repository of the sandbox, and it keeps the modes that the sandbox chose.
It has no bound on the bytes, on the entries or on the time.
Use `boxfork cp` or `--out`.

## What the daemon does at its start

At its start, the daemon removes the containers that it left from an earlier run.
These rules limit what it removes and what it reads:

- It removes each container with no record in the state file that has the mark of this daemon. The container must also have the label `boxfork.managed=true` and a name that starts with `boxfork-`.
  It does not remove a container that has only the label or only the name.
- The mark is the label `boxfork.daemon`. The daemon makes its mark at its first start and keeps it in the state file.
  The trial containers of its checks of gVisor also have the mark, so a start removes them when a daemon stopped before it did.
- The mark belongs to one data directory. The state file keeps with the mark the identity of the directory: the identity of its file system and its inode.
  A copy of the directory gets a new mark at its first start. Thus a daemon on the copy does not remove the containers of the original.
  A restart, a move of the directory on the same file system, and an upgrade keep the mark. [Decision 43](decisions.md#43-the-name-of-a-container-holds-no-id-of-a-sandbox-and-a-start-removes-only-the-containers-with-the-mark-of-its-daemon) gives the identity.
- The mark is not a secret. `GET /v1/info` gives it, and each container has it in a label.
- It does not remove a container with the mark of a different daemon, or with no mark. A container of 0.4.1 or earlier has no mark.
  It writes the ID, the name and the two marks of each such container to its log. While such a container runs, the daemon gives its GPUs to no sandbox.
  Such a container can hold a volume, a snapshot or a GPU. The refusal of the call then names the container and gives the command that removes it.
- It finds the container of each record by the ID of the container in the state file, not by the name.
  If it drops a record because the container stopped, it removes that container. The record proves that the container is its own, also without a mark.
- It gives a new name to each container of a record that has the ID of its sandbox in its name. A daemon of 0.4.1 or earlier made such names.
- It filters the list of containers itself. It does not rely on the label filter of the engine.
- It does not start with a state file that it cannot read, and it does not replace the file with an empty one.

## What is not protected

This list is as important as the lists above: each item is a gap that boxfork does not close.

- **One API key for all clients.** The key has no scopes, no users and no expiry. Each holder can read, change and kill each sandbox, snapshot, volume and pool.
  To change the key, stop the daemon, delete the file and start the daemon. [decisions.md](decisions.md) gives the reason for one key.
  An MCP session keeps its agent to its own sandboxes, but a holder of the key is not held by that rule. See [The sandboxes of an MCP session](#the-sandboxes-of-an-mcp-session).
- **The process isolation mode.** With `--isolation process` there is no container at all, and each sandbox calls the kernel of the machine directly.
  [The process isolation mode](#the-process-isolation-mode) gives what keeps two sandboxes apart there, and the longer list of what that mode does not protect.
  Run only your own code in it.
- **Trusted sandboxes.** With `--allow-trusted`, a request can get a sandbox without gVisor, and so can a model that a client gives the tools.
  A defect in the kernel of the host is then a way out of that sandbox, to the machine and to each other sandbox.
  The permission is for the whole daemon, and no key, client or model has a setting of its own.
  See [The trusted level of one sandbox](#the-trusted-level-of-one-sandbox).
- **The fallback to plain containers.** With `--isolation auto`, a host where gVisor does not work runs sandboxes on the host kernel.
  A defect in the kernel is then a way out of the sandbox, and the daemon only writes a warning and starts. Use `--isolation gvisor` to make the daemon refuse.
- **The GPU driver.** A sandbox with a GPU sends calls to the NVIDIA driver in the host kernel.
  With gVisor, the installer switches on the `nvproxy` function of `runsc` for this.
  A defect in the driver is then a way out of the sandbox, and nobody tested this surface for this project.
- **The memory of a GPU.** The daemon does not clear the memory of a GPU between two sandboxes, and no code in this repository does it.
- **No limit on the size of a volume.** The daemon sends no size to the engine, so a sandbox can fill the disk of the host through a volume.
- **No limit on the disk of a sandbox.** The daemon sends no disk limit for the files that a sandbox writes in its container.
- **Traffic between sandboxes on Podman.** Podman drops the network option, so sandboxes on one host can connect to each other.
- **Services on the engine host.** A sandbox with a network can connect to a service that listens on the host of the engine.
  The firewall rules of the daemon apply only to traffic that the host forwards.
- **The internet.** A sandbox with a network can connect to each address on the internet. The daemon has no list of permitted addresses.
- **The metadata service where the rules are not set.** This applies on Podman, on an engine on a different machine, without root and without `iptables`.
  With `--block-metadata auto` the daemon starts in these cases.
- **Plain HTTP.** Without TLS on an address that is not loopback, a person on the network can read the key. The daemon only warns.
- **Local users.** A user of the host who can use the engine socket can do all that the daemon can do.
  The environment variables of a sandbox are in the configuration of its container, and such a user can read them.
- **Every loopback port of every sandbox.** A holder of the API key reaches each of them with a port bridge. See [A port bridge](#a-port-bridge).
- **A forwarded port on an address of others.** `boxfork port-forward` on an address that is not your loopback hands the port of the sandbox to each client that reaches that address.
  Such a client needs no API key.
- **Snapshots.** A snapshot is an image on the engine, and it contains all files of the sandbox, also secrets that a command wrote to a file.
- **Two daemons on one engine.** The second daemon does not remove the containers of the first one, because they have the mark of the first daemon.
  The two daemons are one trust domain. They share the volumes, the GPUs, the network `boxfork` and the pulled images, and no code refuses the second daemon.
  A daemon of 0.4.1 or earlier removes the containers of each other daemon at its start.

  A client of one daemon lists and mounts the volumes of the other. It does not delete a volume that the other daemon made, but it deletes a volume of 0.4.1 or earlier.
  A daemon holds the GPUs only of the containers of the other daemon that it saw at its start. Thus two daemons can give one GPU to two sandboxes.
- **A copy of a data directory beside its original.** The copy gets a mark of its own, but it also has the records of the sandboxes of before the copy.
  Two daemons then use the same containers. Do not run a copy of a data directory beside its original on one engine.
- **A file system that gives itself no stable identity.** On such a file system a remount can change the identity of the data directory. The daemon then takes a new mark, as for a copy.
  It removes nothing for that, but it leaves the leftovers with the old mark, and a person must remove them.
- **Images.** The daemon does not verify a signature of an image. It pulls the reference that the client gives.
- **The helper as a witness.** The answers of the helper about GPUs and processes come from the sandbox, and code there can change them.
  The effect stays in that sandbox: for example, a sandbox can stop its own suspend.
- **The terminal of the person.** In a session with a terminal the bytes of the sandbox go to the terminal of the person as they are.
  A program in the sandbox can thus write the escape sequences of a terminal, and no code here filters them.
  It can change the title of the window, move the cursor, or draw a line that looks like a line of your own shell.
  A terminal that answers a sequence with text sends that text back into the sandbox.
  This is the same exposure as `ssh` to a machine that you do not trust; `boxfork exec` gives you the output as data instead.
- **The end of a terminal session.** The daemon ends the program of a session that its client left, with `SIGHUP` to each process that carries the session's `BOXFORK_SESSION`.
  A program in the sandbox can remove that variable from the environment of a process it starts, and a program can ignore `SIGHUP`.
  Either way the process stays until the sandbox goes, and it keeps the sandbox from a suspension while it runs.
  Give each sandbox a timeout; `--max-timeout` makes the daemon refuse a sandbox without one.

  The mark is the environment and not a terminal, so the hangup reaches more than the hangup of a real terminal does.
  A process that the session started under `setsid`, or in a pane of `tmux`, carries the mark and gets the signal.

  The daemon keeps the mark of each session in its state file.
  The mark goes there before the daemon asks the engine to start the program. It stays until the program ends or gets the hangup.
  A daemon that is killed, and not stopped, thus sends the hangup at its next start.
  It sends it to each session that was open or opening at the kill.

  A job that a session left in the background carries the mark of that session for as long as it runs.
  When the program of the session ends, its mark goes out of the state file, so no start of the daemon ends such a job.
  Such a job is work that a user meant to leave running.

  Some programs of a killed daemon stay all the same:

  - A daemon that does not start again sends no hangup.
  - When the daemon cannot write its state file, the file does not have the mark. The daemon then writes a warning to its log.
  - The start sends each hangup one time. A program that the engine starts after that hangup stays.
    In a test with gVisor, Docker started the program 35 ms after its answer. A daemon took more than 400 ms to start and send its hangups.

  A timeout on each sandbox is thus the one bound that always holds.

  The same holds for the helper of a port bridge: it carries the mark of its bridge, and the daemon sends the hangup to it.

  A paused sandbox takes no command, so a hangup for one waits for the resume of that sandbox.
  Two limits come with that wait:

  - A clean stop of the daemon cannot send the hangup to a paused sandbox, and the daemon keeps the record of it in memory only.
    The next daemon resumes the sandbox and sends nothing.
    The program of that session stays until the timeout of the sandbox.
  - A hangup that fails at a resume is kept, and only a later pause and resume of that sandbox sends it again.
    The daemon does not resume a sandbox that runs, so such a hangup can stay unsent until the sandbox goes.

  A resume sends the hangups that the sandbox owes, one after the other, with 30 seconds for each.
  The whole resume has one minute, so a sandbox whose helper does not answer holds the resume call for that minute.
- **How long a client that is gone holds a session.** The daemon puts no deadline on what it writes to a client.
  A client that reads slowly must keep its output and its exit status.
  TCP is thus what finds a client that is really gone, and the time it takes is the time of the host.
  These are the numbers with the defaults of Linux:

  - A connection with nothing left to send: 150 seconds.
    Go puts keep-alive on each connection that it accepts, with 15 seconds of idle time, 15 seconds between the probes, and 9 probes.
  - A connection with output that the client did not acknowledge: about 15 minutes.
    Linux sends no keep-alive probe while output waits for its acknowledgement, and the retransmission timer is what ends the connection.
    `net.ipv4.tcp_retries2` bounds that timer, and its default of 15 gives a timeout of 924.6 seconds.
    A client that lost power while its program drew thus holds the lease on its sandbox for that time.
  - Input that the program does not read, and a program that writes nothing: the timeout of the sandbox.
    The daemon sees that the client is gone when the program next reads, writes or ends.

  A session is use of its sandbox for as long as it is open, so the sandbox is not suspended in that time.
  Give each sandbox a timeout. It is the one bound that always holds.
- **Records of use.** The daemon keeps no audit record of which client did which request. The log has one line for a create and one for a removal.
  The log has one line for each terminal session that opens, with the size of the terminal.
  A session that ends in the usual way adds no line.

  The log has a line about the end of a session only where something is wrong.
  These are such lines: a connection that broke, a sandbox that ended the session, and a hangup that the daemon cannot send.

## Not proven

- The process isolation mode ran by hand in a container with the default rights of Docker, on kernel 7.1.8 with Landlock ABI 9.
  On that kernel the daemon measures that Landlock governs TCP ports; [Whether the kernel holds a sandbox to its own ports](#whether-the-kernel-holds-a-sandbox-to-its-own-ports) gives the measurement.
- On 11 December 2026, release 0.4.0 ran in a GPU container that Runpod rents, a Pod.
  It had kernel 6.8, Landlock ABI 4, a user namespace of 65,536 users and an NVIDIA RTX A4000.
  Its proof passed 232 of 233 checks. Issue [#156](https://github.com/mvplab-ai/boxfork/issues/156) gives the record.
  That run found two defects, and release 0.4.1 corrects them.
  A sandbox did not get the use of its GPU, and the first sandbox got the user of the account `ubuntu`.
- The build of release 0.4.1 then ran its proof in a Pod of Runpod with two NVIDIA A40, on kernel 6.8 with Landlock ABI 4.
  The Pod had a user namespace of 65,536 users and the accounts `ubuntu` (1000) and `slurm` (64030).
  251 checks passed and none failed, with the section for a GPU. The sandboxes ran as users from 40000 up.
  Each GPU sandbox used its own GPU and was refused the other. [The GPUs of a sandbox](#the-gpus-of-a-sandbox) gives what ran.
- In the process isolation mode, these are not proven: a kernel with a Landlock ABI below 4, MIG, and arm64 with a GPU.
  The provider of OpenEnv did not run in a rented container.
- An unprivileged pod of Kubernetes and a runner of a build service are not proven.
- A port bridge and a terminal through a control service ran on one computer only.
  They ran in the tests of the control service, and by hand to a daemon on Docker with gVisor.
  No run used two machines or a real network between the client, the control service and the daemon.
- In the process isolation mode, no program of the x32 ABI ran, and no program for i386 or AArch32 ran.
  The refusal of their calls comes from the code and from a test that runs the program of the filter for amd64 and for arm64.
- In a container with the default rights of Docker, the profile of Docker refuses the namespace flags of `clone` and `clone3` first.
  So no run showed the refusal of the filter of this mode alone. The same test of the filter shows it.
- musl ran under the filter only by hand, in the image `python:3.12-alpine`.
- Only the project itself attacked a sandbox of the process isolation mode from inside it. Nobody from outside the project did.
- Nobody did a security review from outside the project.
- Nobody did the update of gVisor in [Keep gVisor current](#keep-gvisor-current) on a host with sandboxes that run. The steps come from how the installer and the engine work.
- Nobody measured for this page what rights the processes of gVisor have on the host. Issue [#112](https://github.com/mvplab-ai/boxfork/issues/112) is the item for that measurement and for a second layer.
- Nobody ran a real coding agent with a real key in a sandbox.
  The two recipes of `boxfork run` ran on a real engine under gVisor: the setup line installed the program, and the program gave its version.
- In the process isolation mode, no test kept a process of a sandbox in an uninterruptible wait for 30 seconds.
  The failure of a removal in that case comes from the code. The test of a fork chain does not reach it.
- `boxfork run` in the process isolation mode ran with a stand-in for the agent only.
  It ran on arm64 and kernel 7.1.8, in a container with the default rights of Docker.
  Claude Code and Codex did not run in that mode. A run with `--gpu` did not run in that mode, and no run of that mode ran in a container that a cloud rents.
- On 6 December 2026 the daemon ran on one Google Cloud VM with an NVIDIA L4.
  The VM was Ubuntu 24.04.5 on x86_64.
  [gcp.md](gcp.md#what-ran-on-a-real-project) gives the record.
- The GPU check is on by default.
  It asks the sandbox which GPUs it sees, and a wrong list removes the sandbox.
  The GPU sandboxes on that VM started, and `nvidia-smi` in them showed the L4.
- With a container, a host with more than one GPU is not proven, and a GPU type other than the L4 is not proven.
  The process isolation mode ran on two NVIDIA A40.
  The `cdi` driver is not proven.
  A GPU that a program outside boxfork uses is not proven.
- `boxfork info` on that VM showed that sandboxes are kept from the metadata service.
  The record does not show a sandbox that asked the service.
  Nobody ran the daemon on a real AWS account.
  The block is also not proven on Docker with nftables.
- The e2e workflow runs the daemon on an x86_64 GitHub runner, with Docker and gVisor, and with no GPU.
  [testing.md](testing.md#what-ci-runs) gives that run.
- The other runs on a real engine were on Docker with gVisor on arm64, in a nested virtual machine, and on Podman.
- The tests of the rules in this page use the test engine. [testing.md](testing.md) says what the test engine cannot show.
- The trusted level ran in the proof script [scripts/proof/trusted.sh](../scripts/proof/trusted.sh): 122 checks passed, none failed and none was skipped.
  It ran by hand on arm64 with kernel 7.1.8, in a nested container with Docker 29.10.2 and gVisor `release-20261207.4`.
- On 14 December 2026, the checks of the name server of Docker ran in `trusted.sh`, in a nested container with Docker 29.10.2 and gVisor `release-20261130.0`.
  127 checks passed and none failed. With the build of `main` before this change, the three checks of an ID failed.
  The reverse question of each address of the network, and a count of the sandboxes from it, did not run.
- On 14 December 2026, a copy of a data directory ran beside its original on one Docker, by hand. The copy took a new mark.
  The original then made a sandbox and wrote a file in it. A restart of the copy left that sandbox and its file, and its log said that the sandbox belongs to the original.
- In the same run, a restart, a move of the directory and a bind mount of it kept the mark. So did an upgrade from the first build with a mark.
  A remount of an ext4 file system on another loop device kept it too, with the device number 1792 before and 1793 after. A copy on the same file system got a new mark.
  A remount of other file systems, for example XFS and overlayfs, is not proven.
  The e2e workflow runs it on x86_64. [testing.md](testing.md#what-trustedsh-proves) gives each check.
- That machine has no metadata service of a cloud. The script put a stand-in at `169.254.169.254` for the check of the firewall rule.
- The trusted level on Podman is not proven. The API of Podman can accept the name of a runtime and use another one. The daemon then removes the sandbox, because the check of the runtime fails.
- The trusted level with `crun`, and a trusted sandbox with a GPU, are not proven.
- Nobody attacked a trusted sandbox with a real defect of a kernel.
  The proof script tries only the operations that the capabilities and the seccomp profile refuse.
