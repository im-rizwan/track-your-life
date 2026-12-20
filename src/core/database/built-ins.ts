import { Prisma, type PrismaClient } from '@prisma/client';

/**
 * The system's own reference rows and built-in list items, and the sync that
 * brings a database up to them.
 *
 * GOVERNANCE: production runs this sync on every start (the Dockerfile's CMD
 * and `npm start`), so this file is the source of truth for production's
 * built-in lists. Any change to REFERENCE_LOOKUPS or BUILT_IN_LISTS (adding,
 * renaming or removing an item, or changing its Arabic text or flags) reaches
 * production on the next deploy: renamed items are renamed in place, new ones
 * are added and removed ones are set inactive, and any manual fix made to
 * built-ins in the database is undone. Such a change needs the owner's
 * approval before it is merged. The owner approved the one-time update of
 * the first release's items to these lists; that approval does not cover
 * later changes.
 *
 * Used by the dev seed (prisma/seed.ts) and, on every start in production,
 * by src/scripts/sync-builtins.ts. It never creates users and never deletes a
 * row, so it is safe to run against a database with real people's logs.
 *
 * - Reference lookups (prayer statuses, task priorities and so on) are created
 *   when missing and otherwise left exactly as they are.
 * - Built-in list items (userId = null) are synced: an item already there
 *   under the same name, ignoring case, or under an older name in
 *   `renamedFrom` is updated in place, so its id and every log that points to
 *   it stay the same and the logs show the new name. An active row is
 *   preferred over an inactive one across all those names, so a retired row
 *   never comes back in place of the active row that holds the logs. Missing
 *   items are added. Older built-ins no longer on a list are set inactive,
 *   never deleted: they drop out of the pickers, their logs keep pointing to
 *   them, and those logs can still be edited (see the tracking repository's
 *   findAccessible* lookups).
 * - Items people add (userId set) are never written. They are only counted
 *   when one has the same name as a built-in, for the log.
 * - Only fields that differ are written, so a second run changes nothing.
 * - It runs in one transaction that first takes an advisory lock, so two
 *   starts at once run one after the other, and with lock and statement
 *   timeouts, so a blocked query can't hold up a start or stay behind in
 *   Postgres for long.
 */

export type BuiltInSeed = {
  name: string;
  /** Older built-in names for the same item, renamed in place. */
  renamedFrom?: string[];
  requiresRakahCount?: boolean;
  /** Dhikr only: the Arabic text shown on the counter. */
  arabicText?: string;
};

export type BuiltInListModel =
  | 'prayerLocation'
  | 'otherPrayerType'
  | 'dhikrType'
  | 'fastingType'
  | 'charityType'
  | 'islamicStudySubject'
  | 'studyMode'
  | 'fitnessActivity'
  | 'nutritionFood'
  | 'fitrahPractice';

export type ReferenceLookupModel =
  | 'prayerStatus'
  | 'quranActivityType'
  | 'taskPriority'
  | 'taskStatus'
  | 'fitnessIntensity';

type ReferenceSeed = { name: string; label: string; sortOrder: number };

// ─── Reference lookups ────────────────────────────────────────────────────────

export const REFERENCE_LOOKUPS: Record<
  ReferenceLookupModel,
  { label: string; rows: ReferenceSeed[] }
> = {
  prayerStatus: {
    label: 'prayer statuses',
    rows: [
      { name: 'PRAYED_ON_TIME', label: 'Prayed on Time', sortOrder: 1 },
      { name: 'PRAYED_LATE', label: 'Prayed Late', sortOrder: 2 },
      { name: 'QADA', label: 'Qada', sortOrder: 3 },
      { name: 'MISSED', label: 'Missed', sortOrder: 4 },
    ],
  },
  quranActivityType: {
    label: 'Quran activity types',
    rows: [
      { name: 'RECITATION', label: 'Recitation', sortOrder: 1 },
      { name: 'MEMORIZATION', label: 'Memorization', sortOrder: 2 },
      { name: 'REVISION', label: 'Revision', sortOrder: 3 },
      { name: 'TAFSIR', label: 'Tafsir', sortOrder: 4 },
      { name: 'TRANSLATION', label: 'Translation', sortOrder: 5 },
      { name: 'LISTENING', label: 'Listening', sortOrder: 6 },
    ],
  },
  taskPriority: {
    label: 'task priorities',
    rows: [
      { name: 'HIGH', label: 'High', sortOrder: 1 },
      { name: 'MEDIUM', label: 'Medium', sortOrder: 2 },
      { name: 'LOW', label: 'Low', sortOrder: 3 },
    ],
  },
  taskStatus: {
    label: 'task statuses',
    rows: [
      { name: 'NOT_STARTED', label: 'Not Started', sortOrder: 1 },
      { name: 'IN_PROGRESS', label: 'In Progress', sortOrder: 2 },
      { name: 'COMPLETED', label: 'Completed', sortOrder: 3 },
    ],
  },
  fitnessIntensity: {
    label: 'fitness intensities',
    rows: [
      { name: 'LOW', label: 'Low', sortOrder: 1 },
      { name: 'MEDIUM', label: 'Medium', sortOrder: 2 },
      { name: 'HIGH', label: 'High', sortOrder: 3 },
    ],
  },
};

