# TypeScript SDK reference

This page gives each public class, function and error of the TypeScript SDK of boxfork.
The page is for a person who writes a TypeScript or JavaScript program that uses sandboxes.

The SDK is a client of the HTTP API of the daemon. It has no dependencies.
It runs on Node 20 or later and on Bun. Each call that asks the daemon returns a `Promise`.
The SDK has the calls of the Python SDK, with names in camel case.
[What the Python SDK has and this SDK does not](#what-the-python-sdk-has-and-this-sdk-does-not) gives the differences.

Source:

- [sdk/typescript/src/sandbox.ts](../../sdk/typescript/src/sandbox.ts) has the sandboxes, the files, the snapshots, the volumes and the pools.
- [sdk/typescript/src/ports.ts](../../sdk/typescript/src/ports.ts) has the port bridge.
- [sdk/typescript/src/steps.ts](../../sdk/typescript/src/steps.ts) has `runSteps`, the helper for a long task, and its errors.
- [sdk/typescript/src/toolkit.ts](../../sdk/typescript/src/toolkit.ts) has the tool kit for a model.
- [sdk/typescript/src/errors.ts](../../sdk/typescript/src/errors.ts) has the errors of the HTTP API.
- [sdk/typescript/src/http.ts](../../sdk/typescript/src/http.ts) has the connection to the daemon.

Each example of this page is also plain JavaScript, so it runs as printed on Node 20 and on Bun:

- On Node 20 and later, put the example in a file with the extension `.mjs`, and run `node example.mjs`.
- On Bun, and on a Node that strips the types of TypeScript, a file with the extension `.ts` also works.
- In a project with `strict` TypeScript, add the types that the compiler asks for.
- Only the example of [Kill a sandbox at the end of a block](#kill-a-sandbox-at-the-end-of-a-block) needs a newer runtime.

Two checks keep the examples true:

- The test [sdk/typescript/test/examples.test.ts](../../sdk/typescript/test/examples.test.ts) runs each TypeScript example of this page against the test server.
  The test server runs each command on the machine of the test. So the test puts the paths `/work` and `/data` of an example in a folder of its own, and it serves port 8000 itself.
- The proof script [scripts/proof/docs_examples.py](../../scripts/proof/docs_examples.py) runs each example against a real daemon.
  Node 20 runs each example as a `.mjs` file. The newest Node and Bun run it as a `.ts` file.
  [testing.md](../testing.md#the-examples-of-the-documentation) gives the runs.

## Installation

No release puts the SDK on npm at this time. Install it from a clone of the repository.
The build needs the network one time, for the TypeScript compiler.

1. Clone the repository and build the SDK:

   ```sh
   git clone https://github.com/mvplab-ai/boxfork.git
   cd boxfork/sdk/typescript
   npm install
   npm run build
   ```

2. In your project, install the package from that directory:

   ```sh
   npm install /path/to/boxfork/sdk/typescript
   ```

3. The examples use `await` outside a function, which only an ES module permits. Make your project an ES module:

   ```sh
   npm pkg set type=module
   ```

The package name is `boxfork`. The version in `package.json` is the version of the release of the clone.

<!-- example: ts; prints: hello -->
```ts
import { Sandbox } from "boxfork";

const sbx = await Sandbox.create({ image: "python:3.12" });
try {
  await sbx.files.write("/work/hello.py", "print('hello')");
  console.log((await sbx.run("python3 /work/hello.py")).stdout);
} finally {
  await sbx.kill();
}
```

## Public names

`import { ... } from "boxfork"` gives these names:

| Name | Kind | Function |
|---|---|---|
| `Sandbox` | class | Create and control a sandbox. |
| `Commands`, `Files` | classes | The commands and the files of one sandbox: `sbx.commands` and `sbx.files`. |
| `Snapshot` | class | A snapshot. |
| `Volume` | class | A volume. |
| `Pool` | class | A pool. |
| `PortForward`, `PortStream` | classes | A port of a sandbox. See [Ports](#ports). |
| `gpus` | function | List the GPUs of the host. |
| `hostInfo` | function | Describe the daemon. |
| `parseMount` | function | Read a mount written as `"name:/path"`. |
| `runSteps` | function | Run a long task in steps. See [The helper for a long task](#the-helper-for-a-long-task). |
| `Toolkit`, `ToolResult` | classes | Give the sandbox tools to a model. |
| `BoxforkError` and thirteen more | errors | See [Errors](#errors). |

These types are also exported: `SandboxInfo`, `CommandResult`, `Entry`, `GPU`, `Mount`, `HostInfo`, `KernelInfo`, `StepsResult`, `ConnectionOptions`, `CreateOptions`, `ForkOptions`, `RunOptions`, `WriteOptions`, `PoolOptions`, `RunStepsOptions`, `ToolkitOptions`, `ToolDefinition` and `ToolFormat`.

## Connection to the daemon

Each function that calls the daemon accepts the options `url` and `apiKey`.
The objects that these functions return keep the connection, thus their methods do not need the options again.

| Option | Type | Default |
|---|---|---|
| `url` | `string` | The `BOXFORK_URL` variable, then `http://127.0.0.1:7070`. |
| `apiKey` | `string` | The `BOXFORK_API_KEY` variable, then the key file of a local daemon. |

Rules:

- An address without `http://` or `https://` gets `http://`.
- The SDK reads the key file only when the host in the address is `localhost`, `127.0.0.1` or `[::1]`.
- The key file is `api-key` in the data directory of the daemon.
- The data directory is `BOXFORK_DATA_DIR`. Without that variable, it is `/var/lib/boxfork` for the root user and `~/.boxfork` for other users.
- If the SDK finds no key, it throws `BoxforkError`. If the address is wrong, it throws `BoxforkError`.
- The SDK sets no time limit on a request. The daemon controls the time limits of sandboxes and commands.
  The `fetch` of Node and of Bun stops a request that gets no byte for 300 seconds. The SDK turns that limit off for each of its requests.
  [How long a command can run](#how-long-a-command-can-run) gives the details.
- The SDK does not follow a redirect. It throws `APIError` with the code `http_error`.
- An object of the SDK does not show the key when you log it or convert it to JSON.
- The SDK uses the `fetch` of the runtime. Bun sends a request through a proxy that the environment names, and so does Node with `NODE_USE_ENV_PROXY=1`.
  For a local daemon, the SDK then sends nothing and throws `BoxforkError`, so that the key does not go to the proxy.
  The error gives the line to start the program with, with the host of the daemon in it, for example `NO_PROXY=127.0.0.1`.
  If `NO_PROXY` or `no_proxy` has a value, the line keeps that value and adds the host at its end.
  [Decision 30](../decisions.md#30-the-typescript-sdk-refuses-a-proxy-for-a-local-daemon-and-names-the-line-that-goes-around-it) gives the reason.
- The SDK sends a request that changes something one time. Such a request uses `POST`, `PUT`, `PATCH` or `DELETE`.
  Examples are a command, a write, a create, a kill, a snapshot, a fork and a reset.
- If the connection of such a request closes before the answer, the SDK does not send the request again.
  The SDK cannot know if the daemon did the request. It throws `DaemonUnreachable`. The message says that the connection was lost and that the daemon can have done the request.
  Look at the state of the sandbox before you send the request again.
  [Decision 31](../decisions.md#31-the-typescript-sdk-sends-a-request-that-changes-something-on-a-connection-of-its-own-under-bun) gives the reason and the cost.

## `Sandbox`

A `Sandbox` object controls one sandbox.

| Member | Type | Meaning |
|---|---|---|
| `id` | `string` | The identifier of the sandbox. |
| `commands` | `Commands` | Runs commands. See [Commands](#commands). |
| `files` | `Files` | Reads and writes files. See [Files](#files). |
| `info()` | `Promise<SandboxInfo>` | Ask the daemon for the current state. |
| `gpus` | `GPU[]` | The GPUs from the last state that the object got. It does not ask the daemon. |

Kill each sandbox that you create. The examples on this page do it in a `finally` block, so that an error also kills the sandbox.

### Kill a sandbox at the end of a block

A `Sandbox`, a `Toolkit`, a `PortForward` and a `PortStream` also close at the end of an `await using` block.
For a sandbox, the end of the block kills it.
Not each runtime reads `await using`:

| Runtime | `await using` |
|---|---|
| Node 24 and later | Yes |
| Bun | Yes |
| Node 20 and Node 22 | No. The program stops with `SyntaxError: Unexpected identifier`. |
| TypeScript 5.2 and later | Yes, with a `target` before `ESNext` and `ESNext.Disposable` in `lib`. The compiler changes it into code that Node 20 runs. |

We compiled the example below with TypeScript 5.9.3, `--target ES2022` and `--lib ES2022,ESNext.Disposable,DOM`, and Node 20.20 ran it.

<!-- example: ts node-newest bun; prints: hello -->
```ts
import { Sandbox } from "boxfork";

await using sbx = await Sandbox.create({ image: "python:3.12" });
await sbx.files.write("/work/hello.py", "print('hello')");
console.log((await sbx.run("python3 /work/hello.py")).stdout);
```

### `Sandbox.create`

```text
Sandbox.create({ image, snapshot, isolation, gpu, cpus, memoryMb, timeout, env, metadata,
                 network, suspendAfter, volumes, placement, url, apiKey } = {}): Promise<Sandbox>
```

This static method creates a sandbox and returns when the sandbox runs.

| Option | Type | Default | Meaning |
|---|---|---|---|
| `image` | `string` | The default image of the daemon | The image to start from. |
| `snapshot` | `string` or `Snapshot` | none | A snapshot, or its identifier, to start from. Do not give `image` with it. |
| `isolation` | `string` | The isolation of the daemon | `"trusted"` for a trusted sandbox: a plain container without gVisor, for your own code only. The daemon refuses it with `APIError` with the code `not_permitted` (status 403) unless it runs with `--allow-trusted`. A trusted sandbox starts from an image, or from a snapshot of a trusted sandbox. See [../security.md](../security.md#the-trusted-level-of-one-sandbox). |
| `gpu` | `number` | `0` | The number of full GPUs to attach. |
| `cpus` | `number` | The default of the daemon | CPU cores. |
| `memoryMb` | `number` | The default of the daemon | Memory in MiB. |
| `timeout` | `number` | The default timeout of the daemon | The life of the sandbox in seconds. `0` means that the sandbox never ends. |
| `env` | `Record<string, string>` | none | Environment variables for the sandbox. |
| `metadata` | `Record<string, string>` | none | Labels that the daemon stores and returns. |
| `network` | `boolean` | `true` | `false` gives a sandbox without networking. |
| `suspendAfter` | `number` | The default of the daemon | The idle time in seconds before the daemon suspends the sandbox. `0` means never. A value other than `0` must be 10 or more. |
| `volumes` | an array of `Mount` or `string` | none | The volumes to mount. A string has the form `"name:/path"` or `"name:/path:ro"`. Each volume must exist. |
| `placement` | `Record<string, string>` | none | For a control service: the labels that the cluster of the sandbox must have, for example `{ region: "eu-west-1" }`. A daemon ignores it. See [../clusters.md](../clusters.md). |

Errors:

| Error | Cause |
|---|---|
| `GPUUnavailable` | The host cannot give the GPUs. |
| `GPUCheckFailed` | A container does not see the GPUs it was given, or its GPU driver fails. The daemon makes no sandbox. |
| `NotFound` | The snapshot or a volume does not exist. |
| `APIError` | The daemon refused the request. `code` is, for example, `invalid_request`, `limit_reached` or `unsupported`. |
| `TypeError` | A string in `volumes` does not have the correct form. |
| `APIError` with the code `no_cluster` | Only from a control service: no cluster has the labels of `placement`. |

<!-- example: ts; prints: sbx_ -->
```ts
import { Sandbox } from "boxfork";

const sbx = await Sandbox.create({
  image: "python:3.12", timeout: 600, env: { STAGE: "test" }, metadata: { job: "tests" }, network: false,
});
console.log(sbx.id);
await sbx.kill();
```

A suspended sandbox has the state `"suspended"`. The next command or file operation wakes it.
The sandbox then has its files. It does not have the processes that ran before.

### `Sandbox.connect` and `Sandbox.list`

```text
Sandbox.connect(id, { url, apiKey } = {}): Promise<Sandbox>
Sandbox.list({ url, apiKey } = {}): Promise<SandboxInfo[]>
```

`connect` returns a `Sandbox` object for a sandbox that exists. It throws `NotFound` if the sandbox does not exist.
`list` lists the sandboxes of the host, the oldest first. Use `connect` to control one of them.

<!-- example: ts -->
```ts
import { Sandbox } from "boxfork";

const made = await Sandbox.create();
for (const info of await Sandbox.list()) console.log(info.id, info.image, info.state);
const sbx = await Sandbox.connect(made.id);
await sbx.kill();
```

### Methods

| Method | Returns | Meaning |
|---|---|---|
| `run(cmd, options)` | `Promise<CommandResult>` | Run a command. The same as `commands.run`. |
| `snapshot({ metadata })` | `Promise<Snapshot>` | Save the files of the sandbox. The snapshot does not contain the processes. |
| `fork(count = 1, { gpu, timeout, metadata, isolation })` | `Promise<Sandbox[]>` | Make new sandboxes with the same files. |
| `reset(snapshot, { env })` | `Promise<void>` | Put the sandbox back to the files of a snapshot. The ID stays. |
| `pause()` | `Promise<void>` | Pause the sandbox. The timeout clock stops. |
| `resume()` | `Promise<void>` | Resume a paused sandbox. |
| `setTimeout(seconds)` | `Promise<void>` | Make the sandbox end this number of seconds from now. `0` means never. |
| `kill()` | `Promise<boolean>` | Kill the sandbox. `false` if the sandbox was gone before the call. |
| `forward(port, { localPort })` | `Promise<PortForward>` | Listen on a local port and give each connection to a port in the sandbox. See [Ports](#ports). |
| `openPort(port)` | `Promise<PortStream>` | One connection to a port in the sandbox. See [Ports](#ports). |

The options of `fork`:

| Option | Type | Default | Meaning |
|---|---|---|---|
| `count` | `number` | `1` | The number of forks, from 1 to 64. It is the first argument. |
| `gpu` | `number` | The original GPU request | By default, each fork keeps the count, model and minimum memory. A number asks for any free GPUs. `0` asks for none. |
| `timeout` | `number` | The default timeout of the daemon | The life of each fork in seconds. |
| `metadata` | `Record<string, string>` | The metadata of this sandbox | Metadata for the forks. |
| `isolation` | `string` | The isolation of this sandbox | `"gvisor"` gives forks under gVisor, also of a trusted sandbox. A fork of a sandbox under gVisor cannot be `"trusted"`. |

A fork is all or nothing. If the daemon cannot create one fork, it creates none and the method throws.
A fork has the files of the sandbox. It has none of its processes.

The options of `reset`:

| Option | Type | Default | Meaning |
|---|---|---|---|
| `snapshot` | `string` or `Snapshot` | Necessary | The snapshot, or its ID. It is the first argument. It can be a snapshot of a different sandbox. |
| `env` | `Record<string, string>` | The variables that the snapshot holds | Environment variables for the new container, on top of those of the snapshot. |

After `reset`, the files outside the volumes are those of the snapshot, and all processes are stopped.
The ID, the timeout, the settings, the metadata, the volumes and the GPUs stay.
A command or a file operation that runs at that moment throws `SandboxReset`.
A download whose data started to arrive before the reset throws `BoxforkError` with the message "cut short".
A paused sandbox throws `APIError` with the code `sandbox_paused`.
[internals/reset.md](../internals/reset.md) gives the full list of what stays and what goes.

<!-- example: ts -->
```ts
import { Sandbox } from "boxfork";

const sbx = await Sandbox.create({ image: "python:3.12" });
let snapshot;
try {
  await sbx.run("mkdir -p /work && echo installed > /work/deps", { check: true });
  snapshot = await sbx.snapshot({ metadata: { step: "deps" } });
  for (let episode = 0; episode < 3; episode++) {
    await sbx.reset(snapshot); // the same id, the files of the snapshot
    await sbx.run("cat /work/deps");
  }
  for (const copy of await sbx.fork(3)) await copy.kill();
  await sbx.pause();
  await sbx.resume();
  await sbx.setTimeout(1800);
  const later = await Sandbox.create({ snapshot });
  await later.kill();
} finally {
  await sbx.kill();
  await snapshot?.delete(); // after the kill: after a reset, the sandbox uses the snapshot
}
```

## Commands

`sbx.commands` is a `Commands` object. It has one method.

### `commands.run`

```text
sbx.commands.run(cmd, { cwd, env, timeout, stdin, onStdout, onStderr, check } = {}): Promise<CommandResult>
```

This method runs one command and waits until it ends. `sbx.run(...)` is the same call.

| Argument | Type | Default | Meaning |
|---|---|---|---|
| `cmd` | `string` or `string[]` | Necessary | A string is a command line for the shell of the sandbox. An array is a program with its arguments, which the sandbox runs directly. |
| `cwd` | `string` | The default of the sandbox | The directory in which the command runs. |
| `env` | `Record<string, string>` | none | Environment variables for this command. |
| `timeout` | `number` | No time limit | The daemon kills the command after this number of seconds. |
| `stdin` | `string` or `Uint8Array` | none | The input of the command. |
| `onStdout` | `(text: string) => void` | none | A function that gets the standard output as text while the command runs. |
| `onStderr` | `(text: string) => void` | none | A function that gets the standard error output as text while the command runs. |
| `check` | `boolean` | `false` | `true` throws `CommandError` if the command fails. |

Rules:

- Each call is a new process. A `cd` in one call has no effect on the next call. Use `cwd`.
- Without `onStdout` and `onStderr`, the daemon keeps the first 4 MiB of each output.
- With `onStdout` or `onStderr`, the daemon streams the output. The functions get all of it.
- With a stream, the result also keeps only the first 4 MiB of each output. If an output is longer, `truncated` is `true`.
- The SDK decodes the output as UTF-8. It replaces bytes that are not valid.

Errors:

| Error | Cause |
|---|---|
| `CommandError` | `check` is `true`, and the command ended with an exit code other than 0, a signal or a time limit. |
| `BoxforkError` | The sandbox cannot start the command, or the stream ended before the command did. |
| `NotFound` | The sandbox does not exist. |
| `APIError` | The daemon refused the request. For a paused sandbox, `code` is `sandbox_paused`. A proxy that gives 502, 503 or 504 also gives this error, with `code` `http_error`. |
| `DaemonUnreachable` | The connection ended before the answer came. The daemon can have run the command, and the SDK did not send it again. |

<!-- example: ts -->
```ts
import { Sandbox } from "boxfork";

const sbx = await Sandbox.create({ image: "python:3.12" });
try {
  const result = await sbx.run("ls /etc | wc -l");
  console.log(result.stdout, result.exitCode);
  await sbx.run(["python3", "-c", "import sys; print(sys.version)"], { check: true });
  await sbx.run("echo installed", { onStdout: (text) => process.stdout.write(text), timeout: 300 });
  await sbx.run("wc -c", { stdin: new Uint8Array([0, 1, 2]) });
  await sbx.run("pwd", { cwd: "/tmp", env: { STAGE: "test" } });
} finally {
  await sbx.kill();
}
```

### How long a command can run

A command runs until it ends, until its `timeout`, or until its sandbox ends. The output of the command has no effect on these limits.
The SDK sets no time limit of its own, with a stream and without one, also in the tool kit and in `runSteps`.

The `fetch` of each runtime has a limit that the SDK turns off for each of its requests:

| Runtime | The limit of `fetch` | What the SDK does |
|---|---|---|
| Node | 300 seconds without the head of the answer, and 300 seconds between two parts of its body | It sends each request through the dispatcher of Node's `fetch`, with `headersTimeout` and `bodyTimeout` 0. |
| Bun | 300 seconds without a byte | It gives `fetch` the option `timeout: false`. |

Node does not document the global in which its `fetch` keeps its dispatcher. The SDK finds it on Node 20, 22, 24 and 26.
If a later Node changes it, `run` without `onStdout` and `onStderr` asks for a stream in its place, and collects the output. The result is the same.

The daemon then sends an empty line after each 15 seconds without output, so the limit of Node does not end the wait.
A daemon of 0.4.1 or earlier sends no empty line. With such a daemon, a command that prints nothing for 300 seconds then fails with `BoxforkError`.
The message names the limit of Node and says to upgrade the daemon.

Something between the SDK and the daemon can end the connection first, for example a proxy or a load balancer. When the connection ends, the daemon stops the command.

- Without `onStdout` and `onStderr`, the daemon sends nothing until the command ends. A proxy that ends a connection with no traffic, for example nginx after 60 seconds, then ends the command.
  The SDK throws `DaemonUnreachable`, or `APIError` for the 502, 503 or 504 of the proxy. The message says that something between the two can be the cause.
- With `onStdout` or `onStderr`, the SDK asks for an empty line after each 15 seconds without output (`X-Boxfork-Beat`), and skips it.
  A proxy then must permit an idle time of 30 seconds or more. A daemon of 0.4.1 or earlier does not send the empty line.
- An SDK of 0.4.1 or earlier does not ask for the empty line. Behind a proxy with a limit of idle time, upgrade it.

To run a long silent command through a proxy, give `onStdout`. Or let the proxy keep a connection with no traffic for longer than the command.
The page [http-api.md](http-api.md#how-long-a-command-can-run) gives the limits of the daemon, and [decision 44](../decisions.md#44-no-client-stops-the-wait-for-a-command-and-the-stream-of-a-silent-command-gets-an-empty-line-each-15-seconds) gives the reasons.

### `CommandResult`

| Field | Type | Meaning |
|---|---|---|
| `stdout` | `string` | The standard output. |
| `stderr` | `string` | The standard error output. |
| `exitCode` | `number` | The exit code. For a command that a signal ended, 128 plus the number of the signal. |
| `signal` | `string` | The signal that ended the command, for example `"SIGKILL"`. `""` for none. |
| `timedOut` | `boolean` | `true` if the time limit ended the command. |
| `truncated` | `boolean` | `true` if an output was longer than the limit. |
| `ok` | `boolean` | `true` if `exitCode` is 0, with no signal and no time limit. |

## Files

`sbx.files` is a `Files` object. All paths in the sandbox are absolute paths.

| Method | Returns | Meaning |
|---|---|---|
| `read(path)` | `Promise<string>` | Read a text file as UTF-8. |
| `readBytes(path)` | `Promise<Uint8Array>` | Read a file as bytes. |
| `write(path, data, { executable, mode })` | `Promise<number>` | Create or replace a file. Returns its size in bytes. |
| `upload(localPath, path)` | `Promise<number>` | Copy a file of your machine into the sandbox. Returns its size. |
| `download(path, localPath)` | `Promise<number>` | Copy a file out of the sandbox. Returns its size. |
| `list(path)` | `Promise<Entry[]>` | List the entries of one directory. |
| `stat(path)` | `Promise<Entry>` | Describe one path. |
| `exists(path)` | `Promise<boolean>` | Tell if the path exists. |
| `remove(path)` | `Promise<void>` | Remove a file, or a directory and all its contents. |
| `makeDir(path)` | `Promise<void>` | Make a directory and the directories above it. |
| `rename(oldPath, newPath)` | `Promise<void>` | Move a file or a directory. |

Notes:

- `write` accepts a `string` or a `Uint8Array`. It creates the directories of the path if they do not exist.
- `mode` is a number of permission bits, for example `0o644`. `executable: true` gives `0o755` when `mode` is not given.
- Without `mode` and `executable`, a new file gets `0644` and a file that exists keeps its mode.
- `upload` gives the file in the sandbox the permission bits of the local file.
- `download` gives the local file the permission bits of the file in the sandbox, less your umask.
- `download` writes a temporary file in the same directory and then renames it. If it fails, it leaves nothing at `localPath`.
- `readBytes` and `download` throw `BoxforkError` if the download stops before the end.
- `read` throws `TypeError` if the file is not valid UTF-8.
- `exists` returns `false` only for the error code `not_found`. If the sandbox does not exist, it throws `NotFound`.
- A path that does not exist throws `NotFound` with the code `not_found`.
- Other file errors throw `APIError`. `code` is `permission_denied`, `is_directory`, `not_directory`, `invalid_argument` or `io_error`.

<!-- example: ts; prints: ok -->
```ts
import { Sandbox } from "boxfork";

const sbx = await Sandbox.create();
try {
  await sbx.files.write("/work/run.sh", "#!/bin/sh\necho ok\n", { executable: true });
  console.log(await sbx.files.read("/work/run.sh"));
  await sbx.files.makeDir("/work/out");
  await sbx.files.rename("/work/run.sh", "/work/out/run.sh");
  for (const entry of await sbx.files.list("/work")) console.log(entry.name, entry.type, entry.size, entry.mode);
  await sbx.files.download("/work/out/run.sh", "./run.sh");
  await sbx.files.upload("./run.sh", "/work/run-again.sh");
  if (await sbx.files.exists("/work/out/run.sh")) await sbx.files.remove("/work/out");
} finally {
  await sbx.kill();
}
```

### `Entry`

| Field | Type | Meaning |
|---|---|---|
| `name` | `string` | The last part of the path. |
| `path` | `string` | The absolute path. |
| `type` | `string` | `"file"`, `"dir"`, `"symlink"` or `"other"`. |
| `size` | `number` | The size in bytes. |
| `mode` | `string` | The permission bits as octal text, for example `"0644"`. |
| `modifiedAt` | `Date` | The time of the last change. |

## Ports

A program in a sandbox can serve a TCP port, and these two calls reach it.
The port is a port of the sandbox's own loopback, from 1 to 65535.
A sandbox without a network has its loopback, so both calls work there.
The daemon opens no network connection into a sandbox. The bytes pass through the helper.
[http-api.md](http-api.md#post-v1sandboxesidportsport) gives the route, and [../security.md](../security.md#a-port-bridge) gives what the bridge allows.

| Method | Returns | Meaning |
|---|---|---|
| `forward(port, { localPort = 0 })` | `Promise<PortForward>` | Listen on a local port and give each connection to `port` in the sandbox. |
| `openPort(port)` | `Promise<PortStream>` | One connection to `port` in the sandbox, with no local listener. |

A bridge is a socket of the runtime and not a request of `fetch`.
Under Node the SDK uses `node:net` and `node:tls`. Under Bun it uses the sockets of `Bun.connect` and `Bun.listen`.
The reason is the `node:net` of Bun 1.3. It reads a reset as an ordinary end, and it sends no reset.
It also loses the answer that follows the end of an input.

A send can take the reset of a cut, because the system gives a reset to the first call after it. The read after it then gets an end of the stream.
Each runtime tells the SDK of such a send in a different way.
We measured it on Linux on arm64, with Node 22 and Bun 1.3.11: 10 rounds for each row, directly to a daemon and through a control service.

| Runtime and daemon | What the runtime gives | What `recv` gives | Rounds with an ordinary end before the SDK read it |
|---|---|---|---|
| Node, `http://` or `https://` | The write fails, and the socket closes with that error. | `BridgeCut` | 0 of 10, and 0 of 10 |
| Bun, `http://` | The write takes no byte, a drain of Bun comes again and again, and the read ends in the ordinary way. | `BridgeCut` | 8 of 10, and 7 of 10 |
| Bun, `https://` | Bun closes the socket with no error and no end. | `BridgeCut` | 2 of 10, and 7 of 10 |

So under Bun the SDK reads three things as a cut:

- Over `http://`, a write that takes no byte after a drain of Bun.
- An end that comes while a write waits, if the write does not go on in 2 seconds.
- A close with no error, while a write waits and no end came.

Since then each round of each row gave `BridgeCut` ([ports.ts](../../sdk/typescript/src/ports.ts), `BunWire`).

### `Sandbox.forward`

`forward` gives you a local address.
Anything that speaks to that address speaks to the port in the sandbox.
A client of HTTP, a client of a WebSocket or a program of your own all work.

<!-- example: ts; prints: 200 -->
```ts
import { Sandbox } from "boxfork";

const sbx = await Sandbox.create({ image: "python:3.12" });
try {
  // The server needs a moment to listen, and the first connection to a port that
  // nothing listens on is an error. So the command waits for it.
  await sbx.run("nohup python3 -u -m http.server 8000 >/tmp/log 2>&1 & until grep -q 'Serving HTTP' /tmp/log; do sleep 0.1; done");
  const ports = await sbx.forward(8000);
  try {
    console.log(ports.url); // http://127.0.0.1:52341
    console.log((await fetch(ports.url)).status);
  } finally {
    await ports.close();
  }
} finally {
  await sbx.kill();
}
```

| Argument | Type | Default | Meaning |
|---|---|---|---|
| `port` | `number` | Necessary | The port inside the sandbox, from 1 to 65535. |
| `localPort` | `number` | `0` | The local port. `0` asks for a free one. |

| Member | Type | Meaning |
|---|---|---|
| `address` | `{ host: string; port: number }` | The local address, as `net.connect` takes it. |
| `url` | `string` | The same address as `http://127.0.0.1:<port>`. |
| `host`, `localPort` | `string`, `number` | The local address and the local port. |
| `port` | `number` | The port inside the sandbox. |
| `sandboxId` | `string` | The sandbox. |
| `lastError` | `Error` or `undefined` | Why the last local connection failed. `undefined` when the last one did not fail. |
| `close()` | `Promise<void>` | Stop listening and end the connections that are open. |

The rules of a forward:

- It listens on `127.0.0.1` only. Nobody else on the network reaches the local port.
- Each local connection it takes opens one connection to the port of the sandbox.
- `close()`, and the end of an `await using` block, stops the listener and ends each connection that is open.
  A local client that keeps a connection open, such as a client of a WebSocket, does not hold `close()`.
- The end of a local connection is the end of the input of the program in the sandbox. That program can still answer.
  Under Bun over an HTTPS daemon, the forward does not pass that end on. See [The end of an input over HTTPS](#the-end-of-an-input-over-https).
- A bridge that did not end on its own reaches the local client as a **reset**, and not as the end of its stream.
  Thus a client that reads an answer to the end of a stream does not read a part of it as the whole of it.
  `lastError` then holds `BridgeCut`.
- A local program learns of a cut from the reset on its own connection. Its own write can take that reset before its read, as with any peer of TCP.
  The read then gets an end of the stream. So a program that sends while it reads must look at the result of its writes too.
- `close()` ends each local connection and sends no reset of its own. A local client reads the end of its stream.
- A local port that is taken makes `forward` throw the error of the runtime, with the code `EADDRINUSE`.

A listener cannot throw into your code, so a connection that gets no bridge is closed and `lastError` says why.
A port that nothing listens on in the sandbox is the usual reason: start the program first, and open the connection again.
A connection that gets its bridge clears `lastError`, so a failure that is over does not read as one that is now.

### `Sandbox.openPort`

`openPort` gives one connection, for code that speaks the protocol of the port itself and wants no local listener.

<!-- example: ts; prints: HTTP/1.0 200 -->
```ts
import { BridgeCut, Sandbox } from "boxfork";

const sbx = await Sandbox.create({ image: "python:3.12" });
try {
  await sbx.run("nohup python3 -u -m http.server 8000 >/tmp/log 2>&1 & until grep -q 'Serving HTTP' /tmp/log; do sleep 0.1; done");
  const stream = await sbx.openPort(8000);
  try {
    await stream.sendAll("GET / HTTP/1.0\r\n\r\n");
    stream.endInput();
    const pieces = [];
    try {
      for (let piece = await stream.recv(); piece.length; piece = await stream.recv()) pieces.push(piece);
    } catch (e) {
      if (!(e instanceof BridgeCut)) throw e;
      console.log("the answer is not whole:", e.message);
    }
    console.log(new TextDecoder().decode(Buffer.concat(pieces)));
  } finally {
    await stream.close();
  }
} finally {
  await sbx.kill();
}
```

| Member | Returns | Meaning |
|---|---|---|
| `recv(size = 65536)` | `Promise<Uint8Array>` | Up to `size` bytes of what the port sent. An empty array at its end. |
| `sendAll(data)` | `Promise<void>` | Send every byte of `data`, a `Uint8Array` or a `string`, to the port. |
| `endInput()` | `void` | Say that nothing more follows. The program can still answer. |
| `close()` | `Promise<void>` | End the connection. It comes back when the program in the sandbox has every byte that `sendAll` took, or it throws. See [What `close()` of a bridge does](#what-close-of-a-bridge-does). |
| `raw` | `unknown` | The socket of the runtime under the stream: a `net.Socket` or a `tls.TLSSocket` of Node, or a socket of Bun. |

`recv` gives an empty array at the end of the stream of the program in the sandbox.
That is the one end which means that the answer is whole.
A bridge that did not end on its own throws `BridgeCut` instead. These are the causes:

- The sandbox was killed or reset, or it reached its timeout.
- The daemon, or a control service on the way, stopped or was killed.
- The program in the sandbox reset its connection.

On Kubernetes, one more cause is a client that took no bytes for 45 seconds while the port had more to send.
The API service then cuts the bridge. A reset carries no reason, so the text of `BridgeCut` names each of these causes.
The bytes and the end of the stream come from the program in the sandbox. They are as trusted as the code in the sandbox.

`sendAll` after `endInput()` throws `BoxforkError`: the write side is gone, and the bytes reach nothing.

A port that nothing listens on throws `APIError` with the code `port_closed`.
The daemon answers that before it hands any connection over, so you never get a connection that answers nothing.
A port number that is not a whole number from 1 to 65535 throws `BoxforkError` before any request.
A sandbox of a build before this route throws `APIError` with the code `helper_too_old`.

### What `close()` of a bridge does

`close()` comes back when every byte that `sendAll` took is with the program in the sandbox, or it throws an error.

1. It ends the input after the last byte, as `endInput()` does.
2. It reads what the port sends and drops it.
3. It waits a maximum of 2 seconds for the program in the sandbox to close its side. Then it closes the connection.

| What occurs | What `close()` does |
|---|---|
| The program closes its side. | It comes back. |
| The bridge is cut before that: a kill, a reset, the timeout of the sandbox, a daemon or a control service that stopped, or a program that reset its connection. | It throws `BridgeCut`, because bytes on their way can be lost. If `recv` threw that `BridgeCut` before, `close()` does not throw it again. |
| The program does not close its side in 2 seconds. | It throws `CloseNotConfirmed`, because it is not known that the bytes arrived. |
| `sendAll` sent no byte. | It closes the connection at once. No byte can be lost. |

What `close()` gives for each runtime and each daemon, after a `sendAll`:

| Runtime and daemon | The program closes its side at the end of its input | The program holds its side open | The bridge is cut |
|---|---|---|---|
| Node, `http://` or `https://` | It comes back. | `CloseNotConfirmed` | `BridgeCut` |
| Bun, `http://` | It comes back. | `CloseNotConfirmed` | `BridgeCut` |
| Bun, `https://` | `CloseNotConfirmed`, also when every byte arrived | `CloseNotConfirmed` | `BridgeCut` |

So only Bun over HTTPS throws on an ordinary close. A program that sends while `close()` waits changes nothing in this table: `close()` reads and drops those bytes.

The reason is Linux.
On Linux, a close of a socket with unread bytes of the port is a reset.
A reset drops the bytes that the system did not send yet.
After `sendAll` comes back, the system of the client can hold 4 MiB or more.

The daemon reads the reset as a client that went away.
The program in the sandbox then reads an ordinary end of an input that is not whole.
A kill of the sandbox right after a `close()` that did not wait also cuts those bytes.
Issue [#176](https://github.com/mvplab-ai/boxfork/issues/176) gives the measurements.

To know that the program has every byte, with no limit of time, call `endInput()` and read the answer to its end with `recv`.
Under Bun over an HTTPS daemon, `close()` cannot know. See the next section.

### The end of an input over HTTPS

Node ends the write side of a bridge under TLS, and the rest of the answer arrives.
Bun cannot do this: a shutdown of the write side of a TLS socket of Bun loses the answer that follows it.
So under Bun over an HTTPS daemon:

- `PortStream.endInput()` throws `BoxforkError`, and the bridge stays as it was. The message says what to use instead.
- `PortStream.close()` throws `CloseNotConfirmed` after a `sendAll`, unless the program in the sandbox closed its side before `close()` began.
  Its end of the input is a close of Bun, which drops the bytes on their way when the program sends while it reads.
  And nothing tells that close from the program's own.
  It closes the connection all the same. Read the answer to its end before `close()`, so that the program closes its side first.
- `PortForward` does not pass the end of the input of a local client on.
  It stops reading that local client and keeps the bridge open.
  The bytes that arrived are all out, and the answer of the port still reaches the local client.
  A program that answers only at the end of its input does not answer such a client.

Use Node for a program of that kind over HTTPS, or an `http://` daemon.
A protocol with a length or a terminator of its own, as HTTP and a WebSocket have, needs no end of an input at all.
This is the limit of the async client of the Python SDK under `asyncio`.

### Limits of the two calls

- A bridge carries TCP. A port of UDP is not reached.
- A bridge does not go through an HTTP proxy. A proxy that the environment names for a daemon on another machine makes both calls throw `BoxforkError` that says so.
  A daemon on this machine gets a direct connection.
- A client that goes away without a word keeps the connection open. For a port that sends nothing, the timeout of the sandbox ends the connection.
- A local connection of a forward that breaks reaches the program in the sandbox as the end of its input, and not as an error.
- A connection takes a lease on the sandbox: it wakes a suspended sandbox, and it keeps the sandbox from a suspension while it is open.
- Both calls work through a control service, with its address and its key. It refuses them for a cluster of 0.4.1 or earlier with `APIError` and the code `unsupported`.
  The port tests and the runtime tests of this SDK passed through a control service over HTTP and over HTTPS, with [scripts/proof/behind-control](../../scripts/proof/behind-control).
- A cluster on Kubernetes before 1.30 refuses both calls with `APIError` and the code `unsupported`.
  On Kubernetes 1.30 and later the route is the same as on a daemon. The TypeScript SDK did not run against a Kubernetes cluster.
- A daemon, an API service or a control service that is killed, with `SIGKILL` for example, resets each bridge.
  Each of them sets a linger of 0 on the connection of a bridge from the start. The close that the system does for a killed process is then a reset.
- A crash of the machine of the daemon sends nothing at all, and this SDK puts no TCP keep-alive on a bridge.

## `SandboxInfo`

`Sandbox.list()` and `info()` return this type.

| Field | Type | Meaning |
|---|---|---|
| `id` | `string` | The identifier of the sandbox. |
| `image` | `string` | The image. |
| `state` | `string` | `"running"`, `"paused"` or `"suspended"`. |
| `isolation` | `string` | `"gvisor"`, `"container"` or `"process"`, as the daemon gives it. `"trusted"` for a trusted sandbox, which runs without gVisor. |
| `cpus` | `number` | The CPU limit, in cores. `0` means no limit, which is the value with the isolation `"process"`. |
| `memoryMb` | `number` | The memory limit, in MiB. `0` means no limit, which is the value with the isolation `"process"`. |
| `gpus` | `GPU[]` | The GPUs of the sandbox. |
| `network` | `boolean` | `true` if the sandbox has networking. |
| `metadata` | `Record<string, string>` | The metadata. |
| `createdAt` | `Date` | The time of creation. |
| `expiresAt` | `Date` or `undefined` | The time when the daemon kills the sandbox. `undefined` for a sandbox without a timeout and for a paused sandbox. |
| `snapshot` | `string` | The snapshot from which the sandbox came. `""` for none. |
| `gpuVerified` | `boolean` | `true` if the sandbox reported exactly its own GPUs. |
| `suspendAfter` | `number` | The idle time in seconds before a suspension. `0` means never. |
| `unsavedPaths` | `string[]` | The directories that the image keeps in its own volumes. A snapshot does not contain them. |
| `volumes` | `Mount[]` | The mounted volumes: those of the request and the default volumes of the daemon. |
| `workdir` | `string` | The directory where a command starts when it names none: the working directory of the image. With the isolation `"process"`, it is the folder of the sandbox. `""` from a daemon of an earlier build. |
| `stuck` | `string` | Why this daemon cannot bring the sandbox back: it refuses a wake and a reset. The text tells what to do. `""` when the daemon can bring it back, and from a daemon of an earlier build. See the field `stuck` in [the HTTP API](http-api.md#the-sandbox-object). |

## `Snapshot`

| Field | Type | Meaning |
|---|---|---|
| `id` | `string` | The identifier of the snapshot. |
| `sandboxId` | `string` | The sandbox that the snapshot came from. |
| `image` | `string` | The image of that sandbox. |
| `metadata` | `Record<string, string>` | The metadata. |
| `createdAt` | `Date` | The time of creation. |
| `excludedPaths` | `string[]` | The directories of the sandbox that the snapshot does not contain. |
| `isolation` | `string` | The isolation of the sandbox that the snapshot came from. Only a snapshot with `"trusted"` can start a trusted sandbox. `""` from a daemon of an earlier build. |

| Method | Returns | Meaning |
|---|---|---|
| `Snapshot.list({ url, apiKey })` | `Promise<Snapshot[]>` | A static method. List the snapshots, the oldest first. |
| `delete()` | `Promise<void>` | Delete the snapshot. |

`sbx.snapshot()` creates a snapshot. `Sandbox.create({ snapshot })` creates a sandbox from it.
`delete()` throws `APIError` with the code `in_use` while a sandbox or a pool uses the snapshot.

<!-- example: ts -->
```ts
import { Sandbox, Snapshot } from "boxfork";

const sbx = await Sandbox.create();
try {
  const saved = await sbx.snapshot({ metadata: { why: "before the risky step" } });
  for (const snap of await Snapshot.list()) console.log(snap.id, snap.sandboxId, snap.createdAt, snap.metadata);
  const copy = await Sandbox.create({ snapshot: saved.id });
  await copy.kill();
  await saved.delete();
} finally {
  await sbx.kill();
}
```

## `Volume` and `Mount`

A volume is storage that stays when a sandbox goes. Sandboxes that mount the same volume share it.

| Field of `Volume` | Type | Meaning |
|---|---|---|
| `name` | `string` | The name of the volume. |
| `createdAt` | `Date` | The time of creation. |
| `sandboxes` | `string[]` | The identifiers of the sandboxes that mount the volume. |
| `defaultPath` | `string` | The path at which each new sandbox mounts the volume. `""` if the volume is not a default volume of the daemon. |

| Method | Returns | Meaning |
|---|---|---|
| `Volume.create(name, { placement, url, apiKey })` | `Promise<Volume>` | A static method. Create an empty volume. `placement` is as for `Sandbox.create`. |
| `Volume.list({ url, apiKey })` | `Promise<Volume[]>` | A static method. List the volumes in the sequence of their names. |
| `at(path, { readOnly = false })` | `Mount` | This volume at a path, for the `volumes` option of `Sandbox.create`. |
| `delete()` | `Promise<void>` | Delete the volume and all its contents. |

- A name has 1 to 63 characters: lower-case letters, digits, `.`, `_` and `-`. The first character is a letter or a digit.
- `Volume.create` throws `APIError` with the code `already_exists` if the name is in use.
- `delete()` throws `APIError` with the code `in_use` while a sandbox mounts the volume. A suspended sandbox also counts.

A `Mount` has the fields `name`, `path` and `readOnly`. `readOnly` is `false` when you leave it out.
`parseMount(text)` reads a string of the form `"name:/path"`, `"name:/path:ro"` or `"name:/path:rw"` and returns a `Mount`.
It throws `TypeError` for a string of a different form.

<!-- example: ts; prints: kept -->
```ts
import { Sandbox, Volume } from "boxfork";

const data = await Volume.create("data");
try {
  const writer = await Sandbox.create({ volumes: [data.at("/data")] });
  try {
    await writer.run("echo kept > /data/note");
  } finally {
    await writer.kill();
  }
  const reader = await Sandbox.create({ volumes: ["data:/data:ro"] });
  try {
    console.log((await reader.run("cat /data/note")).stdout);
  } finally {
    await reader.kill();
  }
} finally {
  await data.delete();
}
```

## `Pool`

A pool keeps sandboxes started for one image or one snapshot.
A `Sandbox.create` call for the same image or snapshot, `cpus`, `memoryMb` and `network` gets a waiting sandbox.
A call with `gpu`, `env` or `volumes` does not get a waiting sandbox. The daemon creates that sandbox in the usual way.

| Field | Type | Meaning |
|---|---|---|
| `id` | `string` | The identifier of the pool. |
| `image` | `string` | The image of the sandboxes. `""` for a pool of a snapshot. |
| `snapshot` | `string` | The snapshot of the sandboxes. `""` for a pool of an image. |
| `size` | `number` | The number of sandboxes that the pool keeps. |
| `cpus` | `number` | The CPU limit of each sandbox. |
| `memoryMb` | `number` | The memory limit of each sandbox, in MiB. |
| `network` | `boolean` | `true` if the sandboxes have networking. |
| `createdAt` | `Date` or `undefined` | The time of creation. |
| `ready` | `number` | The number of waiting sandboxes at the time of the read. |
| `lastError` | `string` | The reason why the daemon did not start the last sandbox of the pool. `""` for none. |
| `isolation` | `string` | The isolation of the sandboxes: the isolation of the daemon, or `"trusted"`. `""` from a daemon of an earlier build. |

### `Pool.create`

```text
Pool.create({ image, size, snapshot, isolation, cpus, memoryMb, network, placement, url, apiKey }): Promise<Pool>
```

This static method creates a pool. It returns immediately, and the daemon starts the sandboxes after that.
If a pool for the same image or snapshot, `isolation`, `cpus`, `memoryMb` and `network` exists, the call changes its size.

| Option | Type | Default | Meaning |
|---|---|---|---|
| `image` | `string` | The default image of the daemon | The image of the sandboxes. |
| `size` | `number` | Necessary | The number of sandboxes to keep. The minimum is 1. |
| `snapshot` | `string` or `Snapshot` | none | A snapshot to start from. Do not give `image` with it. |
| `isolation` | `string` | The isolation of the daemon | `"trusted"` for a pool of trusted sandboxes, on a daemon with `--allow-trusted`. Only `Sandbox.create` with `isolation: "trusted"` gets a sandbox from it. |
| `cpus` | `number` | The default of the daemon | CPU cores of each sandbox. |
| `memoryMb` | `number` | The default of the daemon | Memory of each sandbox in MiB. |
| `network` | `boolean` | `true` | `false` gives sandboxes without networking. |
| `placement` | `Record<string, string>` | none | As for `Sandbox.create`. Through a control service, a pool with the same shape in a different cluster is a different pool. |

The call throws `APIError` with the code `limit_reached` if the pools go above the limit of the host.

### Other methods

| Method | Returns | Meaning |
|---|---|---|
| `Pool.list({ url, apiKey })` | `Promise<Pool[]>` | A static method. List the pools, the oldest first. |
| `refresh()` | `Promise<Pool>` | Return the pool with its current state. Throws `NotFound` if the pool is gone. |
| `wait(timeout = 120)` | `Promise<Pool>` | Wait until all sandboxes of the pool are ready. Return the pool with its state at that time. |
| `resize(size)` | `Promise<Pool>` | Change the number of sandboxes that the pool keeps. Throws `NotFound` if the pool is gone. |
| `delete()` | `Promise<void>` | Delete the pool and its waiting sandboxes. Sandboxes that the daemon handed out stay. |

`wait` asks the daemon again each 0.05 seconds.
It throws `BoxforkError` when the daemon cannot start a sandbox of the pool. The message has the reason.
It throws a `DOMException` with the name `TimeoutError` after `timeout` seconds.
`AbortSignal.timeout` throws the same kind of error, and the Python SDK throws its built-in `TimeoutError` there.

The fields of a `Pool` object do not change. `refresh`, `wait` and `resize` return a new object.

<!-- example: ts -->
```ts
import { Pool, Sandbox } from "boxfork";

let pool = await (await Pool.create({ image: "python:3.12", size: 4 })).wait();
console.log(pool.ready, pool.size);
const sbx = await Sandbox.create({ image: "python:3.12" }); // a waiting sandbox
await sbx.kill();
pool = await pool.resize(2);
await pool.delete();
```

## `gpus`, `hostInfo` and `GPU`

```text
gpus({ url, apiKey } = {}): Promise<GPU[]>
hostInfo({ url, apiKey } = {}): Promise<HostInfo>
```

`gpus()` lists the GPUs of the host. On a host without a GPU, the list is empty.
`hostInfo()` returns the answer of `GET /v1/info`, with the names of the fields of the HTTP API.
[http-api.md](http-api.md#get-v1info) describes the fields: `version`, `isolation`, `network_isolated`, `metadata_blocked`, `snapshots`, `engine`, `engine_version`, `gpus`, `sandboxes`, `name_servers`, `name_servers_from`, `kernel` and `allow_trusted`.

`allow_trusted` is `true` if the daemon permits trusted sandboxes. It is `false` from a daemon of an earlier build, which does not give the field.
`kernel` is there only with the isolation `process`. Its type is `KernelInfo`.

| Field of `GPU` | Type | Meaning |
|---|---|---|
| `index` | `number` | The index of the device. |
| `uuid` | `string` | The identifier that the driver gives the device. |
| `name` | `string` | The model name. |
| `memoryMb` | `number` | The memory of the device in MiB. |
| `sandboxId` | `string` | The sandbox that holds the device. `""` if the device is free. |
| `busy` | `boolean` | `true` if a program that is not boxfork uses the device. |
| `missing` | `boolean` | `true` if the driver does not list the device at this time. |
| `suspect` | `boolean` | `true` if the last sandbox that got the device failed the GPU check. |

In `SandboxInfo.gpus`, only the first five fields have values from the daemon.

<!-- example: ts -->
```ts
import { gpus, hostInfo } from "boxfork";

const info = await hostInfo();
console.log(info.version, info.isolation, info.gpus, info.kernel?.release);
for (const gpu of await gpus()) console.log(gpu.index, gpu.name, gpu.sandboxId || "free");
```

## The helper for a long task

`runSteps` runs a long task in steps and continues in a new sandbox when the sandbox ended.
It is `run_steps` of the Python SDK, with the same rules.
[Long tasks](../guide.md#long-tasks-and-a-sandbox-that-ends-in-the-middle-of-one) in the guide gives the pattern and the reason for it.

```text
runSteps(steps, { maxRestarts = 3, signal, ...the options of Sandbox.create }): Promise<StepsResult>
```

| Argument | Type | Default | Meaning |
|---|---|---|---|
| `steps` | `(string \| string[])[]` | Necessary | The command of each step, in the sequence of the steps. Each command is as `commands.run` takes it. A step takes no option of `commands.run`. |
| `maxRestarts` | `number` | `3` | How many new sandboxes the helper can start after an end of a sandbox. |
| `signal` | `AbortSignal` | none | Stops the task. See below. |
| The other options | | | The options of `Sandbox.create`, for each sandbox of the task. `timeout` is the lifetime of each sandbox, and not a limit for the task or for one step. |

What the helper does:

1. It creates one sandbox with the options.
2. It runs the steps in order. After each step but the last one, it saves the files of the sandbox as a snapshot.
   A step is done when its files are saved.
3. When a step loses its sandbox, it kills that sandbox and creates a new one from the last snapshot. Then it runs the same step again. Before the first snapshot it uses the image again.
4. An end during the save is an end too. The files of that step are gone, so the helper runs that step again in the new sandbox.
5. At the end it kills the sandbox and deletes each snapshot that it made. It does this also when the task fails, and after a stop of `signal`.
6. When it cannot remove something that it made, it tells the caller with `LeftBehind`.

It returns a `StepsResult`:

| Field | Type | Meaning |
|---|---|---|
| `results` | `CommandResult[]` | The result of each step. For a step that ran two times, it is the result of the run that completed. |
| `restarts` | `number` | How many new sandboxes the helper started. |

Rules:

- **A step can run two times.** A new sandbox has the files of the step before it. Write each step so that a second run from that state gives the same result.
- **A snapshot holds files, not processes.** A step must write to a file what the next step needs.
- **A snapshot does not hold a volume.** A new sandbox mounts the volume as the sandbox that ended left it.
- **A snapshot does not hold each directory of the sandbox.** `Snapshot.excludedPaths` gives the directories that are not in it.
- The helper deletes each snapshot that it made. Put a result that must stay on a volume, or read it from `results`.
- A task holds the last snapshot. After a new start it also holds the snapshot that its sandbox came from.
- A snapshot that the caller gives with `snapshot` is not a snapshot of the helper. The helper does not delete it.
- Each new sandbox gets the options of the caller, with the last snapshot in place of the image. The helper reads the options one time, at the start.
- The helper starts a new sandbox only after an end of a sandbox. It does not run a step again for another reason.

How the helper tells an end of the sandbox from an error of the command:

| Answer of the daemon | What the helper does |
|---|---|
| 404 `sandbox_not_found` | The sandbox is gone. The helper starts a new sandbox. |
| No answer, thus `DaemonUnreachable` | The helper throws. No answer says nothing about the sandbox. |
| 502 `gpu_check_failed` | The helper throws. A failed wake leaves the sandbox suspended with its files. |
| Each other error | The helper asks the sandbox to run `true`. A 404, or the code `internal`, for that command says that the sandbox is gone. |

Each other answer to `true` is about something else: the key, a sandbox that somebody paused, or the request.
A control service answers 502 or 503 `cluster_unavailable` for a cluster that it cannot reach. That says as little about the sandbox as no answer at all.
The helper then throws the error of the step. It does not kill the sandbox and it starts no new one.

Errors:

| Error | Cause |
|---|---|
| `StepFailed` | A step failed for a reason of its own: an exit code that is not 0, or a signal. The helper does not run the step again. `completed` holds the result of each step before it. |
| `TooManyRestarts` | The sandbox ended again after `maxRestarts` new sandboxes. The error names the step and the last end. `completed` holds the result of each step that completed. |
| `LeftBehind` | The task completed, and the cleanup could not remove everything that it made or could not read the list of the snapshots. `result` holds what the task did. |
| `TypeError` | `steps` is one string, `steps` is empty, or `maxRestarts` is less than 0. |
| Each other error | It reaches the caller as it is. The helper does not start a new sandbox for it. |

<!-- example: ts; prints: prepared -->
```ts
import { runSteps, StepFailed, TooManyRestarts } from "boxfork";

try {
  const out = await runSteps(["mkdir -p /work && echo prepared > /work/state", "cat /work/state"], { image: "python:3.12", timeout: 3600 });
  console.log(out.results.at(-1).stdout, "new starts:", out.restarts);
} catch (e) {
  if (e instanceof StepFailed) console.log("step", e.step, "failed with", e.result.exitCode, e.result.stderr);
  else if (e instanceof TooManyRestarts) console.log("step", e.step, "lost", e.restarts + 1, "sandboxes; the last end:", e.reason.message);
  else throw e;
}
```

### A stop

A TypeScript program has no Ctrl-C that the helper can catch, and no cancel of a `Promise`. So the helper takes an `AbortSignal`.
When the signal stops the task, the helper kills the sandbox and deletes the snapshots of the task.
Then the `reason` of the signal reaches the caller, by default a `DOMException` with the name `AbortError`.

- A step that runs stops at once. The cleanup kills its sandbox, and that ends the command.
- A create of a sandbox or a save of the files ends first. Then the helper has their identifiers, and the cleanup removes them.
  So a stop during a save can take as long as the save.

<!-- example: ts; prints: 2 -->
```ts
import { runSteps } from "boxfork";

const stop = AbortSignal.timeout(60_000); // or the signal of an AbortController
const out = await runSteps(["echo one", "echo two"], { timeout: 3600, signal: stop });
console.log(out.results.length);
```

### What a cleanup that fails gives

Each snapshot of one task carries the metadata `boxfork.run_steps`, with the identifier of that task as the value.
The cleanup deletes each snapshot that carries the mark of its task, also one whose identifier it never read.
A snapshot of another task has another value, and the snapshot of the caller has no such key, so neither of those goes.

| When | What the caller gets |
|---|---|
| The task completed | `LeftBehind`. Its `result` holds what the task did, and `sandboxes`, `snapshots` and `mark` say what stays. |
| The task failed, or the signal stopped it | The error of the task, with the `LeftBehind` as its `cause`. |

The helper sets `cause` of the error of the task to the `LeftBehind`.
If that error had a `cause` already, the `LeftBehind` gets it as its own `cause`, so the chain keeps it.
Walk the chain:

<!-- example: ts; prints: undefined -->
```ts
import { LeftBehind } from "boxfork";

function leftBehind(error) {
  for (let e = error; e instanceof Error; e = e.cause) if (e instanceof LeftBehind) return e;
  return undefined;
}
console.log(leftBehind(new Error("the task failed")));
```

A `LeftBehind` names a sandbox that stays until its timeout and a snapshot that stays.
Remove them with `(await Sandbox.connect(id)).kill()`, and delete each snapshot of `Snapshot.list()` whose `metadata` holds the `mark`.

## Errors

```text
BoxforkError
├── DaemonUnreachable
├── APIError
│   ├── NotFound
│   ├── Unauthorized
│   ├── GPUUnavailable
│   ├── GPUCheckFailed
│   └── SandboxReset
├── BridgeCut
├── CloseNotConfirmed
├── CommandError
│   └── StepFailed
├── TooManyRestarts
└── LeftBehind
```

| Error | Cause | Fields |
|---|---|---|
| `BoxforkError` | The base class of all errors of the SDK. The SDK also throws it directly, for example for a missing API key. | none |
| `DaemonUnreachable` | The daemon gave no answer. The daemon does not run, the address is wrong, or the connection closed before the answer. For a request that changes something, the message then says that the daemon can have done the request. | none |
| `APIError` | The daemon answered with an error. | `status` (`number`), `code` (`string`), `message` (`string`) |
| `NotFound` | The status is 404. A sandbox, a snapshot, a volume, a pool or a file does not exist. | The same as `APIError`. |
| `Unauthorized` | The status is 401. The API key is missing or wrong. | The same as `APIError`. |
| `GPUUnavailable` | The code is `gpu_unavailable`. | The same as `APIError`. |
| `GPUCheckFailed` | The code is `gpu_check_failed`. A container does not see its GPUs, or its GPU driver fails. A create or a fork makes no sandbox, a reset keeps the sandbox as it was, and a failed wake leaves it suspended. | The same as `APIError`. |
| `SandboxReset` | The code is `sandbox_reset`. A reset of the sandbox stopped the command or the file operation. | The same as `APIError`. |
| `BridgeCut` | A connection to a port of a sandbox ended before the program in the sandbox closed its side. What was read is not a whole answer. | none |
| `CloseNotConfirmed` | `PortStream.close()` could not confirm that the program in the sandbox has every byte that `sendAll` took, so bytes can be lost. The connection is closed. See [What `close()` of a bridge does](#what-close-of-a-bridge-does). | none |
| `CommandError` | A command with `check: true` failed. | `result` (`CommandResult`) |
| `StepFailed` | A step of [`runSteps`](#the-helper-for-a-long-task) failed for a reason of its own. | `step` (`number`), `command`, `completed`, and `result` |
| `TooManyRestarts` | The sandbox of a [`runSteps`](#the-helper-for-a-long-task) task ended again after `maxRestarts` new sandboxes. | `step`, `command`, `restarts`, `reason` (`BoxforkError`), `completed` |
| `LeftBehind` | A [`runSteps`](#the-helper-for-a-long-task) task could not remove everything that it made. | `sandboxes`, `snapshots`, `reason` (`BoxforkError`), `mark`, `result` |

`code` is the error code of the HTTP API. [http-api.md](http-api.md) lists the codes.
If an error answer does not have the error format of the API, `code` is `http_error`.

The SDK also throws these errors of the platform:

| Error | Thrown by |
|---|---|
| `TypeError` | `parseMount` and `Sandbox.create` for a wrong string in `volumes`, `runSteps` for wrong steps, and `files.read` for a file that is not valid UTF-8. |
| `DOMException` with the name `TimeoutError` | `Pool.wait`. |
| The `reason` of the signal | `runSteps` after a stop of its `signal`. |
| An error of the runtime with a `code` | `files.upload` and `files.download` for an error with the local file, and `forward` for a local port that is taken. |

<!-- example: ts; prints: no GPU: -->
```ts
import { APIError, CommandError, GPUUnavailable, Sandbox } from "boxfork";

try {
  const sbx = await Sandbox.create({ image: "python:3.12", gpu: 1 });
  try {
    await sbx.run("python3 -c 'raise SystemExit(3)'", { check: true });
  } finally {
    await sbx.kill();
  }
} catch (e) {
  if (e instanceof GPUUnavailable) console.log("no GPU:", e.message);
  else if (e instanceof APIError) console.log(e.status, e.code, e.message);
  else if (e instanceof CommandError) console.log(e.result.exitCode);
  else throw e;
}
```

## Tool kit

A `Toolkit` gives a model the sandbox tools and does the tool calls of the model.
The tool kit does not call a model. It works with each model API that accepts tools as JSON Schema.
The daemon has the tool definitions. The tool kit gets them from `GET /v1/tools` and does each call through `POST /v1/tools/{name}`.
[mcp-and-tools.md](mcp-and-tools.md) describes the ten tools, their arguments and their answers.

### `Toolkit`

```text
new Toolkit({ url, apiKey, image, gpu = 0, idleTimeout = 1800, maxSandboxes = 16, maxGPUs = 0, keep, session, allSandboxes = false } = {})
```

| Option | Type | Default | Meaning |
|---|---|---|---|
| `url`, `apiKey` | `string` | See [Connection to the daemon](#connection-to-the-daemon) | The daemon to use. |
| `image` | `string` | The default image of the daemon | The image of the sandbox that the tool kit creates for itself. |
| `gpu` | `number` | `0` | The number of GPUs of that sandbox. A negative number throws `BoxforkError`. |
| `idleTimeout` | `number` | `1800` | The time in seconds that a sandbox of the tool kit lives without use. The value must be more than zero. |
| `maxSandboxes` | `number` | `16` | The maximum number of sandboxes of the tool kit at one time. `0` means no limit. |
| `maxGPUs` | `number` | `0` | The maximum number of GPUs that the sandboxes of the tool kit hold at one time. `0` means no limit. A negative number, or a `gpu` above a `maxGPUs` that is not 0, throws `BoxforkError`. |
| `keep` | `boolean` | Absent | `true` does not kill the sandboxes at `close()`. When absent, a tool kit with a `session` name on a daemon of 0.5.0 or later keeps them, and each other tool kit kills them. |
| `session` | `string` | A new name | The session name: 1 to 64 letters, digits, `.`, `_` and `-`. A later tool kit with the same name takes back the sandboxes and snapshots of this one. |
| `allSandboxes` | `boolean` | `false` | `true` lets the model see and use all sandboxes and snapshots of the daemon. |

The options `image`, `gpu`, `idleTimeout`, `maxSandboxes`, `maxGPUs`, `keep`, `session` and `allSandboxes` are also fields of the object.
The field `name` is the session name that the tool kit puts on what it makes.
The rules of a session are those of the Python tool kit. [python-sdk.md](python-sdk.md#toolkit) gives them.
With `await using kit = new Toolkit()`, the end of the block calls `close()`.

| Method | Returns | Meaning |
|---|---|---|
| `tools(format = "openai")` | `Promise<object[]>` | The tool definitions in the form of one model API: `"openai"`, `"openai-responses"`, `"anthropic"`, `"gemini"` or `"raw"`. |
| `runTool(name, args = {}, callId = "")` | `Promise<ToolResult>` | Do one tool call. `args` is an object or JSON text. |
| `runToolCall(call)` | `Promise<ToolResult>` | Do a tool call in the form in which a model API returns it. |
| `runCodeBlocks(text, { timeout = 120, workdir = "/tmp" })` | `Promise<string \| undefined>` | For a model that cannot call tools: run the code blocks of a reply, and return their output. |
| `sandboxes` | `string[]` | The sandboxes of the tool kit that it did not kill. |
| `close()` | `Promise<void>` | Kill those sandboxes, unless `keep` is `true`. |

A call that fails does not throw. The result has `isError` set, and `text` tells the model the reason.
The codes of a result are those of `run_tool` in the [tool kit of the Python SDK](python-sdk.md#tool-kit).
`ToolResult` has the fields `text`, `data`, `isError`, `code` and `callId`, and the methods `asOpenAIMessage()` and `asAnthropicBlock()`.

<!-- example: ts; prints: 42 -->
```ts
import { Toolkit } from "boxfork";

const kit = new Toolkit({ image: "python:3.12" });
try {
  const tools = await kit.tools("openai"); // give these to the model
  console.log(tools.length);
  // A tool call as the Chat Completions API returns it:
  const call = { id: "call_1", type: "function", function: { name: "sandbox_exec", arguments: '{"command": "python3 --version"}' } };
  const result = await kit.runToolCall(call);
  console.log(result.asOpenAIMessage()); // append this to the messages
  console.log(await kit.runCodeBlocks("Run this:\n```python\nprint(6 * 7)\n```\n", { workdir: "/work" }));
} finally {
  await kit.close();
}
```

## What the Python SDK has and this SDK does not

| In the Python SDK | Why this SDK does not have it |
|---|---|
| The async client, `boxfork.aio` | Each call of this SDK returns a `Promise`. It is async already. |
| `BOXFORK_MAX_CONNECTIONS` | The `fetch` of the runtime keeps its own connections. |
| `boxfork.__version__` | A release sets the version in `package.json` only. Read it there. |
| `boxfork.toolkit.FORMATS` | The type `ToolFormat` gives the five names. |
| `run_steps` stops after Ctrl-C | A program cannot catch a Ctrl-C for one call. `runSteps` takes an `AbortSignal` instead. |
| The environments `Env`, `VecEnv`, `AsyncEnv` and `AsyncVecEnv` ([#15](https://github.com/mvplab-ai/boxfork/issues/15)) | Not built in this SDK yet. They are new in the Python SDK, which gets new features first. |
| The end of an input over HTTPS, under Bun | Bun cannot end the write side of a TLS socket and go on reading it. Node can. See [The end of an input over HTTPS](#the-end-of-an-input-over-https). |

The tests of this SDK hold the rest of the calls of the Python SDK against the same test server.
Issue [#55](https://github.com/mvplab-ai/boxfork/issues/55) has the list of the calls, and each new call of the Python SDK goes on it.

## Limits

- When the connection of a request that changes something closes before the answer, the SDK cannot know if the daemon did the request.
  The SDK does not send it again, and `runSteps` does not send it again. Your program must look at the state before it sends the request again.
- Under Bun, each request that changes something opens a new connection, and Bun closes that connection after the answer.
  This adds the round trip of a TCP connection to each such request, and over HTTPS also a TLS handshake.
  We sent 400 small `POST` requests under Bun 1.3.11 to an HTTPS server on the same Mac.
  The median time was 0.31 ms on a new connection and 0.04 ms on a kept connection.
- Under Bun, `fetch` can send a `GET` again when a kept connection closes before the answer. A `GET` changes nothing, so the SDK lets Bun do this.
- The SDK does not give the `model` and `min_memory_mb` filters of the `gpu` field of the HTTP API. `gpu` is a number.
- `Snapshot` has no method to get one snapshot by its identifier. Use `Snapshot.list()`.
- `GPU` does not have the `memory_used_mb` and `utilization_pct` fields of the HTTP API.
- A `SandboxInfo` does not change after the read.
- The SDK waits as long as the daemon takes. If the daemon stops but its connection stays open, the SDK waits until TCP finds that the connection is dead.
- Under Node, the SDK finds the dispatcher of `fetch` in globals of undici that Node does not document.
  If a version of Node has no such global, `run` uses a stream, and the other calls keep the limit of 300 seconds. An example is a call of the tool kit.

## Not proven

- Nobody did a test of the tool kit with a live model. The tests use recorded tool calls.
- Under Bun, a reset that Bun takes after the SDK gave it each byte of a write, so that no write of the SDK waits.
  Bun gives no sign of such a reset, and the read after it can end in the ordinary way. No round of the tests above did that.
- The GPU options ran only against stand-ins, not against a real GPU.
- The tests of the port bridge ran on macOS with Node 26 and Bun 1.3.11.
  They also ran on Linux on arm64 in a container with Node 22.23.5 and Bun 1.3.11.
  CI runs them on Linux on x86_64. Other versions of Node and Bun are not proven.
- Under Bun over HTTPS, `close()` throws `CloseNotConfirmed` after a `sendAll` when the program did not close its side first, also when every byte arrived.
  On Bun 1.3.11 a close that completed and a close that dropped bytes look the same.
  No byte of the program arrives in either, and no error comes.
- The rule that a request that changes something goes one time is measured on macOS with Bun 1.3.11 and Node 26.14.0.
  It uses the option `keepalive: false` of `fetch`. Bun reads that option as "no kept connection", and Node reads it as the default. Another version of a runtime can read it differently.
- No test of this SDK ends a daemon or a control service with `SIGKILL` under an open bridge.
  The tests of the control service do it with the Go client, and a reset reaches that client. No test shows what `recv` of this SDK gives for it under Node or under Bun.
- No test crashed the machine of a daemon under a bridge.
- The tests run the examples of this page against the test server, which runs each command on the machine of the test. No example ran on a daemon with gVisor.
- Deno is not proven. It gets the transport of Node, through its `node:net`.
- A command that printed nothing for 330 seconds ran to its end under Node 26.14.0 and Bun 1.3.11. A command of 20 minutes did too.
  Both ran directly and through a control service.
  Before this change, `fetch` stopped each one after 300 seconds. The runs used the test server on macOS and [scripts/proof/long-command.sh](../../scripts/proof/long-command.sh).
- The tests of this SDK, `long.test.ts` with them, ran on Linux on arm64 under Node 20.20.2, 22.24.0, 24.24.0 and 26.15.0, with Bun 1.3.11. CI runs Node 24 only.
  Under Node 20, one test of a proxy fails, because Node 20 refuses `--use-env-proxy` in `NODE_OPTIONS`.
- Bun 1.3.11 cannot lower its limit, so no fast test holds the change under Bun.
