# Fix: Field-test findings for build once, deploy anywhere

**Date:** 2026-11-28

## Summary

A hands-on test of the `artifacts.images` build-once feature against a local registry emulator found
nine problems. This change fixes or documents all of them. The most serious was that
`atmos terraform apply --dry-run` ran `before.terraform.apply` hooks for real, so a build step with
`push: true` published an image during a dry run.

## Context

The feature lets a `before.terraform.apply` hook build and push a container image once, and lets every
later environment that shares the image skip the step because the image already exists in the registry.
The field test used a fixture with a `registry` emulator, three environments sharing one image, and a
set of edge-case components. The core flow worked: the first environment built and pushed, the others
skipped, and the registry digest was unchanged. The findings were in the surrounding behaviour.

Some findings came from the feature branch itself. Others were existing behaviour that the feature made
visible or dangerous. Each existing behaviour was fixed here by explicit decision.

## Changes

- **Hooks under `--dry-run`.** Hooks no longer execute in a dry run. Hooks of kind `step` and `steps`
  run each step in the step's own dry-run mode. Step types without a native preview, and every other
  hook kind, are listed as "would run" and skipped. The read-only freshness check still runs, and
  success is never recorded.
- **Failure default for `before.*` step hooks.** Hooks of kind `step` and `steps` that do not set
  `on_failure` now fail the operation on `before.*` events. `after.*` events keep `warn`. This is the
  edition transition `hooks.step_before_on_failure`, dated 2026-12-08 (moved from 2026-11-28 so it follows the 1.235.1 release). Projects pinned to an earlier
  edition keep `warn`.
- **Directories in `inputs.sources`.** A glob match that is a directory is dropped, so `deployment/**`
  hashes the files beneath it. A bare directory means every file beneath it. Before, such a pattern
  failed with "failed to copy file ... is a directory". `artifacts.paths` is unchanged.
- **Templates in `artifacts.images`.** Workflow and custom command steps now render templates in image
  references before the registry check, as hook steps already did.
- **Validation errors.** Invalid container step values report "invalid value for step field", name the
  step and field, give the fix as a hint, and no longer print an empty "(got ``)". A missing
  `build.tags` with `push: true` stays a missing-field error.
- **Messages.** A step skipped because its image exists says so and names the image. A publishing build
  says "Built and pushed image". A build that declares `artifacts.images` but does not push prints a
  warning, because it runs every time.
- **Documentation.** The docs now state that an explicit `when` replaces the implicit image check and
  show `when: ci && checksum.changed`, warn that an unset variable in a tag template yields a valid tag
  such as `instance-`, and describe the dry-run, failure-default, directory and template behaviour above.
- **Existing test.** A schema test used `platforms` as its example of an unknown `with:` field. That
  field now exists, so the test uses `secrets`.

- **Review follow-up.** The registry check now uses the step's effective environment in hooks, workflows
  and custom commands, including a step-level `DOCKER_CONFIG`, and starts Docker credential helpers with
  that environment. Image references render with the current step's stack flag and the custom command's
  arguments. A failed build is treated as already published only when its final error is a rejected push
  for an immutable tag. Values a step exports while running as an identity stay available to later steps.
  A dry-run preview no longer authenticates.

- **Second review round.** The registry lookup keeps the base environment (including a global `env`),
  renders command `env` entries in order, and loads component data only when an image step needs it to
  render. A Docker config that exists but yields no credentials resolves to anonymous access. A Buildx
  push rejected with a 400 or 409 on the manifest upload is a candidate for "already published", still
  confirmed against the registry. The changeset hook test observes previews directly, because CI output
  is styled.

## Validation

- `atmos lint --changed`: 0 issues.
- `atmos build`: succeeded.
- `go test` passed for `pkg/hooks/...`, `pkg/edition/...`, `pkg/runner/freshness/...`, `pkg/workflow`,
  `pkg/oci`, `pkg/schema/...`, `errors/...`, and scoped runs of `pkg/runner/step`, `pkg/container`,
  `internal/exec` (workflow tests), `cmd` (custom command and freshness tests) and `pkg/config`
  (edition, snapshot and default tests). The full `atmos test` suite was not run.
- Docs site build (`npm run build` in `website`): succeeded. It prints broken-anchor warnings for pages
  this change did not touch; none reference the pages or anchors changed here.
- Each finding was re-run with the rebuilt binary against the registry emulator on `localhost:15501`:
  - `apply --dry-run` printed the `docker buildx build` command and pushed nothing; with the image
    present it reported the skip.
  - A hook with no `on_failure` and an unreachable registry failed the apply. With
    `ATMOS_EDITION=2026-11-01` it warned and applied.
  - A workflow step with a templated image reference built on the first run and skipped on the second.
  - `inputs.sources` of `deployment/**` and of `deployment` built, skipped, and rebuilt after an edit.
  - `when: ci && checksum.changed` did not rebuild an existing image with `CI=true`.
  - The validation error, the skip message, the "Built and pushed" message and the no-push warning
    appeared as described.
- Not validated: a build and push to a real ECR registry, the immutable-tag lost-race path (the local
  registry has no tag immutability), and hook identity with a real `aws/ecr` integration.

## Follow-ups

- The edition journal entry's `ref` points at a changelog post that does not exist yet, and its date
  must still be after the latest release at merge time. Confirm both when the pull request is opened.
- In workflows, the `.env.*` template root still reflects the previous step when `artifacts.images` is
  rendered. Process environment variables, the stack flag and custom command arguments are visible.
- Source glob results are cached for five minutes within one process. A long-lived process would not
  see a file added under a directory match in that window. This is existing behaviour; whether to fix
  it or track it is undecided.
- Hook preflight, including tool installation, still runs during a dry run. This is existing
  behaviour; whether to change it is undecided.

## Later change: a condition that replaces the image check skips its preparation

**Date:** 2026-12-08

Review found that a step with `artifacts.images` and a `when` that does not use the image check
(for example `never`) still rendered its image references before the condition ran. A reference
that could not render stopped the whole custom command or workflow, the later steps included.

- The image check is now prepared only when the effective condition references `checksum`,
  `timestamp` or `artifacts`. The implicit condition of a step without `when` still prepares it.
- Tests cover both paths: a skipped preparation with a broken reference, and a reported error when
  the condition uses the image check.
- `go test ./pkg/workflow/... ./pkg/runner/freshness/...`: passed.
