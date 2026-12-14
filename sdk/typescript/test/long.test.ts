// A command that prints nothing for a long time, under Node and under Bun.
// The fetch of each runtime ends a request that waits 300 seconds for a byte,
// and the SDK lifts that limit: the daemon ends a command at its timeout and
// with its sandbox. Under Node, lowered.mjs lowers the limit of fetch to one
// second, so a command silent for 3 seconds stands for one silent for more
// than 300. Bun 1.3.11 has no way to lower its limit, so under Bun only the
// cases of the proxy show something; scripts/proof/long-command.sh waits
// the 300 seconds for real. The calls run in a program of their own
// (long.mjs), as the limits are those of a whole program.
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { spawn, spawnSync } from "node:child_process";
import { mkdirSync, readFileSync } from "node:fs";
import { createConnection, createServer, type AddressInfo, type Server, type Socket } from "node:net";
import { join } from "node:path";

import { startServer, type TestServer } from "./server.ts";

let plain: TestServer;
let beat: TestServer;
let old: TestServer;
let built = "";
const proxies: Server[] = [];

beforeAll(async () => {
  plain = await startServer();
  beat = await startServer(undefined, ["--stream-beat", "100ms"]);
  old = await startServer(undefined, ["--stream-beat", "100ms", "--like-0.4.1"]);
  built = join(plain.dir, "built-sdk");
  const tsc = spawnSync(process.execPath, ["x", "tsc", "-p", join(import.meta.dir, "..", "tsconfig.json"), "--outDir", built], { cwd: join(import.meta.dir, "..") });
  expect(tsc.status).toBe(0);
}, 120_000);

afterAll(() => {
  for (const p of proxies) p.close();
  plain.stop();
  beat.stop();
  old.stop();
});

/**
 * A proxy in front of a daemon that ends a connection once the daemon sends
 * it nothing for `idleMs`, as nginx does with proxy_read_timeout. With
 * `gateway` it first answers 504 to a request that got no byte of its
 * answer, as nginx does.
 */
