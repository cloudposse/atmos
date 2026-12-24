# Design and test an example

Start with what a person should be able to do from a clean checkout. Write down
the commands, prerequisites, expected result, and how to undo the run. Inspect a
working sibling before designing wrappers. In an Atmos checkout, compare
`examples/backstage/atmos.yaml` and `examples/backstage/scripts/modules/catalog.star`
for native service checks and structured HTTP requests. Check the target Atmos
version and its actual help. An API available in a development build may be
missing from the released binary used by the README.

## Build one command tree

Keep stack discovery and integrations in `atmos.yaml`. For a family of commands,
put the tree in `.atmos.d/<feature>.yaml`. Keep YAML anchors and their uses in
the same document. Group related checks under `<feature> test <case>` and use
`internal: true` for helpers that should stay out of normal help. Preserve the
project's existing top-level test command. Check both the built-in subcommands
and the new commands when sharing a namespace.

Naming a command `test` only creates a CLI entry point. Put a native `type: test`
group in its steps, even for a single test script. Give each independent
assertion a descriptive case name so the report identifies the failure.
An existing `source: scripts/lifecycle-test.star` works as a `type: script`
child. A shared function can use the inline module call below.

Direct children run in order. If one creates a file the next one reads,
set `fail: {mode: fail_fast}` on the group so a failed generator cannot
leave the next check reading stale output. Reserve `needs` for children of
`parallel` or `matrix`. Let independent checks finish so one run reports
all their failures.

Suppose a project has a working `atmos validate stacks` and a local service whose
`/health` returns `{"ready":true}`. Put this in `.atmos.d/demo.yaml` and run
`atmos demo test smoke` from the directory containing `atmos.yaml`.

```yaml
commands:
  - name: demo
    description: Work with the local demo
    commands:
      - name: test
        description: Check the demo
        commands:
          - name: smoke
            description: Check the stacks and service readiness
            steps:
              - name: smoke
                type: test
                steps:
                  - name: config
                    type: atmos
                    command: validate stacks
                  - name: service
                    type: script
                    interpreter: starlark
                    retry:
                      max_attempts: 3
                      initial_delay: 1s
                    script: module.load("scripts/demo.star").check_service()
```

In `scripts/demo.star`, make the application assertion explicit. A service can
return HTTP 200 while it is still starting.

```python
def check_service():
    """Require an affirmative readiness flag from the local service."""
    result = steps.http(
        url = "http://127.0.0.1:8080/health",
        expect = {"status": [200]},
        timeout = "3s",
        output = "none",
    )
    if result.data.get("ready") != True:
        fail("The demo service is reachable but not ready")
```

The retry wraps the read-only script so it repeats the JSON assertion even
when the HTTP request succeeds. Keep writes and approvals outside that retry.
For a status-only check, replace the script child with a native HTTP case
like the ones in the Backstage example. Set the URL to the actual service.

```yaml
- name: dashboard
  type: http
  url: http://127.0.0.1:8080/
  timeout: 3s
  expect:
    status: [200]
  retry:
    max_attempts: 3
    initial_delay: 1s
    backoff_strategy: constant
```

Use a direct HTTP child only when its response is safe to display on failure.
The test report can include the body even with `output: none` on the child.
For sensitive responses, use the script pattern above, emit a safe diagnostic
and check a deliberate failure with a harmless marker in place of real data.

Use `steps.test` when the cases depend on data discovered at runtime.
Start services outside the test group. Exercise the
failure path with a fixture returning `{"ready":false}` and check the failing
case name and nonzero exit. See the `atmos-tests` skill for grouped assertions.

## Keep the module small

- Give each operation a named function. Call it directly from YAML. A separate
  one-line file for each command makes behavior harder to find. Split a module
  when it has a distinct responsibility, such as recording, or a reusable API.
- Keep imports free of work. Pass `ctx.flags` values at the entry point, leave
  helpers private with `_`, and keep mutable state local. Explain why ordering,
  ownership or cleanup matters. Use docstrings, named parameters and multiline
  calls for readability.
- Use `atmos.run(["validate", "stacks"], working_directory = fixture)` when
  the directory or arguments are computed. It uses the running CLI. Calling
  `exec.run(["atmos", ...])` can pick a different binary from PATH.
- Use `steps.http` for API work before adding a `curl` dependency. Set method,
  headers, body, expected status and timeout as needed. Read `.data` only for
  JSON responses with a body. Use `name` to identify a `steps.http` call.
  The `title` of a YAML test case is a separate display field.
  Verify redirect behavior. A login page can return 200 after a redirect.
  Test a direct success and a redirect to an unrelated success page. For
  authenticated calls, check that the client can reject the redirect before
  sending credentials to another endpoint.
  Assert a service-specific response when identity matters. Check where the
  request runs. A host probe cannot prove a container can
  deliver a webhook. Avoid introducing a dependency on a utility inside an
  image just to check host readiness.
