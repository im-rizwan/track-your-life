import 'dotenv/config';
import { PrismaClient } from '@prisma/client';
import { syncBuiltIns } from '../core/database/built-ins';

/**
 * Brings the reference lookups and built-in list items up to
 * src/core/database/built-ins.ts. Production runs it on every start, after
 * migrations and before the server (see the Dockerfile's CMD and `npm start`).
 *
 * Safe on a database with real people's data: it creates no users, deletes
 * nothing, never touches items people added, and runs in one transaction. Once
 * a database is in step it writes nothing at all, so later starts only read.
 *
 * It never holds up the app: a failure or the time limit exits with code 1
 * after the transaction is rolled back, and the start command starts the
 * server anyway. Set SKIP_BUILTINS_SYNC=true to skip it.
 */

const TIMEOUT_MS = Number(process.env.BUILTINS_SYNC_TIMEOUT_MS) || 30000;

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
    log(changes ? `done: ${changes} rows created or updated` : 'done: already in step, no changes');
    return 0;
  } finally {
    await prisma.$disconnect();
  }
}

const deadline = setTimeout(() => {
  console.error(`[sync-builtins] gave up after ${TIMEOUT_MS} ms; nothing was changed`);
  process.exit(1);
}, TIMEOUT_MS);

main()
  .then((code) => {
    process.exitCode = code;
  })
  .catch((error: unknown) => {
    const message = error instanceof Error ? error.message : String(error);
    console.error(`[sync-builtins] failed, nothing was changed: ${message}`);
    process.exitCode = 1;
  })
  .finally(() => clearTimeout(deadline));
