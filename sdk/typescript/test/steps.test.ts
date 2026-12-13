// Tests of runSteps, the helper for a long task: against the test server,
// and against a stand-in daemon for the answers that the test server cannot
// give (a container that stopped on its own, and no answer at all). The cases
// are those of the tests of run_steps in sdk/python/tests/test_sdk.py.
import { afterAll, afterEach, beforeAll, describe, expect, test } from "bun:test";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";

import {
  APIError, CommandError, DaemonUnreachable, GPUCheckFailed, LeftBehind, NotFound, runSteps, Sandbox, Snapshot, StepFailed,
  TooManyRestarts, Unauthorized,
} from "../src/index.ts";
import { rejects, startServer, type TestServer, until, useServer } from "./server.ts";

let server: TestServer;
let names = 0;

beforeAll(async () => {
  server = await startServer();
  useServer(server);
});

afterAll(() => server.stop());

afterEach(async () => {
  useServer(server);
  for (const info of await Sandbox.list()) await (await Sandbox.connect(info.id)).kill();
  for (const snap of await Snapshot.list()) await snap.delete();
});

/** A file of the test server for this test, and a new name each time. */
function file(name: string): string {
  return join(server.dir, `steps-${++names}-${name}`);
}

/** The files that one task of steps shares with the test. */
function task() {
  const ran = file("ran");
  const started = file("started");
  const released = file("released");
  return {
    /** Step `n`: it records that it ran, says so on its output, and then does what `then` gives. */
    step: (n: number, ...then: string[]) => [`echo ${n} >> ${ran}`, `echo step ${n}`, ...then].join("; "),
    /** What a step runs to say that it started. */
    announce: `echo go >> ${started}`,
    /** What a step runs to wait until the test releases it. */
    block: `until [ -e ${released} ]; do sleep 0.02; done`,
    /** The number of each run of a step, in the sequence of the runs. */
    ran: () => (existsSync(ran) ? readFileSync(ran, "utf8").split(/\s+/).filter(Boolean) : []),
    /** Waits until a step announced itself `n` times. */
    started: (n: number) => until(() => existsSync(started) && readFileSync(started, "utf8").split("\n").length > n, `run ${n} of the step`),
    release: () => writeFileSync(released, "go\n"),
  };
}

/**
 * Runs `work` beside the task. At its end it releases each step that waits,
 * also when `work` threw, so that a task whose watcher stopped goes on to its
 * end and the test fails with the error of `work`.
 */
function watch(t: ReturnType<typeof task>, work: () => Promise<void>): Promise<void> {
  return work().finally(t.release);
}

const live = async () => (await Sandbox.list()).map((s) => [s.id, s.snapshot] as [string, string]);
const snapshots = async () => (await Snapshot.list()).map((s) => s.id);

async function nothingIsLeft(): Promise<void> {
  expect([await live(), await snapshots()]).toEqual([[], []]);
}

