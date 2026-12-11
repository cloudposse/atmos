import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import yaml from '../harden-runner/runtime/yaml.cjs';
import { cleanup, resolveClosed, run } from './website-preview.cjs';

function workflow(name) {
  const file = new URL(`../../workflows/website-preview-${name}.yml`, import.meta.url);
  return yaml.parse(readFileSync(file, 'utf8'));
}

test('deploy and cleanup retain pending operations in the same PR queue', () => {
  const deploy = workflow('deploy');
  const destroy = workflow('destroy').jobs['website-destroy-preview'];
  assert.equal(deploy.concurrency.queue, 'max');
  assert.equal(destroy.concurrency.queue, 'max');
  assert.equal(destroy.concurrency.group, deploy.name + '-pr-${{ needs.resolve.outputs.number }}');
  assert.equal(deploy.concurrency.group,
    '${{ github.workflow }}-pr-${{ github.event.workflow_run.pull_requests[0].number || github.event.workflow_run.id }}');
  const hardening = destroy.steps.find(step => step.name === 'Harden Runner');
  assert.ok(hardening.with.policies.split(/\s+/).includes('github-actions'));
});

process.env.S3_BUCKET_NAME = 'local-fixture';

const base = { id: 292427680, owner: { login: 'cloudposse' }, default_branch: 'main' };
const bot = { login: 'github-actions[bot]' };
const merged = { number: 3860, state: 'closed', base: { repo: base }, labels: [],
  head: { ref: 'osterman/fix-pr-size-labeler-trigger',
    sha: '88a6a6466cda442d85c4e11a7b5fd7c152dea4be', repo: base } };
const reopened = { ...merged, number: 3854, state: 'open', head: { repo: base,
  ref: 'osterman/feat-deleted-component-policy', sha: '30870971f7c503c483fc5e5e561df7455c2e2484' } };

function setup(source = merged) {
  const pr = structuredClone(source);
  const run = { repository: base, head_repository: pr.head.repo, head_branch: pr.head.ref,
    head_sha: pr.head.sha, event: 'pull_request', conclusion: 'success', pull_requests: [] };
  const context = { eventName: 'workflow_run', repo: { owner: 'cloudposse', repo: 'atmos' },
    payload: { repository: base, workflow_run: run } };
  const deployment = { id: 42, creator: bot, task: 'deploy', environment: 'preview', ref: pr.head.ref, sha: pr.head.sha };
  const status = { state: 'success', creator: bot, environment: 'preview',
    environment_url: `https://pr-${pr.number}.atmos-docs.ue2.dev.plat.cloudposse.org` };
  const writes = [];
  const repos = {
    async listDeployments(request) {
      if (request.task === `preview-pr-${pr.number}`) {
        assert.equal(request.ref, undefined);
        return { data: deployment.task === 'deploy' ? [] : [deployment] };
      }
      assert.equal(request.task, 'deploy');
      assert.equal(request.ref, source.head.ref);
      assert.equal(request.environment, 'preview');
      return { data: [deployment] };
    },
    async listDeploymentStatuses(request) {
      assert.equal(request.deployment_id, deployment.id);
      return { data: [status] };
    },
    async createDeploymentStatus(request) { writes.push(request); },
  };
  const github = { rest: { repos, pulls: { list() { throw Error('use pagination'); }, async get(request) {
    assert.equal(request.pull_number, source.number);
    return { data: pr };
  } } }, async paginate(method, request) {
    assert.equal(method, github.rest.pulls.list);
    assert.equal(request.state, 'all');
    assert.equal(request.head, 'cloudposse:' + source.head.ref);
    return [pr];
  } };
  const args = { github, context, core: { warning() {} },
    exec: { async exec(command, argv) { writes.push([command, argv]); } } };
  return { args, pr, run, deployment, status, writes,
    clean: () => cleanup(args, source.number, source.head.sha, 42) };
}

