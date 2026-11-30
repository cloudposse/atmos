---
title: Custom Commands
tags: [Automation]
description: >-
  Extend the Atmos CLI with custom commands defined in atmos.yaml — arguments,
  flags, nested subcommands, and shell steps.
cast:
  file: /casts/examples/custom-commands/hello-greet.cast
  title: atmos custom commands
related_docs:
  - label: "Custom command configuration"
    url: /cli/configuration/commands
  - label: "List commands"
    url: /cli/commands/
---

# Custom commands

Define commands in `atmos.yaml` to expose project scripts through the Atmos CLI.

```shell
atmos init examples/custom-commands
cd custom-commands
atmos hello
atmos greet Alice
atmos --help
```

Compare `hello` and `greet` in `atmos.yaml` to see how a shell step accepts
a positional argument. To try a command that collects input interactively,
run the deployment wizard in a terminal:

```shell
atmos deploy-wizard
```

Its prompts and confirmation steps are in `.atmos.d/interactive.yaml`.
See `.atmos.d/advanced.yaml` for flags, working directories, and nested commands.
