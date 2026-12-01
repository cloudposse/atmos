// Build the alternate example at compile time. Tags are read as data, never executed.
const { parseDocument, isMap, isSeq, isScalar } = require('yaml');

function quote(text) {
  return JSON.stringify(text).replace(/\\\\|\\b|\\f/g, escape =>
    ({ '\\b': '\\u0008', '\\f': '\\u000c' }[escape] ?? escape));
}

function stringExpr(text) {
  return quote(text.replace(/([$%])\{/g, '$1$1{'));
}

function keyName(key) {
  if (!isScalar(key) || typeof key.value !== 'string' || key.tag) {
    throw new Error('Stack examples require untagged string keys');
  }
  return key.value;
}

function expression(node, indent, functions, tagged = true) {
  const child = indent + '  ';
  if (tagged && node?.tag) {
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
      // Fields with arbitrary keys are rendered as an object expression.
      if (next !== 'fields' || value.items.every(({key}) => /^[A-Za-z_][\w-]*$/.test(keyName(key)))) {
        return indent + label + ' {\n' + body(value, indent + '  ', next, functions) + '\n' + indent + '}';
      }
    }
    if (component) throw new Error('Expected a component mapping for ' + name);
    return indent + name + ' = ' + expression(value, indent, functions);
  }).join('\n');
}

module.exports = function remarkStackExample() {
  return async (tree, file) => {
    const { stackFunctionNames } = await import('../../src/components/YamlFunctionAvailability/availability.mjs');
    function visit(parent) {
      for (const [i, node] of (parent.children ?? []).entries()) {
        if (node.type !== 'code' || !['yaml', 'yml'].includes(node.lang) || !node.meta?.split(/\s+/).includes('stack-example')) {
          visit(node);
          continue;
        }
        try {
          const document = parseDocument(node.value, { intAsBigInt: true });
          if (document.errors.length) throw document.errors[0];
          const hcl = body(document.contents, '', 'root', stackFunctionNames);
          parent.children[i] = {
            type: 'mdxJsxFlowElement', name: 'StackExample', children: [],
            attributes: Object.entries({yaml: node.value, hcl}).map(([name, value]) =>
              ({ type: 'mdxJsxAttribute', name, value })),
          };
        } catch (error) {
          file.fail(error.message, node);
        }
      }
    }
    visit(tree);
  };
};
