# Fix: Show where a bound component input gets its value

**Date:** 2026-11-30

## Summary

The provenance view for Stack Adapter inputs identifies the stack variable, component override, inherited component, or HCL default that supplied the effective value.

## Context

A stack importing a catalog could override its CIDR correctly while the CLI continued to name the catalog as the source of that CIDR.

## Changes

Look up the bound stack variable by its declared name and resolve authored component and stack sources in precedence order. Retain the source location of HCL defaults during discovery. Resolve nested fields separately when different layers contribute to one object.

## Validation

Checked mixed HCL/YAML and all-YAML imports with a built CLI. Both attributed the overridden CIDR to its declaring YAML file and line. Verified component overrides, aliases, inherited nested fields and HCL defaults. Ran provenance and Stack Adapter tests.

## Follow-ups

None.
