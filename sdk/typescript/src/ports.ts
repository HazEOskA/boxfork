// A port bridge: a connection to a TCP port of a sandbox, through the daemon.
//
// The daemon answers 101 and the connection then carries the bytes of that
// port in both directions, with nothing of the bridge itself in them. The
// way a bridge ends is the one thing it says besides those bytes: an
// ordinary end is a whole answer, and a reset is a bridge that did not end
// on its own.
//
// Bun's node:net reads a reset as an ordinary end, loses the answer that
// follows a client's end of its input, and sends no reset (measured on Bun
// 1.3.11). So under Bun a connection is a socket of Bun.connect and
// Bun.listen, and under every other runtime one of node:net and node:tls.
// `Wire` is what the rest of this file sees of either.
import { Buffer } from "node:buffer";
import * as net from "node:net";
import * as tls from "node:tls";

import { BoxforkError, BridgeCut, CloseNotConfirmed, DaemonUnreachable, fromResponse } from "./errors.js";
import { type Connection, sandboxPath, trimSlashes } from "./http.js";

/** The bytes of a port that a forward carries at one time, and that `recv` gives at most by default. */
const PIECE = 1 << 16;

/** The most of the head of an answer that a client reads. */
const MAX_HEAD = 16 << 10;

/**
 * How long a forward reads away what a local client still sends, once the
 * program in the sandbox closed its side, in milliseconds. A close while
 * input is unread is a reset on the other side, and a reset drops the last of
 * the answer.
 */
const FORWARD_LINGER = 10_000;

/** How long `close()` of a bridge waits for the program in the sandbox to close its side, in milliseconds. */
const CLOSE_LINGER = 2_000;

const BRIDGE_CUT =
  "the connection to the port of the sandbox ended before the program in the sandbox closed its side, " +
  "so what was read is not a whole answer: the sandbox was killed or reset, it reached its timeout, the daemon or a control service on the way stopped, " +
  "or, on Kubernetes, this client took no bytes for 45 seconds";

const CLOSE_CUT =
  "the connection to the port of the sandbox ended before the program in the sandbox closed its side, " +
  "so bytes that sendAll took can be lost: the sandbox was killed or reset, it reached its timeout, the daemon or a control service on the way stopped, " +
  "or the program reset its connection";

const CLOSE_NOT_KNOWN =
  `the program in the sandbox did not close its side of the connection in ${CLOSE_LINGER / 1000} seconds after the end of its input, ` +
  "so it is not known that every byte that sendAll took reached it, and bytes that were still on their way can be lost. " +
  "The connection is closed. To know that the program has every byte, call endInput() and read the answer to its end with recv()";

const CLOSE_NOT_KNOWN_BUN_TLS =
  "under Bun over HTTPS close() cannot know that every byte that sendAll took reached the program in the sandbox: " +
  "Bun cannot end the write side of a connection under TLS and go on reading it, and its close of such a connection " +
  "drops the bytes still on their way when the program sends while it reads. The connection is closed. " +
  "Read the answer to its end before close(), so that the program closes its side first, or use Node or an http:// daemon";

/** Why a socket of Bun counts as cut when a write of it took nothing: see BunWire.flush. */
const WRITE_STOPPED = "the connection took no more bytes after the other side ended it: it was reset";

const onBun = Boolean((process.versions as Record<string, string | undefined>).bun);

/**
 * One connection, of either runtime. It reads only while a piece is wanted:
 * what arrives waits in `pieces`, and the socket pauses while it does.
 */
abstract class Wire {
  private pieces: Uint8Array[] = [];
  private end?: { cut?: Error };
  private waiting?: () => void;
  /** Set by `dropUntilEnd`: what arrives is read and dropped. */
  private dropping = false;
  private endSeen!: () => void;
  private readonly whenEnded = new Promise<void>((ok) => (this.endSeen = ok));

  /** The socket of the runtime. */
  abstract readonly raw: unknown;
  /** Whether `endWrite` ends the write side and leaves the read side: false for TLS under Bun. */
  abstract readonly canEndWrite: boolean;
  /** Sends bytes. It comes back when the runtime took them. */
  abstract write(data: Uint8Array): Promise<void>;
  /** Ends the write side: the other side reads the end of its input and can still answer. */
  abstract endWrite(): void;
  /** Ends the connection after what was written. It comes back when that is out, or after `CLOSE_LINGER`. */
  abstract close(): Promise<void>;
  /** Ends the connection with a reset, and drops what is still to send. */
  abstract reset(): void;
  protected abstract pauseReading(): void;
  protected abstract resumeReading(): void;

