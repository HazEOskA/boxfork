/**
 * Give any model the sandbox tools.
 *
 * The tools are plain JSON Schema, so they fit whichever API a model is
 * served through. A Toolkit hands them over in the shape that API expects
 * and carries out the calls the model makes. Nothing here talks to a model
 * or knows about one.
 */
import { BoxforkError, APIError, NotFound } from "./errors.js";
import { Connection, type ConnectionOptions, sandboxPath, trimSlashes } from "./http.js";

/** The shapes tool definitions can be handed over in. */
export type ToolFormat = "openai" | "openai-responses" | "anthropic" | "gemini" | "raw";

type JSONObject = Record<string, unknown>;

/** A tool as the daemon describes it. */
export interface ToolDefinition {
  name: string;
  title: string;
  description: string;
  input_schema: JSONObject;
  read_only: boolean;
  destructive: boolean;
  session_sandbox: boolean;
  /** The longest a call of the tool can take, in seconds, if it can take long. */
  longest_seconds?: number;
  /** True when a call takes metadata for what it makes. A daemon of 0.4.1 and earlier does not send it. */
  takes_metadata?: boolean;
}

/** The first release of the daemon whose tools keep the marks of a session. */
const MARK_SINCE = "0.5.0";

/** The outcome of a tool call. */
export class ToolResult {
  constructor(
    /** The outcome, written for the model to read. Hand this back to it. */
    readonly text: string,
    /** The same outcome as values, for a program. */
    readonly data: unknown = undefined,
    /** True when the call did not do what was asked. The text says why. */
    readonly isError = false,
    /** The kind of failure, such as "sandbox_not_found"; "" if it worked. */
    readonly code = "",
    /** The id the model gave the call, if it gave one. */
    readonly callId = "",
  ) {}

  /** The result as a `tool` message for a Chat Completions conversation. */
  asOpenAIMessage(): { role: "tool"; tool_call_id: string; content: string } {
    return { role: "tool", tool_call_id: this.callId, content: this.text };
  }

  /** The result as a `tool_result` block for a Messages conversation. */
  asAnthropicBlock(): { type: "tool_result"; tool_use_id: string; content: string; is_error: boolean } {
    return { type: "tool_result", tool_use_id: this.callId, content: this.text, is_error: this.isError };
  }
}

interface RawResult { text?: string; data?: unknown; is_error?: boolean; code?: string; created?: string[]; removed?: string[] }

/** A sandbox as the daemon describes it, as far as a session reads it. */
interface RawSandbox { id: string; gpus?: unknown[]; metadata?: Record<string, string>; expires_at?: string; created_at?: string }

/**
 * The metadata a session puts on what it makes: the session's name, and on
 * its own sandbox a second mark. The daemon keeps them and knows nothing of
 * their meaning. They are the same as those of `boxfork mcp`.
 */
export const MARK_KEY = "boxfork.session";
export const OWN_KEY = "boxfork.session_sandbox";
const NAME = /^[A-Za-z0-9._-]{1,64}$/;
// What the daemon says of a sandbox or a snapshot that does not exist. The
// toolkit says the same of one that is not its own.
const NO_SANDBOX = "No sandbox has that id. It may have timed out or been removed. Use sandbox_list to see what exists, or sandbox_create to start one.";
const NO_SNAPSHOT = "No snapshot has that id. It may have been deleted.";

/** What the toolkit knows of one of its sandboxes. */
interface Held {
  /** Whether the toolkit looks after its lifetime: true unless the model chose a timeout. */
  lookedAfter: boolean;
  /** How many GPUs it holds, or takes back when it wakes. */
  gpus: number;
}

const plural = (n: number, what: string) => (n === 1 ? `1 ${what}` : `${n} ${what}s`);
const whole = (v: unknown) => (typeof v === "number" && Number.isInteger(v) ? v : undefined);

/** How many GPUs each sandbox that a result of sandbox_create or sandbox_fork describes was given. */
function gpusOf(res: RawResult): Map<string, number> {
  const data = res.data as (RawSandbox & { sandboxes?: RawSandbox[] }) | undefined;
  const boxes = data && typeof data === "object" ? [...(data.sandboxes ?? []), data] : [];
  return new Map(boxes.filter((b) => b && typeof b.id === "string").map((b) => [b.id, (b.gpus ?? []).length]));
}

