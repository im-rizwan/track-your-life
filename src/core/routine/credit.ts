import type { DailyPrayerName, RoutineKind, RoutineUnit } from '@prisma/client';

/**
 * How a routine item's day is counted. An item is ticked on Today (a
 * RoutineEntry) or by logging the thing itself (a Quran, dhikr, study log …):
 * both count towards the day, and nobody has to enter anything twice.
 *
 * Pure functions on plain "YYYY-MM-DD" days, shared by the goals and the
 * Rhythm insights. The app works Today's circles out with the same rules
 * (muhasabah-fe, src/features/routine/credit.ts): change them together.
 */

export type Day = string;
export type Slot = 'FAJR' | 'ZUHR' | 'ASR' | 'MAGHRIB' | 'ISHA';

export interface StepPlan {
  id: string;
  name: string;
  count: number;
  /** The dhikr type it stands for; null when it is only words. */
  refId: string | null;
}

export interface SpanPlan {
  startDate: Day;
  endDate: Day | null;
  unit: RoutineUnit;
  target: number;
  days: number[];
  prayers: DailyPrayerName[];
  steps: StepPlan[];
}

export interface ItemPlan {
  id: string;
  kind: RoutineKind;
  refId: string | null;
  spans: SpanPlan[];
}

/** What was logged outside the routine, as far as a routine can count it. */
export interface CreditLogs {
  prayers: { day: Day; slot: Slot }[];
  otherPrayers: { day: Day; refId: string; rakahs: number }[];
  quran: { day: Day; verses: number }[];
  dhikr: { day: Day; refId: string; count: number }[];
  fasting: { day: Day; refId: string }[];
  charity: { day: Day; refId: string }[];
  study: { day: Day; refId: string; minutes: number }[];
  /** minutes is null for a distance or reps. */
  movement: { day: Day; refId: string; minutes: number | null }[];
}

export const emptyLogs = (): CreditLogs => ({
  prayers: [],
  otherPrayers: [],
  quran: [],
  dhikr: [],
  fasting: [],
  charity: [],
  study: [],
  movement: [],
});

export interface EntryAmount {
  amount: number;
  /** The item's unit when it was ticked. */
  unit: RoutineUnit;
  steps: string[];
}

export interface DayCredit {
  amount: number;
  target: number;
  /** The item falls on this day of the week, in a span that covers it. */
  planned: boolean;
  /** The day reached its target. */
  kept: boolean;
}

export const slotOf = (name: string): Slot => (name === 'JUMMAH' ? 'ZUHR' : (name as Slot));

export const dayString = (d: Date): Day => d.toISOString().slice(0, 10);
export const dayDate = (day: Day): Date => new Date(day + 'T00:00:00.000Z');
export const addDays = (day: Day, n: number): Day =>
  dayString(new Date(dayDate(day).getTime() + n * 86_400_000));
const weekday = (day: Day): number => dayDate(day).getUTCDay();

/** The span that covers a day. Spans of one item never overlap. */
export function spanOn(spans: readonly SpanPlan[], day: Day): SpanPlan | null {
  return spans.find((s) => s.startDate <= day && (s.endDate === null || s.endDate >= day)) ?? null;
}

/** Logs grouped by day once, so a year of days doesn't scan every log again. */
export type LogsByDay = Map<Day, CreditLogs>;

export function groupLogs(logs: CreditLogs): LogsByDay {
  const out: LogsByDay = new Map();
  for (const area of Object.keys(logs) as (keyof CreditLogs)[]) {
    for (const row of logs[area]) {
      let day = out.get(row.day);
      if (!day) {
        day = emptyLogs();
        out.set(row.day, day);
      }
      (day[area] as (typeof row)[]).push(row);
    }
  }
  return out;
}

const sum = <T>(rows: readonly T[], n: (row: T) => number): number =>
  rows.reduce((total, row) => total + n(row), 0);

