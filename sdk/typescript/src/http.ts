import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

import { BoxforkError, DaemonUnreachable, fromResponse } from "./errors.js";

export const DEFAULT_URL = "http://127.0.0.1:7070";

/** Where a daemon is and the key to it. */
export interface ConnectionOptions {
  /** The daemon's address. Left out: $BOXFORK_URL, then a daemon on this machine. */
  url?: string;
  /**
   * The API key. Left out: $BOXFORK_API_KEY, then, for a daemon on this
   * machine only, the key file that daemon wrote.
   */
  apiKey?: string;
}

function dataDir(): string {
  if (process.env.BOXFORK_DATA_DIR) return process.env.BOXFORK_DATA_DIR;
  if (process.geteuid?.() === 0) return "/var/lib/boxfork";
  return join(homedir(), ".boxfork");
}

const LOCAL = ["localhost", "127.0.0.1", "[::1]"];
const PROXY_NAMES = ["http_proxy", "HTTP_PROXY", "https_proxy", "HTTPS_PROXY", "all_proxy", "ALL_PROXY", "no_proxy", "NO_PROXY", "NODE_USE_ENV_PROXY", "NODE_OPTIONS"];

function proxySettings(): Record<string, string | undefined> {
  return Object.fromEntries(PROXY_NAMES.map((name) => [name, process.env[name]]));
}

// What the environment said when this module was loaded. The runtimes that
// send requests through a proxy named in the environment read it when they
// start, so a change made since then is not one they act on.
const atStart = proxySettings();

/**
 * Names the proxy this runtime's fetch would send a request for a daemon on
 * this machine through, or returns "" if it would go there directly.
 *
 * Plain Node ignores proxies named in the environment. Bun follows them, and
 * so does Node when told to, and neither offers a way to go around one for a
 * single request. They leave alone a host that every NO_PROXY and no_proxy
 * that is set lists by name, by name and port, or with "*".
 */
function proxyFor(url: URL, env: Record<string, string | undefined>): string {
  const versions = process.versions as Record<string, string | undefined>;
  const known = Boolean(versions.bun || versions.node) && !("Deno" in globalThis);
  if (known && !versions.bun) {
    const told = env.NODE_USE_ENV_PROXY === "1" || process.execArgv.includes("--use-env-proxy") ||
      (env.NODE_OPTIONS ?? "").includes("--use-env-proxy");
    if (!told) return "";
  }
  const scheme = url.protocol === "https:" ? "https" : "http";
  // Measured on Bun 1.3 and Node 26: only the variable of the address's own
  // scheme counts. A runtime not known here is taken to follow them all.
  const names = [scheme + "_proxy", (scheme + "_proxy").toUpperCase()];
  if (!known) names.push("all_proxy", "ALL_PROXY");
  const set = names.find((name) => env[name]);
  if (!set) return "";
  const lists = NO_PROXY_NAMES.map((name) => env[name]).filter((list): list is string => Boolean(list));
  const exempt = lists.length > 0 && lists.every((list) => exempts(list, url));
  return exempt ? "" : set;
}

const NO_PROXY_NAMES = ["NO_PROXY", "no_proxy"];

function entries(list: string): string[] {
  return list.split(",").map((entry) => entry.trim()).filter(Boolean);
}

/** Says if a NO_PROXY list leaves the host of `url` alone. */
function exempts(list: string, url: URL): boolean {
  const host = url.hostname.toLowerCase();
  const port = url.port || (url.protocol === "https:" ? "443" : "80");
  return entries(list).some((entry) => ["*", host, `${host}:${port}`].includes(entry.toLowerCase()));
}

/**
 * The variables to start a program with, so that the runtime goes to the host
 * of `url` directly: each of NO_PROXY and no_proxy that is set and does not
 * list the host gets it at its end, or NO_PROXY gets it if neither is set.
 */
function exemptions(url: URL, env: Record<string, string | undefined>): string {
  const set = NO_PROXY_NAMES.filter((name) => env[name]);
  if (set.length === 0) return `NO_PROXY=${url.hostname}`;
  return set.filter((name) => !exempts(env[name]!, url)).map((name) => `${name}=${[...entries(env[name]!), url.hostname].join(",")}`).join(" ");
}

export type Body = { json: unknown } | { bytes: Uint8Array | ReadableStream<Uint8Array>; length?: number };

// The fetch of each runtime ends a request that waits 300 seconds for a byte:
// Node's for the head of the answer and again between two pieces of its body,
// Bun's for any byte. Measured on Node 26 and Bun 1.3.11. A command can print
// nothing for longer, and an image can take longer to pull. The SDK sets no
// limit of its own, as the Python SDK and the Go client set none: the daemon
// ends a command at its timeout and with its sandbox.

interface Dispatcher {
  dispatch(options: object, handler: object): boolean;
}

/**
 * The dispatcher of Node's fetch, from the global that Node itself reads:
 * undici 8 (Node 26) reads the second one, an earlier undici the first.
 * Measured on Node 20, 22, 24 and 26. Node does not document these globals:
 * where it gives no version of undici, the SDK does not guess.
 */
