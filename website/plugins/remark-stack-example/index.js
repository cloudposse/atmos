// Build the alternate example at compile time. Tags are read as data, never executed.
const { parseDocument, isMap, isSeq, isScalar, isAlias, visit: visitYaml } = require('yaml');

function quote(text) {
  return JSON.stringify(text).replace(/\\\\|\\b|\\f/g, escape =>
    ({ '\\b': '\\u0008', '\\f': '\\u000c' }[escape] ?? escape));
}

function stringExpr(text) {
  return quote(text.replace(/([$%])\{/g, '$1$1{'));
}

// These YAML core tags already have primitive values representable in HCL.
const coreScalarTags = new Set(['str', 'bool', 'int', 'float', 'null'].map(type => 'tag:yaml.org,2002:' + type));

function keyName(key) {
  if (!isScalar(key) || typeof key.value !== 'string' || (key.tag && key.tag !== 'tag:yaml.org,2002:str')) {
    throw new Error('Stack examples require string keys');
  }
  return key.value;
}

function expression(node, indent, functions, tagged = true) {
  const child = indent + '  ';
  if (tagged && node?.tag && !(isScalar(node) && coreScalarTags.has(node.tag))) {
    const name = node.tag.slice(1);
    if (!functions.has(name)) throw new Error('Unsupported stack example tag: ' + node.tag);
    let args;
    if (isScalar(node)) {
      if (name === 'append') throw new Error('Expected a sequence for !append');
      const raw = node.source ?? '';
      // Preserve complex queries and shell arguments as one complete YAML payload.
      args = !raw ? [] : [raw];
      if (['terraform.state', 'terraform.output', 'env', 'random'].includes(name) &&
          /^[\w./-]+(?: [\w./-]+)+$/.test(raw)) args = raw.split(' ');
      args = args.map(stringExpr);
    } else {
      if (!['literal', 'append', 'ci.labels'].includes(name) || (isMap(node) && name !== 'literal')) {
        throw new Error('Unsupported collection for ' + node.tag);
      }
      args = [expression(node, indent, functions, false)];
    }
    return 'atmos::' + name.replaceAll('.', '::') + '(' + args.join(', ') + ')';
  }
  if (isMap(node)) {
    const entries = node.items.map(({key, value}) =>
      child + stringExpr(keyName(key)) + ' = ' + expression(value, child, functions));
    return entries.length ? '{\n' + entries.join('\n') + '\n' + indent + '}' : '{}';
  }
  if (isSeq(node)) return '[' + node.items.map(item => expression(item, indent, functions)).join(', ') + ']';
  if (node == null) return 'null';
  if (!isScalar(node)) throw new Error('Expand YAML aliases before converting a stack example');
  const value = node.value;
  if (typeof value === 'string') return stringExpr(value);
  if (typeof value === 'number' && !Number.isFinite(value)) throw new Error('HCL requires finite numbers');
  return String(value);
}

// Only the manifest and component levels introduce blocks. Arbitrary nested
// variable names are object keys, including names containing dots or spaces.
function body(map, indent, level, functions) {
  if (!isMap(map)) throw new Error('Expected a stack manifest mapping');
  return map.items.map(({key, value}) => {
    const name = keyName(key);
    const component = level === 'group';
    const label = component ? 'component ' + quote(name) : name;
    if (!component && !/^[A-Za-z_][\w-]*$/.test(name)) throw new Error('Invalid manifest attribute: ' + name);
    if (isMap(value) && !value.tag && ['root', 'components', 'group', 'component'].includes(level)) {
      const next = component ? 'component' : level === 'components' ? 'group' :
        level === 'root' && name === 'components' ? 'components' : 'fields';
      // Tagged component entries need expression syntax, including !include.
      if (next === 'group' && value.items.some(({value: entry}) => !isMap(entry) || entry.tag)) {
        return indent + name + ' = ' + expression(value, indent, functions);
      }
      // Fields with arbitrary keys are rendered as an object expression.
      if (next !== 'fields' || value.items.every(({key}) => /^[A-Za-z_][\w-]*$/.test(keyName(key)))) {
        return indent + label + ' {\n' + body(value, indent + '  ', next, functions) + '\n' + indent + '}';
      }
    }
    if (component) throw new Error('Expected a component mapping for ' + name);
    return indent + name + ' = ' + expression(value, indent, functions);
  }).join('\n');
}

// A stack component group maps component names to their configuration. CLI
// configuration also has components.terraform, but its values include settings
// such as base_path and command.
function hasComponentDefinitions(root) {
  if (!isMap(root) || ['base_path', 'stacks', 'plugins', 'toolchain'].some(key => root.has(key))) return false;
  const groups = root.get('components', true);
  const componentFields = ['vars', 'env', 'metadata', 'settings', 'backend', 'dependencies', 'hooks', 'providers'];
  return isMap(groups) && groups.items.some(({value: group}) =>
    isMap(group) && group.items.every(({value}) => isMap(value)) &&
    group.items.some(({value}) => componentFields.some(key => value.has(key))));
}

function convertFence(node, auto, functions, file) {
  const meta = node.meta ?? '';
  const titleMatch = /(?:^|\s)title=(["'])(.*?)\1(?=\s|$)/.exec(meta);
  const title = titleMatch?.[2];
  const flags = meta.replace(titleMatch?.[0] ?? '', '').trim().split(/\s+/).filter(Boolean);
  const explicit = flags.includes('stack-example');
  if (flags.includes('no-stack-example')) return node;
  const stackPath = /(?:^|\/)stacks\/(?:[^/]+\/)*[^/]+\.ya?ml$/i.test(title ?? '') &&
    !/(?:^|\/)(?:workflows\/|atmos\.ya?ml$)/i.test(title);
  if (!explicit && !stackPath && (!auto || title)) return node;
  // Preserve authored presentation such as line ranges on its original fence.
  if (!explicit && flags.length) return node;

  try {
    const document = parseDocument(node.value, { intAsBigInt: true });
    if (document.errors.length) throw document.errors[0];
    if (!explicit && !stackPath && !hasComponentDefinitions(document.contents)) return node;
    if (/^\s*{{/m.test(node.value)) throw new Error('Raw Go template directives require a YAML example');
    visitYaml(document, (_, item) => {
      if (item?.anchor || isAlias(item)) throw new Error('YAML anchors and aliases require a YAML example');
    });
    const hcl = body(document.contents, '', 'root', functions);
    const props = {yaml: node.value, hcl};
    if (title) props.title = title;
    return {
      type: 'mdxJsxFlowElement', name: 'StackExample', children: [],
      attributes: Object.entries(props).map(([name, value]) => ({ type: 'mdxJsxAttribute', name, value })),
    };
  } catch (error) {
    if (explicit) file.fail(error.message, node);
    return node;
  }
}

module.exports = function remarkStackExample() {
  return async (tree, file) => {
    const { stackFunctionNames } = await import('../../src/components/YamlFunctionAvailability/availability.mjs');
    const auto = file.data?.frontMatter?.stackExamples === 'auto';
    function visit(parent) {
      for (const [i, node] of (parent.children ?? []).entries()) {
        if (['Tabs', 'TabItem', 'StackExample'].includes(node.name)) continue;
        if (node.type === 'code' && ['yaml', 'yml'].includes(node.lang)) {
          parent.children[i] = convertFence(node, auto, stackFunctionNames, file);
        } else {
          visit(node);
        }
      }
    }
    visit(tree);
  };
};
