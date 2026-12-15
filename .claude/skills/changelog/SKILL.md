---
name: changelog
description: "Blog post authoring for Atmos: MDX template, frontmatter, website/blog/tags.yml and authors.yml rules, evidence-based motivation, reader benefit, flexible headings, first-use links, backtick-opening ban, optional cast embeds, and no-Go-internals leakage. Invoke when writing, editing, or reviewing a website/blog/*.mdx changelog post."
metadata:
  copyright: Copyright Cloud Posse, LLC 2026
  version: "1.0.0"
---

# Changelog (Blog Post) Authoring

Use this skill whenever you create or edit a post under `website/blog/`. It is the single source of truth
for the template, tags, authors, and style rules — `CLAUDE.md`, the `pull-request` skill, and the `docs`
skill all point here instead of restating these rules. Don't re-duplicate them elsewhere.

## When a post is required

Only non-draft PRs targeting `main`, labeled `minor` or `major`, need one — see the `pull-request` skill's
label decision tree. CI enforces this via `.github/workflows/changelog-check.yml`, which checks for a new
`website/blog/*.md` or `*.mdx` file (draft PRs, and PRs targeting a branch other than `main`, are exempt
entirely). Write posts as `.mdx` regardless — Rule 3 below embeds `<CastEmbed>` as real JSX, which only
`.mdx` renders; CI accepts `.md` but that's not this repo's convention.
If a change is genuinely internal-only with zero user-visible effect, it doesn't get a post at all — that
invariant belongs to the `roadmap` skill ("no changelog post for internal-only refactors"); don't work around
it by writing an implementation-heavy post instead.

## File and frontmatter

Create `website/blog/YYYY-MM-DD-<slug>.mdx`:

```markdown
---
slug: descriptive-slug
title: "Clear Title"
authors: [username]
tags: [feature]
---
Explain why we made the change, what readers can do now and why it matters. Link the first useful mention to usage instructions.

<!--truncate-->

## A heading that describes the task

Show how to use the change and explain relevant limits. Add examples or other sections as needed.
```

- `.mdx`, YAML frontmatter, `<!--truncate-->` immediately after the intro paragraph(s) — that's what shows in
  the blog feed.
- Keep the opening paragraph on one source line. Unless you supply a frontmatter `description`,
  the changelog timeline uses the first line for its summary. A hard wrap can cut it off mid-sentence.
- Choose headings that fit the change. The template illustrates one possible structure.

## Tags — read `website/blog/tags.yml`, never invent one

User-facing: `feature`, `enhancement`, `bugfix`, `dx`, `breaking-change`, `security`, `documentation`,
`deprecation`, `experimental`, `atmos-pro`. Internal/contributor-only, zero user impact: `core`.

## Authors — read `website/blog/authors.yml`

Use the individual human contributor's GitHub username, not a generic team byline. This repo's own history
favors real usernames overwhelmingly (e.g. `osterman` and `aknysh` account for the large majority of posts) —
a generic `atmos` author appears on only a small minority of posts and is a pattern to avoid going forward.
**If the contributor isn't in `authors.yml` yet, add them in the same PR** before referencing their username
in frontmatter.

## Rule 1 — Explain why we made the change

Before writing, check maintainer feedback, the originating PR, linked issues and commits. Verify
behavior and scope against the implementation, tests or examples. If the reason is unclear, ask.
A useful side effect alone doesn't establish what motivated the work.

Above `<!--truncate-->`, lead with the real reason we acted. Explain what readers can now do
and why that matters to them. A compatibility gap, a regression or a deliberate design choice
can be the whole reason. Avoid invented personas, scenarios and generic claims about reader pain.
Put concrete use cases after the motivation and keep the scope accurate.

For example, “Teams were tired of maintaining a second project inventory” invents a motivation.
The maintainer explained that the generator had fallen behind newer Atlantis releases. Write:

> We updated the Atmos generator because it no longer worked with newer Atlantis releases.
> Run [`atmos atlantis generate repo-config`](/cli/commands/atlantis/generate-repo-config)
> to generate projects from your stacks. The default workflow calls Atmos to apply the exact
> plan reviewed in Atlantis.

Use the body for instructions, examples and limitations. Choose descriptive headings as needed.
A short fix may need only a paragraph. No particular heading or sequence is required.

## Rule 2 — Never open prose with a backtick

Prose (a sentence, paragraph, or the post intro) must start with a word, not an inline code span or fence.
**Bullets may open with a backtick** — this rule is about prose paragraphs only.

- **Violation** — `2025-10-15-introducing-atmos-auth-list.md:39`: "`atmos auth list` solves these
  challenges..."
