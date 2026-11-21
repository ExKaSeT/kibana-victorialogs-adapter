import { readFile, readdir } from 'node:fs/promises';
import { join } from 'node:path';

function xmlText(value) {
  const entities = { amp: '&', lt: '<', gt: '>', quot: '"', apos: "'" };
  return value.replace(/&(#x[\da-f]+|#\d+|amp|lt|gt|quot|apos);/gi, (_, entity) => {
    if (entity.startsWith('#x')) return String.fromCodePoint(Number.parseInt(entity.slice(2), 16));
    if (entity.startsWith('#')) return String.fromCodePoint(Number(entity.slice(1)));
    return entities[entity];
  });
}

export function junitKey(file, format, entry) {
  if (format === 'rest-yaml') {
    const testPath = /\/rest-api-spec\/test\/(.+)\.ya?ml$/.exec(file)?.[1];
    if (testPath) return `yaml=${testPath}/${entry.name}`;
  }
  if (format === 'java') {
    return `${file.split('/java/').at(-1).replace(/\.java$/, '').replaceAll('/', '.')}/${entry.name}`;
  }
}

// Gradle JUnit XML uses testcase name/classname for Java and a yaml=... parameter for the REST runner.
export async function readJUnit(directory) {
  const results = new Map();
  if (!directory) return results;
  const names = (await readdir(directory)).filter((name) => name.endsWith('.junit.xml') || /^TEST-.*\.xml$/.test(name)).sort();
  if (!names.length) throw new Error('No Gradle JUnit reports found in the supplied directory');
  for (const file of names) {
    const xml = (await readFile(join(directory, file), 'utf8')).replace(/<!\[CDATA\[[\s\S]*?\]\]>/g, '');
    for (const [, attributes] of xml.matchAll(/<testcase\s+([^>]+)>/g)) {
      const name = /\bname="([^"]+)"/.exec(attributes)?.[1];
      const suite = /\bclassname="([^"]+)"/.exec(attributes)?.[1];
      if (!name || !suite) continue;
      const title = xmlText(name);
      const yaml = /\{(yaml=.+)\}$/.exec(title)?.[1];
      const key = yaml ?? `${xmlText(suite)}/${title}`;
      results.set(key, [...(results.get(key) ?? []), file]);
    }
  }
  if (!results.size) throw new Error('The supplied JUnit reports contain no testcase registrations');
  return results;
}
