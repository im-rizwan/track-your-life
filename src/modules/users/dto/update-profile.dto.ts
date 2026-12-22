import { z } from 'zod';
import {
  DISPLAY_NAME_PATTERN,
  ageSchema,
  birthDateSchema,
} from '../../../core/utils/common-schemas';

export const updateProfileSchema = z.object({
  body: z
    .object({
      displayName: z
        .string()
        .trim()
        .min(2, 'Display name must be at least 2 characters')
        .max(50, 'Display name must be at most 50 characters')
        .regex(
          DISPLAY_NAME_PATTERN,
          'Display name can only contain letters, spaces, hyphens, and apostrophes'
        )
        .transform((val) => val.replace(/\s+/g, ' '))
        .optional(),
      age: ageSchema.nullable().optional(),
      birthDate: birthDateSchema.nullable().optional(),
      timeAhead: z.boolean().optional(),
      city: z
        .string()
        .trim()
        .min(2, 'City must be at least 2 characters')
        .max(100, 'City must be at most 100 characters')
        .transform((val) => val.replace(/\s+/g, ' '))
        .optional(),
      country: z
        .string()
        .trim()
        .min(2, 'Country must be at least 2 characters')
        .max(100, 'Country must be at most 100 characters')
        .transform((val) => val.replace(/\s+/g, ' '))
        .optional(),
      latitude: z
        .number()
        .min(-90, 'Latitude must be between -90 and 90')
        .max(90, 'Latitude must be between -90 and 90')
        .optional(),
      longitude: z
        .number()
        .min(-180, 'Longitude must be between -180 and 180')
        .max(180, 'Longitude must be between -180 and 180')
        .optional(),
    })
    // latitude/longitude must be provided together: the service only
    // recalculates timezone when both are present, so accepting one alone
    // would leave the stored coordinate pair mismatched and the timezone
    // stale.
    .refine((data) => (data.latitude === undefined) === (data.longitude === undefined), {
      message: 'latitude and longitude must be provided together',
      path: ['latitude'],
    }),
});

export type UpdateProfileDto = z.infer<typeof updateProfileSchema>['body'];
