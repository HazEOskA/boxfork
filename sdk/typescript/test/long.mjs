// The client side of long.test.ts, in a program of its own: under Node with
// the SDK that tsc builds, and under Bun with the SDK from src. argv: the
// SDK, then the setup as JSON. It prints one line of JSON: what each call
// gave, by the name of the call.
const [sdkPath, setupText] = process.argv.slice(2);
const sdk = await import(sdkPath);
const setup = JSON.parse(setupText);
const silent = (name) => `echo run >> ${setup.runs}/${name}; sleep ${setup.seconds}; echo done`;

async function outcome(call) {
  try {
    return { ok: await call() };
  } catch (e) {
    return { kind: e.constructor.name, message: e.message, status: e.status, code: e.cause?.code };
  }
}

/** A command through each kind of call, to the daemon at `to`. */
const calls = {
  // fetch itself, with no SDK: under Node with lowered.mjs it ends the wait, which shows that the limit is low.
  fetch: async (to) => {
    const sbx = await sdk.Sandbox.create(to);
    const res = await fetch(`${to.url}/v1/sandboxes/${sbx.id}/exec`, {
      method: "POST", headers: { Authorization: "Bearer " + to.apiKey }, body: JSON.stringify({ cmd: silent("fetch") }),
    });
    return (await res.json()).exit_code;
  },
  run: async (to) => (await (await sdk.Sandbox.create(to)).run(silent("run"))).stdout,
  stream: async (to) => (await (await sdk.Sandbox.create(to)).run(silent("stream"), { onStdout: () => {} })).stdout,
  tool: async (to) => {
    const kit = new sdk.Toolkit(to);
    try {
      const r = await kit.runTool("sandbox_exec", { command: silent("tool"), timeout_seconds: 60 });
      return r.isError ? r.text : r.data.stdout;
    } finally {
      await kit.close();
    }
  },
  steps: async (to) => (await sdk.runSteps([silent("steps")], to)).results[0].stdout,
};

if (setup.fallback) {
  // Under Node with the dispatcher hidden: run without a callback, to a
  // daemon that sends the beat and to a stand-in for 0.4.1 that does not.
  const run = (to, name) => outcome(async () => (await (await sdk.Sandbox.create(to)).run(silent(name))).stdout);
  console.log(JSON.stringify({ beat: await run(setup.fallback.beat, "fallbackBeat"), old: await run(setup.fallback.old, "fallbackOld") }));
  process.exit(0);
}

const seen = {};
const direct = await Promise.all(Object.entries(calls).map(async ([name, call]) => [name, await outcome(() => call(setup.direct))]));
Object.assign(seen, Object.fromEntries(direct));
// Through a proxy that ends a connection with no traffic.
const proxied = (to, name, options) => outcome(async () => (await (await sdk.Sandbox.create(to)).run(silent(name), options)).stdout);
seen.beatStream = await proxied(setup.beat, "beatStream", { onStdout: () => {} });
seen.cutRun = await proxied(setup.cut, "cutRun");
seen.cutStream = await proxied(setup.cut, "cutStream", { onStdout: () => {} });
seen.gateway = await proxied(setup.gateway, "gateway");
console.log(JSON.stringify(seen));
