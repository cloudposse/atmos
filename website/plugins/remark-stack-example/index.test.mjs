import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { parseDocument } from 'yaml';
import { compile } from '@mdx-js/mdx';
import plugin from './index.js';

async function convert(yaml, meta = 'stack-example', auto = false) {
  const tree = { children: [{ type: 'code', lang: 'yaml', meta, value: yaml }] };
  await plugin()(tree, { data: {frontMatter: auto ? {stackExamples: 'auto'} : {}}, fail(message) { throw new Error(message); } });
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

test('explicit YAML core scalar tags preserve resolved types', async () => {
  const yaml = 'vars: {version: !!str 1.0, replicas: !!int 0x10, ratio: !!float 1.25, enabled: !!bool false, value: !!null null}';
  const hcl = (await convert(yaml)).attributes[1].value;
  for (const fragment of ['version = "1.0"', 'replicas = 16', 'ratio = 1.25', 'enabled = false', 'value = null']) {
    assert.ok(hcl.includes(fragment), hcl);
  }
});

test('component groups can include external definitions alongside inline components', async () => {
  const yaml = 'components: {terraform: {app: !include ./app.yaml, network: {vars: {cidr: "10.0.0.0/8"}}}, helmfile: {dns: {}}}';
  const hcl = (await convert(yaml)).attributes[1].value;
  assert.match(hcl, /terraform = \{/);
  assert.ok(hcl.includes('"app" = atmos::include("./app.yaml")'), hcl);
  assert.ok(hcl.includes('"network" = {'), hcl);
  assert.ok(hcl.includes('component "dns" {'), hcl);
});

test('only opted-in examples are converted and unsupported input fails the build', async () => {
  assert.equal((await convert('a: !foreign x', '')).type, 'code');
  await assert.rejects(convert('vars: {a: !foreign x}'), /Unsupported stack example tag/);
  await assert.rejects(convert('vars: ['), /flow sequence/i);
  await assert.rejects(convert('vars: {a: !env [X]}'), /Unsupported collection/);
});

test('stack filename detection preserves the title and respects exceptions', async () => {
  const yaml = 'vars: {stage: dev}';
  const meta = 'title="stacks/catalog/network.yml"';
  const result = await convert(yaml, meta);
  assert.equal(result.name, 'StackExample');
  assert.equal(result.attributes.find(a => a.name === 'title').value, 'stacks/catalog/network.yml');
  for (const excluded of [
    meta + ' no-stack-example', meta + ' {2}', 'title="atmos.yaml"',
    'title="other/stacks.txt"', 'title="stacks/workflows/demo.yaml"', 'title="stacks/demo.yaml.tmpl"',
  ]) assert.equal((await convert(yaml, excluded, true)).type, 'code');
});

test('automatic detection falls back to the original source for unsupported YAML', async () => {
  for (const yaml of [
    'vars: &defaults {a: b}', 'vars: {a: &x value, b: *x}', 'vars: !foreign x',
    'vars: [', '{{ if .enabled }}\nvars: {}\n{{ end }}',
  ]) {
    const result = await convert(yaml, 'title="stacks/dev.yaml"');
    assert.equal(result.type, 'code');
    assert.equal(result.value, yaml);
    await assert.rejects(convert(yaml));
  }
});

test('page detection requires component definitions and skips existing tab groups', async () => {
  const yaml = 'components: {terraform: {app: {vars: {stage: dev}}}}';
  assert.equal((await convert(yaml, '', true)).name, 'StackExample');
  assert.equal((await convert(yaml, '')).type, 'code');
  for (const source of ['vars: {a: b}', 'settings: {a: b}', 'components: {terraform: {base_path: modules}}', 'components: {terraform: {init: {flags: []}}}']) {
    assert.equal((await convert(source, '', true)).type, 'code');
  }
  const tabbed = '<Tabs>\n<TabItem value="yaml">\n\n```yaml title="stacks/dev.yaml"\n' + yaml + '\n```\n\n</TabItem>\n</Tabs>';
  assert.doesNotMatch(String(await compile(tabbed, {remarkPlugins:[plugin]})), /StackExample/);
});

test('the unmarked stack overview example compiles using Docusaurus frontmatter', async () => {
  const source = await readFile(new URL('../../docs/stacks/stacks.mdx', import.meta.url), 'utf8');
  const [, header, content] = source.split(/^---$/m);
  const frontMatter = parseDocument(header).toJS();
  const result = await compile({value: content, data: {frontMatter}}, {remarkPlugins: [plugin]});
  assert.match(String(result), /atmos::terraform::state/);
});
