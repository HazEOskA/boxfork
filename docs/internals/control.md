# The control service

This page is for a contributor who must change [internal/join](../../internal/join) or the module [control/](../../control).
It tells you how the control service and the join of a daemon work.
After you read it, you know how a request gets to the correct daemon, what the SQLite file records, and what a failure does.

The control service puts many daemons behind one address, so a client uses one URL and one API key for all of them.
A daemon that joins opens the connections itself and does not listen for the control service.
The page [clusters.md](../clusters.md) tells a user how to set it up. The page [decisions.md](../decisions.md) gives the reasons in decisions 17 and 18.

## In short

- A daemon keeps 4 idle connections open to the control service. Each connection carries exactly one request and its answer, and then it closes.
- The join token makes a connection trusted. The control service keeps the SHA-256 of the token with each connection and checks it before each use.
- The SQLite file records the clusters and the cluster of each sandbox, snapshot and pool. The first cluster that has an id in the file keeps it.
- The router places a create with `place` and sends each other request to the cluster of its object. A list goes to each cluster at the same time.
- If a cluster has no idle connection, a request waits for a maximum of `--wait`, 30 seconds by default, and then gets `cluster_unavailable`.
- A port bridge and a terminal session go through the control service too. Each one holds one connection of the cluster of its sandbox while it is open.
- The control service passes on the end of a session as it came. Only a session that ended on its own ends in the ordinary way. Each other end is a reset, or a frame with the reason.

## The parts

| Part | Source | Function |
|---|---|---|
| Join, the half of the daemon | [internal/join/dial.go](../../internal/join/dial.go) | `Serve` keeps idle connections open to the control service and serves one request on each. |
| Join, the half of the control service | [internal/join/hub.go](../../internal/join/hub.go) | `Hub` takes the connections of the daemons. `Hub.Transport` gives an `http.RoundTripper` that sends each request on one of them. `Hub.Take` gives one of them, with its `Hello`, for a session. |
| The protocol | [internal/join/join.go](../../internal/join/join.go) | `Hello`, `GPU`, the name rules and the label rules. |
| The join flags | [internal/join/flags.go](../../internal/join/flags.go) | `AddFlags` and `Flags.Config` for `boxfork serve` and `boxfork-testserver`. |
| The SQLite file | [control/internal/store/store.go](../../control/internal/store/store.go) | `Store`: the clusters and the cluster of each object. |
| The selection of a cluster | [control/internal/router/place.go](../../control/internal/router/place.go) | `place`: the clusters that can take a new object, in sequence. |
| The HTTP API of the control service | [control/internal/router/router.go](../../control/internal/router/router.go), [tools.go](../../control/internal/router/tools.go) | `Server.Handler`: each route of the API. |
| Port bridges and terminal sessions | [control/internal/router/stream.go](../../control/internal/router/stream.go) | `openSession` carries a session on one connection of a cluster. `Server.Close` ends each session when the service stops. |
| The binary | [control/cmd/boxfork-control/main.go](../../control/cmd/boxfork-control/main.go) | `serve`, `token`, `forget`, `version`. |

The package `internal/join` uses only the standard library, so the daemon stays without dependencies.
The module `control/` uses `modernc.org/sqlite`, a SQLite driver in pure Go, so the build needs no C compiler.
It also imports packages of `boxfork/internal`. Go permits this, because `boxfork/control` is below `boxfork`.

## The connections of a daemon

A daemon that joins opens connections to the control service. It does not listen for the control service.
Each connection carries exactly one request and its answer. Then the two ends close it.
The code calls such a connection a tunnel, and `GET /v1/clusters` counts them in the field `tunnels`.

```mermaid
sequenceDiagram
    participant D as daemon (join.Serve)
    participant H as control service (join.Hub)
    participant C as client
    D->>H: GET /v1/join, Upgrade: boxfork-join/1, join token, Hello
    H-->>D: 101 Switching Protocols
    Note over H: the connection waits in the idle list
    C->>H: POST /v1/sandboxes/{id}/exec (API key of the control service)
    H->>D: POST /v1/sandboxes/{id}/exec, on the idle connection
    D-->>H: the answer, as a stream
    H-->>C: the answer, as a stream
    Note over D,H: the connection closes
    D->>H: a new connection, to replace it
```

### The join request

The daemon writes an HTTP/1.1 request on a new TCP or TLS connection:

| Item | Value |
|---|---|
| Request line | `GET /v1/join` below the path of `--join` |
| `Connection` | `Upgrade` |
| `Upgrade` | `boxfork-join/1` |
| `Authorization` | `Bearer` and the join token |
| `X-Boxfork-Hello` | The `Hello` as JSON, in base64url without padding |

The `Hello` has these fields:

