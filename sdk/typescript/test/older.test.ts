// The tool kit against a daemon of 0.4.1, whose tools refuse metadata: the
// test server with --like-0.4.1 answers as that release did. And against a
// daemon of this build, which keeps the marks.
import { afterAll, beforeAll, expect, spyOn, test } from "bun:test";
import { join } from "node:path";

import { Sandbox, Snapshot, Toolkit } from "../src/index.ts";
import { startServer, type TestServer } from "./server.ts";

let old: TestServer;
let current: TestServer;

beforeAll(async () => {
  old = await startServer(undefined, ["--like-0.4.1"]);
  current = await startServer();
});

afterAll(() => {
  old.stop();
  current.stop();
});

test("a toolkit works on a daemon of 0.4.1 and keeps to its own", async () => {
  const at = { url: old.url, apiKey: old.key };
  const warn = spyOn(console, "warn").mockImplementation(() => {});
  try {
    const a = new Toolkit({ ...at, session: "agent-1", maxGPUs: 1 });
    expect((await a.runTool("sandbox_write_file", { path: join(old.dir, "old.txt"), content: "x" })).isError).toBe(false);
    const theirs = ((await a.runTool("sandbox_create", { gpu: 1 })).data as { id: string }).id;
    const snap = ((await a.runTool("sandbox_snapshot", { sandbox_id: theirs })).data as { snapshot_id: string }).snapshot_id;
    expect((await a.runTool("sandbox_create", { snapshot: snap })).isError).toBe(false);
    expect((await a.runTool("sandbox_fork", { sandbox_id: theirs, gpu: 0 })).isError).toBe(false);
    const over = await a.runTool("sandbox_create", { gpu: 1 });
    expect([over.code, over.text.includes("at most 1 GPU at once")]).toEqual(["limit_reached", true]);
    expect(((await a.runTool("sandbox_list")).data as { sandboxes: unknown[] }).sandboxes.length).toBe(4);
    expect((await Sandbox.list(at)).map((s) => s.metadata)).toEqual([{}, {}, {}, {}]);

    const b = new Toolkit(at);
    expect((await b.runTool("sandbox_list")).text).toBe("This session has no sandboxes.");
    expect((await b.runTool("sandbox_kill", { sandbox_id: theirs })).code).toBe("sandbox_not_found");
    expect((await b.runTool("sandbox_create", { snapshot: snap })).code).toBe("snapshot_not_found");
    expect((await a.runTool("sandbox_kill", { sandbox_id: theirs })).isError).toBe(false);
    // A later toolkit could not find them, so they go with this one.
    await a.close();
    await b.close();
    expect(warn).toHaveBeenCalledTimes(1);
    for (const say of ["agent-1", "0.4.2 or later"]) expect(String(warn.mock.calls[0]![0])).toContain(say);
    expect(await Sandbox.list(at)).toEqual([]);
    for (const s of await Snapshot.list(at)) await s.delete();
  } finally {
    warn.mockRestore();
  }
});

test("on a daemon of this build the mark is put and nothing is said", async () => {
  const at = { url: current.url, apiKey: current.key };
  const warn = spyOn(console, "warn").mockImplementation(() => {});
  try {
    const k = new Toolkit({ ...at, session: "agent-3", keep: false });
    await k.runTool("sandbox_exec", { command: "true" });
    const made = ((await k.runTool("sandbox_create", {})).data as { id: string }).id;
    const own = k.sandboxes.find((id) => id !== made)!;
    expect((await (await Sandbox.connect(own, at)).info()).metadata).toEqual({ "boxfork.session": "agent-3", "boxfork.session_sandbox": "true" });
    expect((await (await Sandbox.connect(made, at)).info()).metadata).toEqual({ "boxfork.session": "agent-3" });
    await k.close();
    expect(warn).not.toHaveBeenCalled();
    expect(await Sandbox.list(at)).toEqual([]);
  } finally {
    warn.mockRestore();
  }
});
