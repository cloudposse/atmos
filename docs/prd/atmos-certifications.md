# PRD: Atmos Certifications on atmos.tools

## Status: Accepted (2026-12-11). Phase 1 implemented (2026-12-12); phase 2 (ACA-001 to `beta`) in review; ACAP-001 (phase 3), ACS-SEC-001 and ACS-CICD-001 (phase 4) written as drafts (2026-12-12, 2026-12-13); ACS-K8S-001 (phase 5) written as a draft (2026-12-13); ACS-AI-001 (phase 5) written as a draft (2026-12-13); ACS-CFN-001 (phase 5) written as a draft (2026-12-13)

Branch: `aknysh/atmos-certs`. The 2026-12-11 authoring guide (see References) decided the lineup and the
authoring process. This PRD reviews that lineup, proposes changes to it, and defines how certifications live in this
repository and how they are published on atmos.tools.

## Overview

Atmos certifications are practice exams with study material, organized by level (Associate, Professional,
Specialty). Each certification has an exam guide (domains, weights, objectives), study notes, resource links,
four full practice exams and a set of supplementary questions. The questions are stored as one JSON question bank
per certification. The atmos.tools website reads the bank at build time and serves a practice mode and a timed
exam mode, entirely in the browser.

## Problem Statement

1. Atmos has a large surface: about 1,170 docs pages, 583 CLI command pages, 96 example projects and a release
   every week. A new user has no structured way to check what they know, or to find out what to learn next.
2. Teams adopting Atmos have no common bar for "this engineer can work in our Atmos repo" or "this engineer can
   design one".
3. Third-party practice material for infrastructure tools often leaks the answer through option length and letter
   position. In the corpus the guide measured, the correct option was the longest in 78% of single-answer questions.
   Material written for Atmos must not repeat this.
4. Questions about Atmos go stale quickly. A question bank that is not checked against real Atmos runs teaches
   behavior that is no longer true.

## Goals

1. Publish certification guides and practice exams on atmos.tools under `/certifications`.
2. Keep each certification's content in this repository, next to the code and docs it tests, so that it can be
   reviewed in pull requests and checked in CI.
3. Use a single data source per certification: the website renders the question bank. Questions are never copied
   into MDX by hand.
4. Verify scenario questions automatically against a real Atmos build, with fixtures, and report the question ids
   that a behavior change breaks.
5. Make adding a certification a repeatable checklist: new folder, metadata file, bank, fixtures, build.
6. Load question banks only on certification pages, never in the bundle of the rest of the site.

## Non-goals

- A proctored exam or an issued credential (badge, certificate, verification page). See "Credential policy".
- User accounts, server-side storage of answers, or leaderboards. Progress stays in the browser.
- Translations. The schema keeps them possible later (`questions.<locale>.json` with the same ids).
- Changes to the Atmos CLI. No `atmos` command is added. Atmos is used only to verify fixtures.

## Audience

| Audience | What they get |
|---|---|
| Atmos users (new) | Associate guide and practice exams as a structured learning path after `/learn` |
| Atmos users (experienced) | Professional and Specialty exams for design, security, CI/CD, Kubernetes and more |
| Teams and consultancies | A shared, public bar for Atmos skills, by level |
| Atmos contributors | A repeatable way to add and maintain certifications, with CI checks |

---

## 1. The certification program

### 1.1 Levels

| Level | Who | Prior knowledge |
|---|---|---|
| Associate (foundational) | Engineers who use Atmos daily on an existing project | Terraform basics, YAML, Git |
| Professional | Engineers who design and run Atmos at scale | The Associate (recommended) |
| Specialty | Engineers who own one area (security, CI/CD, Kubernetes, ...) | The Associate (recommended) |

The guide names the first level both "Foundation" (lineup table) and "Associate" (facts table). This PRD uses
"Associate" as the level name everywhere: it matches the certification name and the code `ACA`.

### 1.2 Review of the proposed lineup

The guide's lineup is sound: the three levels, Terraform in the core exams instead of a separate certification,
Security and Auth merged into one Specialty, and Atmos Pro folded into CI/CD. The review measured how much
documentation backs each area, because every certification needs about 175-280 questions with no repeats.

Docs coverage on `main` at `1e7b092118` (words in `website/docs/`, all `.md` and `.mdx` files under the listed
paths):

| Area | Pages | Words | Used by |
|---|---|---|---|
| Stacks (`stacks/`) | 38 | 56k | ACA, ACAP |
| Learn, quick start, intro | 59 | 45k | ACA |
| Design patterns | 31 | 39k | ACAP |
| YAML and template functions (`functions/`, `templates/`) | 176 | 105k | ACA, ACAP |
| Terraform commands and components | 96 | 68k | ACA, ACAP |
| `atmos.yaml` reference (`cli/configuration/`) | 101 | 109k | all |
| describe and list commands | 24 | 33k | ACA, CICD |
| Auth and profiles | 23 | 31k | SEC |
| Secrets and stores | 20 | 15k | SEC |
| Policies and validation | 21 | 20k | SEC |
| AWS security, compliance, SBOM | 5 | 2.7k | SEC |
| CI, automation, integrations, Atmos Pro | 51 | 44k | CICD |
| Steps (`steps/`), workflows, hooks | 77 | 40k | CICD |
| Toolchain | 27 | 20k | CICD |
| Git commands, containers, devcontainers, emulators | 36 | 18k | CICD |
| Kubernetes (Helm, Helmfile, Kubernetes, EKS) | 31 | 20k | K8S |
| CloudFormation | 46 | 20k | CFN |
| AI, MCP, LSP (`cli/commands/ai`, `mcp`, `ai/`, `lsp/`, config) | 36 | 44k | not covered |
| Packer, Ansible | 17 | 8k | ACA (awareness only) |

