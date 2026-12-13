import { APIError, BoxforkError, DaemonUnreachable, GPUCheckFailed, NotFound } from "./errors.js";
import { Connection } from "./http.js";
import { CommandError, type CommandResult, type CreateOptions, type RawSnapshot, Sandbox, Snapshot } from "./sandbox.js";

/** The metadata key that each snapshot of a `runSteps` task carries. Its value is the id of that one task. */
export const MARK = "boxfork.run_steps";

/** The command that asks a sandbox whether it is still there. */
const PROBE = "true";

/** What a `runSteps` task did. */
export interface StepsResult {
  /** The result of each step, in the sequence of the steps. For a step that ran two times it is the result of the run that completed. */
  results: CommandResult[];
  /** How many new sandboxes the helper started after an end of a sandbox. */
  restarts: number;
}

export interface RunStepsOptions extends CreateOptions {
  /** How many new sandboxes the helper can start after an end of a sandbox. Default 3. */
  maxRestarts?: number;
  /**
   * Stops the task. The helper removes the sandbox and the snapshots of the
   * task, and then the reason of the signal reaches the caller. A step that
   * runs stops at once; a create or a save of the files ends first.
   */
  signal?: AbortSignal;
}

/**
 * A step of `runSteps` failed for a reason of its own: an exit code that is
 * not 0, or a signal. The sandbox still ran, so a new sandbox does not help
 * and the helper does not run the step again.
 */
export class StepFailed extends CommandError {
  constructor(
    /** The number of the step, from 1. */
    readonly step: number,
    /** The command of the step. */
    readonly command: string | string[],
    result: CommandResult,
    /** The result of each step that completed before this one. The helper deletes its snapshots, so these results are what is left of those steps. */
    readonly completed: CommandResult[] = [],
  ) {
    super(result, `step ${step} (${JSON.stringify(command)})`);
  }
}

/** The sandbox of a `runSteps` task ended more times than `maxRestarts` permits. */
export class TooManyRestarts extends BoxforkError {
  constructor(
    /** The number of the step, from 1. */
    readonly step: number,
    /** The command of the step. */
    readonly command: string | string[],
    /** How many new sandboxes the helper started. */
    readonly restarts: number,
    /** The error of the last end, as far as the daemon gives it. */
    readonly reason: BoxforkError,
    /** The result of each step that completed. */
    readonly completed: CommandResult[] = [],
  ) {
    const ended = restarts
      ? `its sandbox ended again after ${restarts} new ones, which is the limit of maxRestarts; of the last end the daemon said`
      : "its sandbox ended, and maxRestarts is 0; of that end the daemon said";
    super(`step ${step} (${JSON.stringify(command)}) did not finish: ${ended}: ${reason.message}`);
  }
}

/**
 * What a `runSteps` task could not remove.
 *
 * After a task that completed, the caller gets this in place of the result,
 * and `result` holds what the task did. After a task that failed or was
 * stopped, the error of the task reaches the caller and this one is its
 * `cause`.
 *
 * A sandbox stays until its timeout, and a snapshot stays. Remove them with
 * `(await Sandbox.connect(id)).kill()` and `Snapshot.list()`: delete each
 * snapshot whose `metadata` holds `mark`.
 */
export class LeftBehind extends BoxforkError {
  /** The ids of the sandboxes that the helper could not kill. */
  readonly sandboxes: string[];
  /** The ids of the snapshots that the helper could not delete. */
  readonly snapshots: string[];

  constructor(
    sandboxes: string[],
    snapshots: string[],
    /** The first error of the daemon that stopped the removal. */
    readonly reason: BoxforkError,
    /** The metadata that each snapshot of the task carries. It finds a snapshot whose id the helper never heard. */
    readonly mark: Record<string, string>,
    /** What the task did, for a task that completed; undefined for one that failed. */
    readonly result?: StepsResult,
  ) {
    const stays = [
      sandboxes.length ? "the sandboxes " + sandboxes.join(", ") : "",
      snapshots.length ? "the snapshots " + snapshots.join(", ") : "",
    ].filter(Boolean).join(" and ");
    super(`runSteps could not remove everything that it made: ${stays || "it cannot say what stays"}; ` +
      `the reason: ${reason.message}. Each snapshot of the task has the metadata ${JSON.stringify(mark)}.`);
    this.sandboxes = [...sandboxes];
    this.snapshots = [...snapshots];
  }
}