| Field | Meaning |
|---|---|
| `cluster` | The name of the cluster. 1 to 63 lower-case letters, digits and `-`. |
| `labels` | The labels of the cluster. A key has 1 to 63 of `A-Z a-z 0-9 . / - _`. A value has 0 to 63 of `A-Z a-z 0-9 . - _`. |
| `version` | The version of the daemon. |
| `gpus` | Each GPU: `name`, `memory_mb`, and `free`. A GPU is free if no sandbox holds it and the GPU allocator does not mark it busy or missing. |
| `sessions` | `true` when the daemon carries a port bridge and a terminal session on a tunnel with the ends of a direct connection. A daemon or an API service of 0.4.1 or earlier does not send the field. See [A cluster of an earlier release](#a-cluster-of-an-earlier-release). |

The daemon reads the GPUs again only if its last read is older than 5 seconds. Each new connection thus does not ask the GPU allocator.
The hub keeps the `Hello` of each connection with that connection. `Hub.Take` gives it to the router with the connection.

The control service answers in one of these ways:

| Answer | Cause |
|---|---|
| `101 Switching Protocols` with `Upgrade: boxfork-join/1` | The token is the token of the cluster. The connection is now idle at the control service. |
| `400` with the code `invalid_request` | The request is not a join request, or the `Hello` is wrong. |
| `401` with the code `unauthorized` | The cluster is not known, or the token is not its token, or the labels of the `Hello` are not the labels that `boxfork-control token --label` gave. |

The daemon logs a refusal and tries again. The wait between two tries starts at 250 ms and doubles to a maximum of 5 seconds.
The daemon logs the same error only one time, to keep its log short. It logs again when the error changes or when the join works.
It also logs the first join that works, so that the log tells a person that the daemon joined.

### One request on each connection

After the `101`, the daemon gives the connection to an `http.Server` through a `net.Listener` of its own.
That server has keep-alives off. Thus it serves exactly one request on the connection and then closes it.
The handler is `api.Server.TrustedHandler`: the normal routes without the check of the API key. The join token made the connection trusted.

The daemon keeps 4 idle connections (`DefaultIdle`). When the control service uses one, the daemon opens a new one.

This design has these properties:

- A streamed command, a large file and an upgraded connection go through as on a direct connection. Each request has a TCP connection of its own.
- A slow request does not stop other requests. No two requests share a connection.
- The cost is one TCP connection, and one TLS handshake with `https`, for each request. The daemon opens the replacement after the request starts. A burst of more than 4 requests at one time waits for new connections.

### The idle list of the control service

`Hub.Accept` takes the connection from the `http.Server` of the control service (`http.Hijacker`) and writes the `101`.
`Hub.add` puts it in the idle list of its cluster.

While a connection is idle, a goroutine (`watch`) reads one byte from it. A daemon sends nothing on an idle connection.
Thus the read ends only when the daemon closes the connection. Then `watch` removes the connection from the list.

To use a connection, `take` sets a read deadline in the past. The read of `watch` stops with a timeout and no byte.
`watch` then gives the connection to `take`. A timeout on a `tls.Conn` does not break the connection, so this also works with TLS.

`Hub.Transport` returns an `http.RoundTripper` around an `http.Transport` whose `DialContext` calls `take`. The host of the URL is the name of the cluster, for example `http://gpu-eu/v1/sandboxes`.
The transport has keep-alives off and does not ask for compression. Thus it does not keep a used connection.

#### The token of each connection

The hub keeps the SHA-256 of the join token with each connection.
Before `take` uses a connection, it calls `Hub.Valid`. The router sets `Valid` to compare the hash with the hash in the file (`Store.IsToken`).

After `boxfork-control token` makes a new token, or after `forget`, the hashes are different. Then `take` closes the connection and uses a different one.
`Sweep` calls `Hub.Prune` every 5 minutes. `Prune` closes each idle connection that `Valid` refuses.

### The wait for a connection

If a cluster has no idle connection, `take` waits until a connection comes or until the end of the wait.
The wait is `--wait` of `boxfork-control serve`, 30 seconds by default. A list waits 3 seconds for each cluster.

The wait starts at the earlier of two times: the start of the request, and the time when the cluster lost its last connection.
Thus a request for a cluster that is away for a long time fails at once with `cluster_unavailable`.
After a restart of the control service, the second time is the start of the process. Thus a request just after a restart waits for the daemons to connect again.

The wait stops when the client of the request closes its connection.
`http.Transport` dials with a context that the end of the request does not cancel, because a later request can use the connection.
Thus the `RoundTripper` puts the context of the request into the context of the dial as a value, and `take` obeys it.
Without this, a request that ended can take the next connection. The transport then closes that connection without a request, and the daemon waits before it opens a new one.

## The SQLite file

The file is `control.db` in the data directory. The store opens it with WAL, a busy timeout of 10 seconds and foreign keys on.
The store uses one connection. Thus the writes of one process wait in a queue in Go, not in SQLite.

```sql
CREATE TABLE clusters (
	name       TEXT PRIMARY KEY,
	token_hash BLOB NOT NULL,              -- SHA-256 of the join token
	permitted  TEXT,                       -- JSON, from token --label; NULL: all labels
	labels     TEXT NOT NULL DEFAULT '{}', -- JSON, from the last Hello
	gpus       TEXT NOT NULL DEFAULT '[]', -- JSON, from the last Hello
	version    TEXT NOT NULL DEFAULT '',
	last_seen  INTEGER NOT NULL DEFAULT 0  -- milliseconds; 0: never joined
);
CREATE TABLE objects (
	kind    TEXT NOT NULL,   -- sandbox, snapshot, pool or volume
	id      TEXT NOT NULL,   -- the id; the name for a volume
	cluster TEXT NOT NULL REFERENCES clusters(name) ON DELETE CASCADE,
	seen_at INTEGER NOT NULL,
	PRIMARY KEY (kind, id, cluster)
);
```

Each write gives the same rows if it occurs two times. Thus a retry after a crash is safe.

| Method | Function |
|---|---|
| `SetToken` | Add a cluster, or replace its token and its permitted labels. The labels and the GPUs of the last `Hello` stay. |
| `CheckToken` | Compare the hash of a token with the hash in the file, in constant time. An unknown name takes the same time. |
| `IsToken` | Compare a hash with the hash in the file. `Hub.Valid` calls it before each request. |
| `Seen` | Write the `Hello` of a cluster and the time. The control service calls it for each new connection. If the token permits only some labels, and the `Hello` has different labels, `Seen` gives `ErrLabels` and writes nothing. |
| `Put` | Record that an object is in a cluster. A sandbox, a snapshot or a pool is in one cluster only: the first cluster that has the id keeps it. `Put` for a different cluster gives `ErrClaimed`. A volume name can be in more than one cluster, because each daemon can have a default volume with the same name. |
| `Owners` | The clusters of an object. The cluster that showed it last comes first. |
| `Drop` | Forget that an object is in a cluster. |
| `Reconcile` | Make the file agree with a full list from one cluster. See below. |
| `Forget` | Remove a cluster. The foreign key removes its objects. |

`Reconcile` gets the time when the control service asked for the list.
It records each object of the list. It forgets each other object of that cluster that it recorded before that time.
Thus an object that a create recorded while the list was on its way stays in the file.
It does not record an id that a different cluster has in the file. It returns these ids, and the router writes them to the log.

### One cluster for each id

A cluster can be wrong, or an attacker can control it. Such a cluster can say that it has the object of a different cluster.
If the control service believes it, that cluster can get the commands, the files and the kill of the object.
Thus the control service obeys these rules for a sandbox, a snapshot and a pool:

- The first cluster that has an id in the file keeps it. A list, a fork, a snapshot or a create of a different cluster does not change that record.
- `owner` records an object that the file does not have only if all clusters answered and exactly one cluster has the object.
- If two or more clusters say that they have the object, the answer is 409 with the code `cluster_conflict`. The request goes to no cluster.
- If two clusters list an id that the file does not have, the file does not record it.

The router writes each refused claim to the log as a warning.

## The router

The router is `router.Server`. It speaks the HTTP API of the daemon, with the API key of the control service.
It removes the headers `Authorization` and `X-API-Key` before it sends a request to a daemon.

### A create

1. `readBody` reads the JSON body as a map of fields. Thus a field that the control service does not know goes to the daemon unchanged.
   The daemon finds the name of a field in all cases of letters, for example `Placement`. `readBody` does the same for the fields that the control service reads (`ownFields`).
   - A body that gives one field more than one time gets `invalid_request` from `api.OneName`. The daemon calls the same function, so it gives the same answer.
   - The reason: the daemon takes the last value of a field, in any case of letters. A map keeps `isolation` and `Isolation` apart, and the router writes the map again in a different sequence. Without the check, the daemon behind the control service can read a different value than the control service read.
2. `takePlacement` removes `placement` from the body. Thus a daemon of an earlier version, which refuses unknown fields, also takes the request.
3. `need` finds the cluster of the snapshot, if the body has one. `volumeOwners` finds the clusters of the volumes.
4. `place` gives the clusters that can take the object, in sequence. [../clusters.md](../clusters.md) gives the rules.
5. `tryEach` sends the request to the first cluster. If that cluster does not connect in the wait, or answers `gpu_unavailable`, it tries the next one.
   For a request with `isolation`, it also tries the next one after `not_permitted` or `unsupported` (`levelRefused`).
6. When a daemon answers 201, `put` records the new object in the file. Then the router sends the answer to the client.

If the client closed its connection before step 6, `unheard` kills the new sandbox. No client knows its id. A daemon does the same for a direct client.

A fork and a snapshot go to the cluster of the sandbox (`onSandbox`). The router records the new sandboxes and the snapshot in that cluster.

A daemon changes the size of a pool that exists for the same start and shape, and makes no second pool. Thus `createPool` asks each cluster for its pools first.
`poolFirst` puts first the cluster that has a pool with each field of the shape that the request gives. A field that the request does not give is the default of the daemon. The control service does not know that default, so all values agree with it.

The isolation is the exception. A request for a trusted pool agrees only with a trusted pool.
A request without `isolation` agrees with each pool that is not trusted.

### A request for an object that exists

`owner` reads the cluster of the object from the file.
If the file does not have the object, `owner` asks each cluster for it and records the cluster that has it. See "One cluster for each id".
That is the case for a sandbox that a client made directly on a daemon, or for a record that the file lost.

`forward` then sends the request with `httputil.ReverseProxy` through `Hub.Transport`. `FlushInterval` is -1: each piece of a streamed answer goes to the client at once.
If the daemon answers that the object does not exist, `forgetGone` removes the record.

### Lists

`gather` sends the same request to each cluster that joined, all at the same time, with the list wait of 3 seconds.
It calls `Reconcile` for each answer. The router sorts the merged list by `created_at`, as a daemon sorts its own list.
A cluster that did not answer is in the field `unreachable`.

`Sweep` calls `gather` for each kind of object every 5 minutes. Thus the file forgets a sandbox whose timeout ended, also if no client asks for it.

### Tool calls

The router does not do a tool call itself. It sends the call to a daemon, which does it as for a direct client:

- `sandbox_list` and `gpu_list` go to each cluster. The router joins the texts and the data.
- `sandbox_create` goes to a cluster by `place`, with the GPUs and the snapshot of the arguments.
- Each other tool goes to the cluster of its `sandbox_id`. A call without a `sandbox_id`, or with an unknown one, goes to a connected cluster, which answers with the error text for the model.

The router records the `created` and `removed` sandboxes of each result, and the `snapshot_id` of `sandbox_snapshot`.

## Port bridges and terminal sessions

A port bridge and a terminal session are upgraded connections that stay open as long as the client needs them.
The control service carries each of them on one tunnel of the cluster of the sandbox, and that tunnel carries nothing else.
`openSession` in [control/internal/router/stream.go](../../control/internal/router/stream.go) does the work.
The clients do not change. The CLI, the two SDKs and the Go client open a session on a control service as on a daemon.
Decision 37 in [decisions.md](../decisions.md) gives the reasons.

### How a session travels

1. The client sends `POST /v1/sandboxes/{id}/ports/{port}` or `POST /v1/sandboxes/{id}/shell` with the key of the control service.
2. The control service reads the body, a maximum of 8 MiB.
3. `admit` takes a place of `--max-sessions`. At the limit, the answer is 429 `limit_reached`.
4. `owner` finds the cluster of the sandbox, with the rules of [One cluster for each id](#one-cluster-for-each-id).
5. `waitFor` counts the session among those that wait for the answer of that cluster. At `--max-opening`, 32 by default, the answer is 503 `cluster_busy` with `Retry-After: 5`.
6. `Hub.Take` takes an idle tunnel of that cluster. It waits for one as a request does, and it leaves one idle tunnel for the ordinary requests.
   While that kept tunnel is all that is idle, it waits at most the 10 seconds of the answer. Then the answer is 503 `cluster_busy`: the session needs a second connection.
7. If the `Hello` of that tunnel does not have `sessions`, the answer is 501 `unsupported`.
8. The control service sets a linger of 0 on the tunnel, and writes the request on it.
9. It reads the answer of the daemon, for a maximum of 10 seconds (`answerWait`). After that time the answer is 504 `cluster_not_answering`. An answer that is not 101 goes to the client.
10. On 101, the control service takes over the connection of the client and sets a linger of 0 on it. No timer ends a leg whose peer takes no bytes.
11. It writes its own 101 to the client, with only the headers `Upgrade` and `Connection`.
12. `splice` copies the bytes in both directions until both directions end.

The daemon opens a new idle tunnel at once, as it does for each request.
Thus no machine opens a port for a session, and an open session holds up no other call.
The cost is one tunnel, one connection of the client and three goroutines in the control service for each open session.
`GET /v1/clusters` gives the field `sessions` for each cluster: the sessions that the control service carries to it now.
Each of them holds one of the tunnels that `tunnels` counts.
The field `opening` gives the sessions that wait for the answer of the cluster to their opening.

### What the daemon gets

The control service writes a new request on the tunnel. It has only these parts:

- `Connection: Upgrade` and the `Upgrade` of the route, if the client asked for the upgrade. Without them the daemon answers 400 `upgrade_required`.
- `Content-Type`, if the client gave one, and `Content-Length`.
- `User-Agent: boxfork-control/<version>`.
- The body of the client.

Thus the key of the control service and each other header of the client stay in the control service.
A header of the 101 of the daemon does not go to the client either.

The control service gives the client each answer of the daemon before the upgrade, with its status, its body, `Content-Type` and `Retry-After`:

| Answer of the daemon | Cause |
|---|---|
| 502 `port_closed` | Nothing in the sandbox listens on the port. |
| 409 `helper_too_old` | The sandbox carries a helper of a build before the route. |
| 429 `limit_reached` | The sandbox has `--max-sessions` of its daemon open. The answer has `Retry-After`. |
| 400 `upgrade_required` | The request of the client did not ask for the upgrade. |
| 404 `sandbox_not_found` | The sandbox is gone. The control service also forgets its record. |
| 503 `daemon_stopping` | The daemon stops. |

### The ends of a port bridge

A bridge carries raw bytes, so the way that it ends is the whole of what the daemon can say after the upgrade.
An ordinary end is the end that the program in the sandbox made, and each other end is a reset. Decision 26 gives the rule.
The control service passes on each end as it came:

| What ends | What the client gets | What the daemon gets |
|---|---|---|
| The daemon ends the tunnel in the ordinary way: it ends its write half, or over TLS it sends the goodbye of TLS. | An ordinary end, after the last byte. The control service then reads what the client still sends, until the client closes or 10 seconds pass, as a daemon does. | What the client still sends, which it reads away. Then the control service closes the tunnel in the ordinary way. |
| Each other end of the tunnel: a reset, a break, or a daemon or API service that was killed. | A reset. | A reset, if its process still runs. |
| The client ends its write half. | The bridge stays open, and the answer of the program still comes. | The end of the input of the program, which can still answer. |
| The connection of the client breaks. | The client is gone. | A reset. The daemon reads a client that is gone, and ends the helper with the hangup. |
| The control service is killed. | A reset. | A reset. The daemon ends the helper with the hangup at once. |
| The control service stops with `SIGTERM`. | A reset. | A reset, as for a kill. |

The system gives the reset of a connection to the first call after it, a read or a write. The calls after that read an ordinary end.
Thus a failed write to the tunnel makes the end of the tunnel a cut, also when the read after it gets an ordinary end.
A daemon that ended the bridge in the ordinary way still reads what the client sends, so no write fails before such an end.

### The ends of a terminal session

A terminal session carries frames, and its last frame says how it ended.
The control service passes whole frames of the daemon, each a maximum of 1 MiB (`api.MaxShellFrame`).
Thus it can add a frame of its own where the tunnel breaks:

- After the last frame of the daemon, an exit frame or a cut frame, the client gets an ordinary end.
- If the tunnel ends before the last frame, the control service resets the tunnel and sends a cut frame to the client.
  The reason is `the connection between the control service and the cluster <name> ended before the session did (<error>); the program of the session was ended`.
  The daemon reads a client that is gone, and it ends the program with the hangup.
- A client whose connection breaks gets nothing more. The daemon gets a reset of the tunnel, and it ends the program with the hangup.
- A control service that is killed resets both connections. The client reads a session without an exit frame, which is a cut.

### Why each side sets a linger of 0

The system closes the sockets of a process that is killed, and such a close is an ordinary end of the stream.
A bridge then looks as if the program in the sandbox closed its side.
So each side sets a linger of 0 on each connection of a bridge from the start.
A close with that linger is a reset, also the close that the system does for a process that is gone.

- The daemon and the API service set it on the connection of each bridge right after the upgrade. See `port` in [internal/api/ports.go](../../internal/api/ports.go).
- The control service sets it on the tunnel before it writes the request, and on the connection of the client before it writes the 101.
- Each side puts an ordinary close back only before the ordinary end of the session.

A daemon, an API service or a control service that is killed thus resets each bridge that it carries, also on a direct connection.
A crash of a machine sends nothing at all.
The daemon and the control service put TCP keep-alive on their connections, and it finds that the peer is gone. The read then fails as a cut.

The tunnel gives the connection under it with `NetConn`, as `tls.Conn` does. `api.Under` and `api.CloseWrite` use it.
Thus the end of a write half and a reset reach the socket under TLS and under the wrappers of the join.

### When the control service stops

On `SIGTERM`, `serve` in [control/cmd/boxfork-control/main.go](../../control/cmd/boxfork-control/main.go) calls `Server.Close` before it shuts the HTTP server down.
The HTTP server does not see a connection that it handed over, so `Close` ends each session as a daemon that stops does:

- Each terminal session gets a cut frame with the reason `the control service stopped, and it ended the session; the sandbox keeps running in its cluster`.
  The last frame gets 2 seconds. A client that reads nothing in that time gets a reset.
- Each port bridge gets a reset.
- The daemon of each session reads a client that is gone, and it ends what the session runs in the sandbox.
- A new session gets 503 with the code `control_stopping`.

`Close` waits for the sessions to end, for a maximum of 5 seconds.

### A cluster of an earlier release

A daemon or an API service of release 0.4.1 or earlier has the routes of the sessions.
But its tunnel ends a cut and an ordinary end in the same way, so the control service cannot keep the two ends apart.
Such a cluster sends no `sessions` in its `Hello`, and the control service sends it no session.
The client gets 501 `unsupported` at once. The message names the cluster, its version and the version to upgrade to.

We joined the test server of the tag `v0.4.1` to a control service of this build, on one computer.
A bridge and a terminal session got 501 within 35 ms, and no request reached that daemon.
The same daemon answered 502 `port_closed` on its own port, so it has the route.

### The limit of sessions

`--max-sessions` of `boxfork-control serve` bounds the port bridges and terminal sessions through the control service at one time. The default is 1024.
The count holds the sessions that open and the sessions that run, so many opens at one time cannot pass it.
One more session gets 429 `limit_reached` with `Retry-After: 5`, and a place comes back when a session ends.
The limit of one sandbox still applies: its daemon refuses, and the client gets that answer.

**A cluster that stalls holds a share of the places, for a bounded time.**
A daemon that stops to answer, for example under `SIGSTOP`, keeps its tunnels open. So `Hub.Take` gives a tunnel at once, and the answer does not come.
Before this, each session that waited for that answer held its place of `--max-sessions` for as long as its client waited.
Thus one stalled cluster took every place.
Now two bounds apply:

- `--max-opening`, 32 by default, bounds the sessions that wait at one time for the answer of one cluster. One more gets 503 `cluster_busy` with `Retry-After: 5`.
- The wait for the answer of the cluster has a maximum of 10 seconds. After that, the session gets 504 `cluster_not_answering`, and its place comes back.

So a stalled cluster holds at most `--max-opening` places, and only for 10 seconds at a time.
The sessions to the other clusters keep the rest.

**A burst of sessions does not starve the ordinary requests.**
A session holds its tunnel for as long as it lasts. The daemon opens a new idle tunnel for each tunnel that a request takes.
It opens 4 at a time, and each takes round trips of its own.
So a burst of sessions took each idle tunnel and each new one. A create or a get of the same cluster waited behind them.

Now a session leaves one idle tunnel of its cluster for the ordinary requests (`sessionReserve` in [internal/join/hub.go](../../internal/join/hub.go)).
The requests that wait for a tunnel are in a line (`handOut`). A tunnel that arrives goes to the first ordinary request that waits.
A session gets one only while no ordinary request waits and the kept tunnel stays idle. The sessions get theirs in the order they came.
So an ordinary request waits only when no tunnel of the cluster is idle at all, and the next tunnel that arrives is its own.

A session waits for as long as ordinary requests wait, and at most its own wait: 10 seconds while only the kept tunnel is idle, and the 30 seconds of `--wait` otherwise.
It then gets 503 and the cause. Where the daemon opens tunnels faster than ordinary requests take them, the session gets the next one.

**No timer cuts a slow reader.**
A client that takes no bytes for a long time keeps its session. The control service, the daemon and the API service put no deadline and no user timeout of TCP on a connection of a session.
A user timeout (`TCP_USER_TIMEOUT` of Linux) also ends a connection whose reader keeps its window closed. So it cut a reader that paused for 60 seconds.
Decision 37 gives what was measured.

TCP keep-alive finds a peer that is gone: in 150 seconds where no byte waits.

A path that drops each packet while bytes wait holds the session for the time of the system, about 16 minutes. TCP sends unanswered bytes again for that long. The log then gives the error of the system, for example `connection timed out`.

**The reason of a cut names no address.**
The client of a terminal session gets a fixed reason for each kind of cut from the control service.
The kinds are the end of the tunnel, and a tunnel that the system ended because the cluster gave no answer (ETIMEDOUT).
The words of the second kind say a timeout, and not that the sandbox went.

The logs of the control service and of the daemon say a timeout of the connection of a client in the same way.
The error itself, with the addresses of the computers on the way, goes to the log of the control service. A daemon and an API service do the same (`cutReason` in [internal/api/shell.go](../../internal/api/shell.go)).
The Kubernetes engine gives its own reasons as `engine.Said`, for example the stall of 45 seconds, and the client gets those words.

### HTTP/1.1 only

Over HTTPS the control service speaks HTTP/1.1 only, and not HTTP/2. Its `TLSNextProto` is empty.
A session is an upgrade of HTTP/1.1, and HTTP/2 has no such upgrade.
A client that offers HTTP/2, as `curl` does over TLS, loses the headers of its upgrade on the way.
The CLI and the SDKs speak HTTP/1.1.

## Failure cases

| Case | What occurs |
|---|---|
| The control service stops | Each connection closes. The daemons try again, from 250 ms to each 5 seconds. A request that ran on a connection stops, as when a client closes its connection. |
| The control service starts again | It reads the file. Requests wait for the clusters, for a maximum of the wait from the start of the process. |
| A daemon stops | Its connections close. Requests for its objects wait, then get `cluster_unavailable`. Lists name it in `unreachable`. |
| A connection breaks during a request | The client gets `cluster_unavailable` with status 502, or a stream that ends early. |
| The file lost a record | `owner` asks each cluster and records the answer. |
| A sandbox ended on its daemon | The next request for it, or the next list, removes the record. |
| A wrong join token | The daemon gets `401`, logs it and tries again. The control service logs the name and the address. |
| A new join token, or `forget`, while a daemon is connected | The connections of the old token get no request. `Sweep` closes them. The daemon then gets `401` until it has the new token. |
| Two daemons with the same name and token | The control service treats them as one cluster and sends requests to the two. Do not do this. |
| A cluster says that it has the object of a different cluster | The cluster in the file keeps the object. If the file has no cluster for the object, the request gets `cluster_conflict` with status 409. |
| A cluster did not answer when `owner` looks for an object that the file does not have | The request gets `cluster_unavailable` with status 503, also if a different cluster has the object. Send the request again later. |
| The control service is killed while sessions are open | It resets both connections of each session. The client of a bridge reads a reset, and the client of a terminal session a session without an exit frame. The daemon reads a client that is gone, and it ends what the session ran in the sandbox at once. |
| The control service stops with `SIGTERM` while sessions are open | Each terminal session gets a cut frame with the reason, and each bridge a reset. The daemon ends what each session ran. A new session gets 503 `control_stopping`. |
| A daemon or an API service is killed while sessions are open | The tunnel of each bridge ends with a reset, and the client gets a reset. The client of a terminal session gets a cut frame that names the cluster. |
| The tunnels of a cluster break, and both processes run on | The client of a bridge gets a reset, and the client of a terminal session a cut frame that names the cluster. The daemon reads a client that is gone, and it ends what each session ran. |
| A cluster of 0.4.1 or earlier gets a request for a session | 501 `unsupported` at once. The request does not go to the cluster. |

## The API service of a Kubernetes cluster

The API service of a Kubernetes cluster, `boxfork-operator api`, joins as one daemon does.
It takes the same join flags. `join.AddFlags` and `Flags.Config` read them, and `serve` in [operator/cmd/boxfork-operator/main.go](../../operator/cmd/boxfork-operator/main.go) calls `join.Serve`:

```go
err := join.Serve(ctx, join.Config{
	Control: controlURL,  // --join
	Insecure: false,      // --join-insecure: true permits http:// to a different machine
	Token:   joinToken,   // BOXFORK_JOIN_TOKEN, from a Secret
	Cluster: "k8s-eu",    // --cluster-name: the name of the token
	Labels:  map[string]string{"cloud": "gcp", "region": "europe-west4"}, // --cluster-label
	Version: version,
	GPUs:    nil,         // no GPUs: see below
	TLS:     caConfig,    // --join-ca, from a Secret; nil: the authorities of the system
	Log:     logger,
}, srv.TrustedHandler()) // the HTTP API of boxfork, without a check of the API key
```

- The handler serves the routes of [../reference/http-api.md](../reference/http-api.md). The join token is the authentication. Thus the handler does not ask for an API key.
- The API service reports no GPUs, because it has no GPU allocator and makes no GPU sandbox. Thus the control service sends it no sandbox with a GPU. [kubernetes.md](kubernetes.md#the-gpus-that-the-api-service-reports) gives the reason.
- `Serve` returns when `ctx` ends. It returns an error only for a wrong `Config`. `serve` writes that error to the log with the message "the join to the control service stopped".
  `Flags.Config` does the same checks before the API service starts. Thus a wrong value stops the start, and the log line is for a `Config` that the flags did not make.

The values of the Helm chart and the network policies are in [kubernetes.md](kubernetes.md#join-a-control-service).

## Tests

| Test | What it proves |
|---|---|
| [internal/join/join_test.go](../../internal/join/join_test.go) | Requests, a 1 MiB file, a streamed command, an upgraded connection and TLS go through the connections. A client that closes its connection stops its command. A wrong token or a wrong certificate does not join. A request waits for a daemon after a restart, and fails at once for a cluster that is away for a long time. The `Hello` of a daemon says `sessions`, and `Hub.Take` gives each tunnel with its `Hello`. |
| [control/internal/store/store_test.go](../../control/internal/store/store_test.go) | Tokens, the `Hello`, writes that occur two times, `Reconcile`, `Forget`, and a second process that reads the file of the first. |
| [control/internal/router/place_test.go](../../control/internal/router/place_test.go) | The rules and the sequence of `place`. |
| [control/internal/router/router_test.go](../../control/internal/router/router_test.go) | Two daemons from `apitest` that join through real connections: placement, requests on objects, lists, forks, an object made directly on a daemon, a restart from the same file, a lost cluster, keys and tokens, volumes, pools and tool calls. |
| [control/internal/router/ports_test.go](../../control/internal/router/ports_test.go) | A port bridge through the control service carries the bytes in both directions, 1 MiB each way, and the end of the input. A cut by the sandbox reaches the client as a reset, also with bytes on their way in each direction. A reset that a write to the tunnel takes first is a cut too. A client that goes away leaves nothing in the sandbox. The refusals of the daemon reach the client with their status, code and `Retry-After`. The limit of the control service holds with 12 opens at once for 3 places, and the limit of one sandbox holds too. A bridge needs the key of the control service, and the daemon gets no header of the client. A bridge goes only to the cluster of the record of its sandbox. A daemon of 0.4.1 gets no session. No goroutine and no connection is left after each kind of end. |
| [control/internal/router/shell_test.go](../../control/internal/router/shell_test.go) | A terminal session through the control service: the input, a resize and the exit code. A kill of the sandbox gives the reason of the daemon. A break of the join connections alone gives a cut frame that names the cluster. A control service that is killed is a cut on each side. A control service that stops tells the client why, resets each bridge and refuses a new session with `control_stopping`. |
| [control/cmd/boxfork-control/kill_test.go](../../control/cmd/boxfork-control/kill_test.go) | A control service and a test server, each a process of its own. `SIGKILL` of the test server under a bridge and a session gives the client `ErrBridgeCut` and a session without an exit code. `SIGKILL` of the control service does the same, and the daemon ends the helper of the bridge. Over TLS, the control service does not agree to HTTP/2. |
| [scripts/proof/control-cuts.sh](../../scripts/proof/control-cuts.sh) | Through a control service, on a real engine: five cuts of a bridge of the Python SDK and a session of the CLI, with bytes on their way in each direction. The cuts are a kill of the sandbox, a kill of the daemon or the API service, a break of the join connections alone, a kill of the control service and a stop of it. After each cut, it checks that each client read a cut, and that no session, no connection and no helper is left. |
| [scripts/proof/k8s-sessions.sh](../../scripts/proof/k8s-sessions.sh) with `CONTROL=yes` | The API service of a kind cluster joins a `boxfork-control` over HTTPS. Then `ports.sh`, `shell.sh` and `control-cuts.sh` go through the control service, with its address and its key only. |
| [scripts/proof/behind-control](../../scripts/proof/behind-control) | A test server behind a control service, for the tests of the SDKs. It takes the place of `boxfork-testserver`, so each call of a test goes through the control service, over HTTP or HTTPS. |
| [scripts/proof/control-phase3.sh](../../scripts/proof/control-phase3.sh) | Two `boxfork-testserver` processes join one `boxfork-control` process. The Python SDK does each check. The control service stops with `SIGKILL` and starts again from its file. The script reads the log to make sure that the restarted service did not ask the clusters for the objects. |
| [operator/cmd/boxfork-operator/main_test.go](../../operator/cmd/boxfork-operator/main_test.go) | The API service of Kubernetes serves its API through the connections without a key, and on its port only with the key. Its `Hello` has the labels and no GPUs. Its start refuses `http://` to a different machine before it calls the Kubernetes API. If the join cannot start, the log gives the reason. `serve` returns only after the join stopped, when its context ends and also when its HTTP server fails. Thus a request through the control service ends before `serve` returns. |
| [scripts/proof/control-k8s.sh](../../scripts/proof/control-k8s.sh) | The API services of two kind clusters and one test server join one `boxfork-control` over HTTPS. The SDK puts sandboxes by labels, and `kubectl` finds each on its cluster. Commands, files, a snapshot and a fork go through the control service to a cluster. The control service stops with `SIGKILL`, and the sandboxes continue. |

A break-it check: a store that finds no record still routes each request, because `owner` asks each cluster. Only the check of the log in the proof script failed. Thus that check is necessary.

These sessions ran through a control service by hand, on one arm64 Mac with Podman:

- To a daemon in a container, with its own Docker and gVisor: `ports.sh` passed 117 checks and `shell.sh` passed 121 checks. None failed.
- Through `behind-control`, over HTTP and over HTTPS: the 66 port tests of the Python SDK passed. The 21 port tests and the 4 runtime tests of the TypeScript SDK passed too.

CI runs these proofs too. The page [testing.md](../testing.md#what-ci-runs) gives the jobs.

## Not proven

- All runs were on one computer. No run used two machines or a real network.
- On macOS, a reset that arrives on a loopback connection while its reader reads can be lost.
  The end then arrives with TCP keep-alive, after 15 seconds on a connection that Go accepts.
  The tests of the control service saw this on macOS. A probe on Linux lost no reset.
- A device on the way that ends a connection with an ordinary end, and not with a reset, gives the client an ordinary end. The client then cannot see the cut.
- Port bridges and terminal sessions ran through the control service by hand on one arm64 Mac.
  To a daemon on Docker with gVisor, over HTTP: `ports.sh` passed 117 checks, `shell.sh` 121 and `control-cuts.sh` 45, with 0 failed.
  To the API service of a kind cluster, over HTTPS: `ports.sh` passed 118 checks, `shell.sh` 128 and `control-cuts.sh` 45, with 0 failed.
  In each of the two, a bridge and a terminal session stayed open with no traffic for 10 minutes, and worked after it.
- `k8s-sessions.sh` with `CONTROL=yes` ran the proofs of the cluster.
- No test crashed a machine under a session. Such a crash sends nothing, and TCP keep-alive is what finds it.
- The Kubernetes clusters were kind clusters in the virtual machine of Podman. Their pods reached the control service through the network of Podman. No run used a cloud cluster.
- No run used a real GPU. The GPUs of the test servers are stand-ins.
- No test stopped the control service while a command ran through it. A test closed the client side of a streamed command.
- Each new connection writes the `Hello` to the file: one small write for each request. Nobody measured the control service under load.
- The control service has one instance. The code does not support two instances on the same file.