describe("runSteps on the test server", () => {
  test("a task of three steps completes", async () => {
    const t = task();
    const out = await runSteps([t.step(1), t.step(2), t.step(3)], { timeout: 600 });
    expect(out.results.map((r) => r.stdout)).toEqual(["step 1\n", "step 2\n", "step 3\n"]);
    expect(out.restarts).toBe(0);
    expect(t.ran()).toEqual(["1", "2", "3"]);
    await nothingIsLeft();
  });

  test("the helper keeps one snapshot while it runs", async () => {
    // A snapshot goes as soon as nothing needs it: while the last step runs,
    // only the snapshot of the step before it is on the host.
    const t = task();
    const seen: { snapshots?: string[]; live?: [string, string][] } = {};
    const watching = watch(t, async () => {
      await t.started(1); // the fourth step runs now
      [seen.snapshots, seen.live] = [await snapshots(), await live()];
    });
    const out = await runSteps([t.step(1), t.step(2), t.step(3), t.step(4, t.announce, t.block)], { timeout: 600 });
    await watching;
    expect([out.restarts, out.results.length]).toEqual([0, 4]);
    expect(seen.snapshots!.length).toBe(1);
    expect(seen.live!.map(([, snap]) => snap)).toEqual([""]); // it came from the image
    await nothingIsLeft();
  });

  test("a sandbox killed in the middle of a step", async () => {
    // The task completes in a new sandbox, which starts from the snapshot of
    // the step before. The killed step runs a second time.
    const t = task();
    const seen: Record<string, [string[], [string, string][]]> = {};
    const watching = watch(t, async () => {
      await t.started(1); // step 2 runs in the first sandbox
      seen.before = [await snapshots(), await live()];
      for (const info of await Sandbox.list()) await (await Sandbox.connect(info.id)).kill();
      await t.started(2); // step 2 runs again, in a new sandbox
      seen.after = [await snapshots(), await live()];
    });
    const out = await runSteps([t.step(1), t.step(2, t.announce, t.block), t.step(3)], { timeout: 600 });
    await watching;
    expect(out.restarts).toBe(1);
    expect(out.results.map((r) => r.stdout)).toEqual(["step 1\n", "step 2\n", "step 3\n"]);
    // The sandboxes of the test server share the files of this machine, so
    // the file keeps both runs of step 2.
    expect(t.ran()).toEqual(["1", "2", "2", "3"]);
    const [snapsBefore, liveBefore] = seen.before!;
    const [snapsAfter, liveAfter] = seen.after!;
    expect(snapsBefore.length).toBe(1); // the snapshot of step 1
    expect(liveBefore.map(([, snap]) => snap)).toEqual([""]); // from the image
    expect(liveAfter.map(([, snap]) => snap)).toEqual(snapsBefore); // the files of the step that completed
    expect(liveAfter[0]![0]).not.toBe(liveBefore[0]![0]); // another sandbox
    expect(snapsAfter).toEqual(snapsBefore); // and no second snapshot yet
    await nothingIsLeft();
  });

  test("a sandbox killed in the first step starts from the image", async () => {
    const t = task();
    const seen: Record<string, [string[], [string, string][]]> = {};
    const watching = watch(t, async () => {
      await t.started(1);
      seen.before = [await snapshots(), await live()];
      for (const info of await Sandbox.list()) await (await Sandbox.connect(info.id)).kill();
      await t.started(2);
      seen.after = [await snapshots(), await live()];
    });
    const out = await runSteps([t.step(1, t.announce, t.block), t.step(2)], { timeout: 600 });
    await watching;
    expect(out.restarts).toBe(1);
    expect(out.results.map((r) => r.stdout)).toEqual(["step 1\n", "step 2\n"]);
    expect(t.ran()).toEqual(["1", "1", "2"]);
    expect([seen.before![0], seen.after![0]]).toEqual([[], []]); // no snapshot of step 1 yet
    expect(seen.after![1].map(([, snap]) => snap)).toEqual([""]); // from the image
    expect(seen.after![1][0]![0]).not.toBe(seen.before![1][0]![0]);
    await nothingIsLeft();
  });

  test("a step that fails for itself does not run again", async () => {
    const t = task();
    const failed = await rejects(runSteps([t.step(1), t.step(2, "exit 3"), t.step(3)], { timeout: 600 }), StepFailed);
    expect([failed.step, failed.result.exitCode]).toEqual([2, 3]);
    expect(failed.message).toContain("step 2");
    expect(failed.command).toBe(t.step(2, "exit 3"));
    expect(failed).toBeInstanceOf(CommandError);
    // The helper deletes its snapshots, so these results are what is left of the steps that completed.
    expect(failed.completed.map((r) => r.stdout)).toEqual(["step 1\n"]);
    expect(t.ran()).toEqual(["1", "2"]);
    await nothingIsLeft();
  });

  test("it stops after maxRestarts", async () => {
    // The step runs one time in the first sandbox and one time in each new one,
    // and no more. A helper that starts one sandbox too many runs it a fourth
    // time, which nothing kills, so the task completes and this test fails.
    const t = task();
    const watching = watch(t, async () => {
      for (let n = 1; n <= 3; n++) {
        await t.started(n);
        for (const info of await Sandbox.list()) await (await Sandbox.connect(info.id)).kill();
      }
    });
    const steps = [t.step(1), t.step(2, t.announce, "sleep 30"), t.step(3)];
    const stopped = await rejects(runSteps(steps, { maxRestarts: 2, timeout: 600 }), TooManyRestarts);
    await watching;
    expect([stopped.step, stopped.restarts, stopped.command]).toEqual([2, 2, steps[1]!]);
    expect(stopped.message).toContain("step 2");
    expect(stopped.reason).toBeInstanceOf(NotFound);
    expect(stopped.message).toContain(stopped.reason.message);
    expect(stopped.completed.map((r) => r.stdout)).toEqual(["step 1\n"]);
    expect(t.ran()).toEqual(["1", "2", "2", "2"]);
    await nothingIsLeft();
  });

  test("a stop of the signal leaves no sandbox and no snapshot", async () => {
    // What Ctrl-C is to the Python helper: the step stops at once, and the
    // reason of the signal reaches the caller after the cleanup.
    const t = task();
    const stop = new AbortController();
    const watching = watch(t, async () => {
      await t.started(1); // step 2 runs now
      stop.abort();
    });
    const began = performance.now();
    const e = await rejects(runSteps([t.step(1), t.step(2, t.announce, "sleep 30"), t.step(3)], { timeout: 600, signal: stop.signal }), DOMException);
    await watching;
    expect(e.name).toBe("AbortError");
    expect(performance.now() - began).toBeLessThan(20_000); // not the 30 seconds of the step
    expect(t.ran()).toEqual(["1", "2"]);
    await nothingIsLeft();
  });

  test("the steps must be a list of commands", async () => {
    for (const [steps, options] of [["echo one", {}], [[], {}], [["echo one"], { maxRestarts: -1 }]] as [never, object][]) {
      await rejects(runSteps(steps, options), TypeError);
    }
    await nothingIsLeft();
  });
});

