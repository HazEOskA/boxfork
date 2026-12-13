// Programs on a port that a sandbox of the test server reaches, and a local
// client of a forward. The engine of that server runs the helper in its own
// process on this machine, so a port of this machine is a port of the
// sandbox. Both use the sockets of Bun: its node:net reads a reset as an
// ordinary end and sends none, and these tests are about the two ends.

/* The part of a socket of Bun that the tests use. */
export interface Sock {
  write(data: Uint8Array | string): number;
  shutdown(halfClose?: boolean): void;
  end(): void;
  terminate(): void;
  pause(): void;
  resume(): void;
  data: Record<string, unknown>;
}

export interface Program {
  port: number;
  stop(): void;
}

/** What a program does with a connection: called on its start, on each piece of input, and at the end of the input. */
export interface Serve {
  open?(c: Sock): void;
  data?(c: Sock, piece: Uint8Array): void;
  end?(c: Sock): void;
}

/** A part of an answer, which some programs send. */
export const PART = "part of an answer";

/** Writes all of `data`, a piece at a time as the socket takes it. */
export function writeAll(c: Sock, data: Uint8Array): void {
  const out = (c.data.out ??= []) as Uint8Array[];
  out.push(data);
  flush(c);
}

function flush(c: Sock): void {
  const out = c.data.out as Uint8Array[] | undefined;
  while (out?.length) {
    const n = c.write(out[0]!);
    if (n < out[0]!.length) {
      out[0] = out[0]!.subarray(Math.max(n, 0));
      return;
    }
    out.shift();
  }
  (c.data.drained as (() => void) | undefined)?.();
}

/** A program on a free port of 127.0.0.1, or on `port`. */
export function program(serve: Serve, port = 0): Program {
  const listener = Bun.listen<Record<string, unknown>>({
    hostname: "127.0.0.1", port, allowHalfOpen: true,
    socket: {
      open(c) {
        c.data = {};
        serve.open?.(c as unknown as Sock);
      },
      data: (c, piece) => serve.data?.(c as unknown as Sock, new Uint8Array(piece)),
      drain: (c) => flush(c as unknown as Sock),
      end: (c) => serve.end?.(c as unknown as Sock),
      error() {},
    },
  });
  return { port: listener.port, stop: () => listener.stop(true) };
}

/** It sends back what it gets. */
export const echo: Serve = { data: (c, piece) => writeAll(c, piece), end: (c) => c.shutdown() };

/** It answers nothing and holds its connection open, as a WebSocket with no traffic does. */
export const silent: Serve = {};

/** It sends a part of an answer and then says nothing, so that only the end of the sandbox ends the bridge. */
export const aPartThenSilence: Serve = { open: (c) => void c.write(PART) };

/**
 * It sends a part of 192 KiB, more than a client takes in before it stops
 * reading, and then reads all it gets: so a client that sends and reads
 * nothing goes on sending, and nothing waits in the daemon.
 */
export const aBigPartThenReadsAll: Serve = { open: (c) => writeAll(c, new Uint8Array(192 << 10)) };

/**
 * It sends a part of an answer and resets its connection when the client
 * sends a byte, as a program that crashes does. The byte is the handshake:
 * a reset drops what the other side did not read yet, and the part must
 * reach the client first.
 */
export const aPartThenAReset: Serve = { open: (c) => void c.write(PART), data: (c) => c.terminate() };

/** An HTTP answer, as a program in a sandbox gives one. */
export const page: Serve = {
  data(c, piece) {
    c.data.head = ((c.data.head as string) ?? "") + new TextDecoder().decode(piece);
    if (!(c.data.head as string).includes("\r\n\r\n") || c.data.answered) return;
    c.data.answered = true;
    const body = "hello from the sandbox";
    c.data.drained = () => c.end();
    writeAll(c, new TextEncoder().encode(`HTTP/1.1 200 OK\r\nContent-Length: ${body.length}\r\nConnection: close\r\n\r\n${body}`));
  },
};

/** It answers how many bytes it read, once its input ended. */
export const readAllThenAnswer: Serve = {
  data: (c, piece) => void (c.data.n = ((c.data.n as number) ?? 0) + piece.length),
  end(c) {
    c.write(`read ${(c.data.n as number) ?? 0} bytes`);
    c.end();
  },
};