function strip(schema: unknown, keys: Set<string>): unknown {
  if (Array.isArray(schema)) return schema.map((v) => strip(v, keys));
  if (schema && typeof schema === "object") {
    return Object.fromEntries(Object.entries(schema).filter(([k]) => !keys.has(k)).map(([k, v]) => [k, strip(v, keys)]));
  }
  return schema;
}

const FENCE = /^```[ \t]*([A-Za-z0-9_+-]*)[^\n]*\n([\s\S]*?)^```[ \t]*$/gm;
// How a block of each language is run: file name, command.
const RUNNERS: Record<string, [string, (path: string) => string]> = {
  python: ["snippet.py", (p) => `python3 ${p}`], py: ["snippet.py", (p) => `python3 ${p}`],
  python3: ["snippet.py", (p) => `python3 ${p}`],
  bash: ["snippet.sh", (p) => `bash ${p}`], sh: ["snippet.sh", (p) => `sh ${p}`], shell: ["snippet.sh", (p) => `sh ${p}`],
  javascript: ["snippet.js", (p) => `node ${p}`], js: ["snippet.js", (p) => `node ${p}`],
};

export interface ToolkitOptions extends ConnectionOptions {
  /** Image for the toolkit's own sandbox. Left out, the host's default. */
  image?: string;
  /** GPUs for the toolkit's own sandbox. */
  gpu?: number;
  /** Seconds a sandbox the toolkit started lives without being used. Default 1800. */
  idleTimeout?: number;
  /** Most sandboxes at once; 0 means no cap. Default 16. */
  maxSandboxes?: number;
  /** Most GPUs its sandboxes hold at once; 0 means no cap. Default 0. */
  maxGPUs?: number;
  /** Leave the toolkit's sandboxes running on close. Default: on when it has a `session` name. */
  keep?: boolean;
  /**
   * The name of the session. Its sandboxes and snapshots carry it, and a
   * later toolkit, or `boxfork mcp`, of the same name takes them back.
   * Left out, a name that nothing else has.
   */
  session?: string;
  /** Let the model see and use every sandbox and snapshot of the daemon, not only the toolkit's. */
  allSandboxes?: boolean;
}

/**
 * One agent's use of the sandbox tools, from start to `close()`.
 *
 * The toolkit gives the model a sandbox of its own the first time a tool
 * needs one, so `sandbox_exec` works with no setup. It keeps the sandboxes
 * the model starts alive while they are used (a command still running in
 * one counts as use), holds the model to them, caps how many it may have
 * and how many GPUs they hold, and removes them all on `close()` unless
 * `keep` is set. Once closed it carries out no more calls.
 */
export class Toolkit {
  readonly image?: string;
  readonly gpu: number;
  readonly idleTimeout: number;
  readonly maxSandboxes: number;
  readonly maxGPUs: number;
  /** As given. Left out, a toolkit with a name leaves its sandboxes, where the daemon keeps the name on them. */
  readonly keep?: boolean;
  readonly session?: string;
  readonly allSandboxes: boolean;
  /** The name put on what the toolkit makes: `session`, or one made up. */
  readonly name: string;

  private connection: Connection;
  private definitions?: Promise<ToolDefinition[]>;
  private own = "";
  private ownPending?: Promise<{ id: string; note: string; failure?: ToolResult }>;
  /** The sandboxes of the toolkit that it has not removed. */
  private readonly started = new Map<string, Held>();
  /** The snapshots of the toolkit. */
  private readonly snapshots = new Set<string>();
  /**
   * The room the calls under way have set aside, in sandboxes and in GPUs.
   * What they start counts towards the caps from the moment a call is let
   * through.
   */
  private reserved = 0;
  private reservedGPUs = 0;
  /** Whether the daemon keeps the marks; undefined until the toolkit knows. */
  private marks?: boolean;
  /** By sandbox, the calls under way that can take long. */
  private readonly long = new Map<string, number>();
  private closed = false;