async function idleProxy(to: string, idleMs: number, gateway = false): Promise<string> {
  const target = new URL(to);
  const server = createServer((down: Socket) => {
    const up = createConnection(Number(target.port), target.hostname);
    let answered = false;
    let idle: ReturnType<typeof setTimeout> | undefined;
    const end = () => {
      clearTimeout(idle);
      down.destroy();
      up.destroy();
    };
    // The clock of the idle time starts again with each byte of the daemon.
    const quiet = () => {
      clearTimeout(idle);
      idle = setTimeout(() => {
        if (gateway && !answered) {
          down.end("HTTP/1.1 504 Gateway Time-out\r\nContent-Type: text/html\r\nContent-Length: 22\r\nConnection: close\r\n\r\n<h1>504 Time-out</h1>\r\n", end);
        } else end();
      }, idleMs);
    };
    quiet();
    down.on("data", (d) => {
      answered = false;
      up.write(d);
    });
    up.on("data", (d) => {
      answered = true;
      quiet();
      down.write(d);
    });
    for (const s of [up, down]) {
      s.on("error", end);
      s.on("close", end);
    }
  });
  proxies.push(server);
  await new Promise<void>((ok) => server.listen(0, "127.0.0.1", ok));
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

type Seen = Record<string, { ok?: unknown; kind?: string; message?: string; status?: number; code?: string }>;

async function inItsOwnProgram(runtime: "node" | "bun", runs: string, fallback = false): Promise<Seen> {
  const sdk = runtime === "bun" ? join(import.meta.dir, "..", "src", "index.ts") : join(built, "index.js");
  const setup = fallback
    ? { runs, seconds: 3, fallback: { beat: { url: beat.url, apiKey: beat.key }, old: { url: old.url, apiKey: old.key } } }
    : {
      runs, seconds: 3,
      direct: { url: plain.url, apiKey: plain.key },
      beat: { url: await idleProxy(beat.url, 500), apiKey: beat.key },
      cut: { url: await idleProxy(plain.url, 500), apiKey: plain.key },
      gateway: { url: await idleProxy(plain.url, 500, true), apiKey: plain.key },
    };
  const args = runtime === "node" ? ["--import", join(import.meta.dir, "lowered.mjs")] : [];
  if (fallback) args.push("--import", join(import.meta.dir, "hidden.mjs"));
  const child = spawn(runtime === "bun" ? process.execPath : "node", [...args, join(import.meta.dir, "long.mjs"), sdk, JSON.stringify(setup)]);
  let out = "";
  let err = "";
  child.stdout.on("data", (d) => (out += d));
  child.stderr.on("data", (d) => (err += d));
  await new Promise((ok) => child.once("close", ok));
  try {
    return JSON.parse(out);
  } catch {
    throw new Error(`the ${runtime} program printed ${JSON.stringify(out)} and ${JSON.stringify(err)}`);
  }
}

describe("a command that prints nothing for a long time", () => {
  for (const runtime of ["node", "bun"] as const) {
    test(`under ${runtime}`, async () => {
      const runs = join(plain.dir, `runs-${runtime}`);
      mkdirSync(runs);
      const seen = await inItsOwnProgram(runtime, runs);
      if (runtime === "node") {
        // fetch itself gives up after its lowered limit of one second...
        expect([seen.fetch?.kind, seen.fetch?.code]).toEqual(["TypeError", "UND_ERR_HEADERS_TIMEOUT"]);
      }
      // ...and each call of the SDK waits for the command, with no stream, with one, through the
      // tool kit and in steps.
      for (const call of ["run", "stream", "tool", "steps"]) expect([call, seen[call]?.ok]).toEqual([call, "done\n"]);
      // A proxy that ends a connection with no traffic does not end a stream: the daemon sends an empty line each beat.
      expect(seen.beatStream).toEqual({ ok: "done\n" });
      // Where a proxy ends the connection, the caller learns what can have ended it, and that the command stops.
      expect(seen.cutRun?.kind).toBe("DaemonUnreachable");
      for (const words of ["was lost before the answer came", "proxy", "did not send it again"]) expect(seen.cutRun?.message).toContain(words);
      expect(seen.cutStream?.kind).toBe("BoxforkError");
      for (const words of ["the connection ended before the command did", "proxy", "stops a command"]) expect(seen.cutStream?.message).toContain(words);
      // The 504 of a proxy is not taken for an answer of the daemon.
      expect([seen.gateway?.kind, seen.gateway?.status]).toEqual(["APIError", 504]);
      expect(seen.gateway?.message).toContain("did not come from the boxfork daemon");
      // Each command went to the daemon one time.
      for (const name of ["run", "stream", "tool", "steps", "beatStream", "cutRun", "cutStream", "gateway"]) {
        expect([name, readFileSync(join(runs, name), "utf8")]).toEqual([name, "run\n"]);
      }
    }, 60_000);
  }

  // A later Node can rename the globals of its dispatcher. Then run, without a callback, asks for
  // a stream: the daemon that sends the beat keeps it alive past the lowered limit of one second,
  // and against a stand-in for 0.4.1, which sends none, the error names Node's limit.
  test("under node, where the SDK cannot find the dispatcher of fetch", async () => {
    const runs = join(plain.dir, "runs-fallback");
    mkdirSync(runs);
    const seen = await inItsOwnProgram("node", runs, true);
    expect(seen.beat).toEqual({ ok: "done\n" });
    expect(seen.old?.kind).toBe("BoxforkError");
    for (const words of ["Node's fetch stops a request that gets no byte for 300 seconds", "0.4.1 or earlier", "upgrade it"]) {
      expect(seen.old?.message).toContain(words);
    }
    for (const name of ["fallbackBeat", "fallbackOld"]) expect([name, readFileSync(join(runs, name), "utf8")]).toEqual([name, "run\n"]);
  }, 60_000);
});