test('recorded merged #3860: empty association resolves, but the absent preview cannot be deleted', async () => {
  const f = setup();
  f.args.github.rest.repos.listDeployments = async () => ({ data: [] });
  assert.equal((await resolveClosed(f.args)).number, 3860);
  await f.clean();
  assert.deepEqual(f.writes, []);
});

test('synthetic owned deployment: remove only the verified closed PR prefix and inactivate its deployment', async () => {
  const f = setup();
  await f.clean();
  assert.deepEqual(f.writes[0], ['aws', ['s3', 'rm', 's3://local-fixture/pr-3860/', '--recursive', '--only-show-errors']]);
  assert.deepEqual(f.writes[1], { owner: 'cloudposse', repo: 'atmos', deployment_id: 42,
    state: 'inactive', description: 'Removed verified PR preview', auto_inactive: false, environment: 'preview', environment_url: f.status.environment_url });
  assert.equal(f.writes.length, 2);
});

test('unmerged closure with one associated PR uses its live identity directly', async () => {
  const f = setup({ ...reopened, state: 'closed', merged_at: null });
  f.run.pull_requests = [{ number: 3854 }];
  f.args.github.paginate = async () => assert.fail('unexpected fallback lookup');
  await f.clean();
  assert.equal(f.writes[0][1][2], 's3://local-fixture/pr-3854/');
  assert.equal(f.writes[1].deployment_id, 42);
});

test('reopened #3854: a delayed close signal leaves its preview alone', async () => {
  const f = setup(reopened);
  f.run.pull_requests = [{ number: 3854 }];
  assert.equal(await resolveClosed(f.args), undefined);
  await f.clean();
  assert.deepEqual(f.writes, []);
});

const unsafe = {
  'PR reopened during deployment lookup': f => {
    const list = f.args.github.rest.repos.listDeploymentStatuses;
    f.args.github.rest.repos.listDeploymentStatuses = async request => {
      f.pr.state = 'open';
      return list(request);
    };
  },
  'ambiguous associated PRs': f => { f.run.pull_requests = [{ number: 3860 }, { number: 123 }]; },
  'open sibling shares the same source head': f => { f.args.github.paginate = async () => [f.pr, { ...f.pr, state: 'open', number: 888 }]; },
  'no association': f => { f.args.github.paginate = async () => []; },
  'missing source repository': f => { f.run.head_repository = null; },
  'reused branch with another head': f => { f.pr.head.sha = reopened.head.sha; },
  'wrong head repository': f => { f.run.head_repository = { id: 55 }; },
  'preview disabled': f => { f.pr.labels = [{ name: 'website-no-deploy' }]; },
  'deployment replaced after verification': f => { f.deployment.id = 53; },
  'deployment SHA is missing': f => { delete f.deployment.sha; },
  'deployment for another branch': f => { f.deployment.ref = 'other'; },
  'deployment has no trusted creator': f => { f.deployment.creator = null; },
  'status belongs to another PR': f => { f.status.environment_url = 'https://pr-3854.atmos-docs.ue2.dev.plat.cloudposse.org'; },
  'status still in progress': f => { f.status.state = 'in_progress'; },
  'manual dispatch on PR branch': f => {
    f.args.context.eventName = 'workflow_dispatch';
    f.args.context.ref = 'refs/heads/other';
    f.args.context.payload = { repository: base, inputs: { pr_number: 3860, head_sha: merged.head.sha } };
  },
};
for (const [name, change] of Object.entries(unsafe)) {
  test(name, async () => {
    const f = setup();
    change(f);
    await f.clean();
    assert.deepEqual(f.writes, []);
  });
}

