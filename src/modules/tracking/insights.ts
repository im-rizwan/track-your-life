import type { RoutineKind } from '@prisma/client';
import { prisma } from '../../core/database/prisma.client';
import {
  creditDay,
  eachDay,
  emptyLogs,
  groupLogs,
  loggedTimes,
  slotOf,
  spanOn,
  type Slot,
} from '../../core/routine/credit';
import { entryKey, findEntries, findItemPlans } from '../../core/routine/load';

/**
 * Range insights for the Rhythm tab: everything its calendars and reports
 * show for a range, worked out on the server in one call, so a year's report
 * is one small answer instead of dozens of list pages on a phone.
 *
 * What counts (flows/15 and the decisions of 15 December):
 * - Only what was logged is counted: days logged, never days out of a total.
 * - A daily prayer logged as MISSED ("Not prayed") is never counted, in any
 *   total or shade. Jumu'ah fills the Zuhr slot, and each slot counts once a
 *   day (older data can hold two rows in one; see onePerSlot).
 * - A task counts only once it is done (status COMPLETED), on its own date.
 * - Health is sleep, movement, food and fitrah together.
 * - What was ticked in a routine counts like a log of the same thing: its area
 *   that day, and its amount in the totals where the units agree (100 dhikr,
 *   10 verses, 20 minutes). Something of the person's own counts under tasks.
 * - routine sets what was kept beside what was planned, for the items the
 *   person chose and on the days they chose them, and never for anything else.
 * - Dates are calendar days (the person's own day, stored at midnight UTC).
 */

/** The nine areas a Rhythm day can have, in the order the screens list them. */
export const INSIGHT_AREAS = [
  'prayer',
  'quran',
  'dhikr',
  'fasting',
  'charity',
  'study',
  'skills',
  'health',
  'tasks',
] as const;
export type InsightArea = (typeof INSIGHT_AREAS)[number];

const FIVE = ['FAJR', 'ZUHR', 'ASR', 'MAGHRIB', 'ISHA'] as const;

/** Where a routine item's days show on the Rhythm calendar. */
const AREA_OF: Record<RoutineKind, InsightArea> = {
  PRAYERS: 'prayer',
  OTHER_PRAYER: 'prayer',
  QURAN: 'quran',
  DHIKR: 'dhikr',
  FASTING: 'fasting',
  CHARITY: 'charity',
  STUDY: 'study',
  MOVEMENT: 'health',
  CUSTOM: 'tasks',
};
const dayOf = (d: Date): string => d.toISOString().slice(0, 10);

interface DayAcc {
  areas: Set<InsightArea>;
  slots: Set<Slot>;
  quranVerses: number;
  tasksDone: number;
  routinePlanned: number;
  routineKept: number;
}

/** A counter keyed by an item's id, keeping its name for the answer. */
class Tally {
  private rows = new Map<
    string,
    { id: string; name: string; isDefault: boolean; count: number; days: Set<string> }
  >();
  add(
    item: { id: string; name: string; isDefault?: boolean } | null | undefined,
    day: string,
    amount = 1
  ): void {
    if (!item) return;
    const row = this.rows.get(item.id) ?? {
      id: item.id,
      name: item.name,
      isDefault: !!item.isDefault,
      count: 0,
      days: new Set<string>(),
    };
    row.count += amount;
    row.days.add(day);
    this.rows.set(item.id, row);
  }
  /** Largest first, then by name, so the answer is stable. */
  list(): { id: string; name: string; isDefault: boolean; count: number; days: number }[] {
    return [...this.rows.values()]
      .map((r) => ({
        id: r.id,
        name: r.name,
        isDefault: r.isDefault,
        count: r.count,
        days: r.days.size,
      }))
      .sort((a, b) => b.count - a.count || a.name.localeCompare(b.name));
  }
}

const byCountThenName =
  <T extends { name: string }>(key: (row: T) => number) =>
  (a: T, b: T) =>
    key(b) - key(a) || a.name.localeCompare(b.name);

