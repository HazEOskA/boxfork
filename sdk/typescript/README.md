# boxfork for TypeScript

The TypeScript SDK for [boxfork](../../README.md): isolated CPU and GPU
sandboxes on your own machines. It has no dependencies and runs on Node 20 or
later and on Bun. It has the calls of the Python SDK;
[docs/reference/typescript-sdk.md](../../docs/reference/typescript-sdk.md)
gives each call, and the few that it does not have, with the reason.

No release publishes it to npm. Build it from a clone and install it from
that directory:

```sh
cd sdk/typescript && npm install && npm run build
cd /your/project && npm install /path/to/boxfork/sdk/typescript
```

It finds the daemon at `BOXFORK_URL` (default `http://127.0.0.1:7070`) and
takes the key from `BOXFORK_API_KEY`. On the daemon's own machine it reads the
key file itself, so nothing needs to be set. A redirect is never followed, and
the key does not show when a sandbox or toolkit is logged.

**Proxies.** Bun sends requests through a proxy named in `http_proxy`, and so
does Node when started with `NODE_USE_ENV_PROXY=1`; neither can be told to go
around it for one request. So that the key of a daemon on this machine is not
handed to that proxy, the SDK then sends nothing, and its error gives the line
to start the program with, the daemon's host in it: for example
`NO_PROXY=127.0.0.1`. A `NO_PROXY` or `no_proxy` already set keeps what it
lists and gets the host added. Node without that setting ignores such proxies
and needs nothing. [Decision 30](../../docs/decisions.md#30-the-typescript-sdk-refuses-a-proxy-for-a-local-daemon-and-names-the-line-that-goes-around-it)
gives the reason.

**Requests that change something.** A command, a write, a create, a kill and
every other request that is not a `GET` is sent one time. Bun's `fetch` sends
a request again when a connection it kept closes before the answer, so under
Bun each such request gets a connection of its own. If the connection is lost
before the answer, the SDK cannot know whether the daemon did it: it throws
`DaemonUnreachable` and says so, and does not send it again.

## Sandboxes

<!-- example: ts; prints: hello -->
```ts
import { Sandbox } from "boxfork";

const sbx = await Sandbox.create({ image: "node:22", timeout: 600 });
try {
  await sbx.files.write("/work/hello.js", "console.log('hello')");
  const result = await sbx.run("node /work/hello.js");
  console.log(result.stdout, result.exitCode);

  await sbx.run("cd /work && npm install left-pad", { onStdout: (t) => process.stdout.write(t) });
  await sbx.run(["node", "-e", "require('left-pad')"], { check: true, cwd: "/work" }); // throws if it fails

  const snapshot = await sbx.snapshot();              // the files, saved
  for (const copy of await sbx.fork(4)) await copy.kill(); // four sandboxes with the same files
  const later = await Sandbox.create({ snapshot });
  await later.kill();
  await snapshot.delete();
} finally {
  await sbx.kill();                                   // also when a call threw
}
```

`Sandbox.create({ gpu: 1 })` attaches a whole GPU and throws `GPUUnavailable`
if none is free; `(await sbx.info()).gpuVerified` says whether the sandbox was
seen to have it. With `suspendAfter: 600` a sandbox that has run nothing for
ten minutes is suspended, which frees its GPU, and its next use brings it back
with its files.

A snapshot, a fork and a suspension carry files, not running processes. They
also leave out any directory the image keeps in a volume of its own, as
database images do: `(await sbx.info()).unsavedPaths` and
`snapshot.excludedPaths` list those, and such a sandbox cannot be given
`suspendAfter`.

`await Volume.create("data")` makes storage that outlives sandboxes, and
`Sandbox.create({ volumes: [data.at("/data")] })` mounts it; `"data:/data:ro"`
written as a string does the same, read-only. Sandboxes that mount a volume
share it, a fork's copies included. `Volume.list()` shows which sandboxes have
each one mounted, and `volume.delete()` is refused while any does. What is on
a volume is not in a snapshot.

`Sandbox.create({ isolation: "trusted" })` starts a trusted sandbox: a plain
container without gVisor, for your own code that does not run under gVisor.
The code in it uses the kernel of the host directly, and a defect in that
kernel lets the code get control of the machine. The daemon refuses one with an
`APIError` whose code is `not_permitted` (status 403) unless the administrator
started it with `--allow-trusted`; `(await hostInfo()).allow_trusted` says
whether it did. `(await sbx.info()).isolation` and `snapshot.isolation` say the
isolation of each. A copy of a trusted sandbox is trusted too;
`sbx.fork(1, { isolation: "gvisor" })` makes copies under gVisor.

`run`'s `stdin` takes a string or a `Uint8Array`. With `onStdout` or
`onStderr` the callbacks get all the output, and the result keeps the first
4 MiB of each stream and sets `truncated` if there was more. `sbx.files` also
has `readBytes`, `upload`, `download`, `list`, `stat`, `exists`, `remove`,
`makeDir` and `rename`; `upload` and `download` keep a file's permissions.
On Node 24 and later and on Bun, `await using sbx = await Sandbox.create()`
removes the sandbox at the end of the block; Node 20 and 22 cannot parse it,
so the examples here use `finally`.

## Pools, ports and long tasks

The reference page has a runnable example of each; the tests run them.

`await (await Pool.create({ image: "python:3.12", size: 8 })).wait()` keeps
eight sandboxes running, and a `Sandbox.create` of the same kind gets one of
them at once. `pool.resize(n)`, `pool.refresh()` and `pool.delete()` do what
they say.

`await sbx.forward(8000)` gives a local address (`url`) for port 8000 of the
sandbox, and `await sbx.openPort(8000)` one connection with no listener. A
bridge that the sandbox ended throws `BridgeCut` from `stream.recv()`, and a
forward passes it on to its local client as a reset, so that a part of an
answer never reads as the whole. Under Bun over HTTPS, `stream.endInput()`
throws: Bun cannot end the write side of a TLS socket and keep reading.

`await runSteps(["python3 prepare.py", "python3 train.py"], { image: "python:3.12" })`
saves the files after each step and continues in a new sandbox
from the last snapshot when its sandbox ends; it removes what it made at the
end, and takes an `AbortSignal` as `signal` to stop. It throws `StepFailed`,
`TooManyRestarts` or `LeftBehind`, as `run_steps` of the Python SDK raises.

## Tools for a model

<!-- example: none; why: it needs the client of a model API -->
```ts
import { Toolkit } from "boxfork";

const kit = new Toolkit({ image: "python:3.12" });
const tools = await kit.tools("openai"); // or "openai-responses", "anthropic", "gemini"
// ...call any model with them...
const result = await kit.runToolCall(toolCall);  // as the model's API returned it
messages.push(result.asOpenAIMessage());         // or .asAnthropicBlock()
await kit.close();
```

The toolkit starts a sandbox for the model on its first call, keeps it alive
while it is used, and removes what it started on `close()`. A call that fails
does not throw: the result's text tells the model what went wrong. A toolkit
holds the model to `maxSandboxes` (16 unless set), calls made at once
included, to `maxGPUs` when set, and to its own sandboxes and snapshots
unless `allSandboxes` is set. With a `session` name, a later toolkit of that
name takes back what this one left. It carries out no more calls once closed.

For a model without tool calling, `kit.runCodeBlocks(reply)` runs the fenced
`python`, `bash`, `sh` and `javascript` blocks in a reply and returns their
output, or `undefined` if there are none.
