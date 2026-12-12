# Atmos Certified Associate (ACA-001)

Daily use of Atmos on an existing project: stacks, components, the CLI workflow, and the basics of vendoring,
workflows, custom commands and YAML functions. This is a practice certification for self-assessment.

> **Status: beta.** Published on [atmos.tools](https://atmos.tools/certifications/atmos-certified-associate). Question ids
> are permanent (`published-ids.json`); report a problem with the link under each question on the site.

## Exam Quick Facts

Facts set on 2026-12-11 for Atmos v1.236.x, edition 2026-12.

| Field | Value |
|---|---|
| Code | `ACA-001` |
| Level | Associate |
| Atmos version tested | `v1.236.x`, fixtures pinned to `edition: "2026-12"` |
| Questions | 60 per practice exam, 4 practice exams, 15 supplementary questions |
| Time | 90 minutes |
| Pass mark | 700 / 1000 |
| Question types | Single answer (4 options); Select TWO (5 options); Select THREE (6 options) |
| Prerequisites | Terraform or OpenTofu basics, YAML, Git |

## Domain Objectives

The machine-readable version, with links to the docs, is [`certification.yaml`](certification.yaml).

| # | Domain | Weight | Objectives |
|---|---|---|---|
| 1 | Atmos concepts and project configuration | 15% | 1.1 components vs stacks; 1.2 base path and folders in `atmos.yaml`; 1.3 stack names and included paths; 1.4 finding `atmos.yaml` and CLI config imports; 1.5 the toolchain |
| 2 | Stacks: imports, inheritance and deep merge | 25% | 2.1 `import`; 2.2 deep-merge results; 2.3 `vars`, `settings`, `env`, `metadata`; 2.4 global, component-type and component sections; 2.5 `overrides`; 2.6 `locals` |
| 3 | Components | 20% | 3.1 Terraform components; 3.2 `metadata.component`; 3.3 `metadata.inherits` and abstract components; 3.4 `metadata.enabled` and `metadata.locked`; 3.5 backends; 3.6 workspaces; 3.7 component types |
| 4 | The CLI workflow | 20% | 4.1 `terraform plan`, `apply`, `deploy`; 4.2 `describe component`, `describe stacks`; 4.3 `list`; 4.4 `validate stacks`; 4.5 global flags |
| 5 | Vendoring, workflows and custom commands | 10% | 5.1 `vendor.yaml` and `vendor pull`; 5.2 `atmos workflow`; 5.3 custom commands |
| 6 | YAML functions and templates (basics) | 10% | 6.1 `!env`, `!exec`; 6.2 `!include`; 6.3 `!terraform.output` vs `!terraform.state`; 6.4 Go templates in stacks |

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

1. Read the study notes and the linked docs pages, domain by domain.
2. Take the practice exams under the time limit, one at a time.
3. Review every explanation, including the questions you answered correctly.
4. Finish with the supplementary questions.

The exams are practice exams: passing one gives no credential, and your results stay in your browser.
