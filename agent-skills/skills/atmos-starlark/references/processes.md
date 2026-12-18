# Processes

Child processes from Atmos Starlark: `exec.run`, background process handles, `exec.pipeline`,
`exec.which`, and `component.exec`. The rest of the API is in the [API reference](api-reference.md).

- `exec.run(argv, working_directory=, env={...}, output="stream", check=True, timeout="", retry=None, stdin=None, expect=None, stdout_file="", stdin_file="", mode=None, background=False, ready=None)`: argv-based
  child process; returns a result with `.stdout`, `.stderr`, `.exit_code`, and `.data` (stdout
  decoded as JSON on first access; reading it on non-JSON stdout fails). `timeout="30s"` starts
  cancellation at the deadline. On Unix, Atmos sends SIGTERM to the child's process group and
  SIGKILL after a two-second grace, so a child that ignores SIGTERM can keep the call running for
  that grace. When stdin is a terminal (`stdin_file` naming a TTY), Atmos creates no process
  group and gives no grace: the deadline kills only the direct child, so its descendants can keep
  running and, if they hold the captured output open, keep the call past the deadline. On
  Windows, the deadline also kills only the direct child, with no grace, and a grandchild that
  keeps the captured output open can hold the call past the deadline.
  `retry={"max_attempts": 3,
  "initial_delay": "1s", "conditions": [regex, ...]}` retries ordinary nonzero exits (`conditions`
  match the failed attempt's output) when `check=True`; with `check=False` a nonzero exit returns at
  once, without further attempts. It raises on failure by default, with the last stderr lines in the
  error. Use `check=False` to assert an expected nonzero exit. Start failures (command not found, bad directory), cancellation,
  signals, and transport errors always raise. `output="stream"` (default) shows output live
  and also captures it; `output="capture"` captures without showing; `output="viewport"` shows live output in a bounded
  viewport (streams without a TTY or in parallel tasks). A `check=True` failure that reaches the top exits Atmos with
  the child's exit code. It inherits the
  effective execution environment without changing the global working directory or
  environment. Relative `working_directory` resolves against the current script directory, including `os.chdir` changes.
  `stdin` accepts a string or `None`: exact bytes, no added newline, replayed fully for each retry;
  absent/`None` gives EOF. Input is not included in command diagnostics.
  `env` values may be `None` to remove an inherited variable. `stdout_file=path` writes stdout straight to a
  file (never held in memory; `result.stdout` is `""`) with permissions `mode=` (default `0o600`, requires
  `stdout_file`). `stdin_file=path` reads stdin from a file (exclusive with `stdin=`). On Linux/macOS it must be a regular file or character device (e.g. `/dev/null`); FIFOs, sockets, and directories raise, since a FIFO read can outlive `timeout`. Windows refuses only directories (also for `exec.pipeline`). `background=True` also refuses a terminal, whose readers `cancel()` cannot stop.
  `expect={"stdout": [...], "stderr": [...], "output": [...]}` lists regex patterns (optionally `/.../`, multiline,
  `output` = stdout then stderr); each non-empty list needs one match, checked after exit 0. A mismatch fails and is
  retried only when `retry=` is passed, regardless of `retry.conditions`. `expect.stdout` and `expect.output`
  cannot combine with `stdout_file`. `component.exec` takes the same arguments.
- `exec.run(argv, background=True, ready=None, ...)` returns a `process_handle` instead of a result. `ready` is a
  regex string (matched against stdout then stderr, multiline) or `{"stdout": ..., "stderr": ..., "output": ...}`
  with a pattern or list per key; it requires `background=True`. Handle methods: `wait_ready(timeout=None)` returns
  the handle and raises when the process exits before ready (with its exit code), never started, or is not ready in
  time (the timeout does not stop it); without `ready`, `wait_ready()` returns at once and confirms nothing
  (use `ready=` to gate on startup, or `wait()` to surface launch errors); `wait()` returns the usual result and applies `check=` (skipped only when `cancel()`
  stopped it while running; stdout/stderr are the last 1 MiB); `cancel()` is idempotent and stops only the process
  group Atmos started, leaving pre-existing listeners alone. On Windows, Atmos stops only the direct child.
  If a descendant keeps captured stdout or stderr open, `cancel()` itself can block before the script reaches
  `wait()`. Calling `wait()` directly can also block until those handles close. Attributes: `name`, `argv`, `running`, `ready`. A
  still-running process is cancelled through the defer stack when the script or task ends (also on `fail()` and
  Ctrl-C). On normal return or `fail()`, later-registered defers run first; Ctrl-C and task cancellation stop the
  process directly, possibly before a later defer runs, so such defers must tolerate it being gone. Invalid: `ready` without `background`; `background` with `timeout=`
  (use `wait_ready(timeout=)`), `retry=`, `expect=`, or `output="viewport"`; a stdout-reading `ready` with
  `stdout_file`. Start failures surface at `wait_ready()` (when `ready` is set) or `wait()`.
- `exec.pipeline(stages, working_directory=, env=, output="stream", check=True, timeout="", stdout_file="", stdin_file="", mode=None)`:
  runs `stages` (a list of argv lists) joined by OS pipes; data between stages never enters Atmos memory, but Atmos keeps the last
  stage's stdout (even with `output="stream"`) unless `stdout_file` is set, and always keeps every stage's stderr. Result:
  `stdout` (last stage), `stderr` (all stages), `exit_code` (last nonzero stage, like `pipefail`), `exit_codes`
  (every stage), and `data`. `check=True` fails naming the failed stages (0-based). `timeout` or cancellation kills
  every stage and waits for all of them. The `exec.run` exceptions apply per stage: when `stdin_file` names a terminal,
  the first stage gets no process group and no grace, and on Windows no stage does, so the deadline kills only those
  stages' direct processes, and a descendant that keeps the captured output open can hold the call past the deadline.
  No `retry` or `expect`: a pipeline that writes a file is not safe to repeat.
- `exec.which(name, path=None)`: absolute path of the executable `exec.run` would start for `name`, or `None`. `path=` searches the given PATH-style list (platform separator; PATHEXT still applies on Windows) instead of the script PATH.
  Searches the same `PATH` as `exec.run` (including `dependencies.tools` directories); a name with a
  path separator resolves relative to the script directory. The two match only when the `exec.which`
  call passes no `path=` and the `exec.run` call sets no `working_directory=` and no `PATH` or `PATHEXT` in `env=`. Use it for prerequisite checks instead of
  running a tool just to see whether it exists.
- `component.exec(argv, working_directory=, env={...}, output=, check=, timeout="", retry=None, stdin=None)`: same, but runs in the
  component's physical directory and uses the component env (then command, step, `os.setenv`, and per-call
  overrides). `os.chdir` does not change its default directory. Use the handle rather than inferring a path from a logical name.
