# Pass workflow results between steps

Steps can access previous step results using Go templates.

```yaml
steps:
  - name: select_env
    type: choose
    prompt: "Select environment"
    options: [dev, staging, prod]

  - name: show_env
    type: toast
    level: info
    content: "You selected: {{ .steps.select_env.value }}"
```

## Template variables

- `{{ .steps.<name>.value }}` — Primary value from step
- `{{ .steps.<name>.values }}` — Array of values (multi-select)
- `{{ .steps.<name>.metadata.exit_code }}` — Exit code of a successful sequential shell step.
- `{{ .steps.<child>.metadata.status }}` and `{{ .steps.<child>.metadata.canceled }}` — Scheduler status and cancellation flag for a child that ran inside `parallel` or `matrix`, including shell children.
- `{{ .steps.<child>.skipped }}` — True when the scheduler records a skipped child.
- `{{ .steps.<child>.error }}` — Error message when a control child reports a failure.
- `{{ .env.<VAR> }}` — Environment variables

A sequential step leaves no result when its `when` condition is false. A sequential shell step that fails with `continue: always` also leaves no result for later steps to read.

See `deploy` and `select-components` in [interactive.yaml](../stacks/workflows/interactive.yaml) for single- and multi-select examples.