function median(values: number[]): number | null {
  if (values.length === 0) return null;
  const sorted = [...values].sort((a, b) => a - b);
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2 ? sorted[mid]! : Math.round((sorted[mid - 1]! + sorted[mid]!) / 2);
}

/**
 * One prayer per day and slot, leaving out MISSED. Before the one-log-per-prayer
 * check (15 December 2026) a day could hold two rows in one slot, such as a
 * Friday's Zuhr and Jumu'ah or two Fajr rows. Every prayer number counts slots,
 * so the totals, the bars and the day's count agree: of the rows in a slot that
 * aren't MISSED, the one changed last is kept.
 */
function onePerSlot<
  T extends {
    id: string;
    date: Date;
    updatedAt: Date;
    prayerName: string;
    prayerStatus: { name: string };
  },
>(logs: T[]): T[] {
  const kept = new Map<string, T>();
  for (const log of logs) {
    if (log.prayerStatus.name === 'MISSED') continue;
    const key = `${dayOf(log.date)}|${slotOf(log.prayerName)}`;
    const held = kept.get(key);
    const later =
      !held ||
      log.updatedAt.getTime() > held.updatedAt.getTime() ||
      (log.updatedAt.getTime() === held.updatedAt.getTime() && log.id > held.id);
    if (later) kept.set(key, log);
  }
  return [...kept.values()];
}

/**
 * Everything the Rhythm views show for `start` to `end` (inclusive, at most
 * 366 days). `today` is the person's own date: a day still under way is only
 * counted as planned once it is kept, so a morning never reads as a gap.
 */
