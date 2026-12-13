// Tests of the port bridge, Sandbox.forward and Sandbox.openPort, against the
// test server. The cases are those of TestPorts of the Python SDK.
import { afterAll, afterEach, beforeAll, describe, expect, test } from "bun:test";

import { APIError, BoxforkError, BridgeCut, NotFound, PortStream, Sandbox } from "../src/index.ts";
import {
  aPartThenAReset, aPartThenSilence, answerThenEndItsSide, Client, countsWhatItGot, echo, page, PART, type Program, program,
  readAllThenAnswer, type Serve, silent,
} from "./programs.ts";
import { rejects, startServer, type TestServer, until, useServer } from "./server.ts";

let server: TestServer;
const programs: Program[] = [];

beforeAll(async () => {
  server = await startServer();
  useServer(server);
});

afterAll(() => server.stop());

afterEach(async () => {
  useServer(server);
  for (const p of programs.splice(0)) p.stop();
  for (const info of await Sandbox.list()) await (await Sandbox.connect(info.id)).kill();
});

function inTheSandbox(serve: Serve, port = 0): Program {
  const p = program(serve, port);
  programs.push(p);
  return p;
}

/** A port of this machine that nothing listens on now, for a test that binds it itself. */
function freePort(): number {
  const p = program(silent);
  p.stop();
  return p.port;
}

/** A port that nothing listens on in practice: a port under 1024 needs root on Linux, and no usual service uses port 1. */
const CLOSED_PORT = 1;

/** What a port sends up to the end of its stream, with a bound, so that a bridge that never ends fails the test by name. */
async function answerOf(stream: PortStream, seconds = 20): Promise<string> {
  const pieces: Uint8Array[] = [];
  const reading = (async () => {
    for (;;) {
      const piece = await stream.recv();
      if (!piece.length) return;
      pieces.push(piece);
    }
  })();
  const late = new Promise<never>((_, no) => setTimeout(() => no(new Error(`the port of the sandbox sent no end of its answer in ${seconds} s`)), seconds * 1000).unref());
  await Promise.race([reading, late]);
  return new TextDecoder().decode(Buffer.concat(pieces));
}

async function recvAtLeast(stream: PortStream, n: number): Promise<string> {
  let got = "";
  while (got.length < n) {
    const piece = await stream.recv();
    expect(piece.length).toBeGreaterThan(0);
    got += new TextDecoder().decode(piece);
  }
  return got;
}

/** How a local connection ends, with a bound. */
async function endOf(client: Client, seconds = 20): Promise<{ data: string; how: string }> {
  const late = new Promise<never>((_, no) => setTimeout(() => no(new Error(`the forward sent no end of the answer in ${seconds} s; it sent ${JSON.stringify(client.got)}`)), seconds * 1000).unref());
  const heard = await Promise.race([client.done, late]);
  return { data: new TextDecoder().decode(heard.data), how: heard.how };
}

