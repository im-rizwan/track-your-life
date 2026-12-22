import { z } from 'zod';
import {
  calendarDateSchema,
  changeDateSchema,
  createSanitizedString,
  cuidSchema,
  trackingDateSchema,
} from '../../../core/utils/common-schemas';

export const ROUTINE_KINDS = [
  'PRAYERS',
  'QURAN',
  'DHIKR',
  'OTHER_PRAYER',
  'FASTING',
  'CHARITY',
  'STUDY',
  'MOVEMENT',
  'CUSTOM',
] as const;
export const ROUTINE_UNITS = [
  'PRAYERS',
  'VERSES',
  'PAGES',
  'MINUTES',
  'COUNT',
  'RAKAHS',
  'STEPS',
  'TIMES',
] as const;
export const ROUTINE_PARTS = ['MORNING', 'DAY', 'EVENING', 'ANY'] as const;
const PRAYERS = ['FAJR', 'ZUHR', 'ASR', 'MAGHRIB', 'ISHA'] as const;

/** The units each kind can be measured in. */
export const UNITS_OF: Record<
  (typeof ROUTINE_KINDS)[number],
  readonly (typeof ROUTINE_UNITS)[number][]
> = {
  PRAYERS: ['PRAYERS'],
  QURAN: ['PAGES', 'VERSES', 'MINUTES', 'TIMES'],
  DHIKR: ['COUNT', 'STEPS', 'TIMES'],
  OTHER_PRAYER: ['RAKAHS', 'TIMES'],
  FASTING: ['TIMES'],
  CHARITY: ['TIMES'],
  STUDY: ['MINUTES', 'TIMES'],
  MOVEMENT: ['MINUTES', 'TIMES'],
  CUSTOM: ['TIMES', 'MINUTES', 'COUNT', 'PAGES'],
};

const MAX_TARGET = 100_000;
const nameSchema = createSanitizedString(1, 80);
/** An id the app makes for a step or a milestone of the person's own. */
const localIdSchema = z.string().trim().min(1).max(64);
const amountSchema = z.number().int().min(0).max(MAX_TARGET);
const uniqueIds = (rows: { id: string }[]): boolean =>
  new Set(rows.map((r) => r.id)).size === rows.length;

const stepSchema = z.object({
  id: localIdSchema,
  name: nameSchema,
  count: z.number().int().min(1).max(MAX_TARGET),
  refId: cuidSchema.nullable().default(null),
});

/** How much, and on which days. */
const planFields = {
  unit: z.enum(ROUTINE_UNITS),
  target: z.number().int().min(1).max(MAX_TARGET),
  days: z
    .array(z.number().int().min(0).max(6))
    .min(1, 'Choose at least one day')
    .max(7)
    .default([0, 1, 2, 3, 4, 5, 6])
    .transform((d) => [...new Set(d)].sort((a, b) => a - b)),
  prayers: z
    .array(z.enum(PRAYERS))
    .max(5)
    .default([])
    .transform((p) => PRAYERS.filter((x) => p.includes(x))),
  steps: z.array(stepSchema).max(20).refine(uniqueIds, 'Each step needs its own id').default([]),
};

export const createItemSchema = z.object({
  body: z
    .object({
      kind: z.enum(ROUTINE_KINDS),
      name: nameSchema,
      refId: cuidSchema.nullable().optional(),
      part: z.enum(ROUTINE_PARTS).optional(),
      startDate: trackingDateSchema,
      ...planFields,
    })
    .refine((b) => UNITS_OF[b.kind].includes(b.unit), {
      message: 'That unit does not fit this kind of routine',
      path: ['unit'],
    }),
});

export const updateItemSchema = z.object({
  params: z.object({ id: cuidSchema }),
  body: z.object({
    name: nameSchema.optional(),
    refId: cuidSchema.nullable().optional(),
    part: z.enum(ROUTINE_PARTS).optional(),
  }),
});

export const planItemSchema = z.object({
  params: z.object({ id: cuidSchema }),
  body: z.object({ from: changeDateSchema, ...planFields }),
});

/** Pause, resume, take out or bring back, from a day on. */
export const fromDaySchema = z.object({
  params: z.object({ id: cuidSchema }),
  body: z.object({ from: changeDateSchema }),
});

export const orderSchema = z.object({
  body: z.object({
    ids: z
      .array(cuidSchema)
      .min(1)
      .max(100)
      .refine((ids) => new Set(ids).size === ids.length, 'Each item can appear once'),
  }),
});

export const idSchema = z.object({ params: z.object({ id: cuidSchema }) });

