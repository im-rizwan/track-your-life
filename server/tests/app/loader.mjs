// Runs the app's own src/ledger and src/vault in plain Node, with no package installed. Node takes the
// types away, and the two functions of @noble/hashes that the app uses are answered by Node's crypto.
import { existsSync, readFileSync } from 'node:fs';
import { registerHooks } from 'node:module';
import { fileURLToPath, pathToFileURL } from 'node:url';

const app = pathToFileURL(`${process.env.APP}/src/`).href;
const code = {
  'made:sha2': "import { createHash } from 'node:crypto'; export const sha256 = (b) => new Uint8Array(createHash('sha256').update(b).digest()); sha256.create = () => { const h = createHash('sha256'), me = { update: (b) => { h.update(b); return me; }, digest: () => new Uint8Array(h.digest()) }; return me; };",
  'made:hkdf': "import { hkdfSync } from 'node:crypto'; export const hkdf = (_, key, salt, info, n) => new Uint8Array(hkdfSync('sha256', key, salt ?? new Uint8Array(), info, n));",
  'made:dates': "const at = (d, n) => new Date(Date.parse(d + 'T00:00:00Z') + n * 86400000).toISOString().slice(0, 10); export const shiftDay = at; export const addDays = at; export const toDay = (d) => d.toISOString().slice(0, 10); export const fromDay = (d) => new Date(d + 'T00:00:00Z'); export const today = () => toDay(new Date());",
};
const instead = [['@noble/hashes/sha2', 'made:sha2'], ['@noble/hashes/hkdf', 'made:hkdf'], ['@/features/shared/dates', 'made:dates']];
const module = (source) => ({ format: 'module', source, shortCircuit: true });

registerHooks({
  resolve(name, context, next) {
    const made = instead.find(([start]) => name.startsWith(start));
    if (made) return { url: made[1], shortCircuit: true };
    let url;
    if (name.startsWith('@/')) url = app + name.slice(2);
    else if (name.startsWith('.') && context.parentURL?.startsWith(app)) url = new URL(name, context.parentURL).href;
    else return next(name, context);
    if (!/\.(ts|json)$/.test(url)) url += existsSync(fileURLToPath(`${url}.ts`)) ? '.ts' : '/index.ts';
    return { url, shortCircuit: true, ...(url.endsWith('.json') ? { format: 'module' } : null) };
  },
  load(url, context, next) {
    if (code[url]) return module(code[url]);
    if (url.startsWith(app) && url.endsWith('.json')) return module(`export default ${readFileSync(fileURLToPath(url), 'utf8')}`);
    return next(url, context);
  },
});
