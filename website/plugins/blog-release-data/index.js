/**
 * Plugin to extract release data from blog posts and make it available globally.
 * This allows components like the blog sidebar to group posts by release version.
 *
 * Release detection order:
 * 1. Frontmatter `release` field (highest precedence - for manual overrides)
 * 2. Git-based detection: finds the first stable release tag containing the commit
 *    that introduced the blog post file
 * 3. Falls back to 'unreleased' if neither method succeeds
 */
const { execFileSync } = require('child_process');
const fs = require('fs');
const path = require('path');
const matter = require('gray-matter');
const { normalizeUrl } = require('@docusaurus/utils');

/**
 * Gets the commit SHA that introduced a file (the first commit that added it).
 * @param {string} filePath - Absolute path to the file.
 * @returns {string|null} - The commit SHA or null if not found.
 */
function getFileOriginCommit(filePath) {
  try {
    const sha = execFileSync('git', ['log', '--follow', '--diff-filter=A', '-1', '--format=%H', '--', filePath],
      { encoding: 'utf8', stdio: 'pipe' }).trim();
    return sha || null;
  } catch (e) {
    console.warn(`[blog-release-data] Failed to get origin commit for ${filePath}: ${e.message}`);
    return null;
  }
}

/**
 * Finds the first stable release tag containing a given commit.
 * Stable releases match the pattern vX.Y.Z (no -rc, -test, etc.).
 * @param {string} sha - The commit SHA to check.
 * @returns {string|null} - The release tag (e.g., "v1.202.0") or null if not found.
 */
function getFirstStableRelease(sha) {
  try {
    const tags = execFileSync('git', ['tag', '--contains', sha, '--sort=version:refname'],
      { encoding: 'utf8', stdio: 'pipe' }).trim().split('\n');

    // Find the first stable release (matches vX.Y.Z exactly, no suffixes).
    const stableRelease = tags.find((t) => /^v\d+\.\d+\.\d+$/.test(t)) || null;
    return stableRelease;
  } catch (e) {
    console.warn(`[blog-release-data] Failed to find tags for commit ${sha}: ${e.message}`);
    return null;
  }
}

