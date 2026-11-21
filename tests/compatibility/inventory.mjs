import { createHash } from 'node:crypto';
import { mkdir, readFile, readdir, writeFile } from 'node:fs/promises';
import { join, resolve } from 'node:path';
import { formatFor, parseFile } from './inventory-formats.mjs';
import { classify, potentiallyRelevant, requirements } from './inventory-rules.mjs';
import { readSource, revisions } from './inventory-source.mjs';
import { junitKey, readJUnit } from './inventory-junit.mjs';

const schemaVersion = 1;
const registrationEvidence = [
  ['KQL Jest', (row) => row.format === 'jest' && row.file.includes('/kbn-es-query/src/kuery/')],
  ['Lens Inspector', (row) => row.format === 'ftr' && /\/lens\/.*\/inspector\.ts$/.test(row.file)],
  ['Scout Dashboard', (row) => row.format === 'scout' && row.file.endsWith('/dashboard_search_by_value.spec.ts')],
  ['Aggregation YAML', (row) => row.format === 'rest-yaml' && row.file.startsWith('modules/aggregations/')],
  ['Java search IT', (row) => row.format === 'java' && /\/internalClusterTest\/.*\/SearchAfterIT\.java$/.test(row.file)],
  ['Skipped Dashboard FTR', (row) => row.file.endsWith('/embeddable_rendering.ts') && row.registration === 'upstream_skipped'],
  ['Shared filter compiler', (row) => row.file.endsWith('/es_query/from_filters.test.ts')],
  ['Data Views conflict diagnostics', (row) => row.file.endsWith('/fields_for_wildcard_route/conflicts.ts')],
  ['Search session completion', (row) => row.file.endsWith('/session_completion.spec.ts')],
  ['Async lifecycle', (row) => row.file.endsWith('/async_search/10_basic.yml') && row.assertions.some(({ expected }) => expected?.completion_status === 200)],
];

function identifier(project, file, group, name) {
  return createHash('sha256').update(JSON.stringify([project, file, group, name])).digest('hex').slice(0, 24);
}

