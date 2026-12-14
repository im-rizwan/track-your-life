import { z } from 'zod';
import { passwordSchema } from '../../../core/utils/common-schemas';

export const changePasswordSchema = z.object({
  body: z.object({
    // Only compared against the stored hash: no complexity rules, so a wrong
    // password is reported as INVALID_PASSWORD rather than a validation error.
    currentPassword: z.string().min(1, 'Current password is required').max(1024),
    newPassword: passwordSchema,
  }),
});

export type ChangePasswordDto = z.infer<typeof changePasswordSchema>['body'];