- When a native operation fails, reduce it to one command and compare its
  inputs and observed behavior with the underlying tool. If Atmos drops an
  option or invents an unreachable endpoint, report the gap with that
  reproduction. When authorized, fix it in the owning package and cover both
  the default and explicit override. Keep the example focused on its user.
- Show progress during the slow operation. For a command that fits
  `steps.spin`, put the real command inside the spinner. Keep user values out of
  shell source. Give a short next action with `ui.info` or a single
  `steps.style(markdown = True, content = ...)` summary. Keep machine-readable
  stdout clean. Check missing setup before reading files. Never print tokens,
  raw plans, or unfiltered request bodies in output, failure logs or casts.

## Prove the stack works

Define services in a local stack with container and emulator components. Use
the native lifecycle commands before introducing Compose, server wrappers or
manual resource management. A script-scoped background listener ends with its
task. For persistent browser access, verify direct publication first.

1. Choose the network for the requested access. For a localhost demo with
    outbound access allowed, a dedicated ordinary bridge with loopback-only
    browser ports can be sufficient. An internal bridge can suppress publication
    even when the runtime accepts the requested ports. Diagnose this by comparing
    the same image, network and port mapping in the runtime and Atmos. Preserve
    required isolation and report a demonstrated capability gap before adding a proxy.
2. Inspect the effective ports and attached networks. Verify the service behind
    each URL belongs to this run, request the actual pages from the host, then
    call `browser.open`. Check private endpoints have no host binding. Separately
    prove service DNS, webhook delivery and the expected downstream effect.
3. For an AWS emulator, use test credentials and local endpoints for backend
    provisioning, Terraform state and provider calls. Use Atmos automatic backend
    provisioning and standard provider installation with lock checksums where
    available. Check state before and after the operation and on a second plan.
    A local service endpoint does not imply an offline provider installation.
    Reserve a mirror for a real distribution requirement.

## Recover safely

Use `fs.lock` around the critical section shared by cooperating local commands.
Keep the lock outside replaceable run data. Put shared locking mechanics in
`pkg/filelock` when working on Atmos itself. The script owns decisions about
the selected run, approvals, and which resources it may remove.

| Exercise | Evidence to require |
|---|---|
| Interrupt startup before registering the webhook, then repeat startup | Verify or repair the missing registration before announcing readiness. |
| Interrupt teardown after removing the network, then retry | Confirm absence separately from an inspection error. Clear owned leftovers and allow another teardown. |
| Start a second run while old cleanup waits | Compare the saved run identity again under the lock. The successor's resources, state and credentials survive. |
| Race two approvals, then try one after lock release | One apply occurs. A contender can encounter a busy lock or an already-used approval. Verify the external result as well as exit codes. |
| Replace the saved plan without changing the commit | Bind the reviewed digest to the artifact consumed at apply. Reject a mismatch before mutation. A local lock cannot control a remote replanner. |

For a reviewed apply, record the run, target, commit and digest at review.
Resolve the private, stable copy once. A relative path can name different
files in the script working directory and the Terraform component directory.
Use the same absolute path for the digest check and apply.

```python
def apply_reviewed(component, stack, private_copy, reviewed_digest):
    plan_path = fs.resolve(private_copy)
    if fs.digest(plan_path) != reviewed_digest:
        fail("The saved plan differs from the reviewed plan")
    atmos.terraform("apply", component, stack, flags = {"planfile": plan_path})
```

If a remote service performs the apply, enforce the check in its workflow.
Reconcile an interrupted apply before authorizing another attempt.

Run destructive cases only against disposable, authorized fixtures. Use callbacks
and temporary directories for local failure injection. Separate fast checks
from opt-in live runs. Verify the intended target changed, a control target
stayed untouched, and cleanup removed only resources owned by the test.

## Record the tested flow

Keep the scenario, generation and offline validation in one cast module with
separate entry points. Use `rec.run(..., expect = ...)` for ordinary commands.
An interactive terminal wait matches output and alone cannot prove success.
Declare setup and cleanup on the recorder's builder. Direct calls to `exec.run`
or `steps.*` during declaration would also execute during offline validation.
Collect safe output from the real run. After changing
commands or behavior, regenerate affected casts and check playback, including
every page sharing the recording. Validate the ordered commands and results
against the current contract. A previous recording can pass a stale validator.

Before handoff, try the documented path from a fresh checkout including
`.atmos.d` and no pre-existing `.context`. Check `git check-ignore -v` for
unexpected matches, especially when generated output shares a command file's
basename. Verify help, flags and relative paths. Compare a real TTY with
redirected output. Repeat the lifecycle to catch stale state. Report which
steps ran live, which used fixtures, and what remains unverified.