/** A key that the stand-in daemons do not check, but the SDK must send. */
const SOME_KEY = "abx_some_key_0000000000000";
const aSandbox = (id: string, snapshot = "") => ({
  id, image: "python:3.12", state: "running", isolation: "container", cpus: 1, memory_mb: 512, network: true, snapshot,
  created_at: "2026-12-05T10:30:00Z",
});
const anError = (code: string, message: string) => ({ error: { code, message } });
/** The answer of a command that ended well. */
const NO_OUTPUT = { stdout: "", stderr: "", exit_code: 0 };
/** What a script gives for a call that the stand-in is to answer itself. */
const AS_USUAL = Symbol("as usual");

type Answer = [number, unknown] | null;
type Script = (which: string, n: number) => Answer | typeof AS_USUAL;

/**
 * A stand-in daemon that answers as the test says, and records each request.
 * `answer` gives [status, body], or null to close the connection with no answer.
 */
class FakeDaemon {
  /** [method, path, body] of each request, in the sequence of arrival. */
  readonly heard: [string, string, Record<string, unknown> | undefined][] = [];
  url = "";
  private server: Server;

  constructor(answer: (method: string, path: string, body: Record<string, unknown> | undefined) => Answer) {
    this.server = createServer((req, res) => {
      let raw = "";
      req.on("data", (d) => (raw += d));
      req.on("end", () => {
        const body = raw ? (JSON.parse(raw) as Record<string, unknown>) : undefined;
        this.heard.push([req.method!, req.url!, body]);
        const out = answer(req.method!, req.url!, body);
        if (out === null) {
          req.socket.destroy();
          return;
        }
        const text = JSON.stringify(out[1]);
        // Each request comes on a connection of its own. Bun's fetch sends a
        // request again when a connection it kept closes with no answer, and
        // a test of no answer must see the one request that the SDK sent.
        res.writeHead(out[0], { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(text), Connection: "close" });
        res.end(text);
      });
    });
  }

  async start(): Promise<this> {
    await new Promise<void>((ok) => this.server.listen(0, "127.0.0.1", ok));
    this.url = `http://127.0.0.1:${(this.server.address() as AddressInfo).port}`;
    daemons.push(this);
    return this;
  }

  close(): void {
    this.server.closeAllConnections();
    this.server.close();
  }

  /** The body of each request of that method whose path has that ending. */
  asked(method: string, ending: string): (Record<string, unknown> | undefined)[] {
    return this.heard.filter(([was, where]) => was === method && where.endsWith(ending)).map(([, , body]) => body);
  }

  /** The method and the path of each call, in sequence. */
  calls(): [string, string][] {
    return this.heard.map(([was, where]) => [was, where]);
  }

  /** The paths that a task asked to delete, in order of the text. */
  deleted(): string[] {
    return this.heard.filter(([was]) => was === "DELETE").map(([, where]) => where).sort();
  }
}

