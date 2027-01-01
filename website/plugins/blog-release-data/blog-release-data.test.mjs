import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import plugin from './index.js';

function writePost(root, segments, frontmatter) {
  const file = path.join(root, 'blog', ...segments);
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, `---\n${frontmatter}\n---\n# Content\n`);
}

const unreleased = 'unreleased';

// Each post is stored under the one permalink Docusaurus generates, with and without a slash.
function expectedEntries(permalink, release = unreleased) {
  return { [permalink]: release, [`${permalink}/`]: release };
}

test('posts are keyed by their actual Docusaurus permalink and README.md is skipped', async (t) => {
  const root = mkdtempSync(path.join(tmpdir(), 'atmos-blog-release-'));
  const previousDirectory = process.cwd();
  t.after(() => {
    process.chdir(previousDirectory);
    rmSync(root, { recursive: true, force: true });
  });
  // An empty repository makes every post unreleased without network access.
  execFileSync('git', ['init', '-q', root]);
  process.chdir(root);
  // A dated file without a slug lives at its date path, not at a slug-only alias.
  writePost(root, ['2026-01-01-top-level.mdx'], 'title: Top');
  // Same slug as a later dated-folder post: neither may overwrite the other.
  writePost(root, ['2026-01-02-slugged.mdx'], 'title: Slugged\nslug: feature');
  writePost(root, ['2026', '01', '03', 'feature.mdx'], 'title: Feature');
  // Dates are found inside nested paths, keeping the folder in the permalink.
  writePost(root, ['nested', '2026-01-04-feature.mdx'], 'title: Nested dated');
  // A leading slash in the frontmatter slug is normalized away.
  writePost(root, ['nested', '2026-01-05-leading-slash.mdx'], 'title: Leading\nslug: /leading');
  writePost(root, ['nested', 'plain-post.md'], 'title: Plain');
  writePost(root, ['nested', 'overridden.mdx'], 'title: Override\nrelease: v1.2.3');
  writePost(root, ['README.md'], 'title: Readme');

  const { releaseMap } = await plugin({ siteDir: root }, {}).loadContent();

  assert.deepEqual(releaseMap, {
    ...expectedEntries('/changelog/2026/01/01/top-level'),
    ...expectedEntries('/changelog/feature'),
    ...expectedEntries('/changelog/2026/01/03/feature'),
    ...expectedEntries('/changelog/2026/01/04/nested/feature'),
    ...expectedEntries('/changelog/leading'),
    ...expectedEntries('/changelog/nested/plain-post'),
    ...expectedEntries('/changelog/nested/overridden', 'v1.2.3'),
  });
});

test('publishes only implementation-backed stable posts at their tagged content', async (t) => {
  const root = mkdtempSync(path.join(tmpdir(), 'atmos-blog-evidence-'));
  const previous = process.cwd();
  t.after(() => {
    process.chdir(previous);
    rmSync(root, { recursive: true, force: true });
  });
  process.chdir(root);
  const git = (...args) => execFileSync('git', args, { encoding: 'utf8' }).trim();
  git('init', '-q');
  function commit(subject) {
    git('add', '.');
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.com', '-c', 'commit.gpgsign=false', 'commit', '-qm', subject);
  }
  writePost(root, ['docs.md'], 'slug: docs\ntitle: A completely separate documentation article with no related code changes');
  commit('Docs (#1)');
  mkdirSync('pkg');
  writeFileSync('pkg/example.go', 'package example');
  for (const slug of ['shipped', 'edited', 'override', 'private']) {
    const extra = { override: '\nrelease: v9.9.9', private: '\ndraft: true' }[slug] ?? '';
    writePost(root, [slug + '.md'], 'slug: ' + slug + extra);
  }
  commit('Feature (#42)');
  writePost(root, ['reverted.md'], 'slug: reverted\ntitle: Removed feature');
  writeFileSync('pkg/reverted.go', 'package example');
  commit('Removed feature (#44)');
  rmSync('pkg/reverted.go');
  commit('Revert implementation (#45)');
  git('tag', 'v1.0.0-rc.1');
  const instance = plugin({ siteDir: root }, {});
  assert.deepEqual((await instance.loadContent()).evidence, {});
  git('tag', 'v1.0.0');
  const sha = git('rev-parse', 'HEAD');
  writePost(root, ['edited.md'], 'slug: edited\ntitle: Future feature');
  commit('Update documentation (#43)');
  const content = await instance.loadContent();
  await instance.postBuild({ outDir: root, content });
  assert.deepEqual(JSON.parse(readFileSync('changelog/releases.json', 'utf8')), {
    version: 1, entries: { '/changelog/shipped': { tag: 'v1.0.0', commit: sha, pr: 42 } },
  });
});
