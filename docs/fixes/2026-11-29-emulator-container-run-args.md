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

## Follow-ups

- `container.command` and `container.pull` are listed in the emulator documentation and are also not
  read by the emulator manager. The driver's default command and the `missing` pull policy always
  apply. This change does not alter them.
