import assert from 'node:assert/strict';
import { chmod, mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { spawnSync } from 'node:child_process';
import test from 'node:test';

// Exercise the workflow's actual shell, with a fake remote and version tracker.
test('release pin guard preserves the newest version', { skip: process.platform === 'win32' }, async t => {
  const workflow = await readFile('.github/workflows/release-distribution.yml', 'utf8');
  const step = workflow.split('      - name: "Update manifests and CI pins from the resolved atmos version"')[1];
  assert.ok(step);
  const block = step.split('        run: |\n')[1]?.split('\n      - name: "Generate a token"')[0];
  assert.ok(block);
  const script = block.split('\n').map(line => line.startsWith('          ') ? line.slice(10) : line).join('\n');
  const dir = await mkdtemp(join(tmpdir(), 'atmos-release-pin-test-'));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const bin = join(dir, 'bin');
  await mkdir(bin);
  await writeFile(join(bin, 'atmos'), `#!/bin/bash
if [ "$1" = --chdir ]; then echo "$PENDING"; exit 0; fi
if [ "$3" = get ]; then
  n=0; [ ! -f "$COUNT" ] || n=$(cat "$COUNT"); n=$((n+1)); echo "$n" > "$COUNT"
  if [ "$n" = 1 ]; then echo "$PREVIOUS"; else echo "$CURRENT"; fi
elif [ "$3" = update ]; then echo update >> "$LOG"
elif [ "$3" = apply ]; then echo apply >> "$LOG"
else exit 1; fi
`);
  await writeFile(join(bin, 'git'), `#!/bin/bash
echo "$*" >> "$LOG"
case "$1" in
  ls-remote) exit "$REMOTE_STATUS" ;;
  fetch|restore) exit 0 ;;
  show) echo fixture ;;
  *) exit 1 ;;
esac
`);
  await chmod(join(bin, 'atmos'), 0o755);
  await chmod(join(bin, 'git'), 0o755);
  const cases = [
    { previous: 'v1.235.0', current: 'v1.234.9', remote: 2, restore: true, result: 'v1.235.0' },
    { previous: 'v1.235.0', current: 'v1.236.0', remote: 2, result: 'v1.236.0' },
    { previous: 'v1.235.0', current: 'v1.235.0', remote: 2, restore: true, result: 'v1.235.0' },
    { previous: 'v1.235.0', current: 'v1.236.0', remote: 0, pending: 'v1.237.0', restore: true, skip: true },
    { previous: 'v1.235.0', current: 'v1.237.0', remote: 0, pending: 'v1.236.0', result: 'v1.237.0' },
    { previous: 'v1.235.0', current: 'v1.236.0', remote: 128, status: 128 },
    { previous: 'v1.235.0', current: 'v1.236.0-rc.1', remote: 2, status: 1 },
  ];
  for (const [i, c] of cases.entries()) {
    const output = join(dir, `output-${i}`), envFile = join(dir, `env-${i}`), log = join(dir, `log-${i}`);
    await writeFile(output, ''); await writeFile(envFile, ''); await writeFile(log, '');
    const env = { ...process.env, PATH: `${bin}:${process.env.PATH}`, RUNNER_TEMP: dir,
      GITHUB_OUTPUT: output, GITHUB_ENV: envFile, LOG: log, COUNT: join(dir, `count-${i}`),
      PREVIOUS: c.previous, CURRENT: c.current, REMOTE_STATUS: String(c.remote), PENDING: c.pending ?? '' };
    const result = spawnSync('bash', ['-eo', 'pipefail', '-c', script], { env, encoding: 'utf8' });
    assert.equal(result.status, c.status ?? 0, result.stderr);
    const events = await readFile(log, 'utf8');
    assert.equal(events.includes('restore -- versions.lock.yaml'), !!c.restore);
    assert.equal(events.includes('apply'), !c.skip && !c.status);
    assert.equal((await readFile(output, 'utf8')).includes('skip=true'), !!c.skip);
    if (c.result) assert.match(await readFile(envFile, 'utf8'), new RegExp(`PLUGIN_VERSION=${c.result.replaceAll('.', '\\.')}`));
  }
});