// A badge alone is not evidence of a shipped implementation. Only accept a
// squash PR adding the post alongside runtime code, with the exact post at
// the containing tag. Docs-only, cherry-picked and conflicting overrides wait.
function implementationEvidence(filePath, origin, tag, source) {
  if (!origin || !/^v\d+\.\d+\.\d+$/.test(tag)) return null;
  const git = (...args) => execFileSync('git', args, { encoding: 'utf8', stdio: 'pipe' });
  try {
    const [subject, ...files] = git('show', '--format=%s', '--name-only', '--no-renames', origin).split('\n');
    const pr = subject.match(/\(#([1-9]\d*)\)$/);
    const runtime = files.filter((f) => /^(cmd|pkg|internal)\/.+\.go$/.test(f) &&
      !/_test\.go$|\/(testdata|mocks?|fixtures)\//.test(f));
    if (!pr || !runtime.length) return null;
    // A revert can leave the original introduction in the tag's ancestry.
    // Require runtime changes to survive relative to the pre-PR tree.
    const root = git('rev-parse', '--show-toplevel').trim();
    if (!git('-C', root, 'diff', '--name-only', '--diff-filter=AM', origin + '^', tag, '--', ...runtime).trim()) return null;
    const relative = path.relative(root, filePath).split(path.sep).join('/');
    if (!files.includes(relative) || git('show', tag + ':' + relative) !== source) return null;
    return { tag, commit: git('rev-parse', tag + '^{commit}').trim(), pr: Number(pr[1]) };
  } catch {
    return null;
  }
}

/**
 * Recursively collects blog post files, mirroring the blog plugin's
 * `include: ['**\/*.{md,mdx}']` and `exclude: ['README.md']`.
 * @param {string} dir - Absolute directory to scan.
 * @param {string} blogDir - Absolute blog root, used to compute relative paths.
 * @returns {string[]} - Posix-style paths relative to the blog root.
 */
function collectBlogFiles(dir, blogDir) {
  const files = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const entryPath = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      files.push(...collectBlogFiles(entryPath, blogDir));
    } else if (/\.mdx?$/.test(entry.name) && entry.name !== 'README.md') {
      files.push(path.relative(blogDir, entryPath).split(path.sep).join('/'));
    }
  }
  return files;
}

// Mirrors DATE_FILENAME_REGEX in @docusaurus/plugin-content-blog's blogUtils, so dates are
// found in nested paths too: YYYY-MM-DD-slug.mdx, YYYY/MM/DD/slug.mdx, or slug/index.mdx.
const DATE_FILENAME_REGEX = /^(?<folder>.*)(?<date>\d{4}[-/]\d{1,2}[-/]\d{1,2})[-/]?(?<text>.*?)(?:\/index)?.mdx?$/;

/**
 * Computes the permalink Docusaurus generates for a blog post, following parseBlogFileName:
 * a frontmatter `slug` wins; otherwise dated files get `/YYYY/MM/DD/<folder><text>` and
 * undated files get their extensionless path.
 * @param {string} file - The path relative to the blog root, with forward slashes.
 * @param {object} frontmatter - Parsed frontmatter.
 * @returns {string} - The permalink, including the `/changelog` route base path.
 */
function getBlogPermalink(file, frontmatter) {
  let defaultSlug;
  const dateMatch = file.match(DATE_FILENAME_REGEX);
  if (dateMatch) {
    const { folder, date, text } = dateMatch.groups;
    defaultSlug = `/${date.replace(/-/g, '/')}/${folder}${text}`;
  } else {
    defaultSlug = `/${file.replace(/(?:\/index)?\.mdx?$/, '')}`;
  }
  // The blog is configured with routeBasePath: 'changelog'.
  return normalizeUrl(['/changelog', frontmatter.slug ?? defaultSlug]);
}

/**
 * Adds release to the releaseMap under the post's actual permalink, with and without a
 * trailing slash. No other aliases are stored, so one post can never overwrite another's
 * release.
 * @param {object} releaseMap - The map to populate.
 * @param {string} file - The path relative to the blog root, with forward slashes.
 * @param {object} frontmatter - Parsed frontmatter.
 * @param {string} release - The determined release version.
 */
function addToReleaseMap(releaseMap, file, frontmatter, release) {
  const permalink = getBlogPermalink(file, frontmatter);
  releaseMap[permalink] = release;
  releaseMap[`${permalink}/`] = release;
}

module.exports = function blogReleaseDataPlugin(context, options) {
  return {
    name: 'blog-release-data',

    async loadContent() {
      const blogDir = path.join(context.siteDir, 'blog');
      const releaseMap = {};
      const evidence = {};
      const seen = new Set();

      // Read all .mdx and .md files in the blog directory, including nested ones.
      const files = collectBlogFiles(blogDir, blogDir);

      for (const file of files) {
        const filePath = path.join(blogDir, ...file.split('/'));
        const content = fs.readFileSync(filePath, 'utf-8');
        const { data: frontmatter } = matter(content);

        const origin = getFileOriginCommit(filePath);
        const detected = origin && getFirstStableRelease(origin);
        const release = frontmatter.release || detected || 'unreleased';
        const key = getBlogPermalink(file, frontmatter).replace(/\/$/, '');
        if (seen.has(key)) {
          delete evidence[key];
        } else if (!frontmatter.draft && !frontmatter.unlisted && detected && release === detected) {
          const match = implementationEvidence(filePath, origin, detected, content);
          if (match) evidence[key] = match;
        }
        seen.add(key);
        addToReleaseMap(releaseMap, file, frontmatter, release);
      }

      // Log summary for debugging.
      const entries = Object.entries(releaseMap);
      const released = entries.filter(([, v]) => v !== 'unreleased').length;
      const unreleased = entries.filter(([, v]) => v === 'unreleased').length;
      console.log(`[blog-release-data] Processed ${files.length} blog posts: ${released} released, ${unreleased} unreleased`);

      return { releaseMap, evidence };
    },

    async contentLoaded({ content, actions }) {
      const { setGlobalData } = actions;
      setGlobalData({ releaseMap: content.releaseMap });
    },

    async postBuild({ outDir, content }) {
      const dir = path.join(outDir, 'changelog');
      await fs.promises.mkdir(dir, { recursive: true });
      await fs.promises.writeFile(path.join(dir, 'releases.json'), JSON.stringify({ version: 1, entries: content.evidence }));
    },
  };
};