Findings and the changes this PRD proposes:

1. **Security & Identity is AWS-shaped, but Atmos Auth is multi-cloud.** The docs define identity kinds for AWS
   (`aws/assume-role`, `aws/permission-set`, `aws/iam-identity-center`, ...), Azure (`azure/oidc`,
   `azure/interactive`, `azure/pim-role`, ...), GCP (`gcp/workload-identity-federation`, `gcp/adc`, ...),
   GitHub (`github/oidc`, `github/sts`) and Atmos Pro (`atmos/pro`). Change: the Auth domain tests the provider
   and identity model across clouds, not only AWS.
2. **"Security and compliance analysis" is weighted 15% but has about 2.7k words of docs.** Across four exams that is
   about 30 questions from five pages. Change: weight 10%, and the Auth domain rises from 25% to 30%.
3. **The CI/CD Specialty under-weights the step system.** `steps/` (65 pages) is the shared step-type system of
   workflows, custom commands and hooks. Change: "Workflows, steps and custom commands" rises to 20%, the testing
   patterns move into it, and Git commands join the toolchain and environments domain. Seven domains become six.
4. **Kubernetes cluster access is EKS-only, but the docs also cover AKS and GKE.** Change: the domain becomes
   "Cluster access (EKS, AKS, GKE)". The Kubernetes domain also covers the GitOps delivery that
   `stacks/components/kubernetes.mdx` documents.
5. **The Specialty exams with the least material need smaller exams.** Kubernetes and CloudFormation have about 20k
   words each. Four 60-question exams would need about 255 non-repeating questions, which is about one question per
   80 words. Change: Specialty exam sizes depend on the material (see 1.4).
6. **CloudFormation goes last.** It has the least Atmos-specific material and the smallest audience, so it is the
   last certification of wave 3. (The review first proposed a demand gate; decision 2 replaced it with ordering.)
7. **AI and MCP are a gap.** The roadmap has two initiatives (`ai-assistant`, `mcp-integrations`), and the docs have
   about 44k words, more than Kubernetes or CloudFormation. No certification covers them. Change: a seventh
   certification in wave 3, "Atmos Certified Specialist - AI & MCP" (decision 1, 2026-12-11). This area changes
   faster than any other, so its questions are re-checked more often (section 1.6).
8. **The Professional exam does not cover upgrades through editions.** `edition` in `atmos.yaml`
   (`cli/configuration/edition.mdx`) anchors default behavior to a date. It is the documented way to upgrade Atmos
   without surprises. Change: add editions, `atmos doctor` and alternative stack formats to ACAP domains 3 and 7.
9. **Intentionally out of scope:** Packer, Ansible, Terragrunt, containers and emulators get no certification of
   their own. The Associate covers what each component type is for, and the CI/CD Specialty covers containers and
   emulators as reproducible environments.

### 1.3 The lineup (revised)

| Wave | Level | Certification | Code | Slug | Status of the proposal |
|---|---|---|---|---|---|
| 1 | Associate | Atmos Certified Associate | `ACA-001` | `atmos-certified-associate` | unchanged |
| 1 | Professional | Atmos Certified Architect - Professional | `ACAP-001` | `atmos-certified-architect-professional` | domains adjusted |
| 2 | Specialty | Atmos Certified Specialist - Security & Identity | `ACS-SEC-001` | `atmos-certified-specialist-security-identity` | re-weighted, multi-cloud |
| 2 | Specialty | Atmos Certified Specialist - CI/CD & Automation | `ACS-CICD-001` | `atmos-certified-specialist-cicd-automation` | re-scoped |
| 3 | Specialty | Atmos Certified Specialist - Kubernetes | `ACS-K8S-001` | `atmos-certified-specialist-kubernetes` | AKS and GKE added |
| 3 | Specialty | Atmos Certified Specialist - CloudFormation | `ACS-CFN-001` | `atmos-certified-specialist-cloudformation` | last in wave 3 |
| 3 | Specialty | Atmos Certified Specialist - AI & MCP | `ACS-AI-001` | `atmos-certified-specialist-ai-mcp` | new (added 2026-12-11) |

Slugs are permanent once published: they become URLs.

### 1.4 Exam facts (accepted 2026-12-11)

| Certification | Questions per exam | Time | Pass mark | Bank size (4 exams + supplementary) |
|---|---|---|---|---|
| Associate | 60 | 90 min | 700 / 1000 | 4 x 60 + 15 = 255 |
| Professional | 65 | 150 min | 750 / 1000 | 4 x 65 + 20 = 280 |
| Security & Identity, CI/CD & Automation | 50 | 100 min | 750 / 1000 | 4 x 50 + 15 = 215 |
| Kubernetes, CloudFormation, AI & MCP | 40 | 80 min | 750 / 1000 | 4 x 40 + 15 = 175 |

The score out of 1000 is `round(correct / total * 1000)`. There is no item-response scaling, so the website calls it
"score" and never "scaled score".

Every exam has 8-10 multi-select questions per 60 questions (rounded for smaller exams), as the guide requires.

### 1.5 Domains (revised)

Weights add up to 100. Objectives are listed in each certification's `README.md` and in `certification.yaml`.
Changes from the guide are in the "Change" column.

