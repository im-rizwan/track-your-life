import { z } from 'zod';
import {
  cuidSchema,
  trackingDateSchema,
  trackingPaginationSchema,
} from '../../../core/utils/common-schemas';

/** Units the app offers, so amounts in the same unit can be added up. */
export const FITNESS_UNITS = ['minutes', 'km', 'laps', 'steps', 'reps'] as const;
const fitnessUnitSchema = z.enum(FITNESS_UNITS);

export const createFitnessLogSchema = z.object({
  body: z.object({
    fitnessActivityId: cuidSchema,
    fitnessIntensityId: cuidSchema.optional(),
    quantity: z.number().int().min(1).max(1_000_000),
    quantityUnit: fitnessUnitSchema.optional(),
    date: trackingDateSchema,
    notes: z.string().max(500).optional(),
  }),
});

export const updateFitnessLogSchema = z.object({
  params: z.object({ id: cuidSchema }),
  body: z.object({
    fitnessActivityId: cuidSchema.optional(),
    fitnessIntensityId: cuidSchema.nullable().optional(),
    quantity: z.number().int().min(1).max(1_000_000).optional(),
    quantityUnit: fitnessUnitSchema.nullable().optional(),
    date: trackingDateSchema.optional(),
    notes: z.string().max(500).nullable().optional(),
  }),
});

export const listFitnessLogSchema = z.object({ query: trackingPaginationSchema });

export type CreateFitnessLogDto = z.infer<typeof createFitnessLogSchema>['body'];
export type UpdateFitnessLogDto = z.infer<typeof updateFitnessLogSchema>['body'];