  /** For the runtime: bytes arrived. */
  protected got(data: Uint8Array): void {
    if (this.dropping) return;
    this.pieces.push(data);
    this.pauseReading();
    this.wake();
  }

  /** For the runtime: the other side ended, with `cut` for a reset or an error. */
  protected ended(cut?: Error): void {
    if (this.end) return;
    this.end = { cut };
    this.endSeen();
    this.wake();
  }

  /**
   * Drops what the other side sends from now on, and waits for it to end the
   * connection, a maximum of `CLOSE_LINGER`. It reads all the time it waits:
   * on Linux a close while input is unread is a reset, and a reset drops the
   * bytes that the system did not send yet. What comes back is the end, or
   * undefined when the other side did not end in that time.
   */
  async dropUntilEnd(): Promise<{ cut?: Error } | undefined> {
    this.dropping = true;
    this.pieces = [];
    this.resumeReading();
    await bounded(this.whenEnded);
    return this.end;
  }

  /** Whether the other side ended the connection. */
  get over(): boolean {
    return this.end !== undefined;
  }

  /** Puts bytes back in front of what arrived, for the bytes read past the head of an answer. */
  unread(data: Uint8Array): void {
    if (data.length) this.pieces.unshift(data);
  }

  /** The next piece of what the other side sent; undefined at an ordinary end. A reset throws its error. */
  async read(): Promise<Uint8Array | undefined> {
    for (;;) {
      const piece = this.pieces.shift();
      if (piece) {
        if (!this.pieces.length && !this.end) this.resumeReading();
        return piece;
      }
      if (this.end) {
        if (this.end.cut) throw this.end.cut;
        return undefined;
      }
      this.resumeReading();
      await new Promise<void>((ok) => (this.waiting = ok));
    }
  }

  private wake(): void {
    const waiting = this.waiting;
    this.waiting = undefined;
    waiting?.();
  }
}

function bounded(work: Promise<unknown>): Promise<void> {
  return new Promise((ok) => {
    const timer = setTimeout(ok, CLOSE_LINGER);
    work.then(() => {}, () => {}).finally(() => {
      clearTimeout(timer);
      ok();
    });
  });
}

/** A connection of node:net or node:tls. */
class NodeWire extends Wire {
  readonly canEndWrite = true;

  constructor(readonly raw: net.Socket) {
    super();
    raw.on("data", (data: Buffer) => this.got(new Uint8Array(data.buffer, data.byteOffset, data.byteLength)));
    raw.on("end", () => this.ended());
    raw.on("error", (e) => this.ended(e));
    raw.on("close", () => this.ended());
  }

  write(data: Uint8Array): Promise<void> {
    return new Promise((ok, no) => {
      if (this.raw.destroyed || this.raw.writableEnded) return no(new BoxforkError("the connection is closed"));
      this.raw.write(data, (e) => (e ? no(e) : ok()));
    });
  }

  endWrite(): void {
    if (!this.raw.destroyed) this.raw.end();
  }

  close(): Promise<void> {
    if (this.raw.destroyed) return Promise.resolve();
    // end() sends what is held first; the socket goes once that is out.
    const done = new Promise<void>((ok) => {
      this.raw.once("close", () => ok());
      if (this.raw.writableFinished) this.raw.destroy();
      else this.raw.end(() => this.raw.destroy());
    });
    return bounded(done).finally(() => this.raw.destroy());
  }

  reset(): void {
    if (this.raw.destroyed) return;
    if (this.raw instanceof tls.TLSSocket) this.raw.destroy();
    else this.raw.resetAndDestroy();
  }

  protected pauseReading(): void {
    this.raw.pause();
  }

  protected resumeReading(): void {
    this.raw.resume();
  }
}

