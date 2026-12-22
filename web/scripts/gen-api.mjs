// Generates TypeScript types from the OpenAPI files in ../api/openapi.
// One file per spec (their component names overlap), re-exported by src/api/schema.d.ts.
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const bin = path.join(root, 'node_modules', '.bin', 'openapi-typescript');
for (const name of ['invoice', 'dispute', 'collections', 'gateway']) {
  const input = path.join(root, '..', 'api', 'openapi', `${name}.yaml`);
  const output = path.join(root, 'src', 'api', 'generated', `${name}.d.ts`);
  execFileSync(bin, [input, '-o', output], { stdio: 'inherit' });
}
