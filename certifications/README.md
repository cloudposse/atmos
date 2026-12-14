# Atmos Certifications

Practice certifications for Atmos, published on [atmos.tools/certifications](https://atmos.tools/certifications).
Each folder here is one certification. The program, the content model and the website design are described in
[`docs/prd/atmos-certifications.md`](../docs/prd/atmos-certifications.md).

| Folder | Certification | Code | Status |
|---|---|---|---|
| [`atmos-certified-associate`](atmos-certified-associate/) | Atmos Certified Associate | `ACA-001` | beta |
| [`atmos-certified-architect-professional`](atmos-certified-architect-professional/) | Atmos Certified Architect - Professional | `ACAP-001` | draft |
| [`atmos-certified-specialist-security-identity`](atmos-certified-specialist-security-identity/) | Atmos Certified Specialist - Security & Identity | `ACS-SEC-001` | draft |
| [`atmos-certified-specialist-cicd-automation`](atmos-certified-specialist-cicd-automation/) | Atmos Certified Specialist - CI/CD & Automation | `ACS-CICD-001` | draft |
| [`atmos-certified-specialist-kubernetes`](atmos-certified-specialist-kubernetes/) | Atmos Certified Specialist - Kubernetes | `ACS-K8S-001` | draft |
| [`atmos-certified-specialist-ai-mcp`](atmos-certified-specialist-ai-mcp/) | Atmos Certified Specialist - AI & MCP | `ACS-AI-001` | draft |
| [`atmos-certified-specialist-cloudformation`](atmos-certified-specialist-cloudformation/) | Atmos Certified Specialist - CloudFormation | `ACS-CFN-001` | draft |

## Layout of a certification

```text
<slug>/
  certification.yaml           facts, domains and objectives (the website reads this)
  README.md                    exam guide
  resources.md                 docs pages per domain (rendered on the site)
  study-notes.md               study notes (rendered on the site)
  practice-exam-01.md .. 04    authoring source of the questions
  supplementary-questions.md
  questions.json               the question bank (generated)
  fixtures/q<id>/              Atmos projects that verify scenario questions
    atmos.yaml                 pins `edition`
    verify.yaml                commands and expected values
```

`schema/` holds the JSON Schemas for `certification.yaml` and `questions.json`.

## Tools and checks

```bash
# Check and convert a bank (Python 3 standard library only).
python3 -I scripts/certifications/cert_bank.py check   certifications/<slug> --strict
python3 -I scripts/certifications/cert_bank.py convert certifications/<slug> --out certifications/<slug>/questions.json

# Verify the fixtures against an Atmos build.
go test ./tests -run TestCertificationFixtures -v

# Build the website, which validates every bank.
cd website && npm run build
```

A certification with `status: draft` is hidden on atmos.tools and shown in local builds and pull request previews.
