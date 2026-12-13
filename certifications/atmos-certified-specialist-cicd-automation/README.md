# Atmos Certified Specialist - CI/CD & Automation (ACS-CICD-001)

Delivering infrastructure with Atmos in CI: change detection, native CI integration with GitHub Actions and Gitea
Actions, workflows, steps and custom commands, hooks, the toolchain and reproducible environments, and Atmos Pro. This
is a practice certification for self-assessment.

> **Status: draft.** Content in progress. The certification is not published yet.

## Exam Quick Facts

Facts set on 2026-12-13 for Atmos v1.236.x, edition 2026-12.

| Field | Value |
|---|---|
| Code | `ACS-CICD-001` |
| Level | Specialty |
| Atmos version tested | `v1.236.x`, fixtures pinned to `edition: "2026-12"` |
| Questions | 50 per practice exam, 4 practice exams, 15 supplementary questions |
| Time | 100 minutes |
| Pass mark | 750 / 1000 |
| Question types | Single answer (4 options); Select TWO (5 options); Select THREE (6 options) |
| Recommended | [Atmos Certified Associate](../atmos-certified-associate/) |
| Prerequisites | Daily use of Atmos; CI/CD pipelines (preferably GitHub Actions); Git branching and pull request workflows |

## Domain Objectives

The machine-readable version, with links to the docs, is [`certification.yaml`](certification.yaml).

| # | Domain | Weight | Objectives |
|---|---|---|---|
| 1 | Change detection | 20% | 1.1 `describe affected` refs and output; 1.2 what marks a component affected; 1.3 `list affected`; 1.4 dependents and deploy order |
| 2 | CI integration | 25% | 2.1 native CI and `atmos ci`; 2.2 summaries, comments, checks, log groups, outputs; 2.3 plan file storage; 2.4 the CI cache; 2.5 GitHub Actions pipelines; 2.6 Gitea Actions and migrating legacy actions |
| 3 | Workflows, steps and custom commands | 20% | 3.1 workflows; 3.2 step types and step options; 3.3 custom commands; 3.4 Atmos scripting and testing automation |
| 4 | Hooks and lifecycle | 10% | 4.1 hook events and when they run; 4.2 hook kinds, scoping and overrides; 4.3 lifecycle hooks in scripting, skipping hooks |
| 5 | Toolchain, Git and reproducible environments | 15% | 5.1 the toolchain; 5.2 `atmos git` and Git hooks; 5.3 containers and devcontainers; 5.4 emulators |
| 6 | Atmos Pro | 10% | 6.1 what Atmos Pro adds and its configuration; 6.2 `atmos pro commit`, `lock`, `unlock`; 6.3 deployments, drift and approvals |

## Files

| File | Content |
|---|---|
| [`study-notes.md`](study-notes.md) | Notes per domain, ending with a cheat sheet |
| [`resources.md`](resources.md) | The docs pages and examples for each domain |
| `practice-exam-01.md` .. `practice-exam-04.md` | Full practice exams (source of `questions.json`) |
| `supplementary-questions.md` | Advanced and edge-case questions |
| `questions.json` | The question bank the website reads (generated) |
| `fixtures/` | Small Atmos projects that verify scenario questions in CI |

## How to Use

1. Take the Associate first, or make sure its topics are familiar.
2. Read the study notes and the linked docs pages, domain by domain.
3. Take the practice exams under the time limit, one at a time.
4. Review every explanation, including the questions you answered correctly.
5. Finish with the supplementary questions.

The exams are practice exams: passing one gives no credential, and your results stay in your browser.