**Atmos Certified Associate (ACA-001)**

| # | Domain | Weight | Change |
|---|---|---|---|
| 1 | Atmos concepts and project configuration | 15 | + installing and pinning Atmos with the toolchain (`.tool-versions`) at awareness level |
| 2 | Stacks: imports, inheritance and deep merge | 25 | none |
| 3 | Components | 20 | none |
| 4 | The CLI workflow | 20 | none |
| 5 | Vendoring, workflows and custom commands | 10 | none |
| 6 | YAML functions and templates (basics) | 10 | none |

**Atmos Certified Architect - Professional (ACAP-001)**

| # | Domain | Weight | Change |
|---|---|---|---|
| 1 | Design patterns and stack organization | 20 | none |
| 2 | Advanced composition | 15 | none |
| 3 | Terraform with Atmos | 20 | + alternative stack formats that the tested release documents (HCL) |
| 4 | Data sharing and dependencies | 15 | none |
| 5 | Version management and vendoring at scale | 10 | none |
| 6 | Platform-wide design | 10 | objectives made concrete: identity topology, where policies run, CI topology, stores vs remote state |
| 7 | Operations, upgrades and troubleshooting | 10 | + `edition` and date-anchored defaults; `atmos doctor`; diagnostics and the profiler |

**Atmos Certified Specialist - Security & Identity (ACS-SEC-001)**

| # | Domain | Weight | Change |
|---|---|---|---|
| 1 | Atmos Auth: providers and identities (AWS, Azure, GCP, GitHub, Atmos Pro) | 30 | +5, multi-cloud |
| 2 | Profiles and tool credentials | 10 | none |
| 3 | State access and cross-account permissions | 10 | none |
| 4 | Secrets and stores | 15 | none |
| 5 | Policies and validation | 25 | none |
| 6 | Security and compliance analysis, supply chain (SBOM, artifact signatures) | 10 | -5 (thin docs); + artifact signing and trust policies |

**Atmos Certified Specialist - CI/CD & Automation (ACS-CICD-001)**

| # | Domain | Weight | Change |
|---|---|---|---|
| 1 | Change detection (`describe affected`, `list affected`, dependents, deploy order) | 20 | none |
| 2 | CI integration (`atmos ci`, summaries, plan storage, GitHub and Gitea Actions, legacy action migration) | 25 | none |
| 3 | Workflows, steps and custom commands (including testing and automation patterns) | 20 | +5, absorbs the old domain 7 |
| 4 | Hooks and lifecycle | 10 | none |
| 5 | Toolchain, Git and reproducible environments (toolchain, `atmos git`, containers, devcontainers, emulators) | 15 | +5, adds Git and emulators |
| 6 | Atmos Pro | 10 | none |

**Atmos Certified Specialist - Kubernetes (ACS-K8S-001)**

| # | Domain | Weight | Change |
|---|---|---|---|
| 1 | Kubernetes components in stacks | 20 | none |
| 2 | Helmfile with Atmos | 20 | none |
| 3 | Helm with Atmos | 20 | none |
| 4 | Kubernetes manifests and GitOps delivery | 15 | + GitOps delivery |
| 5 | Cluster access (EKS, AKS, GKE) | 15 | + AKS and GKE |
| 6 | Troubleshooting | 10 | none |

**Atmos Certified Specialist - CloudFormation (ACS-CFN-001)**: domains unchanged from the guide.

**Atmos Certified Specialist - AI & MCP (ACS-AI-001)**:

| # | Domain | Weight | Objectives (examples) |
|---|---|---|---|
| 1 | AI configuration and providers | 20 | `ai` in `atmos.yaml`; API providers vs CLI providers; instructions files |
| 2 | Using Atmos AI | 20 | `atmos ai ask / chat / exec`; the global `--ai` flag for command analysis |
| 3 | Tools, permissions and safety | 15 | which tools the AI can call; confirmation and read-only behavior; secret masking |
| 4 | Atmos as an MCP server | 20 | `atmos mcp start`; exporting the server config to AI clients |
| 5 | External MCP servers | 15 | routing to external servers (Atmos Pro, AWS); auth-wrapped tools; toolchain-aware export |
| 6 | Agent skills and the language server | 10 | installing skills; pairing MCP with skills; `atmos lsp` |

Questions in this certification test configuration and documented behavior only, never model output.

### 1.6 Version and edition policy

1. Each exam version tests one stable release line (for example `v1.236.x`). The code suffix (`-001`) is the exam
   version.
2. Each fixture pins `edition` in its `atmos.yaml`, so that answers that depend on defaults do not change when the
   edition journal changes a default. The exam guide states the release line and the edition.
3. Fixtures run against `main` every week (section 4.2). A failing fixture names a question that is out of date.
   Fixing a question in place keeps its id. When many questions change, a new exam version is created (section 5).
4. A maintainer reviews every published bank at each new Atmos minor release (decision 8), starting from the weekly
   fixture report and the release's changelog posts. The review covers what no fixture can: CLI flags, command
   names and docs-only facts. Each review is noted in the certification's progress log with the release it checked.
5. Experimental features are in scope and treated as production-ready (guide decision 2026-12-11). Every question
   about an experimental feature must have a fixture or a cited source line.

### 1.7 Credential policy

At launch the certifications are **practice only**. Passing gives no badge, certificate or verification page,
because the bank is public and there is no proctoring or identity check. The site copy must make this clear without
undercutting the material:

