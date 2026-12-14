import { z } from 'zod';
import { emailSchema } from '../../../core/utils/common-schemas';

export const emailChangeRequestSchema = z.object({
  body: z.object({
    newEmail: emailSchema,
    // Only compared against the stored hash: no complexity rules, so a wrong
    // password is reported as INVALID_PASSWORD rather than a validation error.
    password: z.string().min(1, 'Password is required').max(1024),
  }),
});

export type EmailChangeRequestDto = z.infer<typeof emailChangeRequestSchema>['body'];
