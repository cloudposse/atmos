const assert = require('node:assert/strict');
const { test } = require('node:test');
const { run } = require('./size.cjs');

function fixture() {
  const repo = { owner: 'upstream', repo: 'atmos' };
  const head = { repo: { id: 2 }, ref: 'feature', sha: 'a'.repeat(40) };
  const openPR = { number: 42, state: 'open', head, base: { repo: { id: 1 } } };
  const data = {
    prs: [openPR], current: openPR, labels: ['minor', 'size/s'],
    files: [
      { filename: 'feature.go', additions: 75, deletions: 26 },
      { filename: 'sub/go.sum', additions: 10000, deletions: 0 },
    ],
    reads: [], writes: [], failures: [], info: [],
  };
  const pulls = { list() {}, listFiles() {}, get: async params => {
    assert.deepEqual(params, { ...repo, pull_number: 42 });
    return { data: data.current };
  } };
  const issues = {
    listLabelsOnIssue() {},
    removeLabel: async params => data.writes.push(params),
    addLabels: async params => data.writes.push(params),
  };
  const github = { rest: { pulls, issues }, paginate: async (endpoint, params) => {
    data.reads.push(endpoint);
    if (endpoint === pulls.list) {
      assert.deepEqual(params, { ...repo, state: 'open', head: 'contributor:feature', per_page: 100 });
      return data.prs;
    }
    if (endpoint === pulls.listFiles) {
      assert.deepEqual(params, { ...repo, pull_number: 42, per_page: 100 });
      return data.files;
    }
    assert.equal(endpoint, issues.listLabelsOnIssue);
    assert.deepEqual(params, { ...repo, issue_number: 42, per_page: 100 });
    return data.labels.map(name => ({ name }));
  } };
  const context = { repo, eventName: 'workflow_run', payload: {
    repository: { id: 1 }, workflow_run: {
      head_repository: { id: 2, owner: { login: 'contributor' } },
      head_branch: head.ref, head_sha: head.sha, pull_requests: [],
    },
  } };
  const env = { FILES_TO_IGNORE: 'go.sum', PUBLISH: 'true' };
  for (const [size, threshold] of Object.entries({ XS: 10, S: 100, M: 1000, L: 5000, XL: 10000, XXL: null })) {
    env[size + '_LABEL'] = 'size/' + size.toLowerCase();
    if (threshold !== null) env[size + '_MAX_SIZE'] = String(threshold);
  }
  const core = { setFailed: msg => data.failures.push(msg), info: msg => data.info.push(msg) };
  return { data, context, env, execute: () => run({ github, context, core, env }) };
}

test('fork signal without PR numbers finds the live head and replaces only the old size label', async () => {
  const f = fixture();
  await f.execute();
  const params = { owner: 'upstream', repo: 'atmos', issue_number: 42 };
  assert.deepEqual(f.data.writes, [{ ...params, name: 'size/s' }, { ...params, labels: ['size/m'] }]);
  f.data.labels = ['minor', 'size/m'];
  f.data.writes = [];
  await f.execute();
  assert.deepEqual(f.data.writes, []);
});

test('PR check enforces configured size limits without fetching or writing labels', async () => {
  const f = fixture();
  f.context.eventName = 'pull_request';
  f.context.issue = { number: 42 };
  f.env.PUBLISH = 'false';
  f.env.FAIL_IF_XL = 'true';
  f.data.files.push({ filename: 'feature.txt', additions: 5000, deletions: 0 });
  await f.execute();
  assert.equal(f.data.reads.length, 1);
  assert.match(f.data.failures[0], /5101 changes/);
  assert.deepEqual(f.data.writes, []);
});

test('stale head, different repository or ref, and unrelated associated PR are ignored', async () => {
  for (const change of [
    f => { f.context.payload.workflow_run.head_sha = 'b'.repeat(40); },
    f => { f.data.prs[0].head.repo.id = 3; },
    f => { f.data.prs[0].base.repo.id = 3; },
    f => { f.data.prs[0].head.ref = 'another-branch'; },
    f => { f.context.payload.workflow_run.pull_requests = [{ number: 99 }]; },
  ]) {
    const f = fixture();
    change(f);
    await f.execute();
    assert.equal(f.data.reads.length, 1);
    assert.deepEqual(f.data.writes, []);
  }
});

test('an association disambiguates two open PRs from the same branch', async () => {
  const f = fixture();
  f.data.prs.push({ ...f.data.current, number: 99 });
  await assert.rejects(f.execute(), /Ambiguous PR association/);
  assert.deepEqual(f.data.writes, []);
  f.context.payload.workflow_run.pull_requests = [{ number: 42 }];
  await f.execute();
  assert.equal(f.data.writes.length, 2);
});

test('a PR closed or updated during file collection receives no label', async () => {
  for (const replacement of [{ state: 'closed' }, { head: { sha: 'b'.repeat(40) } }]) {
    const f = fixture();
    f.data.current = { ...f.data.current, ...replacement };
    await f.execute();
    assert.deepEqual(f.data.writes, []);
  }
});

test('size boundaries and deletion options use the configured thresholds', async () => {
  for (const [changes, label] of [[10, 'xs'], [11, 's'], [100, 's'], [1000, 'm'], [5000, 'l'], [10000, 'xl'], [10001, 'xxl']]) {
    const f = fixture();
    f.context.eventName = 'pull_request';
    f.context.issue = { number: 42 };
    Object.assign(f.env, {
      PUBLISH: 'false', FAIL_IF_XXL: 'true', IGNORE_LINE_DELETIONS: 'true', IGNORE_FILE_DELETIONS: 'true',
    });
    f.data.files = [
      { filename: 'feature.go', additions: changes, deletions: 99999 },
      { filename: 'old.go', additions: 1, deletions: 4, status: 'removed' },
    ];
    await f.execute();
    assert.deepEqual(f.data.info, [`PR #42: ${changes} changed lines (size/${label})`]);
    assert.equal(f.data.failures.length, Number(label === 'xxl'));
  }
});