- The landing page says the exams are practice exams for self-assessment, and that results stay in the browser.
- The result screen shows the score and the pass mark. It never shows "You are certified".
- No "free" wording (guide rule 9), and no claim of an official credential.

The names keep "Certified" so that a later credential program can use the same slugs. Practice only is the policy
(decision 7, 2026-12-11). A credential would need identity checks, proctoring and a non-public bank, and would get a
PRD of its own.

---

## 2. Content model in the repository

### 2.1 Layout

Certifications live in a top-level `certifications/` folder. This follows the precedent of `agent-skills/`,
`examples/` and `gists/`: content at the top level, read by a website plugin with `sourceDir: '../...'`.

```text
certifications/
  README.md                                  program overview and links (for GitHub readers)
  schema/
    certification.schema.json                JSON Schema for certification.yaml
    questions.schema.json                    JSON Schema for questions.json
  atmos-certified-associate/
    certification.yaml                       machine-readable facts (the website reads this)
    README.md                                exam guide (prose, for GitHub readers and authors)
    resources.md                             resource links (rendered on the site)
    study-notes.md                           study notes (rendered on the site)
    practice-exam-01.md .. practice-exam-04.md   authoring source while the bank is new
    supplementary-questions.md
    questions.json                           the bank (generated by cert_bank.py convert)
    fixtures/
      q0001/                                 one folder per verified question id
        atmos.yaml                           pins `edition`
        stacks/...
        components/terraform/<name>/.gitkeep
        verify.yaml                          the commands and the expected values (section 4.2)
```

- `PROGRESS.md` is a working tracker. It stays in the authoring folder outside the repository (CLAUDE.md: do not
  commit todos or scratch files).
- The bank tool is in the repository at `scripts/certifications/cert_bank.py`, with its tests in
  `scripts/certifications/test_cert_bank.py` (Python 3 standard library only; usage in `scripts/README.md`). It is
  kept out of `certifications/`, because the website plugin treats every folder there as a certification.
- The authoring guide stays outside the repository (decision 5). This PRD is the record of the program; the guide is
  the maintainers' how-to for writing and checking questions, and it follows this PRD. The website does not depend
  on `cert_bank.py`: it has its own validator (section 4.1).

### 2.2 `certification.yaml`

```yaml
slug: atmos-certified-associate          # must equal the folder name
name: Atmos Certified Associate
code: ACA-001
level: associate                         # associate | professional | specialty
wave: 1
status: draft                            # draft | beta | live | retired
order: 10                                # position on the landing page
summary: Daily use of Atmos on an existing project.
atmos_version: v1.236.x                  # release line tested
edition: "2026-12"                       # edition the fixtures pin
facts_date: 2026-12-11
exam:
  questions: 60
  minutes: 90
  pass_mark: 700
  practice_exams: 4
  supplementary: 15
prerequisites:
  - Terraform basics
  - YAML and Git
recommended: []                          # slugs, for example [atmos-certified-associate]
successor: null                          # slug of the replacement when retired
domains:
  - id: 1
    name: Atmos concepts and project configuration
    weight: 15
    objectives:
      - id: "1.1"
        text: Explain how Atmos separates components from stacks.
        docs: [/learn/concepts-overview]
      - id: "1.2"
        text: Configure base paths and stack name templates in atmos.yaml.
        docs: [/cli/configuration/stacks]
  # ...
```

Rules, enforced by the validator:

- Domain weights add up to 100. Objective ids are unique and start with their domain id.
- Every `docs` link is a site route that exists in the build (checked by the Docusaurus broken-link checker, because
  the pages render them as links).
- `status: retired` requires `successor` or an explicit `successor: none`.

### 2.3 `questions.json`

The guide's schema stays, with additive fields. Old readers ignore the new fields.

```json
{
  "id": 17,
  "question": "A stack manifest imports `catalog/vpc/defaults`, ...",
  "options": ["A. ...", "B. ...", "C. ...", "D. ..."],
  "correctAnswers": ["C"],
  "multiSelect": false,
  "explanation": "Atmos deep-merges the imports first, ...",
  "source": "Practice Exam 01",
  "domain": 2,
  "objective": "2.3",
  "fixture": "q0017"
}
```

| Field | Status | Rule |
|---|---|---|
| `id`, `question`, `options`, `correctAnswers`, `multiSelect`, `explanation`, `source` | existing | as in the guide, section 5.4 |
| `domain` | new, required | a domain id from `certification.yaml` |
| `objective` | new, required | an objective id under that domain |
| `fixture` | new, optional | the folder under `fixtures/` that verifies this question |

Why `domain` is required: the guide asks for a score per domain in exam mode (section 9), and the original schema has
no field to compute it from.

Authoring change in `cert_bank.py`: each question block carries an HTML comment on the line after its heading, which
is invisible in rendered markdown:

```markdown
### Question 17
<!-- objective: 2.3 fixture: q0017 -->
```

`convert` writes `domain` (the part before the dot), `objective` and `fixture`. `export` writes the comment back and
checks the round trip. Other HTML comment lines in the question part (such as `<!-- VERIFY: reason -->`) never reach
the question text; `check` lists the VERIFY markers. When the folder has a `certification.yaml` (implemented
2026-12-11):

- `check` and `convert` fail (ERROR) on a question without an objective tag, an objective that `certification.yaml`
  does not define, a fixture tag that is not `q` plus the question's 4-digit id, a missing `fixtures/<fixture>/`
  folder or `verify.yaml`, a `verify.yaml` whose `question:` is another id, domain weights that do not add up to
  100, and a `slug` that does not match the folder name.