/** How much of the item was logged elsewhere that day, in the span's own unit. */
export function loggedAmount(
  item: Pick<ItemPlan, 'kind' | 'refId'>,
  span: SpanPlan,
  logs: CreditLogs | undefined
): number {
  if (!logs) return 0;
  const mine = <T extends { refId: string }>(rows: T[]): T[] =>
    item.refId === null ? rows : rows.filter((r) => r.refId === item.refId);
  switch (item.kind) {
    case 'PRAYERS': {
      const chosen = new Set(span.prayers.map(slotOf));
      return new Set(logs.prayers.map((p) => p.slot).filter((s) => chosen.has(s))).size;
    }
    case 'QURAN':
      // Pages and minutes can't be told from a count of verses, so a Quran log
      // doesn't fill them in; it does show that Quran was read (TIMES)
      if (span.unit === 'VERSES') return sum(logs.quran, (q) => q.verses);
      return span.unit === 'TIMES' ? logs.quran.length : 0;
    case 'DHIKR':
      if (span.unit === 'COUNT') return sum(mine(logs.dhikr), (d) => d.count);
      return span.unit === 'TIMES' && item.refId !== null ? mine(logs.dhikr).length : 0;
    case 'OTHER_PRAYER':
      return span.unit === 'RAKAHS'
        ? sum(mine(logs.otherPrayers), (o) => o.rakahs)
        : mine(logs.otherPrayers).length;
    case 'FASTING':
      return mine(logs.fasting).length;
    case 'CHARITY':
      return mine(logs.charity).length;
    case 'STUDY':
      return span.unit === 'MINUTES'
        ? sum(mine(logs.study), (s) => s.minutes)
        : mine(logs.study).length;
    case 'MOVEMENT':
      return span.unit === 'MINUTES'
        ? sum(mine(logs.movement), (m) => m.minutes ?? 0)
        : mine(logs.movement).length;
    default:
      return 0;
  }
}

/** How many times it was logged elsewhere that day, whatever the unit. */
export function loggedTimes(item: Pick<ItemPlan, 'kind' | 'refId'>, logs: CreditLogs): number {
  const mine = (rows: { refId: string }[]): number =>
    rows.filter((r) => item.refId === null || r.refId === item.refId).length;
  switch (item.kind) {
    case 'OTHER_PRAYER':
      return mine(logs.otherPrayers);
    case 'FASTING':
      return mine(logs.fasting);
    case 'CHARITY':
      return mine(logs.charity);
    case 'STUDY':
      return mine(logs.study);
    default:
      return 0;
  }
}

/** The steps done that day: ticked, or their dhikr logged often enough. */
export function stepsDone(
  span: SpanPlan,
  logs: CreditLogs | undefined,
  entry: EntryAmount | undefined
): string[] {
  const ticked = new Set(entry?.steps ?? []);
  return span.steps
    .filter(
      (step) =>
        ticked.has(step.id) ||
        (step.refId !== null &&
          sum(
            (logs?.dhikr ?? []).filter((d) => d.refId === step.refId),
            (d) => d.count
          ) >= step.count)
    )
    .map((step) => step.id);
}

/** One item on one day, or null when no span covers it (before it began, paused, or taken out). */
export function creditDay(
  item: ItemPlan,
  day: Day,
  logs: CreditLogs | undefined,
  entry: EntryAmount | undefined
): DayCredit | null {
  const span = spanOn(item.spans, day);
  if (!span) return null;
  const amount =
    span.unit === 'STEPS'
      ? stepsDone(span, logs, entry).length
      : // An amount ticked in another unit (pages before, minutes now) doesn't add up
        loggedAmount(item, span, logs) + (entry?.unit === span.unit ? entry.amount : 0);
  return {
    amount,
    target: span.target,
    planned: span.days.includes(weekday(day)),
    kept: amount >= span.target,
  };
}

/** Every day from start to end, both included. */
export function eachDay(start: Day, end: Day): Day[] {
  const out: Day[] = [];
  for (let day = start; day <= end; day = addDays(day, 1)) out.push(day);
  return out;
}

// ── Milestones ───────────────────────────────────────────────────────────────

/** Where a goal's milestones fall: each quarter of the way, and every step of a small goal. */
export function milestonesAt(target: number): number[] {
  if (target <= 4) return Array.from({ length: target }, (_, i) => i + 1);
  return [...new Set([0.25, 0.5, 0.75, 1].map((q) => Math.ceil(target * q)))];
}

/** The day a running total first reached each milestone, from amounts by day (oldest first). */
export function reachedOn(
  amounts: readonly { day: Day; amount: number }[],
  marks: readonly number[]
): { at: number; reachedOn: Day | null }[] {
  let total = 0;
  const reached = new Map<number, Day>();
  for (const { day, amount } of amounts) {
    total += amount;
    for (const at of marks) if (total >= at && !reached.has(at)) reached.set(at, day);
  }
  return marks.map((at) => ({ at, reachedOn: reached.get(at) ?? null }));
}