function nodeDispatcher(): Dispatcher | undefined {
  const version = process.versions.undici;
  if (!version) return undefined;
  const key = Symbol.for(Number(version.split(".")[0]) >= 8 ? "undici.globalDispatcher.2" : "undici.globalDispatcher.1");
  const d = (globalThis as unknown as Record<symbol, Dispatcher | undefined>)[key];
  return typeof d?.dispatch === "function" ? d : undefined;
}

let unlimited: Promise<Dispatcher | undefined> | undefined;

/**
 * Under Node, a dispatcher that sends each request through Node's own, with
 * its two timeouts off. It reads Node's own at each request, so a dispatcher
 * that the program sets, for a proxy for example, stays in use. Node makes its
 * own at its first fetch; one of a data: URL makes it without a connection.
 * Where Node has none that it shows, fetch keeps its own limits, and `run`
 * asks for a stream in its place (see `untimedFetch`).
 */
function untimed(): Promise<Dispatcher | undefined> {
  unlimited ??= (async () => {
    if (!nodeDispatcher()) await fetch("data:,").then((r) => r.arrayBuffer(), () => undefined);
    if (!nodeDispatcher()) return undefined;
    return { dispatch: (options, handler) => nodeDispatcher()!.dispatch({ ...options, headersTimeout: 0, bodyTimeout: 0 }, handler) };
  })();
  return unlimited;
}

const versions = process.versions as Record<string, string | undefined>;
const underNode = Boolean(versions.node) && !versions.bun && !("Deno" in globalThis);

/**
 * Whether the fetch of this runtime waits for an answer of the SDK as long as
 * the daemon takes: false only under Node when the SDK found no dispatcher.
 */
export async function untimedFetch(): Promise<boolean> {
  return !underNode || (await untimed()) !== undefined;
}

/**
 * The header with which a client asks for an empty line in the stream of a
 * command after each 15 seconds of silence. The daemon answers with it when
 * it sends them; a daemon of 0.4.1 or earlier sends none.
 */
export const BEAT_HEADER = "X-Boxfork-Beat";

/** What Node's limit is, for an error that it caused. */
export const NODE_LIMIT = "Node's fetch stops a request that gets no byte for 300 seconds, and the SDK found no way to turn that limit off in this Node.";
const NODE_TIMEOUTS = ["UND_ERR_HEADERS_TIMEOUT", "UND_ERR_BODY_TIMEOUT"];

/** The statuses of a proxy that could not get the answer of the server behind it. */
const GATEWAY = [502, 503, 504];

/** What a connection that ended before its answer says about the cause. */
export const NO_LIMIT = "The SDK sets no time limit: the daemon, or something between the two such as a proxy that ends a connection with no traffic, ended it.";

/** The methods that change nothing at the daemon. A runtime can send such a request a second time with no harm. */
const SAFE = ["GET", "HEAD"];

// The codes with which fetch fails before a request leaves this machine: no
// connection, no such host, or a TLS handshake that failed. Measured on Bun
// 1.3.11 (the code of the error) and Node 26 (the code of its cause).
const NOT_SENT = /^(ConnectionRefused|FailedToOpenSocket|ECONNREFUSED|ENOTFOUND|EAI_AGAIN|EHOSTUNREACH|ENETUNREACH|UND_ERR_CONNECT_TIMEOUT)$|CERT|SSL|TLS/;

export class Connection {
  readonly url: string;
  // Private, so that a connection, or a sandbox or toolkit that holds one,
  // does not show the key when it is logged or serialised.
  readonly #apiKey: string;
  readonly #address: URL;
  readonly #local: boolean;

  /** The API key requests are sent with. */
  get apiKey(): string {
    return this.#apiKey;
  }

  constructor(options: ConnectionOptions = {}) {
    let url = options.url || process.env.BOXFORK_URL || DEFAULT_URL;
    if (!url.includes("://")) url = "http://" + url;
    let parsed: URL;
    try {
      parsed = new URL(url);
    } catch {
      throw new BoxforkError(`${JSON.stringify(url)} is not a daemon address; it should look like ${DEFAULT_URL}`);
    }
    if ((parsed.protocol !== "http:" && parsed.protocol !== "https:") || !parsed.host) {
      throw new BoxforkError(`${JSON.stringify(url)} is not a daemon address; it should look like ${DEFAULT_URL}`);
    }
    this.url = trimSlashes(url);
    let key = options.apiKey || process.env.BOXFORK_API_KEY || "";
    this.#address = parsed;
    this.#local = LOCAL.includes(parsed.hostname);
    if (!key && this.#local) {
      try {
        key = readFileSync(join(dataDir(), "api-key"), "utf8").trim();
      } catch (e) {
        if ((e as NodeJS.ErrnoException).code !== "ENOENT") throw e;
      }
    }
    if (!key) {
      throw new BoxforkError(
        "no API key: pass apiKey, or set BOXFORK_API_KEY " +
          "(the daemon keeps its key in the api-key file of its data directory)",
      );
    }
    this.#apiKey = key;
  }

