// A request that changes something goes to the daemon one time, under Bun
// and under Node: also when the daemon closes the connection after it took
// the request, with no answer. The fetch of Bun sends a request again when a
// connection that it kept closes so, and a command then runs two times.
// The calls run in a program of their own (once.mjs), as the runtimes keep
// their connections for a whole program.
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { spawn, spawnSync } from "node:child_process";
import { mkdtempSync, writeFileSync } from "node:fs";
import { type AddressInfo, createServer, type Server } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";

const SOME_KEY = "abx_some_key_0000000000000";
let dir = "";
let built = "";

beforeAll(() => {
  dir = mkdtempSync(join(tmpdir(), "boxfork-once-"));
  writeFileSync(join(dir, "local.txt"), "a file to upload");
  built = join(dir, "built-sdk");
  const tsc = spawnSync(process.execPath, ["x", "tsc", "-p", join(import.meta.dir, "..", "tsconfig.json"), "--outDir", built], { cwd: join(import.meta.dir, "..") });
  expect(tsc.status).toBe(0);
}, 120_000);

/** A request as the daemon got it: the method, the path without its query, and the number of its connection. */
interface Heard {
  method: string;
  path: string;
  connection: number;
}

/**
 * A stand-in daemon. It answers a GET and keeps the connection. It records
 * every other request and then closes the connection with no answer, as a
 * daemon that took a command and lost the connection before its answer.
 */
class FakeDaemon {
  readonly heard: Heard[] = [];
  url = "";
  private server: Server;
  private connections = 0;

  constructor() {
    this.server = createServer((socket) => {
      const connection = ++this.connections;
      let buf = Buffer.alloc(0);
      socket.on("error", () => {});
      socket.on("data", (data) => {
        buf = Buffer.concat([buf, data]);
        for (;;) {
          const end = buf.indexOf("\r\n\r\n");
          if (end < 0) return;
          const head = buf.subarray(0, end).toString("latin1");
          let rest = buf.subarray(end + 4);
          const length = /^content-length: *(\d+)/im.exec(head);
          if (length) {
            if (rest.length < Number(length[1])) return;
            rest = rest.subarray(Number(length[1]));
          } else if (/^transfer-encoding: *chunked/im.test(head)) {
            const last = rest.indexOf("0\r\n\r\n");
            if (last < 0) return;
            rest = rest.subarray(last + 5);
          }
          buf = rest;
          const [method = "", target = ""] = head.split(" ");
          const path = target.split("?")[0]!;
          this.heard.push({ method, path, connection });
          const answer = method === "GET" ? this.answer(path) : undefined;
          if (answer === undefined) {
            socket.destroy();
            return;
          }
          const text = JSON.stringify(answer);
          socket.write(`HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: ${Buffer.byteLength(text)}\r\n\r\n${text}`);
        }
      });
    });
  }

  private answer(path: string): unknown {
    if (path === "/v1/sandboxes/sbx_1") {
      return { id: "sbx_1", image: "python:3.12", state: "running", isolation: "container", cpus: 1, memory_mb: 512, network: true, created_at: "2026-12-13T10:00:00Z" };
    }
    if (path === "/v1/pools") return { pools: [{ id: "pool_1", image: "python:3.12", size: 1 }] };
    return undefined;
  }

  async start(): Promise<this> {
    await new Promise<void>((ok) => this.server.listen(0, "127.0.0.1", ok));
    this.url = `http://127.0.0.1:${(this.server.address() as AddressInfo).port}`;
    return this;
  }

  close(): void {
    this.server.close();
  }
}

const daemons: FakeDaemon[] = [];
afterAll(() => {
  for (const d of daemons) d.close();
});

/** What once.mjs printed for each call, by the name of the call. A program that does not end in 30 s is stopped. */
async function inItsOwnProgram(runtime: "bun" | "node", url: string): Promise<Record<string, { ok?: true; kind?: string; message?: string }>> {
  const sdk = runtime === "bun" ? join(import.meta.dir, "..", "src", "index.ts") : join(built, "index.js");
  const env = { ...process.env, BOXFORK_URL: url, BOXFORK_API_KEY: SOME_KEY };
  const child = spawn(runtime === "bun" ? process.execPath : "node", [join(import.meta.dir, "once.mjs"), sdk, join(dir, "local.txt")], { env });
  let out = "";
  let err = "";
  child.stdout.on("data", (d) => (out += d));
  child.stderr.on("data", (d) => (err += d));
  const stop = setTimeout(() => child.kill(), 30_000);
  await new Promise((ok) => child.once("close", ok));
  clearTimeout(stop);
  if (err.trim()) throw new Error(`the ${runtime} program printed ${JSON.stringify(err)}`);
  return Object.fromEntries(out.trim().split("\n").filter(Boolean).map((line) => {
    const { name, ...rest } = JSON.parse(line);
    return [name, rest];
  }));
}

describe("a request that changes something is sent one time", () => {
  for (const runtime of ["bun", "node"] as const) {
    test(`under ${runtime}`, async () => {
      const daemon = await new FakeDaemon().start();
      daemons.push(daemon);
      const seen = await inItsOwnProgram(runtime, daemon.url);
      // Each call came to the daemon one time, on a connection that the daemon then closed.
      const changes = daemon.heard.filter((h) => h.method !== "GET").map((h) => `${h.method} ${h.path}`);
      expect(changes).toEqual([
        "POST /v1/sandboxes/sbx_1/exec",
        "POST /v1/sandboxes/sbx_1/pause",
        "PUT /v1/sandboxes/sbx_1/files",
        "PUT /v1/sandboxes/sbx_1/files",
        "PATCH /v1/pools/pool_1",
        "DELETE /v1/sandboxes/sbx_1",
      ]);
      // Its caller learns that the connection was lost, and that the daemon can have done it.
      for (const name of ["run", "pause", "write", "upload", "resize", "kill"]) {
        const got = seen[name];
        expect([name, got?.kind, got?.message?.includes("was lost before the answer came"), got?.message?.includes("can have done")])
          .toEqual([name, "DaemonUnreachable", true, true]);
      }
      // A request that changes nothing goes on the kept connection of the request before it.
      const reads = daemon.heard.filter((h) => h.method === "GET" && h.path === "/v1/sandboxes/sbx_1");
      expect(reads.length).toBe(8);
      expect(reads[1]!.connection).toBe(reads[0]!.connection);
    }, 60_000);
  }
});
