// The app's own sync code against this server, with made-up people.
//
//   APP=<folder of muhasabah-fe> node --experimental-transform-types --no-warnings --import ./loader.mjs with_the_app.mjs http://localhost:3500 DATABASE_URL
//
// The server must run in test mode, where the code of an email can be read in the database. It needs psql.
import { execFileSync } from 'node:child_process';
import { readdirSync, readFileSync } from 'node:fs';
import { createHash, randomBytes, randomUUID, webcrypto } from 'node:crypto';

const [address, database] = process.argv.slice(2);
if (!/_test$/.test(database ?? '')) throw new Error('use: with_the_app.mjs URL DATABASE_URL, with a database that ends in _test');
const load = (file) => import(`${process.env.APP}/src/${file}`);
const [{ sync, CursorAhead }, format, { Ledger, MemoryShelf }, { webCipher }] = await Promise.all(['ledger/sync.ts', 'vault/format.ts', 'ledger/ledger.ts', 'vault/webCipher.ts'].map(load));
const cipher = webCipher(webcrypto);
const sql = (text) => execFileSync('psql', ['-At', database, '-c', text], { encoding: 'utf8' }).trim();
const check = (what, right) => { if (!right) throw new Error(what); };
const PASSWORD = 'Test@12345';
let requests = 0;

/** One signed-in device's way to the server, as src/api/vault.ts has it. */
class Line {
  async call(method, path, body, headers = {}) {
    requests++;
    const answer = await fetch(`${address}/api${path}`, {
      method,
      headers: { ...(body ? { 'Content-Type': 'application/json' } : null), ...(this.access ? { Authorization: `Bearer ${this.access}` } : null), ...headers },
      ...(body ? { body: JSON.stringify(body) } : null),
    });
    const json = await answer.json();
    if (!answer.ok) throw Object.assign(new Error(`${method} ${path}: ${answer.status} ${json.error?.code}`), { code: json.error?.code });
    return json.data;
  }
  async signIn(email) { this.access = (await this.call('POST', '/v1/auth/login', { email, password: PASSWORD })).tokens.accessToken; return this; }
  records(token) {
    const key = { 'Vault-Write-Token': token };
    return {
      read: (after, now) => this.call('GET', '/v2/records', undefined, { 'Vault-After': after, ...(now ? { 'Vault-Now': now } : null) }).catch((e) => { throw e.code === 'CURSOR_AHEAD' ? new CursorAhead() : e; }),
      save: (changes) => this.call('POST', '/v2/records', { changes }, key),
      saveNow: (now) => this.call('PUT', '/v2/now', now, key),
    };
  }
}

const bytes64 = (b) => Buffer.from(b).toString('base64');
const wrap = () => bytes64(Buffer.concat([Buffer.from([1]), randomBytes(60)])); // the app makes real ones; here nobody opens them
class Key {
  static async make(vaultId, number) {
    const account = new Uint8Array(randomBytes(32)), k = new Key();
    k.token = bytes64(format.writeToken(account));
    k.hash = createHash('sha256').update(Buffer.from(k.token, 'base64')).digest('base64');
    k.vault = { cipher, vaultId, keyNumber: number, records: await cipher.key(format.recordKey(account)), ids: await cipher.macKey(format.idKey(account)) };
    return k;
  }
}
class Person {
  static async make() {
    const p = Object.assign(new Person(), { email: `${randomUUID()}@example.com`, vaultId: randomUUID() });
    const line = new Line();
    const { signUp } = await line.call('POST', '/v1/auth/register', { email: p.email, password: PASSWORD });
    p.id = sql(`SELECT id FROM accounts.account WHERE email = '${p.email}'`);
    await line.call('POST', '/v1/auth/verify-email', { email: p.email, signUp, otp: sql(`SELECT code_hash FROM accounts.code WHERE user_id = '${p.id}'`) });
    p.key = await Key.make(p.vaultId, 1);
    p.version = (await (await line.signIn(p.email)).call('PUT', '/v2/vault', { vaultId: p.vaultId, keyNumber: 1, recoveryWrap: wrap(), previousWrap: null, writeTokenHash: p.key.hash })).version;
    p.line = line;
    return p;
  }
  async device(offline = () => false) {
    const line = await new Line().signIn(this.email), ledger = await Ledger.open(new MemoryShelf());
    return {
      ledger,
      log: async (day, at) => { const id = `e${at}`; ledger.write('dhikr', day, { id, at, changed: at, type: 'dhikr.subhanallah', count: 33 }); await ledger.save(); return id; },
      sync: async (day) => (offline() ? null : sync(ledger, this.key.vault, line.records(this.key.token), () => day)),
      ids: () => ledger.entries('dhikr').map((e) => e.entry.id).sort().join(),
    };
  }
}
const dayAt = (n) => new Date(Date.UTC(2027, 0, 1) + n * 86400000).toISOString().slice(0, 10);