- `--exam` and `--supp` default to `exam.questions` and `exam.supplementary`.
- `check --strict` also fails (TARGET) a practice exam whose count for a domain is more than one question away from
  its weight, and objectives that no practice exam covers once all practice exams exist.
- Without a `certification.yaml`, untagged questions are only a warning.

### 2.4 Lifecycle

| Status | Production site | Preview builds | Meaning |
|---|---|---|---|
| `draft` | hidden | shown with a "Draft" banner | content in progress, ids may change |
| `beta` | shown with a "Beta" badge | shown | published, ids permanent, feedback welcome |
| `live` | shown | shown | published, ids permanent |
| `retired` | shown with a notice and a link to `successor` | shown | kept, never deleted; URLs keep working |

Preview builds set `ATMOS_SHOW_DRAFT_CERTIFICATIONS=true` in `website-preview-build.yml`. Local
`npm run start` shows drafts as well.

From `beta` onward, `questions.json` is the source of truth. Fixes edit the JSON in place and regenerate the markdown
with `cert_bank.py export` (guide, section 10).

---

## 3. Website integration

### 3.1 Routes

| Route | Content |
|---|---|
| `/certifications` | Landing page: what the program is, levels, a card per certification (level, code, status, size, time), the practice-only notice |
| `/certifications/<slug>` | Exam guide: facts table, domains and weights, objectives with docs links, prerequisites, how to prepare, start buttons |
| `/certifications/<slug>/study-notes` | Study notes (rendered markdown) |
| `/certifications/<slug>/resources` | Resource links (rendered markdown) |
| `/certifications/<slug>/practice` | Practice mode |
| `/certifications/<slug>/exam/<n>` | Exam mode for practice exam `n` (1-4) |

A retired exam version keeps its routes. A renamed or moved route gets an entry in the
`@docusaurus/plugin-client-redirects` list in `docusaurus.config.js`.

### 3.2 The `certifications` plugin

A local Docusaurus plugin, `website/plugins/certifications/`, modeled on `website/plugins/file-browser/`. It is
registered in `docusaurus.config.js` with `sourceDir: '../certifications'` and `routeBasePath: '/certifications'`.

- `loadContent()`: reads every `certifications/*/certification.yaml` with the `yaml` package (already a website
  dependency), its `questions.json`, `study-notes.md` and `resources.md`. It drops `draft` certifications unless
  drafts are enabled. It runs the validator (section 4.1) and fails the build on any error, naming the file and the
  question id.
- `contentLoaded()`:
  - `setGlobalData()` holds only summaries (slug, name, code, level, status, exam facts, domain names). The landing
    page and any "Certifications" card elsewhere on the site use it. It never holds questions.
  - `createData()` writes one JSON module per certification (facts, domains, objectives, study notes, resources) and
    one per bank (questions). `addRoute()` passes these as `modules` only to that certification's routes. A bank is
    therefore a separate chunk that loads only on the practice and exam routes, which meets the guide's bundle rule.
- `getPathsToWatch()`: `certifications/**`, so that `npm run start` reloads on edits.

Why a custom plugin and not a second `plugin-content-docs` instance: a docs instance would render the study notes,
but practice and exam routes under the same base path would compete with the docs instance's catch-all route, and
the exam pages need data that the docs plugin does not load. The file-browser plugin already proves the custom
pattern, including markdown rendering with `react-markdown`, `remark-gfm` and `@theme/CodeBlock`
(`src/components/FileBrowser/FileViewer.tsx`).

### 3.3 Components

New folder `website/src/components/Certifications/`. TypeScript and CSS modules, following the existing components.
The logic lives in plain `.mjs` modules so that `node --test` can test it without a browser.

| File | Purpose |
|---|---|
| `LandingPage.tsx` | The `/certifications` page, grouped by level |
| `CertificationCard.tsx` | A card: name, code, level, status badge, size, time |
| `GuidePage.tsx` | The exam guide page |
| `MarkdownPage.tsx` | Study notes and resources, with `markdown-links.mjs`-style rewriting of links to `/` routes |
| `PracticePage.tsx` | Practice mode |
| `ExamPage.tsx` | Exam mode |
| `QuestionView.tsx` | Question text, options (radio or checkbox), explanation |
| `RichText.tsx` | Renders question, option and explanation markdown (`react-markdown` + `remark-gfm`, code through `@theme/CodeBlock`, raw HTML disabled) |
| `ResultsView.tsx` | Score, pass or fail against the pass mark, per-domain bars, review list |
| `Timer.tsx` | Countdown for exam mode |
| `grading.mjs` | Grading rules (below) |
| `scoring.mjs` | Score out of 1000, per-domain results, pass or fail |
| `storage.mjs` | localStorage access, versioned keys, reset |
| `analytics.mjs` | Builds the anonymous events below and sends them through `window.posthog` when it exists |
| `shuffle.mjs` | Optional option shuffling with a letter map |
| `*.test.mjs` | `node --test` suites, added to the `prebuild` script in `website/package.json` |

### 3.4 Behavior

**Grading** (`grading.mjs`), from guide section 5.4:

- Single answer: grade on the first selection.
- Multi-select: show "Select N" (N = `correctAnswers.length`). Grade only when exactly N options are selected,
  comparing sorted sets. Never grade on the first click.

**Practice mode**