function sourceIndex(cases) {
  const index = new Map();
  for (const [id, { source, profile, reference }] of Object.entries(cases)) {
    for (const item of [source, ...(source.additionalSources ?? [])]) {
      const match = /github\.com\/elastic\/(kibana|elasticsearch)\/blob\/([a-f0-9]{40})\/([^#]+)/.exec(item.url ?? '');
      const project = match?.[1] ?? Object.keys(revisions).find((name) => revisions[name] === item.sha);
      const file = match?.[3] ?? item.file;
      if (!project || !file || (match?.[2] ?? item.sha) !== revisions[project]) continue;
      const key = `${project}:${file}`;
      const links = index.get(key) ?? [];
      links.push({ id, ...(item.name && { name: item.name }), profile: profile ?? 'classic', referenceOnly: Boolean(reference) });
      index.set(key, links);
    }
  }
  return index;
}

async function reports(root, cases) {
  const results = new Map();
  const directories = await readdir(root, { withFileTypes: true }).catch((error) => {
    if (error.code === 'ENOENT') return [];
    throw error;
  });
  for (const entry of directories.sort((a, b) => a.name < b.name ? -1 : a.name > b.name ? 1 : 0)) {
    if (!entry.isDirectory()) continue;
    try {
      const report = JSON.parse(await readFile(join(root, entry.name, 'coverage-report.json'), 'utf8'));
      if (report.schemaVersion !== 1 || report.kibana !== '8.19.25' || report.elasticsearch !== '8.19.25') continue;
      for (const result of report.results ?? []) {
        if (!Object.hasOwn(cases, result.id)) continue;
        results.set(result.id, {
          report: `${entry.name}/coverage-report.json`, revision: report.adapterRevision,
          workingTree: report.adapterStatus, baseline: result.baseline?.status, candidate: result.candidate?.status,
        });
      }
    } catch (error) {
      if (error.code !== 'ENOENT') throw error;
    }
  }
  return results;
}

function upstreamSkipped(entry) {
  return entry.prerequisites.some((condition) => /^(?:skip|fixme|todo)$/.test(condition.modifier) ||
    (typeof condition === 'string' && /^(?:@Ignore|@Disabled|ignored specification)/.test(condition)));
}

function add(counts, key) {
  counts[key] = (counts[key] ?? 0) + 1;
}

async function scan(project, root, links, entries, blockers, probes, registrationsByKey, mappings) {
  const stats = { filesRead: 0, filesWithCases: 0, filesNeedingReview: 0, formats: {}, classes: {}, registrations: {} };
  for await (const { file, source, total, input } of readSource(project, root)) {
    if (total !== undefined) {
      stats.trackedFiles = total;
      stats.input = input;
      continue;
    }
    const format = formatFor(file);
    const sha = revisions[project];
    const candidateAnalogues = links.get(`${project}:${file}`) ?? [];
    stats.filesRead++;
    add(stats.formats, format);
    let parsed;
    try {
      parsed = parseFile(format, file, source);
    } catch (error) {
      parsed = { cases: [], issues: [{ reason: 'parse_error', detail: error.message }] };
    }
    const { cases, setup, teardown, issues = [], registrations = [], dependencies = [] } = parsed;
    const relevant = potentiallyRelevant(project, file) || candidateAnalogues.length > 0;
    if (cases.length) stats.filesWithCases++;
    if (issues.length) stats.filesNeedingReview++;
    if (setup?.length || teardown?.length || issues.length || registrations.length || dependencies.length && relevant) {
      const id = `${project}:file:${file}`;
      entries.set(id, JSON.stringify({ schemaVersion, id, kind: 'file', sha, project, file, format, relevant, setup, teardown, issues, registrations, dependencies }));
      if (issues.length && relevant) blockers.push({ id, reason: 'unresolved_file' });
    }
    if (!cases.length && relevant && (format === 'rest-yaml' || format === 'esql-csv')) {
      blockers.push({ id: `${project}:file:${file}`, reason: 'no_named_cases' });
    }
    const occurrences = new Map();
    for (const entry of cases) {
      const key = identifier(project, file, entry.group ?? [], entry.name);
      occurrences.set(key, (occurrences.get(key) ?? 0) + 1);
      const id = `${project}:case:${key}:${occurrences.get(key)}`;
      const decision = classify(project, file, entry, candidateAnalogues);
      const registration = upstreamSkipped(entry) ? 'upstream_skipped' : entry.parameterization ? 'needs_review' : 'static_only';
      const row = { schemaVersion, id, kind: 'case', sha, project, file, format, ...entry, ...decision, registration };
      if (project === 'elasticsearch') {
        const junit = registrationsByKey.get(junitKey(file, format, entry));
        if (junit) junit.matches.push(id);
      }
      add(stats.classes, decision.class ?? 'unclassified');
      add(stats.registrations, registration);
      if (registration !== 'upstream_skipped') {
        if (decision.relevant && !decision.class) blockers.push({ id, reason: 'unclassified_assertions' });
        if (decision.class === 'REQUIRED' && (!row.assertions.length || row.assertions.some(({ analogue }) => !analogue))) {
          blockers.push({ id, reason: 'required_assertion_without_analogue' });
        }
        for (const [position, assertion] of row.assertions.entries()) {
          if (!assertion.requirement) continue;
          mappings.get(assertion.requirement).push({ id, position, analogue: assertion.analogue });
        }
      }
      for (const [probe, matches] of registrationEvidence) {
        if (!probes.has(probe) && matches(row)) probes.set(probe, { file, name: row.name, registration });
      }
      entries.set(id, JSON.stringify(row));
    }
  }
  stats.filesExcludedByPath = stats.trackedFiles - stats.filesRead;
  return stats;
}

export async function inventory(args, cases) {
  const junitPosition = args.indexOf('--junit');
  const [kibana, elasticsearch, output = 'var/compatibility/inventory', ...extra] = junitPosition < 0 ? args : args.slice(0, junitPosition);
  const junitDirectory = junitPosition < 0 ? undefined : args[junitPosition + 1];
  if (!kibana || !elasticsearch || extra.length || (junitPosition >= 0 && (!junitDirectory || args.length !== junitPosition + 2))) {
    console.error('Usage: node tests/compatibility/run.mjs inventory <kibana checkout or archive> <elasticsearch checkout or archive> [output] [--junit directory]');
    return 2;
  }
  const destination = resolve(output);
  const artifacts = resolve('var/compatibility');
  const links = sourceIndex(cases);
  const entries = new Map();
  const blockers = [];
  const sources = {};
  const probes = new Map();
  const mappings = new Map(Object.keys(requirements).map((id) => [id, []]));
  const registered = new Map([...await readJUnit(junitDirectory)].map(([key, files]) => [key, { key, files, matches: [] }]));
  for (const [project, root] of Object.entries({ kibana, elasticsearch })) {
    sources[project] = await scan(project, root, links, entries, blockers, probes, registered, mappings);
  }
  for (const [probe] of registrationEvidence) {
    if (!probes.has(probe)) blockers.push({ id: probe, reason: 'missing_control_case' });
  }
  const reconciliation = [...registered.values()].map((entry) => ({
    ...entry, matches: entry.matches.sort(),
    status: entry.matches.length === 1 ? 'matched' : entry.matches.length === 0 ? 'unresolved' : 'ambiguous',
  }));
  for (const entry of reconciliation) {
    if (entry.status !== 'matched') blockers.push({ id: entry.key, reason: `junit_${entry.status}` });
  }
  const ids = [...entries.keys()].sort();
  blockers.sort((a, b) => a.id < b.id ? -1 : a.id > b.id ? 1 : a.reason < b.reason ? -1 : Number(a.reason > b.reason));
  const summary = {
    schemaVersion, revisions, sources, requirements, probes: Object.fromEntries([...probes].sort()),
    reconciliation: {
      upstream: reconciliation.length ? 'sampled_gradle_junit' : 'static_only',
      registrations: reconciliation,
    },
    blockers,
  };
  await mkdir(destination, { recursive: true });
  await writeFile(join(destination, 'upstream-inventory.jsonl'), ids.map((id) => entries.get(id)).join('\n') + '\n');
  await writeFile(join(destination, 'inventory-summary.json'), JSON.stringify(summary, null, 2) + '\n');
  const execution = await reports(artifacts, cases);
  await writeFile(join(destination, 'inventory-evidence.json'), JSON.stringify({
    schemaVersion,
    requirements: Object.fromEntries(Object.entries(requirements).map(([id, requirement]) => {
      const assertions = mappings.get(id).map((mapping) => {
        const result = execution.get(mapping.analogue);
        const status = !mapping.analogue ? 'missing_analogue' : !result ? 'no_local_report'
          : result.baseline !== 'passed' ? 'unverified_baseline'
            : result.candidate === 'passed' ? 'passed' : result.candidate === 'failed' ? 'candidate_failed' : 'unverified_candidate';
        return { ...mapping, status, report: result?.report };
      });
      return [id, { ...requirement, status: assertions.length ? 'partially_mapped' : 'unmapped', assertions }];
    })),
    cases: Object.fromEntries(Object.keys(cases).sort().map((id) => [id, execution.get(id) ?? { status: 'no_local_report' }])),
  }, null, 2) + '\n');
  const counts = blockers.reduce((totals, { reason }) => { add(totals, reason); return totals; }, {});
  console.log(`Inventory: ${ids.length} records, ${blockers.length} open blockers. ${destination}`);
  console.log(JSON.stringify(counts));
  return blockers.length ? 1 : 0;
}
