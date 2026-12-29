import assert from 'node:assert/strict';
import {readFileSync, readdirSync} from 'node:fs';
import test from 'node:test';
import matter from 'gray-matter';
import config from '../docusaurus.config.js';
import sidebars from '../sidebars.js';

function guideIds(items) {
  return items.flatMap(item => item.items ? guideIds(item.items) : [item.id ?? item]);
}

test('Learn opens the migration index and retains every guide beneath it', () => {
  const category = sidebars.docs.find(item => item.label === 'Migration Guides');
  assert.deepEqual(category.link, {type: 'doc', id: 'migration/index'});
  const guides = guideIds(category.items);
  const dir = new URL('../docs/migration/', import.meta.url);
  const page = matter(readFileSync(new URL('index.mdx', dir), 'utf8'));
  assert.equal(page.data.slug, '/migrate');
  for (const file of readdirSync(dir, {recursive: true})) {
    if (!/\.mdx?$/.test(file) || file === 'index.mdx') continue;
    const doc = matter(readFileSync(new URL(file, dir), 'utf8'));
    const id = 'migration/' + file.replace(/\.mdx?$/, '');
    const route = doc.data.slug ?? '/' + id;
    assert.ok(guides.includes(id), `Missing sidebar entry for ${file}`);
    assert.ok(page.content.includes(`](${route})`), `Missing guide for ${file}`);
  }
  for (const route of ['/components/terraform/terragrunt', '/components/terraform/hcl-stacks',
    '/ci/migrate-legacy-actions', '/tutorials/migrating-from-leapp',
    '/tutorials/atmos-component-migrations-in-yaml', '/cli/commands/terraform/migrate']) {
    assert.ok(page.content.includes(`](${route})`), `Missing related journey for ${route}`);
  }
});

test('The primary navigation opens the migration landing page', () => {
  const link = config.themeConfig.navbar.items.find(item => item.label === 'Migrate');
  assert.equal(link.position, 'left');
  assert.equal(link.to, '/migrate');
});