/* The part of a socket of Bun that this file uses. */
interface BunSocket {
  write(data: Uint8Array): number;
  shutdown(halfClose?: boolean): void;
  end(): void;
  terminate(): void;
  pause(): void;
  resume(): void;
  readonly readyState: number;
  data: unknown;
}
interface BunHandlers {
  open?(socket: BunSocket): void;
  data(socket: BunSocket, data: Uint8Array): void;
  drain(socket: BunSocket): void;
  end(socket: BunSocket): void;
  close(socket: BunSocket, error?: Error): void;
  error(socket: BunSocket, error: Error): void;
  connectError?(socket: BunSocket, error: Error): void;
}
interface BunAPI {
  connect(options: { hostname: string; port: number; tls?: boolean | { serverName?: string }; allowHalfOpen: boolean; socket: BunHandlers }): Promise<BunSocket>;
  listen(options: { hostname: string; port: number; allowHalfOpen: boolean; socket: BunHandlers }): { port: number; stop(closeActive?: boolean): void };
}
const bun = () => (globalThis as unknown as { Bun: BunAPI }).Bun;

/** A connection of Bun.connect or Bun.listen. A write of Bun takes what fits now, so the rest waits for `drain`. */
class BunWire extends Wire {
  raw!: BunSocket;

  /**
   * A shutdown of the write side of a TLS socket of Bun loses the answer that
   * follows it (measured on Bun 1.3.11), and a socket of Bun has no TCP
   * socket under its TLS to end instead. So over TLS there is no end of the
   * write side to give.
   */
  constructor(readonly canEndWrite = true) {
    super();
  }
  /**
   * Whether the socket is one of TLS. Over TLS a reset that a write took
   * still fails the read, and a drain of Bun can come while TLS has no room
   * yet, so the checks of a write that takes nothing are for TCP alone.
   */
  private get secure(): boolean {
    return !this.canEndWrite;
  }
  private outbox: { data: Uint8Array; ok: () => void; no: (e: Error) => void }[] = [];
  /** What follows once the outbox is empty: the end of the write side, and then the end of the connection. */
  private ending = false;
  private closing = false;
  private shut = false;
  private closed = false;
  private flushed?: () => void;
  /** Set when the other side ended the connection while a write waited for room: see endCame. */
  private endInDoubt = false;
  /** Set when the end of the other side came: see gone. */
  private endCameOnce = false;

  /** The handlers of every socket: each one finds its wire in `data`. */
  static readonly handlers: BunHandlers = {
    data: (socket, data) => (socket.data as BunWire).got(new Uint8Array(data)),
    drain: (socket) => (socket.data as BunWire).flush(true),
    end: (socket) => (socket.data as BunWire).endCame(),
    close: (socket, error) => (socket.data as BunWire).gone(error),
    error: (socket, error) => (socket.data as BunWire).gone(error),
  };

  attach(socket: BunSocket): void {
    this.raw = socket;
    socket.data = this;
  }

  /**
   * The other side ended the connection. Bun gives a reset that a write took
   * as a write of nothing, and the read after it then ends as an ordinary end
   * (measured on Linux with Bun 1.3.11). So an end that comes while a write
   * waits for room is not believed yet: a daemon that ended in the ordinary
   * way still reads what the client sends, and the write goes on; after a
   * reset it takes nothing more (see flush). A write that does not go on in
   * CLOSE_LINGER is a cut as well.
   */
  private endCame(): void {
    this.endCameOnce = true;
    if (this.endInDoubt) return;
    if (!this.outbox.length || this.closed || this.secure) return this.ended();
    this.endInDoubt = true;
    setTimeout(() => {
      if (this.endInDoubt) this.gone(new BoxforkError(WRITE_STOPPED));
    }, CLOSE_LINGER);
  }

  private gone(error?: Error): void {
    const ours = this.closed;
    this.closed = true;
    // A close of Bun without an error is not the end that the other side
    // made, where that end is in doubt, or where it did not come and a write
    // still waits: over TLS Bun gives a reset that a write took as such a
    // close (measured on Linux with Bun 1.3.11). A daemon that ended in the
    // ordinary way still takes the bytes of such a write. A close that this
    // side made is its own.
    if (!error && !ours && (this.endInDoubt || (this.outbox.length > 0 && !this.endCameOnce))) error = new BoxforkError(WRITE_STOPPED);
    this.ended(error);
    for (const item of this.outbox.splice(0)) item.no(error ?? new BoxforkError("the connection is closed"));
    this.flushed?.();
  }

  write(data: Uint8Array): Promise<void> {
    return new Promise((ok, no) => {
      if (this.closed || this.ending || this.closing) return no(new BoxforkError("the connection is closed"));
      this.outbox.push({ data, ok, no });
      this.flush();
    });
  }