  constructor(options: ToolkitOptions = {}) {
    this.idleTimeout = options.idleTimeout ?? 1800;
    if (!(this.idleTimeout > 0)) throw new BoxforkError("idleTimeout must be more than zero");
    this.gpu = options.gpu ?? 0;
    if (this.gpu < 0) throw new BoxforkError("gpu cannot be negative");
    this.maxGPUs = options.maxGPUs ?? 0;
    if (this.maxGPUs < 0) throw new BoxforkError("maxGPUs cannot be negative");
    if (this.maxGPUs && this.gpu > this.maxGPUs) {
      throw new BoxforkError(`gpu ${this.gpu} is more than maxGPUs ${this.maxGPUs}: the toolkit's own sandbox could never start`);
    }
    if (options.session !== undefined && !(typeof options.session === "string" && NAME.test(options.session))) {
      throw new BoxforkError(`the session name ${JSON.stringify(options.session)} must be 1 to 64 letters, digits, '.', '_' or '-'`);
    }
    this.connection = new Connection(options);
    this.image = options.image;
    this.maxSandboxes = options.maxSandboxes ?? 16;
    this.session = options.session;
    this.allSandboxes = options.allSandboxes ?? false;
    this.keep = options.keep;
    this.name = options.session ?? [...crypto.getRandomValues(new Uint8Array(8))].map((b) => b.toString(16).padStart(2, "0")).join("");
  }

  private raw(): Promise<ToolDefinition[]> {
    if (!this.definitions) {
      this.definitions = this.connection.call<{ tools: ToolDefinition[] }>("GET", "/v1/tools").then((d) => d.tools);
      this.definitions.catch(() => { this.definitions = undefined; }); // a failure is not remembered
    }
    return this.definitions;
  }

  /**
   * The tool definitions, in the shape a model API expects.
   *
   * - `"openai"`: Chat Completions function tools. Most providers and local
   *   servers that say they are OpenAI-compatible take this shape.
   * - `"openai-responses"`: the flatter shape of the Responses API.
   * - `"anthropic"`: the Messages API.
   * - `"gemini"`: function declarations, for a tool's `functionDeclarations`.
   * - `"raw"`: as the daemon gives them.
   */
  async tools(format: ToolFormat = "openai"): Promise<JSONObject[]> {
    const defs = await this.raw();
    switch (format) {
      case "raw":
        return defs.map((d) => ({ ...d }));
      case "openai":
        return defs.map((d) => ({ type: "function", function: { name: d.name, description: d.description, parameters: d.input_schema } }));
      case "openai-responses":
        return defs.map((d) => ({ type: "function", name: d.name, description: d.description, parameters: d.input_schema }));
      case "anthropic":
        return defs.map((d) => ({ name: d.name, description: d.description, input_schema: d.input_schema }));
      case "gemini":
        // Its schema dialect is a subset that has no additionalProperties.
        return defs.map((d) => ({ name: d.name, description: d.description, parameters: strip(d.input_schema, new Set(["additionalProperties"])) }));
      default:
        throw new BoxforkError(`unknown format ${JSON.stringify(format)}; use openai, openai-responses, anthropic, gemini or raw`);
    }
  }

  private closedResult(): ToolResult {
    return new ToolResult("This toolkit has been closed and carries out no more calls. Make a new Toolkit.", undefined, true, "closed");
  }

  /**
   * Sets room aside for `want` more sandboxes holding `gpus` GPUs, or says
   * which cap the call would go over. `track` gives the room back.
   */
  private reserve(want: number, gpus: number): { full?: ToolResult; overGPUs: boolean } {
    if (this.closed) return { full: this.closedResult(), overGPUs: false };
    const have = this.started.size + this.reserved;
    if (this.maxSandboxes > 0 && have + want > this.maxSandboxes) {
      const starting = this.reserved ? `, counting ${this.reserved} being started now` : "";
      return {
        full: new ToolResult(
          `This session may have at most ${this.maxSandboxes} sandboxes at once and has ${have}${starting}. ` +
            "Remove one with sandbox_kill first; sandbox_list shows them.",
          undefined, true, "limit_reached"),
        overGPUs: false,
      };
    }
    const held = [...this.started.values()].reduce((n, h) => n + h.gpus, 0) + this.reservedGPUs;
    if (this.maxGPUs > 0 && gpus > 0 && held + gpus > this.maxGPUs) {
      let text = `This session may hold at most ${plural(this.maxGPUs, "GPU")} at once, and its sandboxes hold ${held}`;
      if (this.reservedGPUs) text += `, counting ${this.reservedGPUs} for sandboxes being started now`;
      text += `; this call needs ${gpus} more. `;
      const holders = [...this.started].filter(([, h]) => h.gpus > 0).map(([id, h]) => `${id} (${plural(h.gpus, "GPU")})`).sort();
      if (holders.length) {
        text += `They are held by ${holders.join(", ")}. A suspended sandbox keeps its share, as it takes its GPUs back on its next use. `;
      }
      text += "Remove a sandbox that holds GPUs with sandbox_kill first, or ask for fewer GPUs.";
      return { full: new ToolResult(text, undefined, true, "limit_reached"), overGPUs: true };
    }
    this.reserved += want;
    this.reservedGPUs += gpus;
    return { overGPUs: false };
  }

