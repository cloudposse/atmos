# Fix: Shorten toolchain install paths in success messages

**Date:** 2026-12-04

## Summary

Installing a tool under the working directory now displays its relative path. For example, a TruffleHog install started from home shows a destination beginning with `.cache/atmos/`.

## Context

The install message printed the resolved executable path directly. A dependency install triggered by a custom command could fill a terminal line with the user’s absolute cache path.

## Changes

The toolchain installer and PR artifact installer now use the same display helper as profile output. It prefers working-directory-relative paths, abbreviates other paths under home with `~`, and keeps external paths absolute. The [toolchain PRD](../prd/toolchain-implementation.md) includes examples.

## Validation

The filesystem and profile package tests passed, along with focused toolchain install-success and artifact-binary tests. The display-path regression test covered invocation from home, invocation from a project beneath home, and an external directory whose name shares the home path’s prefix.

## Follow-ups

None.
