import type { DailyPrayerName, Prisma, RoutineKind } from '@prisma/client';
import { prisma } from '../database/prisma.client';
import {
  dayDate,
  dayString,
  emptyLogs,
  slotOf,
  type CreditLogs,
  type Day,
  type EntryAmount,
  type ItemPlan,
  type SpanPlan,
  type StepPlan,
} from './credit';

/** Reads what the counting rules in credit.ts need from the database. */

export const spanOrder = [{ startDate: 'asc' as const }, { createdAt: 'asc' as const }];

type SpanRow = Prisma.RoutineSpanGetPayload<object>;

export function toSpan(row: SpanRow): SpanPlan {
  return {
    startDate: dayString(row.startDate),
    endDate: row.endDate ? dayString(row.endDate) : null,
    unit: row.unit,
    target: row.target,
    days: row.days,
    prayers: row.prayers as DailyPrayerName[],
    steps: (row.steps as unknown as StepPlan[] | null) ?? [],
  };
}

export interface NamedItemPlan extends ItemPlan {
  name: string;
}

export async function findItemPlans(userId: string): Promise<NamedItemPlan[]> {
  const rows = await prisma.routineItem.findMany({
    where: { userId },
    orderBy: [{ sortOrder: 'asc' }, { createdAt: 'asc' }],
    include: { spans: { orderBy: spanOrder } },
  });
  return rows.map((r) => ({
    id: r.id,
    kind: r.kind,
    name: r.name,
    refId: r.refId,
    spans: r.spans.map(toSpan),
  }));
}

export const entryKey = (itemId: string, day: Day): string => `${itemId}|${day}`;

/** What was ticked between two days, by item and day. */
export async function findEntries(
  userId: string,
  start: Day,
  end: Day | null,
  itemIds?: string[]
): Promise<Map<string, EntryAmount>> {
  const rows = await prisma.routineEntry.findMany({
    where: {
      userId,
      ...(itemIds && { itemId: { in: itemIds } }),
      date: { gte: dayDate(start), ...(end && { lte: dayDate(end) }) },
    },
    select: { itemId: true, date: true, amount: true, unit: true, steps: true },
  });
  return new Map(
    rows.map((r) => [
      entryKey(r.itemId, dayString(r.date)),
      { amount: r.amount, unit: r.unit, steps: r.steps } satisfies EntryAmount,
    ])
  );
}

/** What was logged outside the routine from a day on, only for the kinds asked for. */
export async function findCreditLogs(
  userId: string,
  kinds: ReadonlySet<RoutineKind>,
  start: Day,
  end: Day | null
): Promise<CreditLogs> {
  const where = {
    userId,
    date: { gte: dayDate(start), ...(end && { lte: new Date(end + 'T23:59:59.999Z') }) },
  };
  const logs = emptyLogs();
  const read: Promise<void>[] = [];
  const when = <T>(kind: RoutineKind, query: () => Promise<T[]>, keep: (row: T) => void): void => {
    if (kinds.has(kind)) read.push(query().then((rows) => rows.forEach(keep)));
  };
  when(
    'PRAYERS',
    () =>
      prisma.dailyPrayerLog.findMany({
        where: { ...where, prayerStatus: { name: { not: 'MISSED' } } },
        select: { date: true, prayerName: true },
      }),
    (r) => logs.prayers.push({ day: dayString(r.date), slot: slotOf(r.prayerName) })
  );
  when(
    'OTHER_PRAYER',
    () =>
      prisma.otherPrayerLog.findMany({
        where,
        select: { date: true, otherPrayerTypeId: true, rakahs: true },
      }),
    (r) =>
      logs.otherPrayers.push({
        day: dayString(r.date),
        refId: r.otherPrayerTypeId,
        rakahs: r.rakahs ?? 0,
      })
  );
  when(
    'QURAN',
    () => prisma.quranLog.findMany({ where, select: { date: true, versesCount: true } }),
    (r) => logs.quran.push({ day: dayString(r.date), verses: r.versesCount })
  );
  when(
    'DHIKR',
    () =>
      prisma.dhikrLog.findMany({ where, select: { date: true, dhikrTypeId: true, count: true } }),
    (r) => logs.dhikr.push({ day: dayString(r.date), refId: r.dhikrTypeId, count: r.count })
  );
  when(
    'FASTING',
    () => prisma.fastingLog.findMany({ where, select: { date: true, fastingTypeId: true } }),
    (r) => logs.fasting.push({ day: dayString(r.date), refId: r.fastingTypeId })
  );
  when(
    'CHARITY',
    () => prisma.charityLog.findMany({ where, select: { date: true, charityTypeId: true } }),
    (r) => logs.charity.push({ day: dayString(r.date), refId: r.charityTypeId })
  );
  when(
    'STUDY',
    () =>
      prisma.islamicStudyLog.findMany({
        where,
        select: { date: true, subjectId: true, durationMins: true },
      }),
    (r) => logs.study.push({ day: dayString(r.date), refId: r.subjectId, minutes: r.durationMins })
  );
  when(
    'MOVEMENT',
    () =>
      prisma.fitnessLog.findMany({
        where,
        select: { date: true, fitnessActivityId: true, quantity: true, quantityUnit: true },
      }),
    (r) =>
      logs.movement.push({
        day: dayString(r.date),
        refId: r.fitnessActivityId,
        minutes: r.quantityUnit === 'minutes' ? r.quantity : null,
      })
  );
  await Promise.all(read);
  return logs;
}