  /**
   * Sets room aside for a call, or refuses a call that would take the
   * toolkit over a cap.
   *
   * A sandbox that expired, or that somebody else removed, is found out only
   * on its next use. Before a call is refused for GPUs that such a sandbox
   * seems to hold, the daemon is asked.
   */
  private async room(want: number, gpus = 0): Promise<ToolResult | undefined> {
    const { full, overGPUs } = this.reserve(want, gpus);
    if (!overGPUs) return full;
    for (const [id, h] of [...this.started]) {
      if (h.gpus <= 0) continue;
      try {
        await this.connection.call("GET", sandboxPath(id));
      } catch (e) {
        if (!(e instanceof NotFound)) throw e;
        await this.track([], [id]);
      }
    }
    return this.reserve(want, gpus).full;
  }

  /**
   * Records what a call started, with the GPUs of each, and what it removed,
   * and gives back the room set aside for it.
   *
   * A sandbox started by a call that was still under way when the toolkit
   * was closed is removed here, as close() could not know of it. Those are
   * returned.
   */
  private async track(created: string[] = [], removed: string[] = [], lookedAfter = false, reserved: [number, number] = [0, 0],
    gpus = new Map<string, number>()): Promise<string[]> {
    this.reserved -= reserved[0];
    this.reservedGPUs -= reserved[1];
    const late = this.closed && !this.keeps() ? [...created] : [];
    if (!late.length) for (const id of created) this.started.set(id, { lookedAfter, gpus: gpus.get(id) ?? 0 });
    for (const id of removed) {
      this.started.delete(id);
      if (this.own === id) this.own = "";
    }
    await Promise.all(late.map(async (id) => {
      try {
        await this.connection.call("DELETE", sandboxPath(id));
      } catch (e) {
        if (e instanceof NotFound) return;
        if (!(e instanceof BoxforkError)) throw e;
        this.started.set(id, { lookedAfter, gpus: gpus.get(id) ?? 0 }); // listed, so that close() can be called again
      }
    }));
    return late;
  }

  /**
   * Takes a sandbox that carries the toolkit's name as the toolkit's. One
   * with an expiry is looked after as if the toolkit had started it; one
   * without is one somebody chose to keep.
   */
  private adopt(info: RawSandbox, gpus: number): void {
    if (!this.started.has(info.id)) this.started.set(info.id, { lookedAfter: info.expires_at != null, gpus });
  }

  /**
   * Whether a sandbox is the toolkit's. One it has not met is asked about:
   * it is the toolkit's if it carries the toolkit's name, which is how a
   * toolkit finds what an earlier one of the same name left.
   */
  private async owns(id: string): Promise<boolean> {
    if (this.started.has(id)) return true;
    let info: RawSandbox;
    try {
      info = await this.connection.call<RawSandbox>("GET", sandboxPath(id));
    } catch (e) {
      if (e instanceof NotFound) return false;
      throw e;
    }
    if (info.metadata?.[MARK_KEY] !== this.name) return false;
    this.adopt(info, (info.gpus ?? []).length);
    return true;
  }

  private async ownsSnapshot(id: string): Promise<boolean> {
    if (this.snapshots.has(id)) return true;
    let info: { metadata?: Record<string, string> };
    try {
      info = await this.connection.call("GET", "/v1/snapshots/" + encodeURIComponent(id));
    } catch (e) {
      if (e instanceof NotFound) return false;
      throw e;
    }
    if (info.metadata?.[MARK_KEY] !== this.name) return false;
    this.snapshots.add(id);
    return true;
  }

  /**
   * Holds the model to the toolkit's own sandboxes and snapshots. A call that
   * names any other gets the answer the daemon gives for one that does not
   * exist, so that the model learns nothing of what others have.
   */
  private async guard(name: string, args: JSONObject): Promise<ToolResult | undefined> {
    if (this.allSandboxes) return undefined;
    const props = ((await this.raw()).find((d) => d.name === name)?.input_schema.properties ?? {}) as JSONObject;
    const id = args.sandbox_id;
    // An id that is not a string is refused by the daemon for what it is.
    if ("sandbox_id" in props && typeof id === "string" && id && !(await this.owns(id))) {
      return new ToolResult(NO_SANDBOX, undefined, true, "sandbox_not_found");
    }
    for (const key of ["snapshot", "snapshot_id"]) {
      const snap = args[key];
      if (key in props && typeof snap === "string" && snap && !(await this.ownsSnapshot(snap))) {
        return new ToolResult(NO_SNAPSHOT, undefined, true, "snapshot_not_found");
      }
    }
    return undefined;
  }