describe("forward", () => {
  test("a forward gives a local port to a port of the sandbox", async () => {
    const web = inTheSandbox(page);
    const sbx = await Sandbox.create();
    let address: { host: string; port: number };
    {
      await using f = await sbx.forward(web.port);
      expect(f.address.host).toBe("127.0.0.1");
      expect(f.address.port).not.toBe(0);
      expect(f.url).toBe(`http://127.0.0.1:${f.address.port}`);
      expect([f.port, f.sandboxId]).toEqual([web.port, sbx.id]);
      expect(await (await fetch(f.url + "/reset")).text()).toBe("hello from the sandbox");
      // A second request opens a bridge of its own.
      expect(await (await fetch(f.url + "/step")).text()).toBe("hello from the sandbox");
      expect(f.lastError).toBeUndefined();
      // The local port is the listener's: a caller cannot point the address at another one.
      expect(() => ((f as { localPort: number }).localPort = 1)).toThrow(TypeError);
      expect(f.localPort).toBe(f.address.port);
      address = f.address;
    }
    // The forward is closed, so the local port is gone with it.
    await expect(Client.connect(address.port)).rejects.toThrow();
  });

  test("lastError says what happened to the last connection", async () => {
    // A connection that gets its bridge clears it, so a failure that is over
    // does not read as one that is now.
    const port = freePort();
    const sbx = await Sandbox.create();
    await using f = await sbx.forward(port);
    // Nothing listens on the port yet, so this connection gets no bridge.
    const first = await Client.connect(f.localPort);
    expect((await endOf(first)).data).toBe("");
    await until(() => f.lastError !== undefined, "lastError");
    expect(f.lastError).toBeInstanceOf(APIError);
    expect((f.lastError as APIError).code).toBe("port_closed");
    // The program starts, and the next connection gets a bridge.
    inTheSandbox(page, port);
    expect(await (await fetch(f.url + "/page")).text()).toBe("hello from the sandbox");
    expect(f.lastError).toBeUndefined();
  });

  test("a forward closes while a local connection is open", async () => {
    // A keep-alive client and a WebSocket hold their connection open. The
    // close must end those connections and come back, and not wait for the
    // program in the sandbox to close its side: a WebSocket never does.
    const answers = inTheSandbox(echo);
    const quiet = inTheSandbox(silent);
    const sbx = await Sandbox.create();
    const keptAlive = await sbx.forward(answers.port);
    const silentOne = await sbx.forward(quiet.port);
    const kept = await Client.connect(keptAlive.localPort);
    await kept.send("ping");
    await until(() => kept.got === "ping", "the echo");
    await Client.connect(silentOne.localPort);
    for (const f of [keptAlive, silentOne]) {
      const began = performance.now();
      await f.close();
      expect(performance.now() - began).toBeLessThan(5000);
    }
  });

  test("closing a forward ends the connections that are open", async () => {
    const answers = inTheSandbox(echo);
    const sbx = await Sandbox.create();
    const f = await sbx.forward(answers.port);
    const client = await Client.connect(f.localPort);
    // The answer says that the bridge carries this connection, so the close is what has to end it.
    await client.send("ping");
    await until(() => client.got === "ping", "the echo");
    const began = performance.now();
    await f.close();
    expect(performance.now() - began).toBeLessThan(5000);
    const heard = await endOf(client, 5);
    expect(["end", "reset"]).toContain(heard.how);
    expect(heard.data).toBe("ping"); // and nothing after the close
  });

  test("a forward takes the local port it is given", async () => {
    const answers = inTheSandbox(echo);
    const want = freePort();
    const sbx = await Sandbox.create();
    await using f = await sbx.forward(answers.port, { localPort: want });
    expect(f.address).toEqual({ host: "127.0.0.1", port: want });
    const client = await Client.connect(want);
    await client.send("ping");
    await until(() => client.got === "ping", "the echo");
    client.close();
  });

  test("a forward reads away what a client sends after the answer", async () => {
    // A close while input is unread is a reset on the other side, which drops
    // the last of an answer the client has not read yet, and a forward that
    // stopped reading would leave the client waiting in its write.
    const answer = new TextEncoder().encode("abcdefgh".repeat(2000));
    const port = inTheSandbox(answerThenEndItsSide(answer)).port;
    const sbx = await Sandbox.create();
    await using f = await sbx.forward(port);
    const client = await Client.connect(f.localPort);
    // More than the connection holds, so a forward that stops reading leaves this waiting.
    const sending = client.send(new Uint8Array(8 << 20)).then(() => client.endInput());
    expect((await endOf(client, 30)).data).toBe(new TextDecoder().decode(answer));
    await Promise.race([sending, new Promise((_, no) => setTimeout(() => no(new Error("the client could not send after the port closed its side: the forward stopped reading")), 20_000).unref())]);
  });

  test("a forward of a port with nothing on it says why", async () => {
    const sbx = await Sandbox.create();
    await using f = await sbx.forward(CLOSED_PORT);
    const client = await Client.connect(f.localPort);
    expect((await endOf(client)).data).toBe("");
    await until(() => f.lastError !== undefined, "lastError");
    expect((f.lastError as APIError).code).toBe("port_closed");
  });

  test("a forward passes on a bridge that the sandbox ended", async () => {
    // The local client gets a reset, and not the end of its stream, so it
    // does not read a part of an answer as the whole.
    const held = inTheSandbox(aPartThenSilence);
    const sbx = await Sandbox.create();
    await using f = await sbx.forward(held.port);
    const client = await Client.connect(f.localPort);
    await until(() => client.got === PART, "the part");
    await sbx.kill();
    expect((await endOf(client)).how).toBe("reset");
    await until(() => f.lastError !== undefined, "lastError");
    expect(f.lastError).toBeInstanceOf(BridgeCut);
  });
});

