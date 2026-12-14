# Atmos Certified Specialist - CloudFormation (ACS-CFN-001)

Delivering AWS CloudFormation with Atmos: CloudFormation components and their stack sections, the deploy lifecycle
with change sets, outputs and data sharing, StackSets across accounts and regions, operations, the backend and
template sources. This is a practice certification for self-assessment.

> **Status: draft.** Content in progress. The certification is not published yet.

## Exam Quick Facts

Facts set on 2026-12-13 for Atmos v1.236.x, edition 2026-12.

| Field | Value |
|---|---|
| Code | `ACS-CFN-001` |
| Level | Specialty |
| Atmos version tested | `v1.236.x`, fixtures pinned to `edition: "2026-12"` |
| Questions | 40 per practice exam, 4 practice exams, 15 supplementary questions |
| Time | 80 minutes |
| Pass mark | 750 / 1000 |
| Question types | Single answer (4 options); Select TWO (5 options); Select THREE (6 options) |
| Recommended | [Atmos Certified Associate](../atmos-certified-associate/) |
| Prerequisites | Daily use of Atmos; AWS CloudFormation basics (templates, parameters, stacks, change sets); AWS accounts, regions and IAM roles |

## Domain Objectives

The machine-readable version, with links to the docs, is [`certification.yaml`](certification.yaml).

| # | Domain | Weight | Objectives |
|---|---|---|---|
| 1 | CloudFormation components and stack configuration | 20% | 1.1 the component type; 1.2 template, parameters, tags, capabilities and timeouts; 1.3 template files, inline templates and templating; 1.4 Auth, hooks and asset packaging |
| 2 | The deploy lifecycle | 25% | 2.1 `render`, `validate`, `fmt`; 2.2 `plan`, `diff` and change sets; 2.3 `apply`, `deploy`, `delete`; 2.4 many stacks, CI and retries |
| 3 | Outputs and data sharing | 15% | 3.1 `atmos aws cloudformation output`; 3.2 `!aws.cloudformation.output` and templates; 3.3 `list` and `tree` |
| 4 | StackSets and multi-account | 15% | 4.1 the `stackset` commands; 4.2 StackSet delivery targets and target authentication |
| 5 | Operations | 15% | 5.1 drift; 5.2 `logs` and `watch`; 5.3 deployed templates, stack policies, timeouts and retries |
| 6 | Backend and sources | 10% | 6.1 the CloudFormation backend; 6.2 template sources and S3 delivery targets |

CloudFormation components (`atmos aws cloudformation`) are marked experimental in this Atmos version.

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
