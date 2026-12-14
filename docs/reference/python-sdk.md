# Python SDK reference

This page gives each public class, function and exception of the Python SDK of boxfork.
The page is for a person who writes a Python program that uses sandboxes.

The SDK is a client of the HTTP API of the daemon. It uses only the standard library of Python.
The SDK has two clients with the same calls: a sync client and an async client for `asyncio`.
This page describes the sync client. [The async client](#the-async-client) gives the differences.

Source:

- [sdk/python/src/boxfork/sandbox.py](../../sdk/python/src/boxfork/sandbox.py) has the sandboxes, the files, the snapshots, the volumes and the pools.
- [sdk/python/src/boxfork/toolkit.py](../../sdk/python/src/boxfork/toolkit.py) has the tool kit for a model.
- [sdk/python/src/boxfork/env.py](../../sdk/python/src/boxfork/env.py) has the environments with `reset()` and `step()`, for both clients.
- [sdk/python/src/boxfork/errors.py](../../sdk/python/src/boxfork/errors.py) has the exceptions.
- [sdk/python/src/boxfork/_http.py](../../sdk/python/src/boxfork/_http.py) has the connection to the daemon.
- [sdk/python/src/boxfork/aio.py](../../sdk/python/src/boxfork/aio.py) has the async client, and [sdk/python/src/boxfork/_ahttp.py](../../sdk/python/src/boxfork/_ahttp.py) has its connection to the daemon.
- [sdk/python/src/boxfork/_api.py](../../sdk/python/src/boxfork/_api.py) makes the requests and reads the answers, for the two clients. It also holds the rules of `run_steps`, which the two clients share.

The repository also has a TypeScript SDK in `sdk/typescript`, with the calls of this SDK. [typescript-sdk.md](typescript-sdk.md) describes it.

## Installation

The SDK needs Python 3.9 or later. It has no dependencies.
Install it from PyPI, in a virtual environment:

```sh
python3 -m venv .venv
. .venv/bin/activate
pip install boxfork
```

The virtual environment is necessary on a system that manages its own Python, for example Ubuntu 24.04.
There, `pip install` outside a virtual environment stops with the error `externally-managed-environment`.
On Ubuntu and Debian, `python3 -m venv` needs the package `python3-venv`. Install it one time with `sudo apt install python3-venv`.
A new Ubuntu 24.04 also has no `pip` command until you activate the environment.

The package name is `boxfork`. Each release of boxfork publishes the package with the version of the release.
The version is also available as `boxfork.__version__`.
To install the SDK of a clone of the repository, run `pip install ./sdk/python` in its root directory.

<!-- example: python; prints: hello -->
```python
from boxfork import Sandbox

with Sandbox.create("python:3.12") as sbx:
    sbx.files.write("/work/hello.py", "print('hello')")
    print(sbx.run("python3 /work/hello.py").stdout)
```

## Public names

`from boxfork import ...` gives these names:

| Name | Type | Function |
|---|---|---|
| `Sandbox` | class | Create and control a sandbox. |
| `SandboxInfo` | data class | The properties of a sandbox. |
| `CommandResult` | data class | The result of a command. |
| `Entry` | data class | A file or a directory in a sandbox. |
| `Snapshot` | data class | A snapshot. |
| `Volume` | data class | A volume. |
| `Mount` | data class | A volume at a path in a sandbox. |
| `Pool` | data class | A pool. |
| `GPU` | data class | A GPU of the host. |
| `gpus` | function | List the GPUs of the host. |
| `host_info` | function | Describe the daemon. |
| `run_steps` | function | Run a long task in steps. See [`run_steps`](#the-helper-for-a-long-task). |
| `StepsResult` | data class | What a `run_steps` task did. |
| `Env`, `VecEnv` | classes | One environment, and N environments at the same time, with `reset()` and `step()`. See [Environments](#environments-for-reinforcement-learning-and-evaluation). |
| `Step` | named tuple | The result of a step of an environment. |
| `Toolkit` | class | Give the sandbox tools to a model. |
| `ToolResult` | data class | The result of a tool call. |
| `BoxforkError` and fourteen more | exceptions | See [Exceptions](#exceptions). |
| `AsyncSandbox`, `AsyncSnapshot`, `AsyncVolume`, `AsyncPool`, `AsyncEnv`, `AsyncVecEnv` | classes | The async client. See [The async client](#the-async-client). |

All data classes are frozen: you cannot change their fields.

## Connection to the daemon

Each function that calls the daemon accepts the keyword arguments `url` and `api_key`.
The objects that these functions return keep the connection, thus their methods do not need the arguments again.

| Argument | Type | Default |
|---|---|---|
| `url` | `Optional[str]` | The `BOXFORK_URL` variable, then `http://127.0.0.1:7070`. |
| `api_key` | `Optional[str]` | The `BOXFORK_API_KEY` variable, then the key file of a local daemon. |

Rules:

- An address without `http://` or `https://` gets `http://`.
- The SDK reads the key file only when the host in the address is `localhost`, `127.0.0.1` or `::1`.
- The key file is `api-key` in the data directory of the daemon.
- The data directory is `BOXFORK_DATA_DIR`. Without that variable, it is `/var/lib/boxfork` for the root user and `~/.boxfork` for other users.
- If the SDK finds no key, it raises `BoxforkError`.
- If the address is wrong, the SDK raises `BoxforkError`.
- The SDK does not set a time limit on a request. The daemon controls the time limits of sandboxes and commands.
  [How long a command can run](#how-long-a-command-can-run) gives the details.
- The SDK does not follow a redirect. It raises `APIError` with the code `http_error`.
- For a local daemon, the SDK ignores a proxy that the environment names.
- The SDK does not read the `BOXFORK_PIN_CERT` variable.
- The async client opens a maximum of `BOXFORK_MAX_CONNECTIONS` connections to one address from one event loop. See [The async client](#the-async-client).

```python
from boxfork import Sandbox

sbx = Sandbox.create(url="https://sandbox.example.com:7070", api_key="abx_...")
```

## `Sandbox`

A `Sandbox` object controls one sandbox.

| Attribute | Type | Meaning |
|---|---|---|
| `id` | `str` | The identifier of the sandbox. |
| `commands` | `Commands` | Runs commands. See [Commands](#commands). |
| `files` | `Files` | Reads and writes files. See [Files](#files). |
| `info` | `SandboxInfo` | A property. Each read asks the daemon for the current state. |
| `gpus` | `List[GPU]` | A property. The GPUs from the last state that the object got. It does not ask the daemon. |

A `Sandbox` is a context manager. At the end of a `with` block, it kills the sandbox.

### `Sandbox.create`

```python
Sandbox.create(image=None, *, snapshot=None, isolation=None, gpu=0, cpus=None,
               memory_mb=None, timeout=None, env=None, metadata=None, network=True,
               suspend_after=None, volumes=None, placement=None,
               url=None, api_key=None) -> Sandbox
```

This class method creates a sandbox and returns when the sandbox runs.

| Parameter | Type | Default | Meaning |
|---|---|---|---|
| `image` | `Optional[str]` | The default image of the daemon | The image to start from. |
| `snapshot` | `str`, `Snapshot` or `None` | `None` | A snapshot, or its identifier, to start from. Do not give `image` with it. |
| `isolation` | `Optional[str]` | The isolation of the daemon | `"trusted"` for a trusted sandbox: a plain container without gVisor, for your own code only. The daemon refuses it unless it runs with `--allow-trusted`. See [Trusted sandboxes](#trusted-sandboxes). |
| `gpu` | `int` | `0` | The number of full GPUs to attach. |
| `cpus` | `Optional[float]` | The default of the daemon | CPU cores. |
| `memory_mb` | `Optional[int]` | The default of the daemon | Memory in MiB. |
| `timeout` | `Optional[float]` | The default timeout of the daemon | The life of the sandbox in seconds. `0` means that the sandbox never ends. |
| `env` | `Optional[Mapping[str, str]]` | `None` | Environment variables for the sandbox. |
| `metadata` | `Optional[Mapping[str, str]]` | `None` | Labels that the daemon stores and returns. |
| `network` | `bool` | `True` | `False` gives a sandbox without networking. |
| `suspend_after` | `Optional[float]` | The default of the daemon | The idle time in seconds before the daemon suspends the sandbox. `0` means never. A value other than `0` must be 10 or more. |
| `volumes` | `Mount`, `str`, or an iterable of them | `None` | The volumes to mount. A string has the form `"name:/path"` or `"name:/path:ro"`. Each volume must exist. |
| `placement` | `Optional[Mapping[str, str]]` | `None` | For a control service: the labels that the cluster of the sandbox must have, for example `{"region": "eu-west-1"}`. A daemon ignores it. See [../clusters.md](../clusters.md). |

Exceptions:

| Exception | Cause |
|---|---|
| `GPUUnavailable` | The host cannot give the GPUs. |
| `GPUCheckFailed` | A container does not see the GPUs it was given, or its GPU driver fails. A create or fork makes no sandbox, a reset keeps the sandbox as it was, and a failed wake leaves it suspended with its files. |
| `NotFound` | The snapshot or a volume does not exist. |
| `APIError` | The daemon refused the request. `code` is, for example, `invalid_request`, `limit_reached` or `unsupported`. |
| `APIError` with the code `not_permitted` | `isolation="trusted"`, and the daemon runs without `--allow-trusted`. The status is 403. |
| `ValueError` | A string in `volumes` does not have the correct form. |
| `TypeError` | An item of `volumes` is not a `Mount` or a string. Or `placement` is not a mapping of strings to strings. |
| `APIError` with the code `no_cluster` | Only from a control service: no cluster has the labels of `placement`. |

<!-- example: python; prints: sbx_ -->
```python
from boxfork import Sandbox

sbx = Sandbox.create("python:3.12", timeout=600, env={"STAGE": "test"},
                     metadata={"job": "tests"}, network=False)
print(sbx.id)
sbx.kill()
```

A suspended sandbox has the state `"suspended"`. The next command or file operation wakes it.
The sandbox then has its files. It does not have the processes that ran before.

#### Trusted sandboxes

**Caution:** A trusted sandbox has no gVisor, and the kernel of the machine is open to the code in it. Run only your own code in it.
The page [../security.md](../security.md#the-trusted-level-of-one-sandbox) gives what the level protects and what it does not protect.

<!-- example: python; prints: 403 not_permitted -->
```python
import boxfork
from boxfork import APIError, Sandbox

if boxfork.host_info()["allow_trusted"]:
    with Sandbox.create("python:3.12", isolation="trusted") as sbx:
        print(sbx.info.isolation)  # trusted
else:
    try:
        Sandbox.create("python:3.12", isolation="trusted")
    except APIError as e:
        print(e.status, e.code)  # 403 not_permitted
```

A trusted sandbox starts from an image, or from a snapshot of a trusted sandbox.
A different snapshot raises `APIError` with the code `invalid_request`.

### `Sandbox.connect`

```python
Sandbox.connect(sandbox_id, *, url=None, api_key=None) -> Sandbox
```

This class method returns a `Sandbox` object for a sandbox that exists. It raises `NotFound` if the sandbox does not exist.

```python
sbx = Sandbox.connect("sbx_k3v7q2mzj5xw4n6a")
```

### `Sandbox.list`

```python
Sandbox.list(*, url=None, api_key=None) -> List[SandboxInfo]
```

This class method lists the sandboxes of the host, the oldest first.
It returns `SandboxInfo` objects. Use `Sandbox.connect` to control one of them.

```python
for info in Sandbox.list():
    print(info.id, info.image, info.state)
```

### Methods

| Method | Returns | Meaning |
|---|---|---|
| `run(cmd, **options)` | `CommandResult` | Run a command. The same as `commands.run`. |
| `snapshot(*, metadata=None)` | `Snapshot` | Save the files of the sandbox. The snapshot does not contain the processes. |
| `fork(count=1, *, gpu=None, timeout=None, metadata=None, isolation=None)` | `List[Sandbox]` | Make new sandboxes with the same files. |
| `reset(snapshot, *, env=None)` | `None` | Put the sandbox back to the files of a snapshot. The ID stays. |
| `pause()` | `None` | Pause the sandbox. The timeout clock stops. |
| `resume()` | `None` | Resume a paused sandbox. |
| `set_timeout(seconds)` | `None` | Make the sandbox end this number of seconds from now. `0` means never. |
| `kill()` | `bool` | Kill the sandbox. `False` if the sandbox was gone before the call. |
| `forward(port, local_port=0)` | `PortForward` | Listen on a local port and give each connection to a port in the sandbox. See [Ports](#ports). |
| `open_port(port)` | `PortStream` | One connection to a port in the sandbox. See [Ports](#ports). |

The parameters of `fork`:

| Parameter | Type | Default | Meaning |
|---|---|---|---|
| `count` | `int` | `1` | The number of forks, from 1 to 64. |
| `gpu` | `Optional[int]` | The original GPU request | By default, each fork keeps the count, model and minimum memory. A number asks for any free GPUs. `0` asks for none. |
| `timeout` | `Optional[float]` | The default timeout of the daemon | The life of each fork in seconds. |
| `metadata` | `Optional[Mapping[str, str]]` | The metadata of this sandbox | Metadata for the forks. |
| `isolation` | `Optional[str]` | The isolation of this sandbox | `"gvisor"` gives forks under gVisor, also of a trusted sandbox. `"trusted"` works only for a trusted sandbox, and only on a daemon with `--allow-trusted`. |

A fork is all or nothing. If the daemon cannot create one fork, it creates none and the method raises an exception.
A fork has the files of the sandbox. It has none of its processes.

The parameters of `reset`:

| Parameter | Type | Default | Meaning |
|---|---|---|---|
| `snapshot` | `Union[str, Snapshot]` | Necessary | The snapshot, or its ID. It can be a snapshot of a different sandbox. |
| `env` | `Optional[Mapping[str, str]]` | The variables that the snapshot holds | Environment variables for the new container, on top of those of the snapshot. |

After `reset`, the files outside the volumes are those of the snapshot, and all processes are stopped.
The ID, the timeout, the settings, the metadata, the volumes and the GPUs stay.
A command or a file operation that runs at that moment raises `SandboxReset`.

A download is different when its data started to arrive before the reset. The status of the download came before the reset, so the download raises `BoxforkError` with the message "cut short".
If the reset fails, the sandbox stays as it was. A paused sandbox raises `APIError` with the code `sandbox_paused`.
[internals/reset.md](../internals/reset.md) gives the full list of what stays and what goes.

```python
with Sandbox.create("python:3.12") as env:
    env.run("pip install -q numpy", check=True)
    start = env.snapshot()
    for episode in range(10):
        env.reset(start)  # the same id, the files of the start
        env.run("python3 /work/episode.py")
```

<!-- example: python; first: from boxfork import Sandbox -->
```python
with Sandbox.create("python:3.12") as sbx:
    sbx.run("pip install -q numpy", check=True)
    snapshot = sbx.snapshot(metadata={"step": "deps"})

    copies = sbx.fork(3)
    for copy in copies:
        print(copy.id)
        copy.kill()

    sbx.pause()
    sbx.resume()
    sbx.set_timeout(1800)

later = Sandbox.create(snapshot=snapshot)
later.kill()
snapshot.delete()
```

## Commands

`sbx.commands` is a `Commands` object. It has one method.

### `commands.run`

```python
sbx.commands.run(cmd, *, cwd=None, env=None, timeout=None, stdin=None,
                 on_stdout=None, on_stderr=None, check=False) -> CommandResult
```

This method runs one command and waits until it ends. `sbx.run(...)` is the same call.

| Parameter | Type | Default | Meaning |
|---|---|---|---|
| `cmd` | `str` or a sequence of `str` | necessary | A string is a command line for the shell of the sandbox. A list is a program with its arguments, which the sandbox runs directly. |
| `cwd` | `Optional[str]` | The default of the sandbox | The directory in which the command runs. |
| `env` | `Optional[Mapping[str, str]]` | `None` | Environment variables for this command. |
| `timeout` | `Optional[float]` | No time limit | The daemon kills the command after this number of seconds. |
| `stdin` | `str`, `bytes` or `None` | `None` | The input of the command. |
| `on_stdout` | `Optional[Callable[[str], None]]` | `None` | A function that gets the standard output as text while the command runs. |
| `on_stderr` | `Optional[Callable[[str], None]]` | `None` | A function that gets the standard error output as text while the command runs. |
| `check` | `bool` | `False` | `True` raises `CommandError` if the command fails. |

Rules:

- Each call is a new process. A `cd` in one call has no effect on the next call. Use `cwd`.
- Without `on_stdout` and `on_stderr`, the daemon keeps the first 4 MiB of each output.
- With `on_stdout` or `on_stderr`, the daemon streams the output. The functions get all of it.
- With a stream, the result also keeps only the first 4 MiB of each output.
- If an output is longer than 4 MiB, `truncated` is `True` in the result.
- The SDK decodes the output as UTF-8. It replaces bytes that are not valid.

Exceptions:

| Exception | Cause |
|---|---|
| `CommandError` | `check` is `True`, and the command ended with an exit code other than 0, a signal or a time limit. |
| `BoxforkError` | The sandbox cannot start the command, or the stream ended before the command did. |
| `NotFound` | The sandbox does not exist. |
| `APIError` | The daemon refused the request. For a paused sandbox, `code` is `sandbox_paused`. A proxy that gives 502, 503 or 504 also gives this exception, with `code` `http_error`. |
| `DaemonUnreachable` | The connection ended before the answer came. The daemon can have run the command, and the SDK did not send it again. |

<!-- example: python; in: python:3.12 -->
```python
result = sbx.run("ls /etc | wc -l")
print(result.stdout, result.exit_code)

sbx.run(["python3", "-c", "import sys; print(sys.version)"], check=True)
sbx.run("pip install numpy", on_stdout=print, timeout=300)
sbx.run("wc -c", stdin=b"\x00\x01\x02")
sbx.run("pwd", cwd="/tmp", env={"STAGE": "test"})
```

### How long a command can run

A command runs until it ends, until its `timeout`, or until its sandbox ends. The output of the command has no effect on these limits.
Both clients set no time limit of their own, with a stream and without one, also in the tool kit and in `run_steps`.
A command of 20 minutes that printed nothing ran to its end through each of them.

Something between the SDK and the daemon can end the connection first, for example a proxy or a load balancer. When the connection ends, the daemon stops the command.

- Without `on_stdout` and `on_stderr`, the daemon sends nothing until the command ends. A proxy that ends a connection with no traffic, for example nginx after 60 seconds, then ends the command.
  The SDK raises `DaemonUnreachable`, or `APIError` for the 502, 503 or 504 of the proxy. The message says that something between the two can be the cause.
- With `on_stdout` or `on_stderr`, the SDK asks for an empty line after each 15 seconds without output (`X-Boxfork-Beat`), and skips it.
  A proxy then must permit an idle time of 30 seconds or more. A daemon of 0.4.1 or earlier does not send the empty line.
- An SDK of 0.4.1 or earlier does not ask for the empty line. Behind a proxy with a limit of idle time, upgrade it.

To run a long silent command through a proxy, give `on_stdout`. Or let the proxy keep a connection with no traffic for longer than the command.
The page [http-api.md](http-api.md#how-long-a-command-can-run) gives the limits of the daemon, and [decision 44](../decisions.md#44-no-client-stops-the-wait-for-a-command-and-the-stream-of-a-silent-command-gets-an-empty-line-each-15-seconds) gives the reasons.

### `CommandResult`

| Field | Type | Meaning |
|---|---|---|
| `stdout` | `str` | The standard output. |
| `stderr` | `str` | The standard error output. |
| `exit_code` | `int` | The exit code. For a command that a signal ended, 128 plus the number of the signal. |
| `signal` | `str` | The signal that ended the command, for example `"SIGKILL"`. `""` for none. |
| `timed_out` | `bool` | `True` if the time limit ended the command. |
| `truncated` | `bool` | `True` if an output was longer than the limit. |
| `ok` | `bool` | A property. `True` if `exit_code` is 0, with no signal and no time limit. |

## Files

`sbx.files` is a `Files` object. All paths in the sandbox are absolute paths.

| Method | Returns | Meaning |
|---|---|---|
| `read(path)` | `str` | Read a text file as UTF-8. |
| `read_bytes(path)` | `bytes` | Read a file as bytes. |
| `write(path, data, *, executable=False, mode=None)` | `int` | Create or replace a file. Returns its size in bytes. |
| `upload(local_path, path)` | `int` | Copy a file of your machine into the sandbox. Returns its size. |
| `download(path, local_path)` | `int` | Copy a file out of the sandbox. Returns its size. |
| `list(path)` | `List[Entry]` | List the entries of one directory. |
| `stat(path)` | `Entry` | Describe one path. |
| `exists(path)` | `bool` | Tell if the path exists. |
| `remove(path)` | `None` | Remove a file, or a directory and all its contents. |
| `make_dir(path)` | `None` | Make a directory and the directories above it. |
| `rename(old_path, new_path)` | `None` | Move a file or a directory. |

Notes:

- `write` accepts `str` or `bytes`. It creates the directories of the path if they do not exist.
- `mode` is an integer of permission bits, for example `0o644`. `executable=True` gives `0o755` when `mode` is `None`.
- Without `mode` and `executable`, a new file gets `0644` and a file that exists keeps its mode.
- `upload` gives the file in the sandbox the permission bits of the local file.
- `upload` reads the size of the local file first. If the file becomes larger or smaller during the upload, `upload` raises `BoxforkError` and the sandbox keeps no part of the file.
- `download` gives the local file the permission bits of the file in the sandbox, less your umask.
- `download` writes a temporary file in the same directory and then renames it. If it fails, it leaves nothing at `local_path`.
- `read_bytes` and `download` raise `BoxforkError` if the download stops before the end.
- `read` raises `UnicodeDecodeError` if the file is not valid UTF-8.
- `exists` returns `False` only for the error code `not_found`. If the sandbox does not exist, it raises `NotFound`.
- A path that does not exist raises `NotFound` with the code `not_found`.
- Other file errors raise `APIError`. `code` is `permission_denied`, `is_directory`, `not_directory`, `invalid_argument` or `io_error`.

```python
sbx.files.write("/work/run.sh", "#!/bin/sh\necho ok\n", executable=True)
print(sbx.files.read("/work/run.sh"))

sbx.files.upload("./data.csv", "/work/data.csv")
sbx.files.download("/work/result.json", "./result.json")

sbx.files.make_dir("/work/out")
sbx.files.rename("/work/run.sh", "/work/out/run.sh")
for entry in sbx.files.list("/work"):
    print(entry.name, entry.type, entry.size, entry.mode)

if sbx.files.exists("/work/out/run.sh"):
    sbx.files.remove("/work/out")
```

### `Entry`

| Field | Type | Meaning |
|---|---|---|
| `name` | `str` | The last part of the path. |
| `path` | `str` | The absolute path. |
| `type` | `str` | `"file"`, `"dir"`, `"symlink"` or `"other"`. |
| `size` | `int` | The size in bytes. |
| `mode` | `str` | The permission bits as octal text, for example `"0644"`. |
| `modified_at` | `Optional[datetime]` | The time of the last change. |

## Ports

A program in a sandbox can serve a TCP port, and these two calls reach it.
They are what an environment of OpenEnv needs: such an environment serves `reset`, `step` and `state` over HTTP and over a WebSocket on port 8000.

The port is a port of the sandbox's own loopback, from 1 to 65535.
A sandbox without a network has its loopback, so both calls work there.
The daemon opens no network connection into a sandbox.
The bytes pass through the helper.
[http-api.md](http-api.md#post-v1sandboxesidportsport) gives the route, and [../security.md](../security.md#a-port-bridge) gives what the bridge allows.

| Method | Returns | Meaning |
|---|---|---|
| `forward(port, local_port=0)` | `PortForward` | Listen on a local port and give each connection to `port` in the sandbox. |
| `open_port(port)` | `PortStream` | One connection to `port` in the sandbox, with no local listener. |

### `Sandbox.forward`

`forward` gives you a local address.
Anything that speaks to that address speaks to the port in the sandbox.
A client of HTTP, a client of a WebSocket or a program of your own all work.

<!-- example: python; first: from boxfork import Sandbox; prints: 200 -->
```python
import urllib.request

with Sandbox.create("python:3.12-slim") as sbx:
    # The server needs a moment to listen, and the first connection to a
    # port that nothing listens on is an error. So the command waits for
    # it. "-u" is what puts the line of the server in the file at once.
    sbx.run("nohup python3 -u -m http.server 8000 >/tmp/log 2>&1 & "
            "until grep -q 'Serving HTTP' /tmp/log; do sleep 0.1; done")
    with sbx.forward(8000) as ports:
        print(ports.url)                                  # http://127.0.0.1:52341
        with urllib.request.urlopen(ports.url) as answer:
            print(answer.status)
```

A program of your own can wait for the port with `open_port` instead.
A provider of OpenEnv does that before it gives the address to a trainer:

```python
import time
from boxfork import APIError

def wait_for_port(sbx, port, seconds=30):
    """Wait until a program in the sandbox listens on the port."""
    deadline = time.monotonic() + seconds
    while True:
        try:
            sbx.open_port(port).close()
            return
        except APIError as e:
            if e.code != "port_closed" or time.monotonic() > deadline:
                raise
            time.sleep(0.1)
```

| Parameter | Type | Default | Meaning |
|---|---|---|---|
| `port` | `int` | Necessary | The port inside the sandbox, from 1 to 65535. |
| `local_port` | `int` | `0` | The local port. `0` asks for a free one. |

| Member | Type | Meaning |
|---|---|---|
| `address` | `Tuple[str, int]` | The local address, as `(host, port)`. |
| `url` | `str` | The same address as `http://127.0.0.1:<port>`. |
| `port` | `int` | The port inside the sandbox. |
| `sandbox_id` | `str` | The sandbox. |
| `last_error` | `Optional[BaseException]` | Why the last local connection failed. `None` when the last one did not fail. |
| `close()` | `None` | Stop listening and end the connections that are open. |

The rules of a forward:

- It listens on `127.0.0.1` only. Nobody else on the network reaches the local port.
- It takes connections in a thread of its own, so the call comes back as soon as the local port is open.
- Each local connection it takes opens one connection to the port of the sandbox.
- `close()`, and the end of a `with` block, stops the listener and ends each connection that is open.
  A local client that keeps a connection open, such as a client of a WebSocket, does not hold `close()`.
- The end of a local connection is the end of the input of the program in the sandbox. That program can still answer.
  The sync client does this over an HTTPS daemon as well: the write side of the socket under TLS is what ends.
  The async client does not pass it on over HTTPS; see [Ports in the async client](#ports-in-the-async-client).
- A local client that **closes** its connection is the same end to `asyncio`.
  So the async client does not pass that on over HTTPS either, and the bridge stays open.
  The helper in the sandbox and the lease on the sandbox stay with it, until one of these four:

  1. The program in the sandbox closes its side.
  2. The program sends something, which fails on the local connection that is closed.
  3. `close()` of the forward.
  4. The timeout of the sandbox.

  A server of HTTP ends an idle connection of its own after a few seconds.
  A WebSocket ends with its closing handshake.
  So both of those end the bridge.
  A server that holds an idle connection open for ever does not end it.
  It keeps one helper and one lease for each local client that went away.
  The sync client over HTTPS, and both clients over HTTP, end the input of the program at once.
- A bridge that did not end on its own reaches the local client as a **reset**, and not as the end of its stream.
  Thus a client that reads an answer to the end of a stream does not read a part of it as the whole of it.
  `last_error` then holds `BridgeCut`.
  [http-api.md](http-api.md#how-the-connection-ends) gives the ends that this covers, and the one end that it does not.
- `close()` ends each local connection and sends no reset of its own.
  A local client that reads to the end of a stream thus reads the end of its stream and not a cut.
  You asked for the close, and a reset drops the bytes that the local client did not read yet.
  What a local client sent, and the program in the sandbox did not read yet, can go with the close as well.
  `close()` of one bridge waits for those bytes, as [What `close()` of a bridge does](#what-close-of-a-bridge-does) says. A forward that is closing does not wait for each of its connections.
- A local port that is taken makes `forward` raise `OSError`.

A listener cannot raise into your code, so a connection that gets no bridge is closed and `last_error` says why.
A port that nothing listens on in the sandbox is the usual reason: start the program first, and open the connection again.

`last_error` is about the last connection and not about the life of the forward.
A connection that gets its bridge clears it, so a failure that is over does not read as one that is now.
A connection whose bridge the sandbox ended puts `BridgeCut` there.
With several connections at one time it holds the failure of the last one that failed.
The next connection to get a bridge clears it.

```python
with sbx.forward(8000) as ports:
    ...
    if ports.last_error is not None:
        print("the last connection failed:", ports.last_error)
```

### `Sandbox.open_port`

`open_port` gives one connection, for code that speaks the protocol of the port itself and wants no local listener.

```python
with sbx.open_port(8000) as stream:
    stream.sendall(b"GET /state HTTP/1.0\r\n\r\n")
    stream.end_input()
    answer = b""
    while True:
        piece = stream.recv()
        if not piece:
            break
        answer += piece
```

| Member | Returns | Meaning |
|---|---|---|
| `recv(size=65536)` | `bytes` | Up to `size` bytes of what the port sent. `b""` at its end. |
| `sendall(data)` | `None` | Send every byte of `data` to the port. |
| `end_input()` | `None` | Say that nothing more follows. The program can still answer. |
| `close()` | `None` | End the connection. It comes back when the program in the sandbox has every byte that `sendall` took, or it raises. See [What `close()` of a bridge does](#what-close-of-a-bridge-does). |
| `raw` | `socket.socket` | The socket under the stream, for code that takes one. |

`end_input()` of the sync client works over an HTTPS daemon as well.
The write side of the socket under TLS is what ends, and the TLS session stays.
So the rest of the answer arrives as the bytes of the port.
`sendall` after `end_input()` raises `BoxforkError`: the write side is gone, and the bytes reach nothing.
The async client raises over HTTPS; see [Ports in the async client](#ports-in-the-async-client).

`recv` gives `b""` at the end of the stream of the program in the sandbox.
That is the one end which means that the answer is whole.
A bridge that did not end on its own raises `BridgeCut` instead. These are the causes:

- The sandbox was killed or reset, or it reached its timeout.
- The daemon, or a control service on the way, stopped or was killed.
- The program in the sandbox reset its connection.

On Kubernetes, one more cause is a client that took no bytes for 45 seconds while the port had more to send.
The API service then cuts the bridge. A reset carries no reason, so the text of `BridgeCut` names each of these causes.
The bytes and the end of the stream come from the program in the sandbox. They are as trusted as the code in the sandbox.
A client that reads an answer to the end of a stream must read the two ends apart.

A daemon, an API service or a control service that is killed, with `SIGKILL` for example, resets each bridge.
Each of them sets a linger of 0 on the connection of a bridge from the start.
The close that the system does for a killed process is then a reset, and `recv` raises `BridgeCut`.
A crash of the machine of the daemon sends nothing at all, and this SDK puts no TCP keep-alive on a bridge.

**A send in another thread can take the reset.** The system gives a reset to the first call after it, a read or a write.
The read after it then gets the end of the stream. The sync client thus asks the system for the state of the connection when `recv` gets that end.
A connection that the other side reset is closed. `recv` then raises `BridgeCut`, while the input of the bridge did not end ([sandbox.py](../../sdk/python/src/boxfork/sandbox.py), `_api.reset_seen`).

The forward does the same for its bridge, and resets its local client. This works on Linux and macOS.
A local program learns of a cut from the reset on its own connection. Its own write can take that reset before its read, as with any peer of TCP.
The read then gets an end of the stream. So a program that sends while it reads must look at the result of its writes too.

Over HTTPS, the TLS session that a send broke fails the next read on most versions of Python. Each failure of TLS on an open bridge is `BridgeCut`.
On Python 3.9 the read after it gets an empty read in place of a failure. So the sync client asks for the state of the connection under TLS too.

The async client gets the failure of a send in its reader: asyncio gives it to the reader of the same connection.
That failure is a reset on Linux and a broken pipe on macOS. The async client reads each of them as `BridgeCut`.

**An end with a reset under it.** An end can reach the client first and the reset right after it: a FIN, or over HTTPS an end without the goodbye of TLS.
Then asyncio gives the read the end, and a send takes the reset after it.
So the async client asks for the state of the connection too, when asyncio gives it the end ([aio.py](../../sdk/python/src/boxfork/aio.py), `_EndOfStream`). Its forward does the same.
A connection that was reset by then is closed, and `recv` raises `BridgeCut`.

Over HTTPS the async client asks only at that moment. After the end, asyncio closes the connection itself, and the state then shows that close.
On Python 3.9 and 3.10, an ordinary end over HTTPS arrives after asyncio closed the socket, so there is no state to ask for. A reset there reaches the read as an error all the same.

```python
from boxfork import BridgeCut

with sbx.open_port(8000) as stream:
    stream.sendall(b"GET /state HTTP/1.0\r\n\r\n")
    stream.end_input()
    try:
        answer = b""
        while True:
            piece = stream.recv()
            if not piece:
                break
            answer += piece
    except BridgeCut as cut:
        print("the answer is not whole:", cut)
```

#### What `close()` of a bridge does

`close()` comes back when every byte that `sendall` took is with the program in the sandbox, or it raises an error.

1. It ends the input after the last byte, as `end_input()` does.
2. It reads what the port sends and drops it.
3. It waits a maximum of 2 seconds for the program in the sandbox to close its side. Then it closes the connection.

| What occurs | What `close()` does |
|---|---|
| The program closes its side. | It comes back. |
| The bridge is cut before that: a kill, a reset, the timeout of the sandbox, a daemon or a control service that stopped, or a program that reset its connection. | It raises `BridgeCut`, because bytes on their way can be lost. If `recv` raised that `BridgeCut` before, `close()` does not raise it again. |
| The program does not close its side in 2 seconds. | It raises `CloseNotConfirmed`, because it is not known that the bytes arrived. |
| `sendall` sent no byte. | It closes the connection at once. No byte can be lost. |

What `close()` gives for each client and each daemon, after a `sendall`:

| Client and daemon | The program closes its side at the end of its input | The program sends while `close()` waits | The program holds its side open | The bridge is cut |
|---|---|---|---|---|
| Sync, `http://` or `https://` | It comes back. | It comes back. | `CloseNotConfirmed` | `BridgeCut` |
| Async, `http://` | It comes back. | It comes back. | `CloseNotConfirmed` | `BridgeCut` |
| Async, `https://` | It comes back. | `CloseNotConfirmed`: bytes can be lost | `CloseNotConfirmed` | `BridgeCut` |

So no client raises on an ordinary close, where the program reads its input to the end and then closes its side.

At the end of a `with` or `async with` block that raised, the bridge closes and the error of the block goes out.
The close then raises no `BridgeCut` and no `CloseNotConfirmed` over it.
At the end of a block that did not raise, the block raises what `close()` raises.

The reason is Linux.
On Linux, a close of a socket with unread bytes of the port is a reset.
A reset drops the bytes that the system did not send yet.
After `sendall` comes back, the system of the client can hold 4 MiB or more.

The daemon reads the reset as a client that went away.
The program in the sandbox then reads an ordinary end of an input that is not whole.
A kill of the sandbox right after a `close()` that did not wait also cuts those bytes.
Issue [#176](https://github.com/mvplab-ai/boxfork/issues/176) gives the measurements.

To know that the program has every byte, with no limit of time, call `end_input()` and read the answer to its end with `recv`.

A port that nothing listens on raises `APIError` with the code `port_closed`.
The daemon answers that before it hands any connection over, so you never get a connection that answers nothing.
A sandbox of a build before this route raises `APIError` with the code `helper_too_old`.
Create such a sandbox again, or make it again from a snapshot of it.

### Ports in the async client

`AsyncSandbox` has the same two calls. `forward` gives an object to `await`, or to use in an `async with` block, as `AsyncSandbox.create` does.

<!-- example: python; prints: http://127.0.0.1: -->
```python
import asyncio
from boxfork import AsyncSandbox

async def main():
    async with AsyncSandbox.create("python:3.12-slim") as sbx:
        await sbx.run("nohup python3 -u -m http.server 8000 >/tmp/log 2>&1 & "
                      "until grep -q 'Serving HTTP' /tmp/log; do sleep 0.1; done")
        async with sbx.forward(8000) as ports:
            print(ports.url)
            reader, writer = (await sbx.open_port(8000)).raw
            writer.write(b"GET / HTTP/1.0\r\n\r\n")
            await writer.drain()
            print(await reader.read(64))
            writer.close()

asyncio.run(main())
```

`AsyncPortForward` and `AsyncPortStream` have the members of their sync twins.
The differences:

- `recv`, `sendall` and `close` are coroutines. Use `await`.
- `end_input()` is not a coroutine: it is one system call and nothing waits for its answer.
- `raw` of `AsyncPortStream` is the reader and the writer of `asyncio`, as `(reader, writer)`.
- The end of an input needs an `http://` daemon. See below.

A bridge of the async client opens a connection of its own.
It takes no connection of the set that the client shares, which `BOXFORK_MAX_CONNECTIONS` bounds,
so a bridge that lasts for hours starves no other call.
The number of bridges at one time is bounded by nothing but the limits of the machine.

#### The end of an input over HTTPS

`asyncio` has no end of a write side under TLS, so the async client gives none:

- `AsyncPortStream.end_input()` raises `BoxforkError` over HTTPS, and the bridge stays as it was.
  The message says what to use instead.
- `AsyncPortForward` does not pass the end of a local client's input on over HTTPS.
  It stops reading that local client and keeps the bridge open.
  The bytes that arrived are all out, and the answer of the port still reaches the local client.
  A program that answers only at the end of its input does not answer such a client.
  A local client that **closes** its connection is the same case; see the rules of a forward above.

Use the sync client for a program of that kind over HTTPS.
A protocol with a length or a terminator of its own, as HTTP and a WebSocket have, needs no end of an input at all.

The reason is `asyncio` itself.
Its TLS transport cannot write an end of a stream.
The transport under it holds records that the TLS layer did not give it yet, so an end written there cuts those records off.
The program in the sandbox then reads a clean end of an input that is short of its last bytes, and nothing says so.
The async client writes no such end, so it cuts no input short.

#### `close()` of a bridge in the async client

Over an `http://` daemon, `close()` does what [`close()` of the sync client](#what-close-of-a-bridge-does) does.

Over HTTPS, `asyncio` has no end of an input but its close.
That close sends what `asyncio` holds and the goodbye of TLS.
It completes when the goodbye of the daemon arrives, and the daemon sends that when the program closes its side.
So a close that completes in 2 seconds is the close of the program, and `close()` comes back.

If the program sends while the close waits, `asyncio` ends the close at once with an `SSLError`, and bytes on their way go with it.
`close()` then raises `CloseNotConfirmed`.
To prevent this, read the answer of the port to its end before `close()`, or use the sync client.
We measured the three cases on Linux with Python 3.9.25, 3.10.22, 3.12.16 and 3.15.3, and each version gave the same result.

`close()` closes the connection in all cases: `asyncio` sends what it still holds, and then the goodbye of TLS.
`close()` waits a maximum of 2 seconds for that, and `asyncio` finishes it in the background after that.
On Python 3.11 and later, `asyncio` gives up the goodbye of TLS after 30 seconds and closes the socket.
On Python 3.9 and 3.10, the socket stays open until the program in the sandbox closes its side.
Until then, the bridge, the helper and the lease of the sandbox stay too, and the timeout of the sandbox is the last bound.

### Limits of the two calls

- A bridge carries TCP. A port of UDP is not reached.
- A bridge does not go through an HTTP proxy. A proxy that this machine names for the address of the daemon makes both calls raise `BoxforkError` that says so. The other calls of the SDK go through one.
- A client that goes away without a word keeps the connection open.
  The daemon finds such a client when it next writes to it.
  For a port that sends nothing, the timeout of the sandbox ends the connection.
- A local connection of a forward that breaks reaches the program in the sandbox as the end of its input, and not as an error.
  So a program that reads its input to the end and then answers can answer a request that is cut short.
  A protocol with a length or a terminator of its own, as HTTP and a WebSocket have, does not have this limit.
- A connection takes a lease on the sandbox: it wakes a suspended sandbox, and it keeps the sandbox from a suspension while it is open.
  The timeout of the sandbox still ends it, and a kill or a reset ends it.
- One sandbox takes many connections at the same time. Each is one exec of the engine, about 10 ms.
  It takes a maximum of 128 by default, the setting `--max-sessions` of the daemon, with its terminal sessions. The next one gives `APIError` with the code `limit_reached`.
- Both calls work through a control service, with its address and its key. It refuses them for a cluster of 0.4.1 or earlier with `APIError` and the code `unsupported`.
  A cluster on Kubernetes before 1.30 refuses them with that code too.
  The 66 port tests of this SDK passed through a control service over HTTP and over HTTPS, with [scripts/proof/behind-control](../../scripts/proof/behind-control).
- On Kubernetes 1.30 and later, both calls work as on a daemon. Each connection is one exec of the API server, about 20 ms, and the API server carries each byte.
  A sandbox from a pod made before the upgrade gives `APIError` with the code `helper_too_old`: create the sandbox again.
  A client that reads nothing for 45 seconds gets `BridgeCut`, if the port has more to send than the buffers hold.
  That occurs also after the program closed its side.

## `SandboxInfo`

`Sandbox.list()` and the `info` property return this data class.

| Field | Type | Meaning |
|---|---|---|
| `id` | `str` | The identifier of the sandbox. |
| `image` | `str` | The image. |
| `state` | `str` | `"running"`, `"paused"` or `"suspended"`. |
| `isolation` | `str` | `"gvisor"`, `"container"` or `"process"`, as the daemon gives it. `"trusted"` for a trusted sandbox, which runs without gVisor. |
| `cpus` | `float` | The CPU limit, in cores. `0` means no limit, which is the value with the isolation `"process"`. |
| `memory_mb` | `int` | The memory limit, in MiB. `0` means no limit, which is the value with the isolation `"process"`. |
| `gpus` | `List[GPU]` | The GPUs of the sandbox. |
| `network` | `bool` | `True` if the sandbox has networking. |
| `metadata` | `Dict[str, str]` | The metadata. |
| `created_at` | `Optional[datetime]` | The time of creation. |
| `expires_at` | `Optional[datetime]` | The time when the daemon kills the sandbox. `None` for a sandbox without a timeout and for a paused sandbox. |
| `snapshot` | `str` | The snapshot from which the sandbox came. `""` for none. |
| `gpu_verified` | `bool` | `True` if the sandbox reported exactly its own GPUs. |
| `suspend_after` | `int` | The idle time in seconds before a suspension. `0` means never. |
| `unsaved_paths` | `Tuple[str, ...]` | The directories that the image keeps in its own volumes. A snapshot does not contain them. |
| `volumes` | `Tuple[Mount, ...]` | The mounted volumes: those of the request and the default volumes of the daemon. |
| `workdir` | `str` | The directory where a command starts when it names none: the working directory of the image. With the isolation `"process"`, it is the folder of the sandbox, the one place besides its writable volumes where a file can be written. It changes at a reset and at a wake. `""` from a daemon of an earlier build. |
| `stuck` | `str` | Why this daemon cannot bring the sandbox back: it refuses a wake and a reset. The text tells what to do. `""` when the daemon can bring it back, and from a daemon of an earlier build. See the field `stuck` in [the HTTP API](http-api.md#the-sandbox-object). |

## `Snapshot`

| Field | Type | Meaning |
|---|---|---|
| `id` | `str` | The identifier of the snapshot. |
| `sandbox_id` | `str` | The sandbox that the snapshot came from. |
| `image` | `str` | The image of that sandbox. |
| `metadata` | `Dict[str, str]` | The metadata. |
| `created_at` | `Optional[datetime]` | The time of creation. |
| `excluded_paths` | `Tuple[str, ...]` | The directories of the sandbox that the snapshot does not contain. |
| `isolation` | `str` | The isolation of the sandbox that the snapshot came from, for example `"gvisor"` or `"trusted"`. Only a snapshot with `"trusted"` can start a trusted sandbox. `""` from a daemon of an earlier build. |

| Method | Returns | Meaning |
|---|---|---|
| `Snapshot.list(*, url=None, api_key=None)` | `List[Snapshot]` | A class method. List the snapshots, the oldest first. |
| `delete()` | `None` | Delete the snapshot. |

`sbx.snapshot()` creates a snapshot. `Sandbox.create(snapshot=...)` creates a sandbox from it.
`delete()` raises `APIError` with the code `in_use` while a sandbox or a pool uses the snapshot.

```python
from boxfork import Sandbox, Snapshot

for snap in Snapshot.list():
    print(snap.id, snap.sandbox_id, snap.created_at)

sbx = Sandbox.create(snapshot="snap_p4c6w2yzr7mq3b5d")
```

## `Volume` and `Mount`

A volume is storage that stays when a sandbox goes. Sandboxes that mount the same volume share it.

| Field of `Volume` | Type | Meaning |
|---|---|---|
| `name` | `str` | The name of the volume. |
| `created_at` | `Optional[datetime]` | The time of creation. |
| `sandboxes` | `Tuple[str, ...]` | The identifiers of the sandboxes that mount the volume. |
| `default_path` | `str` | The path at which each new sandbox mounts the volume. `""` if the volume is not a default volume of the daemon. |

| Method | Returns | Meaning |
|---|---|---|
| `Volume.create(name, *, placement=None, url=None, api_key=None)` | `Volume` | A class method. Create an empty volume. `placement` is as for `Sandbox.create`. |
| `Volume.list(*, url=None, api_key=None)` | `List[Volume]` | A class method. List the volumes in the sequence of their names. |
| `at(path, *, read_only=False)` | `Mount` | This volume at a path, for the `volumes` parameter of `Sandbox.create`. |
| `delete()` | `None` | Delete the volume and all its contents. |

- A name has 1 to 63 characters: lower-case letters, digits, `.`, `_` and `-`. The first character is a letter or a digit.
- `Volume.create` raises `APIError` with the code `already_exists` if the name is in use.
- `delete()` raises `APIError` with the code `in_use` while a sandbox mounts the volume. A suspended sandbox also counts.

| Field of `Mount` | Type | Default | Meaning |
|---|---|---|---|
| `name` | `str` | necessary | The name of the volume. |
| `path` | `str` | necessary | The absolute path in the sandbox. |
| `read_only` | `bool` | `False` | `True` if the sandbox can read the volume but cannot write to it. |

`Mount.parse(text)` is a class method. It reads a string of the form `"name:/path"`, `"name:/path:ro"` or `"name:/path:rw"` and returns a `Mount`.
It raises `ValueError` for a string of a different form.

<!-- example: python; prints: kept -->
```python
from boxfork import Sandbox, Volume

data = Volume.create("data")
with Sandbox.create(volumes=[data.at("/data")]) as sbx:
    sbx.run("echo kept > /data/note")
with Sandbox.create(volumes=["data:/data:ro"]) as sbx:
    print(sbx.run("cat /data/note").stdout)
data.delete()
```

## `Pool`

A pool keeps sandboxes started for one image or one snapshot.
A `Sandbox.create` call for the same image or snapshot, `isolation`, `cpus`, `memory_mb` and `network` gets a waiting sandbox.
A call with `gpu`, `env` or `volumes` does not get a waiting sandbox. The daemon creates that sandbox in the usual way.

| Field | Type | Meaning |
|---|---|---|
| `id` | `str` | The identifier of the pool. |
| `image` | `str` | The image of the sandboxes. `""` for a pool of a snapshot. |
| `snapshot` | `str` | The snapshot of the sandboxes. `""` for a pool of an image. |
| `isolation` | `str` | The isolation of the sandboxes: the isolation of the daemon, or `"trusted"`. `""` from a daemon of an earlier build. |
| `size` | `int` | The number of sandboxes that the pool keeps. |
| `cpus` | `float` | The CPU limit of each sandbox. |
| `memory_mb` | `int` | The memory limit of each sandbox, in MiB. |
| `network` | `bool` | `True` if the sandboxes have networking. |
| `created_at` | `Optional[datetime]` | The time of creation. |
| `ready` | `int` | The number of waiting sandboxes at the time of the read. |
| `last_error` | `str` | The reason why the daemon did not start the last sandbox of the pool. `""` for none. |

### `Pool.create`

```python
Pool.create(image=None, *, size, snapshot=None, isolation=None, cpus=None,
            memory_mb=None, network=True, placement=None, url=None,
            api_key=None) -> Pool
```

This class method creates a pool. It returns immediately, and the daemon starts the sandboxes after that.
If a pool for the same image or snapshot, `isolation`, `cpus`, `memory_mb` and `network` exists, the call changes its size.

| Parameter | Type | Default | Meaning |
|---|---|---|---|
| `image` | `Optional[str]` | The default image of the daemon | The image of the sandboxes. |
| `size` | `int` | necessary | The number of sandboxes to keep. The minimum is 1. |
| `snapshot` | `str`, `Snapshot` or `None` | `None` | A snapshot to start from. Do not give `image` with it. |
| `isolation` | `Optional[str]` | The isolation of the daemon | `"trusted"` for a pool of trusted sandboxes, on a daemon with `--allow-trusted`. Only `Sandbox.create(..., isolation="trusted")` gets a sandbox from it. |
| `cpus` | `Optional[float]` | The default of the daemon | CPU cores of each sandbox. |
| `memory_mb` | `Optional[int]` | The default of the daemon | Memory of each sandbox in MiB. |
| `network` | `bool` | `True` | `False` gives sandboxes without networking. |
| `placement` | `Optional[Mapping[str, str]]` | `None` | As for `Sandbox.create`. Through a control service, a pool with the same shape in a different cluster is a different pool. |

The call raises `APIError` with the code `limit_reached` if the pools go above the limit of the host.

### Other methods

| Method | Returns | Meaning |
|---|---|---|
| `Pool.list(*, url=None, api_key=None)` | `List[Pool]` | A class method. List the pools, the oldest first. |
| `refresh()` | `Pool` | Return the pool with its current state. Raises `NotFound` if the pool is gone. |
| `wait(timeout=120.0)` | `Pool` | Wait until all sandboxes of the pool are ready. Return the pool with its state at that time. |
| `resize(size)` | `Pool` | Change the number of sandboxes that the pool keeps. Raises `NotFound` if the pool is gone. |
| `delete()` | `None` | Delete the pool and its waiting sandboxes. Sandboxes that the daemon handed out stay. |

`wait` asks the daemon again each 0.05 seconds.
It raises `BoxforkError` when the daemon cannot start a sandbox of the pool. The message has the reason.
It raises the built-in `TimeoutError` after `timeout` seconds.

A `Pool` object is frozen. `refresh`, `wait` and `resize` return a new object.

<!-- example: python; time: 600 -->
```python
from boxfork import Pool, Sandbox

pool = Pool.create("python:3.12", size=8).wait()
print(pool.ready, pool.size)

sbx = Sandbox.create("python:3.12")
sbx.kill()

pool = pool.resize(4)
pool.delete()
```

## `gpus`, `host_info` and `GPU`

```python
boxfork.gpus(*, url=None, api_key=None) -> List[GPU]
boxfork.host_info(*, url=None, api_key=None) -> Dict[str, Any]
```

`gpus()` lists the GPUs of the host. On a host without a GPU, the list is empty.
`host_info()` returns the answer of `GET /v1/info` as a dictionary. [http-api.md](http-api.md#get-v1info) describes its fields.
`allow_trusted` is `True` if the daemon permits trusted sandboxes. It is `False` from a daemon of an earlier build, which does not give the field.

| Field of `GPU` | Type | Meaning |
|---|---|---|
| `index` | `int` | The index of the device. |
| `uuid` | `str` | The identifier that the driver gives the device. |
| `name` | `str` | The model name. |
| `memory_mb` | `int` | The memory of the device in MiB. |
| `sandbox_id` | `str` | The sandbox that holds the device. `""` if the device is free. |
| `busy` | `bool` | `True` if a program that is not boxfork uses the device. |
| `missing` | `bool` | `True` if the driver does not list the device at this time. |
| `suspect` | `bool` | `True` if the last sandbox that got the device failed the GPU check. |

In `SandboxInfo.gpus`, only the first five fields have values from the daemon.

<!-- example: python -->
```python
import boxfork

info = boxfork.host_info()
print(info["version"], info["isolation"], info["gpus"])
for gpu in boxfork.gpus():
    print(gpu.index, gpu.name, gpu.sandbox_id or "free")
```

## The helper for a long task

`run_steps` runs a long task in steps and continues in a new sandbox when the sandbox ended.
[Long tasks](../guide.md#long-tasks-and-a-sandbox-that-ends-in-the-middle-of-one) in the guide gives the pattern and the reason for it.

```python
boxfork.run_steps(steps, *, max_restarts=3, **options) -> StepsResult
```

| Argument | Type | Default | Meaning |
|---|---|---|---|
| `steps` | `Sequence[Union[str, Sequence[str]]]` | necessary | The command of each step, in the sequence of the steps. Each command is as `commands.run` takes it. A step is a command only: it takes no argument of `commands.run`, such as `cwd`, `timeout` or `on_stdout`. |
| `max_restarts` | `int` | `3` | How many new sandboxes the helper can start after an end of a sandbox. |
| `**options` | | | The keyword arguments of `Sandbox.create`, for each sandbox of the task. `timeout` is the lifetime of each sandbox of the task, and not a limit for the task or for one step. |

What the helper does:

1. It creates one sandbox with `options`.
2. It runs the steps in order. After each step but the last one, it saves the files of the sandbox as a snapshot.
   A step is done when its files are saved.
3. When a step loses its sandbox, it kills that sandbox and creates a new one from the last snapshot. Then it runs the same step again. Before the first snapshot it uses the image again.
   `gpu_check_failed` is not an end. A failed wake leaves the sandbox suspended
   with its files. The error reaches the caller.
4. An end during the save is an end too. The files of that step are gone, so the helper runs that step again in the new sandbox.
5. At the end it kills the sandbox and deletes each snapshot that it made. It does this also when the task fails, and after Ctrl-C.
6. When it cannot remove something that it made, it tells the caller with `LeftBehind`.
   See [What a cleanup that fails gives](#what-a-cleanup-that-fails-gives).

It returns a `StepsResult`:

| Field | Type | Meaning |
|---|---|---|
| `results` | `Tuple[CommandResult, ...]` | The result of each step. For a step that ran two times, it is the result of the run that completed. |
| `restarts` | `int` | How many new sandboxes the helper started. |

Rules:

- **A step can run two times.** A new sandbox has the files of the step before it. Write each step so that a second run from that state gives the same result.
- **A snapshot holds files, not processes.** A step must write to a file what the next step needs. The processes of a step do not continue in a new sandbox.
- **A snapshot does not hold a volume.** A new sandbox mounts the volume as the sandbox that ended left it, and not as the snapshot had it.
  A step that writes to a volume must give the same result when it runs again on the files that it wrote before.
- **A snapshot does not hold each directory of the sandbox.** `Snapshot.excluded_paths` gives the directories that are not in it: where it had a volume, and what its image keeps in a volume of its own.
  A step that writes to such a directory loses those files in a new sandbox, and the daemon gives no error for that.
- The helper deletes each snapshot that it made. Put a result that must stay on a volume, or read it from `results`.
- A snapshot goes as soon as nothing needs it. A task holds the last snapshot. After a new start it also holds the snapshot that its sandbox came from.
- The helper makes the next snapshot before it deletes the spare one. For that moment the host has one snapshot more. A snapshot that the daemon refuses to delete stays until the end of the task.
- A snapshot that the caller gives with `snapshot=...` is not a snapshot of the helper. The helper does not delete it.
- Each new sandbox gets the options of the caller, with the last snapshot in place of the image. Its timeout starts again.
  The helper reads the options one time, so an option such as `volumes` can be an iterable that gives its items one time.
- The helper starts a new sandbox only after an end of a sandbox. It does not run a step again for another reason.

Errors:

| Error | Cause |
|---|---|
| `StepFailed` | A step failed for a reason of its own: an exit code that is not 0, or a signal. The sandbox still ran, so the helper does not run the step again. `completed` holds the result of each step before it. |
| `TooManyRestarts` | The sandbox ended again after `max_restarts` new sandboxes. The error names the step and the last end. `completed` holds the result of each step that completed. |
| `LeftBehind` | The task completed, and the cleanup could not remove everything that it made or could not read the list of the snapshots. `result` holds what the task did. `sandboxes` and `snapshots` are empty when the cleanup has no identifier for what stays, and then nothing can be left. |
| `ValueError` | `steps` is one string, `steps` is empty, or `max_restarts` is less than 0. |
| Each other error | It reaches the caller as it is. The helper does not start a new sandbox for it. |

How the helper tells an end of the sandbox from an error of the command:

| Answer of the daemon | What the helper does |
|---|---|
| 404 `sandbox_not_found` | The sandbox is gone. The helper starts a new sandbox. |
| No answer, thus `DaemonUnreachable` | The helper raises. No answer says nothing about the sandbox. |
| Each other error | The helper asks the sandbox to run `true`. A 404, or the code `internal`, for that command says that the sandbox is gone. |

The last row covers a sandbox whose container stopped on its own.
The command that ran gets 500 `internal`, and so does each later command on that sandbox.
[What your program sees](../guide.md#what-your-program-sees) in the guide gives these answers.

Each other answer to `true` is about something else: the key, a sandbox that somebody paused, or the request.
A control service answers 502 or 503 `cluster_unavailable` for a cluster that it cannot reach.
That says as little about the sandbox as no answer at all.
The helper then raises the error of the step. It does not kill the sandbox and it starts no new one.

The daemon keeps no record of an end ([#130](https://github.com/mvplab-ai/boxfork/issues/130)), so two answers of 500 `internal` in sequence are an end for the helper.
A sandbox that still runs and gives 500 `internal` two times thus costs one new sandbox.
This is safe, because a step can run two times.

```python
from boxfork import StepFailed, TooManyRestarts, run_steps

try:
    out = run_steps(["python3 prepare.py", "python3 train.py"], image="python:3.12", timeout=3600)
except StepFailed as e:
    print("step", e.step, "failed with", e.result.exit_code, e.result.stderr)
except TooManyRestarts as e:
    print("step", e.step, "lost", e.restarts + 1, "sandboxes; the last end:", e.reason)
else:
    print(out.results[-1].stdout, "new starts:", out.restarts)
```

`boxfork.aio.run_steps` is the same call for `asyncio`, with `await`.
A cancel of the call removes the sandbox and the snapshots of the task, and then the `CancelledError` reaches the caller.
A cancel during a save can leave a snapshot although the cleanup gives no error. The section that follows says how to find it.

### What a cleanup that fails gives

The helper kills each sandbox that it made and deletes each snapshot that it made.
Each snapshot of one task carries the metadata `boxfork.run_steps`, with the identifier of that task as the value.
The cleanup deletes each snapshot that carries the mark of its task, also one whose identifier it never read.
A snapshot of another task has another value, and the snapshot of the caller has no such key, so neither of those goes.

| When | What the caller gets |
|---|---|
| The task completed | `LeftBehind`. Its `result` holds what the task did, and `sandboxes`, `snapshots` and `mark` say what stays. |
| The task failed | The error of the task, with a `LeftBehind` in the chain of `__context__`. |
| Ctrl-C or a cancel | The `KeyboardInterrupt` or the `CancelledError`, with a `LeftBehind` in the chain of `__context__`. |

The helper makes `LeftBehind` the `__context__` of the error that it raises.
A caller that awaits a task that it cancelled can get one `CancelledError` more in front of that, and `asyncio.wait_for` adds a `TimeoutError`.
So walk the chain:

```python
from boxfork import LeftBehind


def left_behind(error):
    """The `LeftBehind` in the chain of an error, or None."""
    while error is not None:
        if isinstance(error, LeftBehind):
            return error
        error = error.__context__
    return None
```

The number of links depends on the version of Python, so do not take the first link.
These chains were measured on 3.9, on 3.12 and on 3.15.
On 3.12 and on 3.15 a caller that awaits a task that it cancelled gets `CancelledError`, then `LeftBehind`.
With `asyncio.wait_for` a `TimeoutError` comes before those two.
On 3.9 each of those two chains has one `CancelledError` more.

One snapshot can stay after a cleanup that gives no error, and that is the only case of its kind.
A second Ctrl-C during the cleanup can leave something too, and so can a cluster that does not answer the list.
In each of those the caller gets an error.

The daemon writes a snapshot down before it asks the engine to save the files, and it gives the engine 15 minutes.
It finishes the save also when its caller hung up.
So an interrupt during a save can leave a snapshot that the daemon records after the cleanup read the list.
Look for such a snapshot with `Snapshot.list()` and the metadata key `boxfork.run_steps`, and delete each one that you find:

```python
from boxfork import Snapshot

for snap in Snapshot.list():
    if "boxfork.run_steps" in snap.metadata:
        snap.delete()
```

This finds the snapshot of each task that used the helper, and not only of your own task.
A task that runs holds a snapshot with that key. So do this only when you know that no task of the helper runs on the host.
The value of the mark of your own task reaches you only with a `LeftBehind`.
After a cleanup that gave no error you do not have it.
So on a host that other people use, read `created_at` and `sandbox_id` of each snapshot before you delete it.

## Environments for reinforcement learning and evaluation

`Env` gives one sandbox the interface that trainers and evaluations expect: `reset()` and `step(action)`.
`VecEnv` runs N of them at the same time. `AsyncEnv` and `AsyncVecEnv` are the same for `asyncio`.
Source: [sdk/python/src/boxfork/env.py](../../sdk/python/src/boxfork/env.py).

The classes use only the SDK and the standard library. An adapter for Gymnasium is an example in [sdk/python/examples/gymnasium_env.py](../../sdk/python/examples/gymnasium_env.py).

You give two functions:

- `start(sandbox)` brings a fresh sandbox to the start state and returns the first observation.
- `act(sandbox, action)` runs one action in the sandbox and returns a `Step`.

<!-- example: python; prints: 5 right 1.0 -->
```python
from boxfork import Env, Step

def start(sbx):
    sbx.files.write("/work/answer.txt", "")
    return "Write the result of 2 + 3 to /work/answer.txt."

def act(sbx, action):
    sbx.files.write("/work/answer.txt", action)
    right = sbx.run('test "$(cat /work/answer.txt)" = 5').exit_code == 0
    return Step("right" if right else "wrong", 1.0 if right else 0.0, terminated=right)

with Env(start, act, image="python:3.12-slim", timeout=600) as env:
    print(env.reset())
    for guess in ["6", "5"]:
        observation, reward, terminated, truncated, info = env.step(guess)
        print(guess, observation, reward)
        if terminated or truncated:
            break
```

### Which tool to use

| Your work | Use |
|---|---|
| Episodes of steps that your trainer or your evaluation drives, with your own Python code for the start and for each step | `Env`, `VecEnv`, `AsyncEnv` or `AsyncVecEnv` |
| An environment of OpenEnv: an image whose server answers on port 8000, for TRL, SkyRL or another client of OpenEnv | The provider `boxfork-openenv`. See [Train with OpenEnv](../guide.md#train-with-openenv). |
| One long task in steps that must continue in a new sandbox when its sandbox ends | [`run_steps`](#the-helper-for-a-long-task) |

The difference to `run_steps`: `run_steps` saves the files after each step, and it continues the task from them after an end of the sandbox.
An environment does not continue an episode after an end. It ends the episode, and a reset starts a new one.
An episode of reinforcement learning is short, and a new start costs less than a snapshot after each step.

### `Env`

```python
boxfork.Env(start, act, *, reuse=False, **options)
```

| Argument | Type | Default | Meaning |
|---|---|---|---|
| `start` | `Callable[[Sandbox], Any]` | necessary | Brings a fresh sandbox to the start state and returns the first observation. |
| `act` | `Callable[[Sandbox, Any], Step]` | necessary | Runs one action and returns a `Step`, or a tuple of 3 to 5 items in the order of `Step`. |
| `reuse` | `bool` | `False` | How a reset gets a fresh sandbox. See [How a reset gets a fresh sandbox](#how-a-reset-gets-a-fresh-sandbox). |
| `**options` | | | The keyword arguments of `Sandbox.create`, for each sandbox of the environment. |

| Name | What it does |
|---|---|
| `reset()` | Starts an episode in a fresh sandbox, calls `start`, and returns the first observation. A reset in the middle of an episode ends that episode. |
| `step(action)` | Calls `act` and returns its `Step`. A `Step` with `terminated` or `truncated` ends the episode. A step without an episode raises `RuntimeError`. |
| `close()` | Kills the sandbox. The end of a `with` block calls it, also after an exception. See [What `close()` does](#what-close-does). |
| `running` | `True` while an episode runs: a reset started it, and no step ended it. |
| `sandbox` | The `Sandbox` of the episode now. It is `None` before the first reset and after `close()`. |

Each sandbox gets the options, and the metadata `boxfork.env` with the identifier of the environment.
`close()` uses that mark to find each sandbox of the environment.

### `Step`

`Step` is a named tuple in the order of the `step` function of Gymnasium. Thus `observation, reward, terminated, truncated, info = env.step(action)` works.

| Field | Type | Default | Meaning |
|---|---|---|---|
| `observation` | any | necessary | What the agent sees after the action. |
| `reward` | `float` | necessary | The reward of the action. |
| `terminated` | `bool` | necessary | The episode reached an end of the task, for example a test that passed. |
| `truncated` | `bool` | `False` | Something outside the task cut the episode short, for example a limit of steps or a failure. |
| `info` | `dict` | `None` | Other data. `step` always gives a `dict`. |

`step` changes `reward` to a `float`, `terminated` and `truncated` to a `bool`, and `info` to a `dict`.
A result of `act` that is not a tuple of 3 to 5 items raises `TypeError`.

We chose the order of Gymnasium because most trainers of today read that order. An adapter for Gymnasium thus returns the `Step` as it is, and needs no package of Gymnasium in the SDK.
A trainer with the older order of four items (observation, reward, done, info) uses `terminated or truncated` as `done`.

### How a reset gets a fresh sandbox

| `reuse` | What a reset does | Needs |
|---|---|---|
| `False`, the default | It kills the sandbox and creates a new one with the options. | An image or a snapshot in the options. A [pool](#pool) of the same kind makes each create take a waiting sandbox. |
| `True` | It keeps the sandbox and resets it to the snapshot with the daemon. The sandbox keeps its identifier and its GPUs. See [`reset`](#methods). | A `snapshot` in the options. Without one, `Env` raises `ValueError`. |

In both modes, a sandbox that is gone gets a new sandbox from the options, for example after a kill or after its timeout.
The first reset always creates a sandbox.

The two modes took the same time on the test machine, with gVisor. One environment did 20 resets in sequence:

| Mode | No pool, median | With a pool, median |
|---|---|---|
| A new sandbox (`reuse=False`) | 222.5 ms | 125.6 ms |
| The reset of the daemon (`reuse=True`) | 225.3 ms | 123.9 ms |

With a pool, most of a reset is the kill of the old container. Its median was 82.6 ms, and the reset took 125.6 ms. [performance.md](../performance.md#environments-of-the-python-sdk) gives the method.

A new sandbox is the default for these reasons:

- It needs no snapshot. An image is sufficient.
- Each episode gets the full timeout of a new sandbox. A reset of the daemon keeps the timeout of the sandbox, so a long run reaches it.
- The API service of a Kubernetes cluster refuses the reset of the daemon. A new sandbox works on a daemon and on a cluster.

Use `reuse=True` for a sandbox with a GPU. A pool does not serve a sandbox with a GPU, and the reset keeps the GPU. A new sandbox can lose the GPU to another client between the kill and the create.

### `VecEnv`

```python
boxfork.VecEnv(n, start, act, *, max_parallel=None, reuse=False, **options)
```

`VecEnv` holds N `Env` in its list `envs`, and resets and steps them at the same time.
`max_parallel` is the maximum number of calls of `start` and `act` that run at the same time, each in a thread of its own. Left out, it is N.

| Name | What it does |
|---|---|
| `reset(indices=None)` | Resets the environments of `indices`, or all of them, at the same time. It returns a list of N: the first observation of each environment that reset, and `None` for each other one. |
| `step(actions)` | Takes a list of N actions. It steps each environment whose episode runs, at the same time. It returns a list of N: the `Step` of each environment that stepped, and `None` for each other one. It does not use the action of an environment that did not step. |
| `close()` | Kills all sandboxes and stops the threads. See [What `close()` does](#what-close-does). |
| `envs` | The `Env` objects. Read their `running` and `sandbox`. Do not call their methods while a call of the vector runs. |

<!-- example: python; prints: [1.0, 1.0, 0.0, 1.0] | [False, True, False, False] | [None, 'start\n', None, None] -->
```python
from boxfork import Step, VecEnv

def start(sbx):
    return sbx.run("echo start").stdout

def act(sbx, action):
    r = sbx.run(action)
    return Step(r.stdout, float(r.exit_code == 0), terminated="done" in r.stdout)

with VecEnv(4, start, act, image="python:3.12-slim", timeout=600) as vec:
    observations = vec.reset()
    steps = vec.step(["echo a", "echo done", "exit 3", "echo b"])
    print([s.reward for s in steps])        # [1.0, 1.0, 0.0, 1.0]
    steps = vec.step(["echo c"] * 4)
    print([s is None for s in steps])        # [False, True, False, False]: episode 1 ended
    print(vec.reset([1]))                    # [None, 'start\n', None, None]
```

Call one method of a vector at a time. The calls of one `reset` or `step` overlap, and a call waits until all of them end.
Thus the slowest environment sets the time of each `step`.

### What happens when an environment fails

| Cause | `Env` | `VecEnv` and `AsyncVecEnv` |
|---|---|---|
| The sandbox was killed, or it reached its timeout | `step` raises `NotFound`. | The `Step` of that environment truncates its episode. The other environments go on. |
| The daemon restarted, or the connection broke | `step` raises `DaemonUnreachable` or `BoxforkError`. | The same as above, for each environment that had a call in progress. |
| `act` raised | `step` raises its error. | The same as above. |
| `start` raised, or the create failed | `reset` raises its error. | `reset` raises `ResetFailed` after all other environments reset. |

The `Step` that truncates an episode has these fields:

- `observation` is the last observation of the environment.
- `reward` is `0.0`, `terminated` is `False` and `truncated` is `True`.
- `info["error"]` is the exception.

A trainer that resets each environment whose episode ended thus brings a failed environment back too.
The episode ends at each of these failures. `step` without a reset raises `RuntimeError`, and the vector does not step that environment.
In the default mode, the reset kills the old sandbox and creates a new one. After a restart of the daemon, the old sandbox still exists, and the reset kills it.

`ResetFailed` has two attributes:

- `errors` is a `dict` from the index of each environment that did not reset to its exception.
- `observations` is the list of N: the first observation of each environment that reset, and `None` for each other one.

The environments that reset run their episodes. Reset the others again with `vec.reset(list(error.errors))`.

The vector does not raise for one environment because a trainer cannot use a list of results that an exception replaced.
A truncated episode is what a trainer already handles: it is the same as a limit of steps.

### What `close()` does

`close()` and the end of a `with` block kill the sandbox of each environment.
Then they list the sandboxes of the daemon, and kill each sandbox with the mark of the environments. That finds a sandbox whose create answer never arrived, for example after Ctrl-C during a reset.
A second `close()` tries again. `reset` and `step` after `close()` raise `RuntimeError`.

If the daemon refuses a kill or does not answer, `close()` raises `LeftBehind` with the identifiers. `mark` holds the metadata of the environments.
At the end of a `with` block that failed, the error of the block reaches the caller, and `LeftBehind` is its context.

`VecEnv.close()` does three things in this order:

1. It kills the sandboxes. Thus each call of `start` or `act` in progress gets an error from the daemon and ends.
2. It waits for the threads of the calls. A sandbox that a call created in that time stays in its environment.
3. It kills the sandboxes again, and each sandbox with the mark.

On the test machine, Ctrl-C during a `step` of 8 environments, each with `sleep 120`, ended the program in 0.3 s. No sandbox stayed.
`AsyncVecEnv` starts no task of its own. A cancel of a call cancels the work of that call, and `close()` kills the sandboxes.

Python runs no `finally` and no end of a `with` block when the program gets SIGTERM or SIGKILL. Then the sandboxes stay until their timeout.
To get the same cleanup for SIGTERM as for Ctrl-C, put this line at the start of the program:

```python
import signal

signal.signal(signal.SIGTERM, signal.default_int_handler)
```

### The async forms

`AsyncEnv` and `AsyncVecEnv` have the arguments, the methods and the rules of `Env` and `VecEnv`, with these differences:

- `start` and `act` are async functions. They get an `AsyncSandbox`.
- Each method is a coroutine. Use `await`, and `async with` in place of `with`.
- `max_parallel` limits the calls with a semaphore. All calls run on one event loop and one thread.

<!-- example: none; why: it starts 32 sandboxes at the same time -->
```python
import asyncio
from boxfork import AsyncVecEnv, Step

async def start(sbx):
    return (await sbx.run("echo start")).stdout

async def act(sbx, action):
    r = await sbx.run(action)
    return Step(r.stdout, float(r.exit_code == 0), terminated="done" in r.stdout)

async def main():
    async with AsyncVecEnv(32, start, act, image="python:3.12-slim", timeout=600) as vec:
        await vec.reset()
        steps = await vec.step(["echo done"] * 32)
        print(sum(s.terminated for s in steps))   # 32

asyncio.run(main())
```

With 32 environments, the async form and the sync form did the same steps a second. The async client used 0.15 s of CPU, and the 32 threads of the sync form used about 8 s.
[performance.md](../performance.md#environments-of-the-python-sdk) gives the numbers.

### Limits of the environments

- A vector has no automatic reset. An environment whose episode ended stays idle until a reset.
- `close()` waits for each call of `start` and `act` in progress. A call that waits for something other than its sandbox delays `close()` until that call ends.
- A create whose answer never arrived can make its sandbox after `close()` read the list. That sandbox stays until its timeout.
- The vector has one `start` function for all environments. To give each environment a different task, take the tasks from a shared queue in `start`, as [sdk/python/examples/env_eval.py](../../sdk/python/examples/env_eval.py) does.
- A reset of the daemon (`reuse=True`) is not available on Kubernetes. The API service refuses it.
- The TypeScript SDK does not have the environments.

## Exceptions

```
BoxforkError
├── DaemonUnreachable
├── APIError
│   ├── NotFound
│   ├── Unauthorized
│   ├── GPUUnavailable
│   └── SandboxReset
├── BridgeCut
├── CloseNotConfirmed
├── CommandError
│   └── StepFailed
├── TooManyRestarts
├── LeftBehind
└── ResetFailed
```

| Exception | Cause | Attributes |
|---|---|---|
| `BoxforkError` | The base class of all errors of the SDK. The SDK also raises it directly, for example for a missing API key. | none |
| `DaemonUnreachable` | The daemon gave no answer. The daemon does not run, or the address is wrong. | none |
| `APIError` | The daemon answered with an error. | `status` (`int`), `code` (`str`), `message` (`str`) |
| `NotFound` | The status is 404. A sandbox, a snapshot, a volume, a pool or a file does not exist. | The same as `APIError`. |
| `Unauthorized` | The status is 401. The API key is missing or wrong. | The same as `APIError`. |
| `GPUUnavailable` | The code is `gpu_unavailable`. | The same as `APIError`. |
| `SandboxReset` | The code is `sandbox_reset`. A reset of the sandbox stopped the command or the file operation. Run it again if necessary. | The same as `APIError`. |
| `BridgeCut` | A connection to a port of a sandbox ended before the program in the sandbox closed its side. What was read is not a whole answer. | none |
| `CloseNotConfirmed` | `close()` of a bridge could not confirm that the program in the sandbox has every byte that `sendall` took, so bytes can be lost. The connection is closed. See [What `close()` of a bridge does](#what-close-of-a-bridge-does). | none |
| `CommandError` | A command with `check=True` failed. | `result` (`CommandResult`) |
| `StepFailed` | A step of [`run_steps`](#the-helper-for-a-long-task) failed for a reason of its own. | `step` (`int`), `command`, `completed`, and the fields of `CommandError` |
| `TooManyRestarts` | The sandbox of a [`run_steps`](#the-helper-for-a-long-task) task ended again after `max_restarts` new sandboxes. | `step` (`int`), `command`, `restarts` (`int`), `reason` (`BoxforkError`), `completed` |
| `LeftBehind` | A [`run_steps`](#the-helper-for-a-long-task) task, or `close()` of an [environment](#what-close-does), could not remove everything that it made. | `sandboxes`, `snapshots`, `reason` (`BoxforkError`), `mark`, `result` |
| `ResetFailed` | A reset of one or more environments of a [vector](#what-happens-when-an-environment-fails) failed. | `errors` (`dict`), `observations` (`list`) |

`code` is the error code of the HTTP API. [http-api.md](http-api.md) lists the codes.
If an error answer does not have the error format of the API, `code` is `http_error`.

The SDK also raises these built-in exceptions:

| Exception | Raised by |
|---|---|
| `ValueError` | `Mount.parse`, `Sandbox.create` for a wrong string in `volumes`, `run_steps` for wrong steps, `Env` for `reuse=True` without a snapshot, and a vector for a wrong count of actions or a wrong index. |
| `TypeError` | `Sandbox.create` for an item of `volumes` that is not a `Mount` or a string, and `Env.step` for a result of `act` that is not a tuple of 3 to 5 items. |
| `RuntimeError` | `step` of an environment without an episode, and each method of an environment after `close()`. |
| `TimeoutError` | `Pool.wait`. |
| `UnicodeDecodeError` | `files.read` for a file that is not valid UTF-8. |
| `OSError` | `files.upload` and `files.download` for an error with the local file. |

<!-- example: python; prints: no GPU: -->
```python
from boxfork import APIError, CommandError, GPUUnavailable, NotFound, Sandbox

try:
    sbx = Sandbox.create("python:3.12", gpu=1)
except GPUUnavailable as e:
    print("no GPU:", e.message)
except APIError as e:
    print(e.status, e.code, e.message)
else:
    try:
        sbx.run("python3 -c 'raise SystemExit(3)'", check=True)
    except CommandError as e:
        print(e.result.exit_code)
    finally:
        sbx.kill()
```

## The async client

The async client has the calls of the sync client for `asyncio`. Use it to control many sandboxes from one thread.
`boxfork.aio` has the async client. `from boxfork import AsyncSandbox` also works.

| Sync client | Async client |
|---|---|
| `Sandbox` | `AsyncSandbox` |
| `Snapshot` | `AsyncSnapshot` |
| `Volume` | `AsyncVolume` |
| `Pool` | `AsyncPool` |
| `PortForward`, `PortStream` | `AsyncPortForward`, `AsyncPortStream` |
| `boxfork.gpus`, `boxfork.host_info` | `boxfork.aio.gpus`, `boxfork.aio.host_info` |
| `boxfork.run_steps` | `boxfork.aio.run_steps` |
| `Env`, `VecEnv` | `AsyncEnv`, `AsyncVecEnv`. See [The async forms](#the-async-forms). |
| `sbx.commands`, `sbx.files` | `sbx.commands`, `sbx.files`, with the same methods |

<!-- example: none; why: it starts 100 sandboxes at the same time -->
```python
import asyncio
from boxfork import AsyncSandbox

async def one(i):
    async with AsyncSandbox.create("python:3.12-slim") as sbx:
        await sbx.files.write("/work/n.txt", str(i))
        return (await sbx.run("cat /work/n.txt")).stdout

async def main():
    print(await asyncio.gather(*(one(i) for i in range(100))))

asyncio.run(main())
```

Each async class has the methods of its sync twin, with the same names, the same arguments and the same results. A test in [sdk/python/tests/test_async.py](../../sdk/python/tests/test_async.py) makes sure of this.
The differences:

- Each method that calls the daemon is a coroutine. Use `await`.
- `AsyncSandbox.create(...)` gives an object that you can use with `await` or with `async with`. The end of an `async with` block kills the sandbox, also after an exception.
- `info` is a property that gives a coroutine. Write `(await sbx.info).state`.
- `AsyncVolume.at(path)` does not call the daemon. Do not use `await` with it.
- `on_stdout` and `on_stderr` can be functions or coroutine functions. The client waits for a coroutine function before it reads more output.
- The results are the same classes: `SandboxInfo`, `CommandResult`, `Entry`, `Mount` and `GPU`. The exceptions are the same.

Connections:

- The calls of one event loop to one address share connections.
- At most `BOXFORK_MAX_CONNECTIONS` connections are open at one time. The default is 100. A call above the limit waits until a connection is free.
- The value must be a whole number of 1 or more. A different value makes each call raise `BoxforkError`.
- A callback of a streamed `run` can call the daemon. A streamed `run` keeps its connection until its callback returns. Thus the calls of a callback do not wait for the connections of the streamed runs.
- The calls of callbacks have a limit of their own: `BOXFORK_MAX_CONNECTIONS` more connections. Thus a program whose callbacks call the daemon opens a maximum of two times `BOXFORK_MAX_CONNECTIONS` connections.
- A streamed `run` in a callback adds one more limit for the calls of its own callback, and so on for each level.
- A connection goes back to the shared set after the client reads its answer to the end. The next call uses it again.
- When no call is in progress, the client closes all connections. You do not close anything.
- The rules of [Connection to the daemon](#connection-to-the-daemon) apply: the same `url` and `api_key`, no redirect, and no proxy for a local daemon.

Time limits and cancellation:

- The client does not set a time limit on a request. Use `asyncio.wait_for`, or `asyncio.timeout` on Python 3.11 and later.
- A cancelled call closes its connection. Thus the daemon stops the command of a cancelled `run`.
- A call that waits for a free connection and is cancelled sends nothing.
- A cancelled `download` removes its temporary file. The file at `local_path` does not change.
- A cancelled `write` or `upload` can leave a part of the file in the sandbox.

```python
try:
    await asyncio.wait_for(sbx.run("python3 train.py"), 60)
except asyncio.TimeoutError:
    pass   # the daemon stopped train.py
```

The tool kit has no async form. In an async program, call it in a thread:

```python
result = await asyncio.to_thread(kit.run_tool_call, call)
```

[sdk/python/examples/async_many.py](../../sdk/python/examples/async_many.py) runs 100 sandboxes at the same time from one thread. [performance.md](../performance.md#many-sandboxes-from-one-python-program) gives its times.

## Tool kit

A `Toolkit` gives a model the sandbox tools and does the tool calls of the model.
The tool kit does not call a model. It works with each model API that accepts tools as JSON Schema.

The daemon has the tool definitions. The tool kit gets them from `GET /v1/tools` and does each call through `POST /v1/tools/{name}`.
[mcp-and-tools.md](mcp-and-tools.md) describes the ten tools, their arguments and their answers.

### `Toolkit`

```python
Toolkit(*, url=None, api_key=None, image=None, gpu=0, idle_timeout=1800,
        max_sandboxes=16, max_gpus=0, keep=None, session=None, all_sandboxes=False)
```

| Parameter | Type | Default | Meaning |
|---|---|---|---|
| `url`, `api_key` | `Optional[str]` | See [Connection to the daemon](#connection-to-the-daemon) | The daemon to use. |
| `image` | `Optional[str]` | The default image of the daemon | The image of the sandbox that the tool kit creates for itself. |
| `gpu` | `int` | `0` | The number of GPUs of that sandbox. A negative number is an error. |
| `idle_timeout` | `float` | `1800` | The time in seconds that a sandbox of the tool kit lives without use. The value must be more than zero. |
| `max_sandboxes` | `int` | `16` | The maximum number of sandboxes of the tool kit at one time. `0` means no limit. |
| `max_gpus` | `int` | `0` | The maximum number of GPUs that the sandboxes of the tool kit hold at one time. `0` means no limit. A negative number, or a `gpu` above a `max_gpus` that is not 0, is an error. |
| `keep` | `Optional[bool]` | `None` | `True` does not kill the sandboxes at `close()`. With `None`, a tool kit with a `session` name on a daemon of 0.5.0 or later keeps them, and each other tool kit kills them. |
| `session` | `Optional[str]` | `None` | The session name: 1 to 64 letters, digits, `.`, `_` and `-`. A later tool kit with the same name takes back the sandboxes and snapshots of this one. `None` gives a new name. |
| `all_sandboxes` | `bool` | `False` | `True` lets the model see and use all sandboxes and snapshots of the daemon. |

The parameters `image`, `gpu`, `idle_timeout`, `max_sandboxes`, `max_gpus`, `keep`, `session` and `all_sandboxes` are also attributes of the object.
The attribute `name` is the session name that the tool kit puts on what it makes: `session`, or the name that it made.

A `Toolkit` is one session. It applies these rules:

- The first tool call that needs a sandbox and gives no `sandbox_id` makes the tool kit create a sandbox. The tool kit uses this sandbox for each subsequent call without `sandbox_id`.
- This applies to `sandbox_exec`, `sandbox_read_file`, `sandbox_write_file`, `sandbox_snapshot`, `sandbox_fork` and `sandbox_reset`.
- If that sandbox is gone, the tool kit creates a new one and does the call again. The text of the result tells the model.
- When the model creates a sandbox or a fork without `timeout_seconds`, the tool kit sets the timeout to `idle_timeout`.
- After each call in such a sandbox, the tool kit sets its timeout to `idle_timeout` again.
- While a `sandbox_exec` call runs, the tool kit adds the longest time of a call, 1800 seconds, to that timeout.
- The tool kit shows and accepts only its own sandboxes and snapshots, unless `all_sandboxes` is `True`. A call that names a different one gets the result for one that does not exist.
- A tool kit with a `session` name takes back the sandboxes and snapshots of an earlier tool kit or `boxfork mcp` with that name.
- On a daemon of 0.4.1 or earlier, the tool kit puts no name on what it makes and writes one warning to the logger `boxfork.toolkit`. The other rules still apply.
- A call that goes above `max_sandboxes` or `max_gpus` gets an error result with the code `limit_reached`.
- `close()` kills all sandboxes of the tool kit, unless `keep` is `True`.

[mcp-and-tools.md](mcp-and-tools.md#session-rules) gives each rule of a session in full: the metadata, the texts and the count of GPUs.

You can use one `Toolkit` from more than one thread. A `Toolkit` is a context manager: the end of a `with` block calls `close()`.

### `tools`

```python
kit.tools(format="openai") -> List[Dict[str, Any]]
```

This method returns the tool definitions in the form that a model API accepts.
The first call gets the definitions from the daemon. The tool kit keeps them for the subsequent calls.

| `format` | Form of each item |
|---|---|
| `"openai"` | `{"type": "function", "function": {"name", "description", "parameters"}}`, for the Chat Completions API and compatible servers. |
| `"openai-responses"` | `{"type": "function", "name", "description", "parameters"}`, for the Responses API. |
| `"anthropic"` | `{"name", "description", "input_schema"}`, for the Messages API. |
| `"gemini"` | `{"name", "description", "parameters"}`, for a `function_declarations` list. The schema has no `additionalProperties` key. |
| `"raw"` | The definition from the daemon: `name`, `title`, `description`, `input_schema` and the flags. |

A different value raises `BoxforkError`. `boxfork.toolkit.FORMATS` is the tuple of the five names.

### `run_tool`

```python
kit.run_tool(name, arguments=None, *, call_id="") -> ToolResult
```

This method does one tool call.

| Parameter | Type | Default | Meaning |
|---|---|---|---|
| `name` | `str` | necessary | The name of the tool. |
| `arguments` | `dict`, `str`, `bytes` or `None` | `None` | The arguments of the call, as a dictionary or as JSON text. `None` and `""` mean no arguments. |
| `call_id` | `str` | `""` | The identifier that the model gave the call. The result has the same value. |

A call that fails does not raise an exception. The result has `is_error` set, and `text` tells the model the reason.
This is also true when the daemon refuses the call or does not answer.

| `code` of the result | Cause |
|---|---|
| `""` | The call was good. |
| `unknown_tool` | No tool has that name. The tool kit sends nothing to the daemon. |
| `invalid_request` | The arguments are not a JSON object, or the daemon refused an argument. |
| `limit_reached` | The call goes above `max_sandboxes` or `max_gpus`, or above a limit of the host. |
| `closed` | The tool kit is closed. |
| `unreachable` | The daemon does not answer, or the SDK cannot make the request. |
| `timed_out` | The time limit of `sandbox_exec` killed the command. |
| a different code | The error code of the daemon, for example `sandbox_not_found` or `gpu_unavailable`. |

### `run_tool_call`

```python
kit.run_tool_call(call) -> ToolResult
```

This method does a tool call in the form in which a model API returns it. It accepts an object or a dictionary.

| API | Where the method reads the name | Arguments | Identifier |
|---|---|---|---|
| Chat Completions | `call.function.name` | `call.function.arguments` | `call.id` |
| Responses | `call.name` | `call.arguments` | `call.call_id` |
| Messages | `call.name` | `call.input` | `call.id` |
| Gemini | `call.name` | `call.args` | none |

If the call names no tool, the result has the code `invalid_request`.

### `ToolResult`

| Field | Type | Meaning |
|---|---|---|
| `text` | `str` | The result as text for the model. Give this text to the model. |
| `data` | `Any` | The same result as values for a program. `None` if the call has none. |
| `is_error` | `bool` | `True` if the call did not do the work. |
| `code` | `str` | The type of the failure. `""` if the call was good. |
| `call_id` | `str` | The identifier that the model gave the call. |

| Method | Returns |
|---|---|
| `as_openai_message()` | `{"role": "tool", "tool_call_id": call_id, "content": text}` |
| `as_anthropic_block()` | `{"type": "tool_result", "tool_use_id": call_id, "content": text, "is_error": is_error}` |

### `run_code_blocks`

```python
kit.run_code_blocks(text, *, timeout=120, workdir="/tmp") -> Optional[str]
```

This method is for a model that cannot call tools. It runs the code blocks in a reply of the model.

1. The method finds each fenced code block in `text` that has a known language mark.
2. It writes the block to a file below `workdir` in the sandbox of the tool kit.
3. It runs the file with `sandbox_exec` and the time limit `timeout`, in seconds.
4. It returns the outputs of all blocks as one text. Send this text to the model.

| Language mark | Command |
|---|---|
| `python`, `py`, `python3` | `python3` |
| `bash` | `bash` |
| `sh`, `shell` | `sh` |
| `javascript`, `js` | `node` |

The method ignores a block with a different mark or with no mark. It returns `None` if `text` has no block that it can run.

### `sandboxes` and `close`

`kit.sandboxes` is a property. It is the list of the identifiers of the sandboxes that the tool kit started and did not kill.

`kit.close()` kills these sandboxes, unless `keep` is `True`. After `close()`, each tool call returns an error result with the code `closed`.
If the tool kit cannot kill a sandbox, `close()` raises `BoxforkError` with the identifiers.
Those sandboxes stay in `kit.sandboxes`, thus you can call `close()` again. Their timeout also ends them.

If a call is in progress during `close()`, the tool kit kills the sandboxes of that call when the call returns.

### Example

The loop below uses a client of the Chat Completions API. The names `client`, `model` and `messages` come from your program.

<!-- example: none; why: it needs the client of a model API (client, model and messages) -->
```python
from boxfork import Toolkit

with Toolkit(image="python:3.12") as kit:
    reply = client.chat.completions.create(model=model, messages=messages,
                                           tools=kit.tools("openai"))
    message = reply.choices[0].message
    messages.append(message)
    for call in message.tool_calls or []:
        result = kit.run_tool_call(call)
        messages.append(result.as_openai_message())
```

A direct call, without a model. The image must have the programs that the calls run.
The default image of a daemon with its defaults, `ubuntu:24.04`, has no `python3`, so this example gives the image:

<!-- example: python; prints: Python 3 | 42 -->
```python
from boxfork import Toolkit

with Toolkit(image="python:3.12-slim") as kit:
    result = kit.run_tool("sandbox_exec", {"command": "python3 --version"})
    print(result.text)
    print(result.is_error, result.code, kit.sandboxes)

    reply_text = "Run this:\n```python\nprint(6 * 7)\n```\n"
    print(kit.run_code_blocks(reply_text))
```

## Limits

- The tool kit is sync only. An async program calls it with `asyncio.to_thread`.
- The async client does not send a request again. If the daemon closes a connection at the time that the client sends on it, the call raises `DaemonUnreachable`. The daemon closes a connection after 2 minutes without a request.
- An upload of a large file can raise `DaemonUnreachable` for a sandbox that does not exist or for a wrong API key. In a test on one computer, a file of 1 MiB got this error and a file of 300 KiB did not. The daemon sends its 404 or 401 answer before it reads the file, and then closes the connection. Both clients see the closed connection first, and the answer is lost. A small file gets `NotFound` or `Unauthorized`.
- The SDK does not give the `model` and `min_memory_mb` filters of the `gpu` field of the HTTP API. `gpu` is a number.
- `Snapshot` has no method to get one snapshot by its identifier. Use `Snapshot.list()`.
- `GPU` does not have the `memory_used_mb` and `utilization_pct` fields of the HTTP API.
- A fork and a `SandboxInfo` are separate from the `Sandbox` object: the fields of a `SandboxInfo` do not change after the read.

## Not proven

- Nobody did a test of the tool kit with a live model. The tests use recorded tool calls.
- The GPU parameters ran only against stand-ins, not against a real GPU.
- The async client ran with the event loop of the standard library only, not with `uvloop`.
- No test of `make test-python` kills a daemon or a control service under an open bridge.
  The script [scripts/proof/control-cuts.sh](../../scripts/proof/control-cuts.sh) does it with a bridge of the sync client, through a control service.
  No test crashed the machine of a daemon under a bridge.
- No test cancels a `download` in the middle. A test makes a download fail in the middle, and the client removes its temporary file. A cancel goes through the same code.
- The tests of the async client through a proxy check the `CONNECT` request and that the key does not go to the proxy. No test sends a request through a real proxy to a daemon with TLS.
- The environments ran on one machine with gVisor, with a maximum of 32 environments, and only with the image `python:3.12-slim`. Nobody ran them with a GPU, on Kubernetes, or through a control service.
- The test server runs no sweep, so the timeout of a sandbox under an environment ran only on a real daemon, in [scripts/proof/env_e2e.py](../../scripts/proof/env_e2e.py).
- A restart of the daemon under an environment ran on a real daemon only. The tests cut the connections with a relay in place of a restart.
- A command that printed nothing for 330 seconds ran to its end through both clients. A command of 20 minutes did too.
  Both ran directly and through a control service, against the test server on macOS.
  A proxy that ended a connection after 60 seconds with no traffic ended each command without a stream. It ended no stream of this release. Nobody ran it behind a real nginx or load balancer.