/**
 * Which step of a task is next, and what an error of a step means. It holds
 * the policy of `runSteps` and does no input or output.
 */
class StepPlan {
  readonly results: CommandResult[] = [];
  /**
   * The result of the step that ran, until the files of that step are saved.
   * The step is not done while this holds it: the sandbox can end during the
   * save, and the files of the step go with it.
   */
  private ran?: CommandResult;
  /** How many new sandboxes the task started. */
  restarts = 0;

  constructor(readonly steps: (string | string[])[], readonly maxRestarts: number) {}

  get done(): boolean {
    return this.results.length === this.steps.length;
  }

  /** The command of the step that is next. */
  get command(): string | string[] {
    return this.steps[this.results.length]!;
  }

  /**
   * Records a step that ran, which `stepSaved` makes final. It throws
   * StepFailed when the step failed for a reason of its own. It gives true
   * when the files of the sandbox must be saved, which is after each step
   * but the last one: nothing needs the files after the last step.
   */
  stepDone(result: CommandResult): boolean {
    if (!result.ok) throw new StepFailed(this.results.length + 1, this.command, result, [...this.results]);
    this.ran = result;
    return this.results.length + 1 < this.steps.length;
  }

  /** The files of the step that ran are safe, so the step is done. */
  stepSaved(): void {
    this.results.push(this.ran!);
    this.ran = undefined;
  }

  /**
   * Counts one new sandbox for the step that is next. It throws
   * TooManyRestarts at the limit of `maxRestarts`. A step that ran but whose
   * files are not saved is not done, so it runs again in the new sandbox.
   */
  restarting(error: BoxforkError): void {
    if (this.restarts >= this.maxRestarts) {
      throw new TooManyRestarts(this.results.length + 1, this.command, this.restarts, error, [...this.results]);
    }
    this.restarts++;
    this.ran = undefined;
  }

  result(): StepsResult {
    return { results: [...this.results], restarts: this.restarts };
  }
}

/**
 * Whether an error of a step is the end of its sandbox: true it is, false it
 * is not, and undefined the sandbox itself must answer.
 *
 * A 404 is the one answer that says the sandbox is gone. A daemon that cannot
 * be reached says nothing about the sandbox. `gpu_check_failed` says the
 * sandbox is still there (suspended on a failed wake). Each other error can
 * come from the command or from an end of the sandbox, and only the sandbox
 * tells the two apart.
 */
function sandboxEnded(e: BoxforkError): boolean | undefined {
  if (e instanceof NotFound) return true;
  if (e instanceof DaemonUnreachable || e instanceof GPUCheckFailed) return false;
  return undefined;
}

/**
 * Whether the answer to the probe says that the sandbox is gone. `e` is the
 * error of the probe, or undefined when the sandbox ran it.
 *
 * A sandbox that is gone gives one of two answers: a 404, or 500 `internal`
 * while the daemon still has a record of a container that stopped. Each
 * other answer is about something else, such as the key, a sandbox that
 * somebody paused, or a cluster that a control service cannot reach, so the
 * code and not the status tells them apart.
 */
function probeEnded(e: BoxforkError | undefined): boolean {
  if (e === undefined || e instanceof DaemonUnreachable || e instanceof GPUCheckFailed) return false;
  return e instanceof NotFound || (e instanceof APIError && e.code === "internal");
}

/**
 * Runs a long task in steps, and continues in a new sandbox when the sandbox
 * ended.
 *
 * The steps run in order in one sandbox. After each step but the last one,
 * the helper saves the files of the sandbox as a snapshot. A step is done
 * when its files are saved. When a step loses its sandbox, before or during
 * that save, the helper starts a new sandbox from the last snapshot and runs
 * that step again. At the end it kills the sandbox and deletes its snapshots,
 * also when the task fails or is stopped:
 *
 *     const out = await runSteps(["python3 prepare.py", "python3 train.py"],
 *       { image: "python:3.12", timeout: 3600, maxRestarts: 3 });
 *     console.log(out.results.at(-1)!.stdout, out.restarts);
 *
 * The options are those of `Sandbox.create`, for each sandbox of the task,
 * with the last snapshot in place of the image for a new one. `timeout` is the
 * lifetime of each sandbox, and not a limit for the task or for one step.
 *
 * It throws StepFailed when a step fails for a reason of its own, and
 * TooManyRestarts after `maxRestarts` new sandboxes. Each other error of the
 * daemon reaches the caller as it is, because only an end of the sandbox
 * starts a new one. Each snapshot of the task carries the metadata
 * `boxfork.run_steps` with the id of the task, and the cleanup deletes each
 * snapshot of that mark. LeftBehind says what a cleanup that fails gives.
 */