test('operator-supplied exact head on default branch still requires live ownership', async () => {
  const f = setup();
  f.args.context.eventName = 'workflow_dispatch';
  f.args.context.ref = 'refs/heads/main';
  f.args.context.payload = { repository: base, inputs: { pr_number: 3860, head_sha: merged.head.sha } };
  assert.equal((await resolveClosed(f.args)).number, 3860);
  f.args.context.payload.inputs.head_sha = reopened.head.sha;
  await f.clean();
  assert.deepEqual(f.writes, []);
});

test('failed deletion is retryable and never publishes inactive', async () => {
  const f = setup();
  f.args.exec.exec = async () => { throw Error('fixture storage failure'); };
  await assert.rejects(f.clean, /storage failure/);
  assert.deepEqual(f.writes, []);
});

function recordOwnership(f) {
  f.deployment.ref = f.deployment.sha;
  f.deployment.task = `preview-pr-${f.pr.number}`;
  f.deployment.payload = { repository_id: base.id, pr: f.pr.number, prefix: `pr-${f.pr.number}/` };
}

test('an earlier successful legacy deployment still owns the closed preview', async () => {
  const f = setup();
  f.deployment.sha = reopened.head.sha;
  await f.clean();
  assert.equal(f.writes.length, 2);
});

test('a failed partial upload at an earlier revision retains its PR prefix receipt', async () => {
  const f = setup();
  f.deployment.sha = reopened.head.sha;
  recordOwnership(f);
  f.status.state = 'failure';
  delete f.status.environment_url;
  await f.clean();
  assert.equal(f.writes[0][1][2], 's3://local-fixture/pr-3860/');
  assert.equal(f.writes[1].deployment_id, f.deployment.id);
});

for (const [key, value] of [['repository_id', 123], ['pr', 3854], ['prefix', 'pr-3854/']]) {
  test(`a deployment with an incorrect ${key} leaves storage intact`, async () => {
    const f = setup();
    recordOwnership(f);
    f.deployment.payload[key] = value;
    await f.clean();
    assert.deepEqual(f.writes, []);
  });
}

test('a failed legacy status cannot establish storage ownership', async () => {
  const f = setup();
  f.status.state = 'failure';
  await f.clean();
  assert.deepEqual(f.writes, []);
});

test('an explicitly removed preview stays inactive on repeated cleanup', async () => {
  const f = setup();
  recordOwnership(f);
  Object.assign(f.status, { state: 'inactive', description: 'Removed verified PR preview' });
  await f.clean();
  assert.deepEqual(f.writes, []);
});

test('deploy records the PR and destination prefix before uploading files', () => {
  const steps = workflow('deploy').jobs['website-deploy-preview'].steps;
  const start = steps.findIndex(s => s.id === 'deployment');
  const upload = steps.findIndex(s => s.uses === './.github/actions/s3-deploy');
  assert.ok(start >= 0 && upload > start);
  const inputs = steps[start].with;
  assert.equal(inputs.task, 'preview-pr-${{ env.PR_NUMBER }}');
  assert.equal(inputs.ref, '${{ github.event.workflow_run.head_sha }}');
  const payload = JSON.parse(inputs.payload.replaceAll('${{ env.PR_NUMBER }}', '3860')
    .replaceAll('${{ github.event.repository.id }}', String(base.id)));
  assert.deepEqual(payload, { repository_id: base.id, pr: 3860, prefix: 'pr-3860/' });
  assert.equal(steps[upload].with['s3-uri'], 's3://${{ env.S3_BUCKET_NAME }}/pr-${{ env.PR_NUMBER }}/');
});

function actionFixture(source) {
  const fixture = setup(source);
  const outputs = {};
  fixture.args.core.setOutput = (name, value) => { outputs[name] = value; };
  return { ...fixture, outputs };
}

