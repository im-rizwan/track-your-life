import { z } from 'zod';

export const daySummarySchema = z.object({
  query: z.object({
    date: z
      .string()
      .regex(/^\d{4}-\d{2}-\d{2}$/, 'Date must be in YYYY-MM-DD format')
      .refine((d) => !Number.isNaN(new Date(d + 'T00:00:00.000Z').getTime()), 'Invalid date'),
  }),
});

export type DaySummaryQuery = z.infer<typeof daySummarySchema>['query'];

const MAX_RANGE_DAYS = 366;
const dayString = (name: string) =>
  z
    .string()
    .regex(/^\d{4}-\d{2}-\d{2}$/, `${name} must be in YYYY-MM-DD format`)
    .refine((d) => !Number.isNaN(new Date(d + 'T00:00:00.000Z').getTime()), 'Invalid date');

export const daysSummarySchema = z.object({
  query: z
    .object({ startDate: dayString('startDate'), endDate: dayString('endDate') })
    .refine((q) => q.endDate >= q.startDate, {
      message: 'endDate must be on or after startDate',
      path: ['endDate'],
    })
    .refine(
      (q) => (Date.parse(q.endDate) - Date.parse(q.startDate)) / 86_400_000 + 1 <= MAX_RANGE_DAYS,
      { message: `The range can be at most ${MAX_RANGE_DAYS} days`, path: ['endDate'] }
    ),
});
