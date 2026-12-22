# Fix: Resolve the 1Password store identity without a default login

**Date:** 2026-12-22

## Summary

A desktop store can use its pinned 1Password account without selecting a default identity for the component.

## Context

During synthetic CLI testing, login succeeded but `secret exec` skipped both declared values. The command had no auth manager when the project had no default identity.

## Changes

Construct a manager for stores with named desktop accounts and defer account authentication until the desktop backend reads a value. Keep the selected account in an isolated auth context.

## Validation

Ran the synthetic plugin with two configured identities. Identity login, account selection, cached login, logout, `secret exec` and unmasked component inspection worked. Both values resolved through the selected work account.

## Follow-ups

Live desktop consent and the signed plugin release remain separate checks in the [secrets PRD](../prd/secrets-management.md#1password-desktop-accounts).
