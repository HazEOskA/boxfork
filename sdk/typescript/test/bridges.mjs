// The client side of the port bridge in a program of its own, so that it runs
// under Node as well as under Bun, and with a certificate that the runtime
// trusts from its start (NODE_EXTRA_CA_CERTS). The programs on the ports are
// in the test that starts this one.
//
//   node bridges.mjs SDK PORTS-AS-JSON
//
// BOXFORK_URL and BOXFORK_API_KEY name the daemon. It prints one line of JSON:
// for each check, what the client saw.
import net from "node:net";

const sdk = await import(process.argv[2]);
const ports = JSON.parse(process.argv[3]);
const PART = "part of an answer";
const decode = (bytes) => new TextDecoder().decode(bytes);

async function answerOf(stream) {
  const pieces = [];
  for (;;) {
    const piece = await stream.recv();
    if (!piece.length) return decode(Buffer.concat(pieces));
    pieces.push(piece);
  }
}

async function recvAtLeast(stream, n) {
  let got = "";
  while (got.length < n) got += decode(await stream.recv());
  return got;
}

const failure = (e) => ({ kind: e?.constructor?.name, message: String(e?.message ?? e) });

/** A local client of a forward that tells a reset from an end: node:net under Node, a socket of Bun under Bun. */
function localClient(port) {
  let got = "";
  let finish;
  const done = new Promise((ok) => (finish = ok));
  if (process.versions.bun) {
    const sock = Bun.connect({
      hostname: "127.0.0.1", port, allowHalfOpen: true,
      socket: {
        data: (_s, d) => (got += decode(d)),
        end: () => finish("end"),
        close: (_s, e) => finish(e ? (e.code === "ECONNRESET" ? "reset" : "error") : "end"),
        error: (_s, e) => finish(e.code === "ECONNRESET" ? "reset" : "error"),
      },
    });
    return {
      done, got: () => got,
      async sendAndEnd(bytes) {
        const s = await sock;
        let rest = bytes;
        while (rest.length) {
          const n = s.write(rest);
          rest = rest.subarray(Math.max(n, 0));
          if (rest.length) await new Promise((ok) => setTimeout(ok, 1));
        }
        s.shutdown();
      },
    };
  }
  const s = net.connect({ host: "127.0.0.1", port, allowHalfOpen: true });
  s.on("data", (d) => (got += decode(d)));
  s.on("end", () => finish("end"));
  s.on("error", (e) => finish(e.code === "ECONNRESET" ? "reset" : "error"));
  return { done, got: () => got, sendAndEnd: (bytes) => new Promise((ok) => s.end(bytes, ok)) };
}

const checks = {
  async echo(sbx) {
    const stream = await sbx.openPort(ports.echo);
    await stream.sendAll("0123456789");
    const got = await recvAtLeast(stream, 10);
    return { got, closed: await stream.close().then(() => "closed", failure) };
  },
  async endInput(sbx) {
    const stream = await sbx.openPort(ports.readAll);
    await stream.sendAll("0123456789");
    try {
      stream.endInput();
    } catch (e) {
      // Refused: the bridge is as it was, so more input still goes.
      await stream.sendAll("more");
      return { ...failure(e), closed: await stream.close().then(() => "closed", failure) };
    }
    return answerOf(stream);
  },
  async large(sbx) {
    const stream = await sbx.openPort(ports.count2);
    const piece = new Uint8Array(32 << 10);
    for (let i = 0; i < (2 << 20) / piece.length; i++) await stream.sendAll(piece);
    return answerOf(stream);
  },
  async closeKeeps() {
    // Each round kills its sandbox as soon as close() comes back, so a byte
    // that is not with the daemon then is lost. One program answers while it
    // reads, so a close with that answer unread is a reset on Linux.
    const closes = [];
    for (let round = 0; round < 3; round++) {
      for (const port of [ports.counts, ports.answers]) {
        const sbx = await sdk.Sandbox.create();
        const stream = await sbx.openPort(port);
        await stream.sendAll(new Uint8Array(4 << 20));
        closes.push(await stream.close().then(() => "closed", failure));
        await sbx.kill();
      }
    }
    return closes;
  },
  async cut() {
    const sbx = await sdk.Sandbox.create();
    const stream = await sbx.openPort(ports.held);
    await recvAtLeast(stream, PART.length);
    await sbx.kill();
    return answerOf(stream).then((got) => ({ ended: got }), failure);
  },
  async sendTakesTheReset() {
    // The system gives the reset of a connection to the first call after it,
    // and the reads after that get an end of the stream. The client reads
    // nothing until its send failed, so the send takes the reset of the kill.
    const rounds = Number(process.env.ROUNDS || 2);
    const ends = [];
    for (let round = 0; round < rounds; round++) {
      const sbx = await sdk.Sandbox.create();
      const stream = await sbx.openPort(ports.bigPart);
      const piece = new Uint8Array(64 << 10);
      const sender = (async () => {
        try {
          for (;;) await stream.sendAll(piece);
        } catch (e) {
          return failure(e);
        }
      })();
      await new Promise((ok) => setTimeout(ok, 300));
      await sbx.kill();
      await sender;
      ends.push(await answerOf(stream).then(() => "an ordinary end", (e) => e?.constructor?.name));
      await stream.close().catch(() => {});
    }
    return ends;
  },
  async reset(sbx) {
    const stream = await sbx.openPort(ports.resets);
    await recvAtLeast(stream, PART.length);
    await stream.sendAll("x");
    return answerOf(stream).then((got) => ({ ended: got }), failure);
  },
  async forwardEvery(sbx) {
    const f = await sbx.forward(ports.count8);
    const client = localClient(f.localPort);
    await client.sendAndEnd(new Uint8Array(8 << 20));
    const how = await client.done;
    await f.close();
    return { how, got: client.got(), lastError: f.lastError ? failure(f.lastError) : null };
  },
  async forwardCut() {
    const sbx = await sdk.Sandbox.create();
    const f = await sbx.forward(ports.held);
    const client = localClient(f.localPort);
    while (client.got().length < PART.length) await new Promise((ok) => setTimeout(ok, 10));
    await sbx.kill();
    const how = await client.done;
    while (!f.lastError) await new Promise((ok) => setTimeout(ok, 10));
    await f.close();
    return { how, lastError: failure(f.lastError) };
  },
};

const out = {};
const sbx = await sdk.Sandbox.create();
for (const [name, check] of Object.entries(checks)) {
  try {
    out[name] = await check(sbx);
  } catch (e) {
    out[name] = { failed: failure(e) };
  }
}
await sbx.kill();
console.log(JSON.stringify(out));
process.exit(0);