- **Violation** — `2026-06-27-git-clone-fork-pr-safety-gate.mdx:9`: "`atmos git clone` is Atmos's native
  replacement for..."
- **Violation** — `2026-06-28-list-dependencies.mdx:18`, `2026-06-04-use-version-ref.mdx:12`: same pattern.
- **Fix pattern**: "The `atmos auth list` command solves these challenges..." — lead with a word, then the
  code span.

## Rule 3 — Cast embedding (optional, preferred when a recording exists)

Only a small minority of recent posts embed a cast — it's a nice-to-have, not a requirement, and should never
block a post. When a recorded demo exists (or is worth recording) under `examples/<name>/` or `demo/casts/...`
per the `atmos-asciicast` skill, embed it near the top of the post, after the intro/truncate:

```mdx
import CastEmbed from '@site/src/components/CastEmbed'

<CastEmbed src="/casts/examples/demo-component-versions/vendor-versions.cast" title="atmos component version vendoring" chrome controls scrubber />
```

- `src` points under `website/static/casts/{examples,demo}/...`.
- Always carry the `chrome controls scrubber` flags.
- **Also set `cast` and `castTitle` in the frontmatter** whenever the post embeds a cast. The changelog
  timeline card (`website/src/components/ChangelogTimeline/TimelineEntry.tsx`) reads only the frontmatter,
  so a post with just a body `<CastEmbed>` shows no player on its card. Use the primary embed's `src` and
  `title`:

  ```yaml
  cast: "/casts/examples/demo-component-versions/vendor-versions.cast"
  castTitle: "atmos component version vendoring"
  ```
- Multiple `<CastEmbed>` tags are fine in one post if there are multiple relevant recordings.
- `CastEmbed` wraps `CastPlayer` and adds Download (rendered GIF/MP4/SVG/WEBM via Atmos Pro) and Share controls,
  on by default against `cloudposse/atmos` at the site build's Git commit (`GITHUB_SHA` in CI,
  `main` for local builds). This lets PR previews download recordings introduced by the same PR.
  Use `gitRef` to override the source revision explicitly; do not hide controls just because a cast is unmerged.
- Follow it with a plain link to the full example when one exists: `[View the full example](/examples/<name>)`.
- Don't use `EmbedExample` in blog posts — that component's README/file-listing duplicates content the post's
  own prose already covers; it's for docs pages that need the "browse the full example" callout instead.

## Rule 4 — No Go / implementation-detail leakage

A blog post is for users, not contributors. Never name Go package paths, internal file layout, or
implementation structure — describe behavior only in CLI/config/output terms.

- **Violation** — `2025-12-18-function-registry-package.mdx`: title itself is "New pkg/function Package for
  Format-Agnostic Function Registry"; body names `pkg/function/`, `pkg/yaml/`, `pkg/aws/identity/`. A business
  reader doesn't care about Go package paths.
- **Correct** — `2026-06-29-ci-log-groups.mdx` and `2026-06-28-list-dependencies.mdx` describe mechanisms only
  in terms of commands, flags, and observable output — never Go internals.

## Rule 5 — Link features to usage documentation

Link the first useful prose mention of a feature, command, flag, configuration field, or YAML
function to the specific usage page or section. A changelog announcement should lead the reader
to instructions they can follow. Keep code blocks copyable and avoid linking every repetition.
Verify the actual route and heading anchor; filenames are not always public URLs. When supported
functionality has no usage documentation, add it to the appropriate reference page before linking.
For retired functionality, link applicable migration or deprecation guidance without rewriting history.

## Pre-publish checklist

- [ ] The intro explains the verified motivation, what readers can do and why it matters
- [ ] The rendered `/changelog` timeline entry includes both the reason and the change
- [ ] Examples follow the rationale, with no invented backstory or unsupported scope
- [ ] Headings suit the content and prose opens with words, not backticks
- [ ] Tag(s) exist in `website/blog/tags.yml`
- [ ] Author exists in `website/blog/authors.yml` (added in this PR if new)
- [ ] First useful mentions retain accurate usage links. Check routes and anchors in the rendered site
- [ ] No Go package paths / internal file layout mentioned
- [ ] Cast embedded if a relevant recording exists (optional otherwise)
- [ ] `cd website && npm run build` succeeds

## Related skills

- **`roadmap` skill** — link the post's slug into the shipped milestone (`changelog: 'your-slug'`) once
  published. This skill doesn't own `roadmap.js` edits; hand off to the `roadmap` skill for that.
- **`pull-request` skill** — owns the semver-label decision tree that determines whether a post is required at
  all; this skill only owns the post itself once one is required.
