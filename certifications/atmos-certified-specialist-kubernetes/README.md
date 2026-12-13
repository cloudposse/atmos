# Atmos Certified Specialist - Kubernetes (ACS-K8S-001)

Delivering Kubernetes workloads with Atmos: the `helmfile`, `helm` and `kubernetes` component types, Helmfile and
native Helm, raw manifests and GitOps delivery, cluster access on EKS, AKS and GKE, and troubleshooting. This is a
practice certification for self-assessment.

> **Status: draft.** Content in progress. The certification is not published yet.

## Exam Quick Facts

Facts set on 2026-12-13 for Atmos v1.236.x, edition 2026-12.

| Field | Value |
|---|---|
| Code | `ACS-K8S-001` |
| Level | Specialty |
| Atmos version tested | `v1.236.x`, fixtures pinned to `edition: "2026-12"` |
| Questions | 40 per practice exam, 4 practice exams, 15 supplementary questions |
| Time | 80 minutes |
| Pass mark | 750 / 1000 |
| Question types | Single answer (4 options); Select TWO (5 options); Select THREE (6 options) |
| Recommended | [Atmos Certified Associate](../atmos-certified-associate/) |
| Prerequisites | Daily use of Atmos; Kubernetes basics (namespaces, manifests, kubeconfig); Helm charts and values, or Helmfile |

## Domain Objectives

The machine-readable version, with links to the docs, is [`certification.yaml`](certification.yaml).

| # | Domain | Weight | Objectives |
|---|---|---|---|
| 1 | Kubernetes components in stacks | 20% | 1.1 choosing `helmfile`, `helm` or `kubernetes`; 1.2 the component types in `atmos.yaml`; 1.3 sections, defaults and inheritance in stacks; 1.4 bulk and CI runs |
| 2 | Helmfile with Atmos | 20% | 2.1 `atmos helmfile` commands; 2.2 varfiles, values and environment variables; 2.3 EKS integration; 2.4 `atmos helmfile source`; 2.5 secrets, Terraform outputs and practices |
| 3 | Helm with Atmos | 20% | 3.1 the native Helm lifecycle; 3.2 chart sources and repositories; 3.3 values resolution; 3.4 release lifecycle, provision targets and plugins |
| 4 | Kubernetes manifests and GitOps delivery | 15% | 4.1 `atmos kubernetes` commands; 4.2 manifest paths, providers and render output; 4.3 GitOps delivery |
| 5 | Cluster access (EKS, AKS, GKE) | 15% | 5.1 EKS; 5.2 AKS; 5.3 GKE; 5.4 Atmos Auth integrations for clusters |
| 6 | Troubleshooting | 10% | 6.1 inspecting rendered values and manifests; 6.2 common errors |

Native Helm (`atmos helm`) and native Kubernetes (`atmos kubernetes`) are marked experimental in this Atmos version.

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
