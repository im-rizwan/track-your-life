import { z } from 'zod';
import { emailSchema } from '../../../core/utils/common-schemas';

export const verifyResetOtpSchema = z.object({
  body: z.object({
    email: emailSchema,
    otp: z
      .string()
      .length(6, 'OTP must be exactly 6 digits')
      .regex(/^\d{6}$/, 'OTP must contain only digits'),
  }),
});

export type VerifyResetOtpDto = z.infer<typeof verifyResetOtpSchema>['body'];