  /**
   * Whether the daemon keeps the metadata of a tool call, as its tool
   * definitions say. A daemon of 0.4.1 and earlier says nothing of it and
   * refuses it: the toolkit then knows its own only from what it made.
   */
  private async canMark(): Promise<boolean> {
    if (this.marks !== undefined) return this.marks;
    const create = (await this.raw()).find((d) => d.name === "sandbox_create");
    const marks = create?.takes_metadata === true;
    const first = this.marks === undefined;
    this.marks = marks;
    if (first && !marks && this.session !== undefined) {
      console.warn(`boxfork: the daemon does not keep the name of a session on what the session makes, so a later toolkit named ${this.session} cannot take back its sandboxes; that needs a daemon of ${MARK_SINCE} or later`);
    }
    return marks;
  }

  /** Whether the toolkit leaves its sandboxes when it is closed. */
  private keeps(): boolean {
    return this.keep ?? (this.session !== undefined && this.marks !== false);
  }

  /** Puts the toolkit's name in the metadata of a call that makes a sandbox or a snapshot, over the caller's own keys. */
  private marked(args: JSONObject, own = false): void {
    const meta = args.metadata;
    if (meta !== undefined && meta !== null && (typeof meta !== "object" || Array.isArray(meta))) return; // the daemon says what is wrong
    const out: Record<string, unknown> = { ...(meta as JSONObject | null | undefined), [MARK_KEY]: this.name };
    delete out[OWN_KEY];
    if (own) out[OWN_KEY] = "true";
    args.metadata = out;
  }

  /** The toolkit's own sandbox that an earlier toolkit of the same name left: the newest, if there are several. */
  private async earlier(): Promise<RawSandbox | undefined> {
    const all = (await this.connection.call<{ sandboxes: RawSandbox[] }>("GET", "/v1/sandboxes")).sandboxes;
    return all.filter((s) => s.metadata?.[MARK_KEY] === this.name && s.metadata?.[OWN_KEY] === "true")
      .sort((a, b) => String(b.created_at).localeCompare(String(a.created_at)))[0];
  }

  /** Cuts the result of sandbox_list down to the toolkit's sandboxes. One that carries the toolkit's name is the toolkit's from now on. */
  private onlyOwn(res: RawResult): RawResult {
    const listed = (res.data as { sandboxes?: RawSandbox[] } | undefined)?.sandboxes;
    if (res.is_error || !Array.isArray(listed)) return res;
    const mine = listed.filter((s) => this.started.has(s.id) || s.metadata?.[MARK_KEY] === this.name);
    for (const s of mine) this.adopt(s, (s.gpus ?? []).length);
    const ids = new Set(mine.map((s) => s.id));
    // Each line describes one sandbox and starts with its id.
    const lines = (res.text ?? "").split("\n").filter((line) => ids.has(line.split("  ")[0]!));
    return { ...res, text: lines.join("\n") || "This session has no sandboxes.", data: { sandboxes: mine } };
  }

  /** Takes the ids of the sandboxes of others out of the text of gpu_list. That a GPU is taken is still said. */
  private async hideOthers(res: RawResult): Promise<RawResult> {
    let text = res.text ?? "";
    for (const g of (res.data as { gpus?: { sandbox_id?: string }[] } | undefined)?.gpus ?? []) {
      if (g.sandbox_id && !(await this.owns(g.sandbox_id))) text = text.split(g.sandbox_id).join("a sandbox of another session");
    }
    return { ...res, text };
  }

  /** How many GPUs a sandbox holds, as the toolkit counts them. */
  private async share(id: unknown): Promise<number> {
    if (typeof id !== "string") return 0;
    const held = this.started.get(id);
    if (held) return held.gpus;
    try {
      return ((await this.connection.call<RawSandbox>("GET", sandboxPath(id))).gpus ?? []).length;
    } catch (e) {
      if (!(e instanceof BoxforkError)) throw e;
      return 0; // the call that follows fails for it
    }
  }