/** It answers how many bytes it read, once it has `count` or its input ends; it needs no end of its input. */
export function countThisManyThenAnswer(count: number): Serve {
  const answer = (c: Sock) => {
    if (c.data.answered) return;
    c.data.answered = true;
    c.write(`read ${(c.data.n as number) ?? 0} bytes`);
    c.end();
  };
  return {
    data(c, piece) {
      c.data.n = ((c.data.n as number) ?? 0) + piece.length;
      if ((c.data.n as number) >= count) answer(c);
    },
    end: answer,
  };
}

/**
 * It counts its whole input and puts the count in `got`, as the client of a
 * test of a close is gone before an answer could reach it. It waits 2 ms on
 * each piece, so the bytes of a client that sends faster are still on their
 * way when that client closes: those are the bytes a close can drop.
 */
export function countsWhatItGot(got: number[]): Serve {
  return {
    data(c, piece) {
      c.data.n = ((c.data.n as number) ?? 0) + piece.length;
      c.pause();
      setTimeout(() => c.resume(), 2);
    },
    end(c) {
      got.push((c.data.n as number) ?? 0);
      c.end();
    },
  };
}

/**
 * It counts its whole input as countsWhatItGot does, and answers each piece
 * with a few bytes while it reads, as an echo or a chat does. On Linux a
 * client that closes with such bytes unread sends a reset, and the reset
 * drops the bytes that the system of the client did not send yet.
 */
export function countsWhileItAnswers(got: number[]): Serve {
  return {
    data(c, piece) {
      c.data.n = ((c.data.n as number) ?? 0) + piece.length;
      c.write(piece.subarray(0, 16));
    },
    end(c) {
      got.push((c.data.n as number) ?? 0);
      c.end();
    },
  };
}

/** It sends `answer`, ends its side, and reads away what the client still sends, as a program that answers and closes politely does. */
export function answerThenEndItsSide(answer: Uint8Array): Serve {
  return {
    open(c) {
      c.data.drained = () => c.shutdown();
      writeAll(c, answer);
    },
    end: (c) => c.end(),
  };
}

/** How a local connection ended: "end" for an ordinary end, "reset" for a reset. */
export interface Heard {
  data: Uint8Array;
  how: "end" | "reset" | "error";
}

/** A local client of a forward, as `socket.create_connection` is to the Python tests. */
export class Client {
  private chunks: Uint8Array[] = [];
  private finished?: (how: Heard["how"]) => void;
  readonly done: Promise<Heard>;
  private sock!: Sock;
  private drained?: () => void;
  private outbox: Uint8Array[] = [];

  private constructor() {
    this.done = new Promise((ok) => (this.finished = (how) => ok({ data: Buffer.concat(this.chunks), how })));
  }

  static async connect(port: number): Promise<Client> {
    const client = new Client();
    const finish = (how: Heard["how"]) => {
      const f = client.finished;
      client.finished = undefined;
      f?.(how);
    };
    client.sock = (await Bun.connect({
      hostname: "127.0.0.1", port, allowHalfOpen: true,
      socket: {
        data: (_c, piece) => void client.chunks.push(new Uint8Array(piece)),
        drain: () => client.flush(),
        end: () => finish("end"),
        close: (_c, e) => finish(e ? ((e as { code?: string }).code === "ECONNRESET" ? "reset" : "error") : "end"),
        error: (_c, e) => finish((e as { code?: string }).code === "ECONNRESET" ? "reset" : "error"),
      },
    })) as unknown as Sock;
    return client;
  }

  /** What arrived so far. */
  get got(): string {
    return new TextDecoder().decode(Buffer.concat(this.chunks));
  }

  /** Sends all of `data`, and comes back when the socket took it. */
  send(data: Uint8Array | string): Promise<void> {
    this.outbox.push(typeof data === "string" ? new TextEncoder().encode(data) : data);
    return new Promise((ok) => {
      this.drained = ok;
      this.flush();
    });
  }

  private flush(): void {
    while (this.outbox.length) {
      const n = this.sock.write(this.outbox[0]!);
      if (n < 0) {
        this.outbox = [];
        break;
      }
      if (n < this.outbox[0]!.length) {
        this.outbox[0] = this.outbox[0]!.subarray(n);
        return;
      }
      this.outbox.shift();
    }
    const d = this.drained;
    this.drained = undefined;
    d?.();
  }

  /** Ends the write side: the program reads the end of its input. */
  endInput(): void {
    this.sock.shutdown();
  }

  close(): void {
    this.sock.end();
  }
}
