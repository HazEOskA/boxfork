// One command that prints nothing for a long time, through the TypeScript
// SDK, for scripts/proof/long-command.sh. It runs under Node with the SDK
// that tsc builds and under Bun with the SDK from src.
//
//   node long_command_client.mjs <sdk> <run|stream|tool|steps> <seconds> <marker>
//
// The command writes "start" to the marker, and "end" at its end. The line
// of JSON that this prints says what the caller got, and after how long.
const [sdkPath, mode, seconds, marker] = process.argv.slice(2);
const sdk = await import(sdkPath);
const cmd = `echo start >> ${marker}; sleep ${seconds}; echo end >> ${marker}`;
const t0 = performance.now();
const print = (o) => console.log(JSON.stringify({ at: Math.round((performance.now() - t0) / 1000), ...o }));
try {
  if (mode === "tool") {
    const kit = new sdk.Toolkit();
    try {
      const r = await kit.runTool("sandbox_exec", { command: cmd, timeout_seconds: Number(seconds) + 120 });
      print(r.isError ? { error: r.text } : { result: r.data.exit_code });
    } finally {
      await kit.close();
    }
  } else if (mode === "steps") {
    const out = await sdk.runSteps([cmd], { timeout: Number(seconds) + 300 });
    print({ result: out.results[0].exitCode });
  } else {
    const sbx = await sdk.Sandbox.create({ timeout: Number(seconds) + 300 });
    try {
      print({ result: (await sbx.run(cmd, mode === "stream" ? { onStdout: () => {} } : {})).exitCode });
    } finally {
      await sbx.kill();
    }
  }
} catch (e) {
  print({ error: `${e?.constructor?.name}: ${e?.message}` });
}