  /** The sandboxes and GPUs a call to create or fork asks for, read as the daemon reads them. A count the daemon will refuse asks for none. */
  private async wanted(name: string, args: JSONObject): Promise<[number, number]> {
    if (name === "sandbox_create") return [1, Math.max(whole(args.gpu) ?? 0, 0)];
    const count = whole(args.count);
    const copies = count && count > 1 ? count : 1;
    // Left out or null: a copy has as many as its original.
    const each = args.gpu === undefined || args.gpu === null ? await this.share(args.sandbox_id) : Math.max(whole(args.gpu) ?? 0, 0);
    return [copies, copies * each];
  }

  private call(name: string, args: JSONObject): Promise<RawResult> {
    return this.connection.call<RawResult>("POST", "/v1/tools/" + encodeURIComponent(name), undefined, args);
  }

  /** The longest a call of the named tool can take, in seconds; of any tool with no name. */
  private async longest(name?: string): Promise<number> {
    return Math.max(0, ...(await this.raw()).filter((d) => name === undefined || d.name === name).map((d) => d.longest_seconds ?? 0));
  }

  /**
   * Makes a call, keeping the sandbox it runs in for as long as the call can
   * take. A sandbox's expiry is otherwise only pushed back when a call
   * returns, so a command longer than what was left would lose its sandbox
   * half-way.
   */
  private async held(name: string, args: JSONObject): Promise<RawResult> {
    const id = args.sandbox_id;
    if (typeof id !== "string" || !id || (await this.longest(name)) <= 0) return this.call(name, args);
    this.long.set(id, (this.long.get(id) ?? 0) + 1);
    try {
      await this.touch(id);
      return await this.call(name, args);
    } finally {
      const left = (this.long.get(id) ?? 0) - 1;
      if (left > 0) this.long.set(id, left);
      else this.long.delete(id);
    }
  }

  /**
   * The toolkit's own sandbox, found or started if there is none, with a
   * note for the model when it is not the one it had.
   */
  private ownSandbox(): Promise<{ id: string; note: string; failure?: ToolResult }> {
    if (this.own) return Promise.resolve({ id: this.own, note: "" });
    // Calls that arrive while the sandbox is being started wait for that one.
    if (this.ownPending) return this.ownPending.then((r) => ({ ...r, note: "" }));
    this.ownPending = (async () => {
      if (this.session !== undefined) {
        const found = await this.earlier();
        if (found) {
          // Suspended, it shows no GPUs: it was given the toolkit's.
          this.adopt(found, Math.max((found.gpus ?? []).length, this.gpu));
          this.own = found.id;
          return {
            id: found.id,
            note: `Sandbox ${found.id}, which an earlier session named ${this.session} started, is this session's sandbox again ` +
              "and is used whenever sandbox_id is left out. Its files are as that session left them.",
          };
        }
      }
      const full = await this.room(1, this.gpu);
      if (full) return { id: "", note: "", failure: full };
      let reserved: [number, number] = [1, this.gpu];
      try {
        const args: JSONObject = { timeout_seconds: this.idleTimeout };
        if (this.image) args.image = this.image;
        if (this.gpu) args.gpu = this.gpu;
        if (await this.canMark()) this.marked(args, true);
        const res = await this.call("sandbox_create", args);
        const id = !res.is_error && res.created?.length === 1 ? res.created[0]! : "";
        const late = await this.track(res.created, [], true, reserved, gpusOf(res));
        reserved = [0, 0];
        if (late.length) return { id: "", note: "", failure: this.closedResult() };
        if (!id) {
          return {
            id: "", note: "",
            failure: new ToolResult("A sandbox for this session could not be started. " + (res.text ?? ""), undefined, true, res.code || "failed"),
          };
        }
        this.own = id;
        return { id, note: `Sandbox ${id} was started for this session and is used whenever sandbox_id is left out.` };
      } finally {
        if (reserved[0] || reserved[1]) await this.track([], [], false, reserved);
      }
    })().finally(() => { this.ownPending = undefined; });
    return this.ownPending;
  }

