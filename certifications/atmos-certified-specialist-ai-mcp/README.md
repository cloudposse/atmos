# Atmos Certified Specialist - AI & MCP (ACS-AI-001)

Using AI with Atmos: the `ai` section and its providers, `atmos ai ask`, `chat` and `exec`, the `--ai` command
analysis, tools and permissions, Atmos as an MCP server, external MCP servers, agent skills and the language server.
This is a practice certification for self-assessment.

> **Status: draft.** Content in progress. The certification is not published yet.

## Exam Quick Facts

Facts set on 2026-12-13 for Atmos v1.236.x, edition 2026-12.

| Field | Value |
|---|---|
| Code | `ACS-AI-001` |
| Level | Specialty |
| Atmos version tested | `v1.236.x`, fixtures pinned to `edition: "2026-12"` |
| Questions | 40 per practice exam, 4 practice exams, 15 supplementary questions |
| Time | 80 minutes |
| Pass mark | 750 / 1000 |
| Question types | Single answer (4 options); Select TWO (5 options); Select THREE (6 options) |
| Recommended | [Atmos Certified Associate](../atmos-certified-associate/) |
| Prerequisites | Daily use of Atmos; basic use of an AI assistant or AI coding tool; what the Model Context Protocol (MCP) is |

## Domain Objectives

The machine-readable version, with links to the docs, is [`certification.yaml`](certification.yaml).

| # | Domain | Weight | Objectives |
|---|---|---|---|
| 1 | AI configuration and providers | 20% | 1.1 the `ai` section of `atmos.yaml`; 1.2 API providers and CLI providers; 1.3 instructions files; 1.4 sessions |
| 2 | Using Atmos AI | 20% | 2.1 `atmos ai ask`; 2.2 `atmos ai chat`; 2.3 `atmos ai exec` in scripts and CI; 2.4 the global `--ai` and `--skill` flags; 2.5 AI and MCP from automation |
| 3 | Tools, permissions and safety | 15% | 3.1 the tools the AI can call; 3.2 permission modes, allow and block lists, confirmation; 3.3 data sent to providers and secret masking |
| 4 | Atmos as an MCP server | 20% | 4.1 `atmos mcp start` and transports; 4.2 exposed tools and access control; 4.3 connecting AI clients and editors; 4.4 troubleshooting |
| 5 | External MCP servers | 15% | 5.1 `mcp.servers` and presets; 5.2 the `atmos mcp` management commands; 5.3 Atmos Auth, toolchain, routing and export |
| 6 | Agent skills and the language server | 10% | 6.1 agent skills, alone and with MCP; 6.2 `atmos lsp` |

The questions test configuration and documented behavior, never what a model answers.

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
