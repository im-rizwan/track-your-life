import { z } from 'zod';
import { calendarDateSchema } from '../../../core/utils/common-schemas';

export const daySummarySchema = z.object({
  query: z.object({
    date: calendarDateSchema(),
  }),
});

export type DaySummaryQuery = z.infer<typeof daySummarySchema>['query'];

const MAX_RANGE_DAYS = 366;
const dayString = (name: string) => calendarDateSchema(name);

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

/** The same range rules as the day counts: both dates, end on or after start, at most 366 days. */
export const rangeInsightsSchema = daysSummarySchema;
