import { spawnSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { fileURLToPath } from 'node:url';

const project = `kvl-restart-${randomBytes(4).toString('hex')}`;
const root = fileURLToPath(new URL('../../', import.meta.url));
const files = ['-f', 'docker/docker-compose.compatibility.yml', '-f', 'docker/docker-compose.compatibility-restart.yml'];

function compose(...args) {
  const result = spawnSync('docker', ['compose', '-p', project, ...files, ...args], { cwd: root, stdio: 'inherit' });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error(`Compose ${args.join(' ')} exited with ${result.status ?? result.signal}`);
}

function check(phase) {
  compose('run', '-T', '--no-deps', '--rm', 'checks', 'case', `SAVED-OBJECTS-${phase}-RESTART`);
}

console.log(`Saved-object restart project: ${project}`);
try {
  compose('up', '-d', '--build', 'kibana-reference', 'kibana-candidate');
  compose('build', 'checks');
  check('BEFORE');
  compose('up', '-d', '--force-recreate', '--no-deps', '--no-build', 'elasticsearch', 'adapter');
  compose('restart', 'kibana-reference', 'kibana-candidate');
  check('AFTER');
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
} finally {
  try {
    compose('stop');
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
