# Fix: Run Atmos from the Atlantis demo workflow

**Date:** 2026-11-28

## Summary

The built-in `atmos atlantis generate repo-config` command generates `demo-hello` and `qa-hello` directly from the example stacks. Each workflow runs Atmos to plan and apply `hello` in its own stack. Selecting `--label=atlantis:true` keeps only `demo-hello`.

## Context

The demo's stack manifest was empty, so the generated configuration contained `projects: []`. Its template omitted the workflow binding and put the approval requirement under `autoplan`. The direct Terraform workflow also expected generated inputs with different filenames. On Windows, the generator used backslashes for the component path.

## Changes

The project runs at the repository root so Atmos can discover its configuration. Atmos reads the stack variables and local backend, selects workspace `default`, and writes Atlantis's requested planfile. After approval, Atlantis passes that file to `atmos terraform apply`. Autoplan watches the component, stack and configuration files using repository-relative paths. The guide and terminal recording show the generated workflow.

## Validation

Reproduced the empty project list with the previous example. Generated both projects, checked that the component glob used forward slashes, and verified stack, component, and label filtering. Ran the generated plan and apply steps in a fresh clone with Terraform and disposable local state. The approved apply used the saved plan after the stack greeting changed, and the next plan and apply picked up the new greeting.

## Follow-ups

None.
