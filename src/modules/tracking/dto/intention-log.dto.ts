import { z } from 'zod';
import {
  calendarDateSchema,
  cuidSchema,
  trackingDateSchema,
  trackingPaginationSchema,
} from '../../../core/utils/common-schemas';

const optionalDateString = calendarDateSchema().optional();

export const createIntentionLogSchema = z.object({
  body: z.object({
    intentionId: cuidSchema,
    startDate: optionalDateString,
    endDate: optionalDateString,
    date: trackingDateSchema,
    notes: z.string().max(500).optional(),
  }),
});

export const updateIntentionLogSchema = z.object({
  params: z.object({ id: cuidSchema }),
  body: z.object({
    intentionId: cuidSchema.optional(),
    startDate: optionalDateString.nullable(),
    endDate: optionalDateString.nullable(),
    date: trackingDateSchema.optional(),
    notes: z.string().max(500).nullable().optional(),
  }),
});

export const listIntentionLogSchema = z.object({ query: trackingPaginationSchema });

export type CreateIntentionLogDto = z.infer<typeof createIntentionLogSchema>['body'];
export type UpdateIntentionLogDto = z.infer<typeof updateIntentionLogSchema>['body'];
