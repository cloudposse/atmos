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

For a `parallel` child, use its declared name as `<child>`. For a `matrix` child, copy the expanded name from the grouped workflow output. It joins the parent name, one `axis_value_hash` segment per axis in alphabetical order, and the child name with underscores.

In a matrix named `ci` with `os: [linux]`, a failed dependency can cause the scheduler to skip the `build` child. With `fail.mode: best_effort`, a later step can still run. Check `.skipped` before reading the child's status.

```gotemplate
{{ with index .steps "ci_os_linux_1za7lxiy1ul0t_build" }}{{ if .skipped }}skipped{{ else }}{{ .metadata.status }}{{ end }}{{ end }}
```

A sequential step leaves no result when its `when` condition is false. A sequential shell step that fails with `continue: always` also leaves no result for later steps to read.

See `deploy` and `select-components` in [interactive.yaml](../stacks/workflows/interactive.yaml) for single- and multi-select examples.