// ─── Built-in list items ──────────────────────────────────────────────────────

// The built-in items match the lists on the app's screens (decided 15 Dec).
// `renamedFrom` holds the names the first release shipped (still live in
// production until this sync runs) where the meaning is the same; names that
// differ only in case match without being listed. First-release items with no
// equivalent are set inactive: Home (Jamaah), Eid, Fiqh, Islamic History,
// Online Course, Horse Riding and Ghusl.
export const BUILT_IN_LISTS: Record<BuiltInListModel, { label: string; items: BuiltInSeed[] }> = {
  prayerLocation: {
    label: 'prayer locations',
    items: [
      { name: 'Home', renamedFrom: ['Home (Individual)'] },
      { name: 'Masjid' },
      { name: 'Work' },
    ],
  },
  otherPrayerType: {
    label: 'other prayer types',
    items: [
      { name: 'Sunnah', requiresRakahCount: true },
      { name: 'Witr', requiresRakahCount: true },
      { name: 'Duha', requiresRakahCount: true },
      { name: 'Tahajjud', requiresRakahCount: true },
      { name: 'Istikhara', requiresRakahCount: true },
    ],
  },
  dhikrType: {
    label: 'dhikr types',
    items: [
      { name: 'Subhanallah', arabicText: 'سُبْحَانَ اللَّهِ' },
      { name: 'Alhamdulillah', arabicText: 'الْحَمْدُ لِلَّهِ' },
      { name: 'Allahu akbar', arabicText: 'اللَّهُ أَكْبَرُ' },
      { name: 'Istighfar', arabicText: 'أَسْتَغْفِرُ اللَّهَ' },
      { name: 'Salawat', arabicText: 'اللَّهُمَّ صَلِّ عَلَى مُحَمَّدٍ' },
    ],
  },
  fastingType: {
    label: 'fasting types',
    items: [
      { name: 'Monday or Thursday' },
      { name: 'White days', renamedFrom: ['Ayyam Al Bidh'] },
      { name: 'Making up a Ramadan fast' },
      { name: 'Ramadan' },
      { name: 'Arafah' },
      { name: 'Ashura' },
      { name: 'Shawwal six' },
    ],
  },
  charityType: {
    label: 'charity types',
    items: [
      { name: 'Sadaqah' },
      { name: 'Zakat', renamedFrom: ['Zakah'] },
      { name: 'Sadaqah jariyah' },
      { name: 'Helping someone' },
      { name: 'Time given' },
      { name: 'A kind word' },
    ],
  },
  islamicStudySubject: {
    label: 'Islamic study subjects',
    items: [
      { name: 'Tafsir' },
      { name: 'Hadith', renamedFrom: ['Hadith Studies'] },
      { name: 'Fiqh of prayer' },
      { name: 'Seerah' },
      { name: 'Aqeedah' },
      { name: 'Arabic' },
    ],
  },
  studyMode: {
    label: 'study modes',
    items: [
      { name: 'With a teacher', renamedFrom: ['One on One with Teacher'] },
      { name: 'Class' },
      { name: 'Book', renamedFrom: ['Reading Book'] },
      { name: 'Online lecture', renamedFrom: ['Lecture Video'] },
      { name: 'Podcast' },
    ],
  },
  fitnessActivity: {
    label: 'fitness activities',
    items: [
      { name: 'Walking' },
      { name: 'Running' },
      { name: 'Gym' },
      { name: 'Swimming' },
      { name: 'Cycling' },
      { name: 'Football' },
    ],
  },
  nutritionFood: {
    label: 'nutrition foods',
    items: [
      { name: 'Dates' },
      { name: 'Honey' },
      { name: 'Water' },
      { name: 'Black seed' },
      { name: 'Olive oil' },
      { name: 'Milk' },
    ],
  },
  fitrahPractice: {
    label: 'fitrah practices',
    items: [
      { name: 'Miswak' },
      { name: 'Clipping nails', renamedFrom: ['Trimming Nails'] },
      { name: 'Trimming the moustache' },
      { name: 'Removing underarm hair' },
      { name: 'Removing pubic hair' },
    ],
  },
};