test('verify-build accepts only the current open preview', async () => {
  const checks = [
    [true, () => {}],
    [false, f => { f.pr.state = 'closed'; }],
    [false, f => { f.run.head_sha = merged.head.sha; }],
    [false, f => { f.run.head_branch = 'other'; }],
    [false, f => { f.run.head_repository = { id: 55 }; }],
    [false, f => { f.pr.base.repo = { id: 55 }; }],
    [false, f => { f.pr.labels = [{ name: 'website-no-deploy' }]; }],
    [false, f => { f.run.pull_requests = []; }],
    [false, f => { f.run.pull_requests.push({ number: 1 }); }],
  ];
  for (const [current, change] of checks) {
    const f = actionFixture(reopened);
    f.run.pull_requests = [{ number: reopened.number }];
    change(f);
    await run(f.args, { PREVIEW_OPERATION: 'verify-build' });
    assert.deepEqual(f.outputs, { current });
    assert.deepEqual(f.writes, []);
  }
});

test('cleanup operations hand off the exact head and owned deployment', async () => {
  const f = actionFixture(merged);
  await run(f.args, { PREVIEW_OPERATION: 'resolve-closed' });
  assert.deepEqual(f.outputs, { number: merged.number, sha: merged.head.sha });
  const identity = { PR_NUMBER: String(f.outputs.number), EXPECTED_SHA: f.outputs.sha };
  await run(f.args, { PREVIEW_OPERATION: 'cleanup-target', ...identity });
  assert.equal(f.outputs.deployment, f.deployment.id);
  assert.deepEqual(f.writes, []);
  await run(f.args, { PREVIEW_OPERATION: 'cleanup', ...identity, DEPLOYMENT_ID: String(f.outputs.deployment) });
  assert.equal(f.writes.length, 2);
});

test('a reopened PR produces no cleanup outputs or writes', async () => {
  const f = actionFixture(reopened);
  const identity = { PR_NUMBER: String(reopened.number), EXPECTED_SHA: reopened.head.sha, DEPLOYMENT_ID: '42' };
  for (const operation of ['resolve-closed', 'cleanup-target', 'cleanup']) {
    await run(f.args, { PREVIEW_OPERATION: operation, ...identity });
  }
  assert.deepEqual(f.outputs, {});
  assert.deepEqual(f.writes, []);
  await assert.rejects(run(f.args, { PREVIEW_OPERATION: 'typo' }), /Unknown website preview operation/);
});

test('workflows call the revision-bound action and gate credentials on a separate target check', () => {
  const action = '$/.github/actions/website-preview';
  const deploy = workflow('deploy').jobs;
  const destroy = workflow('destroy').jobs;
  const verify = deploy.verify.steps.find(step => step.id === 'pr');
  assert.equal(verify.uses, action);
  assert.equal(verify.with.operation, 'verify-build');
  assert.equal(deploy.verify.outputs.current, '${{ steps.pr.outputs.current }}');
  assert.ok(deploy['website-deploy-preview'].steps.some(step => step.uses?.startsWith('actions/checkout@')));
  const resolve = destroy.resolve.steps.find(step => step.id === 'pr');
  assert.equal(resolve.uses, action);
  assert.equal(resolve.with.operation, 'resolve-closed');
  const steps = destroy['website-destroy-preview'].steps;
  const target = steps.findIndex(step => step.id === 'target');
  const credentials = steps.findIndex(step => step.uses?.startsWith('aws-actions/configure-aws-credentials@'));
  const cleanup = steps.findIndex(step => step.with?.operation === 'cleanup');
  assert.ok(target >= 0 && credentials > target && cleanup > credentials);
  assert.equal(steps[target].uses, action);
  assert.equal(steps[target].with.operation, 'cleanup-target');
  assert.equal(steps[cleanup].uses, action);
  assert.equal(steps[credentials].if, "steps.target.outputs.deployment != ''");
  assert.equal(steps[cleanup].if, steps[credentials].if);
  assert.equal(steps[cleanup].with['deployment-id'], '${{ steps.target.outputs.deployment }}');
  for (const job of Object.values(destroy)) {
    assert.ok(job.steps.every(step => !step.uses?.startsWith('actions/checkout@')));
  }
});