export async function runSteps(steps: (string | string[])[], options: RunStepsOptions = {}): Promise<StepsResult> {
  if (typeof steps === "string") throw new TypeError("steps is a list of commands, and not one string");
  if (!steps.length) throw new TypeError("give at least one step");
  const maxRestarts = options.maxRestarts ?? 3;
  if (maxRestarts < 0) throw new TypeError("maxRestarts is 0 or more");
  const plan = new StepPlan([...steps], maxRestarts);
  const { signal, maxRestarts: _, ...given } = options;
  // Read one time: a caller that changes its options while the task runs does not change the next sandbox.
  const create: CreateOptions = { ...given, volumes: given.volumes ? [...given.volumes] : undefined };
  const mark = { [MARK]: taskId() };
  let start = create.snapshot; // of the caller: the helper does not delete it
  signal?.throwIfAborted();
  let sandbox = await Sandbox.create(create);
  const boxes = [sandbox]; // what the helper must remove at the end
  const made: Snapshot[] = [];
  try {
    while (!plan.done) {
      signal?.throwIfAborted();
      try {
        if (plan.stepDone(await stoppable(sandbox.run(plan.command), signal))) {
          made.push(await sandbox.snapshot({ metadata: mark }));
          await dropSpare(made, [idOf(start), made.at(-1)!.id]);
        }
        plan.stepSaved();
      } catch (error) {
        // A step that failed ran in its sandbox, so a new sandbox does not help.
        if (error instanceof StepFailed || !(error instanceof BoxforkError)) throw error;
        const ended = sandboxEnded(error) ?? probeEnded(await probe(sandbox, signal));
        if (!ended) throw error; // the sandbox answers, so the step itself failed
        plan.restarting(error);
        if ((await gone(() => sandbox.kill())) === undefined) boxes.splice(boxes.indexOf(sandbox), 1);
        start = made.at(-1) ?? start;
        await dropSpare(made, [idOf(start)]);
        signal?.throwIfAborted();
        sandbox = await Sandbox.create(restartOptions(create, start));
        boxes.push(sandbox);
      }
    }
  } catch (first) {
    const left = await removeAll(boxes, made, mark, create);
    if (left) rideWith(first, left);
    throw first;
  }
  const done = plan.result();
  const left = await removeAll(boxes, made, mark, create, done);
  if (left) throw left;
  return done;
}

function taskId(): string {
  return [...crypto.getRandomValues(new Uint8Array(8))].map((b) => b.toString(16).padStart(2, "0")).join("");
}

function idOf(snapshot: string | Snapshot | undefined): string | undefined {
  return typeof snapshot === "string" ? snapshot : snapshot?.id;
}

/**
 * The options for the next sandbox of a task: the files of the snapshot, or
 * the image again while there is no snapshot. The daemon refuses an image
 * and a snapshot together.
 */
function restartOptions(options: CreateOptions, snapshot: string | Snapshot | undefined): CreateOptions {
  if (!snapshot) return options;
  const { image: _, ...rest } = options;
  return { ...rest, snapshot };
}

/**
 * A call that the signal stops at once. The call goes on, and the cleanup
 * that follows kills its sandbox, so its own end is not wanted: it is caught
 * here, and not left for the runtime to report.
 */
function stoppable<T>(call: Promise<T>, signal: AbortSignal | undefined): Promise<T> {
  if (!signal) return call;
  call.catch(() => {});
  return new Promise<T>((ok, no) => {
    const stop = () => no(signal.reason);
    if (signal.aborted) return stop();
    signal.addEventListener("abort", stop, { once: true });
    call.then(ok, no).finally(() => signal.removeEventListener("abort", stop));
  });
}

