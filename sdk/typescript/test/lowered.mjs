// Lowers the two timeouts of Node's fetch from 300 seconds to one second,
// for long.test.ts: a command that prints nothing for 3 seconds then stands
// for one that prints nothing for more than 300 seconds. It replaces the
// dispatcher in the global that Node's own fetch reads, with one of the same
// class: undici 8 (Node 26) reads the second global, an earlier undici the
// first. Under `node --import`, before the program.
await fetch("data:,").then((r) => r.arrayBuffer());
const major = Number(process.versions.undici?.split(".")[0] ?? 0);
const key = Symbol.for(major >= 8 ? "undici.globalDispatcher.2" : "undici.globalDispatcher.1");
if (!globalThis[key]) throw new Error("this Node shows no dispatcher of its fetch");
globalThis[key] = new globalThis[key].constructor({ headersTimeout: 1000, bodyTimeout: 1000 });
