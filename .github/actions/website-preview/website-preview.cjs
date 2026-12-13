// Called only from the trusted workflow revision. Pull request data is input, never code.
const shaPattern = /^[0-9a-f]{40}$/;
const isNumber = n => Number.isSafeInteger(n) && n > 0;
const previewURL = n => `https://pr-${n}.atmos-docs.ue2.dev.plat.cloudposse.org`;

async function currentBuild({ github, context }) {
  const { workflow_run: run, repository } = context.payload;
  const number = run.pull_requests?.[0]?.number;
  if (run.pull_requests?.length !== 1 || !isNumber(number) || !run.head_repository?.id) return false;
  const { data: pr } = await github.rest.pulls.get({ ...context.repo, pull_number: number });
  return pr.number === number && pr.state === 'open' && pr.head.sha === run.head_sha &&
    pr.base.repo?.id === repository.id && pr.head.repo?.id === run.head_repository.id &&
    pr.head.ref === run.head_branch && !pr.labels.some(label => label.name === 'website-no-deploy');
}

async function resolveClosed({ github, context, core }) {
  const { repository, workflow_run: run, inputs } = context.payload;
  let number, sha;
  if (context.eventName === 'workflow_dispatch') {
    if (context.ref !== `refs/heads/${repository.default_branch}`) return;
    number = Number(inputs.pr_number);
    sha = inputs.head_sha;
  } else {
    if (!run || run.event !== 'pull_request' || run.conclusion !== 'success') return;
    if (run.repository?.id !== repository.id || !run.head_repository?.id ||
        !shaPattern.test(run.head_sha) || !run.head_branch) {
      core.warning('Incomplete or inconsistent signal identity.');
      return;
    }
    sha = run.head_sha;
    let candidates = run.pull_requests ?? [];
    if (!candidates.length) {
      // Commit associations can omit unmerged closures. Include open siblings
      // too so reuse of the same branch and SHA cannot select the wrong PR.
      const owner = run.head_repository.owner?.login;
      if (!owner) {
        core.warning('Missing source owner for PR lookup.');
        return;
      }
      candidates = await github.paginate(github.rest.pulls.list, { ...context.repo,
        state: 'all', head: `${owner}:${run.head_branch}`, per_page: 100 });
      candidates = candidates.filter(pr => pr.head.sha === sha &&
        pr.head.repo?.id === run.head_repository.id && pr.head.ref === run.head_branch &&
        pr.base.repo?.id === repository.id);
    }
    if (candidates.length !== 1) {
      core.warning('Cannot identify exactly one pull request for this signal.');
      return;
    }
    number = candidates[0].number;
  }
  if (!isNumber(number) || !shaPattern.test(sha)) return;
  const { data: pr } = await github.rest.pulls.get({ ...context.repo, pull_number: number });
  if (pr.number !== number || pr.base.repo?.id !== repository.id || pr.state !== 'closed' ||
      pr.head.sha !== sha || !pr.head.repo?.id || !pr.head.ref ||
      pr.labels.some(l => l.name === 'website-no-deploy')) return;
  if (run && (pr.head.repo.id !== run.head_repository.id || pr.head.ref !== run.head_branch)) return;
  return pr;
}

const removedPreview = 'Removed verified PR preview';

async function ownedDeployment({ github, context, core }, pr) {
  const list = async filter => {
    const { data } = await github.rest.repos.listDeployments({
      ...context.repo, environment: 'preview', ...filter, per_page: 1,
    });
    return data[0];
  };
  const task = `preview-pr-${pr.number}`;
  const recorded = await list({ task });
  // Older deploys have no ownership payload. Their successful PR-specific URL
  // and exact branch still identify the preview even after the PR head advances.
  const deployment = recorded ?? await list({ ref: pr.head.ref, task: 'deploy' });
  if (!deployment || !isNumber(deployment.id) || deployment.environment !== 'preview' ||
      !shaPattern.test(deployment.sha) || deployment.creator?.login !== 'github-actions[bot]') {
    core.warning('No verified preview deployment.');
    return;
  }
  if (recorded) {
    const owner = deployment.payload;
    if (deployment.task !== task || deployment.ref !== deployment.sha ||
        owner?.repository_id !== pr.base.repo.id || owner.pr !== pr.number ||
        owner.prefix !== `pr-${pr.number}/`) return;
  } else if (deployment.ref !== pr.head.ref || deployment.task !== 'deploy') return;
  const { data: statuses } = await github.rest.repos.listDeploymentStatuses({
    ...context.repo, deployment_id: deployment.id, per_page: 1,
  });
  const status = statuses[0];
  if (recorded) {
    if (status?.state === 'inactive' && status.creator?.login === 'github-actions[bot]' &&
        status.description === removedPreview && status.environment_url === previewURL(pr.number)) return;
    return deployment.id;
  }
  if (status?.state === 'success' && status.creator?.login === 'github-actions[bot]' &&
      status.environment === 'preview' && status.environment_url === previewURL(pr.number)) return deployment.id;
  core.warning('Legacy deployment has no verified successful PR preview URL.');
}

async function cleanupTarget(args, number, expectedSHA) {
  const pr = await resolveClosed(args);
  if (!pr || pr.number !== number || pr.head.sha !== expectedSHA) return;
  return ownedDeployment(args, pr);
}

async function cleanup(args, number, expectedSHA, deploymentID) {
  const { github, context, exec } = args;
  if (!isNumber(deploymentID) || await cleanupTarget(args, number, expectedSHA) !== deploymentID) return;
  // Re-read after the deployment lookup. A queued close signal can outlive a reopen.
  const live = await resolveClosed(args);
  if (!live || live.number !== number || live.head.sha !== expectedSHA) return;
  if (!process.env.S3_BUCKET_NAME) throw new Error('Missing preview bucket');
  await exec.exec('aws', ['s3', 'rm', `s3://${process.env.S3_BUCKET_NAME}/pr-${number}/`,
    '--recursive', '--only-show-errors']);
  await github.rest.repos.createDeploymentStatus({ ...context.repo, deployment_id: deploymentID,
    state: 'inactive', description: removedPreview, auto_inactive: false, environment: 'preview', environment_url: previewURL(number) });
}

async function run(args, env) {
  switch (env.PREVIEW_OPERATION) {
    case 'verify-build':
      args.core.setOutput('current', await currentBuild(args));
      return;
    case 'resolve-closed': {
      const pr = await resolveClosed(args);
      if (pr) {
        args.core.setOutput('number', pr.number);
        args.core.setOutput('sha', pr.head.sha);
      }
      return;
    }
    case 'cleanup-target': {
      const id = await cleanupTarget(args, Number(env.PR_NUMBER), env.EXPECTED_SHA);
      if (id) args.core.setOutput('deployment', id);
      return;
    }
    case 'cleanup':
      await cleanup(args, Number(env.PR_NUMBER), env.EXPECTED_SHA, Number(env.DEPLOYMENT_ID));
      return;
    default:
      throw new Error('Unknown website preview operation');
  }
}

module.exports = { cleanup, cleanupTarget, resolveClosed, run };
