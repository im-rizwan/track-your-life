import { z } from 'zod';
import { calendarDateSchema } from '../../../core/utils/common-schemas';

export const daySummarySchema = z.object({
  query: z.object({
    date: calendarDateSchema(),
  }),
});

export type DaySummaryQuery = z.infer<typeof daySummarySchema>['query'];

const MAX_RANGE_DAYS = 366;

/** Both dates, end on or after start, at most 366 days. */
const validRange = (q: { startDate: string; endDate: string }): boolean => q.endDate >= q.startDate;
const shortEnough = (q: { startDate: string; endDate: string }): boolean =>
  (Date.parse(q.endDate) - Date.parse(q.startDate)) / 86_400_000 + 1 <= MAX_RANGE_DAYS;
const backwards = { message: 'endDate must be on or after startDate', path: ['endDate'] };
const tooLong = { message: `The range can be at most ${MAX_RANGE_DAYS} days`, path: ['endDate'] };
const range = {
  startDate: calendarDateSchema('startDate'),
  endDate: calendarDateSchema('endDate'),
};

export const daysSummarySchema = z.object({
  query: z.object(range).refine(validRange, backwards).refine(shortEnough, tooLong),
});

/** The same range rules as the day counts, and the person's own date for the routine's counts. */
export const rangeInsightsSchema = z.object({
  query: z
    .object({ ...range, today: calendarDateSchema('today').optional() })
    .refine(validRange, backwards)
    .refine(shortEnough, tooLong),
});
