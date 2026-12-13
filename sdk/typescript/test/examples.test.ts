// Runs each TypeScript example of docs/reference/typescript-sdk.md against the
// test server, so that an example of the page cannot go stale.
//
// The test server runs each command on this machine. So three things of an
// example change before it runs, and nothing else:
//
// - `/work` and `/data` become folders of the test server's own directory.
// - Port 8000 becomes a port that this test serves with an HTTP program.
// - The line that starts a server in the sandbox goes: on this machine it
//   would start a server that outlives the test.
import { afterAll, afterEach, beforeAll, expect, test } from "bun:test";
import { spawn } from "node:child_process";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { Pool, Sandbox, Snapshot, Volume } from "../src/index.ts";
import { page, type Program, program } from "./programs.ts";
import { startServer, type TestServer, useServer } from "./server.ts";

const PAGE = join(import.meta.dir, "..", "..", "..", "docs", "reference", "typescript-sdk.md");
const SDK = join(import.meta.dir, "..", "src", "index.ts");

let server: TestServer;
let web: Program;

beforeAll(async () => {
  server = await startServer();
  useServer(server);
  web = program(page);
});

afterAll(() => {
  web.stop();
  server.stop();
});

afterEach(async () => {
  useServer(server);
  for (const pool of await Pool.list()) await pool.delete();
  for (const info of await Sandbox.list()) await (await Sandbox.connect(info.id)).kill();
  for (const snap of await Snapshot.list()) await snap.delete();
  for (const volume of await Volume.list()) await volume.delete();
});

/** Each block of TypeScript of the page, with the line where it starts. */
function examples(): [number, string][] {
  const out: [number, string][] = [];
  const lines = readFileSync(PAGE, "utf8").split("\n");
  for (let i = 0; i < lines.length; i++) {
    if (lines[i]!.trim() !== "```ts") continue;
    const start = i + 1;
    const body: string[] = [];
    while (lines[++i]!.trim() !== "```") body.push(lines[i]!);
    out.push([start, body.join("\n")]);
  }
  return out;
}

test("the page has its examples", () => {
  expect(examples().length).toBeGreaterThan(15);
});

for (const [line, code] of examples()) {
  test(`the example at line ${line} of typescript-sdk.md runs`, async () => {
    const dir = join(server.dir, `example-${line}`);
    mkdirSync(join(dir, "work"), { recursive: true });
    const runnable = code
      .split("\n")
      .filter((l) => !l.includes("http.server"))
      .join("\n")
      .replaceAll("/work", join(dir, "work"))
      .replaceAll("/data", join(dir, "data"))
      .replaceAll("8000", String(web.port))
      .replaceAll('from "boxfork"', `from ${JSON.stringify(SDK)}`);
    const file = join(dir, "example.ts");
    writeFileSync(file, runnable);
    // Not spawnSync: the HTTP program on the port of the example runs in this process.
    const child = spawn(process.execPath, [file], { cwd: dir, env: { ...process.env, BOXFORK_URL: server.url, BOXFORK_API_KEY: server.key }, timeout: 60_000 });
    let said = "";
    child.stdout.on("data", (d) => (said += d));
    child.stderr.on("data", (d) => (said += d));
    const status = await new Promise<number | null>((ok) => child.once("close", ok));
    expect([status, status === 0 ? "" : said]).toEqual([0, ""]);
  }, 70_000);
}
