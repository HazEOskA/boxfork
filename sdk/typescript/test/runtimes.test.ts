// The port bridge under each runtime and over HTTPS. A bridge is a socket of
// the runtime and not a fetch, and Node and Bun have sockets of their own, so
// the client side runs in a program of its own (bridges.mjs): under Node with
// the SDK that tsc builds, and under Bun. The cases are those of TestPorts of
// the Python SDK over HTTPS.
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { spawn, spawnSync } from "node:child_process";
import { join } from "node:path";

import {
  aBigPartThenReadsAll, aPartThenAReset, aPartThenSilence, countsWhatItGot, countsWhileItAnswers, countThisManyThenAnswer, echo, type Program, program, readAllThenAnswer,
} from "./programs.ts";
import { startServer, type TestServer, until } from "./server.ts";

let plain: TestServer;
let secure: TestServer;
let cert = "";
let built = "";
const programs: Program[] = [];
const counted: number[] = [];
let ports: Record<string, number> = {};

beforeAll(async () => {
  plain = await startServer();
  cert = join(plain.dir, "cert.pem");
  const key = join(plain.dir, "key.pem");
  // A certificate for 127.0.0.1, as the Python tests make one.
  const made = spawnSync("openssl", ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout", key, "-out", cert, "-days", "1",
    "-subj", "/CN=localhost", "-addext", "subjectAltName=DNS:localhost,IP:127.0.0.1"]);
  expect(made.status).toBe(0);
  secure = await startServer({ cert, key });
  built = join(plain.dir, "built-sdk");
  const tsc = spawnSync(process.execPath, ["x", "tsc", "-p", join(import.meta.dir, "..", "tsconfig.json"), "--outDir", built], { cwd: join(import.meta.dir, "..") });
  expect(tsc.status).toBe(0);
  const start = (name: string, serve: Parameters<typeof program>[0]) => {
    const p = program(serve);
    programs.push(p);
    ports[name] = p.port;
  };
  ports = {};
  start("echo", echo);
  start("readAll", readAllThenAnswer);
  start("count2", countThisManyThenAnswer(2 << 20));
  start("count8", countThisManyThenAnswer(8 << 20));
  start("counts", countsWhatItGot(counted));
  start("answers", countsWhileItAnswers(counted));
  start("held", aPartThenSilence);
  start("resets", aPartThenAReset);
  start("bigPart", aBigPartThenReadsAll);
}, 120_000);

afterAll(() => {
  for (const p of programs) p.stop();
  plain.stop();
  secure.stop();
});

async function inItsOwnProgram(runtime: "node" | "bun", server: TestServer): Promise<Record<string, any>> {
  const sdk = runtime === "bun" ? join(import.meta.dir, "..", "src", "index.ts") : join(built, "index.js");
  const env = { ...process.env, BOXFORK_URL: server.url, BOXFORK_API_KEY: server.key, NODE_EXTRA_CA_CERTS: cert };
  const child = spawn(runtime === "bun" ? process.execPath : "node", [join(import.meta.dir, "bridges.mjs"), sdk, JSON.stringify(ports)], { env });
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

/** The kind of error that close() threw, or "closed". */
const kindOf = (c: string | { kind: string }) => (typeof c === "string" ? c : c.kind);

describe("the port bridge", () => {
  for (const [runtime, over] of [["node", "http"], ["node", "https"], ["bun", "http"], ["bun", "https"]] as const) {
    test(`under ${runtime} over ${over}`, async () => {
      counted.length = 0;
      const bunTLS = runtime === "bun" && over === "https";
      const seen = await inItsOwnProgram(runtime, over === "https" ? secure : plain);
      expect(seen.echo.got).toBe("0123456789");
      if (bunTLS) {
        // Bun has no end of a write side under TLS: refused with what to do, and the bridge stays as it was.
        expect([seen.endInput.kind, seen.endInput.message.includes("not available over HTTPS under Bun")]).toEqual(["BoxforkError", true]);
        // So close() cannot learn that the program has the bytes, and it says so.
        expect(kindOf(seen.echo.closed)).toBe("CloseNotConfirmed");
        expect(kindOf(seen.endInput.closed)).toBe("CloseNotConfirmed");
      } else {
        expect(seen.echo.closed).toBe("closed");
        // The end of the input leaves the answer of the port.
        expect(seen.endInput).toBe("read 10 bytes");
      }
      // Every byte of a large input arrives.
      expect(seen.large).toBe(`read ${2 << 20} bytes`);
      // close() loses no byte that sendAll took, and never in silence: it comes back when the
      // program has them all, or it throws. The kill after each close cuts what is still on its way.
      if (bunTLS) {
        expect(seen.closeKeeps.map(kindOf)).toEqual(Array(6).fill("CloseNotConfirmed"));
      } else {
        expect(seen.closeKeeps).toEqual(Array(6).fill("closed"));
        await until(() => counted.length === 6, "the counts of the programs");
        expect(counted).toEqual(Array(6).fill(4 << 20));
      }
      // A bridge that the sandbox ended, and a program that reset its connection, are not an end.
      expect([seen.cut.kind, seen.cut.message.includes("not a whole answer")]).toEqual(["BridgeCut", true]);
      expect(seen.reset.kind).toBe("BridgeCut");
      // A kill whose reset a send takes is a cut as well: the read after it gets an end of the stream.
      expect(seen.sendTakesTheReset).toEqual(Array(Number(process.env.ROUNDS || 2)).fill("BridgeCut"));
      // A forward carries every byte a local client sends. The program answers at the count, so it needs
      // no end of its input: under Bun over HTTPS the forward does not pass that on.
      expect(seen.forwardEvery).toEqual({ how: "end", got: `read ${8 << 20} bytes`, lastError: null });
      // A forward passes a bridge that the sandbox ended on as a reset.
      expect([seen.forwardCut.how, seen.forwardCut.lastError.kind]).toEqual(["reset", "BridgeCut"]);
    }, 120_000);
  }
});