export const setDaySchema = z.object({
  params: z.object({ id: cuidSchema, date: trackingDateSchema }),
  body: z.object({
    amount: amountSchema.default(0),
    steps: z.array(localIdSchema).max(20).default([]),
    /** Adding to a day that may hold more, from another device: never less than what is there. */
    raise: z.boolean().default(false),
  }),
});

export const clearDaySchema = z.object({
  params: z.object({ id: cuidSchema, date: trackingDateSchema }),
});

// ── Goals ────────────────────────────────────────────────────────────────────

export const GOAL_KINDS = ['KEEP', 'REACH', 'STEPS'] as const;
export const MAX_GOAL_DAYS = 366;

const stepTitle = { id: localIdSchema, title: createSanitizedString(1, 120) };
/** A goal can be years old, and put back as it was after being deleted: any day gone by will do. */
const pastDaySchema = (field: string) =>
  calendarDateSchema(field).refine(
    (d) => d >= '2000-01-01' && d <= new Date(Date.now() + 86_400_000).toISOString().slice(0, 10),
    `${field} cannot be in the future`
  );
const goalStepSchema = z.object({
  ...stepTitle,
  doneOn: pastDaySchema('doneOn').nullable().default(null),
});
/** On a change, a milestone sent without doneOn keeps the day it has. */
const goalStepChangeSchema = z.object({
  ...stepTitle,
  doneOn: pastDaySchema('doneOn').nullable().optional(),
});

const goalDays = (b: { startDate: string; endDate?: string | null }): number =>
  b.endDate ? (Date.parse(b.endDate) - Date.parse(b.startDate)) / 86_400_000 + 1 : 0;

export const createGoalSchema = z.object({
  body: z
    .object({
      kind: z.enum(GOAL_KINDS),
      title: createSanitizedString(1, 120),
      itemId: cuidSchema.optional(),
      target: z.number().int().min(1).max(10_000_000).optional(),
      startDate: pastDaySchema('startDate'),
      endDate: calendarDateSchema('endDate').nullable().optional(),
      steps: z
        .array(goalStepSchema)
        .max(30)
        .refine(uniqueIds, 'Each milestone needs its own id')
        .default([]),
    })
    .refine((b) => !b.endDate || b.endDate >= b.startDate, {
      message: 'endDate must be on or after startDate',
      path: ['endDate'],
    })
    .refine((b) => goalDays(b) <= MAX_GOAL_DAYS, {
      message: `A goal can run for at most ${MAX_GOAL_DAYS} days`,
      path: ['endDate'],
    })
    .refine((b) => b.kind === 'STEPS' || !!b.itemId, {
      message: 'Choose the routine item this goal is about',
      path: ['itemId'],
    })
    .refine((b) => b.kind === 'STEPS' || !!b.target, {
      message: 'Choose how much to aim for',
      path: ['target'],
    })
    .refine((b) => b.kind !== 'STEPS' || b.steps.length > 0, {
      message: 'Add at least one milestone',
      path: ['steps'],
    })
    .refine((b) => b.kind !== 'KEEP' || !b.endDate || (b.target ?? 0) <= goalDays(b), {
      message: 'There are fewer days than that before the end date',
      path: ['target'],
    }),
});

export const updateGoalSchema = z.object({
  params: z.object({ id: cuidSchema }),
  body: z.object({
    title: createSanitizedString(1, 120).optional(),
    target: z.number().int().min(1).max(10_000_000).optional(),
    endDate: calendarDateSchema('endDate').nullable().optional(),
    steps: z
      .array(goalStepChangeSchema)
      .min(1, 'Add at least one milestone')
      .max(30)
      .refine(uniqueIds, 'Each milestone needs its own id')
      .optional(),
  }),
});

/** Letting a goal go on a day, or taking it up again (null). */
export const endGoalSchema = z.object({
  params: z.object({ id: cuidSchema }),
  body: z.object({ endedOn: pastDaySchema('endedOn').nullable() }),
});

export const goalStepDoneSchema = z.object({
  params: z.object({ id: cuidSchema, stepId: localIdSchema }),
  body: z.object({ doneOn: trackingDateSchema.nullable() }),
});

export type CreateItemDto = z.infer<typeof createItemSchema>['body'];
export type UpdateItemDto = z.infer<typeof updateItemSchema>['body'];
export type PlanItemDto = z.infer<typeof planItemSchema>['body'];
export type SetDayDto = z.infer<typeof setDaySchema>['body'];
export type CreateGoalDto = z.infer<typeof createGoalSchema>['body'];
export type UpdateGoalDto = z.infer<typeof updateGoalSchema>['body'];
export type GoalStep = z.infer<typeof goalStepSchema>;
