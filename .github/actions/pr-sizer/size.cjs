// A workflow_run can omit pull_requests for forks. Resolve only open PRs
// matching GitHub's run metadata, never a PR number supplied by a workflow.
async function livePulls(github, context) {
  const run = context.payload.workflow_run;
  const head = run.head_repository;
  if (!head?.id || !head.owner?.login || !run.head_sha || !run.head_branch) {
    throw new Error('Missing head identity in PR workflow run');
  }
  const pulls = await github.paginate(github.rest.pulls.list, {
    ...context.repo, state: 'open', head: head.owner.login + ':' + run.head_branch, per_page: 100,
  });
  const associated = new Set((run.pull_requests ?? []).map(pr => pr.number));
  const matches = pulls.filter(pr =>
    pr.base.repo.id === context.payload.repository.id &&
    pr.head.repo?.id === head.id && pr.head.ref === run.head_branch &&
    pr.head.sha === run.head_sha && (!associated.size || associated.has(pr.number)));
  if (!associated.size && matches.length > 1) {
    throw new Error('Ambiguous PR association for size labeling');
  }
  return matches.map(pr => pr.number);
}

async function run({ github, context, core, env }) {
  const fromSignal = context.eventName === 'workflow_run';
  const numbers = fromSignal ? await livePulls(github, context) : [context.issue.number];
  const sizes = ['XS', 'S', 'M', 'L', 'XL', 'XXL'];
  const sizeLabels = sizes.map(size => env[size + '_LABEL']);
  const ignored = env.FILES_TO_IGNORE.split(/\s+/).filter(Boolean);

  for (const number of numbers) {
    const params = { ...context.repo, pull_number: number };
    const files = await github.paginate(github.rest.pulls.listFiles, { ...params, per_page: 100 });
    let changes = 0;
    for (const file of files) {
      if (ignored.some(pattern => file.filename.endsWith(pattern)) ||
          (env.IGNORE_FILE_DELETIONS === 'true' && file.status === 'removed')) continue;
      changes += file.additions;
      if (env.IGNORE_LINE_DELETIONS !== 'true') changes += file.deletions;
    }
    const size = sizes.find(size => changes <= Number(env[size + '_MAX_SIZE'])) ?? 'XXL';
    const label = env[size + '_LABEL'];
    core.info('PR #' + number + ': ' + changes + ' changed lines (' + label + ')');
    if ((size === 'XL' || size === 'XXL') && env['FAIL_IF_' + size] === 'true') {
      core.setFailed('PR is too large (' + changes + ' changes). Please consider breaking it up into smaller PRs.');
    }
    if (env.PUBLISH !== 'true') continue;
    if (fromSignal) {
      const { data: pr } = await github.rest.pulls.get(params);
      if (pr.state !== 'open' || pr.head.sha !== context.payload.workflow_run.head_sha) continue;
    }
    const issue = { ...context.repo, issue_number: number };
    const current = await github.paginate(github.rest.issues.listLabelsOnIssue, { ...issue, per_page: 100 });
    for (const { name } of current) {
      if (name !== label && sizeLabels.includes(name)) {
        await github.rest.issues.removeLabel({ ...issue, name });
      }
    }
    if (!current.some(({ name }) => name === label)) {
      await github.rest.issues.addLabels({ ...issue, labels: [label] });
    }
  }
}

module.exports = { run };
