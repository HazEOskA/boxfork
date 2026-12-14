// Hides the dispatcher of Node's fetch from the SDK, for long.test.ts, as a
// later Node that renames its undocumented globals would. Node's own fetch
// still reads them, with the limit that lowered.mjs set. The SDK finds them
// through the version of undici, so this removes that version. Under
// `node --import`, after lowered.mjs.
delete process.versions.undici;
if (process.versions.undici) throw new Error("this Node keeps the version of undici");
