# Atmos Certified Architect - Professional (ACAP-001)

Designing and running Atmos at scale with Terraform: stack organization and design patterns, advanced composition,
state and dependencies, versioning and vendoring, platform-wide design, and safe upgrades. This is a practice
certification for self-assessment.

> **Status: draft.** Content in progress. The certification is not published yet.

## Exam Quick Facts

Facts set on 2026-12-12 for Atmos v1.236.x, edition 2026-12.

| Field | Value |
|---|---|
| Code | `ACAP-001` |
| Level | Professional |
| Atmos version tested | `v1.236.x`, fixtures pinned to `edition: "2026-12"` |
| Questions | 65 per practice exam, 4 practice exams, 20 supplementary questions |
| Time | 150 minutes |
| Pass mark | 750 / 1000 |
| Question types | Single answer (4 options); Select TWO (5 options); Select THREE (6 options) |
| Recommended | [Atmos Certified Associate](../atmos-certified-associate/) |
| Prerequisites | Daily use of Atmos; Terraform or OpenTofu in production; Git-based delivery and CI concepts |

## Domain Objectives

The machine-readable version, with links to the docs, is [`certification.yaml`](certification.yaml).

| # | Domain | Weight | Objectives |
|---|---|---|---|
| 1 | Design patterns and stack organization | 20% | 1.1 component catalog, mixins, archetypes; 1.2 stack organization (layered, hierarchy, multi-region, multi-cloud); 1.3 defaults pattern and naming; 1.4 inline vs catalog, partial configuration; 1.5 multiple component instances; 1.6 anti-patterns |
| 2 | Advanced composition | 15% | 2.1 multiple inheritance order; 2.2 abstract components and inheritance chains; 2.3 `overrides` scope; 2.4 conditional and templated imports; 2.5 `locals`; 2.6 `generate` |
| 3 | Terraform with Atmos | 20% | 3.1 backends at scale; 3.2 backend provisioning; 3.3 workspaces and state keys; 3.4 providers in stacks; 3.5 `atmos terraform migrate`; 3.6 varfiles, planfiles, `deploy`, `clean`; 3.7 HCL stacks |
| 4 | Data sharing and dependencies | 15% | 4.1 `!terraform.state` vs `!terraform.output` vs remote state; 4.2 stores and `!store`; 4.3 component dependencies; 4.4 `describe dependents`, `list dependencies` |
| 5 | Version management and vendoring at scale | 10% | 5.1 versioning strategies; 5.2 vendor manifests; 5.3 pinning, upgrades and verification |
| 6 | Platform-wide design | 10% | 6.1 identity topology; 6.2 where validation and policies run; 6.3 CI topology; 6.4 stores vs remote state |
| 7 | Operations, upgrades and troubleshooting | 10% | 7.1 migrating to Atmos; 7.2 editions and version constraints; 7.3 `atmos doctor`; 7.4 debugging, diagnostics and the profiler |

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