  /**
   * Carries out one tool call and returns what to hand back to the model.
   *
   * `args` is the call's arguments as an object, or as the JSON text models
   * produce. A call that fails does not throw: the result says what went
   * wrong in words the model can act on, with `isError` set.
   */
  async runTool(name: string, args: unknown = {}, callId = ""): Promise<ToolResult> {
    const failed = (text: string, code: string) => new ToolResult(text, undefined, true, code, callId);
    try {
      const names = (await this.raw()).map((d) => d.name);
      if (typeof name !== "string" || !names.includes(name)) {
        // Said here: a name is part of an address, and one that is not a
        // tool's is not sent anywhere.
        return failed(`There is no tool named ${JSON.stringify(name) ?? String(name)}. The tools are: ${names.join(", ")}.`, "unknown_tool");
      }
      return await this.run(name, args, callId, failed);
    } catch (e) {
      if (e instanceof APIError) return failed(`The boxfork daemon refused the call: ${e.message}`, e.code);
      if (e instanceof BoxforkError) return failed(e.message, "unreachable");
      throw e;
    }
  }

  private async run(name: string, given: unknown, callId: string, failed: (text: string, code: string) => ToolResult): Promise<ToolResult> {
    if (given === undefined || given === null || given === "") given = {};
    if (typeof given === "string") {
      try {
        given = JSON.parse(given);
      } catch (e) {
        return failed(`Invalid arguments: they are not valid JSON (${(e as Error).message}).`, "invalid_request");
      }
    }
    if (!given || typeof given !== "object" || Array.isArray(given)) {
      return failed("Invalid arguments: they must be a JSON object.", "invalid_request");
    }
    const args: JSONObject = { ...(given as JSONObject) };
    const withId = (r: ToolResult) => new ToolResult(r.text, r.data, r.isError, r.code, callId);
    if (this.closed) return withId(this.closedResult());

    const refusal = await this.guard(name, args);
    if (refusal) return withId(refusal);

    let note = "";
    const sessionTools = new Set((await this.raw()).filter((d) => d.session_sandbox).map((d) => d.name));
    // Left out, null or empty, the toolkit's own sandbox is meant. A
    // sandbox_id of any other kind is the daemon's to refuse.
    const own = sessionTools.has(name) && (args.sandbox_id === undefined || args.sandbox_id === null || args.sandbox_id === "");
    if (own) {
      const found = await this.ownSandbox();
      if (found.failure) return withId(found.failure);
      args.sandbox_id = found.id;
      note = found.note;
    }

    // A sandbox the model starts without choosing a timeout is looked after
    // by the toolkit: it lives while it is used.
    let lookedAfter = false;
    let reserved: [number, number] = [0, 0];
    if (name === "sandbox_create" || name === "sandbox_fork") {
      const want = await this.wanted(name, args);
      const full = await this.room(...want);
      if (full) return withId(full);
      reserved = want;
      if (!("timeout_seconds" in args)) {
        args.timeout_seconds = this.idleTimeout;
        lookedAfter = true;
      }
      // A copy of the toolkit's own sandbox is not its own sandbox: the
      // copies get the toolkit's marks and no others.
      if (await this.canMark()) this.marked(args);
    } else if (name === "sandbox_snapshot" && (await this.canMark())) {
      this.marked(args);
    }

    let res: RawResult;
    let late: string[];
    try {
      res = await this.held(name, args);
      if (own && res.code === "sandbox_not_found") {
        // The toolkit's sandbox expired or was removed behind its back. The
        // call did nothing, so it is safe to make again in a new one.
        const gone = args.sandbox_id as string;
        await this.track([], [gone]);
        const { id, failure } = await this.ownSandbox();
        if (failure) return withId(failure);
        args.sandbox_id = id;
        res = await this.held(name, args);
        note = `The session's sandbox ${gone} no longer existed (it expired or was removed), so a new, empty one, ${id}, was started. Files from before are gone.`;
      }
      late = await this.track(res.created, res.removed, lookedAfter, reserved, gpusOf(res));
      reserved = [0, 0];
    } finally {
      if (reserved[0] || reserved[1]) await this.track([], [], false, reserved);
    }
    if (late.length) {
      return failed(`The toolkit was closed while this call was under way, so what the call started was removed again: ${late.join(", ")}.`, "closed");
    }
    if (name === "sandbox_snapshot" && !res.is_error) {
      const snap = (res.data as { snapshot_id?: string } | undefined)?.snapshot_id;
      if (snap) this.snapshots.add(snap);
    }
    if (!this.allSandboxes && name === "sandbox_list") res = this.onlyOwn(res);
    else if (!this.allSandboxes && name === "gpu_list") res = await this.hideOthers(res);
    await this.touch(args.sandbox_id);
    const text = note ? note + "\n\n" + (res.text ?? "") : (res.text ?? "");
    return new ToolResult(text, res.data, Boolean(res.is_error), res.code ?? "", callId);
  }

