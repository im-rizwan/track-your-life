import { z } from 'zod';

// Inner body schema for prayer time configuration
const updateConfigBodySchema = z
  .object({
    calculationMode: z.enum(['AUTOMATIC', 'MANUAL']),
    apiMethod: z
      .enum(['MWL', 'ISNA', 'EGYPT', 'MAKKAH', 'KARACHI', 'TEHRAN'])
      .optional()
      .nullable(),
    manualTimes: z
      .object({
        fajr: z.string().regex(/^([01]\d|2[0-3]):([0-5]\d)$/, 'Invalid time format. Use HH:MM'),
        zuhr: z.string().regex(/^([01]\d|2[0-3]):([0-5]\d)$/, 'Invalid time format. Use HH:MM'),
        asr: z.string().regex(/^([01]\d|2[0-3]):([0-5]\d)$/, 'Invalid time format. Use HH:MM'),
        maghrib: z.string().regex(/^([01]\d|2[0-3]):([0-5]\d)$/, 'Invalid time format. Use HH:MM'),
        isha: z.string().regex(/^([01]\d|2[0-3]):([0-5]\d)$/, 'Invalid time format. Use HH:MM'),
      })
      .optional()
      .nullable()
      .superRefine((times, ctx) => {
        if (!times) return;
        const minutes = (t: string): number => Number(t.slice(0, 2)) * 60 + Number(t.slice(3, 5));
        // Fajr, Zuhr, Asr and Maghrib fall in that order within the day.
        const order = ['fajr', 'zuhr', 'asr', 'maghrib'] as const;
        for (let i = 1; i < order.length; i++) {
          if (minutes(times[order[i]]) <= minutes(times[order[i - 1]])) {
            ctx.addIssue({
              code: 'custom',
              path: [order[i]],
              message: `${order[i]} must be later than ${order[i - 1]}`,
            });
          }
        }
        // Isha comes after Maghrib, or after midnight but before Fajr, as in
        // high latitudes in summer.
        const isha = minutes(times.isha);
        if (isha <= minutes(times.maghrib) && isha >= minutes(times.fajr)) {
          ctx.addIssue({
            code: 'custom',
            path: ['isha'],
            message: 'isha must be later than maghrib, or after midnight and before fajr',
          });
        }
      }),
  })
  .refine(
    (data) => {
      // If AUTOMATIC mode, apiMethod is required
      if (data.calculationMode === 'AUTOMATIC' && !data.apiMethod) {
        return false;
      }
      // If MANUAL mode, manualTimes is required
      if (data.calculationMode === 'MANUAL' && !data.manualTimes) {
        return false;
      }
      return true;
    },
    {
      message:
        'For AUTOMATIC mode, apiMethod is required. For MANUAL mode, manualTimes is required.',
    }
  );

// Wrapped schema matching validator middleware format: { body, query, params }
export const updateConfigSchema = z.object({
  body: updateConfigBodySchema,
});

export type UpdateConfigDto = z.infer<typeof updateConfigSchema>['body'];