- One question at a time. After grading, show whether the answer is right, mark the correct options, and show the
  explanation.
- Filters: by domain, by source (Practice Exam 01-04, Supplementary), and "only unanswered" or "only missed".
- Optional "shuffle options". This is safe because explanations name options by content, never by letter (guide
  section 6.3). The shuffle maps the displayed letters back to `correctAnswers`.
- Progress is saved after each answer.

**Exam mode**

- Uses exactly the questions of one practice exam (`source`), in order. Options are not shuffled, so that the
  markdown and the page match.
- A countdown with the exam time. At zero, the exam is submitted. The user can flag questions, go back, and see a
  review grid of answered, unanswered and flagged questions before submitting.
- No explanations until the exam is submitted.
- Results: score out of 1000, the pass mark, pass or fail, the score per domain (bars, with the domain weights), and
  a review of every question with its explanation. Weak domains link to their objectives' docs pages.
- An in-progress exam survives a page reload (answers and the remaining time are stored).

**Storage and privacy** (`storage.mjs`)

- localStorage only, keyed by `atmos-certifications:v1:<slug>`. It stores answers by question id, flags and exam
  attempts (date, score, per-domain results). Question ids are permanent, so stored progress stays valid when a
  question is fixed in place.
- Code that reads storage runs in `useEffect` or `BrowserOnly`, never during server-side rendering.
- "Reset progress" on each certification page.
- Answers and progress are never sent to a server.

**Analytics** (`analytics.mjs`, decision 6)

The site already loads PostHog through the `posthog-docusaurus` plugin (`docusaurus.config.js`), which records page
views. The certification pages add a few anonymous custom events through `window.posthog.capture()`:

| Event | Properties |
|---|---|
| `certification_exam_started` | `slug`, `code`, `exam` (1-4) |
| `certification_exam_completed` | `slug`, `code`, `exam`, `score_band` (0-499, 500-599, 600-699, 700-799, 800-899, 900-1000), `passed`, `timed_out`, `weak_domains` (domain ids under 70%) |
| `certification_practice_session` | `slug`, `code`, `answered_count_band` (1-9, 10-49, 50+), sent once per page visit when the user leaves |

- Never sent: answers, selected options, question ids, exact scores, time per question, or anything typed by the
  user. Score bands and count bands keep single attempts from being identifiable.
- The calls are no-ops when PostHog is not loaded (local builds, blockers, a user who opted out), and they never
  throw. `analytics.test.mjs` asserts that no event carries a field outside the lists above.
- The events show which certifications are used and which domains people fail most, so fixes and study notes can
  be prioritized.

**Accessibility and mobile**

- Options are a native radio group (single answer) or checkbox group (multi-select) with labels. Keyboard: arrow
  keys and Space, plus `1`-`6` to pick an option and `Enter` to submit or continue.
- Right and wrong are shown with an icon and text, never with color alone. Colors come from the theme variables
  (light and dark).
- The timer is announced with `aria-live="polite"` at 10, 5 and 1 minutes, not every second.
- Code blocks scroll horizontally. Questions follow the guide's 15-line limit for code.

### 3.5 Discovery and navigation

- Footer: a "Certifications" link in the "Learn" column of `website/src/theme/Footer/links.ts`. The navbar stays as
  it is: secondary links were moved to the footer on purpose.
- `/learn/next-steps`: a card that points to the Associate after the learning path.
- Exam guide objectives link to docs pages, and each docs page that a certification covers can link back with a
  small "Covered in" note. This is optional, and only after the Associate goes live.
- Launch: an entry in `website/src/data/announcements.js` and a changelog post (section 6).

### 3.6 Search, LLM files and social cards

- Landing, exam guide, study notes and resource pages are in the sitemap, so the Algolia crawler (which starts from
  `sitemap.xml`) indexes them.
- Practice and exam pages render questions only on the client, so the crawler sees no answers. They carry
  `<meta name="robots" content="noindex">` to keep thin pages out of search.
- `llms.txt` and `llms-full.txt` are generated from `docs/` and the blog only, so banks never enter them. No change
  is needed.
- The `social-cards` plugin generates a card per page from the title and the description. Each route sets both.

### 3.7 Copy rules for certification pages

From the guide and the user's site rules: ASCII punctuation only (no em or en dashes, curly quotes, ellipsis
characters or Unicode arrows), no "free" claims, no "you are certified" wording, and English only.

---

## 4. Verification and CI

### 4.1 Bank validation in the website build

`website/plugins/certifications/validate.mjs` runs inside `loadContent()` and is unit-tested with `node --test`
(added to `prebuild`). It checks structure, not the guide's quality targets, which stay with `cert_bank.py check`.

