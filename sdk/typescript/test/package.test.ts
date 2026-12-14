// The package that a release gives to npm carries the licence of the
// repository, as the packages of the Python SDK do.
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";

const SDK = join(import.meta.dir, "..");

test("the package carries the licence of the repository", () => {
  const packed = Bun.spawnSync([process.execPath, "pm", "pack", "--dry-run"], { cwd: SDK });
  const said = packed.stdout.toString() + packed.stderr.toString();
  expect([packed.exitCode, said]).toEqual([0, expect.stringMatching(/^packed \S+ LICENSE$/m)]);
  expect(readFileSync(join(SDK, "LICENSE"), "utf8")).toBe(readFileSync(join(SDK, "..", "..", "LICENSE"), "utf8"));
});
