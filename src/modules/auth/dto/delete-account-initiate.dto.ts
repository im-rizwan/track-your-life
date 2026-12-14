import { z } from 'zod';
export const deleteAccountInitiateSchema = z.object({
  body: z.object({
    // Only checked against the stored hash, so no complexity rules here: a wrong
    // password must produce INVALID_PASSWORD, not a validation error.
    password: z.string().min(1, 'Password is required').max(1024),
    // Deprecated and ignored. Clients used to send the literal "DELETE"; the
    // password plus the emailed code are the real confirmation. Still accepted
    // so older clients keep working.
    confirmation: z.string().optional(),
  }),
});

export type DeleteAccountInitiateDto = z.infer<typeof deleteAccountInitiateSchema>['body'];