/** Lives some weeks on two devices. */
async function live(p, days, entries) {
  let at = 0, away = false;
  const phone = await p.device(), web = await p.device(() => away), logged = [];
  for (let d = 0; d < days; d++) {
    const day = dayAt(d);
    away = d % 11 > 7; // the second device is offline three days of eleven
    await phone.sync(day); await web.sync(day);
    for (let i = 0; i < entries(d); i++) {
      const device = i % 3 === 2 ? web : phone;
      logged.push(await device.log(day, ++at * 1000));
      await device.sync(day);
    }
  }
  const last = dayAt(days); away = false;
  for (const device of [web, phone, web]) { const r = await device.sync(last); check('the two devices warn about something', !r.gaps && !r.older && !r.broken && !r.full); }
  const all = logged.sort().join();
  check('the phone lost something', phone.ids() === all); check('the web lost something', web.ids() === all);
  const fresh = await p.device(), r = await fresh.sync(last);
  check('a new device misses something', fresh.ids() === all && !r.gaps && !r.broken);
  return { all, last };
}

// A browser sends only the headers that the server allows. Read from the app's own source, comments and all.
const sent = new Set(['Content-Type', 'Authorization']);
for (const file of readdirSync(`${process.env.APP}/src/api`, { recursive: true }).filter((f) => /\.ts$/.test(f) && !/__tests__|generated/.test(f)))
  for (const [, name] of readFileSync(`${process.env.APP}/src/api/${file}`, 'utf8').matchAll(/['"`]((?:Vault|X|If|Idempotency)-[A-Za-z-]+)['"`]/g)) sent.add(name);
const allowed = (await fetch(`${address}/api/v2/records`, { method: 'OPTIONS', headers: { Origin: 'https://example.com' } })).headers.get('access-control-allow-headers').toLowerCase().split(',');
check('the app\'s headers were not found', sent.has('Vault-Now'));
for (const name of sent) check(`a browser may not send ${name}`, allowed.includes(name.toLowerCase()));
console.log(`a browser may send everything the app does: ${[...sent].join(', ')}`);

const DAYS = 100;
const busy = await Person.make(), quiet = await Person.make();
const [a] = await Promise.all([live(busy, DAYS, (d) => 3 + (d % 5)), live(quiet, DAYS, () => 1)]);
console.log(`two people, ${DAYS} days, three devices each: nothing lost, ${requests} requests`);

// What a stolen copy shows of the two: how many revisions there are for the days before the last five weeks.
for (const p of [busy, quiet]) {
  const [revisions, rows] = sql(`SELECT count(DISTINCT revision), count(*) FROM vault.record WHERE user_id = '${p.id}'`).split('|').map(Number);
  check(`${revisions} revisions are still there after ${DAYS} days`, revisions <= 28 + 8 + DAYS / 28 + 2);
  check('days are missing', rows >= DAYS);
}

// Lock everything with a new key: ready beside the vault first, and then put in place in one step. The app at
// c06e1b6 doesn't know this way yet. So its sync code meets a vault that says it has a new key already, locks
// everything again, and what it would save is caught here and made ready.
const old = busy.key, next = await Key.make(busy.vaultId, 2), token = { 'Vault-Write-Token': old.token };
const before = await busy.device(); await before.sync(a.last);
await busy.line.call('POST', '/v2/confirm', { password: PASSWORD });
const id = randomBytes(16).toString('base64url');
await busy.line.call('POST', '/v2/next', { id, keyNumber: 2, recoveryWrap: wrap(), previousWrap: wrap(), writeTokenHash: next.hash, signOutOthers: false }, token);
let ready = 0, now = null, seen;
const pieces = new Map(); // what the check is made of, by id
const sha = (b) => createHash('sha256').update(b).digest();
await sync(before.ledger, { ...next.vault, previous: { records: old.vault.records, ids: old.vault.ids } }, {
  read: async (after) => { const r = await busy.line.records('').read(after, null); if (!r.more) seen = r; return { ...r, keyNumber: 2 }; },
  save: async (changes) => {
    for (const c of changes) pieces.set(c.id, Buffer.concat([Buffer.from(c.id, 'base64url'), sha(Buffer.from(c.box, 'base64'))]));
    ({ there: ready } = await busy.line.call('POST', '/v2/next/records', { next: id, changes: changes.map((c) => ({ id: c.id, box: c.box })) }, token));
    return { revision: 1, generation: seen.generation, results: changes.map((c) => ({ id: c.id, status: 'saved', revision: 1 })) };
  },
  saveNow: async (n) => { now = n.box; return { status: 'saved', tag: randomBytes(16).toString('base64url'), generation: seen.generation }; },
}, () => a.last);
check('until the last step the old key counts', (await busy.line.call('GET', '/v2/vault')).keyNumber === 1);
const { cursor, now: present } = await busy.line.records('').read(seen.cursor, null);
const newCheck = sha(Buffer.concat([...pieces.values()].sort(Buffer.compare))).toString('base64');
await busy.line.call('POST', '/v2/next/take', { next: id, records: ready, check: newCheck, leaving: 0, now, after: cursor, nowTag: present?.tag ?? null }, token);
busy.key = next;
const after = await busy.device(), result = await after.sync(a.last);
check('the new key lost something', after.ids() === a.all && !result.gaps && !result.broken && !result.retired);
check('something of the old key is left', sql(`SELECT count(*) FROM (SELECT user_id, key_number FROM vault.record UNION ALL SELECT user_id, key_number FROM vault.older UNION ALL SELECT user_id, key_number FROM vault.now) x WHERE user_id = '${busy.id}' AND key_number < 2`) === '0');
console.log('a new key: everything is there under it, and nothing under the old one');