// ─── Sync ─────────────────────────────────────────────────────────────────────

export type LookupRow = { id: string; name: string };

export type BuiltInRow = {
  id: string;
  name: string;
  isDefault: boolean;
  isActive: boolean;
  requiresRakahCount?: boolean;
  arabicText?: string | null;
};

type Db = PrismaClient | Prisma.TransactionClient;

// The shape the five lookup models share, enough for creating missing rows.
type LookupDelegate = {
  findMany(args: { where: object; select: object }): Promise<LookupRow[]>;
  createMany(args: { data: object[]; skipDuplicates: boolean }): Promise<{ count: number }>;
};

// The shape the ten built-in list models share, enough for syncing them.
type BuiltInDelegate = {
  findMany(args: { where: object; orderBy: object[] }): Promise<BuiltInRow[]>;
  create(args: { data: object }): Promise<BuiltInRow>;
  update(args: { where: { id: string }; data: object }): Promise<BuiltInRow>;
  updateMany(args: { where: object; data: object }): Promise<{ count: number }>;
};

export type SyncLog = (message: string) => void;

export type SyncResult = {
  lookups: Record<ReferenceLookupModel, Record<string, LookupRow>>;
  lists: Record<BuiltInListModel, BuiltInRow[]>;
  /** Rows created or updated; 0 when the database was already in step. */
  changes: number;
};

const sameName = (a: string, b: string): boolean => a.toLowerCase() === b.toLowerCase();

async function ensureLookups(
  db: Db,
  log: SyncLog
): Promise<{ lookups: SyncResult['lookups']; changes: number }> {
  const lookups = {} as SyncResult['lookups'];
  let changes = 0;
  for (const [model, { label, rows }] of Object.entries(REFERENCE_LOOKUPS) as [
    ReferenceLookupModel,
    (typeof REFERENCE_LOOKUPS)[ReferenceLookupModel],
  ][]) {
    const delegate = db[model] as unknown as LookupDelegate;
    const query = {
      where: { name: { in: rows.map((row) => row.name) } },
      select: { id: true, name: true },
    };
    let found = await delegate.findMany(query);
    const missing = rows.filter((row) => !found.some((f) => f.name === row.name));
    if (missing.length) {
      const created = await delegate.createMany({
        data: missing.map((row) => ({ ...row, isActive: true })),
        skipDuplicates: true,
      });
      changes += created.count;
      found = await delegate.findMany(query);
      log(`${label}: added ${missing.map((row) => row.name).join(', ')}`);
    }
    lookups[model] = Object.fromEntries(found.map((row) => [row.name, row]));
  }
  return { lookups, changes };
}

async function syncList(
  db: Db,
  model: BuiltInListModel,
  log: SyncLog
): Promise<{ rows: BuiltInRow[]; changes: number }> {
  const { label, items } = BUILT_IN_LISTS[model];
  const delegate = db[model] as unknown as BuiltInDelegate;
  // Built-ins only: items people add (userId set) are never touched.
  const existing = await delegate.findMany({
    where: { userId: null },
    orderBy: [{ createdAt: 'asc' }, { id: 'asc' }],
  });

  const claimed = new Set<string>();
  // Several rows can match an item (its name and older names, or duplicates):
  // prefer an active row across all of them, so a retired row never comes
  // back in place of the active one that holds the logs; then the item's own
  // name before older names, then the oldest row, so the same row is picked
  // on every run.
  const pick = (names: string[]): BuiltInRow | undefined => {
    for (const active of [true, false]) {
      for (const name of names) {
        const row = existing.find(
          (r) => !claimed.has(r.id) && r.isActive === active && sameName(r.name, name)
        );
        if (row) return row;
      }
    }
    return undefined;
  };

  const rows: BuiltInRow[] = [];
  const notes: string[] = [];
  let changes = 0;

  for (const { renamedFrom = [], ...item } of items) {
    const match = pick([item.name, ...renamedFrom]);

    const wanted: Record<string, unknown> = { ...item, isDefault: true, isActive: true };
    if (!match) {
      const created = await delegate.create({ data: wanted });
      claimed.add(created.id);
      rows.push(created);
      notes.push(`added ${item.name}`);
      changes++;
      continue;
    }

    claimed.add(match.id);
    const current = match as unknown as Record<string, unknown>;
    const diff = Object.fromEntries(
      Object.entries(wanted).filter(([key, value]) => current[key] !== value)
    );
    if (Object.keys(diff).length === 0) {
      rows.push(match);
      continue;
    }
    rows.push(await delegate.update({ where: { id: match.id }, data: diff }));
    changes++;
    const parts: string[] = [];
    if ('name' in diff) parts.push(`renamed ${match.name} to ${item.name}`);
    if (!match.isActive) parts.push(`turned ${item.name} back on`);
    const otherFields = Object.keys(diff).filter((key) => key !== 'name' && key !== 'isActive');
    if (otherFields.length) parts.push(`set ${otherFields.join(', ')} on ${item.name}`);
    notes.push(parts.join('; '));
  }

  const retired = existing.filter((row) => row.isActive && !claimed.has(row.id));
  if (retired.length) {
    await delegate.updateMany({
      where: { id: { in: retired.map((row) => row.id) } },
      data: { isActive: false },
    });
    changes += retired.length;
    notes.push(`set inactive ${retired.map((row) => row.name).join(', ')}`);
  }

  log(`${label}: ${rows.length} built-ins, ${notes.length ? notes.join('; ') : 'unchanged'}`);
  return { rows, changes };
}

