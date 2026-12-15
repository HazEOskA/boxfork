# CLI reference

Use this page when you need the exact syntax, flags, output or exit status of a `boxfork` command.

It is for a person who controls sandboxes from a terminal or from a script.
One program, `boxfork`, has all the commands: `boxfork serve` starts the daemon and `boxfork mcp` starts the MCP server.
The other commands are clients of the HTTP API of a daemon.

Source:

- [cmd/boxfork/cli.go](../../cmd/boxfork/cli.go) has the client commands and `boxfork mcp`.
- [cmd/boxfork/main.go](../../cmd/boxfork/main.go) has the command selection and `boxfork serve`.
- [cmd/boxfork/run.go](../../cmd/boxfork/run.go) has `boxfork run`.
- [cmd/boxfork/shell.go](../../cmd/boxfork/shell.go) and [cmd/boxfork/term_unix.go](../../cmd/boxfork/term_unix.go) join a session to your terminal and handle its signals.
- [internal/client/client.go](../../internal/client/client.go) has the connection to the daemon.

## Commands

| Command | Function |
|---|---|
| `boxfork serve [flags]` | Start the daemon. See [configuration.md](configuration.md). |
| `boxfork mcp [flags]` | Give the sandbox tools to an agent through MCP. |
| `boxfork version` | Print the version. |
| `boxfork help` | Print the list of commands. |
| `boxfork run [flags] <recipe> [-- arguments...]` | Put a program in a fresh sandbox with a copy of a directory. |
| `boxfork create [flags]` | Create a sandbox and print its identifier. |
| `boxfork ls` | List the sandboxes. |
| `boxfork exec [flags] <sandbox> <command> [args...]` | Run a command in a sandbox. |
| `boxfork shell [flags] <sandbox> [-- command...]` | Open a terminal in a sandbox. |
| `boxfork port-forward <sandbox> <ports>` | Give a local port to a port inside a sandbox. |
| `boxfork cp [flags] <from> <to>` | Copy one file, or one directory, into a sandbox or out of a sandbox. |
| `boxfork kill <sandbox>...` | Kill sandboxes. |
| `boxfork pause <sandbox>` | Pause a sandbox. |
| `boxfork resume <sandbox>` | Resume a paused sandbox. |
| `boxfork timeout <sandbox> <duration>` | Change how long a sandbox lives from now. |
| `boxfork snapshot <sandbox>` | Create a snapshot and print its identifier. |
| `boxfork snapshots` | List the snapshots. |
| `boxfork rmsnapshot <snapshot>...` | Delete snapshots. |
| `boxfork fork [flags] <sandbox>` | Fork a sandbox and print the identifiers of the forks. |
| `boxfork reset [flags] <sandbox> <snapshot>` | Put a sandbox back to the files of a snapshot, under the same identifier. |
| `boxfork mkvolume <name>` | Create a volume. |
| `boxfork volumes` | List the volumes. |
| `boxfork rmvolume <volume>...` | Delete volumes. |
| `boxfork pool [flags]` | Create a pool, or change the size of a pool. |
| `boxfork pools` | List the pools. |
| `boxfork rmpool <pool>...` | Delete pools. |
| `boxfork gpus` | List the GPUs of the host. |
| `boxfork info` | Show the properties of the daemon. |

## General rules

### Flags