| Check | Error when |
|---|---|
| Schema | `certification.yaml` or `questions.json` does not match its JSON Schema in `certifications/schema/` |
| Ids | ids are not unique, or an id is outside its source's range (practice exam K holds `(K - 1) * N + 1 .. K * N`, supplementary questions start after the last practice exam), so a partly written draft keeps its final ids; for `beta` and `live`, an id from the previous published bank is missing (ids are never deleted) |
| Answers | a letter in `correctAnswers` has no option; `multiSelect` does not match the answer count; the option count is not 4, 5 or 6 for 1, 2 or 3 answers |
| Domains | `domain` or `objective` is not defined in `certification.yaml` |
| Counts | a source has a different question count than `exam.questions`, or the supplementary count is outside 15-25 |
| Punctuation | a question, option or explanation contains a banned character (the guide's list) |
| Fixtures | `fixture` names a folder that does not exist |

"Ids are never deleted" is checked against a committed `certifications/<slug>/published-ids.json`, which is written
when a bank moves to `beta` and only ever grows.

### 4.2 Fixture verification against a real Atmos build

Each fixture folder has a `verify.yaml`:

```yaml
question: 17
checks:
  - args: [describe, component, vpc, -s, dev, --format, json]
    query: .vars.nat_gateway_enabled     # a JSON path into the command output
    equals: false
  - args: [validate, stacks]
    exit_code: 0
```

A Go test, `tests/certifications_test.go`, finds every `certifications/*/fixtures/*/verify.yaml`, runs the Atmos
binary that the `tests/` harness builds with `--chdir` set to the fixture, and compares the results. A failure message
names the certification, the question id and the check. The test:

- uses `filepath.Join` and no shell, so it runs on Linux, macOS and Windows;
- never runs commands that touch cloud accounts. `verify.yaml` allows only `describe`, `list`, `validate`, `vendor`
  (with local sources), `auth validate`, `profile list`, `profile show`, `helm values`, `kubernetes render`,
  `kubernetes validate` (without `--server`), `mcp list`, `ai skill list`, `aws cloudformation render`,
  `aws cloudformation fmt`, `aws cloudformation validate|plan|diff|apply|deploy|delete` only with `--dry-run` (and
  never with `--affected`), and help (`--help`, `-h`, `--help=<value>`, but not after `--`), never with the global
  `--ai` or `--skill` flags (they call an AI provider), and the test rejects anything else (the subcommands only read
  the project configuration, the embedded skill catalog, or render from local files; CloudFormation `render` and
  `fmt` skip authentication and create no AWS client, and `--dry-run` returns before authentication, hooks and the
  client);
- sets `ATMOS_TELEMETRY_ENABLED=false`, isolates `HOME` and XDG paths like the existing CLI tests, drops cloud
  credential variables (`AWS_*`, `AZURE_*`, `ARM_*`, `GOOGLE_*`, `CLOUDSDK_*`) and sets `AWS_EC2_METADATA_DISABLED=true`,
  so a fixture that evaluates a cloud YAML function cannot authenticate or reach the instance metadata service.

It runs in two places:

1. **On pull requests that change `certifications/**`**: a required job, so that a new or fixed question cannot merge
   with a wrong answer.
2. **Weekly against `main`** (a scheduled workflow, `certifications-fixtures.yml`): a non-blocking job that reports
   drift. Failures open nothing automatically. The maintainer decides between fixing the question in place and
   starting a new exam version.

Code changes elsewhere in Atmos are not blocked by certification fixtures. An exam tests a pinned release line, so
`main` moving ahead of it is expected. The weekly job is the signal.

### 4.3 What remains manual

The validators do not judge whether a question is correct, clear, current and in scope. The guide's manual review
stays mandatory: at least 10 questions per practice exam, and every question an author marked `<!-- VERIFY -->`.

---

## 5. Adding a certification (checklist)

1. **Design** (guide step 0): create `certifications/<slug>/certification.yaml` with `status: draft`, the facts and the
   domains with objectives and docs links. Write `README.md`.
2. **Write** (guide step 1): `resources.md`, `study-notes.md`, the four practice exams and the supplementary questions.
   Tag every question with `<!-- objective: X.Y -->`.
3. **Check and convert** (guide step 2): `cert_bank.py check --strict`, then `convert` to `questions.json`.
4. **Verify** (guide step 3): add `fixtures/q<id>/` with `verify.yaml` for every "predict the result" and "pick the
   manifest" question. Run the fixture test locally (`go test ./tests -run TestCertificationFixtures`).
5. **Preview**: `cd website && npm run build`. Open the preview deployment of the PR, where drafts are shown. Take a
   practice exam end to end.
6. **Publish**: set `status: beta` (or `live`), commit `published-ids.json`, and add the redirects for any moved
   routes.
7. **Announce** (first certification of a wave): a changelog post and a roadmap milestone (section 6).

A new exam version (for example `ACA-002`) is a new folder, `atmos-certified-associate-002`, with its own slug. The
old one becomes `retired` with `successor` set when the new one goes `live`. The guide suggests a `v002/` subfolder
as an alternative; a new folder keeps one bank per folder and keeps the plugin simple.

## 6. Pull requests, labels and announcements

- Certification content and website changes do not change the Atmos binary, so these PRs use the `no-release`
  label (pull-request skill). The fixture test is test-only Go code and does not change that.
- `no-release` PRs do not require a changelog post or a roadmap change, but the launch of wave 1 gets both, because
  it is a user-visible program:
  - a changelog post `website/blog/YYYY-MM-DD-atmos-certifications.mdx` (changelog skill: problem-first intro, no
    "free" wording, links to `/certifications`);
  - a milestone in the `docs` initiative of `website/src/data/roadmap.js` (roadmap skill). `featured[]` is not
    touched unless the user asks.
- Every PR builds the website (`cd website && npm run build`) with no broken links.

## 7. Phased rollout

| Phase | Scope | Exit criteria |
|---|---|---|
| 0 | This PRD; decisions on the open items | decisions recorded |
| 1 | Infrastructure: `certifications/` with the schemas, the plugin, the components, the validator, the fixture test and workflow, CI in `.github/workflows/certifications.yml` (the `cert_bank.py` tests, `cert_bank.py check` on every bank, and the fixture test; on changes to the banks and weekly), and a 10-question sample certification (`status: draft`) | website build green; draft hidden in production and shown in the preview; `node --test` and `go test` suites green |
| 2 | ACA-001 content (guide steps 0-3), `beta` then `live`; landing page, footer link, announcement, changelog post, roadmap milestone | `check --strict` green; every scenario question has a fixture; manual sample reviewed |
| 3 | ACAP-001 | same |
| 4 | Wave 2: SEC and CI/CD | same |
| 5 | Wave 3: Kubernetes, then AI & MCP, then CloudFormation | same |

The sample certification in phase 1 is removed (or turned into the start of ACA-001) before phase 2 ships.

## 8. Testing

| Layer | Tests |
|---|---|
| Grading and scoring | `grading.test.mjs`: single answer; multi-select graded only at N selections; sorted-set comparison. `scoring.test.mjs`: rounding to 1000, per-domain results, the pass mark boundary (699, 700) |
| Analytics | `analytics.test.mjs`: events carry only the allowed fields; score bands at their edges (699, 700); no-op without `window.posthog` |
| Storage | `storage.test.mjs`: versioned keys, reset, corrupted JSON ignored without throwing, a fixed question keeping its stored answer |
| Shuffle | `shuffle.test.mjs`: the letter map round-trips; a deterministic seed for the tests |
| Validator | `validate.test.mjs`: one failing fixture per check in 4.1, plus one valid bank; a deleted published id fails |
| Plugin | `index.test.mjs`: drafts hidden by default and shown with the env var; routes created per certification; global data holds no questions |
| Bank tool | `scripts/certifications/test_cert_bank.py` (9 tests): tags converted and stripped from the text, export round trip, fixture id and folder errors, undefined and malformed tags, untagged banks without `certification.yaml`, `certification.yaml` errors, counts from the YAML, and per-domain and coverage targets that fail only with `--strict` |
| Fixtures | `tests/certifications_test.go`: a passing fixture, a failing fixture with a clear message, and a disallowed command that is rejected |
| Website build | `npm run build`: no broken links; certification pages render |

## 9. Risks

| Risk | Mitigation |
|---|---|
| Questions go stale as Atmos changes every week | pinned release line and edition; weekly fixture run against `main`; in-place fixes keep ids |
| Answers are public (the bank ships to the browser and sits in the repository) | practice-only positioning; no credential claims (1.7) |
| A bank grows the site's JavaScript | banks load as per-route data modules only (3.2) |
| Thin docs lead to repetitive or trivia questions | smaller Specialty exams (1.4); weights moved away from thin areas (1.2) |
| AI and MCP change faster than one release line | fixtures for every scenario question; the weekly run flags drift first here; its exam version may move more often |
| Authors write the answer into the longest option | `cert_bank.py check --strict` targets (guide, section 6) |
| The authoring guide is private, so outside contributors do not see the writing rules | the rules that matter for correctness are enforced in the repository: `cert_bank.py check --strict`, the website validator and the fixture test |

## 10. Decisions

Record each decision here with its date.

1. **AI & MCP Specialty (ACS-AI-001): DECIDED 2026-12-11.** Added to wave 3, after Kubernetes. The lineup has seven
   certifications.
2. **CloudFormation demand gate: DECIDED 2026-12-11.** All seven certifications are created and tested. The demand
   gate is dropped, and CloudFormation is the last certification of wave 3.
3. **Exam facts: ACCEPTED 2026-12-11** as proposed in 1.4. Revisit per certification during its step 0 if the docs
   coverage turns out different.
4. **The revised domains: ACCEPTED 2026-12-11** as proposed in 1.5. Objectives are finalized per certification in
   its step 0, mapped to docs pages.
5. **The authoring tools: DECIDED 2026-12-11.** The authoring guide stays outside the repository; this PRD is the
   record, and the guide was updated the same day to match it. `cert_bank.py` moved into the repository the same day
   (`scripts/certifications/`, revised decision), because the certification work uses it for the whole project. It
   has the objective-tag support from section 2.3 and a unit test suite.
6. **Analytics: DECIDED 2026-12-11.** Anonymous aggregate events through the site's existing PostHog integration:
   exam started, exam completed with a score band, practice usage. Never answers or question choices (section 3.4).
7. **Credential: DECIDED 2026-12-11.** Practice only. No badge, certificate or verification page (section 1.7).
8. **The re-check policy: DECIDED 2026-12-11.** The weekly fixture run (section 4.2) plus a maintainer review of every
   published bank at each new Atmos minor release (section 1.6).

All open decisions are closed. New decisions are added here with their date.

## References

- Authoring guide (outside the repository): `atmos-certifications-guide.md`, written 2026-12-11.
- Bank tool: `scripts/certifications/cert_bank.py` and `test_cert_bank.py`.
- Website plugin precedent: `website/plugins/file-browser/` (examples, gists, agent skills).
- Markdown rendering precedent: `website/src/components/FileBrowser/FileViewer.tsx`.
- Footer links: `website/src/theme/Footer/links.ts`.
- Learning path: `website/docs/learn/`.
- Editions: `website/docs/cli/configuration/edition.mdx`, `docs/prd/editions.md`.
- CLI test harness: `tests/cli_test.go`, `tests/test-cases/`.
- Website CI: `.github/workflows/website-preview-build.yml`, `website-deploy-prod.yml`.
- Skills: `pull-request`, `changelog`, `roadmap` (`.claude/skills/`).