  /**
   * Writes what the outbox holds. `drained` is true for the drain of Bun:
   * the connection has room again, so a write that then takes nothing is a
   * connection that takes nothing more. Bun gives a reset that a write took
   * that way, and a drain for it again and again.
   */
  private flush(drained = false): void {
    while (this.outbox.length && !this.closed) {
      const item = this.outbox[0]!;
      const n = this.raw.write(item.data);
      if (n < 0) return this.gone(new BoxforkError("the connection is closed"));
      if (n === 0 && drained && !this.secure) return this.gone(new BoxforkError(WRITE_STOPPED));
      drained = false;
      if (n > 0 && this.endInDoubt) {
        // The connection still takes bytes after its end: the other side
        // ended it in the ordinary way.
        this.endInDoubt = false;
        this.ended();
      }
      if (n < item.data.length) {
        item.data = item.data.subarray(n);
        return; // the rest goes on drain
      }
      this.outbox.shift();
      item.ok();
    }
    if (this.outbox.length || this.closed) return;
    if (this.ending && !this.shut) {
      // shutdown() with no argument ends the write side only; end() of Bun
      // closes the connection, and the answer that follows is lost.
      this.shut = true;
      this.raw.shutdown();
    }
    if (this.closing) {
      this.closed = true;
      this.raw.end();
      this.flushed?.();
    }
  }

  endWrite(): void {
    this.ending = true;
    this.flush();
  }

  close(): Promise<void> {
    if (this.closed) return Promise.resolve();
    const out = new Promise<void>((ok) => (this.flushed = ok));
    this.closing = true;
    this.flush();
    return bounded(out).finally(() => {
      if (!this.closed) {
        this.closed = true;
        this.raw.end();
      }
    });
  }

  reset(): void {
    if (this.closed) return;
    this.closed = true;
    this.raw.terminate();
  }

  protected pauseReading(): void {
    if (!this.closed) this.raw.pause();
  }

  protected resumeReading(): void {
    if (!this.closed) this.raw.resume();
  }
}

/** Opens a connection of TCP, or of TLS for `https:`, with the runtime's own sockets. */
async function connect(address: URL): Promise<Wire> {
  const secure = address.protocol === "https:";
  const port = Number(address.port || (secure ? 443 : 80));
  // A literal address of IPv6 comes in brackets, which a socket does not take.
  const host = address.hostname.replace(/^\[(.*)\]$/, "$1");
  if (onBun) {
    const wire = new BunWire(!secure);
    const handlers: BunHandlers = { ...BunWire.handlers, open: (socket) => wire.attach(socket) };
    wire.attach(await bun().connect({ hostname: host, port, tls: secure ? (net.isIP(host) ? true : { serverName: host }) : undefined, allowHalfOpen: true, socket: handlers }));
    return wire;
  }
  const socket = secure
    ? tls.connect({ host, port, servername: net.isIP(host) ? undefined : host, allowHalfOpen: true } as tls.ConnectionOptions)
    : net.connect({ host, port, allowHalfOpen: true });
  await new Promise<void>((ok, no) => {
    socket.once(secure ? "secureConnect" : "connect", () => ok());
    socket.once("error", no);
  });
  return new NodeWire(socket);
}

/** The port, or an error that says what a port is. `least` is 0 for a local port, where zero asks for a free one. */
function checkPort(port: unknown, what = "the port of the sandbox", least = 1): number {
  if (typeof port !== "number" || !Number.isInteger(port) || port < least || port > 65535) {
    throw new BoxforkError(`${what} is ${JSON.stringify(port) ?? String(port)}; it is a whole number from 1 to 65535${least === 0 ? ", or 0 for a free port" : ""}`);
  }
  return port;
}

const LOCAL = ["localhost", "127.0.0.1", "[::1]"];

/**
 * A port bridge goes to the daemon itself. An HTTP proxy that the
 * environment names for that address is refused, with what to do: the bridge
 * is one connection that lasts, and a proxy for it is not proven. A daemon on
 * this machine is reached directly.
 */
