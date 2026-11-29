# Fix: Run Atmos from the Atlantis demo workflow

**Date:** 2026-11-28

## Summary

The built-in `atmos atlantis generate repo-config` command generates one Atlantis project named `demo-hello` when scoped to the demo component and stack. Its workflow runs Atmos to plan and apply component `hello` in stack `demo`.

## Context

The demo's stack manifest was empty, so the generated configuration contained `projects: []`. Its template omitted the workflow binding and put the approval requirement under `autoplan`. The direct Terraform workflow also expected generated inputs with different filenames. On Windows, the generator used backslashes for the component path.

## Changes

The project runs at the repository root so Atmos can discover its configuration. Atmos reads the stack variables and local backend, selects workspace `default`, and writes Atlantis's requested planfile. After approval, Atlantis passes that file to `atmos terraform apply`. Autoplan watches the component, stack and configuration files using repository-relative paths. The guide and terminal recording show the generated workflow.

## Validation

Reproduced the empty project list with the previous example. Generated the revised project with a second stack present and checked the component-path glob for forward slashes. Ran the generated plan and apply steps in a fresh clone with Terraform and disposable local state. The approved apply used the saved plan after the stack greeting changed, and the next plan and apply picked up the new greeting.

## Follow-ups

None.
