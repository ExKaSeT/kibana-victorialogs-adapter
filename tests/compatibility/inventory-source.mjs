import { spawn, spawnSync } from 'node:child_process';
import { stat } from 'node:fs/promises';
import { createInterface } from 'node:readline';
import { resolve } from 'node:path';

export const revisions = {
  kibana: '3544eac4694b201b2dfb2ece54b8d28c08389679',
  elasticsearch: '104cb8651ae63460f8147c582dcdbf5c38451712',
};

// Include runner configuration and shared test modules in addition to test entry points.
export const paths = {
  kibana: /(?:^|\/)(?:test|tests|__tests__|scout[^/]*|functional[^/]*|api_integration[^/]*)\/.*\.[cm]?[jt]sx?$|\.(?:test|spec)\.[cm]?[jt]sx?$/,
  elasticsearch: /(?:\/src\/(?:yamlRestTest|yamlRestCompatTest)\/.*\.ya?ml$|\.csv-spec(?:-ignored)?$|\/src\/(?:[^/]*[Tt]est[^/]*|testFixtures)\/java\/.*\.java$|(?:^|\/)(?:build|settings)\.gradle(?:\.kts)?$)/,
};

function git(root, args, input) {
  return spawnSync('git', ['-C', root, ...args], { input, maxBuffer: 128 * 1024 * 1024, windowsHide: true });
}

export async function* readSource(project, location) {
  const root = resolve(location);
  const sha = revisions[project];
  if ((await stat(root)).isFile()) {
    yield* readArchive(project, root, sha);
    return;
  }

  const top = git(root, ['rev-parse', '--show-prefix', 'HEAD']);
  if (top.error) throw top.error;
  const [prefix, revision] = top.stdout.toString().replaceAll('\r', '').split('\n');
  if (top.status !== 0 || prefix || revision !== sha) {
    throw new Error(`${project}: expected checkout root at ${sha}, got ${revision || 'no matching Git checkout'}`);
  }
  const tree = git(root, ['ls-tree', '-rz', sha]);
  if (tree.error || tree.status !== 0) throw tree.error ?? new Error(tree.stderr.toString());
  const files = tree.stdout.toString().split('\0').filter(Boolean).flatMap((entry) => {
    const tab = entry.indexOf('\t');
    const file = entry.slice(tab + 1);
    const [mode, , oid] = entry.slice(0, tab).split(' ');
    return mode.startsWith('100') ? [{ file, oid }] : [];
  });
  const selected = files.filter(({ file }) => paths[project].test(file));
  yield { total: files.length, input: 'git' };
  for (let start = 0; start < selected.length; start += 64) {
    const batch = selected.slice(start, start + 64);
    const result = git(root, ['cat-file', '--batch'], batch.map(({ oid }) => oid + '\n').join(''));
    if (result.error || result.status !== 0) throw result.error ?? new Error(result.stderr.toString());
    let cursor = 0;
    for (const { file, oid } of batch) {
      const end = result.stdout.indexOf(10, cursor);
      const [returnedOID, type, bytes] = result.stdout.subarray(cursor, end).toString().split(' ');
      const size = Number(bytes);
      if (returnedOID !== oid || type !== 'blob' || !Number.isSafeInteger(size) || end + size + 1 >= result.stdout.length) {
        throw new Error(`${project}: could not read locked blob for ${file}`);
      }
      cursor = end + size + 2;
      yield { file, source: result.stdout.toString('utf8', end + 1, cursor - 1) };
    }
  }
}

// GitHub's source tarballs are git archives with a global PAX commit comment.
// Read and verify the original archive instead of trusting an extracted directory name.
const archiveReader = String.raw`
import json, re, sys, tarfile
path, prefix, sha, pattern = sys.argv[1:]
candidate = re.compile(pattern)
seen = set()
with tarfile.open(path, mode="r|gz", encoding="utf-8") as tree:
    for member in tree:
        if tree.pax_headers.get("comment") != sha or (
                member.name != prefix and not member.name.startswith(prefix + "/")):
            raise ValueError("archive does not identify the expected pinned commit")
        if not member.isfile():
            continue
        name = member.name[len(prefix) + 1:]
        if name in seen:
            raise ValueError("duplicate archive path: " + name)
        seen.add(name)
        if candidate.search(name):
            source = tree.extractfile(member).read().decode("utf-8", errors="replace")
            print(json.dumps({"file": name, "source": source}))
if not seen:
    raise ValueError("source archive is empty")
print(json.dumps({"total": len(seen), "input": "git-archive"}))
`;

async function* readArchive(project, archive, sha) {
  const process = spawn(processPlatformPython(), [
    '-c', archiveReader, archive, `${project}-${sha}`, sha, paths[project].source,
  ], { stdio: ['ignore', 'pipe', 'pipe'], windowsHide: true });
  let errors = '';
  process.stderr.setEncoding('utf8').on('data', (chunk) => { errors += chunk; });
  const completed = new Promise((fulfill) => {
    process.once('error', (error) => fulfill(error));
    process.once('close', (code) => fulfill(code === 0 ? null : new Error(errors.trim() || `archive reader exited ${code}`)));
  });
  try {
    for await (const line of createInterface({ input: process.stdout, crlfDelay: Infinity })) {
      yield JSON.parse(line);
    }
    const error = await completed;
    if (error) throw error;
  } finally {
    if (process.exitCode === null) process.kill();
  }
}

function processPlatformPython() {
  return process.platform === 'win32' ? 'python' : 'python3';
}