describe("openPort", () => {
  test("one open connection to a port of the sandbox", async () => {
    const answers = inTheSandbox(echo);
    const sbx = await Sandbox.create();
    await using stream = await sbx.openPort(answers.port);
    await stream.sendAll("0123456789");
    expect(await recvAtLeast(stream, 10)).toBe("0123456789");
    expect(stream.raw).toBeDefined();
  });

  test("the end of the input leaves the answer of the port", async () => {
    const port = inTheSandbox(readAllThenAnswer).port;
    const sbx = await Sandbox.create();
    await using stream = await sbx.openPort(port);
    await stream.sendAll(new TextEncoder().encode("0123456789"));
    stream.endInput();
    expect(await answerOf(stream)).toBe("read 10 bytes");
  });

  test("closing a bridge loses no byte that sendAll took", async () => {
    const size = 4 << 20;
    const got: number[] = [];
    const port = inTheSandbox(countsWhatItGot(got)).port;
    const sbx = await Sandbox.create();
    const stream = await sbx.openPort(port);
    await stream.sendAll(new Uint8Array(size));
    await stream.close();
    await until(() => got.length > 0, "the count of the program");
    expect(got).toEqual([size]);
  });

  test("a close that cannot know that the program has the bytes says so", async () => {
    // The program holds its side open after the end of its input, so nothing
    // says that the byte reached it.
    const held = inTheSandbox(aPartThenSilence);
    const sbx = await Sandbox.create();
    const stream = await sbx.openPort(held.port);
    await stream.sendAll("x");
    const e = await rejects(stream.close(), BoxforkError);
    expect(e.message).toContain("bytes that were still on their way can be lost");
  });

  test("a bridge cut while close waits is BridgeCut", async () => {
    const held = inTheSandbox(aPartThenSilence);
    const sbx = await Sandbox.create();
    const stream = await sbx.openPort(held.port);
    await stream.sendAll("x");
    const closing = rejects(stream.close(), BridgeCut);
    await sbx.kill();
    const cut = await closing;
    expect(cut.message).toContain("bytes that sendAll took can be lost");
  });

  test("a bridge that the sandbox ended is an error and not an end", async () => {
    // The end of a stream is what a program that closed its side gives, so a
    // bridge that the sandbox ended must not look like one.
    const held = inTheSandbox(aPartThenSilence);
    const sbx = await Sandbox.create();
    await using stream = await sbx.openPort(held.port);
    expect(await recvAtLeast(stream, PART.length)).toBe(PART);
    await sbx.kill();
    const cut = await rejects(answerOf(stream), BridgeCut);
    expect(cut.message).toContain("not a whole answer");
  });

  test("the end of a bridge reaches the client at once", async () => {
    // A trainer reads an answer to the end of a stream for each step it takes.
    const web = inTheSandbox(page);
    const sbx = await Sandbox.create();
    await using stream = await sbx.openPort(web.port);
    // No end of the input: the daemon goes on reading this client while it ends its own side.
    await stream.sendAll("GET /page HTTP/1.0\r\n\r\n");
    const began = performance.now();
    expect(await answerOf(stream)).toContain("hello from the sandbox");
    expect(performance.now() - began).toBeLessThan(5000);
  });

  test("a program that resets its connection is not an ordinary end", async () => {
    const crashes = inTheSandbox(aPartThenAReset);
    const sbx = await Sandbox.create();
    await using stream = await sbx.openPort(crashes.port);
    expect(await recvAtLeast(stream, PART.length)).toBe(PART);
    await stream.sendAll("x"); // the program resets on this
    await rejects(answerOf(stream), BridgeCut);
  });

  test("nothing goes to the port after the input ended", async () => {
    const answers = inTheSandbox(echo);
    const sbx = await Sandbox.create();
    await using stream = await sbx.openPort(answers.port);
    stream.endInput();
    const e = await rejects(stream.sendAll("too late"), BoxforkError);
    expect(e.message).toContain("the input of this bridge ended");
  });

  test("a port with nothing on it is an error with a code", async () => {
    const sbx = await Sandbox.create();
    const e = await rejects(sbx.openPort(CLOSED_PORT), APIError);
    expect(e.code).toBe("port_closed");
    expect(e.message).toContain(`port ${CLOSED_PORT}`);
  });

  test("a port that is not a port is refused before any request", async () => {
    const sbx = await Sandbox.create();
    for (const port of [0, -1, 65536, "8000", 8000.5, true, null]) {
      await rejects(sbx.openPort(port as number), BoxforkError);
      await rejects(sbx.forward(port as number), BoxforkError);
    }
    for (const local of [-1, 65536, "8080"]) {
      await rejects(sbx.forward(8000, { localPort: local as number }), BoxforkError);
    }
  });

  test("a bridge to a sandbox that is gone says so", async () => {
    const sbx = await Sandbox.create();
    await sbx.kill();
    await rejects(sbx.openPort(8000), NotFound);
  });

  test("many connections to one port work at once", async () => {
    // A trainer opens one for each environment it drives.
    const answers = inTheSandbox(echo);
    const sbx = await Sandbox.create();
    const streams = await Promise.all(Array.from({ length: 16 }, () => sbx.openPort(answers.port)));
    try {
      await Promise.all(streams.map((s, i) => s.sendAll(`stream-${String(i).padStart(2, "0")}`)));
      for (const [i, s] of streams.entries()) expect(await recvAtLeast(s, 9)).toBe(`stream-${String(i).padStart(2, "0")}`);
    } finally {
      await Promise.all(streams.map((s) => s.close()));
    }
  });
});
