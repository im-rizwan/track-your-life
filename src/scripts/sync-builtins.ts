import 'dotenv/config';
import { PrismaClient } from '@prisma/client';
import { syncBuiltIns } from '../core/database/built-ins';

/**
 * Brings the reference lookups and built-in list items up to
 * src/core/database/built-ins.ts. Production runs it on every start, after
 * migrations and before the server (see the Dockerfile's CMD and `npm start`).
 * So any change to the built-in lists in that file reaches production on the
 * next deploy, and needs the owner's approval first (see its header).
 *
 * Safe on a database with real people's data: it creates no users, deletes
 * nothing, never touches items people added, and runs in one transaction. Once
 * a database is in step it writes nothing at all, so later starts only read.
 *
 * It never holds up the app: a failure or the time limit exits with code 1,
 * and the start command starts the server anyway. Before the commit, that
 * means the transaction was rolled back (Postgres rolls it back when the
 * connection drops, and the lock and statement timeouts end a blocked query
 * soon after). Set SKIP_BUILTINS_SYNC=true to skip it.
 */

const TIMEOUT_MS = Number(process.env.BUILTINS_SYNC_TIMEOUT_MS) || 30000;

// Set once the transaction has committed, so a later failure (disconnecting,
// the time limit) is not reported as "nothing was changed".
let committed = false;

const failed = (what: string): string =>
  committed
    ? `${what} after the changes were saved`
    : `${what}; the transaction did not commit, nothing was changed`;

const log = (message: string): void => {
  process.stdout.write(`[sync-builtins] ${message}\n`);
};

async function main(): Promise<number> {
  if (process.env.SKIP_BUILTINS_SYNC === 'true') {
    log('skipped (SKIP_BUILTINS_SYNC=true)');
    return 0;
  }
  if (!process.env.DATABASE_URL) {
    console.error('[sync-builtins] DATABASE_URL is not set; nothing was synced');
    return 1;
  }

  const prisma = new PrismaClient({ log: ['error'], errorFormat: 'minimal' });
  try {
    // The transaction gives up before the whole script does, so Postgres
    // rolls it back cleanly instead of the process being cut off mid-way.
    const { changes } = await syncBuiltIns(prisma, {
      log,
      timeoutMs: Math.max(TIMEOUT_MS - 5000, 1000),
    });
    committed = true;
    log(changes ? `done: ${changes} rows created or updated` : 'done: already in step, no changes');
    return 0;
  } finally {
    await prisma.$disconnect();
  }
}

const deadline = setTimeout(() => {
  console.error(`[sync-builtins] ${failed(`gave up after ${TIMEOUT_MS} ms`)}`);
  process.exit(1);
}, TIMEOUT_MS);

main()
  .then((code) => {
    process.exitCode = code;
  })
  .catch((error: unknown) => {
    const message = error instanceof Error ? error.message : String(error);
    console.error(`[sync-builtins] ${failed('failed')}: ${message}`);
    process.exitCode = 1;
  })
  .finally(() => clearTimeout(deadline));