  /** Sends a request and returns the open response. */
  async open(method: string, path: string, query?: Record<string, string>, body?: Body, extra?: Record<string, string>): Promise<Response> {
    let url = this.url + path;
    if (query) url += "?" + new URLSearchParams(query).toString();
    if (this.#local) {
      // A proxy named in the environment is for the world outside. It has no
      // business with the key of a daemon on this machine.
      const env = [atStart, proxySettings()].find((settings) => proxyFor(this.#address, settings));
      if (env) {
        throw new BoxforkError(
          `${proxyFor(this.#address, env)} is set, and this runtime would send requests for the daemon at ${this.url}, ` +
            `with its API key, through that proxy. Nothing was sent. Start the program again with ` +
            `${exemptions(this.#address, env)} in its environment, so that the runtime goes to the daemon directly.`,
        );
      }
    }
    const headers: Record<string, string> = { ...extra, Authorization: "Bearer " + this.#apiKey };
    // The daemon never redirects. Whatever does is not the daemon, and
    // following it would hand the key to wherever it points.
    const init: RequestInit & { duplex?: "half"; timeout?: false; dispatcher?: Dispatcher } = { method, headers, redirect: "manual" };
    if (versions.bun) init.timeout = false;
    else if (underNode) init.dispatcher = await untimed();
    const once = !SAFE.includes(method);
    // Bun sends a request again when the kept connection that it took for it
    // closes before the answer: on each kept connection that it takes, then on
    // a new one. With keepalive false it takes none for this request and keeps
    // none after it. Node never sends a request again, and false is its default.
    if (once) init.keepalive = false;
    if (body && "json" in body) {
      headers["Content-Type"] = "application/json";
      init.body = JSON.stringify(body.json);
    } else if (body) {
      headers["Content-Type"] = "application/octet-stream";
      if (body.length !== undefined) headers["Content-Length"] = String(body.length);
      init.body = body.bytes as BodyInit;
      if (!(body.bytes instanceof Uint8Array)) init.duplex = "half"; // a body sent as it is read
    }
    let res: Response;
    try {
      res = await fetch(url, init);
    } catch (e) {
      const cause = (e as { cause?: { code?: string; message?: string } }).cause;
      const code = cause?.code || (e as { code?: string }).code || "";
      const reason = code || cause?.message || (e as Error).message;
      if (once && !NOT_SENT.test(code)) {
        throw new DaemonUnreachable(
          `the connection to the boxfork daemon at ${this.url} was lost before the answer came (${reason}). ${NODE_TIMEOUTS.includes(code) ? NODE_LIMIT : NO_LIMIT} ` +
            "The daemon can have done the request. The SDK did not send it again: look at the state before you send it again.",
        );
      }
      throw new DaemonUnreachable(
        `the boxfork daemon at ${this.url} could not be reached (${reason}); is "boxfork serve" running?`,
      );
    }
    if (res.type === "opaqueredirect" || (res.status >= 300 && res.status < 400)) {
      const to = res.headers.get("Location");
      await res.body?.cancel().catch(() => {});
      throw fromResponse(res.status, "http_error",
        `${this.#address.origin} answered with a redirect${to ? ` to ${JSON.stringify(to)}` : ""}, which the boxfork daemon ` +
          `never does; it was not followed, so that the API key goes nowhere else. Check the address.`);
    }
    if (res.status >= 400) {
      let code = "http_error";
      const status = `${res.status} ${res.statusText}`.trim();
      let message = GATEWAY.includes(res.status)
        ? `the answer ${status} did not come from the boxfork daemon, which gives each error with a code: something between this program ` +
          "and the daemon, such as a proxy, gave it, for example because it waits a shorter time for an answer than the request took"
        : `the daemon answered ${status}`;
      try {
        const err = ((await res.json()) as { error?: { code?: string; message?: string } }).error;
        if (err?.code && err.message) [code, message] = [err.code, err.message];
      } catch {
        // not JSON: the status line is all there is to say
      }
      throw fromResponse(res.status, code, message);
    }
    return res;
  }

  /** Sends a request and returns its JSON answer, or undefined if it has none. */
  async call<T = unknown>(method: string, path: string, query?: Record<string, string>, json?: unknown): Promise<T> {
    const res = await this.open(method, path, query, json === undefined ? undefined : { json });
    const text = await res.text();
    return (text.trim() ? JSON.parse(text) : undefined) as T;
  }
}

/**
 * The text without the slashes at its end. It reads the text one time from
 * the end. A pattern such as /\/+$/ takes a time that grows with the square
 * of a long run of slashes that is not at the end.
 */
export function trimSlashes(text: string): string {
  let end = text.length;
  while (end > 0 && text.charCodeAt(end - 1) === 47) end--;
  return text.slice(0, end);
}

export function sandboxPath(id: string, rest = ""): string {
  return "/v1/sandboxes/" + encodeURIComponent(id) + rest;
}