function needsNoProxy(address: URL, url: string): void {
  if (LOCAL.includes(address.hostname)) return;
  const scheme = address.protocol === "https:" ? "https" : "http";
  const proxy = process.env[scheme + "_proxy"] || process.env[(scheme + "_proxy").toUpperCase()] || "";
  if (!proxy) return;
  const host = address.hostname.toLowerCase();
  const port = address.port || (scheme === "https" ? "443" : "80");
  const list = (process.env.no_proxy ?? process.env.NO_PROXY ?? "").split(",").map((e) => e.trim().toLowerCase()).filter(Boolean);
  const exempt = list.some((e) => e === "*" || e === host || e === `${host}:${port}` || host.endsWith("." + e.replace(/^\./, "")));
  if (exempt) return;
  throw new BoxforkError(
    `a connection to a port of a sandbox does not go through the HTTP proxy for ${scheme} that this machine names (${proxy}); ` +
      `open the bridge from a machine that reaches ${url} without a proxy, or add that address to the no_proxy variable of the environment`,
  );
}

/** Opens a bridge to a port of a sandbox. The daemon answers before it hands the connection over, so a port with nothing on it throws here. */
async function openBridge(conn: Connection, sandboxId: string, port: number): Promise<Wire> {
  const address = new URL(conn.url);
  needsNoProxy(address, conn.url);
  let wire: Wire;
  try {
    wire = await connect(address);
  } catch (e) {
    const reason = (e as { code?: string }).code || (e as Error).message;
    throw new DaemonUnreachable(`the boxfork daemon at ${conn.url} could not be reached (${reason}); is "boxfork serve" running?`);
  }
  try {
    const target = trimSlashes(address.pathname) + sandboxPath(sandboxId, "/ports/" + port);
    await wire.write(new TextEncoder().encode(
      `POST ${target} HTTP/1.1\r\nHost: ${address.host}\r\nAuthorization: Bearer ${conn.apiKey}\r\n` +
        "User-Agent: boxfork-typescript\r\nConnection: Upgrade\r\nUpgrade: boxfork-port\r\nContent-Length: 0\r\n\r\n",
    ));
    const [status, reason, headers, rest] = await readHead(wire, conn.url);
    if (status === 101) {
      if ((headers.upgrade ?? "").toLowerCase() !== "boxfork-port") {
        throw new BoxforkError(`${conn.url} did not answer as the boxfork daemon does: it answered 101 and upgraded to ${JSON.stringify(headers.upgrade ?? "")}`);
      }
      wire.unread(rest);
      return wire;
    }
    if (status >= 300 && status < 400) {
      throw fromResponse(status, "http_error",
        `${address.origin} answered with a redirect${headers.location ? ` to ${JSON.stringify(headers.location)}` : ""}, which the boxfork daemon ` +
          `never does; it was not followed, so that the API key goes nowhere else. Check the address.`);
    }
    const body = await readBody(wire, rest, headers["content-length"]);
    let code = "http_error";
    let message = `the daemon answered ${status} ${reason}`.trim();
    try {
      const err = (JSON.parse(new TextDecoder().decode(body)) as { error?: { code?: string; message?: string } }).error;
      if (err?.code && err.message) [code, message] = [err.code, err.message];
    } catch {
      // not JSON: the status line is all there is to say
    }
    throw fromResponse(status, code, message);
  } catch (e) {
    wire.reset();
    if (e instanceof BoxforkError) throw e;
    throw new DaemonUnreachable(`the boxfork daemon at ${conn.url} could not be reached (${(e as Error).message}); is "boxfork serve" running?`);
  }
}

/** The status, the reason, the headers (in lower case) and the bytes after the head of an answer. */
async function readHead(wire: Wire, url: string): Promise<[number, string, Record<string, string>, Uint8Array]> {
  let raw = new Uint8Array(0);
  for (;;) {
    const at = Buffer.from(raw).indexOf("\r\n\r\n");
    if (at >= 0) {
      const lines = new TextDecoder("latin1").decode(raw.subarray(0, at)).split("\r\n");
      const [version, status, ...reason] = (lines[0] ?? "").split(" ");
      if (!version?.startsWith("HTTP/") || !/^\d+$/.test(status ?? "")) {
        throw new BoxforkError(`${url} did not answer as the boxfork daemon does: ${JSON.stringify((lines[0] ?? "").slice(0, 80))}`);
      }
      const headers: Record<string, string> = {};
      for (const line of lines.slice(1)) {
        const colon = line.indexOf(":");
        if (colon > 0) headers[line.slice(0, colon).trim().toLowerCase()] = line.slice(colon + 1).trim();
      }
      return [Number(status), reason.join(" "), headers, raw.subarray(at + 4)];
    }
    if (raw.length > MAX_HEAD) throw new BoxforkError(`the daemon sent more than ${MAX_HEAD} bytes of headers and no end of them`);
    const piece = await wire.read();
    if (!piece) throw new BoxforkError("the connection ended before the daemon answered");
    raw = Buffer.concat([raw, piece]);
  }
}

