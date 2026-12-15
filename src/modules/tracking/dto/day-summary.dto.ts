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
