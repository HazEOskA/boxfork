// The test server for a file of tests: the daemon's real API on an in-memory
// engine. Its sandboxes are ordinary processes of this machine, so a port of
// this machine is a port of a sandbox, and every path a test uses is under
// the server's own temporary directory.
import { expect } from "bun:test";
import { type ChildProcessWithoutNullStreams, spawn } from "node:child_process";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { createInterface } from "node:readline";

export interface TestServer {
  url: string;
  key: string;
  dir: string;
  stop(): void;
}

/** Starts a test server. With `tls` it serves HTTPS with that certificate and key. */
export async function startServer(tls?: { cert: string; key: string }, more: string[] = []): Promise<TestServer> {
  const binary = process.env.BOXFORK_TESTSERVER || join(import.meta.dir, "..", "..", "..", "bin", "boxfork-testserver");
  const args = ["--gpus", "1", ...(tls ? ["--tls-cert", tls.cert, "--tls-key", tls.key] : []), ...more];
  const server: ChildProcessWithoutNullStreams = spawn(binary, args);
  const first = await new Promise<string>((ok) => createInterface(server.stdout).once("line", ok));
  // scripts/proof/behind-control prints the path of a file with the key,
  // and not the key itself.
  const hello = JSON.parse(first) as { url: string; key?: string; key_file?: string; dir: string };
  const key = hello.key ?? readFileSync(hello.key_file!, "utf8").trim();
  return { url: hello.url, key, dir: hello.dir, stop: () => server.stdin.end() };
}

/** Uses a server for the calls that name no address: as `BOXFORK_URL` and `BOXFORK_API_KEY`. */
export function useServer(server: TestServer): void {
  process.env.BOXFORK_URL = server.url;
  process.env.BOXFORK_API_KEY = server.key;
}

/** The error that a promise rejects with, which must be of that kind. */
export async function rejects<T extends Error>(promise: Promise<unknown>, kind: new (...args: never[]) => T): Promise<T> {
  try {
    await promise;
  } catch (e) {
    expect(e).toBeInstanceOf(kind);
    return e as T;
  }
  throw new Error(`nothing was thrown; expected ${kind.name}`);
}

/** Waits until `ready` gives true, a maximum of `seconds`, so that a test cannot wait for ever. */
export async function until(ready: () => boolean | Promise<boolean>, what: string, seconds = 30): Promise<void> {
  const deadline = performance.now() + seconds * 1000;
  while (!(await ready())) {
    if (performance.now() > deadline) throw new Error(`${what}: not so after ${seconds} s`);
    await Bun.sleep(10);
  }
}