/** The body of an answer that is not an upgrade, up to its length or 1 MiB. */
async function readBody(wire: Wire, start: Uint8Array, length: string | undefined): Promise<Uint8Array> {
  const want = Math.min(length !== undefined && /^\d+$/.test(length) ? Number(length) : 1 << 20, 1 << 20);
  let body = start;
  while (body.length < want) {
    const piece = await wire.read().catch(() => undefined);
    if (!piece) break;
    body = Buffer.concat([body, piece]);
  }
  return body.subarray(0, want);
}

function bridgeCut(why: unknown): BridgeCut {
  return new BridgeCut(`${BRIDGE_CUT} (${(why as Error)?.message ?? String(why)})`);
}

/**
 * One open connection to a port of a sandbox: a stream in both directions.
 * It carries the bytes of that port and nothing of its own. Close it, or use
 * it with `await using`, when you are done with it:
 *
 *     await using stream = await sbx.openPort(8000);
 *     await stream.sendAll(new TextEncoder().encode("GET / HTTP/1.0\r\n\r\n"));
 *     stream.endInput();
 *     console.log(new TextDecoder().decode(await stream.recv()));
 */
export class PortStream {
  #wire: Wire;
  private rest?: Uint8Array;
  private inputEnded = false;
  /** Whether sendAll gave the bridge a byte: only then can a close lose one. */
  private sent = false;
  /** Whether recv already threw the BridgeCut of this bridge. */
  private cutSaid = false;
  private closing?: Promise<void>;

  /** @internal */
  constructor(wire: Wire) {
    this.#wire = wire;
  }

  /** The socket of the runtime under the stream: a `net.Socket` or `tls.TLSSocket` of Node, or a socket of Bun. */
  get raw(): unknown {
    return this.#wire.raw;
  }

  /**
   * Up to `size` bytes of what the port sent; an empty array at its end.
   *
   * A bridge that the sandbox ended throws BridgeCut, so that the end of the
   * stream of the program in the sandbox is the only end that reads as one.
   */
  async recv(size = PIECE): Promise<Uint8Array> {
    if (!this.rest) {
      try {
        this.rest = await this.#wire.read();
      } catch (e) {
        this.cutSaid = true;
        throw bridgeCut(e);
      }
      if (!this.rest) return new Uint8Array(0);
    }
    const out = this.rest.subarray(0, size);
    this.rest = this.rest.length > size ? this.rest.subarray(size) : undefined;
    return out;
  }

  /** Sends every byte of `data` to the port. It comes back when the runtime took them. */
  async sendAll(data: Uint8Array | string): Promise<void> {
    if (this.inputEnded) throw new BoxforkError("the input of this bridge ended, so nothing more goes to the port of the sandbox");
    const bytes = typeof data === "string" ? new TextEncoder().encode(data) : data;
    if (bytes.length) this.sent = true;
    await this.#wire.write(bytes);
  }

  /**
   * Says that nothing more follows. The program in the sandbox reads the end
   * of its input and can still answer.
   *
   * Under Bun over HTTPS it throws BoxforkError: Bun cannot end the write
   * side of a connection under TLS and go on reading it, and the bridge is
   * left as it was. Node ends it over HTTPS as well.
   */
  endInput(): void {
    if (this.inputEnded) return;
    if (!this.#wire.canEndWrite) {
      throw new BoxforkError(
        "endInput is not available over HTTPS under Bun: Bun cannot end the write side of a connection under TLS " +
          "and go on reading it. Use Node, which does, or a protocol with a length or a terminator of its own, or an http:// daemon",
      );
    }
    this.inputEnded = true;
    this.#wire.endWrite();
  }

