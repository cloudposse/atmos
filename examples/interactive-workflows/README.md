---
title: Interactive Workflows
tags: [Automation]
cast:
  file: /casts/examples/interactive-workflows/table-and-build.cast
  title: atmos interactive workflow steps
related_docs:
  - label: "Run workflows"
    url: /cli/commands/workflow
  - label: "Workflow configuration"
    url: /workflows
  - label: "CLI Configuration"
    url: /cli/configuration/workflows
---

# Interactive workflows

Run the deployment [workflow](https://atmos.tools/workflows) in a terminal. Choose an environment, confirm the selection,
enter deployment notes, and review the summary. Every environment prompts for confirmation.

```shell
atmos init examples/interactive-workflows
cd interactive-workflows
atmos workflow deploy -f interactive
```

Open `stacks/workflows/interactive.yaml` to see how later steps use the answers.
Two shorter workflows demonstrate individual step types:

```shell
# Select multiple components from a list.
atmos workflow select-components -f interactive

# Display the environments in a table.
atmos workflow show-environments -f interactive
```

## Guides

- [Pass workflow results between steps](docs/step-results.md)
- [Choose workflow steps and output modes](docs/workflow-output.md)
