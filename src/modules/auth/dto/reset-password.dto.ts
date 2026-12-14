import { z } from 'zod';
import { emailSchema, passwordSchema } from '../../../core/utils/common-schemas';

const otpSchema = z
  .string()
  .length(6, 'OTP must be exactly 6 digits')
  .regex(/^\d{6}$/, 'OTP must contain only digits');

// Two ways to reset:
//  - { resetToken, newPassword }: token from POST /auth/verify-reset-otp (preferred)
//  - { email, otp, newPassword }: single step with the emailed code (legacy)
export const resetPasswordSchema = z.object({
  body: z
    .object({
      resetToken: z.string().min(1).max(2048).optional(),
      email: emailSchema.optional(),
      otp: otpSchema.optional(),
      newPassword: passwordSchema,
    })
    .refine((body) => body.resetToken !== undefined || (body.email && body.otp), {
      message: 'Provide either resetToken, or both email and otp',
    }),
});

export type ResetPasswordDto = z.infer<typeof resetPasswordSchema>['body'];