  /**
   * Ends the connection. It comes back when every byte that sendAll took is
   * with the daemon, or it throws.
   *
   * The end of the input follows the last byte, as endInput gives it, and
   * close() then waits for the program in the sandbox to close its side, a
   * maximum of 2 seconds. It reads and drops what the port sends meanwhile:
   * on Linux a close while input is unread is a reset, and a reset drops the
   * bytes that the system did not send yet. The program then reads an
   * ordinary end of an input that is not whole, and nothing says so.
   *
   * - The program closes its side: close() comes back.
   * - The bridge is cut before that: BridgeCut, because bytes on their way
   *   can be lost. A cut that recv already threw is not thrown again.
   * - The program does not close its side in 2 seconds: CloseNotConfirmed,
   *   as bytes can be lost. The connection is closed all the same.
   *
   * Under Bun over HTTPS the end of the input is a close of Bun, which drops
   * the bytes on their way when the program sends while it reads, and which
   * reads as the program's own close. close() then throws CloseNotConfirmed
   * unless the program closed its side before close() began.
   * A bridge that sendAll gave no byte has nothing to lose, so its close
   * comes back at once.
   */
  close(): Promise<void> {
    return (this.closing ??= this.end());
  }

  private async end(): Promise<void> {
    const wire = this.#wire;
    if (!this.sent) return wire.close();
    const known = wire.canEndWrite || wire.over;
    // What arrives is dropped from before the end of the input goes, so that
    // no byte of the answer is unread when it does.
    const ending = wire.dropUntilEnd();
    if (!this.inputEnded) {
      this.inputEnded = true;
      wire.endWrite();
    }
    const end = await ending;
    await wire.close();
    if (!end) throw new CloseNotConfirmed(CLOSE_NOT_KNOWN);
    if (end.cut) {
      if (!this.cutSaid) throw new BridgeCut(`${CLOSE_CUT} (${end.cut.message})`);
      return;
    }
    if (!known) throw new CloseNotConfirmed(CLOSE_NOT_KNOWN_BUN_TLS);
  }

  async [Symbol.asyncDispose](): Promise<void> {
    await this.close();
  }
}

/**
 * Bytes from one wire to the other, until the first one ends. What comes back
 * is the error of a first wire that did not end on its own, or undefined.
 *
 * `end` passes the end of the first wire on to the write side of the second,
 * for the way from the local client to the port: the program in the sandbox
 * reads the end of its input and can still answer after it. Where the second
 * wire has no such end (TLS under Bun), this stops reading and leaves the
 * bridge open: the bytes that arrived are all out, and the answer of the port
 * still reaches the local client.
 *
 * That way also goes on reading, and drops the bytes, once the bridge no
 * longer takes them: a close while input is unread is a reset on the other
 * side, which drops the last of the answer.
 */
async function pour(src: Wire, dst: Wire, end: boolean): Promise<unknown> {
  let gone = false;
  try {
    for (;;) {
      const piece = await src.read();
      if (!piece) break;
      if (gone) continue;
      try {
        await dst.write(piece);
      } catch {
        if (!end) return undefined;
        gone = true;
      }
    }
  } catch (e) {
    return e;
  }
  if (end && !gone && dst.canEndWrite) dst.endWrite();
  return undefined;
}

/**
 * A port of a sandbox that this machine reaches on a local port.
 *
 * It listens on 127.0.0.1 and gives each connection it takes to the port
 * inside the sandbox, over a bridge of its own. Close it, or use it with
 * `await using`, to stop listening and to end the connections that are open:
 *
 *     await using ports = await sbx.forward(8000);
 *     console.log((await fetch(ports.url + "/reset")).status);
 *
 * Anything that speaks to a local port speaks to the port of the sandbox:
 * HTTP, a WebSocket or a protocol of your own. The local port is on the
 * loopback of this machine, so nobody else reaches it.
 */
export class PortForward {
  /** The sandbox whose port this reaches. */
  readonly sandboxId: string;
  /** The port inside the sandbox. */
  readonly port: number;
  /** The local address that the listener took. */
  readonly host = "127.0.0.1";
  #localPort = 0;
  #conn: Connection;
  #lastError?: Error;
  #stop?: () => void;
  private closed = false;
  /** The connections that are open, and the work that carries each. */
  private readonly open = new Set<Wire>();
  private readonly carrying = new Set<Promise<void>>();

  /** @internal */
  constructor(conn: Connection, sandboxId: string, port: number) {
    this.#conn = conn;
    this.sandboxId = sandboxId;
    this.port = checkPort(port);
  }