export async function findRangeInsights(
  userId: string,
  start: string,
  end: string,
  today: string | null = null
) {
  const from = new Date(start + 'T00:00:00.000Z');
  const to = new Date(end + 'T23:59:59.999Z');
  const where = { userId, date: { gte: from, lte: to } };
  const named = { select: { id: true, name: true, isDefault: true } } as const;

  const [
    daily,
    other,
    quran,
    dhikr,
    fasting,
    charity,
    study,
    skillLogs,
    fitness,
    nutrition,
    sleep,
    fitrah,
    tasks,
    holds,
    skills,
    routineItems,
    routineEntries,
  ] = await Promise.all([
    prisma.dailyPrayerLog.findMany({
      where,
      select: {
        id: true,
        date: true,
        updatedAt: true,
        prayerName: true,
        khushuRating: true,
        prayerStatus: { select: { name: true, label: true, sortOrder: true } },
        prayerLocation: named,
      },
    }),
    prisma.otherPrayerLog.findMany({
      where,
      select: { date: true, rakahs: true, otherPrayerType: named },
    }),
    prisma.quranLog.findMany({
      where,
      select: {
        date: true,
        surahName: true,
        surahNumber: true,
        versesCount: true,
        quranActivityType: { select: { name: true, label: true, sortOrder: true } },
      },
    }),
    prisma.dhikrLog.findMany({ where, select: { date: true, count: true, dhikrType: named } }),
    prisma.fastingLog.findMany({ where, select: { date: true, fastingType: named } }),
    prisma.charityLog.findMany({ where, select: { date: true, charityType: named } }),
    prisma.islamicStudyLog.findMany({
      where,
      select: { date: true, durationMins: true, subject: named },
    }),
    prisma.skillProgressLog.findMany({
      where,
      select: { date: true, createdAt: true, skillId: true, progress: true },
    }),
    prisma.fitnessLog.findMany({
      where,
      select: { date: true, quantity: true, quantityUnit: true, fitnessActivity: named },
    }),
    prisma.nutritionLog.findMany({ where, select: { date: true, nutritionFood: named } }),
    prisma.sleepLog.findMany({
      where,
      select: { date: true, bedtime: true, wakeupTime: true, sleepQuality: true },
    }),
    prisma.fitrahPracticeLog.findMany({
      where,
      select: { date: true, practices: { select: { practice: named } } },
    }),
    prisma.task.findMany({
      where: { ...where, taskStatus: { name: 'COMPLETED' } },
      select: { date: true, intentionId: true },
    }),
    prisma.intentionLog.findMany({
      where: {
        userId,
        // A hold covers startDate (or its log date) to endDate; with a start and no end it is still going.
        AND: [
          { OR: [{ startDate: { lte: to } }, { startDate: null, date: { lte: to } }] },
          {
            OR: [
              { endDate: { gte: from } },
              { endDate: null, startDate: { not: null } },
              { endDate: null, startDate: null, date: { gte: from } },
            ],
          },
        ],
      },
      orderBy: [{ startDate: 'asc' }, { date: 'asc' }, { createdAt: 'asc' }],
      select: {
        id: true,
        intentionId: true,
        startDate: true,
        endDate: true,
        date: true,
        intention: { select: { name: true } },
      },
    }),
    prisma.skill.findMany({
      where: {
        userId,
        OR: [
          // A skill not archived that existed by the range's end (made by then,
          // or with an entry dated by then), so a later skill isn't listed
          {
            archivedAt: null,
            OR: [{ createdAt: { lte: to } }, { progressLogs: { some: { date: { lte: to } } } }],
          },
          // Any skill, archived or not, with entries in the range
          { progressLogs: { some: where } },
        ],
      },
      orderBy: { createdAt: 'asc' },
      select: {
        id: true,
        name: true,
        archivedAt: true,
        topics: { where: { archivedAt: null }, select: { isPending: true } },
        // The last entry before the range: where the skill stood as it began
        progressLogs: {
          where: { date: { lt: from } },
          orderBy: [{ date: 'desc' }, { createdAt: 'desc' }],
          take: 1,
          select: { progress: true },
        },
      },
    }),
    findItemPlans(userId),
    findEntries(userId, start, end),
  ]);

  const days = new Map<string, DayAcc>();
  const dayAcc = (d: Date): DayAcc => {
    const key = dayOf(d);
    let acc = days.get(key);
    if (!acc) {
      acc = {
        areas: new Set(),
        slots: new Set(),
        quranVerses: 0,
        tasksDone: 0,
        routinePlanned: 0,
        routineKept: 0,
      };
      days.set(key, acc);
    }
    return acc;
  };

  // ── Prayer ──
  const slotDays: Record<Slot, Set<string>> = {
    FAJR: new Set(),
    ZUHR: new Set(),
    ASR: new Set(),
    MAGHRIB: new Set(),
    ISHA: new Set(),
  };
  const statuses = new Map<
    string,
    { name: string; label: string; sortOrder: number; count: number }
  >();
  const locations = new Tally();
  const ratings = new Map<number, number>();
  let prayersLogged = 0;
  for (const log of onePerSlot(daily)) {
    const day = dayOf(log.date);
    const slot = slotOf(log.prayerName);
    const acc = dayAcc(log.date);
    acc.areas.add('prayer');
    acc.slots.add(slot);
    slotDays[slot].add(day);
    prayersLogged += 1;
    const s = statuses.get(log.prayerStatus.name) ?? { ...log.prayerStatus, count: 0 };
    s.count += 1;
    statuses.set(log.prayerStatus.name, s);
    locations.add(log.prayerLocation, day);
    if (log.khushuRating && log.khushuRating >= 1 && log.khushuRating <= 5) {
      ratings.set(log.khushuRating, (ratings.get(log.khushuRating) ?? 0) + 1);
    }
  }
  const otherPrayers = new Tally();
  for (const log of other) {
    dayAcc(log.date).areas.add('prayer');
    otherPrayers.add(log.otherPrayerType, dayOf(log.date));
  }

  // ── Quran ──
  const activities = new Map<
    string,
    { name: string; label: string; sortOrder: number; verses: number }
  >();
  const surahs = new Map<number, { surahNumber: number; surahName: string; verses: number }>();
  const quranDays = new Set<string>();
  let verses = 0;
  for (const log of quran) {
    const acc = dayAcc(log.date);
    acc.areas.add('quran');
    acc.quranVerses += log.versesCount;
    quranDays.add(dayOf(log.date));
    verses += log.versesCount;
    const a = activities.get(log.quranActivityType.name) ?? { ...log.quranActivityType, verses: 0 };
    a.verses += log.versesCount;
    activities.set(log.quranActivityType.name, a);
    const s = surahs.get(log.surahNumber) ?? {
      surahNumber: log.surahNumber,
      surahName: log.surahName,
      verses: 0,
    };
    s.verses += log.versesCount;
    surahs.set(log.surahNumber, s);
  }

  // ── Dhikr, fasts and giving ──
  const dhikrTypes = new Tally();
  const dhikrDays = new Set<string>();
  let dhikrCount = 0;
  for (const log of dhikr) {
    dayAcc(log.date).areas.add('dhikr');
    dhikrDays.add(dayOf(log.date));
    dhikrCount += log.count;
    dhikrTypes.add(log.dhikrType, dayOf(log.date), log.count);
  }
  const fastingTypes = new Tally();
  for (const log of fasting) {
    dayAcc(log.date).areas.add('fasting');
    fastingTypes.add(log.fastingType, dayOf(log.date));
  }
  const charityTypes = new Tally();
  for (const log of charity) {
    dayAcc(log.date).areas.add('charity');
    charityTypes.add(log.charityType, dayOf(log.date));
  }

  // ── Study and skills ──
  const subjects = new Tally();
  const studyDays = new Set<string>();
  let studyMinutes = 0;
  for (const log of study) {
    dayAcc(log.date).areas.add('study');
    studyDays.add(dayOf(log.date));
    studyMinutes += log.durationMins;
    subjects.add(log.subject, dayOf(log.date), log.durationMins);
  }
  const skillEntries = new Map<string, { date: Date; createdAt: Date; progress: number }[]>();
  for (const log of skillLogs) {
    dayAcc(log.date).areas.add('skills');
    const list = skillEntries.get(log.skillId) ?? [];
    list.push(log);
    skillEntries.set(log.skillId, list);
  }

  // ── Health ──
  const activitiesMoved = new Tally();
  const movedDays = new Set<string>();
  let movedMinutes = 0;
  for (const log of fitness) {
    dayAcc(log.date).areas.add('health');
    // Only time counts as "moved"; reps and distances are kept in their own lists
    if (log.quantityUnit === 'minutes') {
      movedMinutes += log.quantity;
      movedDays.add(dayOf(log.date));
      activitiesMoved.add(log.fitnessActivity, dayOf(log.date), log.quantity);
    }
  }
  const foods = new Tally();
  for (const log of nutrition) {
    dayAcc(log.date).areas.add('health');
    foods.add(log.nutritionFood, dayOf(log.date));
  }
  const nights = new Set<string>();
  const qualities = new Map<number, Set<string>>();
  const sleepMinutes: number[] = [];
  for (const log of sleep) {
    const day = dayOf(log.date);
    dayAcc(log.date).areas.add('health');
    nights.add(day);
    const mins = Math.round((log.wakeupTime.getTime() - log.bedtime.getTime()) / 60_000);
    if (mins > 0) sleepMinutes.push(mins);
    if (log.sleepQuality && log.sleepQuality >= 1 && log.sleepQuality <= 5) {
      const set = qualities.get(log.sleepQuality) ?? new Set<string>();
      set.add(day);
      qualities.set(log.sleepQuality, set);
    }
  }
  const practices = new Tally();
  for (const log of fitrah) {
    dayAcc(log.date).areas.add('health');
    // One log can hold several practices; each counts once that day
    const seen = new Set<string>();
    for (const { practice } of log.practices) {
      if (seen.has(practice.id)) continue;
      seen.add(practice.id);
      practices.add(practice, dayOf(log.date));
    }
  }

  // ── Intentions and tasks ──
  const doneDaysByIntention = new Map<string, string[]>();
  for (const task of tasks) {
    const acc = dayAcc(task.date);
    acc.areas.add('tasks');
    acc.tasksDone += 1;
    if (task.intentionId) {
      const list = doneDaysByIntention.get(task.intentionId) ?? [];
      list.push(dayOf(task.date));
      doneDaysByIntention.set(task.intentionId, list);
    }
  }
  /**
   * Tasks done for a hold's intention within that hold's own dates (inside the
   * range), so two holds of one intention each show their own count. A hold
   * runs from startDate (or its log date) to endDate; with a start and no end
   * it is still going; with neither it is its log date alone.
   */
  const tasksDoneInHold = (h: (typeof holds)[number]): number => {
    const holdStart = dayOf(h.startDate ?? h.date);
    const holdEnd = h.endDate ? dayOf(h.endDate) : h.startDate ? end : dayOf(h.date);
    const lo = holdStart > start ? holdStart : start;
    const hi = holdEnd < end ? holdEnd : end;
    return (doneDaysByIntention.get(h.intentionId) ?? []).filter((d) => d >= lo && d <= hi).length;
  };

  // ── Routine ──
  const credit = emptyLogs();
  for (const log of onePerSlot(daily)) {
    credit.prayers.push({ day: dayOf(log.date), slot: slotOf(log.prayerName) });
  }
  for (const log of other) {
    credit.otherPrayers.push({
      day: dayOf(log.date),
      refId: log.otherPrayerType.id,
      rakahs: log.rakahs ?? 0,
    });
  }
  for (const log of quran) credit.quran.push({ day: dayOf(log.date), verses: log.versesCount });
  for (const log of dhikr) {
    credit.dhikr.push({ day: dayOf(log.date), refId: log.dhikrType.id, count: log.count });
  }
  for (const log of fasting) {
    credit.fasting.push({ day: dayOf(log.date), refId: log.fastingType.id });
  }
  for (const log of charity) {
    credit.charity.push({ day: dayOf(log.date), refId: log.charityType.id });
  }
  for (const log of study) {
    credit.study.push({
      day: dayOf(log.date),
      refId: log.subject.id,
      minutes: log.durationMins,
    });
  }
  for (const log of fitness) {
    credit.movement.push({
      day: dayOf(log.date),
      refId: log.fitnessActivity.id,
      minutes: log.quantityUnit === 'minutes' ? log.quantity : null,
    });
  }
  const creditByDay = groupLogs(credit);
  let fasts = fasting.length;
  // Days with a fast already counted: one day holds one fast, however many items it was ticked on
  const fastDays = new Set(fasting.map((f) => dayOf(f.date)));
  let gifts = charity.length;
  let studySessions = study.length;
  const routine = [];
  const tickedItems = new Set([...routineEntries.keys()].map((key) => key.split('|')[0]));
  const inRange = routineItems.filter(
    (item) =>
      item.spans.some((s) => s.startDate <= end && (s.endDate === null || s.endDate >= start)) ||
      tickedItems.has(item.id)
  );
  for (const item of inRange) {
    const area = AREA_OF[item.kind];
    // What the item counts as in the totals: its list item, or itself when it stands for any
    const named = { id: item.refId ?? item.id, name: item.name };
    const keptDays: string[] = [];
    const partDays: string[] = [];
    let planned = 0;
    let keptPlanned = 0;
    // A total is in one unit, the newest: pages from before a change to minutes are left out of it
    const unitNow = item.spans.filter((s) => s.startDate <= end).pop()?.unit;
    let total = 0;
    for (const day of eachDay(start, end)) {
      const entry = routineEntries.get(entryKey(item.id, day));
      const span = spanOn(item.spans, day);
      const logs = creditByDay.get(day);
      const ticked = !!entry && (entry.amount > 0 || entry.steps.length > 0);
      if (ticked) {
        const date = new Date(day + 'T00:00:00.000Z');
        const acc = dayAcc(date);
        acc.areas.add(area);
        const { amount, unit } = entry;
        // Ticked and also logged as itself: that is one fast, one prayer, one sitting
        const alsoLogged = !!logs && loggedTimes(item, logs) > 0;
        if (item.kind === 'QURAN') {
          quranDays.add(day);
          if (unit === 'VERSES') {
            verses += amount;
            acc.quranVerses += amount;
          }
        } else if (item.kind === 'DHIKR') {
          dhikrDays.add(day);
          if (unit === 'COUNT' && amount > 0) {
            dhikrCount += amount;
            dhikrTypes.add(named, day, amount);
          }
          for (const step of span?.steps ?? []) {
            if (!entry.steps.includes(step.id)) continue;
            // A step ticked over what was already logged adds only the rest of it
            const already = (logs?.dhikr ?? [])
              .filter((d) => step.refId !== null && d.refId === step.refId)
              .reduce((n, d) => n + d.count, 0);
            const rest = Math.max(0, step.count - already);
            dhikrCount += rest;
            if (rest) dhikrTypes.add({ id: step.refId ?? step.id, name: step.name }, day, rest);
          }
        } else if (item.kind === 'OTHER_PRAYER') {
          if (!alsoLogged) otherPrayers.add(named, day);
        } else if (item.kind === 'FASTING') {
          if (!fastDays.has(day)) {
            fastDays.add(day);
            fasts += 1;
            fastingTypes.add(named, day);
          }
        } else if (item.kind === 'CHARITY') {
          if (!alsoLogged) {
            gifts += 1;
            charityTypes.add(named, day);
          }
        } else if (item.kind === 'STUDY') {
          studyDays.add(day);
          if (!alsoLogged) studySessions += 1;
          if (unit === 'MINUTES') {
            studyMinutes += amount;
            subjects.add(named, day, amount);
          }
        } else if (item.kind === 'MOVEMENT' && unit === 'MINUTES') {
          movedMinutes += amount;
          movedDays.add(day);
          activitiesMoved.add(named, day, amount);
        }
      }
      const result = creditDay(item, day, logs, entry);
      if (!result) continue;
      if (span?.unit === unitNow) total += result.amount;
      if (result.kept) keptDays.push(day);
      else if (result.amount > 0) partDays.push(day);
      if (result.planned && (result.kept || today === null || day < today)) {
        planned += 1;
        const acc = dayAcc(new Date(day + 'T00:00:00.000Z'));
        acc.routinePlanned += 1;
        if (result.kept) {
          keptPlanned += 1;
          acc.routineKept += 1;
        }
      }
    }
    if (planned || keptDays.length || partDays.length) {
      routine.push({
        id: item.id,
        name: item.name,
        kind: item.kind,
        unit: unitNow!,
        planned,
        kept: keptPlanned,
        amount: total,
        keptDays,
        partDays,
      });
    }
  }

  const dayRows = [...days.entries()]
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
    .map(([date, acc]) => ({
      date,
      areas: INSIGHT_AREAS.filter((a) => acc.areas.has(a)),
      prayers: acc.slots.size,
      quranVerses: acc.quranVerses,
      tasksDone: acc.tasksDone,
      routinePlanned: acc.routinePlanned,
      routineKept: acc.routineKept,
    }));

  return {
    startDate: start,
    endDate: end,
    days: dayRows,
    prayers: {
      logged: prayersLogged,
      days: dayRows.filter((d) => d.prayers > 0).length,
      byPrayer: FIVE.map((name) => ({ name, days: slotDays[name].size })),
      byStatus: [...statuses.values()]
        .sort((a, b) => a.sortOrder - b.sortOrder)
        .map(({ name, label, count }) => ({ name, label, count })),
      byLocation: locations
        .list()
        .map(({ id, name, isDefault, count }) => ({ id, name, isDefault, count })),
      byRating: [5, 4, 3, 2, 1]
        .map((rating) => ({ rating, count: ratings.get(rating) ?? 0 }))
        .filter((r) => r.count > 0),
      other: otherPrayers.list(),
    },
    quran: {
      verses,
      days: quranDays.size,
      byActivity: [...activities.values()]
        .sort((a, b) => b.verses - a.verses || a.sortOrder - b.sortOrder)
        .map(({ name, label, verses: v }) => ({ name, label, verses: v })),
      bySurah: [...surahs.values()].sort(
        (a, b) => b.verses - a.verses || a.surahNumber - b.surahNumber
      ),
    },
    dhikr: {
      count: dhikrCount,
      days: dhikrDays.size,
      byType: dhikrTypes.list().map(({ id, name, count }) => ({ id, name, count })),
    },
    fasting: {
      count: fasts,
      byType: fastingTypes.list().map(({ id, name, count }) => ({ id, name, count })),
    },
    charity: {
      count: gifts,
      byType: charityTypes.list().map(({ id, name, count }) => ({ id, name, count })),
    },
    study: {
      minutes: studyMinutes,
      sessions: studySessions,
      days: studyDays.size,
      bySubject: subjects.list().map(({ id, name, count }) => ({ id, name, minutes: count })),
    },
    skills: skills.map((skill) => {
      const entries = (skillEntries.get(skill.id) ?? []).sort(
        (a, b) =>
          a.date.getTime() - b.date.getTime() || a.createdAt.getTime() - b.createdAt.getTime()
      );
      return {
        id: skill.id,
        name: skill.name,
        archived: skill.archivedAt !== null,
        progressBefore: skill.progressLogs[0]?.progress ?? null,
        firstProgress: entries[0]?.progress ?? null,
        lastProgress: entries[entries.length - 1]?.progress ?? null,
        entries: entries.length,
        topicsCovered: skill.topics.filter((t) => !t.isPending).length,
        topicsTotal: skill.topics.length,
      };
    }),
    health: {
      days: dayRows.filter((d) => d.areas.includes('health')).length,
      sleep: {
        nights: nights.size,
        typicalMinutes: median(sleepMinutes),
        byQuality: [5, 4, 3, 2, 1]
          .map((quality) => ({ quality, nights: qualities.get(quality)?.size ?? 0 }))
          .filter((q) => q.nights > 0),
      },
      movement: {
        minutes: movedMinutes,
        days: movedDays.size,
        byActivity: activitiesMoved
          .list()
          .map(({ id, name, count }) => ({ id, name, minutes: count })),
      },
      foods: foods
        .list()
        .sort(byCountThenName((r) => r.days))
        .map(({ id, name, isDefault, days: d }) => ({ id, name, isDefault, days: d })),
      fitrah: practices
        .list()
        .sort(byCountThenName((r) => r.days))
        .map(({ id, name, isDefault, days: d }) => ({ id, name, isDefault, days: d })),
    },
    tasks: { done: tasks.length },
    routine: {
      planned: routine.reduce((n, r) => n + r.planned, 0),
      kept: routine.reduce((n, r) => n + r.kept, 0),
      items: routine,
    },
    intentions: holds.map((h) => ({
      id: h.id,
      intentionId: h.intentionId,
      name: h.intention.name,
      startDate: h.startDate ? dayOf(h.startDate) : null,
      endDate: h.endDate ? dayOf(h.endDate) : null,
      date: dayOf(h.date),
      tasksDone: tasksDoneInHold(h),
    })),
  };
}

export type RangeInsights = Awaited<ReturnType<typeof findRangeInsights>>;