/** Asks a sandbox to run a command, to see whether it is still there. */
async function probe(sandbox: Sandbox, signal: AbortSignal | undefined): Promise<BoxforkError | undefined> {
  try {
    await stoppable(sandbox.run(PROBE), signal);
  } catch (e) {
    if (e instanceof BoxforkError) return e;
    throw e;
  }
  return undefined;
}

/** Removes one thing and gives the error that stopped it, or undefined when the thing is gone. A thing that was gone already is gone. */
async function gone(remove: () => Promise<unknown>): Promise<BoxforkError | undefined> {
  try {
    await remove();
  } catch (e) {
    if (e instanceof NotFound) return undefined;
    if (e instanceof BoxforkError) return e;
    throw e;
  }
  return undefined;
}

/** Deletes the snapshots of a task that nothing needs now. One that the daemon refuses stays in the list, for the end of the task. */
async function dropSpare(made: Snapshot[], keep: (string | undefined)[]): Promise<void> {
  for (const snap of [...made]) {
    if (!keep.includes(snap.id) && (await gone(() => snap.delete())) === undefined) made.splice(made.indexOf(snap), 1);
  }
}

/**
 * Removes everything that a task made. It gives undefined when nothing is
 * left, and a LeftBehind with the ids and the first error of the daemon when
 * something is.
 *
 * The sandboxes go first: the daemon refuses to delete a snapshot while a
 * sandbox that was created from it exists. Then the snapshots that the
 * helper has, and then each other snapshot that carries the mark of the
 * task: a save whose answer was lost leaves one of those.
 */
async function removeAll(boxes: Sandbox[], made: Snapshot[], mark: Record<string, string>, options: CreateOptions,
  result?: StepsResult): Promise<LeftBehind | undefined> {
  const kept: string[] = [];
  const stays: string[] = [];
  const reasons: BoxforkError[] = [];
  const known = new Set(made.map((snap) => snap.id));
  for (const sandbox of [...boxes]) {
    const error = await gone(() => sandbox.kill());
    if (error === undefined) boxes.splice(boxes.indexOf(sandbox), 1);
    else {
      kept.push(sandbox.id);
      reasons.push(error);
    }
  }
  for (const snap of [...made]) {
    const error = await gone(() => snap.delete());
    if (error === undefined) made.splice(made.indexOf(snap), 1);
    else {
      stays.push(snap.id);
      reasons.push(error);
    }
  }
  // A control service in front of several clusters names each cluster that
  // did not answer the list. A snapshot of the task can be there, so such a
  // list is not a complete one.
  let silent: string[] = [];
  let rest: Snapshot[] = [];
  try {
    const conn = new Connection(options);
    const answer = await conn.call<{ snapshots: RawSnapshot[]; unreachable?: string[] }>("GET", "/v1/snapshots");
    silent = answer.unreachable ?? [];
    rest = answer.snapshots.map((s) => new Snapshot(s, conn)).filter((snap) => snap.metadata[MARK] === mark[MARK] && !known.has(snap.id));
  } catch (error) {
    if (!(error instanceof BoxforkError)) throw error;
    reasons.push(error);
  }
  for (const snap of rest) {
    const error = await gone(() => snap.delete());
    if (error !== undefined) {
      stays.push(snap.id);
      reasons.push(error);
    }
  }
  if (silent.length) {
    reasons.push(new BoxforkError(`the list of the snapshots left out the cluster ${silent.join(", ")}, which did not answer; ` +
      "a snapshot of this task can still be there"));
  }
  return reasons.length ? new LeftBehind(kept, stays, reasons[0]!, mark, result) : undefined;
}

/**
 * Makes `left` the `cause` of the error of the task. The error of the task is
 * the one the caller must see, and a stop always wins, so what is left rides
 * with it. A cause that the error had already moves to `left`, so the chain
 * keeps it.
 */
function rideWith(first: unknown, left: LeftBehind): void {
  if (typeof first !== "object" || first === null) return;
  try {
    const prior = (first as { cause?: unknown }).cause;
    if (prior !== undefined) Object.defineProperty(left, "cause", { value: prior, configurable: true, writable: true });
    Object.defineProperty(first, "cause", { value: left, configurable: true, writable: true });
  } catch {
    // A frozen error cannot carry it.
  }
}