  /**
   * Pushes back the expiry of a sandbox the toolkit looks after: to the idle
   * time from now, and by as much more as a call can take for as long as one
   * that can take long is under way in it.
   */
  private async touch(id: unknown): Promise<void> {
    if (typeof id !== "string" || !this.started.get(id)?.lookedAfter) return;
    const more = (await this.longest().catch(() => 0));
    const seconds = this.idleTimeout + ((this.long.get(id) ?? 0) > 0 ? more : 0);
    try {
      await this.connection.call("POST", sandboxPath(id, "/timeout"), undefined, { timeout_seconds: seconds });
    } catch (e) {
      if (!(e instanceof BoxforkError)) throw e; // one that is gone is found out on its next use
    }
  }

  /**
   * Carries out a tool call as a model API returned it.
   *
   * Takes the tool-call objects of the common APIs: Chat Completions
   * (`call.function.name` and `.arguments`), Responses (`name`, `arguments`,
   * `call_id`), Messages (`name`, `input`, `id`) and Gemini (`name`, `args`).
   * The result carries the call's id, for the message that hands it back.
   */
  async runToolCall(call: unknown): Promise<ToolResult> {
    const c = (call ?? {}) as Record<string, unknown>;
    const callId = String(c.call_id ?? c.id ?? "");
    const fn = c.function as Record<string, unknown> | undefined;
    const name = fn ? fn.name : c.name;
    const args = fn ? fn.arguments : (c.input ?? c.arguments ?? c.args);
    if (typeof name !== "string" || !name) {
      return new ToolResult("The tool call names no tool.", undefined, true, "invalid_request", callId);
    }
    return this.runTool(name, args, callId);
  }

  /**
   * For a model without tool calling: runs the code in its reply.
   *
   * Finds the fenced code blocks marked python, bash, sh or javascript in
   * `text`, runs each in turn in the toolkit's own sandbox, and returns their
   * output as text to send back to the model. Returns undefined if the reply
   * holds no such block. Blocks in other languages, or with no language, are
   * left alone: they are usually output or examples.
   */
  async runCodeBlocks(text: string, options: { timeout?: number; workdir?: string } = {}): Promise<string | undefined> {
    const workdir = trimSlashes(options.workdir ?? "/tmp");
    const outputs: string[] = [];
    let n = 0;
    for (const match of text.matchAll(FENCE)) {
      n++;
      const lang = match[1] ?? "";
      const code = match[2] ?? "";
      const runner = RUNNERS[lang.toLowerCase()];
      if (!runner || !code.trim()) continue;
      const path = `${workdir}/boxfork-block-${n}-${runner[0]}`;
      const written = await this.runTool("sandbox_write_file", { path, content: code });
      if (written.isError) {
        outputs.push(`[block ${n}, ${lang}] could not be run: ${written.text}`);
        continue;
      }
      const ran = await this.runTool("sandbox_exec", { command: runner[1](path), timeout_seconds: options.timeout ?? 120 });
      outputs.push(`[block ${n}, ${lang}]\n${ran.text}`);
    }
    return outputs.length ? outputs.join("\n\n") : undefined;
  }

  /** The sandboxes this toolkit started and has not removed. */
  get sandboxes(): string[] {
    return [...this.started.keys()];
  }

  /**
   * Removes the sandboxes the toolkit started, unless it was told to keep them.
   *
   * From here on the toolkit carries out no more calls, and what a call still
   * under way starts is removed as soon as that call returns.
   *
   * Every sandbox is tried. If some could not be removed, throws
   * BoxforkError naming them; they stay in `sandboxes`, so `close()` can be
   * called again, and otherwise they expire on their own.
   */
  async close(): Promise<void> {
    this.closed = true;
    if (this.keeps()) return;
    const left: string[] = [];
    await Promise.all(this.sandboxes.map(async (id) => {
      try {
        await this.connection.call("DELETE", sandboxPath(id));
      } catch (e) {
        // Already gone is what was wanted.
        if (!(e instanceof NotFound)) {
          if (!(e instanceof BoxforkError)) throw e;
          left.push(`${id} (${e.message})`);
          return;
        }
      }
      await this.track([], [id]);
    }));
    if (left.length) {
      throw new BoxforkError("these sandboxes could not be removed and are left to expire: " + left.sort().join("; "));
    }
  }

  /** Lets `await using kit = new Toolkit()` close the toolkit at the end of the block. */
  async [Symbol.asyncDispose](): Promise<void> {
    await this.close();
  }
}
