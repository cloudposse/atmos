import { test } from 'node:test';
import assert from 'node:assert/strict';
import { compile } from '@mdx-js/mdx';
import plugin from './index.js';

async function convert(yaml, meta = 'stack-example') {
  const tree = { children: [{ type: 'code', lang: 'yaml', meta, value: yaml }] };
  await plugin()(tree, { fail(message) { throw new Error(message); } });
  return tree.children[0];
}

test('the YAML source produces native component blocks and namespaced calls', async () => {
  const yaml = [
    'components:', '  terraform:', '    app:', '      vars:',
    '        region: !env AWS_REGION',
    '        cidr: !terraform.state network production .cidr',
    '        root: !repo-root',
    '        query: !terraform.state network prod .subnets | keys',
    '        quoted: "!env AWS_REGION"',
    '        list: !append [a, b]',
    '        escaped: \'${x} %{text}\'',
  ].join('\n');
  const result = await convert(yaml);
  assert.equal(result.attributes[0].value, yaml);
  const hcl = result.attributes[1].value;
  for (const fragment of [
    'component "app" {', 'region = atmos::env("AWS_REGION")',
    'cidr = atmos::terraform::state("network", "production", ".cidr")',
    'root = atmos::repo-root()', 'query = atmos::terraform::state("network prod .subnets | keys")',
    'quoted = "!env AWS_REGION"', 'list = atmos::append(["a", "b"])',
    'escaped = "$${x} %%{text}"',
  ]) assert.ok(hcl.includes(fragment), hcl);
  const mdx = await compile('```yaml stack-example\n' + yaml + '\n```', {remarkPlugins: [plugin]});
  assert.match(String(mdx), /StackExample/);
});

test('only opted-in examples are converted and unsupported input fails the build', async () => {
  assert.equal((await convert('a: !foreign x', '')).type, 'code');
  await assert.rejects(convert('vars: {a: !foreign x}'), /Unsupported stack example tag/);
  await assert.rejects(convert('vars: ['), /flow sequence/i);
  await assert.rejects(convert('vars: {a: !env [X]}'), /Unsupported collection/);
});