// Two starts at once (overlapping deploys, more than one instance) take turns
// on this lock, so they can't both add the same missing item.
const SYNC_LOCK_KEY = 'muhasabah:sync-builtins';

/**
 * Read only: how many items people added share a name (ignoring case) with a
 * built-in on the same list, so they see two items of that name. One query;
 * nothing is changed.
 */
async function logOwnItemsNamedLikeBuiltIns(db: Db, log: SyncLog): Promise<void> {
  const models = Object.keys(BUILT_IN_LISTS) as BuiltInListModel[];
  const arms = models.map((model) => {
    const table = Prisma.raw(`"${model[0].toUpperCase()}${model.slice(1)}"`);
    const names = BUILT_IN_LISTS[model].items.map((item) => item.name.toLowerCase());
    return Prisma.sql`SELECT ${model} AS model, count(*)::int AS count FROM ${table}
      WHERE "userId" IS NOT NULL AND lower(name) = ANY(${names}::text[])`;
  });
  const rows = await db.$queryRaw<{ model: BuiltInListModel; count: number }[]>`${Prisma.join(
    arms,
    ' UNION ALL '
  )}`;
  const found = rows.filter((row) => row.count > 0);
  log(
    found.length
      ? `check (read only): items people added with a built-in's name: ${found
          .map((row) => `${BUILT_IN_LISTS[row.model].label} ${row.count}`)
          .join(', ')}`
      : "check (read only): no items people added have a built-in's name"
  );
}

export type SyncOptions = {
  log?: SyncLog;
  /** Prisma's limit on the whole transaction. */
  timeoutMs?: number;
  /** Postgres lock_timeout inside the transaction (also bounds the wait for another start). */
  lockTimeoutMs?: number;
  /** Postgres statement_timeout inside the transaction. */
  statementTimeoutMs?: number;
};

/**
 * Brings the reference lookups and built-in lists up to the definitions
 * above, in one transaction: either all of it is applied or none of it.
 * The promise resolves only once the transaction has committed.
 */
export async function syncBuiltIns(
  prisma: PrismaClient,
  options: SyncOptions = {}
): Promise<SyncResult> {
  const log = options.log ?? ((): void => undefined);
  const timeout = options.timeoutMs ?? 20000;
  const lockTimeout = Math.max(1, Math.floor(options.lockTimeoutMs ?? 5000));
  const statementTimeout = Math.max(1, Math.floor(options.statementTimeoutMs ?? 10000));
  return prisma.$transaction(
    async (tx) => {
      // SET takes no parameters; both values are whole numbers checked above.
      await tx.$executeRawUnsafe(`SET LOCAL lock_timeout = ${lockTimeout}`);
      await tx.$executeRawUnsafe(`SET LOCAL statement_timeout = ${statementTimeout}`);
      await tx.$executeRaw`SELECT pg_advisory_xact_lock(hashtext(${SYNC_LOCK_KEY}))`;

      const { lookups, changes: lookupChanges } = await ensureLookups(tx, log);
      const lists = {} as SyncResult['lists'];
      let changes = lookupChanges;
      for (const model of Object.keys(BUILT_IN_LISTS) as BuiltInListModel[]) {
        const synced = await syncList(tx, model, log);
        lists[model] = synced.rows;
        changes += synced.changes;
      }
      await logOwnItemsNamedLikeBuiltIns(tx, log);
      return { lookups, lists, changes };
    },
    { timeout, maxWait: Math.min(timeout, 10000) }
  );
}
