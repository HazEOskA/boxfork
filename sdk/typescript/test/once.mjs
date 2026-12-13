// The client side of once.test.ts, in a program of its own: under Bun with
// the SDK from src, and under Node with the SDK that tsc builds. Each call
// that changes something comes after a call that changes nothing, so that the
// runtime holds a kept connection to the daemon when the call goes out. It
// prints one line for each call, so that a call that never ends shows.
const [sdkPath, local] = process.argv.slice(2);
const sdk = await import(sdkPath);
// Node's fetch takes a connection back a moment after it read the answer.
const settle = () => new Promise((ok) => setTimeout(ok, 50));

const sbx = await sdk.Sandbox.connect("sbx_1");
await settle();
await sbx.info();
const [pool] = await sdk.Pool.list();
await settle();
const calls = {
  run: () => sbx.run("echo one"),
  pause: () => sbx.pause(),
  write: () => sbx.files.write("/work/a.txt", "one"),
  upload: () => sbx.files.upload(local, "/work/b.txt"),
  resize: () => pool.resize(2),
  kill: () => sbx.kill(),
};
for (const [name, call] of Object.entries(calls)) {
  await sbx.info();
  await settle();
  try {
    await call();
    console.log(JSON.stringify({ name, ok: true }));
  } catch (e) {
    console.log(JSON.stringify({ name, kind: e.constructor.name, message: e.message }));
  }
}
