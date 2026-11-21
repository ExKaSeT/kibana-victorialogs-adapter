import ts from 'typescript';
import { parseAllDocuments } from 'yaml';

export function formatFor(file) {
  if (/\.ya?ml$/.test(file)) return 'rest-yaml';
  if (/\.csv-spec(?:-ignored)?$/.test(file)) return 'esql-csv';
  if (file.endsWith('.java')) return 'java';
  if (/\.gradle(?:\.kts)?$/.test(file)) return 'gradle';
  if (/\/scout[^/]*\//i.test(file)) return 'scout';
  if (/\/(?:functional[^/]*|api_integration[^/]*)\//.test(file)) return 'ftr';
  return 'jest';
}

function yaml(source) {
  const setup = [];
  const teardown = [];
  const cases = [];
  for (const document of parseAllDocuments(source, { intAsBigInt: true })) {
    if (document.errors.length) throw new Error(document.errors.map(({ message }) => message).join('\n'));
    const data = JSON.parse(JSON.stringify(document.toJS(), (_, value) => {
      if (typeof value !== 'bigint') return value;
      return Number.isSafeInteger(Number(value)) ? Number(value) : { integer: value.toString() };
    }) ?? 'null');
    for (const [name, steps] of Object.entries(data ?? {})) {
      if (!Array.isArray(steps)) throw new Error(`Expected an ordered list for "${name}"`);
      if (name === 'setup' || name === 'teardown') {
        (name === 'setup' ? setup : teardown).push(...steps);
        continue;
      }
      const prerequisites = steps.filter((step) => step.requires || step.skip).map((step) => step.requires ?? step.skip);
      const actions = steps.flatMap((step, index) => Object.keys(step.do ?? {})
        .filter((key) => !/^(?:catch|warnings.*|allowed_warnings.*|headers|node_selector)$/.test(key))
        .map((operation) => ({ index, operation })));
      const assertions = steps.flatMap((step, index) => Object.entries(step)
        .filter(([type, value]) => !['requires', 'skip', 'set', 'transform_and_set'].includes(type) && (type !== 'do' || value.catch))
        .map(([type, value]) => ({ index, type: type === 'do' ? 'catch' : type, expected: type === 'do' ? value.catch : value })));
      cases.push({ name, steps, actions, assertions, prerequisites });
    }
  }
  return { cases, setup, teardown };
}

function propertyChain(node) {
  if (ts.isIdentifier(node)) return [node.text];
  if (ts.isPropertyAccessExpression(node)) return [...propertyChain(node.expression), node.name.text];
  return [];
}

function javascript(file, source) {
  const tree = ts.createSourceFile(file, source, ts.ScriptTarget.Latest, true);
  const cases = [];
  const issues = tree.parseDiagnostics.map(({ messageText }) => ({
    reason: ts.flattenDiagnosticMessageText(messageText, '\n'),
  }));
  const registrations = [];
  const dependencies = new Set();
  const aliases = new Map();
  const roots = /^(?:test|it|specify|describe|suite|context|spaceTest|spaceTestWithRole|globalTest|apiTest|scoutTest)$/;
  const line = (node) => tree.getLineAndCharacterOfPosition(node.getStart(tree)).line + 1;
  for (const statement of tree.statements) {
    if (!ts.isImportDeclaration(statement)) continue;
    dependencies.add(statement.moduleSpecifier.text);
    const imports = statement.importClause?.namedBindings;
    if (imports && ts.isNamedImports(imports)) {
      for (const { name, propertyName } of imports.elements) aliases.set(name.text, propertyName?.text ?? name.text);
    }
  }
  function visit(node, group = [], prerequisites = [], current) {
    if (ts.isCallExpression(node)) {
      const parameterized = ts.isCallExpression(node.expression) || ts.isTaggedTemplateExpression(node.expression);
      const callee = parameterized ? (node.expression.expression ?? node.expression.tag) : node.expression;
      const [head, ...parts] = propertyChain(callee);
      const base = aliases.get(head) ?? head;
      const title = node.arguments[0];
      const literal = title && ts.isStringLiteralLike(title);
      const groupCall = /^(?:describe|suite|context)$/.test(base) || parts.includes('describe');
      if (['loadTestFile', 'loadTestFiles', 'getService', 'getPageObjects'].some((name) => [head, ...parts].includes(name))) {
        registrations.push({ call: [head, ...parts].join('.'), line: line(node), arguments: node.arguments.map((arg) => arg.getText(tree)) });
        if (parts.some((part) => /^loadTestFiles?$/.test(part)) && !literal) {
          issues.push({ line: line(node), group, reason: 'dynamic_test_file_registration' });
        }
      }
      if (roots.test(base) && (groupCall || parts.length === 0 || parts.some((part) => /^(?:skip|fixme|todo|only|each|serial|parallel)$/.test(part)))) {
        if (literal || parameterized || node.arguments.some((arg) => ts.isArrowFunction(arg) || ts.isFunctionExpression(arg))) {
          const conditions = [...prerequisites, ...parts.filter((part) => /^(?:skip|fixme|todo|only)$/.test(part))
            .map((part) => ({ modifier: part, line: line(node) }))];
          if (!literal || parameterized) issues.push({ line: line(node), group, reason: 'dynamic_or_parameterized_registration' });
          if (groupCall) {
            const nested = [...group, literal ? title.text : title?.getText(tree) ?? '<dynamic>'];
            ts.forEachChild(node, (child) => visit(child, nested, conditions));
            return;
          }
          if (literal) {
            const entry = { name: title.text, group, line: line(node), prerequisites: conditions, assertions: [], actions: [] };
            if (parameterized) entry.parameterization = node.expression.getText(tree);
            cases.push(entry);
            ts.forEachChild(node, (child) => visit(child, group, conditions, entry));
            return;
          }
        }
      }
      if (current && (base === 'expect' || base === 'expectAsync' || base === 'assert')) {
        let expression = node;
        while (expression.parent && (ts.isPropertyAccessExpression(expression.parent) ||
          ts.isCallExpression(expression.parent)) && expression.parent.expression === expression) expression = expression.parent;
        current.assertions.push({ line: line(node), expression: expression.getText(tree) });
      }
      if (current && /^(?:expect|assert|verify|find|navigate|setTime|load|search|post|get|delete|click)/i.test(parts.at(-1) ?? '')) {
        current.actions.push({ line: line(node), call: [head, ...parts].join('.') });
      }
    }
    ts.forEachChild(node, (child) => visit(child, group, prerequisites, current));
  }
  visit(tree);
  return { cases, issues, registrations, dependencies: [...dependencies].sort() };
}

function java(source) {
  // Mask comments and literals before finding method boundaries.
  const masked = source.replace(/\/\*[\s\S]*?\*\/|\/\/[^\r\n]*|"""[\s\S]*?"""|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'/g,
    (part) => part.replace(/[^\r\n]/g, ' '));
  const group = /\bclass\s+(\w+)(?:\s+extends\s+([\w.]+))?/.exec(masked);
  const cases = [];
  const issues = [];
  const methods = /((?:^[ \t]*@[^\n]+\n)*)^[ \t]*(?:(?:public|protected|private|final)\s+)*void\s+(\w+)\s*\([^)]*\)\s*(?:throws[^{]+)?\{/gm;
  for (const match of masked.matchAll(methods)) {
    const [, annotations, name] = match;
    if (!/^test[A-Z_]/.test(name) && !/@(?:Test|ParameterizedTest)\b/.test(annotations)) continue;
    const start = match.index + match[0].length;
    let end = start;
    let depth = 1;
    while (end < masked.length && depth) {
      if (masked[end] === '{') depth++;
      if (masked[end] === '}') depth--;
      end++;
    }
    const body = source.slice(start, end - 1);
    const line = source.slice(0, match.index).split('\n').length;
    const prerequisites = source.slice(match.index, match.index + annotations.length).trim().split('\n').map((value) => value.trim()).filter(Boolean);
    const assertions = [...body.matchAll(/\b((?:assert|assume|expect)[A-Z]\w*\([^;]+);/g)].map((value) => ({ expression: value[1] }));
    if (/@(?:Parameters|ParameterizedTest)/.test(annotations) || depth) issues.push({ line, reason: 'unresolved_java_registration' });
    cases.push({ name, line, group: group ? [group[1]] : [], prerequisites, assertions, actions: [] });
  }
  if (group?.[2] && !/^(?:ESTestCase|ESIntegTestCase)$/.test(group[2])) {
    issues.push({ group: [group[1]], parent: group[2], reason: 'java_inheritance_not_resolved' });
  }
  return { cases, issues };
}

function esql(file, source) {
  const cases = [];
  const issues = [];
  const lines = source.split(/\r?\n/);
  let block = [];
  let line;
  function record() {
    if (!block.length) return;
    const [title, ...body] = block;
    const [name, ...conditions] = title.split('#');
    const boundary = body.findIndex((value) => /;\s*$/.test(value));
    if (boundary < 0 || !name.trim()) {
      issues.push({ line, reason: 'incomplete_esql_spec_block' });
    } else {
      cases.push({
        name: name.trim(), line,
        prerequisites: [...conditions, ...(file.endsWith('-ignored') ? ['ignored specification'] : [])],
        actions: [{ operation: 'esql.query', query: body.slice(0, boundary + 1).join('\n') }],
        assertions: [{ type: 'table', expected: body.slice(boundary + 1).join('\n').trim() }],
      });
    }
    block = [];
  }
  for (const [index, raw] of lines.entries()) {
    const value = raw.trim();
    if (!value || value.startsWith('//')) continue;
    if (value === ';') {
      record();
    } else {
      if (!block.length) line = index + 1;
      block.push(raw);
    }
  }
  record();
  return { cases, issues };
}

export function parseFile(format, file, source) {
  if (format === 'rest-yaml') return yaml(source);
  if (format === 'java') return java(source);
  if (format === 'esql-csv') return esql(file, source);
  if (format === 'gradle') {
    const registrations = source.split(/\r?\n/).flatMap((value, index) =>
      /(?:testClusters|sourceSets|(?:register|named)\(|apply plugin:).*test/i.test(value)
        ? [{ line: index + 1, expression: value.trim() }] : []);
    return { cases: [], registrations };
  }
  return javascript(file, source);
}
