# Tests

This page is for a person who changes the code or the scripts of boxfork.
It tells you how the project does tests and how you add a test for a change.
After you read it, you know which kind of test to write, how to show that it can fail, and what to report.

A test that passes does not prove that it can find a defect.
Thus the project has three levels of proof:

1. Tests that run on your computer without a container engine. `make test` runs them all.
2. Break-it checks, which show that a test finds a defect.
3. Proof scripts, which run on a real engine on a real machine.

GitHub Actions runs the first and the third level for each push and each pull request. See [What CI runs](#what-ci-runs).

[development.md](development.md) gives the tools and the commands to build.

## In short

- Most tests use the test engine, `Fake`, in memory. It runs the real helper code and real processes, but it has no isolation.
- The test engine cannot show gVisor, the network, a real commit, a real GPU or time. These need a proof script on a real engine.
- A test does not wait for a timeout. It moves a fake clock with `Advance`.
- A break-it check puts a deliberate defect in a copy of one source file, and the `go` flag `-overlay` compiles the copy in its place.
- Each change needs a test that fails without the change, and a break-it check for each new safety rule. Behavior that the test engine cannot show needs a run on a real engine.

## The kinds of test

| Kind | Where | What the code under test talks to | Command |
|---|---|---|---|
| Go unit tests of the manager | [internal/sandbox](../internal/sandbox) | The test engine | `go test ./internal/sandbox/` |
| Go tests of the engine client | [internal/engine/docker_test.go](../internal/engine/docker_test.go) | A stand-in for the Docker Engine API on a Unix socket | `go test ./internal/engine/` |
| Go tests of the helper | [internal/guest](../internal/guest) | Real processes and real files on your computer | `go test ./internal/guest/` |
| Go tests of the GPU allocator | [internal/gpu](../internal/gpu) | A shell script that is a stand-in for `nvidia-smi` | `go test ./internal/gpu/` |
| Go tests of the firewall rules | [internal/hostfw](../internal/hostfw) | A stand-in for `iptables` that records each call | `go test ./internal/hostfw/` |
| API tests | [internal/api](../internal/api) | An HTTP server on the manager and the test engine | `go test ./internal/api/` |
| Tests of the Go client, the tools and the MCP server | [internal/client](../internal/client), [internal/tools](../internal/tools), [internal/mcp](../internal/mcp) | A daemon from [internal/apitest](../internal/apitest) | `go test ./internal/client/ ./internal/tools/ ./internal/mcp/` |
| CLI tests | [cmd/boxfork](../cmd/boxfork) | A daemon from [internal/apitest](../internal/apitest) | `go test ./cmd/boxfork/` |
| Tests of the connections to a control service | [internal/join](../internal/join) | Daemons from [internal/apitest](../internal/apitest), a hub on a real port, TLS from `httptest` | `go test ./internal/join/` |
| Tests of the control service | [control/](../control) | A SQLite file in a temporary directory, two daemons from [internal/apitest](../internal/apitest) that join through real connections. For a kill, a control service and a test server that each run as a process of their own. | `make test-control` |
| Tests of the Kubernetes operator | [operator/](../operator) | Fake clients of Kubernetes, a containerd in memory and a registry in memory. No cluster. | `make test-operator` |
| Python SDK tests | [sdk/python/tests](../sdk/python/tests) | `bin/boxfork-testserver` | `make test-python` |
| TypeScript SDK tests | [sdk/typescript/test](../sdk/typescript/test) | `bin/boxfork-testserver` | `make test-typescript` |
| Installer tests | [scripts/install_test.sh](../scripts/install_test.sh), [scripts/install_client_test.sh](../scripts/install_client_test.sh) | Stand-ins for Docker, gVisor, the NVIDIA tools, systemd, certbot, DNS and the network. For the client: a stand-in Mac with `uname`, `sysctl` and `curl` as stand-ins. | `make test-install` |
| Proof scripts | [scripts/proof](../scripts/proof) | A real daemon on a real engine | See "Proof scripts" below |

`make test` runs all rows but the last row.
`make test-go` runs `go vet ./...` and then `go test -race -count=1 ./...`.
The flag `-race` finds data races. The flag `-count=1` stops Go from the use of a cached result.

Run `make test` before you send a change. CI runs it again for each push.

## The test engine

The test engine is the type `Fake` in [internal/engine/enginetest/fake.go](../internal/engine/enginetest/fake.go).
It implements the `Engine` interface in memory.

The test engine has no isolation.
When the manager runs the helper in a container, the test engine calls `guest.Main` in the test process.
The input and the output go through pipes, as they go through the engine on a real machine.
Thus the tests use the real protocol, the real helper code and real processes.

The test engine answers four helper commands itself: `gpus`, `procs`, `dns` and `own`.
On a real machine these commands read the GPUs, the process table, the resolver file and the owner of a directory.
On your computer the real commands read or change your system.

A test controls the test engine with these fields and methods:

| Control | Effect |
|---|---|
| `Fail["Create"] = err`, `SetFail` | The operation returns the error and does nothing. |
| `Lose["Remove"] = true` | The operation does its work and then returns an error. This is an answer that the network lost. |
| `Stop(id)` | The container stops, as after a crash. |
| `BrokenRuntimes` | The engine lists a runtime but cannot start a container with it. |
| `IgnoreRuntime` | The engine accepts each runtime name and uses its default runtime. |
| `IgnoreFilter` | `List` returns all containers and ignores the label. |
| `OpenNetwork` | The network does not isolate the sandboxes. |
| `OnCommit`, `OnRemove` | The test runs code in the middle of a commit or before a removal. |
| `ExecHook`, `ExecIn` | The test replaces the helper for one call. This is the stand-in for a helper that lies or stops. |
| `TTYHook`, `TTYs()`, `TTYsOpen()` | The test replaces the program of a session, counts the sessions that were started, and counts those whose program still runs. |
| `HangUps()`, `HangUpAnswer`, `NoSessionsWhy` | The test reads the hangups the daemon sent, answers one itself, and makes an engine that holds no session. |
| `GPUsSeen`, `Procs`, `DNSAnswer`, `OwnAnswer` | The test gives the answer of the helper commands that the test engine answers itself. |
| `Containers()`, `Execs()`, `DNSCalls()`, `OwnCalls()` | The test reads what the manager asked the engine to do. |

The test engine cannot show these things. Each of them needs a real engine:

- The isolation of gVisor, and the limits on memory, CPU and processes.
- The network: no traffic between sandboxes, the name servers, the firewall rules.
- A real commit of a container and a real image.
- A real GPU.
- A pseudo-terminal. The program of a session in the test engine is a scripted one in [enginetest/tty.go](../internal/engine/enginetest/tty.go).
  It has no line mode and no signal from a key.
  It does keep two things of a real engine. A program whose stream the daemon closed still runs, and only the hangup ends it.
- A real `SIGHUP` to a process. The test engine ends the program of a session that the hangup names; the helper sends the signal only in a real sandbox.
- The settings of a real terminal of the CLI. `cmd/boxfork` opens `/dev/ptmx` for that, which works on Linux and on macOS, and `shell.sh` does it on the engine.
- Time. All timings on this project come from the proof scripts.

## How each kind of test works

### The manager

The function `setup` in [internal/sandbox/manager_test.go](../internal/sandbox/manager_test.go) makes one environment for a test.
It makes a test engine, a clock, a GPU allocator with a number of stand-in GPUs, and a manager with a state file in `t.TempDir()`.
A test changes the configuration with a function: `setup(t, 1, func(c *Config) { c.MaxSandboxes = 2 })`.

A test calls the periodic work directly.
The loop `Manager.Watch` does not run in a test.
A test moves the clock and then calls `Sweep`, `Reclaim`, `Reconcile` or `FillPools`.

A test of a restart makes a second manager on the same state file and the same test engine. `TestRestartRecovery` is the example.

### The client of the Docker Engine API

`startFakeAPI` in [internal/engine/docker_test.go](../internal/engine/docker_test.go) starts an HTTP server on a Unix socket.
The server records each request.
A test then compares the request with the request that a real engine expects.
These tests prove what the daemon sends. They do not prove what Docker does with it.

### The API

`newServer` in [internal/api/server_test.go](../internal/api/server_test.go) starts the real handler on `httptest.NewServer`.
The tests send HTTP requests and read the status, the error code and the body.

Three checks keep the OpenAPI file of the API, [reference/openapi.json](reference/openapi.json), true:

- `TestOpenAPIFile` in [internal/api/openapi_test.go](../internal/api/openapi_test.go) makes the file from the code and compares it with the file in the repository.
  It reads the routes from the list of the server, and the fields from the Go types.
  It reads the type of each JSON request from the call of `decode` in its handler, and the error codes from the calls of `WriteError`.
  A difference fails the test, and the message names each place, for example `components > schemas > Sandbox > properties > extra: the code has it, the file does not`.
  `go test ./internal/api -run TestOpenAPIFile -update` writes the file again.
- `TestOpenAPIFileHoldsForTheAnswersOfTheServer` in [internal/api/openapi_answers_test.go](../internal/api/openapi_answers_test.go) starts a daemon of [internal/apitest](../internal/apitest).
  It makes each kind of call to each route, and holds each status, header and body against the file with a small validator.
  An answer with a field that the file does not name fails, and so does a status of the file that no call makes happen.
  The validator knows only the keywords of JSON Schema that the file uses, and a schema with another keyword fails the test.
- [scripts/openapi_check.py](../scripts/openapi_check.py), in `make docs-check`, compares the file with [reference/http-api.md](reference/http-api.md).
  The two must name the same routes and the same error codes with the same statuses.

### The CLI

The CLI tests run the test binary as the `boxfork` command.
`TestMain` in [cmd/boxfork/cli_test.go](../cmd/boxfork/cli_test.go) calls `main` when the variable `BOXFORK_RUN_AS_CLI` is `1`.
Thus a test gets the real exit status and the real two output streams.
The daemon on the other side comes from [internal/apitest](../internal/apitest).

The tests in [cmd/boxfork/pty_test.go](../cmd/boxfork/pty_test.go) use a real local pseudo-terminal and a CLI process.
The program in the sandbox comes from the test engine.
The signal tests in [cmd/boxfork/run_end_test.go](../cmd/boxfork/run_end_test.go) use the HTTP stub of [run_stub_test.go](../cmd/boxfork/run_stub_test.go).

| Check | What it checks |
|---|---|
| `TestAResizeWhileTheSessionOpensReachesTheSandbox` | The HTTP answer waits while the local size changes. The session gets the new size without a later signal. Each size flag keeps its value. |
| `TestASizeFromAFlagIsNotChangedByTheLocalTerminal` | A real `SIGWINCH` after raw mode sends the new size and keeps each size flag. |
| `TestARepeatedResizeStillReachesTheSandbox` | A second `SIGWINCH` reaches the session even when the size is the same. |
| `TestASecondSignalEndsARunWhoseSessionIsStillOpeningAtOnce` | A signal cancels a held session request. The sandbox stays, and a second signal ends the CLI while the final request waits. |

These checks do not run a program in a real engine. [shell.sh](../scripts/proof/shell.sh) is the separate engine check.

### The Python SDK

[cmd/boxfork-testserver](../cmd/boxfork-testserver) serves the real HTTP API on the test engine.
It prints one line of JSON with its address, its API key and its temporary directory.
It stops when its standard input closes.

`setUpModule` in [sdk/python/tests/test_sdk.py](../sdk/python/tests/test_sdk.py) starts the test server one time for all tests.
The class `Base` removes all pools, sandboxes, snapshots and volumes after each test.
The commands of a sandbox run on your computer, thus each path in a test is below the temporary directory of the server.

`make test-python` uses `-W error`. A warning from Python, for example for a file that stays open, is a failure.

The two Python clients have one set of tests:

- Each class in the list `CONTRACT` in `test_sdk.py` runs two times. The second class has the name `...Async` and it uses the async client.
- [sdk/python/tests/clients.py](../sdk/python/tests/clients.py) is the bridge. It runs the async client on an event loop in a thread, so that a test written for the sync client calls it.
- A test gets the client from `self.c` and its classes from `self.Sandbox`, `self.Pool` and the other attributes. Do not use the module names `Sandbox` or `Pool` in a test of the contract.
- [sdk/python/tests/test_async.py](../sdk/python/tests/test_async.py) has the tests of the async client only. They check these items:
  - the async client has the public calls of the sync client
  - 120 sandboxes from one thread
  - the limit of connections, and the cancellation.
- [sdk/python/tests/test_env.py](../sdk/python/tests/test_env.py) has the tests of the environments `Env`, `VecEnv`, `AsyncEnv` and `AsyncVecEnv`. They check an episode, a reset and each kind of failure. They check that the steps of a vector overlap, and that nothing stays after `close()`, an error or Ctrl-C.
- [sdk/python/tests/relay.py](../sdk/python/tests/relay.py) is a TCP relay in front of the test server. It counts the connections, and it can add TLS. The TLS tests need the `openssl` command.
- [sdk/python/tests/test_relay.py](../sdk/python/tests/test_relay.py) tests that relay with local TCP and TLS connections. It checks cleanup after closed or reset TLS connections. It also checks that cleanup aborts a TLS shutdown when the client does not finish it.

The TypeScript SDK tests use the same test server.

The script [scripts/proof/behind-control](../scripts/proof/behind-control) takes the place of the test server, so that the tests of an SDK go through a control service.
It starts a `boxfork-control` and a `boxfork-testserver` that joins it as the cluster `a`.
It prints the address and the key of the control service, so each call of a test goes through the control service.
A port bridge and a terminal session go through it too. With `--tls-cert` and `--tls-key`, the control service serves HTTPS.

`make test-behind-control` runs the port tests of the two SDKs that way, over HTTP and over HTTPS.
These are the 68 port tests of the Python SDK, and the 25 port tests and runtime tests of the TypeScript SDK.
It is not a part of `make test`. To run other tests of an SDK that way, give the absolute path of the script in `BOXFORK_TESTSERVER`.

### The port bridge on Linux

Linux and macOS end a socket in different ways.
On Linux, a close of a socket with unread input is a reset.
And the system of a client can hold 4 MiB after a send comes back.
So a test of a port bridge can pass on macOS and fail on Linux. Issue [#176](https://github.com/mvplab-ai/boxfork/issues/176) was such a defect.

Before you push a change to a port bridge of the TypeScript SDK, run its tests on Linux with one command:

```sh
make test-typescript-linux
```

It needs Docker and Go.
It compiles the test server for Linux, and it runs the TypeScript tests in a container of `node:22` with Bun 1.3.11, as CI does.
The tests run on a copy in the container, so the files of your computer stay as they are.
On a Mac with Apple silicon the container is `linux/arm64`, and CI runs `linux/amd64`.

The tests of the Python SDK hold the same rules for its bridge, and CI runs them on Linux.

### The provider of OpenEnv

[integrations/openenv](../integrations/openenv) is a package of its own, `boxfork-openenv`.
Its tests are not a part of `make test`. They need the `openenv` package from PyPI, and Python 3.10.
The required jobs of `fast` have neither.
`make test-openenv` runs them, and the job `a provider of OpenEnv` of `e2e` runs that target.

The tests are in six modules. Each one needs a different thing of the engine. [bound.py](../integrations/openenv/tests/bound.py) and [real_env.py](../integrations/openenv/tests/real_env.py) are what they use, and not tests:

- [integrations/openenv/tests/test_command.py](../integrations/openenv/tests/test_command.py) needs no daemon. It gives the functions of the module a stand-in for a sandbox, and a stand-in for `boxfork.Sandbox` and `boxfork.Pool`. The stand-in records the request that creates the sandbox, which is how `TestWhatTheCreateOfTheSandboxCarries` proves that the request carries no environment variable of the caller.
- [integrations/openenv/tests/test_provider.py](../integrations/openenv/tests/test_provider.py) uses the test server. Its engine runs the real helper for a port bridge. Thus a forward reaches a port of the computer that runs the tests. [integrations/openenv/tests/fake_env.py](../integrations/openenv/tests/fake_env.py) is a stand-in for the server of an environment. It answers `/health`, `/reset`, `/step` and `/state`, and its `mute` mode answers nothing at all.
- [integrations/openenv/tests/test_real_env.py](../integrations/openenv/tests/test_real_env.py) drives the real client of OpenEnv, synchronous and asynchronous, over a real server of an environment that [integrations/openenv/tests/real_env.py](../integrations/openenv/tests/real_env.py) builds with `create_app` of OpenEnv. The client speaks a WebSocket, which `fake_env.py` does not.
- [integrations/openenv/tests/test_example.py](../integrations/openenv/tests/test_example.py) runs the `rollouts` way of [examples/trl_grpo.py](../integrations/openenv/examples/trl_grpo.py) with a stand-in for the client and for the pool. It reads what the example asks each of them for, and which methods it gives TRL as tools.
- [integrations/openenv/tests/test_packaging.py](../integrations/openenv/tests/test_packaging.py) reads the floor that `pyproject.toml` names for `boxfork`, the names that `provider.py` imports, and the SDK of each release tag of this repository. A floor that names a release without those names is a package that does not import.
- [integrations/openenv/tests/test_bound.py](../integrations/openenv/tests/test_bound.py) proves the bound of `bound.py`, which every test class takes. It rings after five minutes, and `unittest` records the ring as an error of the test that was running. A regression that hangs thus fails by name, instead of holding the whole run.

A sandbox of the test server is a process of the host, so its files are files of the host.
The log file and the pid file of a server hold the id of the sandbox for that reason.
Two runs of the suite thus do not read each other's output.

The ports are each run's own as well.
`free_port` of [ports.py](../integrations/openenv/tests/ports.py) takes them from 20000 to 32767.
That is below the range the kernel hands out, and the search starts where the id of the process puts it.
So the kernel gives no such port to another program, and a second run walks other ports.

A program that asks for one of those ports by number can hold it still.
The server of the environment then says `cannot listen`, and names the port.

A sandbox of the test server is not a container, and its engine gives an exec no environment of a create.
Thus a test there cannot show where the variables of the caller go.
`openenv.sh` 3 reads the environment of the server and of the sandbox on a real engine under gVisor.

### The installer

[scripts/install_test.sh](../scripts/install_test.sh) runs [scripts/install.sh](../scripts/install.sh) and [scripts/cloud-startup.sh](../scripts/cloud-startup.sh).
Nothing is installed. Each test makes an empty "machine" in a temporary directory.
The programs on the machine are stand-ins that record how the installer called them.
[development.md](development.md#try-the-installer-safely) gives the details.

[scripts/install_client_test.sh](../scripts/install_client_test.sh) runs [scripts/install-client.sh](../scripts/install-client.sh) on a stand-in Mac in a temporary directory.
Its archives hold a stand-in `boxfork` that only gives its version. The tests check the chip type, the checksums, the folder, the `PATH` and the refusals.
A test also makes sure that the script changes no file in the home folder other than the program.
The real program for macOS runs only on a Mac: [scripts/macos_client_check.sh](../scripts/macos_client_check.sh) does that check, and the release workflow runs it.

`make test-install` runs the tests with `sh`. If `dash` is installed, it runs them a second time with `dash`.
The installers must work in a plain POSIX shell, and `sh` on some systems is `bash`.

## How tests are named and structured

- **The name of a Go test is a sentence** that must be true: `TestAGPUOutlivesItsSandboxWhileAContainerIsStillOnIt`.
  When a test fails, its name tells you which rule the change broke.
- **One test proves one rule from start to end.** It creates the sandboxes that it needs. It does not use the result of a different test.
- **A failure message says what the test saw** and what it expected.
- **Sub-tests** with `t.Run` group the cases of one rule, for example one case for each operation that fails.
- **Helper functions** call `t.Helper()` and stop the test with `t.Fatal`. `mustCreate` is the example.
- **Tests of faults are in separate files**, for example [internal/sandbox/faults_test.go](../internal/sandbox/faults_test.go).
- **The name of a Python test starts with `test_`** in a class that groups one topic, for example `TestFiles`.
- **An installer test is a block** between `t "name"` and `done_t`.

## How tests control time

A test does not wait for a timeout of the daemon. It moves a clock.

The manager reads the time only from `Config.Now`.
`setup` gives the manager the method `Now` of the type `clock` in [internal/sandbox/manager_test.go](../internal/sandbox/manager_test.go).
The clock starts at a fixed time and moves only when the test calls `Advance`.

```go
short := mustCreate(t, e.m, CreateRequest{Timeout: dur(10 * time.Second)})

e.clock.Advance(9 * time.Second)
if got := e.m.Sweep(ctx); len(got) != 0 {
	t.Fatalf("swept early: %v", got)
}
e.clock.Advance(time.Second)
if got := e.m.Sweep(ctx); len(got) != 1 || got[0] != short.ID {
	t.Fatalf("swept %v, want %s", got, short.ID)
}
```

Other parts of the code have the same control:

| Part | Control |
|---|---|
| A daemon from [internal/apitest](../internal/apitest) | `Daemon.Advance(d)` moves the clock of that daemon forward. |
| The kept connection | It gets the clock of the manager. A test also sets `helloWait` and `stall` of the manager to a short time. |
| The watch loops | A test does not start them. It calls one pass directly. |

Two kinds of wait use real time, because a real process is on the other side:

- A test that waits for a real process asks again each 20 milliseconds, up to a limit. `procGone` in [internal/sandbox/kept_test.go](../internal/sandbox/kept_test.go) is the example.
- A test of a helper that does not answer sets the limit of the manager to 150 milliseconds and waits for it.

When you add code that reads the time in [internal/sandbox](../internal/sandbox), read it from `m.cfg.Now()`.

## Break-it checks

A break-it check answers one question: if this safety rule breaks, does a test fail?

A test that passes does not prove that it can fail.
In a break-it check you put a deliberate defect in a copy of one source file.
You then run the tests against the copy.
If no test fails, a test is missing.

The flag `-overlay` of the `go` command makes this possible without a change to the repository.
The flag reads a JSON file that tells the compiler to read a different file in the place of a source file.
The files of the repository stay as they are. No person can commit the defect by accident.

### Procedure

1. Select one line that applies a safety rule.
2. Make a scratch directory that is not in the repository.
3. Copy the source file to the scratch directory.
4. Put one defect in the copy. Remove the condition, or make it always false.
5. Write the overlay file. It maps the path of the source file to the path of the copy.
6. Run `go test -overlay <overlay file> <package>` from the root of the repository.
7. If a test fails, the rule has a test. Record the name of the test.
8. If no test fails, write the missing test. Then do steps 6 and 7 again.
9. Delete the scratch directory.

Use one defect for one run. With two defects you cannot tell which defect a test found.

### A full example

The rule: a client cannot set the variable `NVIDIA_VISIBLE_DEVICES` for a sandbox.
The daemon sets this variable itself.
On a host where the NVIDIA runtime is the default, a container with the value `all` gets each GPU.

`Manager.Create` in [internal/sandbox/manager.go](../internal/sandbox/manager.go) applies the rule with these lines:

```go
		if k == gpuEnv {
			return Sandbox{}, invalid("%s is set by boxfork; ask for GPUs with the gpu option", k)
		}
```

1. Go to the root of the repository.
2. Make the scratch directory and the copy:

   ```sh
   mkdir /tmp/breakit
   cp internal/sandbox/manager.go /tmp/breakit/manager.go
   ```

3. In `/tmp/breakit/manager.go`, change the first of the three lines to this line:

   ```go
   		if false && k == gpuEnv {
   ```

4. Write the file `/tmp/breakit/overlay.json` with this content:

   ```json
   {
     "Replace": {
       "internal/sandbox/manager.go": "/tmp/breakit/manager.go"
     }
   }
   ```

5. Run the tests of the package with the overlay:

   ```sh
   go test -overlay /tmp/breakit/overlay.json ./internal/sandbox/
   ```

6. Read the result. A test must fail.
7. Make sure that the repository did not change: `git status --short internal/` shows the same files as before step 2.
8. Delete the scratch directory: `rm -r /tmp/breakit`.

The key on the left in the overlay file is the path of the source file.
A relative path starts at the directory where you run `go`. You can also give an absolute path.

The test that must find this defect is `TestSandboxesOnlySeeTheGPUsTheyWereGiven` in [internal/sandbox/manager_test.go](../internal/sandbox/manager_test.go).
It asks for a sandbox with `NVIDIA_VISIBLE_DEVICES=all` and expects an `InvalidError`.
With the defect, the create gives no error, and the output has this form:

```text
--- FAIL: TestSandboxesOnlySeeTheGPUsTheyWereGiven (0.01s)
    manager_test.go:1320: a caller set NVIDIA_VISIBLE_DEVICES: <nil>
FAIL
FAIL	boxfork/internal/sandbox	12.3s
FAIL
```

The times and the line number can be different on your computer.

To run only that test, add `-run`:

```sh
go test -overlay /tmp/breakit/overlay.json -run 'TestSandboxesOnlySeeTheGPUsTheyWereGiven$' ./internal/sandbox/
```

If the output is `ok  boxfork/internal/sandbox`, no test knows the rule. Write the test before you send the change.

### What to break

Do a break-it check for each line that these words describe:

- The line refuses a request: a limit, a name that is not permitted, a missing API key.
- The line limits what the daemon reads from a sandbox: a number of bytes or a time.
- The line makes sure that the engine did what the daemon asked: the runtime, the GPUs, the network option, the labels.
- The line frees or keeps a resource: a GPU, a volume, a snapshot, a container that the daemon cannot remove.
- The line decides which containers or volumes the daemon removes.

In the pull request, give the line, the defect and the name of the test that failed.

## Proof scripts

A proof script does checks on a real engine. It also measures times.
The scripts that measure times are [scripts/proof/pool.sh](../scripts/proof/pool.sh), [scripts/proof/conn.sh](../scripts/proof/conn.sh) and [scripts/proof/reset.sh](../scripts/proof/reset.sh).
Each of them sends requests directly to the HTTP API with `curl`. Thus the start of the CLI is not in the times.

Other scripts do checks only, through a client:

| Script | Client | What it proves |
|---|---|---|
| [scripts/proof/journey.sh](../scripts/proof/journey.sh) | The CLI and the Python SDK, through [scripts/proof/sdk_cli.py](../scripts/proof/sdk_cli.py) | The features that a user meets first. See [What CI runs](#what-ci-runs). |
| [scripts/proof/shell.sh](../scripts/proof/shell.sh) | The CLI, through a pipe and through a real pseudo-terminal ([scripts/proof/shell_pty.py](../scripts/proof/shell_pty.py)) | A session in a sandbox, with a terminal and without one. See [What CI runs](#what-ci-runs). |
| [scripts/proof/ports.sh](../scripts/proof/ports.sh) | The CLI, and the two Python clients through [scripts/proof/ports_sdk.py](../scripts/proof/ports_sdk.py) | A connection to a port of a sandbox. See [What CI runs](#what-ci-runs). |
| [scripts/proof/run.sh](../scripts/proof/run.sh) | The CLI, with a stand-in for an agent that the setup line writes | `boxfork run`: the setup, its snapshot as the cache, the project in `/work`, a value of `--env`, `--out`, `--rm`, an interrupt, and what comes back out of a sandbox that a hostile program filled. See [What `run.sh` proves](#what-runsh-proves). |
| [scripts/proof/recipes.sh](../scripts/proof/recipes.sh) | The CLI, with the recipes `claude` and `codex` | Each recipe installs its program from a real package registry, and the program then gives its version. The image holds `git` and the certificates of the authorities. |
| [scripts/proof/mcp_e2e.py](../scripts/proof/mcp_e2e.py) | `boxfork mcp` over its standard input and output | The ten MCP tools, as an agent uses them. |
| [scripts/proof/toolkit_e2e.py](../scripts/proof/toolkit_e2e.py) | `boxfork.Toolkit`, with a scripted model | The tool kit for any LLM. No model API and no API key. |
| [scripts/proof/aio_e2e.py](../scripts/proof/aio_e2e.py) | `boxfork.aio`, the async Python client | Many sandboxes from one event loop, and the connections that the client keeps. |
| [scripts/proof/env_e2e.py](../scripts/proof/env_e2e.py) | `Env` and `VecEnv` of the Python SDK | Fresh files in each episode, in both modes of a reset. The timeout of a sandbox, a restart of the daemon and a kill each end an episode, and a reset brings it back. Ctrl-C and SIGTERM leave no sandbox. CI does not run it. |
| [scripts/proof/reset-faults.sh](../scripts/proof/reset-faults.sh) | The HTTP API, with an engine that refuses some requests | A reset when the engine does not remove or kill the old container. |
| [scripts/proof/process.sh](../scripts/proof/process.sh) | The CLI and the HTTP API, with the program [scripts/proof/confined](../scripts/proof/confined) for the answers of the kernel | The process isolation mode, in a container with the default rights of Docker. See [What `process.sh` proves](#what-processsh-proves). |
| [scripts/proof/trusted.sh](../scripts/proof/trusted.sh) | The HTTP API, the CLI, the tool routes and `boxfork mcp`, with `docker` to look from the outside | The trusted level of one sandbox, with `--allow-trusted` and without it, and a restart of the daemon without it. See [What `trusted.sh` proves](#what-trustedsh-proves). |
| [scripts/proof/upgrade.sh](../scripts/proof/upgrade.sh) | The HTTP API and the CLI, with `docker` to look from the outside | An upgrade from a daemon of 0.4.1 or earlier and a downgrade back, on one data directory and one Docker, with the sandboxes and the volumes of the earlier build. See [What `upgrade.sh` proves](#what-upgradesh-proves). |
| [scripts/proof/two-daemons.sh](../scripts/proof/two-daemons.sh) | The HTTP API and the CLI of two daemons that the script starts, with `docker` to look from the outside | What two daemons on one Docker share and keep apart, and a lost or restored state file. See [What `two-daemons.sh` proves](#what-two-daemonssh-proves). |
| [scripts/proof/docs_examples.py](../scripts/proof/docs_examples.py) | The Python SDK, the TypeScript SDK on three runtimes, the CLI and `boxfork mcp` | Each example of the documentation that a marker names runs as printed, prints what the page says, and leaves nothing. See [The examples of the documentation](#the-examples-of-the-documentation). |
| [scripts/proof/control-cuts.sh](../scripts/proof/control-cuts.sh) | A bridge of the Python SDK and a session of the CLI, through a control service | Five cuts, each with bytes on their way in each direction: a kill of the sandbox, a kill of the daemon or the API service, a break of the join connections alone, a kill of the control service and a stop of it. Each client must read a cut within 60 seconds, and no session, no connection and no helper of a session may be left. A cut of the daemon, of the join or of the control service must close each connection between the daemon and the control service. The header of the script gives the command of each cut. |

The script [scripts/proof/control-phase3.sh](../scripts/proof/control-phase3.sh) is different: it needs no engine and runs on your computer.
It starts a control service and two test servers, and does its checks through the Python SDK. See [internals/control.md](internals/control.md).

The script [scripts/proof/long-command.sh](../scripts/proof/long-command.sh) needs no engine either.
It runs one command that prints nothing for 330 seconds through each client and each mode at once.
It does this against a test server, and through a control service.
The clients are the TypeScript SDK under Node and under Bun, the two Python clients, `boxfork exec` and `boxfork mcp`.

Each command must run one time to its end. `SECONDS_SILENT` gives a different time. CI does not run it, because it takes more than 5 minutes.
It also runs the Python SDK and the CLI of 0.1.0 and 0.4.1, which it builds from their tags. So a change of the stream cannot break them unseen.

CI runs the tests of the TypeScript SDK under Node 24 only. To run them under another Node on Linux, give its major version to `make test-typescript-linux`:

```sh
make test-typescript-linux NODE=20
make test-typescript-linux NODE=26 DOCKER=podman
```

`ports.sh`, `shell.sh` and `control-cuts.sh` also run through a control service: give them its address as `URL` and its key as `KEY`.
The script [scripts/proof/k8s-sessions.sh](../scripts/proof/k8s-sessions.sh) does this with `CONTROL=yes`.
It starts a `boxfork-control` with HTTPS in the container of its client, and the API service joins it.
Then `ports.sh`, `shell.sh` and `control-cuts.sh` get only the address and the key of the control service.

The script [scripts/proof/process.sh](../scripts/proof/process.sh) is different in another way: it runs inside a container.
The container has the default rights of Docker and no added capability: the capabilities `00000000a80425fb`, a seccomp filter, and no new namespaces.
The script starts the daemon itself with `--isolation process`, so it needs no service and no container engine in that container.
It takes the daemon and the probe `confined` as the variables `BOXFORK` and `CONFINED`, which are built outside the container.
In that mode the daemon makes no container, and `docker` inside the container proves nothing about a sandbox.

### What the scripts need

- A Linux machine where [scripts/install.sh](../scripts/install.sh) installed the daemon.
  The scripts use the service `boxfork` and the settings file `/etc/boxfork/boxfork.env`.
- Docker as the engine. The scripts use the `docker` command to count and to kill containers.
- Root. The scripts restart the service and change the settings file.
- The API key. The installer puts it in `/var/lib/boxfork/api-key`.
- `curl`, and a `date` command that supports `%N`.
- No sandbox and no pool at the start. The first check of each script fails if a container of boxfork runs.
- Access to a registry for the image, `ubuntu:24.04` by default.
- For `journey.sh` 1a: a machine that resolves a name, because the check resolves `example.com` in a sandbox.
- For `pool.sh`: the default limit `--max-pooled 64`, and snapshots that work on the host.
- For `run.sh`: the journal of the service, which it reads for a value that must not be there.
  It also needs `base64`, `find`, `stat` and `truncate`. Check 16 writes 1 GiB to the temporary directory.
  Check 5b needs a daemon without `--max-timeout`: a run with no timeout of its own asks for four hours.
  Its check 5b needs the default timeout of the daemon, `5m`.
- For `recipes.sh`: access to the npm registry, and about 2 minutes for the two installs.
- For `trusted.sh`: `python3`, `ip`, and the two commands `ALLOW` and `DENY`. `ALLOW` restarts the daemon with `--allow-trusted`, and `DENY` restarts it without the flag.
  The header of the script gives the two commands for the service of the installer, and the script leaves the daemon as `DENY` makes it.
  Where the machine reaches no metadata service at `169.254.169.254:80`, the script puts a stand-in there and removes it at the end.
  The stand-in is a server in a network namespace of its own, which the machine reaches by forwarding, as a service of a cloud.
- For `upgrade.sh`: `python3`, `bash`, and the two commands `OLD` and `NEW`. `OLD` stops the daemon and starts a daemon of 0.4.1 or earlier on the same data directory and the same Docker. `NEW` does the same for this build.
  Each one must take more flags of `boxfork serve` at its end, because the script adds `--volume`.

  No volume of boxfork must be on Docker at the start. The script leaves the daemon as `NEW` makes it.
- For `two-daemons.sh`: `python3`, `bash`, and the program of this build as `BOXFORK`.
  Its daemons use localhost ports from `PORT` (7171).
  Use a separate, disposable Docker engine. Existing sections use fixed volume names and can write or remove data in volumes with those names.
- For `process.sh`: a container with the default rights of Docker, the root user in it, and a kernel with Landlock that it enforces.
  It takes the daemon and the probe as the variables `BOXFORK` and `CONFINED`, built outside that container.
  A sandbox runs the probe as a user that is not root, so put the probe in `/tmp` or `/usr/local/bin`, and not in `/root`.
  The script stops at its start, with a message, where a user that is not root cannot read and run the probe.
  It needs no service, no container engine in that container, and no image for a sandbox.

**Caution:** Use a machine that has no sandboxes that you want to keep. The scripts restart the daemon and kill containers.

**Caution:** Do not stop a script before its end. Both scripts change `BOXFORK_EXTRA_ARGS` in the settings file and put the old value back later.
If a script stops in the middle, the daemon can run with the changed settings.
Then compare the settings file with your settings and run `systemctl restart boxfork`.

### How to run them

1. Copy the directory `scripts/proof` to the machine.
2. Become root.
3. Run `KEY=$(cat /var/lib/boxfork/api-key) N=20 sh pool.sh`.
4. Run `KEY=$(cat /var/lib/boxfork/api-key) N=30 sh conn.sh`.
5. Run `KEY=$(cat /var/lib/boxfork/api-key) N=30 sh reset.sh`.
6. Read each line that starts with `FAIL`. Read the last line, `== done, <number> failed`.
7. Keep the full output. Put it in the pull request.

| Variable | Default | Meaning |
|---|---|---|
| `KEY` | None. It is necessary. | The API key. |
| `URL` | `http://127.0.0.1:7070` | The address of the daemon. |
| `N` | 20 in `pool.sh`, 30 in `conn.sh` and `reset.sh` | The number of rounds for each time measurement. |
| `IMAGE` | `ubuntu:24.04` | The image of the sandboxes. |

Each check prints one line that starts with `PASS` or `FAIL`.
The section `== timings` at the end gives the median, the 90th percentile and the maximum of each measurement.

The exit status of each script is not zero if a check failed.

### What `pool.sh` proves

| Section | What it proves |
|---|---|
| Start | No container of boxfork runs. |
| 1. No pool | It measures a create and the first command without a pool. This is the base value. |
| 2. A pool of the image | A pool of 4 fills. Four containers wait, and the list of sandboxes does not show them. In each round the container of the new sandbox ran before the request. The sandbox has the metadata and the timeout of the request. The pool fills again. |
| 3. A request of a different kind | A create with an environment variable does not come from the pool. The daemon starts a new container, and the pool keeps its four. |
| 4. A burst of 8 on a pool of 4 | All eight creates get a sandbox. The pool fills again. After the kills, only the four waiting sandboxes stay. |
| 5. A pool of a snapshot | A sandbox from the pool has the files of the snapshot: one small file and one file of 20 MB. The daemon refuses to delete the snapshot while the pool exists. |
| 6. The daemon restarts | After `systemctl restart boxfork` the two pools are full with the same eight containers. The first create after the restart gets one of them. |
| 6b. Waiting sandboxes that die | The script kills three of four waiting containers with `docker kill`. No one of the next four creates gets a dead sandbox. The pool fills again, and the dead containers go. |
| 6c. The limit of the host | The daemon refuses a pool, and a larger size, above `--max-pooled`. A new size through the id of the pool works. The daemon removes the sandboxes that are too many. A new size for a pool that does not exist gives `pool_not_found`. |
| 6d. Different name servers | The script adds `--dns 9.9.9.9` and restarts the daemon. The next create does not get an old waiting sandbox. Its resolver file has the new server. Both pools fill with eight new containers. The script then puts the settings back. |
| 7. Smaller pool, delete | A smaller size removes the sandboxes that are too many. After the delete of both pools no container runs. The snapshot can then go. |

### What `conn.sh` proves

The script counts the processes `/.boxfork/guest serve` in a container. One such process is one kept connection.

| Section | What it proves |
|---|---|
| 1. The first command and the next commands | Before a command, no helper serves. After one command, one helper serves. After `N` more commands, there is still one. |
| 2. A command runs as before | Through the kept connection a command gets the environment of the sandbox, its standard input, its exit status and its own timeout. A command that cannot start gives exit code 127. Output above the limit is cut, and the answer says `truncated`. |
| 3. Twenty commands at the same time | Each command gets its own answer. All of them use one connection. |
| 4. Pause and resume | A paused sandbox refuses a command with status 409. After the resume the same helper answers. |
| 5. The helper is killed in the sandbox | A command in the sandbox kills the helper with signal 9. The next command gets an answer from one new helper. |
| 6. The helper is stopped in the sandbox | A command in the sandbox sends `STOP` to the helper. The next command gets an answer in less than 20 seconds and does not wait without end. The command after that gets a correct answer in less than 0.5 seconds. |
| 7. A kill while a command runs | The command gets status 404. |
| 8. A sandbox without a network | The kept connection works there also. |
| 9. Suspend and wake | An idle sandbox with an open kept connection is suspended. Its container goes. A command wakes it with its files, in a new container, with a new connection. |
| 10. The daemon restarts | The helper of the old connection goes. A command gets an answer after the restart. |
| 11. An idle connection | With `--connection-idle 3s` the helper goes after the idle time. The sandbox then runs only its first process. The next command opens a new connection. |
| 12. No kept connection | With `--connection-idle 0` no helper stays. A fixed command gives the same output with and without the kept connection. The script then puts the settings back. |
| End | No container of boxfork stays. |

[performance.md](performance.md) gives the numbers that these scripts measured.

### What `run.sh` proves

The script proves `boxfork run` with a stand-in for an agent: the setup line writes the program.
Thus it needs no key of a model and no package registry.
[recipes.sh](../scripts/proof/recipes.sh) proves the two real recipes in a job of its own.

| Section | What it proves |
|---|---|
| Start | No container of boxfork runs. The daemon reports the isolation. No cache of this setup is there. |
| 1. The first run | The setup runs, and its output goes to the error output of the command and not to its output. The run keeps one snapshot with the mark of the setup, and it names that snapshot. |
| 2. The project | The program starts in `/work` and gets the arguments of the line. The files and the directories of the project are there. The link that points outside the project is not, and the file that it names is nowhere in `/work`. The kernel in the sandbox is gVisor's own. |
| 3. The end | The end names the sandbox and says when it goes. The command that gets the work runs as it is printed, and the work comes out with the file that the program wrote. The command that removes the sandbox also runs as it is printed. |
| 4. The second run | It does no setup, keeps no second cache, and is faster than the first. The difference is the setup and the snapshot. `--rm` leaves no sandbox and no container. |
| 5. `--fresh` | It does the setup again and keeps a second cache. The run after it uses the newest and does no setup. `--no-copy` copies no project. |
| 5b. No timeout of its own | A run that gives no `--timeout` gets a sandbox of four hours, read from `boxfork ls --json`, and it says nothing about a short timeout. A run that copied nothing offers a terminal at the end, and not a command that reads a `/work` that is not there. |
| 6. The exit status | The status of the program is the status of the command. |
| 7. A pipe | A run whose input is a pipe reaches the program and ends. |
| 8. A value of `--env` | It is in the environment of the program. It is in none of these: the output of the command, the state file of the daemon, `boxfork ls --json`, the metadata of a snapshot, the container of the sandbox, the journal of the daemon, and the environment of the first process of the sandbox. A command that runs in the same sandbox later does not see it. |
| 9. `--out` | The file that the program wrote and the files of the project come back. A directory that holds something is refused, and the refusal starts nothing. |
| 10. An interrupt | A run that gets `SIGINT` during the setup leaves no sandbox, no container and no cache of that setup. |
| 13. A hostile `/work` | A program in the sandbox fills `/work` with links out of the tree and up, a named pipe, a device, a file with the set-uid bit, names that hold the sequences of a terminal, a `.git` with a hook, and a tree of some depth. The copy out leaves plain files and directories with the modes of boxfork and nothing else. It writes nothing beside the directory of the work, it counts what it left, and no sequence of a terminal reaches the output of boxfork. |
| 14. `--with-git` | `.git/config` and the hook come back, with one line of warning, and still nothing that is not a file or a directory. |
| 15. `boxfork cp` of a directory | A directory goes into the sandbox with its files and its modes, and the link in it stays behind. The same directory comes out again with its bytes and its modes. |
| 16. The bounds | A copy of a sparse file of 2 GiB stops. The message says that the copy is not complete and names the bound of 1 GiB. The file that passed the bound is on the disk, and it is not above the bound. |
| 16b. git in what came back | A program in the sandbox writes three git repositories that a filter on the name `.git` does not find: one under a name that a file system can read as `.git`, one with no `.git` in any name, and a `.git` that is a regular file which names a third one. None of them comes back, and the real `git status` in each directory that came back runs no program of the sandbox. The directory of the work itself with the shape of a repository brings nothing back. |
| 16c. `--rm` with something left behind | `--out` with `--rm` and a `.git` in `/work` keeps the sandbox. The end says that `--rm` did not remove it, and the two commands that it prints run as they are printed: the first brings the repository out with `--with-git`, and the second removes the sandbox. |
| 17. A sandbox that goes | A run whose sandbox passed its timeout says that the sandbox is gone. It does not say that the sandbox is kept, and it prints no command that cannot work. |
| 11. A program that destroys its own filesystem | A program that removes the whole filesystem of its sandbox ends. The daemon runs, the machine has its files, and the engine answers. A run from the cache works at once after it. |
| 18. The end | No sandbox, no container and no cache of the script are left. |

With `ISOLATION=process`, the script runs a part of its own for the process isolation mode, and none of the sections above.
That part starts a daemon of that mode on its own port, and it needs no Docker.
Run it as root in a container with the default rights of Docker and an init, as `process.sh` runs.
The job `the process isolation mode` of CI runs it after `process.sh`.
The stand-in for the agent is `claude` in a directory on the `PATH` of the daemon.

| Section | What it proves |
|---|---|
| Process 1. The daemon | The daemon reports the isolation `process`, and no sandbox is there. |
| Process 2. No agent | A run of `claude` in a container without it ends with status 1. The message names the program and the setup line of the recipe. The run says one time that the sandbox shares the kernel, and it leaves no sandbox and no folder. |
| Process 3. The agent of the container | The status of the program is the status of the command. The program starts in `work` in the folder, its home is the folder, and it runs as a user that is not root. The project is there, and its two links are not. A link to a folder that each user can write puts nothing in that folder. A value of `--env` reaches the program and is in no file of the daemon. The two commands that the end prints run as they are printed. |
| Process 4. A setup and its snapshot | The setup runs as the user of the sandbox. The cache is a folder of the daemon with the file of the setup and nothing of the project. The second run does no setup, its program has the file of the setup, and its sandbox comes from the cache. |
| Process 5. `--out` and links of the agent | The work comes back. The links that the agent made to `/etc` stay in the sandbox, and nothing of `/etc` comes back. Thus `--rm` keeps the sandbox. A run whose work all came back is removed with `--rm`. |
| Process 5b. A swap during `--out` | A program that runs on after the agent changes a file of `work` to a link to `/etc/passwd` and back. In six runs with `--out`, nothing of `/etc/passwd` comes out. |
| Process 6. A link in the folder | A setup makes `work` a link to a folder that each user can write. The copy of the project stops, that folder stays empty, and no sandbox is left. |
| Process 7. Refusals | An image of its own and `--cpus` are refused with status 1 and the reason, and no sandbox is left. |
| Process 8. A signal | `SIGINT` during the session keeps the sandbox, with the work in its folder. |
| Process end | No snapshot, no sandbox, no folder and no user of a sandbox are left. |

### What `process.sh` proves

The script proves the process isolation mode, in which a sandbox is not a container.
It runs in a container with the default rights of Docker, as the section above says.
The program [scripts/proof/confined](../scripts/proof/confined) makes the system calls of the checks itself, so the script reads the answer of the kernel.
A shell cannot make most of those calls.
The rights of the container already refuse the few that a shell can make, and such a refusal says nothing about the seccomp filter.
The program writes one line for each fact and always ends with status 0, so each check reads its lines.

These are the facts that the script shows:

- Two sandboxes each run commands. A sandbox reports no limit of CPUs or of memory, and a request for one is refused.
- No sandbox gets the user or the group of an account of the machine.
  Before the daemon starts, the script puts an account at 1000, 40000 and 500000, and a group at the next number.
  It removes them again at its end.
- Each sandbox reports its folder as its `workdir`.
- One sandbox cannot read, list or write the folder of the other.
- One sandbox cannot send a signal to the other, and it cannot read the environment of the other.
- A write outside the folder of a sandbox is refused. A copy to `/tmp` is refused with the folder in the message.
  `boxfork run` with an image other than `process:local` is refused. `run.sh` with `ISOLATION=process` proves a run in the mode.
- A command and a session start in `/`, in `/tmp` and in a volume.
  Neither starts in the folder of another sandbox at the mode 0777.
  `boxfork cp` copies a volume from the path of its mount, which is a link that the daemon made.
- The seccomp filter refuses `ptrace` and `io_uring`. A fork, a thread, `subprocess` and `posix_spawn` work, and `clone3` gets `ENOSYS`.
- The filter refuses the sockets of multipath TCP, SCTP, `AF_PACKET`, `AF_ALG` and `sock_diag`, each with the answer of the kernel.
- The report of the daemon about the ports is honest in both directions.
- A port bridge reaches a port of the range of the sandbox, and no other port.
- A sandbox without a network is made where the kernel governs ports. It connects to no TCP port and makes no UDP socket.
- The limit of processes of a sandbox holds.
- A snapshot, a fork and a reset work.
- A sandbox is still there after a kill of the daemon and a new start of it, and it runs a command again.
- Two sandboxes that share a volume cannot delete, rename, replace or write over the files of each other.
- No sandbox reads the environment of another from a command line.
- A folder that its owner opened to all users, and a volume that a sandbox did not mount, stay closed to another sandbox.
- The daemon is killed while a command runs, during a create, during a snapshot, and two times one after the other.
  After each kill, each sandbox answers, and no folder, user or range of ports is left over or given two times.
- Where the daemon finds an NVIDIA GPU, section 13 runs. A sandbox with the GPU runs `nvidia-smi`, and a call of CUDA if PyTorch is there.
  A sandbox without a GPU cannot open the device file of the GPU, also to read.
  On a machine without a GPU, the script writes `skipped: no GPU` at the section and at its end.

[security.md](security.md#the-process-isolation-mode) gives each of these facts in full, with the section of the script that measures it.

### What `trusted.sh` proves

The script proves the trusted level of one sandbox on Docker with gVisor.
Each attack is a check that passes when the attack fails, and a control shows that the same step works where it must.
`docker inspect` makes sure of each container from the outside. A check that reads `docker` fails when `docker` fails, and no check is skipped.

| Section | What it proves |
|---|---|
| Start | No container of boxfork runs, and the daemon reports the isolation `gvisor`. |
| 1. Without `--allow-trusted` | A trusted sandbox is refused through the HTTP API, the CLI, a pool, the tool kit, MCP and a fork, with 403 `not_permitted` and a message that names the flag. MCP gives the description of the argument. An explicit `gvisor` gives a sandbox under `runsc`, and a level that does not exist gets 400. |
| 2. With `--allow-trusted` | A trusted sandbox runs under `runc` beside a sandbox under `runsc`. Its container has `CapDrop` `ALL`, no added capability, no privileged mode, only `no-new-privileges` in `SecurityOpt`, the limits of the other sandbox, and the network `boxfork`. `uname -r` gives the kernel of the machine in it, and the kernel of gVisor in the other. The API, `boxfork ls` and `boxfork info` show the level. |
| 3. No privilege of the host kernel | In `/proc/self/status` the five sets of capabilities are 0, `NoNewPrivs` is 1 and `Seccomp` is 2. As root, these operations fail: `chown` to another user, `mknod`, `mount`, a raw socket, a change of the clock, and a hard limit of open files made larger. The same `chown` works under gVisor. The sandbox sees only its own processes. |
| 4. The network | A trusted sandbox cannot connect to a sandbox under gVisor or to another trusted sandbox. A sandbox under gVisor cannot connect to a trusted sandbox. The machine reaches each server. A trusted sandbox has the name servers of the sandbox under gVisor, and a name lookup in it does not find another sandbox, which a container outside boxfork on the network does. A question from the trusted sandbox to the name server of Docker at `127.0.0.11` gets the name and the address of the container of another sandbox, but no ID: a reverse question for the address, and a question for the name `boxfork-<ID>`. A trusted sandbox and a sandbox under gVisor cannot connect to `169.254.169.254:80`, and a plain container outside boxfork can. |
| 5. The tool kit and MCP | Each makes a trusted sandbox, and its text says `trusted (no gVisor)`. `sandbox_list` over MCP gives the level. |
| 6. Fork, snapshot, reset and pool | A fork of a trusted sandbox is trusted, and a fork that asks for `gvisor` runs under `runsc`. A snapshot keeps the level. A trusted snapshot starts a trusted sandbox and a sandbox under gVisor, with its files. A reset of a sandbox under gVisor to a trusted snapshot keeps it under gVisor. A pool of trusted sandboxes gives none to a request of the default level. A trusted sandbox with an idle time is suspended. |
| 7. A restart without `--allow-trusted` | The trusted sandbox stays in the same container, reports `trusted` and runs its commands. `boxfork ls` and the field `stuck` of `GET` say why the daemon cannot bring it back. These get 403: a new trusted sandbox, also from the trusted snapshot, a fork that keeps the level or asks for it, a reset, a wake of the suspended trusted sandbox, a new trusted pool, the tool kit and MCP. A fork that asks for `gvisor` and a sandbox from the trusted snapshot run under `runsc`. A snapshot of the suspended trusted sandbox works, and the sandbox stays suspended with no container. A sandbox under gVisor from that snapshot has its files. The trusted pool has 0 ready, and `last_error` names the flag. `docker` shows no new container without gVisor, and the waiting sandbox of the pool is gone. |
| End | No sandbox and no container of boxfork are left. |

On 13 December 2026, 122 checks passed, none failed and none was skipped, on arm64, in a nested container with Docker 29.10.2 and gVisor `release-20261207.4`.

On 14 December 2026, with the checks of `127.0.0.11`, 127 checks passed and none failed, with Docker 29.10.2 and gVisor `release-20261130.0`.
With the build of `main` before [decision 43](decisions.md#43-the-name-of-a-container-holds-no-id-of-a-sandbox-and-a-start-removes-only-the-containers-with-the-mark-of-its-daemon), the three checks of an ID failed.
That machine has no metadata service of a cloud, so the script put its stand-in at `169.254.169.254`.
A break-it run with a daemon that kept the capabilities and did not refuse the level failed 10 checks.
In a break-it run without the rule of the daemon for the metadata address, a trusted sandbox connected to the stand-in.
The check of section 4 fails on that.

### What `upgrade.sh` proves

The script proves that an upgrade from 0.4.1 loses no sandbox, and what a downgrade back does.
0.4.1 names the container of a sandbox `boxfork-<sandbox ID>`, and this build gives it a random name ([decision 43](decisions.md#43-the-name-of-a-container-holds-no-id-of-a-sandbox-and-a-start-removes-only-the-containers-with-the-mark-of-its-daemon)).

| Section | What it proves |
|---|---|
| 1. The earlier build makes the sandboxes | A sandbox with a volume, a suspended sandbox with a volume, a paused sandbox, a pool of one, and a sandbox from a snapshot with a volume. `--volume` gives each sandbox one more volume, and one volume has no sandbox. Each volume holds a file of random data. Their containers have the name `boxfork-<sandbox ID>` and no mark of a daemon. |
| 2. This build starts on them | It lists each volume of the earlier build, with no flag, with the same checksum of its file. A new sandbox mounts them, and the daemon deletes two of them. A new volume keeps the name `boxfork-vol-<name>` and has the mark of the daemon in a label. The sandboxes of clients keep their containers, in their states. The start gives the containers new names, and the name server of Docker no longer knows `boxfork-<ID>`. The pool makes its waiting sandbox again, as at each change of the build. Then a command, a copy of a file in and out, a terminal session, a port bridge, a snapshot, a fork, a reset, a wake and a resume work. A create of the shape of the pool gets the waiting container. Each new container has a name without an ID and the mark of the daemon. |
| 3. The earlier build starts again | It removes no container, each sandbox runs its commands, also those with the new names, and a kill removes each one. |
| 4. Containers without a record | This build leaves a container with only a name of boxfork, one with the mark of another daemon, and one of an earlier build. The earlier build leaves the first one and removes the two others. |
| End | No sandbox and no container of boxfork are left. |

On 14 December 2026, from a daemon of the tag `v0.4.1` to this build, 44 checks passed and none failed.
It ran on arm64 in a nested container with Docker 29.10.2 and gVisor `release-20261130.0`.
Before the check of `boxfork info` was in the script, the build of `main` before decision 43 failed 8 checks as the new build. They are the checks of the names, of the mark and of section 4.
A GPU sandbox did not run in the script, because that machine has no GPU.

### The examples of the documentation

[scripts/proof/docs_examples.py](../scripts/proof/docs_examples.py) runs the examples of the pages against a real daemon, as a new person types them.
A unit test cannot do this. The test server has `/work` and each program of the computer of the test, and a real image does not.

A line before a fenced block marks the block as an example. The checker of the style ignores the line, and GitHub and the site do not show it.
A page of the site (`.mdx`) writes the marker as `{/* example: ... */}`.

```text
<!-- example: python; prints: hello -->
<!-- example: ts -->
<!-- example: sh; first: sb=$(boxfork create --timeout 1h); keeps -->
<!-- example: mcp sandbox_exec; prints: exit code: 0 | 42 -->
<!-- example: none; why: it needs a GPU -->
```

The first word is the kind of the block. The fields after it give what the page promises:

| Kind | How the script runs it |
|---|---|
| `python` | The block is a program. It runs with the Python SDK of the checkout. `in: <image>` runs a part of a program with a sandbox `sbx` of that image. |
| `ts` | The block is a program. Node 20 runs it as a `.mjs` file. The newest Node and Bun run it as a `.ts` file. Names after `ts` limit the runtimes. |
| `sh` | A block with `$ ` lines is a session. Each such line is a command, and the lines after it are what the page says that it prints. `...` in such a line stands for any text. An ID in the page stands for the ID that the run printed in its place. Another block runs with `bash -e`. `sandbox: <image>` gives the block a sandbox for each ID of a sandbox in it. |
| `mcp <tool>` | The block holds the arguments of one call of the tool. The script starts `boxfork mcp` with no flags, as the plugin does. |
| `none` | The block does not run. `why` gives the reason, and the report counts it. |

Each run must end with the status 0 and contain each text of `prints`.
The script lists the sandboxes, snapshots, pools and volumes before and after each run, and a run that leaves one fails.
`keeps` permits that for the next blocks of the page, and the script removes them at the end of the page.
`first` gives what the page did before the block, for example a file of the reader.

This command runs the examples of all pages. Without the variable of a runtime, the script reports the runs of that runtime as not run:

```sh
BOXFORK_URL=http://127.0.0.1:7070 BOXFORK_API_KEY=abx_... \
  PYTHON=/path/to/venv/bin/python NODES="/path/to/node20/bin/node /path/to/node26/bin/node" \
  BUN=/path/to/bun TS_SDK=$PWD/sdk/typescript \
  python3 -I scripts/proof/docs_examples.py
```

On 14 December 2026, the script ran on arm64 in a nested container: Docker 29.10.2, gVisor `release-20261207.4`, and the daemon that `install.sh` installs with its defaults.
It used Python 3.12.3, Node 20.20.2, Node 26.15.0 and Bun 1.4.5.
With the marks on the pages of `main` at `45083ad`, 28 of 78 runs failed, in 20 of 49 marked blocks.
With the corrected pages, the 85 runs of 54 marked blocks passed, and 6 blocks of the kind `none` did not run.

The script cannot prove these examples:

- An example with a model in the loop. It needs the key of a model API.
- An example on a GPU, because the machines of the runs have no GPU.
- `boxfork run` with a coding agent, which needs the key of a model and the package registry. [scripts/proof/recipes.sh](../scripts/proof/recipes.sh) proves the recipes.
- An example that starts 32 or 100 sandboxes at the same time.
- A block that is not marked. The marks are on the quick starts, the SDK pages, the guide, the page of the CLI, the quickstart of the site and the skill.

### What `two-daemons.sh` proves

The script checks what two daemons on one Docker share and keep apart ([decision 46](decisions.md#46-a-daemon-does-not-delete-a-volume-that-another-daemon-made-and-the-ownership-of-volumes-waits)).
[PR #201](https://github.com/mvplab-ai/boxfork/pull/201) added the script.
It starts A before B, and then both run at the same time. It does not synchronize two starts on an empty engine.

| Section | What it checks |
|---|---|
| Two daemons | A second daemon on the data directory of A does not start. The log of each daemon says one time that a second daemon uses this Docker, with the mark of the other. |
| A volume of daemon A | The volume has the label `boxfork.daemon` with the mark of A. B lists it and mounts it, as the documentation says. B does not delete it: `409 foreign`, with the mark of A and `docker volume rm`. The file of A stays. |
| A new default volume of A | A starts with `--volume`. Docker reports A's mark. No container holds the volume when B's delete gets `409 foreign`. Its file keeps the same checksum. A can delete it after a restart without the default. |
| A volume of 0.4.1 or earlier | Each daemon lists it, and B deletes it, as before. This is the documented limit. |
| A snapshot and the containers of A | B does not list, start from or delete the snapshot. A restart of B removes no container of A. |
| A lost state file | Three starts of B without its state file remove none of the 3 containers of its sandboxes. |
| A state file from a backup | A start that fails leaves the file as the backup, byte for byte, and the sandbox of the backup answers at the next start. |

This script is a separate manual check. `make test` and the current [workflows](../.github/workflows/e2e.yml) do not run it.
The job `control service with two daemons` uses the test engine and does not replace this Docker check.
The new default-volume section needs its own recorded run. A script in the tree or passing unit tests do not prove that run.

**Caution:** Use a separate, disposable Docker engine with no data to keep.
Older sections use fixed volume names. They can change a volume that existed before the script started.

### When you write a proof script

- Start with a comment that says what the script proves, and give an example command.
- Send requests to the HTTP API. Do not use the CLI for a time measurement.
- Make sure of the state from the outside, with the `docker` command, and not only with the answers of the daemon.
- Print one `PASS` or `FAIL` line for each check, and the number of failures at the end.
- Put each setting back that the script changes.
- End with an exit status that is not zero if a check failed.

## What CI runs

GitHub Actions runs three tiers of tests and two workflows that publish. Each check reads what a user sees: output, files, ids, exit codes and error codes.
A pull request must pass `fast` and `e2e` before a merge. These two are the required checks.
`k8s-e2e` is not a required check, because it runs only for some pull requests. When it runs for a pull request, read its result before the merge.

| Workflow | When | Machine |
|---|---|---|
| [fast](../.github/workflows/fast.yml) | Each push to a branch, and each pull request | A GitHub-hosted `ubuntu-24.04` runner. No container engine is used. |
| [e2e](../.github/workflows/e2e.yml) | Each pull request, and each push to `main` | A GitHub-hosted `ubuntu-24.04` runner, x86_64, with Docker and gVisor |
| [k8s-e2e](../.github/workflows/k8s-e2e.yml) | Each night, a run by hand, and each pull request that changes the operator, the control service, the chart, the Kubernetes proof scripts or the core module (`cmd/`, `internal/`, `go.mod`) | GitHub-hosted `ubuntu-24.04` runners, x86_64, with kind clusters on Docker and gVisor in the nodes |
| [release](../.github/workflows/release.yml) | Each tag `vMAJOR.MINOR.PATCH`, a run by hand, and each pull request that changes the workflow. A run by hand and a pull request are dry runs. | GitHub-hosted `ubuntu-24.04` runners, an `ubuntu-24.04-arm` runner for the install on arm64, and the macOS runners `macos-26` (Apple chip) and `macos-26-intel` (Intel chip) for the client for macOS |
| [deploy-site](../.github/workflows/deploy-site.yml) | Each push to `main` that changes `docs/`, `site/`, `skills/` or `ROADMAP.md`, and a run by hand | A GitHub-hosted `ubuntu-24.04` runner |

### The jobs of `fast`

| Job | What it runs |
|---|---|
| `make test-go`, `make test-control`, `make test-operator`, `make test-python on Python 3.9`, `make test-typescript`, `make test-install` | One job for each part of `make test`. The job `plan` reads the list from the target `test` in the [Makefile](../Makefile). Thus a new part of `make test` gets its job with no change to the workflow. `plan` fails if a name in the list is not a target `test-<name>` of the Makefile. |
| `make test-python on Python 3.15` | The tests of the Python SDK again, on the newest Python. |
| `make test-python on Python 3.12` | The tests of the Python SDK again, on 3.12. The `ssl` module of 3.10, 3.11 and 3.12 gives the end of a TLS stream where the others give the reset of the connection, and a port bridge tells those two ends apart. |
| `docs and site` | `make docs-check`, then `npm ci` and `npm run build` in [site/](../site). The build fails on a broken link, a broken anchor or a diagram that shows as code. `make docs-check` also runs [scripts/plugin_check.py](../scripts/plugin_check.py), which fails when the plugin for Claude Code does not load the skill of the repository. |

The build of the site in CI does not start a browser.
It sets `BOXFORK_MERMAID_CACHE_ONLY`, and it uses the SVG files in [site/src/mermaid](../site/src/mermaid).
If you change a Mermaid diagram, the build in CI fails and names the diagram.
Run `npm run build` in `site/` on a computer with Chrome, and commit the new SVG files.

The versions are the versions that the project files ask for:

| Tool | Version | Source |
|---|---|---|
| Go | From the line `go` | [go.mod](../go.mod) |
| Python | 3.9, the oldest version that the SDK supports. `make test-python` also runs on 3.15, the newest version, and on 3.12. | [sdk/python/pyproject.toml](../sdk/python/pyproject.toml) |
| Bun | 1.3.11 | [sdk/typescript/bun.lock](../sdk/typescript/bun.lock) |
| Node.js | 24. Astro needs 22.23.4 or later. | [site/package-lock.json](../site/package-lock.json) |
| Helm | 4.3.2, for the chart tests of `make test-operator`. The runner has an older Helm, whose `install --dry-run=client` asks for a cluster. | [install.md](install.md) |

### The jobs of `e2e`

The job `one daemon, end to end` does these steps in sequence:

1. It builds a release with `make dist`.
2. It installs the release with [scripts/install.sh](../scripts/install.sh) `--from` the archive, `--isolation gvisor` and `--require-daemon`. The installer adds gVisor to Docker.
3. It runs a container with the runtime `runsc` and keeps the output of `dmesg`. This is the evidence that gVisor works on the runner.
4. It runs the proof scripts one after the other: `journey.sh`, `shell.sh`, `ports.sh`, `run.sh`, `mcp_e2e.py`, `toolkit_e2e.py`, `aio_e2e.py`, `pool.sh`, `conn.sh`, `reset.sh`, `reset-faults.sh` and `trusted.sh`.
   `trusted.sh` changes `BOXFORK_EXTRA_ARGS` and restarts the service. It ends with the service as its command `DENY` makes it, without `--allow-trusted`.
5. It makes sure that no container of boxfork is left.
6. If a step failed, it uploads the logs of the scripts and of the daemon as the artifact `proof-logs`.

The proof scripts use their default values. The API key stays in `/var/lib/boxfork/api-key`, and the workflow hides it in the logs.

The job `the recipes of boxfork run` installs a release on a runner of its own and runs [scripts/proof/recipes.sh](../scripts/proof/recipes.sh).
It is not one of the required checks.
Each recipe installs a real program from a real package registry, and a registry that is down must not block each pull request.
The job also does not run for a release, because [release.yml](../.github/workflows/release.yml) calls this workflow and waits for each job in it.
The job `one daemon, end to end` proves the command itself with a stand-in for an agent.

The job `the examples of the documentation` installs a release with the defaults of the installer, and makes sure that the isolation is gVisor.
Then it installs the two SDKs as the pages install them, and runs [scripts/proof/docs_examples.py](../scripts/proof/docs_examples.py) with Python, Node 20, the newest Node and the newest Bun.
It is not one of the required checks, for the reason that the recipes job gives. The examples pull images, and install packages from PyPI and npm.
The job also does not run for a release. [The examples of the documentation](#the-examples-of-the-documentation) gives what it proves.

The job `a provider of OpenEnv` installs the package `integrations/openenv`, runs `make test-openenv`, builds and checks the package with [scripts/openenv_package.sh](../scripts/openenv_package.sh), installs a release and runs [scripts/proof/openenv.sh](../scripts/proof/openenv.sh).
The package check is here because a release publishes `boxfork-openenv` to PyPI, and nothing takes the place of a version that PyPI holds.
It is not one of the required checks, for the reason that the recipes job gives.
It pulls the image of an environment and the `openenv` package from the internet.
The job also does not run for a release.
It runs eight environments at the same time, and not the 64 of the issue for large numbers, because a runner has two cores.

The job `the process isolation mode` first runs the Go tests of the mode as root, and then [scripts/proof/process.sh](../scripts/proof/process.sh) inside a container.
The Go tests are the tests of `internal/engine/process` and of `internal/guest` that run only on Linux.
They run in a container with the default rights of Docker, as root, with `BOXFORK_REQUIRE_KERNEL=1`.
With that variable, a test that has no root or no Landlock fails, and it does not skip.
The job runs them two times: one time without the race detector, and one time with it.

For the proof, the job builds the daemon and the probe `confined` on the runner.
So the container of the proof needs no Go and no checkout of its own.
The container comes from the image `python:3.12-slim`, with `--init` and with the default rights of Docker: no `--privileged` and no `--cap-add`.
One step before the proof prints the capabilities of such a container, which is the evidence that it has the default rights and no more.
The image has `python3`, because a sandbox of that mode uses the programs of its container, and the proof serves a port from a sandbox.
`--init` gives the container an init that collects the processes that a sandbox leaves behind.

The job `control service with two daemons` runs [scripts/proof/control-phase3.sh](../scripts/proof/control-phase3.sh). It needs no engine.
Then it runs `make test-behind-control`: the port tests of the two SDKs through a control service, over HTTP and over HTTPS.

The job `a control service in front of one daemon` installs a release with gVisor and starts a `boxfork-control` on the runner.
The daemon joins it at `127.0.0.2`, and the clients use `127.0.0.1`.
Then `ports.sh`, `shell.sh` and [scripts/proof/control-cuts.sh](../scripts/proof/control-cuts.sh) get only the address and the key of the control service.
`systemd` starts the control service again after its kill and its stop, as it starts the daemon.

For the cut of the join connections alone, `control-cuts.sh` gets `ss -K`, which destroys the end of the daemon of each connection to `127.0.0.2:7080`.
The other end then gets a reset.
A rule of the firewall that rejected both directions for 2 seconds was the first cut. It cut nothing when no packet passed between the two rules, because each rule dropped the resets of the other.
In one run of CI, the bridge and the session then carried on for 30 minutes, until the timeout of the sandbox.

Now a cut that leaves open a connection between the daemon and the control service fails at once.
A round whose clients see no cut in 60 seconds also fails, and the script ends its clients.

gVisor works on the GitHub-hosted runner, and the e2e workflow runs all sandboxes under gVisor.
On 6 December 2026 the installer put gVisor `release-20261130.0` on the runner. Docker then listed the runtime `runsc`.
gVisor used its default platform, `systrap`.
In a sandbox, `uname -r` gave `4.19.0-gvisor`. The host kernel was `7.0.0-1020-azure`.

The daemon started with `--isolation gvisor`, and `journey.sh` makes sure that the engine runs each sandbox with `runsc`.
The times on a runner are not the times of [performance.md](performance.md). The workflow does not compare them with a limit.

### The jobs of `k8s-e2e`

The workflow makes kind clusters with [scripts/kind-gvisor.sh](../scripts/kind-gvisor.sh). Then it runs the proof scripts for Kubernetes on them.
kind 0.33.0 makes nodes with Kubernetes 1.37.0, the version of the runs by hand. The workflow checks the SHA-256 of kind, `kubectl` and Helm.

| Job | What it runs |
|---|---|
| `chart, snapshots and drains on one cluster` | One cluster with a control plane and two workers. Then [k8s-phase1.sh](../scripts/proof/k8s-phase1.sh), [k8s-phase2.sh](../scripts/proof/k8s-phase2.sh), [k8s-phase4.sh](../scripts/proof/k8s-phase4.sh) and [k8s-sessions.sh](../scripts/proof/k8s-sessions.sh), one after the other. Each script installs the chart again. |
| `a port bridge and a terminal through a control service` | One cluster with a control plane and two workers. Then [k8s-sessions.sh](../scripts/proof/k8s-sessions.sh) with `CONTROL=yes`: a control service with HTTPS in the container of the client, which the API service joins. `ports.sh`, `shell.sh` and `control-cuts.sh` get only the address and the key of the control service. |
| `two clusters join a control service` | Two clusters: one node, and a control plane with one worker. Then [control-k8s.sh](../scripts/proof/control-k8s.sh). |

If a job fails, it uploads the logs of the scripts and the state of the cluster as an artifact.

The workflow gives the scripts three settings that the runner needs. None of them changes a check:

1. `k8s-phase4.sh` gets `CPUS=0.5`. Each node of kind has the 4 CPUs of the runner. Check h moves a sandbox to the worker with the four sandboxes of check d. With 1 CPU for each sandbox, the scheduler said `1 Insufficient cpu`.
2. `control-k8s.sh` gets `HOST`, the address of the bridge of the Docker network `kind` on the runner. A NAT rule sends the traffic for that address to `127.0.0.1` of the runner, as Docker Desktop and Podman do. The control service listens on `127.0.0.1`.
3. The checkout has all the history, because check e of `k8s-phase2.sh` compares `sdk/python` with `origin/main`.

gVisor works in the nodes of kind on the GitHub-hosted runner.
On 6 December 2026, `kind-gvisor.sh` put gVisor `20261130.0` in each node. A pod with the RuntimeClass `gvisor` gave `uname -r` `4.19.0-gvisor`, and runsc ran with `--overlay2=none`.
A pod with `gvisor-offline` had no network device but `lo`.
In [run 47698319332](https://github.com/mvplab-ai/boxfork/actions/runs/47698319332), all checks passed: 38 of `k8s-phase1.sh`, 56 of `k8s-phase2.sh`, 60 of `k8s-phase4.sh` and 32 of `control-k8s.sh`.

### The jobs of `release`

The workflow makes a release from a tag. [releasing.md](releasing.md#what-the-workflow-does) gives each job and the steps of a maintainer.
Before it publishes, it proves these items:

- `fast` and `e2e` pass on the commit of the tag. The workflow calls them as they are.
- On an x86_64 runner and on an arm64 runner, the archive of the chip type installs with `install.sh` from standard input and `--isolation gvisor`.
  Then the CLI shows the version of the tag, and one sandbox runs a command under gVisor.
- The copy of `install.sh` in the release contains the address of the release.
- On a macOS runner with an Apple chip and on one with an Intel chip, `install-client.sh` installs the archive of the chip type.
  It compares the checksum first.
  Then `boxfork version` shows the version of the tag, and `boxfork mcp` answers `initialize` and lists its tools. The copy of `install-client.sh` contains the address of the release.
- Two runs of `make dist` give the same files.
- Each of the four images has amd64 and arm64. A push to a registry on the runner with `skopeo` keeps the digest that the build recorded.
  The amd64 image runs on an x86_64 runner, and the arm64 image runs on an arm64 runner.
- The two Python packages build, and each wheel installs in a new environment.
  The wheel of `boxfork` needs no other package. The wheel of `boxfork-openenv` takes `boxfork` from the wheel of this commit, and `openenv` and PyYAML from PyPI.

A dry run proves the same items and publishes nothing.
The jobs that push to GHCR, attest and make the release run only for a tag, in the environment `release`. A dry run cannot prove them.
After the release, the job `install and verify the release as a user does` runs the install command of the release notes and `gh attestation verify`. It runs only for a tag, so a dry run cannot prove it either.
The same applies to the two jobs that install the client for macOS from the release.

A dry run on 6 December 2026 passed all jobs before the publication ([run 47694798997](https://github.com/mvplab-ai/boxfork/actions/runs/47694798997), and [run 47695251031](https://github.com/mvplab-ai/boxfork/actions/runs/47695251031) after a change of the image labels).
In a sandbox, `uname -m; uname -r` gave `x86_64` and `4.19.0-gvisor` on the x86_64 runner, and `aarch64` and `4.19.0-gvisor` on the arm64 runner.
Thus gVisor also works on the GitHub-hosted arm64 runner.

### The jobs of `deploy-site`

The job `build the site` writes the commit into `/version.txt` and runs `npm run build`. Then `cf deploy --dry-run` reads the settings of the Worker, without credentials.
The job `deploy to boxfork.dev` runs only on `main`, in the environment `site`. If a newer commit of `main` changed the site, it deploys nothing ([releasing.md](releasing.md#the-site)).
Else it deploys with `cf deploy`, then it reads `https://boxfork.dev/version.txt` until it shows the commit.
It also makes sure that five pages of the site answer with 200.

### Which check proves which feature

| Feature | The check in CI that proves it |
|---|---|
| Create | `journey.sh` 1: `create` prints an id, `ls` lists it, a container has its label. `mcp_e2e.py`: `sandbox_create`. |
| Run a command | `journey.sh` 1: the output and the exit status. `mcp_e2e.py` and `toolkit_e2e.py`: the output and the exit code reach the agent. |
| Stream the output | `journey.sh` 2: the first line arrives before the command ends. `reset.sh`: a streamed command gets the news of a reset. |
| Names resolve | `journey.sh` 1a: `getent hosts example.com` in a sandbox prints an address. A sandbox without a network prints none, keeps the resolver file of the engine, and gets no warning in the log. A failure prints the name servers of the sandbox, a connection by address, the two resolver files of the machine and the lines of the log about names. |
| Files | `journey.sh` 3: a binary file of 1 MiB goes in and out the same, through the CLI and the SDK. `mcp_e2e.py`: write and read. |
| Timeout | `journey.sh` 4: a command past its timeout exits with 124. A sandbox past its timeout is gone, with `sandbox_not_found`. |
| Kill | `journey.sh` 6: the sandbox and its container go, and the CLI and the SDK say why. `mcp_e2e.py`: `sandbox_kill`. |
| Snapshot | `journey.sh` 5: a sandbox from the snapshot has the files. `mcp_e2e.py` and `toolkit_e2e.py`: `sandbox_snapshot`. |
| Fork | `journey.sh` 5: each copy has the files, and a write in one copy does not reach the others. `mcp_e2e.py`: `sandbox_fork`. |
| Warm pool | `pool.sh`: all sections. `journey.sh` 9: a create through the SDK gets a container that ran before the request. |
| Kept connection | `conn.sh`: all sections. |
| A program in a fresh sandbox (`boxfork run`) | `run.sh`: all sections, and the part for the process isolation mode in the job of that mode. The setup that runs one time, the snapshot that is the cache, `--fresh`, the project in `/work`, the exit status, a value of `--env` that is in no place that boxfork keeps, `--out`, `--rm`, the commands that the end prints, an interrupt during the setup, and a program that destroys the filesystem of its own sandbox. `make test-go`: the tests of `cmd/boxfork` for the order of the calls, the bounds of the copy, the links it leaves and each way out. |
| What comes back out of a sandbox | `run.sh` sections 13 to 16: a hostile `/work`, `--with-git`, `boxfork cp` of a directory in both directions, and the bounds against a file of 2 GiB. `make test-go`: the table of `cmd/boxfork/copyout_test.go`, which answers each listing and each read as a hostile helper would. |
| The recipes of `boxfork run` | `recipes.sh`, in a job that is not required: each recipe installs its program and the program gives its version. |
| Terminal session | `shell.sh`: all sections. A session through a pipe, a session on a real pseudo-terminal, the size and a change of it, SIGWINCH, Ctrl-C, the settings of the client's terminal, the exit status, a kill under a session, a suspended sandbox that wakes, and a client that goes away. |
| Session without a terminal | `shell.sh` 1, 1a, 1b and 1c: the two outputs apart, every byte of a binary file, a large output whole, and a pipe that ends while a command still runs. Section 1c also runs the documented example `boxfork shell --no-tty <sandbox> -- make 2> errors.txt` at a keyboard, and reads the file. |
| The input of a session | `shell.sh` 1d: a paste of one mebibyte arrives whole, with its checksum, and a script of 300 KB on a pipe into `--tty` ends the session. |
| The terminal of the person | `shell.sh` 5, 5a and 5b: raw mode with a terminal in the sandbox, the line discipline that stays with `--no-tty`, and an output whose reader goes away while the program writes. |
| The end of a session | `shell.sh` 10, 10a, 10b and 10c: a client that goes away, one that goes away while the program writes to its error output, an image without `tr` and `grep`, and a restart of the daemon. |
| The limits of the hangup | `shell.sh` 10d: a job that a session left in the background carries the mark of that session, and a restart of the daemon keeps it. |
| A client that reads slowly | `shell.sh` 12: a reader that reads nothing for 5, 25, 40 and 55 seconds after the end of the program gets all the output and the exit status, or a cut that it is told of, and never an end with bytes missing. A pause under 45 seconds, and each pause on a daemon, gets the whole output. The sockets on the way can hold all of the output, so whether a pause of 55 seconds is cut on Kubernetes depends on the machine. On Kubernetes a program that writes without end, with a reader that takes nothing for 75 seconds, must get a cut that names its pause, and nothing of it is left in the API service or in the sandbox. The connection of a session has TCP keep-alive. |
| Nothing left after each end | `shell.sh` 12b: five clients killed while output waits, and a kill of the daemon or the API service with `SIGKILL` under three sessions, one with output that nobody reads. After each, no helper of a session and no program of one is left in the sandbox, which still runs a command. The kill needs `KILL_API`: CI gives `systemctl kill -s KILL boxfork` and a restart, and `k8s-sessions.sh` kills the process of the API service, which the kubelet starts again. |
| A port bridge | `ports.sh` 1 and 2: an HTTP server in a sandbox answers through `boxfork port-forward`, through `Sandbox.forward` and through `AsyncSandbox.forward`. The local address is one line of the output, and the end of a forward closes the local port. |
| A WebSocket through the bridge | `ports.sh` 3: a handshake and a text frame that comes back, against a server of the standard library in the sandbox. OpenEnv uses WebSockets. |
| A provider of OpenEnv | `openenv.sh` 1 to 4: the client of OpenEnv starts a real environment with `BoxforkProvider`, `reset` and the steps of two episodes give the right answers, the tools of the environment answer, the kernel in the sandbox is the kernel of gVisor, and the client leaves no sandbox. |
| Where the variables of a trainer go | `openenv.sh` 3: the server of the environment has the variable of the caller, and the sandbox itself does not. The unit test `TestWhatTheCreateOfTheSandboxCarries` reads the request that creates the sandbox. |
| Many environments of OpenEnv | `openenv.sh` 5, 6 and 7: environments at the same time, with a pool of the image and without one, each running its episodes. The script gives the time to start one and the steps each second. |
| Where the server of an environment listens | `openenv.sh` 2b reads `/proc/net/tcp` of the sandbox: the server listens on `127.0.0.1` and on no other address. |
| A pool that serves the providers | `openenv.sh` 4d: a create of the kind that the example asks for takes a sandbox from a pool of that kind, and a create of another kind does not. `test_provider.TestThePool` proves the same against the test server. |
| The example of TRL | `openenv.sh` 4e runs its `rollouts` way on the engine. `test_example.py` runs it with stand-ins, and the `train` way was run by hand on a CPU for one step. |
| The bytes of a port | `ports.sh` 4: one mebibyte each way, with a checksum of each direction. |
| Many bridges at once | `ports.sh` 5: 32 connections to one sandbox, each one answering, and no helper of a bridge left after them. |
| A port with nothing on it | `ports.sh` 6: the code `port_closed`, before the upgrade, with a message that names the port and says what to do. |
| A bridge without a network | `ports.sh` 7: a sandbox created with `--no-network` serves its loopback port through a forward. |
| The end of a bridge | `ports.sh` 8 and 9: a client that goes away leaves no helper in the sandbox, and a kill ends each connection that is open. |
| A bridge wakes a sandbox | `ports.sh` 10: a suspended sandbox is running after a request for a port, and it serves its port once its program is started again. |
| What the route refuses | `ports.sh` 11: six values that no port can be, a request without the key, a request without the headers of the upgrade, a body with a field in it, and a sandbox that is gone. |
| The time of a bridge | `ports.sh` 12: the median of 100 small requests, beside the median of the same 100 inside the sandbox. The difference is the cost of the bridge. |
| The limit of sessions | `ports.sh` 14: the limit of bridges open to one sandbox at once, 128 on a daemon and 32 on Kubernetes (`MAX_SESSIONS`). The sandbox then still runs a command and writes and reads a file, and the next bridge gets 429 `limit_reached` with `Retry-After`. |
| Suspend and wake | `journey.sh` 8: the container of an idle sandbox goes, and a command wakes it with its files. `conn.sh` 9. |
| Volumes | `journey.sh` 7: a file outlives its sandbox, and a read-only mount refuses a write. `reset.sh`: the volumes stay through a reset. |
| Reset | `reset.sh` and `reset-faults.sh`: all sections. `journey.sh` 5, `mcp_e2e.py` and `toolkit_e2e.py`: the files of the snapshot under the same id. |
| GPU | Not in CI yet. The GitHub-hosted runners have no GPU. `make test-go` runs the GPU allocator against a stand-in for `nvidia-smi`. |
| MCP | `mcp_e2e.py`: the ten tools over standard input and output, and the end of the session removes its sandboxes. |
| Tool kit for any LLM | `toolkit_e2e.py`: a scripted model in the shapes of Chat Completions and Messages, code blocks, error codes, and `close`. |
| Pools through the SDK | `journey.sh` 9, and `make test-python`. |
| The async Python client | `aio_e2e.py`: 8 sandboxes at the same time from one event loop, with streamed output, files, a snapshot, a reset and a kill. |
| The connections of the async client | `aio_e2e.py`: a callback that calls the daemon while streamed commands hold all connections. A connection is used again after 15 seconds, and replaced after 135 seconds, when the daemon closed it. |
| Kubernetes | `k8s-phase1.sh`: the chart, Sandbox objects under gVisor, the SDK through the API service, and the network policies. `k8s-phase2.sh`: snapshots, forks and pools across nodes, the registry, and suspensions. `make test-operator`: the operator against fake clients. |
| Clusters | `control-phase3.sh`: two daemons join one control service, and the SDK places, runs, forks and kills through it. `make test-control`. |
| Drains | `k8s-phase4.sh`: a cordon, the budget of each sandbox, and `kubectl drain` of a node with four sandboxes. Each sandbox moves to the other worker with its files, and a client that writes during the move loses no write that it saw end. |
| A port bridge and a terminal on Kubernetes | `k8s-sessions.sh`: the exec policy refuses the token of the API service the pods of the operator, the API service, a node agent and the registry, and permits the pods of two sandboxes. Then `ports.sh` and `shell.sh` with `PLATFORM=kubernetes`, from a container on the network of kind, through a NodePort. On Kubernetes, check 13 of `ports.sh` reads a cut after a stall of 75 seconds before an answer of 256 MiB, more than any buffer on the way holds. Then it checks that the API service holds no connection of the bridge and logs no heartbeat of client-go that is left. The pods land where the scheduler puts them, as on the three nodes of CI. A measure of the API service runs on the node of its pod at the time, through a probe pod on each node, and a measure that counts no connection fails. |
| A port bridge and a terminal through a control service | The job `a control service in front of one daemon`: `ports.sh` and `shell.sh` with the address and the key of the control service, and `control-cuts.sh` for five cuts under a bridge and a session. `k8s-sessions.sh` with `CONTROL=yes` does the same with the API service of a kind cluster. `make test-behind-control`: the port tests of the two SDKs. `make test-control`: the tests of [control/internal/router/ports_test.go](../control/internal/router/ports_test.go), [shell_test.go](../control/internal/router/shell_test.go) and [kill_test.go](../control/cmd/boxfork-control/kill_test.go), for the ends, the refusals, the limits, the key, a daemon of 0.4.1 and `SIGKILL` of each process. |
| Trusted sandboxes | `trusted.sh`: all sections. `make test-go`: [internal/sandbox/trusted_test.go](../internal/sandbox/trusted_test.go) for the level, the snapshot rule, forks, resets, pools, suspend and a restart without the flag. [internal/api/trusted_test.go](../internal/api/trusted_test.go) for each route and code, [internal/tools/trusted_test.go](../internal/tools/trusted_test.go) and [internal/mcp/trusted_test.go](../internal/mcp/trusted_test.go) for the argument and the refusal that a model gets, and [cmd/boxfork/trusted_test.go](../cmd/boxfork/trusted_test.go) for the runtime and the CLI. `bin/boxfork-testserver --allow-trusted` gives the SDK tests a daemon that permits the level. |
| The process isolation mode | `process.sh`, in a container with the default rights of Docker: two sandboxes that keep their files, their signals and their environment apart, a write outside the folder, the seccomp filter and the sockets it refuses, the ports, a sandbox without a network, the limit of processes, a snapshot, a fork, a reset, a port bridge, a shared volume, a volume that a client mounts in a folder of a sandbox, a sandbox that outlives a kill of the daemon, and the users and groups of the accounts of the machine, which no sandbox gets. The runner has no GPU, so section 13 writes `skipped: no GPU`. Then `run.sh` with `ISOLATION=process`, in the same kind of container: `boxfork run` with an agent of the container, a setup and its snapshot, `--out`, links in both directions, and a signal. The Linux tests of `internal/engine/process` and `internal/guest` run as root in the job `the process isolation mode`, with `BOXFORK_REQUIRE_KERNEL=1`, without and with the race detector. `make test-go` on the runner of `fast` is not root, so it runs most of those tests only as skips. |

## The rule for a change

Each change needs these three things, as applicable:

1. **Tests.** A test that fails without the change. All of `make test` passes.
2. **Break-it checks**, for each new safety rule. A rule without a test that can fail is not done.
3. **A run on a real engine**, for behavior that the test engine cannot show.
   Use a proof script if one applies to your change. Add a section to it, or write a new script.

Do not lower a test bar to make a change pass. [../CONTRIBUTING.md](../CONTRIBUTING.md#the-test-bar) gives the rule.

In the pull request, say what you ran and on which machine. Say what you did not run.

## Not proven

- The checks of [scripts/proof/gpu-host.sh](../scripts/proof/gpu-host.sh) ran by hand on one Google Cloud VM with one NVIDIA L4, as two parts ([gcp.md](gcp.md#what-ran-on-a-real-project)). The tests in CI use stand-ins for GPUs.
- On x86_64, CI runs the tests and the proof scripts on GitHub-hosted runners with Docker and gVisor. The installer and `gpu-host.sh` also ran on that Google Cloud VM.
- The Google Cloud guide ran on a real project with Way 1 and a GPU VM, and `k3s-guide.sh` ran on three Google Cloud VMs. Nobody ran the AWS guide or Way 2 of the Google Cloud guide on a real account.
- The real engines were Docker with gVisor on arm64 in a nested virtual machine, Podman, the Google Cloud VMs and CI.
  A nested virtual machine changes the times. Do not compare its numbers with numbers from a different machine.
- Nobody ran the installer on a system without `apt`. Nobody ran the tools with a live model.
- CI has no GPU. The proof scripts for GPUs run only by hand.
- The process isolation mode ran in a container with the default rights of Docker.
  On the kernel of that run, kernel 7.1.8 with Landlock ABI 9, the daemon measures that Landlock governs TCP ports.
  [security.md](security.md#whether-the-kernel-holds-a-sandbox-to-its-own-ports) gives that measurement.
- Release 0.4.0 ran `process.sh` in a GPU container that Runpod rents, on kernel 6.8 with Landlock ABI 4: 232 of 233 checks passed.
  Issue [#156](https://github.com/mvplab-ai/boxfork/issues/156) gives the record and the two defects that release 0.4.1 corrects.
- The build of 0.4.1 ran `process.sh` in a Pod of Runpod with two NVIDIA A40, on kernel 6.8: 251 checks passed and none failed, with section 13.
  Its user namespace maps 65,536 users (`uid_map` `0 655360 65536`), and the sandboxes ran as users from 40000 up.
- In that run the check of PyTorch in section 13 skipped by mistake: it took a failed import for "not there".
  An import of PyTorch starts a thread for each CPU, and the limit of the proof, 48 processes, counts threads.
  On a machine of 9 CPUs with a limit of 20, the same import failed in 5 runs of 5. The Pod itself did not show its cause.
- The check now asks if PyTorch is there without an import. The corrected check ran only with the CPU in the place of a GPU.
  Beside the proof, PyTorch ran a matrix product on each GPU of that Pod, in a sandbox with that GPU.
- Docker on the test machine maps each user, so only that Pod ran `process.sh` in a user namespace.
- The proof script kills the daemon at a few moments only.
  These are: while a command runs, during a create, while a snapshot holds a sandbox still, and two times in a row.
  It does not kill the daemon at each moment of each operation.
  A kill during a create lands where the timing of the run puts it.
- CI runs the proof scripts for Kubernetes only on kind clusters on one x86_64 runner, with Docker. Nobody ran them on a cloud cluster.
- The test of the OpenAPI file uses the answers of a daemon on the test engine. No real engine, control service or API service of a cluster gave answers to it.
  The checks do not see a query parameter that a handler reads and the file does not name.
  One generator, `openapi-python-client` 0.30.0, made a client from the file, and that client did a create, a command and a kill against `boxfork-testserver`. CI does not run a generator.
- Port bridges and terminal sessions ran through the control service by hand on one arm64 Mac.
  To a daemon on Docker with gVisor, over HTTP: `ports.sh` passed 117 checks, `shell.sh` 121 and `control-cuts.sh` 45, with 0 failed.
  To the API service of a kind cluster, over HTTPS: `ports.sh` passed 118 checks, `shell.sh` 128 and `control-cuts.sh` 45, with 0 failed.
  In each of the two, a bridge and a terminal session stayed open with no traffic for 10 minutes, and worked after it.
- In CI, the control service, the daemon and the clients are on one runner. No run used two machines or a real network between them.
- On macOS, a reset that arrives on a loopback connection while its reader reads can be lost. The end then arrives with TCP keep-alive, after 15 seconds.
  The tests of the control service saw this on macOS. A probe on Linux lost no reset, and the proof scripts on Linux kill under bytes in each direction.
