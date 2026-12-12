import assert from 'node:assert/strict';
import test from 'node:test';
import fs from 'node:fs';
import { createRequire } from 'node:module';
import { bank, meta, question, writeTree } from './testdata.mjs';

const require = createRequire(import.meta.url);
const { bankLinks, brokenBankLinks, guideData, loadCertifications, practiceExams, showDrafts, stripTitle, summarize } = require('./content.js');
const plugin = require('./index.js');

const tree = () => writeTree([
  { meta: meta(), bank: bank(), files: { 'study-notes.md': '# Study notes\n\nRead the docs.\n', 'resources.md': '# Resources\n\n- [Stacks](/stacks)\n' } },
  { meta: meta({ slug: 'draft-cert', code: 'DRF-001', status: 'draft', order: 5 }), bank: [question(1)] },
]);

test('showDrafts: development always, production only with the opt-in variable', () => {
  assert.equal(showDrafts({ NODE_ENV: 'development' }), true);
  assert.equal(showDrafts({ NODE_ENV: 'production' }), false);
  assert.equal(showDrafts({ NODE_ENV: 'production', ATMOS_SHOW_DRAFT_CERTIFICATIONS: 'true' }), true);
});

test('drafts are hidden or shown, and shown certifications are sorted by order', () => {
  const dir = tree();
  try {
    const hidden = loadCertifications(dir, { includeDrafts: false });
    assert.deepEqual(hidden.errors, []);
    assert.deepEqual(hidden.certifications.map((c) => c.meta.slug), ['sample-cert']);
    const shown = loadCertifications(dir, { includeDrafts: true });
    assert.deepEqual(shown.certifications.map((c) => c.meta.slug), ['draft-cert', 'sample-cert']);
    assert.equal(shown.certifications[1].studyNotes, 'Read the docs.\n');
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('a broken hidden draft still fails validation', () => {
  const dir = writeTree([{ meta: meta({ slug: 'draft-cert', status: 'draft', level: 'expert' }), bank: [] }]);
  try {
    const r = loadCertifications(dir, { includeDrafts: false });
    assert.equal(r.certifications.length, 0);
    assert.match(r.errors.join('\n'), /level must be one of/);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('a missing source dir yields nothing, and a non-draft needs questions.json', () => {
  assert.deepEqual(loadCertifications('/nonexistent/certifications-dir'), { certifications: [], errors: [], warnings: [] });
  const dir = writeTree([{ meta: meta() }]);
  try {
    assert.match(loadCertifications(dir).errors.join('\n'), /questions.json is missing/);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('summaries never carry questions; the guide lists practice exams with questions', () => {
  const cert = { meta: meta(), bank: bank(), studyNotes: '', resources: 'x' };
  const summary = summarize(cert, '/certifications');
  assert.equal(summary.path, '/certifications/sample-cert');
  assert.equal(summary.questionCount, 3);
  assert.equal(JSON.stringify(summary).includes('Question 1?'), false);
  const guide = guideData(cert, '/certifications');
  assert.deepEqual(guide.practiceExams, [{ number: 1, source: 'Practice Exam 01', count: 2 }]);
  assert.equal(guide.hasStudyNotes, false);
  assert.equal(guide.hasResources, true);
  assert.deepEqual(practiceExams(meta({ exam: { ...meta().exam, practice_exams: 3 } }), bank()).map((e) => e.number), [1]);
  assert.equal(stripTitle('# T\n\nbody'), 'body');
  assert.equal(stripTitle(null), '');
});

/** A production build without the draft opt-in, whatever the calling environment sets; restored after the test. */
function productionEnv(t) {
  const saved = { NODE_ENV: process.env.NODE_ENV, ATMOS_SHOW_DRAFT_CERTIFICATIONS: process.env.ATMOS_SHOW_DRAFT_CERTIFICATIONS };
  process.env.NODE_ENV = 'production';
  delete process.env.ATMOS_SHOW_DRAFT_CERTIFICATIONS;
  t.after(() => {
    for (const [key, value] of Object.entries(saved)) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
  });
}

async function runPlugin(dir) {
  const instance = plugin({ siteDir: '/' }, { sourceDir: dir, routeBasePath: '/certifications' });
  const content = await instance.loadContent();
  const routes = [];
  const data = {};
  let globalData;
  await instance.contentLoaded({
    content,
    actions: {
      createData: async (name, json) => { data[name] = JSON.parse(json); return name; },
      addRoute: (r) => routes.push(r),
      setGlobalData: (g) => { globalData = g; },
    },
  });
  return { routes, data, globalData };
}

test('the plugin adds the expected routes and keeps questions out of global data', async (t) => {
  const dir = tree();
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  productionEnv(t);
  const log = t.mock.method(console, 'log', () => {});
  t.mock.method(console, 'warn', () => {});
  const { routes, data, globalData } = await runPlugin(dir);
  assert.ok(log.mock.callCount() >= 1);
  assert.deepEqual(routes.map((r) => r.path), [
    '/certifications',
    '/certifications/sample-cert',
    '/certifications/sample-cert/study-notes',
    '/certifications/sample-cert/resources',
    '/certifications/sample-cert/practice',
    '/certifications/sample-cert/exam/1',
  ]);
  assert.equal(JSON.stringify(globalData).includes('Question 1?'), false);
  assert.equal(globalData.certifications.length, 1);
  const examRoute = routes.find((r) => r.path.endsWith('/exam/1'));
  assert.deepEqual(data[examRoute.modules.examData], { number: 1, source: 'Practice Exam 01', count: 2 });
  const landing = routes[0];
  assert.equal(JSON.stringify(data[landing.modules.landingData]).includes('Question 1?'), false);
});

test('the plugin adds no routes when nothing is shown, and throws on errors', async (t) => {
  productionEnv(t);
  t.mock.method(console, 'log', () => {});
  const dir = writeTree([{ meta: meta({ status: 'draft' }), bank: [question(1)] }]);
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  t.mock.method(console, 'warn', () => {});
  const { routes, globalData } = await runPlugin(dir);
  assert.deepEqual(routes, []);
  assert.deepEqual(globalData.certifications, []);

  const bad = writeTree([{ meta: meta({ code: 'bad' }), bank: bank() }]);
  t.after(() => fs.rmSync(bad, { recursive: true, force: true }));
  await assert.rejects(() => plugin({ siteDir: '/' }, { sourceDir: bad }).loadContent(), /code "bad" must look like ACA-001/);
});

test('bank links are collected from questions, options and explanations, and checked against built routes', async () => {
  const b = [
    question(1, { explanation: 'See [stacks](/stacks#imports) and [ext](https://example.com).' }),
    question(2, { options: ['A. [x](/missing)', 'B. two', 'C. three', 'D. four'], question: 'Q [v](/vendor/) ?' }),
  ];
  const links = bankLinks(b);
  assert.deepEqual(links, [{ id: 1, route: '/stacks' }, { id: 2, route: '/vendor/' }, { id: 2, route: '/missing' }]);
  assert.deepEqual(brokenBankLinks(links, ['/', '/stacks/', '/vendor']), [{ id: 2, route: '/missing' }]);

  const instance = plugin({ siteDir: '/' }, {});
  const content = { certifications: [{ meta: meta(), bank: b }] };
  await assert.rejects(() => instance.postBuild({ content, routesPaths: ['/stacks', '/vendor'] }), /sample-cert question 2: \/missing/);
  await instance.postBuild({ content, routesPaths: ['/stacks', '/vendor', '/missing'] });
});
