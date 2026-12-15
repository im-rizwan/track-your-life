import { z } from 'zod';
import {
  cuidSchema,
  trackingDateSchema,
  trackingPaginationSchema,
} from '../../../core/utils/common-schemas';

/** Catches a stuck tap or a typo; no real session comes near it. */
export const MAX_DHIKR_COUNT = 100000;

export const createDhikrLogSchema = z.object({
  body: z.object({
    dhikrTypeId: cuidSchema,
    count: z.number().int().min(1).max(MAX_DHIKR_COUNT),
    date: trackingDateSchema,
    notes: z.string().max(500).optional(),
  }),
});

export const updateDhikrLogSchema = z.object({
  params: z.object({ id: cuidSchema }),
  body: z.object({
    dhikrTypeId: cuidSchema.optional(),
    count: z.number().int().min(1).max(MAX_DHIKR_COUNT).optional(),
    date: trackingDateSchema.optional(),
    notes: z.string().max(500).nullable().optional(),
  }),
});

export const listDhikrLogSchema = z.object({ query: trackingPaginationSchema });

export type CreateDhikrLogDto = z.infer<typeof createDhikrLogSchema>['body'];
export type UpdateDhikrLogDto = z.infer<typeof updateDhikrLogSchema>['body'];
