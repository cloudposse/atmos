// Called only from the trusted workflow revision. Pull request data is input, never code.
const shaPattern = /^[0-9a-f]{40}$/;
const isNumber = n => Number.isSafeInteger(n) && n > 0;
const previewURL = n => `https://pr-${n}.atmos-docs.ue2.dev.plat.cloudposse.org`;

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

// Start from the newest deployment of this branch, even when it has a different
// SHA. An older success cannot authorize deletion of the current preview.
async function ownedDeployment({ github, context, core }, pr) {
  const { data: deployments } = await github.rest.repos.listDeployments({
    ...context.repo, environment: 'preview', ref: pr.head.ref, per_page: 1,
  });
  const deployment = deployments[0];
  if (!deployment || !isNumber(deployment.id) || deployment.environment !== 'preview' ||
      deployment.sha !== pr.head.sha || deployment.ref !== pr.head.ref ||
      deployment.creator?.login !== 'github-actions[bot]') {
    core.warning('No current preview deployment with a verified ref and SHA.');
    return;
  }
  const { data: statuses } = await github.rest.repos.listDeploymentStatuses({
    ...context.repo, deployment_id: deployment.id, per_page: 1,
  });
  const status = statuses[0];
  if (status?.state === 'inactive') return;
  if (status?.state !== 'success' || status.creator?.login !== 'github-actions[bot]' ||
      status.environment !== 'preview' || status.environment_url !== previewURL(pr.number)) {
    core.warning('The latest deployment status does not prove ownership of this PR preview.');
    return;
  }
  return deployment.id;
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
    state: 'inactive', auto_inactive: false, environment: 'preview', environment_url: previewURL(number) });
}

module.exports = { cleanup, cleanupTarget, resolveClosed };