const daemons: FakeDaemon[] = [];
afterEach(() => {
  for (const d of daemons.splice(0)) d.close();
});

interface Scripted extends FakeDaemon {
  made: string[];
  snaps: { id: string; sandbox_id: string; metadata: Record<string, string> }[];
  commands: string[];
}

/**
 * A stand-in daemon for a task whose commands answer as `step` says. A probe
 * is a command too, so it has a number of its own. `snapshot` is the same for
 * the call that saves the files of a sandbox, and `del` for a delete. As the
 * daemon does, it writes a snapshot down before it answers, and it keeps that
 * snapshot for an answer that never arrives. `others` are snapshots of
 * somebody else; `unreachable` are clusters that did not answer a list.
 */
async function scripted(step: Script, extra: {
  snapshot?: Script; others?: object[]; del?: (where: string, n: number) => Answer | typeof AS_USUAL; unreachable?: string[];
} = {}): Promise<Scripted> {
  const made: string[] = [];
  const snaps: Scripted["snaps"] = [];
  const commands: string[] = [];
  const saves: string[] = [];
  const dels: string[] = [];
  const gone = new Set<string>();
  const daemon = new FakeDaemon((method, where, body) => {
    if (method === "POST" && where === "/v1/sandboxes") {
      made.push(`sbx_${made.length + 1}`);
      return [201, aSandbox(made.at(-1)!)];
    }
    if (method === "GET" && where === "/v1/snapshots") {
      const answer: Record<string, unknown> = { snapshots: [...(extra.others ?? []), ...snaps].filter((s) => !gone.has((s as { id: string }).id)) };
      if (extra.unreachable) answer.unreachable = extra.unreachable;
      return [200, answer];
    }
    if (method === "POST" && where.endsWith("/exec")) {
      commands.push(where.split("/")[3]!);
      const out = step(commands.at(-1)!, commands.length);
      return out === AS_USUAL ? [200, NO_OUTPUT] : out;
    }
    if (method === "POST" && where.endsWith("/snapshot")) {
      saves.push(where.split("/")[3]!);
      const out = extra.snapshot ? extra.snapshot(saves.at(-1)!, saves.length) : AS_USUAL;
      if (out === AS_USUAL || out === null) {
        snaps.push({ id: `snap_${snaps.length + 1}`, sandbox_id: saves.at(-1)!, metadata: (body?.metadata as Record<string, string>) ?? {} });
      }
      return out === AS_USUAL ? [201, { ...snaps.at(-1)!, created_at: "2026-12-05T10:30:00Z" }] : out;
    }
    if (method === "DELETE") {
      dels.push(where);
      const out = extra.del ? extra.del(where, dels.length) : AS_USUAL;
      if (out !== AS_USUAL) return out;
      if (where.startsWith("/v1/snapshots/")) gone.add(where.split("/").at(-1)!);
      return [200, {}];
    }
    return [500, anError("internal", `the test did not expect ${method} ${where}`)];
  });
  await daemon.start();
  return Object.assign(daemon, { made, snaps, commands });
}

