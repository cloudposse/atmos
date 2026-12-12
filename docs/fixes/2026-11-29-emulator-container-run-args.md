# Fix: Emulator components dropped `container.run_args` and `container.user`

**Date:** 2026-11-29

## Summary

An emulator component that set `container.run_args`, for example Docker CPU and memory limits, passed
stack validation and started without those arguments. The same was true of `container.user`. Both
values now reach the container runtime. The problem was reported against Atmos 1.235.0.

## Context

The emulator `container` block reuses the container component schema, so `run_args` and `user` are
valid there and the documentation lists them. The emulator manager builds the container configuration
from the driver defaults and a subset of the block. It took run arguments from one source only: the
driver's rootless override. Under a rootful runtime that source is empty, so the container started
with no extra arguments. Under a rootless runtime the driver's arguments were used and the user's
were still dropped. `container.user` was never read.

## Changes

- The manager appends `container.run_args` to the driver's run arguments under every runtime. The
  driver's arguments stay first.
- The manager passes `container.user` to the container.
- The merged argument list is a new slice, so it never aliases the component configuration or the
  driver's defaults.

## Validation

- New tests in `pkg/emulator/manager_more_test.go` failed before the change and pass after it. They
  cover the rootful and rootless paths, the absent and empty `container` block, and aliasing in both
  directions.
- `go test ./pkg/emulator/...`: passed.
- Not validated: a real `atmos emulator up` with `--cpus` and `--memory` confirmed through
  `docker inspect`.

## Later change: `container.command` and `container.pull`

**Date:** 2026-12-08

The same block listed `command` and `pull`, and the manager ignored both. The driver's default
command and the `missing` pull policy always applied.

- `container.command` now replaces the driver's default command. It is split with shell-style quoting
  and passed to the image entrypoint as arguments, without a shell.
- Under a rootless runtime the `k3s` driver replaces the entrypoint and command. A user command
  cannot apply at the same time, so that combination fails with an error that names the field and
  the driver. Before, the command was dropped without a message.
- `container.pull` accepts `missing`, `always` and `never`. Any other value is a configuration error.
- Tests cover a quoted command, the rootless rejection, a driver with no rootless override, an
  unbalanced quote, the absent and blank command, each pull policy, and an invalid one.
- Not validated: `atmos emulator up` with a real container runtime.

## Later change: `pull: never` reaches the runtime

**Date:** 2026-12-08

Review found that `container.pull: never` could still download an image. Docker and Podman pull a
missing image during `create` by default, and the policy was checked only after a failed create.

- The pull policy is now passed to the create call, and `never` emits `--pull=never`. The other
  policies emit nothing, because Atmos pulls explicitly for them, so their arguments are unchanged.
- Tests cover the create arguments for each policy and the named-container path.
- `go test ./pkg/container/... ./pkg/emulator/...`: passed. Not validated against a real container
  runtime.
