// Lowers the two timeouts of Node's fetch from 300 seconds to one second,
// for long.test.ts: a command that prints nothing for 3 seconds then stands
// for one that prints nothing for more than 300 seconds. It replaces the
// dispatcher that Node's own fetch reads, with one of the same class. Under
// `node --import`, before the program.
await fetch("data:,").then((r) => r.arrayBuffer());
const key = [Symbol.for("undici.globalDispatcher.2"), Symbol.for("undici.globalDispatcher.1")].find((k) => globalThis[k]);
if (!key) throw new Error("this Node shows no dispatcher of its fetch");
const Dispatcher = globalThis[key].constructor;
globalThis[key] = new Dispatcher({ headersTimeout: 1000, bodyTimeout: 1000 });