describe("runSteps against a stand-in daemon", () => {
  test("a container that stopped on its own is an end", async () => {
    // The answers of gVisor for a container that stopped on its own: 500
    // `internal` for the command that ran, and for each later call on that
    // sandbox. The helper starts a new sandbox from the last snapshot.
    const made: string[] = [];
    const stopped = new Set<string>();
    const execs: string[] = [];
    const daemon = await new FakeDaemon((method, where) => {
      if (method === "POST" && where === "/v1/sandboxes") {
        made.push(`sbx_${made.length + 1}`);
        return [201, aSandbox(made.at(-1)!)];
      }
      if (method === "GET" && where === "/v1/snapshots") return [200, { snapshots: [] }];
      if (method === "POST" && where.endsWith("/exec")) {
        const which = where.split("/")[3]!;
        if (stopped.has(which)) return [500, anError("internal", `container engine: container of ${which} is not running`)];
        execs.push(which);
        if (execs.length === 2) { // the second step, in the first sandbox
          stopped.add(which);
          return [500, anError("internal", "the command's connection to the sandbox was lost")];
        }
        return [200, NO_OUTPUT];
      }
      if (method === "POST" && where.endsWith("/snapshot")) return [201, { id: "snap_1", sandbox_id: made.at(-1), created_at: "2026-12-05T10:30:00Z" }];
      if (method === "DELETE") return [200, {}];
      return [500, anError("internal", `the test did not expect ${method} ${where}`)];
    }).start();
    const out = await runSteps(["echo one", "echo two"], { image: "python:3.12", timeout: 1234, metadata: { task: "t" }, url: daemon.url, apiKey: SOME_KEY });
    expect([out.restarts, out.results.length]).toEqual([1, 2]);
    expect(made).toEqual(["sbx_1", "sbx_2"]);
    // Each sandbox gets the options of the caller. The new one starts from the
    // snapshot of the step that completed, in place of the image.
    expect(daemon.asked("POST", "/v1/sandboxes")).toEqual([
      { image: "python:3.12", timeout_seconds: 1234, metadata: { task: "t" } },
      { snapshot: "snap_1", timeout_seconds: 1234, metadata: { task: "t" } },
    ]);
    expect(daemon.deleted()).toEqual(["/v1/sandboxes/sbx_1", "/v1/sandboxes/sbx_2", "/v1/snapshots/snap_1"]);
  });

  test("a daemon that cannot be reached is not an end", async () => {
    const daemon = await new FakeDaemon((method, where) => {
      if (method === "POST" && where === "/v1/sandboxes") return [201, aSandbox("sbx_1")];
      if (method === "GET" && where === "/v1/snapshots") return [200, { snapshots: [] }];
      if (where.endsWith("/exec")) return null; // no answer at all
      return [200, {}];
    }).start();
    await rejects(runSteps(["echo one", "echo two"], { url: daemon.url, apiKey: SOME_KEY }), DaemonUnreachable);
    expect(daemon.asked("POST", "/exec").length).toBe(1); // one step, and no second try
    expect(daemon.asked("POST", "/v1/sandboxes").length).toBe(1);
  });

  test("a step that errors while its sandbox runs is not run again", async () => {
    // The sandbox answers the probe, so the error is about the command.
    const daemon = await scripted((_w, n) => (n === 1 ? [500, anError("internal", "the command could not start")] : [200, NO_OUTPUT]));
    const e = await rejects(runSteps(["echo one", "echo two"], { url: daemon.url, apiKey: SOME_KEY }), APIError);
    expect(e.code).toBe("internal");
    expect(daemon.commands).toEqual(["sbx_1", "sbx_1"]); // the step and the probe
    expect(daemon.made).toEqual(["sbx_1"]); // and no new sandbox
    expect(daemon.deleted()).toEqual(["/v1/sandboxes/sbx_1"]);
  });

  test("a daemon that cannot be reached in the probe is not an end", async () => {
    const daemon = await scripted((_w, n) => (n === 1 ? [500, anError("internal", "the command's connection to the sandbox was lost")] : null));
    const e = await rejects(runSteps(["echo one"], { url: daemon.url, apiKey: SOME_KEY }), APIError);
    expect(e).not.toBeInstanceOf(DaemonUnreachable);
    expect(e.code).toBe("internal");
    expect(daemon.made).toEqual(["sbx_1"]);
  });

  test("an end while the files of the first step are saved", async () => {
    // Those files are gone, so the step is not done. Before the first
    // snapshot there is nothing to continue from, so the image again.
    const daemon = await scripted(() => AS_USUAL, { snapshot: (which, n) => (n === 1 ? [404, anError("sandbox_not_found", "no sandbox " + which)] : AS_USUAL) });
    const out = await runSteps(["echo one", "echo two"], { image: "python:3.12", url: daemon.url, apiKey: SOME_KEY });
    expect([out.restarts, out.results.length]).toEqual([1, 2]);
    expect(daemon.commands).toEqual(["sbx_1", "sbx_2", "sbx_2"]); // step 1 two times
    expect(daemon.asked("POST", "/v1/sandboxes")).toEqual([{ image: "python:3.12" }, { image: "python:3.12" }]);
    expect(daemon.deleted()).toEqual(["/v1/sandboxes/sbx_1", "/v1/sandboxes/sbx_2", "/v1/snapshots/snap_1"]);
  });

  test("an end while the files of a later step are saved", async () => {
    const daemon = await scripted(() => AS_USUAL, { snapshot: (which, n) => (n === 2 ? [404, anError("sandbox_not_found", "no sandbox " + which)] : AS_USUAL) });
    const out = await runSteps(["echo one", "echo two", "echo three"], { image: "python:3.12", url: daemon.url, apiKey: SOME_KEY });
    expect([out.restarts, out.results.length]).toEqual([1, 3]);
    expect(daemon.commands).toEqual(["sbx_1", "sbx_1", "sbx_2", "sbx_2"]);
    expect(daemon.asked("POST", "/v1/sandboxes")).toEqual([{ image: "python:3.12" }, { snapshot: "snap_1" }]);
  });

  test("a cleanup that fails after a task that completed keeps the results", async () => {
    const daemon = await scripted(() => AS_USUAL, { del: () => [500, anError("internal", "the engine said no")] });
    const left = await rejects(runSteps(["echo one", "echo two"], { image: "python:3.12", url: daemon.url, apiKey: SOME_KEY }), LeftBehind);
    expect([left.result!.restarts, left.result!.results.length]).toEqual([0, 2]);
    expect([left.sandboxes, left.snapshots]).toEqual([["sbx_1"], ["snap_1"]]);
    expect(left.mark).toEqual(daemon.asked("POST", "/snapshot")[0]!.metadata as Record<string, string>);
    expect((left.reason as APIError).code).toBe("internal");
    expect(left.message).toContain("sbx_1");
    expect(left.message).toContain("snap_1");
  });

  test("a cleanup that cannot read the snapshots says so", async () => {
    // A snapshot of a save whose answer was lost can stay, and the helper
    // cannot name it, so the caller gets the mark that finds such a snapshot.
    const daemon = await new FakeDaemon((method, where) => {
      if (method === "POST" && where === "/v1/sandboxes") return [201, aSandbox("sbx_1")];
      if (method === "GET" && where === "/v1/snapshots") return [503, anError("unavailable", "the host is not available")];
      if (where.endsWith("/snapshot")) return [201, { id: "snap_1", sandbox_id: "sbx_1", created_at: "2026-12-05T10:30:00Z" }];
      if (where.endsWith("/exec")) return [200, NO_OUTPUT];
      return [200, {}];
    }).start();
    const left = await rejects(runSteps(["echo one", "echo two"], { url: daemon.url, apiKey: SOME_KEY }), LeftBehind);
    expect([left.sandboxes, left.snapshots]).toEqual([[], []]); // both went
    expect((left.reason as APIError).status).toBe(503);
    expect(Object.keys(left.mark)).toEqual(["boxfork.run_steps"]);
    expect(left.result!.results.length).toBe(2);
    expect(left.message).toContain("cannot say what stays");
  });

  test("two tasks do not share a mark", async () => {
    // With one mark for every task, the cleanup of a task that ends deletes
    // the newest snapshot of a task that still runs.
    const daemon = await scripted(() => AS_USUAL);
    for (let i = 0; i < 2; i++) await runSteps(["echo one", "echo two"], { image: "python:3.12", url: daemon.url, apiKey: SOME_KEY });
    const marks = daemon.asked("POST", "/snapshot").map((body) => (body!.metadata as Record<string, string>)["boxfork.run_steps"]);
    expect(marks.length).toBe(2);
    expect(marks[0]).not.toBe(marks[1]);
  });

  test("a list that left a cluster out is not a complete list", async () => {
    const daemon = await scripted(() => AS_USUAL, { unreachable: ["eu-west-1"] });
    const left = await rejects(runSteps(["echo one", "echo two"], { image: "python:3.12", url: daemon.url, apiKey: SOME_KEY }), LeftBehind);
    // It removed everything that it could see, and the task completed.
    expect([left.sandboxes, left.snapshots]).toEqual([[], []]);
    expect(daemon.deleted()).toEqual(["/v1/sandboxes/sbx_1", "/v1/snapshots/snap_1"]);
    expect(left.result!.results.length).toBe(2);
    expect(Object.keys(left.mark)).toEqual(["boxfork.run_steps"]);
    expect(left.message).toContain("eu-west-1");
  });

  test("a cleanup that fails after a failure says what stays", async () => {
    // The daemon goes away in the middle of a step, and each delete of the
    // cleanup gets no answer either. The error of the task reaches the
    // caller, and a LeftBehind rides with it as its cause.
    const daemon = await scripted((_w, n) => (n === 1 ? AS_USUAL : null), { del: () => null });
    const e = await rejects(runSteps(["echo one", "echo two"], { image: "python:3.12", url: daemon.url, apiKey: SOME_KEY }), DaemonUnreachable);
    const left = e.cause as LeftBehind;
    expect(left).toBeInstanceOf(LeftBehind);
    expect([left.sandboxes, left.snapshots]).toEqual([["sbx_1"], ["snap_1"]]);
    expect(left.result).toBeUndefined(); // the task did not complete
    expect(left.message).toContain("snap_1");
  });

  test("a snapshot that the helper never heard of goes with its mark", async () => {
    // The daemon finishes a save although its caller hung up, so an answer
    // that is lost leaves a snapshot whose id the helper never learns. The
    // cleanup deletes it by its mark, and leaves the snapshot of another task.
    const other = { id: "snap_of_another_task", sandbox_id: "sbx_elsewhere", metadata: { "boxfork.run_steps": "another task" }, created_at: "2026-12-05T10:30:00Z" };
    const daemon = await scripted(() => AS_USUAL, { others: [other], snapshot: (_w, n) => (n === 1 ? null : AS_USUAL) });
    await rejects(runSteps(["echo one", "echo two"], { image: "python:3.12", url: daemon.url, apiKey: SOME_KEY }), DaemonUnreachable);
    const mark = daemon.asked("POST", "/snapshot")[0]!.metadata as Record<string, string>;
    expect(Object.keys(mark)).toEqual(["boxfork.run_steps"]);
    expect(daemon.snaps[0]!.metadata).toEqual(mark); // the daemon kept it
    expect(daemon.deleted()).toEqual(["/v1/sandboxes/sbx_1", "/v1/snapshots/snap_1"]);
  });

  test("a task that may start no new sandbox says so", async () => {
    const daemon = await scripted((which) => [404, anError("sandbox_not_found", "no sandbox " + which)]);
    const stopped = await rejects(runSteps(["echo one"], { maxRestarts: 0, url: daemon.url, apiKey: SOME_KEY }), TooManyRestarts);
    expect([stopped.step, stopped.restarts, stopped.completed]).toEqual([1, 0, []]);
    expect(stopped.message).toContain("maxRestarts is 0");
    expect(stopped.message).not.toContain("after 0 new ones");
    expect(daemon.made).toEqual(["sbx_1"]);
  });

  test("each new sandbox gets the volumes of the caller", async () => {
    // The helper reads the options one time at the start: a caller that
    // changes its list while the task runs does not change the next sandbox.
    const daemon = await scripted((which, n) => (n === 1 ? [404, anError("sandbox_not_found", "no sandbox " + which)] : AS_USUAL));
    const volumes = [{ name: "data", path: "/data" }];
    const running = runSteps(["echo one"], { image: "python:3.12", volumes, url: daemon.url, apiKey: SOME_KEY });
    volumes.length = 0;
    const out = await running;
    expect(out.restarts).toBe(1);
    const mounted = [{ name: "data", path: "/data", read_only: false }];
    expect(daemon.asked("POST", "/v1/sandboxes")).toEqual([{ image: "python:3.12", volumes: mounted }, { image: "python:3.12", volumes: mounted }]);
  });

  test("an error that is not about the sandbox reaches the caller", async () => {
    // 401 is about the key. A control service answers 502 or 503
    // `cluster_unavailable` when it cannot reach the cluster of the sandbox,
    // which says as little about the sandbox as no answer at all.
    // `gpu_check_failed` leaves the sandbox as it was.
    for (const [status, code, kind] of [
      [401, "unauthorized", Unauthorized], [503, "cluster_unavailable", APIError], [502, "cluster_unavailable", APIError], [502, "gpu_check_failed", GPUCheckFailed],
    ] as [number, string, typeof APIError][]) {
      const daemon = await scripted((_w, n) => (n === 1 ? AS_USUAL : [status, anError(code, "the answer of this test")]));
      const e = await rejects(runSteps(["echo one", "echo two"], { url: daemon.url, apiKey: SOME_KEY }), kind);
      expect([e.status, e.code]).toEqual([status, code]);
      expect(daemon.made).toEqual(["sbx_1"]);
      expect(daemon.deleted()).toEqual(["/v1/sandboxes/sbx_1", "/v1/snapshots/snap_1"]);
    }
  });

  test("a step that fails for itself is not a question for its sandbox", async () => {
    // The sandbox ran the step, so the helper asks it nothing more: no probe.
    const daemon = await scripted((_w, n) => (n === 1 ? [200, { ...NO_OUTPUT, exit_code: 3 }] : [200, NO_OUTPUT]));
    const failed = await rejects(runSteps(["exit 3", "echo two"], { url: daemon.url, apiKey: SOME_KEY }), StepFailed);
    expect([failed.step, failed.result.exitCode]).toEqual([1, 3]);
    expect(daemon.commands).toEqual(["sbx_1"]);
    expect(daemon.made).toEqual(["sbx_1"]);
  });

  test("a sandbox that somebody paused is not an end", async () => {
    const daemon = await scripted((_w, n) => (n === 1 ? [200, NO_OUTPUT] : [409, anError("sandbox_paused", "the sandbox is paused; resume it first")]));
    const e = await rejects(runSteps(["echo one", "echo two"], { url: daemon.url, apiKey: SOME_KEY }), APIError);
    expect(e.code).toBe("sandbox_paused");
    expect(daemon.made).toEqual(["sbx_1"]);
  });

  test("the snapshot of the caller is not deleted", async () => {
    const daemon = await scripted((which, n) => (n === 1 ? [404, anError("sandbox_not_found", "no sandbox " + which)] : [200, NO_OUTPUT]));
    const out = await runSteps(["echo one", "echo two"], { snapshot: "snap_caller", url: daemon.url, apiKey: SOME_KEY });
    expect(out.restarts).toBe(1);
    expect(daemon.asked("POST", "/v1/sandboxes")).toEqual([{ snapshot: "snap_caller" }, { snapshot: "snap_caller" }]);
    expect(daemon.deleted()).toEqual(["/v1/sandboxes/sbx_1", "/v1/sandboxes/sbx_2", "/v1/snapshots/snap_1"]);
  });

  test("a second end starts from the newest snapshot", async () => {
    const daemon = await scripted((which, n) => ([2, 4].includes(n) ? [404, anError("sandbox_not_found", "no sandbox " + which)] : [200, NO_OUTPUT]));
    const out = await runSteps(["echo one", "echo two", "echo three"], { image: "python:3.12", url: daemon.url, apiKey: SOME_KEY });
    expect([out.restarts, out.results.length]).toEqual([2, 3]);
    expect(daemon.asked("POST", "/v1/sandboxes")).toEqual([{ image: "python:3.12" }, { snapshot: "snap_1" }, { snapshot: "snap_2" }]);
    expect(daemon.deleted()).toEqual([
      "/v1/sandboxes/sbx_1", "/v1/sandboxes/sbx_2", "/v1/sandboxes/sbx_3", "/v1/snapshots/snap_1", "/v1/snapshots/snap_2",
    ]);
  });

  test("the sandbox that ended goes before the next one starts", async () => {
    // The daemon refuses to delete a snapshot while a sandbox that came from it exists.
    const daemon = await scripted((which, n) => (n === 2 ? [404, anError("sandbox_not_found", "no sandbox " + which)] : [200, NO_OUTPUT]));
    const out = await runSteps(["echo one", "echo two"], { image: "python:3.12", url: daemon.url, apiKey: SOME_KEY });
    expect(out.restarts).toBe(1);
    expect(daemon.calls()).toEqual([
      ["POST", "/v1/sandboxes"],
      ["POST", "/v1/sandboxes/sbx_1/exec"], // step 1
      ["POST", "/v1/sandboxes/sbx_1/snapshot"],
      ["POST", "/v1/sandboxes/sbx_1/exec"], // step 2, and the sandbox is gone
      ["DELETE", "/v1/sandboxes/sbx_1"], // the sandbox that ended goes first
      ["POST", "/v1/sandboxes"], // and then the new one starts
      ["POST", "/v1/sandboxes/sbx_2/exec"], // step 2 again
      ["DELETE", "/v1/sandboxes/sbx_2"],
      ["DELETE", "/v1/snapshots/snap_1"],
      ["GET", "/v1/snapshots"], // and a look for one whose answer was lost
    ]);
  });
});
