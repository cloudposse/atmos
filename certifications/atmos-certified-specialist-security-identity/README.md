# Atmos Certified Specialist - Security & Identity (ACS-SEC-001)

Securing an Atmos platform: Atmos Auth across AWS, Azure, GCP, GitHub and Atmos Pro, profiles and tool credentials,
state access across accounts, secrets and stores, policies and validation, and security analysis. This is a practice
certification for self-assessment.

> **Status: draft.** Content in progress. The certification is not published yet.

## Exam Quick Facts

Facts set on 2026-12-13 for Atmos v1.236.x, edition 2026-12.

| Field | Value |
|---|---|
| Code | `ACS-SEC-001` |
| Level | Specialty |
| Atmos version tested | `v1.236.x`, fixtures pinned to `edition: "2026-12"` |
| Questions | 50 per practice exam, 4 practice exams, 15 supplementary questions |
| Time | 100 minutes |
| Pass mark | 750 / 1000 |
| Question types | Single answer (4 options); Select TWO (5 options); Select THREE (6 options) |
| Recommended | [Atmos Certified Associate](../atmos-certified-associate/) |
| Prerequisites | Daily use of Atmos; cloud identity and access management (roles, federation, OIDC); Terraform or OpenTofu state and backends |

## Domain Objectives

The machine-readable version, with links to the docs, is [`certification.yaml`](certification.yaml).

| # | Domain | Weight | Objectives |
|---|---|---|---|
| 1 | Atmos Auth: providers and identities | 30% | 1.1 auth in `atmos.yaml` and stacks; 1.2 AWS kinds and identity chains; 1.3 Azure, GCP, GitHub and Atmos Pro; 1.4 `auth login`, `whoami`, `list`, `validate`, `logout`; 1.5 `auth env`, `exec`, `shell`, `console`; 1.6 keyring, logs, required identities, user credentials; 1.7 centralized config and migration |
| 2 | Profiles and tool credentials | 10% | 2.1 profiles; 2.2 AWS credential process; 2.3 EKS, ECR, AKS, ACR and GKE credentials |
| 3 | State access and cross-account permissions | 10% | 3.1 backend access across accounts; 3.2 reading state and outputs with the right credentials; 3.3 provider roles, read vs write access |
| 4 | Secrets and stores | 15% | 4.1 `atmos secret`; 4.2 `!secret`, `secret exec`, `secret shell`; 4.3 stores and `atmos store`; 4.4 `!store`, `!store.get`; 4.5 masking |
| 5 | Policies and validation | 25% | 5.1 the policy system; 5.2 admission, approval, affected, CI and hook policies; 5.3 Terraform plan policies; 5.4 validation engines, Starlark, plugins, retries; 5.5 JSON Schema and OPA; 5.6 Terraform variables, stacks, schemas, EditorConfig |
| 6 | Security and compliance analysis, supply chain | 10% | 6.1 `atmos aws security analyze`; 6.2 `atmos aws compliance report`; 6.3 SBOM; 6.4 artifact signatures and trust policies |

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