  /** @internal Starts the listener. */
  async listen(localPort: number): Promise<this> {
    checkPort(localPort, "the local port", 0);
    if (onBun) {
      const forward = this;
      const listener = bun().listen({
        hostname: this.host, port: localPort, allowHalfOpen: true,
        socket: {
          ...BunWire.handlers,
          open(socket) {
            const wire = new BunWire();
            wire.attach(socket);
            socket.pause(); // nothing is read before the bridge is there
            forward.take(wire);
          },
        },
      });
      this.#localPort = listener.port;
      this.#stop = () => listener.stop(false);
    } else {
      const server = net.createServer({ allowHalfOpen: true, pauseOnConnect: true }, (socket) => this.take(new NodeWire(socket)));
      await new Promise<void>((ok, no) => {
        server.once("error", no);
        server.listen(localPort, this.host, () => ok());
      });
      this.#localPort = (server.address() as net.AddressInfo).port;
      this.#stop = () => server.close();
    }
    return this;
  }

  /** The local port that the listener took. */
  get localPort(): number {
    return this.#localPort;
  }

  /** The local address, as `net.connect` takes it. */
  get address(): { host: string; port: number } {
    return { host: this.host, port: this.localPort };
  }

  /** The local address as an HTTP address, for a client that takes one. */
  get url(): string {
    return `http://${this.host}:${this.localPort}`;
  }

  /**
   * Why the last local connection failed; undefined when the last one did not
   * fail. It holds the failure of a connection that got no bridge, and
   * BridgeCut for a connection whose bridge the sandbox ended. A connection
   * that gets its bridge clears it, so a failure that is over does not read
   * as one that is now.
   */
  get lastError(): Error | undefined {
    return this.#lastError;
  }

  private take(local: Wire): void {
    if (this.closed) {
      void local.close();
      return;
    }
    const work = this.carry(local).finally(() => this.carrying.delete(work));
    this.carrying.add(work);
  }

  /** Gives one local connection to the port in the sandbox. */
  private async carry(local: Wire): Promise<void> {
    this.open.add(local);
    let bridge: Wire;
    try {
      bridge = await openBridge(this.#conn, this.sandboxId, this.port);
    } catch (e) {
      // A listener cannot throw into the caller. The local client learns from
      // the closed connection, and lastError says why.
      this.#lastError = e as Error;
      this.open.delete(local);
      await local.close();
      return;
    }
    // This connection has its bridge, so the failure of an earlier one is over.
    this.#lastError = undefined;
    if (this.closed) {
      bridge.reset();
      this.open.delete(local);
      await local.close();
      return;
    }
    this.open.add(bridge);
    const toPort = pour(local, bridge, true);
    try {
      // What the port sent, to the local client.
      const ended = await pour(bridge, local, false);
      // A forward that is closing ended this bridge itself, so the end of it
      // says nothing about the sandbox.
      const cut = ended !== undefined && !this.closed;
      if (cut) {
        // The bridge did not end on its own, so what the local client has is
        // not a whole answer: it gets a reset, which is the one thing this
        // connection says that an end of the stream does not.
        this.#lastError = bridgeCut(ended);
        local.reset();
      } else {
        // The program in the sandbox closed its side. The write side goes
        // first, so the local client reads the last bytes and then the end.
        local.endWrite();
      }
      // The bridge is read to its end, so every byte of the port is out.
      bridge.reset();
      if (!cut) await Promise.race([toPort, new Promise((ok) => setTimeout(ok, FORWARD_LINGER).unref?.())]);
    } finally {
      bridge.reset();
      this.open.delete(bridge);
      this.open.delete(local);
      await local.close();
    }
  }

  /** Stops listening and ends the connections that are open. */
  async close(): Promise<void> {
    if (this.closed) return;
    this.closed = true;
    this.#stop?.();
    // Each connection ends, and sends no reset of its own: the local client
    // reads the end of its stream. A bridge goes at once, as a program that
    // holds its side open would hold a close of it.
    for (const wire of [...this.open]) void wire.close();
    await Promise.race([Promise.all([...this.carrying]), new Promise((ok) => setTimeout(ok, CLOSE_LINGER).unref?.())]);
  }

  async [Symbol.asyncDispose](): Promise<void> {
    await this.close();
  }
}

/** @internal For `Sandbox.openPort`. */
export async function openPort(conn: Connection, sandboxId: string, port: number): Promise<PortStream> {
  return new PortStream(await openBridge(conn, sandboxId, checkPort(port)));
}

/** @internal For `Sandbox.forward`. */
export async function forward(conn: Connection, sandboxId: string, port: number, localPort = 0): Promise<PortForward> {
  return new PortForward(conn, sandboxId, port).listen(localPort);
}