- Write a flag with one hyphen or with two hyphens: `-json` and `--json` are the same.
- Write the value of a flag after a space or after `=`: `--image python:3.12` or `--image=python:3.12`.
- A duration has a number and a unit, for example `30s`, `10m` or `1h30m`.
- Each command accepts `-h`. It prints the syntax and the flags of the command.
- For all client commands other than `run`, `exec` and `shell`, you can put the flags before, between or after the arguments.
- For `boxfork run`, put the flags before the recipe. All text after the recipe goes to the program.
  See [`boxfork run`](#boxfork-run).
- For `boxfork exec` and `boxfork shell`, put the flags before the sandbox identifier.
  See [`boxfork exec`](#boxfork-exec) and [`boxfork shell`](#boxfork-shell).
- The argument `--` stops the flags. The program does not read a flag after it.

### Flags of all client commands

Each client command accepts these flags. `boxfork serve`, `boxfork version` and `boxfork help` do not.

| Flag | Default | Meaning |
|---|---|---|
| `--url <address>` | `BOXFORK_URL`, then `http://127.0.0.1:7070` | The address of the daemon. An address without `http://` or `https://` gets `http://`. |
| `--key <key>` | `BOXFORK_API_KEY`, then the key file of a local daemon | The API key. |
| `--json` | off | Print the result as JSON, with an indent of two spaces. |

`--json` prints the objects of the HTTP API. [http-api.md](http-api.md) describes their fields.
A list command prints a JSON array of the objects.
`--json` has no effect on `run`, `exec`, `cp`, `kill`, `rmsnapshot`, `rmvolume` and `rmpool`.

### Environment variables

| Variable | Read by | Meaning |
|---|---|---|
| `BOXFORK_URL` | client commands, `mcp` | The address of the daemon when `--url` is not given. |
| `BOXFORK_API_KEY` | client commands, `mcp` | The API key when `--key` is not given. |
| `BOXFORK_DATA_DIR` | client commands, `mcp`, `serve` | The data directory. The client reads the key file from it. For `serve`, it is the default of `--data-dir`. |
| `BOXFORK_PIN_CERT` | client commands, `mcp` | A certificate file in PEM format. With it, the client trusts an HTTPS daemon only if the daemon gives exactly this certificate. The client does not examine the name in the certificate. |
| `DOCKER_HOST` | `serve` | The address of the engine when `--docker-host` is not given. |

### How the client finds the API key

The client uses the first of these that has a value:

1. The `--key` flag.
2. The `BOXFORK_API_KEY` variable.
3. The file `api-key` in the data directory. The client reads this file only when the host in the address is `localhost`, `127.0.0.1` or `::1`.

The data directory is `BOXFORK_DATA_DIR`. Without that variable, it is `/var/lib/boxfork` for the root user and `~/.boxfork` for other users.
If the client finds no key, the command stops with an error.

The client sends the key in the `Authorization` header. The client does not follow a redirect, thus the key goes only to the address that you gave.

### Exit status

| Status | Meaning |
|---|---|
| 0 | The command was successful. `-h` also gives 0. |
| 1 | The command failed. The program prints `boxfork:` and the error on the standard error output. |
| 2 | The command line is wrong: no command, an unknown command, or a flag error in a client command or in `mcp`. |
| other | `boxfork exec` returns the exit status of the command in the sandbox. See [`boxfork exec`](#boxfork-exec). |

A flag error in `boxfork serve` gives status 1, not 2.
An argument that a command does not accept gives status 1 and the syntax of the command.

A client command stops when it gets the `SIGINT` signal or the `SIGTERM` signal.
It then prints `boxfork: boxfork <command> was asked to stop` and gives status 1. Where the command knows what happens to its work, the message says it.
The message is the same whether the signal comes before or after the answer of the daemon.
Two commands are different: `boxfork port-forward` stops with status 0, and a program in the sandbox that ended by itself gives its own status.

## `boxfork version` and `boxfork help`

`boxfork version` prints the version of the program. `boxfork -v` and `boxfork --version` do the same.
A build without a version prints `dev`.

`boxfork help` prints the list of commands on the standard output. `boxfork -h` and `boxfork --help` do the same.
`boxfork` without a command prints the same list on the standard error output and gives status 2.

## Sandboxes

### `boxfork create`

```
boxfork create [flags]
```

This command creates a sandbox and prints its identifier. It accepts no arguments.

| Flag | Default | Meaning |
|---|---|---|
| `--image <image>` | The default image of the daemon | The image to start from. |
| `--snapshot <id>` | none | A snapshot to start from. Do not give `--image` with it. |
| `--isolation <level>` | The isolation of the daemon | `trusted` for a trusted sandbox: a plain container without gVisor, for your own code only. The daemon refuses it unless it runs with `--allow-trusted`. `gvisor` gives the default on a daemon with gVisor. See [Trusted sandboxes](#trusted-sandboxes). |
| `--gpu <n>` | 0 | The number of full GPUs to attach. |
| `--cpus <n>` | The default of the daemon | CPU cores. A fraction is permitted. |
| `--memory-mb <n>` | The default of the daemon | Memory in MiB. |
| `--timeout <duration>` | The default timeout of the daemon | The life of the sandbox, for example `30m`. `0` means that the sandbox never ends. |
| `--no-network` | off | Create the sandbox without networking. |
| `--suspend-after <duration>` | The default of the daemon | Suspend the sandbox after this idle time, for example `10m`. `0` means never. |
| `--env NAME=value` | none | An environment variable. You can give this flag more than one time. |
| `--volume name:/path[:ro]` | none | A volume to mount. `:ro` mounts it read-only. `:rw` is the default. You can give this flag more than one time. |
| `--placement key=value` | none | For a control service: a label that the cluster of the sandbox must have, for example `region=eu-west-1`. A daemon ignores it. You can give this flag more than one time. See [../clusters.md](../clusters.md). |

On a daemon with `--isolation process`, leave `--image` out or give the default image of that daemon, `process:local`.
A sandbox of that mode runs the programs of the container that the daemon runs in, so another image gets the code `unsupported`.
Leave `--cpus` and `--memory-mb` out as well. That daemon holds a sandbox to no limit of either, so it refuses them with the code `invalid_request`.

The program sends `--timeout` and `--suspend-after` only if you give them.
The program examines `--env` and `--volume` before it calls the daemon. A wrong value gives status 2.
A message about `--env` names the flag by its position and prints no part of the argument.
The argument can hold a secret where the name belongs, which is what `--env $TOKEN` gives.
The message gives that reason, so you know why it names a position and not the variable.

```sh
$ boxfork create --image python:3.12 --timeout 30m --env STAGE=test
sbx_k3v7q2mzj5xw4n6a

$ boxfork create --gpu 1 --memory-mb 16384 --suspend-after 10m --volume models:/models:ro
sbx_t2x7c4mq6va5k3zn
```

With `--json`, the command prints the sandbox object.

#### Trusted sandboxes

**Caution:** A trusted sandbox has no gVisor, and the kernel of the machine is open to the code in it. Run only your own code in it.
The page [../security.md](../security.md#the-trusted-level-of-one-sandbox) gives what the level protects and what it does not protect.

```sh
$ boxfork create --isolation trusted
sbx_t2x7c4mq6va5k3zn
```

The daemon refuses the level unless its administrator started it with `--allow-trusted`.
The command then exits with status 1, and the error output has the message of the daemon, which names the flag:

```
boxfork: this daemon does not permit trusted sandboxes. A trusted sandbox runs without gVisor, and the kernel of the host is open to the code in it. The administrator of the daemon permits them by starting it with --allow-trusted
```

A trusted sandbox starts from an image, or from a snapshot of a trusted sandbox. `boxfork info` shows if the daemon permits the level.

### `boxfork ls`

```
boxfork ls
```

This command lists the sandboxes, the oldest first.

| Column | Meaning |
|---|---|
| `ID` | The identifier of the sandbox. |
| `IMAGE` | The image. |
| `STATE` | `running`, `paused` or `suspended`. |
| `ISOLATION` | `gvisor`, `container` or `process`, as the daemon gives it. `trusted` for a trusted sandbox, which runs without gVisor. `-` from a daemon of an earlier build. |
| `GPUS` | The number of GPUs and the name of the first one, for example `1 x NVIDIA A100-SXM4-40GB`. `-` for none. |
| `EXPIRES` | The time that is left, for example `in 4m12s`. `never` for a sandbox without a timeout. `paused` for a paused sandbox. `now` when the time is at its end. |
| `WORKDIR` | The directory where a command starts when it names none: the working directory of the image. `-` from a daemon of an earlier build. |

```sh
$ boxfork ls
ID                    IMAGE         STATE    ISOLATION  GPUS  EXPIRES    WORKDIR
sbx_k3v7q2mzj5xw4n6a  python:3.12   running  gvisor     -     in 28m41s  /
sbx_a6r3n5wq2zk7m4xc  ubuntu:24.04  paused   gvisor     -     paused     /
sbx_t2x7c4mq6va5k3zn  ubuntu:24.04  running  trusted    -     in 4m10s   /
```

On a daemon with `--isolation process`, `WORKDIR` is the folder of the sandbox.
That folder and the writable volumes are the only places where a sandbox writes a file.
The folder changes at a reset and at a wake from a suspension.

The list does not show the waiting sandboxes of a pool.

If the daemon cannot bring a sandbox back, a line follows the table on the error output: the ID, a colon and the reason.
The table on the standard output stays the same, for a program that reads it.
An example is a trusted sandbox after the daemon starts without `--allow-trusted`:

```sh
$ boxfork ls
ID                    IMAGE         STATE      ISOLATION  GPUS  EXPIRES    WORKDIR
sbx_t2x7c4mq6va5k3zn  ubuntu:24.04  suspended  trusted    -     in 4m10s   /
sbx_t2x7c4mq6va5k3zn: sandbox sbx_t2x7c4mq6va5k3zn is a trusted sandbox, and no new container is made for it: this daemon does not permit trusted sandboxes. ...
```

`boxfork ls --json` gives the reason in the field `stuck`.

### `boxfork kill`

```
boxfork kill <sandbox>...
```

This command kills one or more sandboxes. The daemon removes each container and all files in it.
The command prints the identifier of each sandbox that it killed.

If one sandbox fails, the command continues with the others. Then it prints the errors and gives status 1.

```sh
$ boxfork kill sbx_k3v7q2mzj5xw4n6a sbx_a6r3n5wq2zk7m4xc
sbx_k3v7q2mzj5xw4n6a
sbx_a6r3n5wq2zk7m4xc
```

### `boxfork pause` and `boxfork resume`

```
boxfork pause <sandbox>
boxfork resume <sandbox>
```

`pause` stops all processes of a sandbox. The memory stays, and the timeout clock stops.
`resume` continues a paused sandbox. `resume` also wakes a suspended sandbox.

Each command prints the identifier and the new state. With `--json`, it prints the sandbox object.

```sh
$ boxfork pause sbx_k3v7q2mzj5xw4n6a
sbx_k3v7q2mzj5xw4n6a paused

$ boxfork resume sbx_k3v7q2mzj5xw4n6a
sbx_k3v7q2mzj5xw4n6a running
```

### `boxfork timeout`

```
boxfork timeout <sandbox> <duration>
```

`timeout` makes the sandbox expire the duration from now, such as `2h` or `30m`. `0` means the sandbox never expires, where the host allows it. A negative duration is refused.
When the host refuses a duration, for example one that is longer than its `--max-timeout`, the command prints the error of the host.

The command prints the identifier and the new expiry, which is `never` for `0`. With `--json`, it prints the sandbox object.

```sh
$ boxfork timeout sbx_k3v7q2mzj5xw4n6a 2h
sbx_k3v7q2mzj5xw4n6a in 2h0m0s
```

## Commands and files

### `boxfork run`

```
boxfork run [flags] <recipe> [-- arguments...]
boxfork run [flags] --image <image> [--setup <line>] -- <program> [arguments...]
```

This command puts a coding agent, or any other program, in a fresh sandbox with a copy of a directory.
Use it to give an agent your project and not the rest of your machine.

A run adds nothing to the daemon. It is the other commands of this page in one order:

1. Create a sandbox, from the image or from the snapshot of an earlier setup.
2. Run the setup line, one time for each image and setup line, and keep the result as a snapshot.
3. Copy the directory to `/work`.
4. Open a session for the program, in `/work`, with the values of `--env` in its environment.
5. Copy `/work` back with `--out`, then remove the sandbox with `--rm`.

A run opens its session through the same code as [`boxfork shell`](#boxfork-shell), so each rule of a session is a rule of a run.
The page [decisions.md](../decisions.md) gives the reason for each part.

A run also works against a daemon with `--isolation process`.
The agent is then a program of the container of the daemon, and the project goes to `work` in the folder of the sandbox.
[A run in the process isolation mode](#a-run-in-the-process-isolation-mode) gives each difference.

#### The recipes

A recipe is a preset of the flags `--image` and `--setup` and of the program on the line.

| Recipe | Program | Image | Setup line | Variable of the program |
|---|---|---|---|---|
| `claude` | Claude Code | `node:22` | `npm install -g @anthropic-ai/claude-code@latest` | `ANTHROPIC_API_KEY` |
| `codex` | the OpenAI Codex CLI | `node:22` | `npm install -g @openai/codex@latest` | `OPENAI_API_KEY` |

Both images hold `git`, `curl` and the certificates of the authorities already.
For a program that has no recipe, give `--image` and the program after `--`.
Add `--setup` when the image does not hold the program.
If a variable of the recipe is not given, the command writes one line on the standard error output and goes on.
An agent can have a login of its own.

#### Flags of a run

| Flag | Default | Meaning |
|---|---|---|
| `--image <image>` | The image of the recipe | The image to start from, in the place of a recipe. The program then comes after `--`. |
| `--setup <line>` | The setup line of the recipe | One line of shell that installs the program in that image. It needs `--image`. |
| `--fresh` | off | Do the setup again and keep the result as one more snapshot. The snapshot that is there stays, the next run uses the newest, and `boxfork rmsnapshot` removes the others. |
| `--dir <dir>` | This directory | The directory to copy to `/work`. |
| `--no-copy` | off | Copy no directory into the sandbox. |
| `--env NAME`, `--env NAME=value` | none | `NAME` passes that variable of your environment. `NAME=value` passes that value. You can give this flag more than one time. Use `NAME` for a secret: see the rules below. |
| `--out <dir>` | none | Copy `/work` into this directory when the program ends. The directory must be empty or missing. |
| `--with-git` | off | Copy each git repository out of the sandbox as well. git then runs the programs that a config and a hook of the sandbox name. |
| `--rm` | off | Remove the sandbox when the program ends, and only where the whole work came back. |
| `--timeout <duration>` | 4 hours | The life of the sandbox, for example `2h`. `0` means that the sandbox never ends. |
| `--gpu <n>` | 0 | The number of full GPUs to attach. |
| `--cpus <n>` | The default of the daemon | CPU cores. A fraction is permitted. |
| `--memory-mb <n>` | The default of the daemon | Memory in MiB. |
| `--no-network` | off | Start the sandbox without networking. An agent that calls a model then cannot work. |
| `--tty` | A terminal when your own standard input is one | Give the program a terminal. |
| `--no-tty` | | Give the program no terminal. |

The command has these flags, and `--url`, `--key` and `--json` of each client command. It has no others.

Rules:

- Put all flags before the recipe. This includes `--url` and `--key`.
- All text after the recipe goes to the program. The command does not read a flag there.
- If `--` comes immediately after the recipe, the command drops it.
- `--env NAME` needs that variable in your environment.
  Without it the command stops with status 2 and names the flag by its position, for example "the second `--env`".
  The message says that it prints no part of the argument, because such an argument can hold a secret.
- **`--env NAME` is the form for a secret.** `--env NAME=value` puts the value in the arguments of `boxfork`.
  Each user of your machine reads the arguments of a process in `ps`, for as long as the session lasts.
  The value is also in the history of your shell. `--env NAME` passes the variable and keeps the value out of both.
- A name must be a letter or `_`, and then letters, digits or `_`.
  The command refuses each other form with status 2, and it prints no part of the argument.
- **No message holds a part of an `--env` argument.** `--env $TOKEN` with the name forgotten is the reason.
  A shell puts the whole value where the name belongs.
  A token of GitHub, of npm or of Stripe has the form of a name.
  So each message names the flag by its position.
- `--tty` and `--no-tty` are two answers to one question. Give one of them, or neither.
- The command has no `--cols` and no `--rows`. The size of the terminal comes from your own terminal.
- The command refuses a directory for `--out` that holds something, and a `--dir` that is not a directory.
  It does this before a sandbox exists.
- **The timeout is four hours.** The timeout of the sandbox ends the session and the program with it.
  A person who talks to an agent needs hours, and the default of a daemon is 5 minutes.
  So this command asks for four hours of its own.
  `--timeout` asks for another time, and `--timeout 0` asks for a sandbox that never ends.
- **A daemon can permit less.** A daemon with `--max-timeout` refuses a sandbox of four hours.
  The command then asks for the most that daemon permits, and it writes one line about it.
  A `--timeout` that you gave is never made smaller: the daemon refuses it, and the command stops.
- The command writes each line of its own, and the output of the setup, on the standard error output.
  The output of the program is the output of the command.

#### The snapshot of the setup

The setup line runs one time for each image and setup line.
The command keeps the result as a snapshot, and each later run of the same image and setup line starts from it.

- The mark is the metadata of the snapshot.
  `boxfork.run.setup` holds a hash of the image and the setup line, and `boxfork.run.recipe` holds the name of the recipe.
- The command finds the snapshot by that metadata and never by a name.
  Thus it never takes a snapshot of your own for this one.
- The command takes the snapshot before it copies the directory.
  Thus the snapshot holds the program and nothing of your work.
- `boxfork snapshots --json` shows the metadata, and `boxfork rmsnapshot <id>` deletes the snapshot.
  The next run of the recipe does the setup again.
  Each snapshot whose metadata holds `boxfork.run.setup` is a cache of a run, and nothing else uses one.
- `--fresh` ignores the snapshot that is there and keeps a new one. The run after it finds the newest.
  The older ones stay. This command lists the caches of a run, and `boxfork rmsnapshot` takes one away:

  ```sh
  $ boxfork snapshots --json | grep -B 8 boxfork.run.setup
  ```

- A release that changes a setup line changes the mark with it.
  The caches of the old setup line stay, and each one is the size of an install.
- A setup that ends with a status that is not 0 stops the run. The command keeps nothing of it.

#### The copy into the sandbox

The command copies the directory one file at a time, with the file copy of [`boxfork cp`](#boxfork-cp).

- The bounds are 10000 files and 1 GiB.
  The command refuses a directory above a bound before the first file goes, and names `--dir` and `--no-copy`.
- The command does not copy a symlink and does not follow one.
  Thus a link that points outside the directory does not put that file in the sandbox.
  This also holds for a link that arrives after the walk and before the copy.
  The copy opens each file through one handle on the project and refuses a name that is a link then.
  It gives status 1 and says which name changed. A hard link is the file itself, and its bytes go in.
- A socket, a named pipe and a device also go nowhere. The command says how many entries it left.
- Each file in the sandbox gets the permission bits of the file on your machine.
- An empty directory of the project is not in the sandbox, because the helper makes the directories of each file that arrives.
- The command copies `.git` as it copies any other directory. A large history is thus in the count of the files.
- `--dir` names a different directory. `--no-copy` copies nothing, and the program then starts in the default directory of the sandbox.
- A directory that you reach through a symlink is the directory that the link points at.
  `--dir link` and a working directory that is a link are both that case.
  A link inside the project stays a link that the command does not follow.
- The command makes `/work` before the files. A project with no file in it thus gets its `/work`, and the program starts there.
- The line of the copy says how many files went in, how many bytes went in, and how many entries went nowhere.

#### The end of a run

The exit status of `boxfork run` is the exit status of the program.
By default the command keeps the sandbox.
It then writes three lines: the sandbox, the command that gets the work, and the command that removes it.

```
boxfork: the sandbox is kept: sbx_k3v7q2mzj5xw4n6a, with the work in /work, and it goes in 3h59m58s
boxfork:   get the work:  boxfork cp sbx_k3v7q2mzj5xw4n6a:/work work-sbx_k3v7q2mzj5xw4n6a
boxfork:   remove it:     boxfork kill sbx_k3v7q2mzj5xw4n6a
```

- The first line says when the sandbox goes, from its timeout.
  A sandbox without a timeout never ends by itself, and the line says that.
- Each line is a command that runs as it is printed.
  It carries the `--url` of this run, and each identifier and each path in it is quoted for a shell.
  The key is never printed. A run that gave `--key` gets one more line, which says that each command needs that key.
- The command that gets the work is [`boxfork cp`](#boxfork-cp), which needs nothing in the image of the sandbox.
- With `--no-copy` and no `--out` there is no `/work` to take.
  The second line then gives `boxfork shell <id>`, a terminal in the sandbox.
  A run that gave `--out` has a `/work`, because the copy out read it.
- **The command looks at the sandbox before it says that the sandbox is kept.**
  A session that ends without a status of the program most often ends because the timeout of the sandbox passed.
  The daemon removes such a sandbox within a second.
  The end then says that the sandbox is gone, says that the work went with it, and prints no command.
  Where `--out` already brought the work out, it names the directory that holds the work.
- `--out <dir>` copies `/work` to that directory with the copy of [What comes out of a sandbox](#what-comes-out-of-a-sandbox).
  It refuses a directory that holds something at the start of the run, and again before the first file.
- `--rm` removes the sandbox after `--out`, and only where the whole work came back.
  A copy that left something behind keeps the sandbox, whatever `--rm` says.
  A git repository and a symlink are the two things that the copy leaves behind.
  The end then says what stayed, says that the sandbox is kept because of it,
  and prints the command that gets the rest with `--with-git`.
  It prints that command also for a run with `--no-copy`, because the copy out read `/work`.
  The exit status is the status of the program, as it is for a run that removed its sandbox.
- A program that does not end by itself keeps the sandbox, whatever `--rm` says, and `--out` does not run.
  These are such cases: the session ended before the program did, or you stopped `boxfork run`.
  The work is in the sandbox, and you decide what to do with it.
- A copy back that fails keeps the sandbox for the same reason.
- `SIGINT`, `SIGTERM`, `SIGHUP` and `SIGQUIT` during the setup or the copy remove the sandbox.
  They leave no snapshot of a setup that did not finish.
- **An output that nobody reads does not end the run.** The command ignores `SIGPIPE`.
  A write with no reader fails, and the run goes on to its end.
  The clean-up of the command is what removes the sandbox, and a sandbox that is left holds a copy of your project.
  `boxfork run ... | head -1` is that case.
  The run does the setup, copies the project, starts the program, and writes its end to a pipe that nobody reads.
- A signal during the session puts your terminal back and writes the lines of the end.
  A second signal ends the command at once, with a terminal and without one.
  For a session through a pipe, this also holds before the daemon answers the request to open it.
  The clean-up after a signal is the one part that a second signal does not cut.
  It is what removes the sandbox, and it has 30 seconds of its own.
- A run that fails after the setup keeps the snapshot.
  The setup finished, so the next run of the recipe starts from it.
- A session that the daemon refuses is a program that never started, so the sandbox goes.
  A cluster on Kubernetes before 1.30 refuses each session. A control service refuses each session to a cluster of 0.4.1 or earlier.
  The run then removes the sandbox and the snapshot that it made, and writes the refusal of the daemon.

#### What comes out of a sandbox

`--out` and [`boxfork cp`](#boxfork-cp) use the same copy for a directory of a sandbox.
Each name, each type, each size and each mode in that copy comes from the sandbox.
The page [security.md](../security.md#what-comes-back-from-a-sandbox-is-not-trusted) gives the threat model and the guarantees.

- The command makes directories and regular files only.
  A symlink, a device, a named pipe and a socket stay in the sandbox.
  The summary counts them and names the first few.
- **A name with a control character, or a name that is not UTF-8, does not come out.** `ls` and a shell on your machine show a name as it is.
  Such a name can set the title and the colors of your terminal, or write a line of its own.
  So a file or a directory whose name holds a control character stays in the sandbox, a directory with all that it holds.

  The listing carries a byte of a name that is not UTF-8 as U+FFFD, so no read finds that file. Such a name stays as well, and the copy goes on.
  A name that holds U+FFFD itself stays for that reason. A name of each script in UTF-8 comes out.
  The summary counts each one and shows the first few with the control characters escaped.
  `--rm` then keeps the sandbox, because that work is in the sandbox only.
- **The copy follows no link of the sandbox.** Each listing and each read of the copy stays within the directory that the copy started at.
  A file that a program in the sandbox changes to a link after the listing thus brings nothing from outside that directory.
  The copy stops and names the file.
  The helper opens the directory that the copy started at without following a link at its last name, and it follows each link above it.
- **The rule of the links needs a daemon and a helper of the release after 0.4.1, or later.** A daemon of an earlier release does not give `within` to the helper.
  A helper of an earlier release does not know it. Both then follow each link of the sandbox, and the copy says nothing about it.
  A sandbox that an earlier build made keeps its helper, so make the sandbox again to get this rule.
- A file is `0644`, or `0755` where the sandbox says that the file is a program. A directory is `0755`.
  No set-uid bit, no set-gid bit and no sticky bit come out.
- The bounds are bounds of the whole tree: 1 GiB, 10000 entries, and 64 directories of depth.
  At a bound the copy stops. What is on the disk stays, and the message says that the copy is not complete.
- One request of the copy waits a maximum of 2 minutes with nothing arriving.
  A sandbox that answers no listing, or that sends one byte each minute, does not hold the command for its life.
  The message then names the path and the time, and it says that the copy is not complete.
  There is no flag for it, as there is none for the other bounds.
- A file that sends more bytes than the listing of the sandbox said stops the copy.
  A file that grows while the copy runs is that case too.
- No entry whose name is `.git` or `HEAD` comes out, at any depth.
  A repository of a sandbox makes git on your machine run the programs that its config and its hooks name.
  A directory needs one of these two names for git to use it as a repository.
  Therefore git finds no repository in what came out.
  A name that a file system resolves to `.git` or to `HEAD` is such a name.
  The type of the entry is no part of the rule.
- A directory that holds `HEAD`, `objects` and `refs` stays behind whole, and this applies to the directory of the work as well.
  The summary counts each repository and each `HEAD` that stayed behind, and it names the first few places.
  A file of your project that is named `HEAD` or `head` stays behind for this reason.
- `--with-git` brings each repository and each `HEAD` out. The summary then carries one line of warning.
- The directory for the copy must not exist, or it must hold nothing.
- A name of the sandbox in a message of boxfork has its control characters shown.
- **The contents of each file are the work of the program in the sandbox.**
  Read a change before you run it, and read `.git/config` and `.git/hooks` before you run git in such a directory.

<!-- example: none; why: it starts coding agents, which need the key of a model and the package registry -->
```sh
$ boxfork run --env ANTHROPIC_API_KEY --timeout 2h claude

$ boxfork run --env ANTHROPIC_API_KEY --timeout 2h --out ./work --rm claude

$ boxfork run --dir ./service --no-network codex -- --help

$ boxfork run --image python:3.12 --setup 'pip install ipython' -- ipython

$ boxfork run --no-copy --image alpine:3.21 -- sh
```

The first example keeps the sandbox and says where the work is.
The second one brings the work to `./work` and removes the sandbox.

The third example has no network, and the setup line of the recipe runs in that same sandbox.
Thus a first run with `--no-network` cannot install the program, and it stops with the status of the setup.
Run the recipe one time without `--no-network` first. That run keeps the setup in a snapshot, and a later run with `--no-network` starts from it.

The exit status of `boxfork run`:

| Result | Exit status | Message on the standard error output |
|---|---|---|
| The program ended with code 0 | 0 | The three lines of the end. With `--rm`, one line that says the sandbox is removed. |
| The program ended with a different code | That exit code | The three lines of the end. With `--rm`, one line that says the sandbox is removed. |
| The command line is wrong | 2 | The flag error and the syntax of the command |
| The recipe is not known, or the line gives no program | 1 | `boxfork:` and what to write |
| `--out` names a directory that holds something, or `--dir` is not a directory | 1 | `boxfork:` and the reason |
| The directory to copy is above a bound | 1 | `boxfork:` and the bound |
| The setup ended with a status that is not 0 | 1 | The output of the setup, then `boxfork:` and the status |
| The session ended before the program did | 1 | The three lines of the end, then `boxfork:` and the reason |
| The work does not come back with `--out` | 1 | The three lines of the end, then `boxfork:` and the error |
| The sandbox is gone at the end of the run | 1 | `boxfork:` and the two lines that say that the sandbox and the work are gone |
| `--env` is not `NAME` or `NAME=value`, or the variable is not set | 2 | `boxfork:`, the position of the flag and the form of the flag. No part of the argument is printed, and the message says why. |
| `--rm` does not remove the sandbox | 1 | `boxfork:` and the error |
| `--out` left something behind, and `--rm` kept the sandbox | The exit code of the program | The lines of what stayed, then the three lines of the end |
| A control service or a cluster refused the session | 1 | `boxfork:` and the refusal of the daemon |
| The program is not on the `PATH` of a sandbox of the process isolation mode | 1 | `boxfork:`, the program, and what to install in the container |

#### A run in the process isolation mode

A daemon with `--isolation process` runs each sandbox as a folder and a Linux user of its own, in the container of the daemon.
A run works there for your own code and an agent that you trust.

**Caution:** Do not give a run in this mode code or an agent that you do not trust.
Each sandbox uses the kernel of the container, and a defect in that kernel is a way out of the sandbox.
The command writes this one time, as its first line:

```
boxfork: this daemon is in the process isolation mode: the sandbox shares the kernel of this container, so a run here is for your own code and an agent that you trust
```

[security.md](../security.md#the-process-isolation-mode) gives what the mode does not protect.
A run in this mode has these differences, and [cmd/boxfork/run.go](../../cmd/boxfork/run.go) is the source:

- **The agent is a program of the container.** A sandbox has no image, and it never runs a command as root.
  So a recipe has the image `process:local` and no setup line, and the command installs nothing.
- **The command looks for the program before it copies the project.** It runs `command -v` in the sandbox, as the user of the sandbox.
  A sandbox gets the `PATH` of the daemon.
  If the program is not there, the command stops with status 1 and removes the sandbox.
  The message names the program and what to install in the container.
  For a recipe, it gives the setup line of the recipe, for example `npm install -g @anthropic-ai/claude-code@latest`.
- The command does not look for two programs, and the session finds them itself.
  These are a path with a `/` that does not start at `/`, such as `./run.sh`, which is a program of the project.
  A run whose `--env` gives `PATH` is the second case, because a value of `--env` goes into no other request.
  A program that the session does not find ends the session with status 1.
- **The project goes to `work` in the folder of the sandbox.** The folder is the `workdir` of the sandbox, and it is also the home of the program.
  An agent keeps its login and its caches in its home.
  A copy of the project in the folder itself thus mixes the project with those files, and `--out` brings them out.
  The program starts in `work`, and `--out` and the end of the run read `work`.
- **A setup line runs as the user of the sandbox, in its folder.** It cannot install a program as root.
  It can install a program in the folder, for example with `pip install --user`.
  The snapshot of the setup is a copy of the folder, with the rules of [A snapshot and a volume in this mode](../security.md#a-snapshot-and-a-volume-in-this-mode).
  The next run of the same setup line starts from that snapshot, as on a daemon with images.
- Each sandbox has a folder of its own. A path of the folder that a setup wrote into a file is not the path of the next folder.
  So a setup line must not write the path of its folder into a file that a later run uses.
- **The cache is the folder after the setup line, and each holder of the key shares it.** It holds each file that the setup line wrote in the folder, which is the home of the program.
  It holds no file of the project, because the command takes it before the copy.

  The cache is not kept apart for each project or each person. Each run of the same setup line on the daemon starts from it.
  Each client with the API key can list it and remove it.
  Such a client can also make a snapshot with the mark of a run. The next run of that setup line then starts from that snapshot.
  So give the API key only to a person who can run code in your sandboxes already.

Each flag of a run in this mode:

| Flag | In the process isolation mode |
|---|---|
| `--image` | Works for `process:local`. The daemon refuses another image with status 1, because a sandbox runs the programs of the container. |
| `--setup` | Works. The line runs as the user of the sandbox, in its folder, and not as root. |
| `--fresh` | Works the same. |
| `--dir`, `--no-copy` | Work the same. The project goes to `work` in the folder. With `--no-copy` the program starts in the folder. |
| `--env` | Works the same. A sandbox also gets the variables of the daemon that `--pass-env` names, and the `PATH` of the daemon. |
| `--out`, `--with-git`, `--rm` | Work the same, on `work` in the folder. |
| `--timeout` | Works the same. |
| `--gpu` | Works the same. The sandbox opens the device files of its own GPUs only. |
| `--cpus`, `--memory-mb` | The daemon refuses them with status 1. The control groups of the container are read-only, so nothing holds a sandbox to a limit of either. |
| `--no-network` | Works where the kernel governs TCP ports. On another kernel the daemon refuses it with status 1 and gives the reason. |
| `--tty`, `--no-tty` | Work the same. |
| `--url`, `--key`, `--json` | Work the same. |

A daemon of this mode from an earlier build refuses the session of the program in `work`.
The command then removes the sandbox and the snapshot that it made, and it says that you must upgrade the daemon.

The end of a run is the same: the three lines, `--rm`, the sandbox that a signal keeps, and the exit status.
The command that gets the work names `work` in the folder:

```
boxfork:   get the work:  boxfork cp sbx_k3v7q2mzj5xw4n6a:/var/lib/boxfork/process/sandboxes/3f9c0d8e1b2a4c6d8e0f1a2b3c4d5e6f/work work-sbx_k3v7q2mzj5xw4n6a
```

These lines start the daemon and run an agent in a container that you rent. The agent must be installed in the container first:

```sh
$ npm install -g @anthropic-ai/claude-code@latest
$ boxfork serve --isolation process --data-dir /var/lib/boxfork --block-metadata off &
$ export BOXFORK_API_KEY="$(cat /var/lib/boxfork/api-key)"
$ boxfork run --env ANTHROPIC_API_KEY claude
```

### `boxfork exec`

```
boxfork exec [flags] <sandbox> <command> [args...]
```

This command runs a command in a sandbox. It streams the output while the command runs.
The standard output of the command goes to the standard output of the program.
The standard error output of the command goes to the standard error output of the program.

| Flag | Default | Meaning |
|---|---|---|
| `--cwd <dir>` | The default of the sandbox | The directory in which the command runs. |
| `--timeout <duration>` | 0 | Kill the command after this time. `0` means no time limit. |
| `--stdin` | off | Send the standard input of the program to the command. |
| `--env NAME=value` | none | An environment variable for this command. You can give this flag more than one time. |

Rules:

- Put all flags before the sandbox identifier. This includes `--url` and `--key`.
- All text after the sandbox identifier is the command. The program does not read flags there.
- If `--` comes immediately after the sandbox identifier, the program drops it.
- One argument after the sandbox identifier is a command line for the shell. Pipes and `&&` work.
- More than one argument is a program with its arguments. The sandbox runs them directly, without a shell.
- With `--stdin`, the program reads all of its standard input before it sends the command.

```sh
$ boxfork exec sbx_k3v7q2mzj5xw4n6a python3 -c 'print(6 * 7)'
42

$ boxfork exec sbx_k3v7q2mzj5xw4n6a 'ls /etc | wc -l'
94

$ boxfork exec --cwd /work --timeout 5m --env STAGE=test sbx_k3v7q2mzj5xw4n6a -- make test

$ echo 'print("from stdin")' | boxfork exec --stdin sbx_k3v7q2mzj5xw4n6a python3 -
from stdin
```

The exit status of `boxfork exec`:

| Result of the command | Exit status | Message on the standard error output |
|---|---|---|
| Exit code 0 | 0 | none |
| A different exit code | That exit code | none |
| The time limit killed the command | 124 | `boxfork: the command was killed when its timeout ran out` |
| A signal ended the command | 128 plus the number of the signal | `boxfork: the command was ended by signal` and the name of the signal |
| You stopped `boxfork exec` with a signal | 1 | `boxfork: boxfork exec was asked to stop; the daemon ends the command in the sandbox, with what it started` |
| The sandbox cannot start the command | 1 | `boxfork: the command could not be started:` and the reason |
| The daemon refused the request, or the connection ended | 1 | `boxfork:` and the error |

A command runs until it ends, until `--timeout`, or until its sandbox ends. The output of the command has no effect on these limits, and the CLI sets no time limit of its own.
A command of 20 minutes that printed nothing ran to its end through the CLI, directly and through a control service.

Something between the CLI and the daemon can end the connection first, for example a proxy that ends a connection with no traffic. The daemon then stops the command.
The CLI gives `boxfork: the connection ended before the command did; whether it finished is not known`, with the cause.

The CLI asks the daemon for an empty line after each 15 seconds without output, with the header `X-Boxfork-Beat`. A proxy with an idle time of 30 seconds or more thus keeps the connection.
A daemon of 0.4.1 or earlier does not send the empty line, and a CLI of 0.4.1 or earlier does not ask for it.
The page [http-api.md](http-api.md#how-long-a-command-can-run) gives the limits of the daemon.

### `boxfork shell`

```
boxfork shell [flags] <sandbox> [-- command...]
```

This command opens a session in a sandbox and starts a program in it.
Use it for a program that you type to, such as a shell or an editor.
Use [`boxfork exec`](#boxfork-exec) for a command that runs and ends.

Without a command, the sandbox starts its own shell: `/bin/bash` where the image has it, else `/bin/sh`.

| Flag | Default | Meaning |
|---|---|---|
| `--tty` | A terminal when your own standard input is one | Give the program a terminal. |
| `--no-tty` | | Give the program no terminal. |
| `--cols <n>` | The columns of your terminal, else 80 | The columns of the terminal in the sandbox. |
| `--rows <n>` | The rows of your terminal, else 24 | The rows of the terminal in the sandbox. |
| `--cwd <dir>` | The default of the sandbox | The directory in which the program starts. |
| `--env NAME=value` | none | An environment variable for the program. You can give this flag more than one time. |

Rules:

- Put all flags before the sandbox identifier. This includes `--url` and `--key`.
- All text after the sandbox identifier is the command. The program does not read flags there.
- The command is a program with its arguments. No shell reads it.
- `--tty` and `--no-tty` are two answers to one question. Give one of them, or neither.
- `--cols` and `--rows` are the size of a terminal. A session without a terminal refuses them.
- On a daemon with `--isolation process`, `--cwd` must be an absolute path. The sandbox enters it as its own user.
  A directory below the folder of the engine starts nothing, except below the folder of the sandbox and its volumes.
  The session then ends with status 1.

  `boxfork exec --cwd` keeps to the same rule. `/`, `/tmp` and each other directory are permitted.
  See [http-api.md](http-api.md#the-process-isolation-mode).

#### The two kinds of session

The command opens a session with a terminal in the sandbox, or one without, as `ssh` does with and without `-t`.
Your own standard input decides, and `--tty` or `--no-tty` decides in its place:

| Your standard input | The program in the sandbox |
|---|---|
| A terminal | Gets a terminal |
| A pipe or a file | Gets no terminal |

Only your standard input decides.
Where your standard output and your standard error output go does not decide, and a command after the two dashes does not decide either.
`ssh` gives no terminal when a command is on its line; this command does, unless you give `--no-tty`.

With a terminal in the sandbox:

- The program gets a terminal of its own. Thus a shell prompt, `vim` and `top` work.
- The terminal joins the two outputs of the program. Both go to your standard output.
  Thus `2> errors.txt` catches nothing in such a session. Give `--no-tty` to keep the two outputs apart.
- The size of the terminal goes to the sandbox at the start, and again at each change of it.
- `Ctrl-C` goes to the program in the sandbox, not to `boxfork`. The terminal of the sandbox makes the signal from it.
- The end of your input becomes the end-of-file character, which is what a person presses to end a shell.
  The daemon sends that character once.
  A program on a terminal does not have to take it as the end of its input, as with `ssh -tt`.
  Thus a script that you send into `--tty` must end the program itself, for example with `exit`.

Without a terminal in the sandbox:

- Each byte of your input reaches the program as it is. Nothing translates a byte, and the end-of-file character is a byte too.
- The end of your input is the end of the input of the program. A program that reads its input then reads an end of file and ends.
- The two outputs of the program stay apart. Its output goes to your standard output and its error output to your standard error output.
- The program has no terminal, so it has no size, and no key becomes a signal.
- At a keyboard, which `--no-tty` asks for, your terminal stays as it is.
  It echoes what you type, `Enter` sends a newline, `Ctrl-D` ends the input and `Ctrl-C` ends `boxfork`, which ends the session.
  `ssh -T` leaves your terminal alone for the same reason.

If your own standard input is a terminal **and** the program in the sandbox gets one, the command also does these things:

- It puts your terminal in raw mode, so that each key goes to the sandbox as it is.
  The terminal in the sandbox does the echo, the line editing and the signals.
- It puts the settings of your terminal back on each way out.
  These are the ways out: the end of the program, an error, a lost connection, and a standard output whose reader went away.
  A signal that it cannot catch, such as `SIGKILL`, leaves your terminal in raw mode. Run `stty sane` then.
- A signal that the command can catch is also a way out: `SIGINT`, `SIGTERM`, `SIGHUP` and `SIGQUIT`.
  Such a signal puts your terminal back and then ends the command with that signal.
  It does so also while the reader of your standard output reads nothing, as `boxfork shell sbx | less` can.
- It does not catch a signal that it was started to ignore.
  Thus `nohup boxfork shell sbx` keeps the session when its terminal closes, which is what `nohup` asks for.
  Your terminal stays in raw mode then, because the session goes on.
- It sends the size of your terminal at each change of it.
  It starts to follow these changes before it puts your terminal in raw mode.
  It reads the size again after the session opens, so a change while the request waits does not need a later notification.
  A size that `--cols` or `--rows` gave is kept: a change of your terminal does not send that value in its place.

```sh
$ boxfork shell sbx_k3v7q2mzj5xw4n6a
root@f2c1a9b3d4e5:/#

$ boxfork shell --cols 120 --rows 40 --cwd /work sbx_k3v7q2mzj5xw4n6a

$ boxfork shell sbx_k3v7q2mzj5xw4n6a -- python3

$ printf 'ls /etc | wc -l\n' | boxfork shell sbx_k3v7q2mzj5xw4n6a

$ boxfork shell --no-tty sbx_k3v7q2mzj5xw4n6a -- make 2> errors.txt
```

The last example gives `--no-tty` because it is typed at a keyboard, which is a terminal.
Without the flag the session has a terminal, that terminal joins the two outputs of `make`, and `errors.txt` stays empty.

The exit status of `boxfork shell`:

| Result | Exit status | Message on the standard error output |
|---|---|---|
| The program ended with code 0 | 0 | none |
| The program ended with a different code | That exit code | none |
| The session ended before the program did | 1 | `boxfork: the terminal session ended before the program did` and the reason |
| The daemon refused the request | 1 | `boxfork:` and the error |
| A signal ended the command while your terminal was in raw mode | The end that the signal makes | none |
| A signal ended the command, and your terminal was not in raw mode | 1 | `boxfork: boxfork shell was asked to stop` and what the daemon does |
| The reader of your standard output went away | 1 | `boxfork: what the program wrote could not be given to the output` and the error |

Your terminal is in raw mode when your standard input is a terminal and the program in the sandbox has a terminal.
With `--tty` and a pipe for the input, your terminal is not in raw mode.
In rare cases, a signal in raw mode ends the command with the status 1 and the message of the row below it.
The settings of your terminal go back in each of these cases.

A session ends before the program in these cases:

- The sandbox goes while the session is open: a kill, a reset, or a timeout.
  The program went with the container of the sandbox, and the engine keeps no status of a program it ended that way.
- The daemon stops. It ends the program of each session that it has with `SIGHUP`.
- The program closed its outputs and the engine gives no status for it in five seconds.
- The stream of the program from the engine stops in the middle of a part.
  The daemon then does not know how the program ended, and it ends the program with `SIGHUP`.
- On Kubernetes, the bytes of the session waited for 45 seconds.
- On Kubernetes, the helper in the sandbox sent a frame that a helper does not send.

The daemon gives no exit status in these cases. It gives the reason, and `boxfork shell` prints it after the message.
A status that the engine can still answer with is the status of the kill or of the hangup.
It is not the status that the program chose.

The output and the exit status come from the program and the helper in the sandbox.
They are as trusted as the code in the sandbox: a program in the sandbox can give any exit status and any output.

A session that you ask for while the daemon stops is refused with the code `daemon_stopping`.
The sandboxes keep running, so you can open the session again once the daemon runs.

A session works through a control service, with the address and the key of the control service.
The control service refuses a session to a cluster of 0.4.1 or earlier with the code `unsupported`.
The message names the version to upgrade to.
A cluster on Kubernetes before 1.30 refuses a session too.
`boxfork shell` then prints the reason and gives status 1.

Through a control service, a session can also end with a reason of the control service:

- The connection between the control service and the cluster ended before the session did. The reason names the cluster.
- The control service stopped. The sandbox keeps running in its cluster.

A control service that is killed ends the session without a reason, and `boxfork shell` says that the session ended before the program.

On Kubernetes 1.30 and later, a session works as on a daemon, with these differences:

- A sandbox from a pod made before the upgrade to this release has no session: `boxfork shell` prints the code `helper_too_old`. Create the sandbox again.
- A session is cut short when its client reads nothing for 45 seconds while output waits for it, also after the program ended.
  That occurs only while the program has more to write than the buffers hold.
  `boxfork shell sbx | less` at one page for that long is such a client. The program can still run: the daemon ends it with the hangup.
  The message then says that the client left its output waiting for 45 seconds.
- A program that takes none of its input for 45 seconds gets its session cut short too. That occurs only while you have more to send than the buffers hold.
- One sandbox has a maximum of 32 terminal sessions and port bridges at once by default, where a daemon has 128. The value `api.maxSessions` of the chart sets it.

### `boxfork port-forward`

```
boxfork port-forward <sandbox> [LOCAL_ADDR:]LOCAL_PORT:SANDBOX_PORT
boxfork port-forward <sandbox> SANDBOX_PORT
```

Listen on a port of this machine and give each connection to a port inside a sandbox.
Use it for a program in the sandbox that serves a port, such as an HTTP server or a WebSocket server.

```sh
sbx="$(boxfork create --image python:3.12-slim --timeout 30m)"
# The server needs a moment to listen, so the command waits for it: the
# first connection to a port that nothing listens on is an error. "-u" is
# what puts the line of the server in the file at once.
boxfork exec "$sbx" 'nohup python3 -u -m http.server 8000 >/tmp/log 2>&1 & until grep -q "Serving HTTP" /tmp/log; do sleep 0.1; done'
boxfork port-forward "$sbx" 8080:8000 &
until curl -sS http://127.0.0.1:8080/ >/dev/null 2>&1; do sleep 0.2; done
curl -sS http://127.0.0.1:8080/
```

The last field of the spec is the port inside the sandbox.
The field before it, where there is one, is the local port; `0` asks for a free one.
Whatever comes before those two is the local address.
An address of IPv6 holds colons of its own, so write it in brackets: `[::1]:8080:8000`.

| Spec | Listens on | Reaches |
|---|---|---|
| `8000` | A free port of `127.0.0.1` | Port 8000 of the sandbox |
| `8080:8000` | `127.0.0.1:8080` | Port 8000 of the sandbox |
| `0.0.0.0:8080:8000` | Each address of this machine, port 8080 | Port 8000 of the sandbox |
| `[::1]:8080:8000` | `[::1]:8080` | Port 8000 of the sandbox |

The command prints one line on the standard output when the local port is open, and the line is the local address and nothing else.
A script reads that line to learn where a free port went:

```sh
boxfork port-forward "$sbx" 8000 >/tmp/where &
until [ -s /tmp/where ]; do sleep 0.1; done
curl -sS "http://$(cat /tmp/where)/"
```

The port inside the sandbox is a port of the sandbox's own loopback.
A sandbox without a network has its loopback, so the command works there as well.
The command reaches no other host: it reaches a port of the sandbox, and not the networks that the sandbox can reach.

**Caution:** Do not give an address that is not `127.0.0.1` unless you mean to publish the port.
Everybody who reaches that address reaches the port of the sandbox, and without the API key.
The command prints one warning line on the standard error for such an address.

What the command does with each connection:

- It opens one connection to the port of the sandbox, through the daemon.
- It copies the bytes in both directions, and it changes nothing in them.
- The end of what the local client sends is the end of the input of the program in the sandbox. That program can still answer.
- The end of what the program sends ends the local connection.
- A bridge that did not end on its own gives the local connection a **reset**.
  The reason goes on the standard error.
  Thus a local client that reads to the end of a stream does not read a part of an answer as the whole of it.
  See [http-api.md](http-api.md#how-the-connection-ends) for the ends that this covers.
- A daemon, an API service or a control service that is killed, with `SIGKILL` for example, resets each bridge. The local client then gets a reset too.
  A crash of the machine of the daemon sends nothing at all.
  The command puts TCP keep-alive on its connection to the daemon, and it finds that the daemon is gone. The local client then gets a reset.
- What the local client sends can take the reset of a cut on its way. The system gives a reset to the first call after it.
  So at the end of the stream the command asks the system for the state of its connection, on Linux and macOS.
  A connection that the other side reset is a cut, and the local client gets a reset ([internal/api/reset.go](../../internal/api/reset.go)).
- A local program learns of a cut from the reset on its own connection. Its own write can take that reset before its read, as with any peer of TCP.
  The read then gets an end of the stream. So a program that sends while it reads must look at the result of its writes too.

`Ctrl-C` and `SIGTERM` end the command. It stops listening, ends the connections that are open, and waits for them.

A connection that the daemon refuses is closed, and the command prints the reason on the standard error.
The command keeps listening: the program in the sandbox can start later.
A port that nothing listens on is the usual reason:

```text
boxfork: a connection to port 8000 of sbx_7f3a: the sandbox could not reach port 8000 of its own loopback;
start the program that serves that port, and then open the bridge again
```

The command gives status 1 and starts nothing when:

- the spec is not a spec of a port;
- the local address and port cannot be listened on, for example because another program has that port.

A sandbox that a daemon of an earlier build created has a helper without the bridge.
Each connection then prints the code `helper_too_old`: create the sandbox again, or make it again from a snapshot of it.

On a daemon with `--isolation process`, each sandbox has a range of TCP ports of its own.
The daemon refuses a port outside that range, and the message names the range.
A program in the sandbox reads the range from the variables `BOXFORK_PORT_MIN` and `BOXFORK_PORT_MAX`, or it takes the one port that `BOXFORK_PORT` names.

The bridge works through a control service, with the address and the key of the control service.
The control service refuses a bridge to a cluster of 0.4.1 or earlier with the code `unsupported`.
A cluster on Kubernetes before 1.30 refuses one too.
Each connection then prints the reason.
A control service that stops or is killed gives each local connection a reset.

On Kubernetes 1.30 and later, the bridge works as on a daemon, with these differences:

- Each new connection is one exec of the API server: about 20 ms, and the API server carries each byte.
- A sandbox from a pod made before the upgrade to this release gives the code `helper_too_old`. Create the sandbox again.
- A local client gets a reset when it reads nothing for 45 seconds while the port has more to send than the buffers hold.
  That holds also after the program in the sandbox closed its side.
  The command prints that the answer is not whole.
- Through `kubectl port-forward` to the API service, a reset reaches the command as an ordinary end, and `kubectl port-forward` stops.
  Use a NodePort, a load balancer or an ingress that passes an upgrade.

[python-sdk.md](python-sdk.md#ports) gives the same work in Python, where `forward` needs no second process.

### `boxfork cp`

```
boxfork cp [flags] <from> <to>
```

This command copies one file, or one directory. One side is a path on your machine.
The other side is a path in a sandbox, written `<sandbox>:<absolute path>`.
The daemon says what the path in the sandbox is, and the command then copies a file or a tree.

| Flag | Default | Meaning |
|---|---|---|
| `--with-git` | off | Copy each git repository out of the sandbox as well. git then runs the programs that a config and a hook of the sandbox name. |

One file into a sandbox:

- If the target path ends with `/`, the command adds the name of the source file.
- The file in the sandbox gets the permission bits of the source file.
- The helper creates the directories of the target path if they do not exist.

One file out of a sandbox:

The helper says whether the path in the sandbox is a file or a directory.
That answer comes from the sandbox.
So the copy of one file has the bounds and the modes of the copy of a tree.

- If the target is a directory, or a link to a directory, the file goes into it.
  Its name is then the last name of the path that you gave. No name of the sandbox is used.
- The file is `0644`, or `0755` where the sandbox says that the file is a program.
  **This changed.** The copy of one file took the permission bits of the sandbox before, less your umask.
  It now takes the mode that each file of a directory gets, and no set-uid bit of the sandbox arrives.
- The bound of 1 GiB holds for one file, and so does the bound of 2 minutes with nothing arriving.
  **This changed.** One file had no bound of its own before.
- The command writes a temporary file adjacent to the target and then renames it.
  A target that is a link, dangling or not, is replaced by the file itself.
  Nothing is written through the link.
- A target that is a file is replaced, whole or not at all.
- If the copy stops before the end, the command leaves the target as it was and gives status 1.

A directory into a sandbox:

- The command copies what is in the directory, and not the directory itself.
  A target path that ends with `/` takes the directory with its own name.
- It uses the walk of [`boxfork run`](#the-copy-into-the-sandbox): the bounds are 10000 files and 1 GiB.
  It copies the bytes of each file, it follows no link, and it copies nothing that is not a file.
- A directory that you reach through a symlink is the directory that the link points at.
- It makes the target directory first, so an empty directory also arrives.
- It writes one line that says what went in and what went nowhere.

A directory out of a sandbox:

- The command copies what is in the directory of the sandbox into the directory that you gave.
- That directory must not exist, or it must hold nothing.
- The rules are the rules of [What comes out of a sandbox](#what-comes-out-of-a-sandbox).
  They give the types, the modes, the bounds, the git repositories, the names with a control character and the links.
- A volume of a sandbox of the process isolation mode is a link at the path of its mount, which the daemon made.
  `boxfork cp <id>:<path of the mount> ./out` follows that one link and copies the volume.
- The rule of a git repository holds for the directory that you named as well.
  `boxfork cp <id>:/work/.git ./out` without `--with-git` thus writes nothing, and it says so.
  A program in the sandbox gives a directory its shape, also the shape of the directory that you ask for.
- It writes one line that says what came out, and one line for each kind of entry that did not.

<!-- example: sh; sandbox: ubuntu:24.04; first: echo a,b > data.csv; printf 'echo ok\n' > run.sh; mkdir service; echo x > service/main.py; boxfork exec sbx_k3v7q2mzj5xw4n6a -- sh -c 'mkdir -p /work; echo {} > /work/result.json' -->
```sh
$ boxfork cp ./data.csv sbx_k3v7q2mzj5xw4n6a:/work/data.csv
$ boxfork cp ./run.sh sbx_k3v7q2mzj5xw4n6a:/work/
$ mkdir -p out
$ boxfork cp sbx_k3v7q2mzj5xw4n6a:/work/result.json ./out/
$ boxfork cp ./service sbx_k3v7q2mzj5xw4n6a:/work
$ boxfork cp sbx_k3v7q2mzj5xw4n6a:/work ./work-out
$ boxfork cp --with-git sbx_k3v7q2mzj5xw4n6a:/work ./work-with-git
```

A copy of one file prints nothing when it is successful.
A path that ends in `/` names a directory, and the file goes into it with its own name. Make the directory before the copy.
A copy of a directory writes its lines on the standard error output.

On a daemon with `--isolation process`, a sandbox writes only in its folder and in the volumes that it mounts read-write.
The daemon refuses a copy into another path with the code `permission_denied`, and the message names the folder.
`boxfork ls` shows the folder as `WORKDIR`. A copy out of a sandbox reads each path that the user of the sandbox can read.

## Snapshots and forks

### `boxfork snapshot`

```
boxfork snapshot <sandbox>
```

This command saves the files of a sandbox as a snapshot and prints the identifier of the snapshot.
With `--json`, it prints the snapshot object. The command has no flag for metadata.

```sh
$ boxfork snapshot sbx_k3v7q2mzj5xw4n6a
snap_p4c6w2yzr7mq3b5d

$ boxfork create --snapshot snap_p4c6w2yzr7mq3b5d
sbx_m4q7z2xk5wa3n6rc
```

### `boxfork snapshots`

```
boxfork snapshots
```

This command lists the snapshots, the oldest first.

| Column | Meaning |
|---|---|
| `ID` | The identifier of the snapshot. |
| `FROM` | The sandbox that the snapshot came from. |
| `IMAGE` | The image of that sandbox. |
| `ISOLATION` | The isolation of that sandbox. Only a snapshot with `trusted` can start a trusted sandbox. `-` for a snapshot that a daemon of an earlier build took. |
| `CREATED` | The time of creation, in the time zone of your machine. |

```sh
$ boxfork snapshots
ID                     FROM                  IMAGE        ISOLATION  CREATED
snap_p4c6w2yzr7mq3b5d  sbx_k3v7q2mzj5xw4n6a  python:3.12  gvisor     2026-12-05 10:18
```

### `boxfork rmsnapshot`

```
boxfork rmsnapshot <snapshot>...
```

This command deletes one or more snapshots and prints the identifier of each deleted snapshot.
The daemon refuses to delete a snapshot while a sandbox or a pool uses it.
If one snapshot fails, the command continues with the others. Then it prints the errors and gives status 1.

```sh
$ boxfork rmsnapshot snap_p4c6w2yzr7mq3b5d
snap_p4c6w2yzr7mq3b5d
```

### `boxfork fork`

```
boxfork fork [flags] <sandbox>
```

This command makes new sandboxes with the files of a sandbox that runs. It prints one identifier on each line.
The forks have the files of the original sandbox. They have none of its processes.

| Flag | Default | Meaning |
|---|---|---|
| `-n <n>` | 1 | The number of forks. The maximum is 64. |
| `--count <n>` | 1 | The same as `-n`. |
| `--gpu <n>` | The original GPU request | By default, each fork keeps the count, model and minimum memory. A number asks for any free GPUs. `0` makes forks without GPUs. |
| `--timeout <duration>` | The default timeout of the daemon | The life of each fork. |
| `--isolation <level>` | The isolation of the original sandbox | `gvisor` gives forks under gVisor, also of a trusted sandbox. `trusted` works only for a trusted original, and only on a daemon with `--allow-trusted`. |

```sh
$ boxfork fork --count 3 sbx_k3v7q2mzj5xw4n6a
sbx_a6r3n5wq2zk7m4xc
sbx_t2x7c4mq6va5k3zn
sbx_w5z3k7nq2xm6c4ra
```

With `--json`, the command prints the identifier of the temporary snapshot and the sandbox objects.
If the daemon cannot create all forks, it creates none.

### `boxfork reset`

```
boxfork reset [flags] <sandbox> <snapshot>
```

This command puts a sandbox back to the files of a snapshot. The sandbox keeps its identifier. The command prints the identifier.
The snapshot can be a snapshot of a different sandbox.

| Flag | Default | Meaning |
|---|---|---|
| `--env NAME=value` | The variables that the snapshot holds | An environment variable for the new container, on top of those of the snapshot. You can give the flag more than one time. |

```sh
$ boxfork reset sbx_k3v7q2mzj5xw4n6a snap_d7k2m5xq4w6zr3pa
sbx_k3v7q2mzj5xw4n6a
```

- All files outside the volumes become those of the snapshot. All processes stop.
- A command that runs in the sandbox at that moment fails with `sandbox_reset`.
- The timeout, the settings, the metadata, the volumes and the GPUs stay.
- If the reset fails, the sandbox stays as it was.
- A paused sandbox is not reset. Resume it first.
- With `--json`, the command prints the sandbox object.

## Volumes

### `boxfork mkvolume`

```
boxfork mkvolume <name>
```

This command creates an empty volume and prints its name. With `--json`, it prints the volume object.
A name has 1 to 63 characters: lower-case letters, digits, `.`, `_` and `-`. The first character is a letter or a digit.

```sh
$ boxfork mkvolume data
data

$ boxfork create --volume data:/data
sbx_k3v7q2mzj5xw4n6a
```

### `boxfork volumes`

```
boxfork volumes
```

This command lists the volumes in the sequence of their names.

| Column | Meaning |
|---|---|
| `NAME` | The name of the volume. |
| `CREATED` | The time of creation, in the time zone of your machine. |
| `MOUNTED BY` | The sandboxes that mount the volume. `-` for none. For a default volume of the daemon, the text `every new sandbox, at` and the path. |

```sh
$ boxfork volumes
NAME    CREATED           MOUNTED BY
data    2026-12-05 10:40  sbx_k3v7q2mzj5xw4n6a
models  2026-12-04 08:02  every new sandbox, at /models
```

### `boxfork rmvolume`

```
boxfork rmvolume <volume>...
```

This command deletes one or more volumes and all their contents. It prints the name of each deleted volume.
The daemon refuses to delete a volume while a sandbox mounts it.
It also refuses a volume that a different daemon on the same Docker made, and the message gives the mark of that daemon.
If one volume fails, the command continues with the others. Then it prints the errors and gives status 1.

```sh
$ boxfork rmvolume data
data
```

## Pools

### `boxfork pool`

```
boxfork pool [flags]
```

This command creates a pool and prints its identifier. The daemon then keeps `--size` sandboxes started.
If a pool with the same image or snapshot, isolation, CPU cores, memory and network exists, the command changes its size.

| Flag | Default | Meaning |
|---|---|---|
| `--image <image>` | The default image of the daemon | The image of the sandboxes. |
| `--snapshot <id>` | none | A snapshot to start from. Do not give `--image` with it. |
| `--isolation <level>` | The isolation of the daemon | `trusted` for a pool of trusted sandboxes, on a daemon with `--allow-trusted`. `boxfork create --isolation trusted` then gets a sandbox from that pool. A create of a different isolation never does. |
| `--size <n>` | 0 | The number of sandboxes to keep. You must give a number of 1 or more. |
| `--cpus <n>` | The default of the daemon | CPU cores of each sandbox. |
| `--memory-mb <n>` | The default of the daemon | Memory of each sandbox in MiB. |
| `--no-network` | off | Keep sandboxes without networking. |
| `--placement key=value` | none | For a control service: a label that the cluster of the pool must have. A daemon ignores it. You can give this flag more than one time. |

```sh
$ boxfork pool --image python:3.12 --size 8
pool_h5n2x7tva3kq6m4c

$ boxfork pool --image python:3.12 --size 4
pool_h5n2x7tva3kq6m4c
```

The second command changes the size of the same pool. With `--json`, the command prints the pool object.

### `boxfork pools`

```
boxfork pools
```

This command lists the pools, the oldest first.

| Column | Meaning |
|---|---|
| `ID` | The identifier of the pool. |
| `FROM` | The image or the snapshot of the sandboxes. |
| `ISOLATION` | The isolation of the sandboxes: the isolation of the daemon, or `trusted`. `-` from a daemon of an earlier build. |
| `CPUS` | CPU cores of each sandbox. |
| `MEMORY` | Memory of each sandbox. |
| `NETWORK` | `yes` or `no`. |
| `READY` | The number of waiting sandboxes and the size of the pool, for example `8/8`. |
| `PROBLEM` | The reason why the daemon did not start the last sandbox. `-` for none. |

```sh
$ boxfork pools
ID                     FROM         ISOLATION  CPUS  MEMORY    NETWORK  READY  PROBLEM
pool_h5n2x7tva3kq6m4c  python:3.12  gvisor     2     1024 MiB  yes      8/8    -
```

### `boxfork rmpool`

```
boxfork rmpool <pool>...
```

This command deletes one or more pools and their waiting sandboxes. It prints the identifier of each deleted pool.
Sandboxes that the daemon handed out from a pool stay.
If one pool fails, the command continues with the others. Then it prints the errors and gives status 1.

```sh
$ boxfork rmpool pool_h5n2x7tva3kq6m4c
pool_h5n2x7tva3kq6m4c
```

## Host

### `boxfork gpus`

```
boxfork gpus
```

This command lists the GPUs of the host. On a host without a GPU, it prints `This host has no GPUs.`

| Column | Meaning |
|---|---|
| `INDEX` | The index of the device. |
| `MODEL` | The model name. |
| `MEMORY` | The memory of the device. |
| `USED BY` | The sandbox that holds the device, or one of the texts below. |

| Text in `USED BY` | Meaning |
|---|---|
| `-` | The device is free. |
| a sandbox identifier | That sandbox holds the device. |
| a sandbox identifier and `(not answering)` | That sandbox holds the device, and the driver does not list the device. |
| `nobody: not answering` | No sandbox holds the device, and the driver does not list it. |
| `another program` | A program that is not boxfork uses the device. |
| `- (the last sandbox given it could not use it)` | The device is free, and the last sandbox that got it failed the GPU check. |

```sh
$ boxfork gpus
INDEX  MODEL                  MEMORY     USED BY
0      NVIDIA A100-SXM4-40GB  40960 MiB  sbx_k3v7q2mzj5xw4n6a
1      NVIDIA A100-SXM4-40GB  40960 MiB  -
```

### `boxfork info`

```
boxfork info
```

This command shows the properties of the daemon. With `--json`, it prints the object of `GET /v1/info`.

| Line | Meaning |
|---|---|
| `daemon` | The address and the version of the daemon. |
| `engine` | The type and the version of the engine. With the isolation `process` it is `process` and the release of the kernel. |
| `isolation` | `gvisor`, `container` or `process`. |
| `trusted sandboxes, without gVisor` | `permitted (--allow-trusted)` if a request can ask for a trusted sandbox. `not permitted` if not, also from a daemon of an earlier build. |
| `mark on its containers (label boxfork.daemon)` | The mark of the daemon. At its start, the daemon removes a leftover container only when the container has this mark. A daemon of 0.4.1 or earlier gives no mark, and the line is not there. |
| `kernel` | The release of the kernel and its Landlock ABI. The line is there only with the isolation `process`. |
| `sandboxes held to their own ports` | `yes` if the kernel holds each sandbox to its own range of TCP ports. The line is there only with the isolation `process`. |
| `ports of sandboxes` | The window that the range of each sandbox comes from, below the ports that the kernel picks for itself. The line is there only with the isolation `process`. |
| `sandboxes kept apart on the network` | `yes` if the engine blocks traffic between sandboxes. |
| `sandboxes kept from the cloud metadata service` | `yes` if the firewall rule is in position. |
| `name servers for sandboxes` | The name servers that a new sandbox gets, and where they come from. |
| `snapshot and fork` | `yes` if snapshots work on this host. |
| `GPUs` | The number of GPUs on the host. |
| `sandboxes` | The number of sandboxes. |

```sh
$ boxfork info

daemon                                          http://127.0.0.1:7070 (version 0.1.0)
engine                                          docker 29.1.0
isolation                                       gvisor
trusted sandboxes, without gVisor               not permitted
mark on its containers (label boxfork.daemon)   k3z5x2m7q4wb9t1a
sandboxes kept apart on the network             yes
sandboxes kept from the cloud metadata service  yes
name servers for sandboxes                      168.63.129.16 (from /run/systemd/resolve/resolv.conf)
snapshot and fork                               yes
GPUs                                            0
sandboxes                                       2
```

On a daemon with `--isolation process`, the output has three more lines:

```sh
$ boxfork info

daemon                                          http://127.0.0.1:7070 (version 0.4.1)
engine                                          process 7.1.8
isolation                                       process
trusted sandboxes, without gVisor               not permitted
kernel                                          7.1.8 (Landlock ABI 9)
sandboxes held to their own ports               yes
ports of sandboxes                              10000 to 32767
sandboxes kept apart on the network             no
sandboxes kept from the cloud metadata service  no
name servers for sandboxes                      the container the daemon runs in
snapshot and fork                               yes
GPUs                                            0
sandboxes                                       2
```

A `no` on the line about the ports is a limit of the kernel, and not a setting.
On such a kernel a sandbox can listen on a port of another sandbox, and the daemon refuses a sandbox without a network.
The pages [configuration.md](configuration.md#the-process-mode) and [../security.md](../security.md#whether-the-kernel-holds-a-sandbox-to-its-own-ports) give what it means.
In this mode each sandbox reads the resolver file of the container that the daemon runs in, which is the line about the name servers.

## `boxfork mcp`

```
boxfork mcp [flags]
```

This command is an MCP server on its standard input and standard output. It calls the daemon through the HTTP API.
It accepts flags only. A word that is not a flag stops the command with exit status 1. The command does not read a flag after that word.
[mcp-and-tools.md](mcp-and-tools.md) describes the protocol, the tools and the session rules.

| Flag | Default | Meaning |
|---|---|---|
| `--url <address>` | `BOXFORK_URL`, then `http://127.0.0.1:7070` | The address of the daemon. |
| `--key <key>` | `BOXFORK_API_KEY`, then the key file of a local daemon | The API key. |
| `--image <image>` | The default image of the daemon | The image of the sandbox that the session creates for itself. |
| `--gpu <n>` | 0 | The number of GPUs of that sandbox. A negative number is an error. |
| `--idle-timeout <duration>` | `30m` | Kill a sandbox of the session after this time without use. The value must be more than zero. |
| `--max-sandboxes <n>` | 16 | The maximum number of sandboxes of the session at one time. `0` means no limit. |
| `--max-gpus <n>` | 0 | The maximum number of GPUs that the sandboxes of the session hold at one time. `0` means no limit. |
| `--session <name>` | `BOXFORK_SESSION`, then a new name | The session name. A later session with the same name takes back the sandboxes and snapshots of this session. |
| `--all-sandboxes` | off | Let the agent see and use all sandboxes of the daemon. Without it, the agent sees and uses only the sandboxes and snapshots of the session. |
| `--keep` | off; on for a session with a name on a daemon of 0.5.0 or later | Do not kill the sandboxes of the session when the session ends. `--keep=false` kills them also in a session with a name. |

The command writes its log on the standard error output. The standard output has only the protocol.

```sh
boxfork mcp --image python:3.12 --idle-timeout 1h
```

## `boxfork serve`

```
boxfork serve [flags]
```

This command starts the daemon. It accepts flags only.
[configuration.md](configuration.md) gives each flag, the data directory and the service files.

`--isolation process` makes no container: each sandbox is a folder and a Linux user of its own.
With that mode the daemon refuses `--docker-host`, `--dns`, `--default-image`, `--allow-trusted`, `--block-metadata require` and `--gpu-check require`, each with a message that says why.
The mode is for your own code; [configuration.md](configuration.md#the-process-mode) gives it in full.

`--allow-trusted` permits a request to ask for a trusted sandbox, a plain container without gVisor. It is off by default.
[configuration.md](configuration.md#trusted-sandboxes) gives the flag, and the caution that comes with it.

## Limits

The CLI does not have a command for each route of the HTTP API. These operations are not in the CLI:

- get one sandbox by its identifier
- list, describe, remove or rename files, and make a directory
- give metadata to a sandbox, a snapshot or a fork
- ask for a GPU by model or by memory

Use the [Python SDK](python-sdk.md) or the [HTTP API](http-api.md) for these operations.
