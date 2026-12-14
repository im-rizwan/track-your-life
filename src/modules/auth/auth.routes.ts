import { Router } from 'express';
import { AuthController } from './auth.controller';
import { validate } from '../../core/middleware/validator';
import { authenticate } from '../../core/middleware/auth.middleware';
import { registerSchema } from './dto/register.dto';
import { loginSchema } from './dto/login.dto';
import { refreshTokenSchema } from './dto/refresh-token.dto';
import { verifyEmailSchema } from './dto/verify-email.dto';
import { resendOtpSchema } from './dto/resend-otp.dto';
import { forgotPasswordSchema } from './dto/forgot-password.dto';
import { resetPasswordSchema } from './dto/reset-password.dto';
import { deleteAccountInitiateSchema } from './dto/delete-account-initiate.dto';
import { deleteAccountConfirmSchema } from './dto/delete-account-confirm.dto';
import { verifyResetOtpSchema } from './dto/verify-reset-otp.dto';
import { changePasswordSchema } from './dto/change-password.dto';
import { sessionIdParamSchema } from './dto/session-id.dto';
import { perUserLimiter, passwordGuessLimiter } from '../../core/middleware/rate-limiters';

// Per-account limit for signed-in endpoints that check a code
const codeAttemptLimiter = perUserLimiter({
  max: 10,
  message: 'Too many attempts, please try again later.',
});

const router = Router();
const controller = new AuthController();

/**
 * @openapi
 * /v1/auth/register:
 *   post:
 *     tags:
 *       - Authentication
 *     summary: Register a new user
 *     description: Create a new user account and send email verification OTP
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - email
 *               - password
 *             properties:
 *               email:
 *                 type: string
 *                 format: email
 *                 example: user@example.com
 *               password:
 *                 $ref: '#/components/schemas/Password'
 *     responses:
 *       201:
 *         description: User registered successfully, verification email sent
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   type: object
 *                   properties:
 *                     email:
 *                       type: string
 *                       example: user@example.com
 *                     message:
 *                       type: string
 *                       example: Registration successful. Please check your email for verification code.
 *                 message:
 *                   type: string
 *                   example: User registered successfully
 *       409:
 *         description: User already exists
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 *       422:
 *         description: Validation error
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.post('/register', validate(registerSchema), controller.register);

/**
 * @openapi
 * /v1/auth/verify-email:
 *   post:
 *     tags:
 *       - Authentication
 *     summary: Verify email with OTP
 *     description: Verify user's email address using the OTP sent during registration
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - email
 *               - otp
 *             properties:
 *               email:
 *                 type: string
 *                 format: email
 *                 example: user@example.com
 *               otp:
 *                 type: string
 *                 pattern: '^\d{6}$'
 *                 example: "123456"
 *     responses:
 *       200:
 *         description: Email verified successfully
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   $ref: '#/components/schemas/AuthResponse'
 *                 message:
 *                   type: string
 *                   example: Email verified successfully
 *       409:
 *         description: Email already verified
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 *       422:
 *         description: Invalid or expired OTP
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.post('/verify-email', validate(verifyEmailSchema), controller.verifyEmail);

/**
 * @openapi
 * /v1/auth/resend-verification:
 *   post:
 *     tags:
 *       - Authentication
 *     summary: Resend email verification OTP
 *     description: >-
 *       Send a new verification OTP to the user's email address. Always responds 200
 *       with the same message, whether or not the email exists or is already
 *       verified, so account existence is not revealed. Codes expire after 10 minutes;
 *       at most 5 code emails per email address per 15 minutes.
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - email
 *             properties:
 *               email:
 *                 type: string
 *                 format: email
 *                 example: user@example.com
 *     responses:
 *       200:
 *         description: Verification code sent
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   type: object
 *                   properties:
 *                     message:
 *                       type: string
 *                       example: If the email exists and is not verified, a new verification code has been sent.
 *                 message:
 *                   type: string
 *                   example: Verification code sent
 */
router.post('/resend-verification', validate(resendOtpSchema), controller.resendVerificationOtp);

/**
 * @openapi
 * /v1/auth/login:
 *   post:
 *     tags:
 *       - Authentication
 *     summary: Login user
 *     description: Authenticate user and return tokens
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - email
 *               - password
 *             properties:
 *               email:
 *                 type: string
 *                 format: email
 *                 example: user@example.com
 *               password:
 *                 type: string
 *                 format: password
 *                 example: SecurePass123
 *     responses:
 *       200:
 *         description: Login successful
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   $ref: '#/components/schemas/AuthResponse'
 *                 message:
 *                   type: string
 *                   example: Login successful
 *       401:
 *         description: >-
 *           Login refused. `error.code` is one of `INVALID_CREDENTIALS` (unknown
 *           email or wrong password), `PASSWORD_RESET_REQUIRED` (5 wrong passwords
 *           in 15 minutes: a code was emailed; send the user to the verify code /
 *           new password screens), `EMAIL_NOT_VERIFIED` (route the
 *           user to the verify-email screen) or `ACCOUNT_DEACTIVATED`.
 *           `EMAIL_NOT_VERIFIED` and `ACCOUNT_DEACTIVATED` are only returned when
 *           the password is correct.
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 *       429:
 *         description: >-
 *           Too many failed sign-ins from this network (100 per 15 minutes;
 *           successful logins are not counted). `error.code` is `RATE_LIMITED`;
 *           the `RateLimit-Reset` header gives seconds until the window resets.
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.post('/login', validate(loginSchema), controller.login);

/**
 * @openapi
 * /v1/auth/forgot-password:
 *   post:
 *     tags:
 *       - Authentication
 *     summary: Initiate password reset
 *     description: Send password reset OTP to user's email
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - email
 *             properties:
 *               email:
 *                 type: string
 *                 format: email
 *                 example: user@example.com
 *     responses:
 *       200:
 *         description: Password reset code sent
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   type: object
 *                   properties:
 *                     message:
 *                       type: string
 *                       example: If the email exists, a password reset code has been sent.
 */
router.post('/forgot-password', validate(forgotPasswordSchema), controller.forgotPassword);

/**
 * @openapi
 * /v1/auth/resend-reset-otp:
 *   post:
 *     tags:
 *       - Authentication
 *     summary: Resend password reset OTP
 *     description: Send a new password reset OTP to the user's email
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - email
 *             properties:
 *               email:
 *                 type: string
 *                 format: email
 *                 example: user@example.com
 *     responses:
 *       200:
 *         description: Password reset code sent
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   type: object
 *                   properties:
 *                     message:
 *                       type: string
 *                       example: If the email exists, a new password reset code has been sent.
 */
router.post('/resend-reset-otp', validate(resendOtpSchema), controller.resendResetOtp);

/**
 * @openapi
 * /v1/auth/verify-reset-otp:
 *   post:
 *     tags:
 *       - Authentication
 *     summary: Verify a password-reset code
 *     description: >-
 *       Step 1 of the two-step password reset. Checks the emailed code and, if valid,
 *       consumes it and returns a short-lived `resetToken` (valid 10 minutes, single
 *       use) to send to `POST /auth/reset-password` together with the new password.
 *       Shares the 10-attempts-per-15-minutes OTP limit.
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - email
 *               - otp
 *             properties:
 *               email:
 *                 type: string
 *                 format: email
 *               otp:
 *                 type: string
 *                 pattern: '^\d{6}$'
 *                 example: "123456"
 *     responses:
 *       200:
 *         description: Code verified
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   type: object
 *                   properties:
 *                     resetToken:
 *                       type: string
 *                     expiresInSeconds:
 *                       type: integer
 *                       example: 600
 *       422:
 *         description: Invalid or expired code
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.post('/verify-reset-otp', validate(verifyResetOtpSchema), controller.verifyResetOtp);

/**
 * @openapi
 * /v1/auth/reset-password:
 *   post:
 *     tags:
 *       - Authentication
 *     summary: Reset password
 *     description: >-
 *       Reset the password with the emailed OTP. All existing sessions are revoked
 *       and a new session is returned (user + tokens), so the client can sign the
 *       user in directly. A successful reset also marks the email as verified.
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - newPassword
 *             description: Send either `resetToken` (from /auth/verify-reset-otp) or both `email` and `otp`.
 *             properties:
 *               resetToken:
 *                 type: string
 *                 description: Token from POST /auth/verify-reset-otp
 *               email:
 *                 type: string
 *                 format: email
 *                 example: user@example.com
 *               otp:
 *                 type: string
 *                 pattern: '^\d{6}$'
 *                 example: "123456"
 *               newPassword:
 *                 $ref: '#/components/schemas/Password'
 *     responses:
 *       200:
 *         description: Password reset successful
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   $ref: '#/components/schemas/AuthResponse'
 *                 message:
 *                   type: string
 *                   example: Password reset successful
 *       422:
 *         description: Invalid or expired OTP (`error.code` is `INVALID_RESET_TOKEN` for a bad reset token)
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.post('/reset-password', validate(resetPasswordSchema), controller.resetPassword);

/**
 * @openapi
 * /v1/auth/refresh:
 *   post:
 *     tags:
 *       - Authentication
 *     summary: Refresh access token
 *     description: Use a valid refresh token to obtain new access and refresh tokens. The old refresh token is invalidated (token rotation).
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - refreshToken
 *             properties:
 *               refreshToken:
 *                 type: string
 *                 example: eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...
 *     responses:
 *       200:
 *         description: Tokens refreshed successfully
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   type: object
 *                   properties:
 *                     accessToken:
 *                       type: string
 *                       example: eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...
 *                     refreshToken:
 *                       type: string
 *                       example: eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...
 *                 message:
 *                   type: string
 *                   example: Token refreshed successfully
 *       401:
 *         description: Invalid or expired refresh token
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.post('/refresh', validate(refreshTokenSchema), controller.refreshToken);

/**
 * @openapi
 * /v1/auth/logout:
 *   post:
 *     tags:
 *       - Authentication
 *     summary: Logout user
 *     description: Invalidate the provided refresh token
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - refreshToken
 *             properties:
 *               refreshToken:
 *                 type: string
 *                 example: eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...
 *     responses:
 *       200:
 *         description: Logout successful
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/SuccessResponse'
 */
router.post('/logout', validate(refreshTokenSchema), controller.logout);

/**
 * @openapi
 * /v1/auth/logout-all:
 *   post:
 *     tags:
 *       - Authentication
 *     summary: Logout from all devices
 *     description: Invalidate all refresh tokens for the authenticated user
 *     security:
 *       - BearerAuth: []
 *     responses:
 *       200:
 *         description: Logged out from all devices
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/SuccessResponse'
 *       401:
 *         description: Unauthorized
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.post('/logout-all', authenticate, controller.logoutAll);

/**
 * @openapi
 * /v1/auth/password:
 *   put:
 *     tags:
 *       - Authentication
 *     summary: Change password (signed in)
 *     description: >-
 *       Changes the password. Every session is signed out (all refresh tokens deleted,
 *       all access tokens invalidated immediately) and a fresh session for the current
 *       device is returned. Wrong current-password attempts are limited to 5 per 15 minutes per account.
 *     security:
 *       - BearerAuth: []
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - currentPassword
 *               - newPassword
 *             properties:
 *               currentPassword:
 *                 type: string
 *                 format: password
 *                 description: Checked against the stored password only (no format rules)
 *               newPassword:
 *                 $ref: '#/components/schemas/Password'
 *     responses:
 *       200:
 *         description: Password changed; returns the user and new tokens
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   $ref: '#/components/schemas/AuthResponse'
 *       401:
 *         description: Not signed in or session expired
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 *       403:
 *         description: Wrong current password (`error.code` is `INVALID_PASSWORD`)
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 *       422:
 *         description: New password invalid, or the same as the current one (`PASSWORD_UNCHANGED`)
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.put(
  '/password',
  authenticate,
  passwordGuessLimiter,
  validate(changePasswordSchema),
  controller.changePassword
);

/**
 * @openapi
 * /v1/auth/sessions:
 *   get:
 *     tags:
 *       - Authentication
 *     summary: List active sessions (devices)
 *     description: >-
 *       Returns the signed-in user's active sessions, most recently used first. `current`
 *       marks the session making this request. Device names come from the User-Agent header
 *       the client sends. **Muhasabah apps must send** `Muhasabah/<appVersion> (<device>; <OS name> <OS version>)`,
 *       for example `Muhasabah/1.0 (iPhone; iOS 18)` or `Muhasabah/1.2 (Pixel 8; Android 15)`.
 *       Browsers are recognised automatically (e.g. `Chrome on Windows`). Anything else
 *       (such as a default `okhttp/4.12`) shows as `Unknown device`.
 *     security:
 *       - BearerAuth: []
 *     responses:
 *       200:
 *         description: Sessions
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   type: array
 *                   items:
 *                     type: object
 *                     properties:
 *                       id:
 *                         type: string
 *                       deviceName:
 *                         type: string
 *                         description: Readable device name, e.g. `iPhone · iOS 18` or `Chrome on Windows`; `Unknown device` if the client did not identify itself properly
 *                         example: iPhone · iOS 18
 *                       appVersion:
 *                         type: string
 *                         nullable: true
 *                         description: App version, when the client sends the Muhasabah User-Agent
 *                         example: '1.0'
 *                       userAgent:
 *                         type: string
 *                         nullable: true
 *                         description: Raw User-Agent as sent by the client
 *                       ipAddress:
 *                         type: string
 *                         nullable: true
 *                       createdAt:
 *                         type: string
 *                         format: date-time
 *                       lastUsedAt:
 *                         type: string
 *                         format: date-time
 *                       current:
 *                         type: boolean
 *       401:
 *         description: Not signed in or session expired
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.get('/sessions', authenticate, controller.listSessions);

/**
 * @openapi
 * /v1/auth/sessions/{id}:
 *   delete:
 *     tags:
 *       - Authentication
 *     summary: Sign out one session (device)
 *     description: Revokes the session immediately (its access and refresh tokens stop working).
 *     security:
 *       - BearerAuth: []
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema:
 *           type: string
 *     responses:
 *       200:
 *         description: Session signed out
 *       401:
 *         description: Not signed in or session expired
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 *       404:
 *         description: No such session for this user (`SESSION_NOT_FOUND`)
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.delete(
  '/sessions/:id',
  authenticate,
  validate(sessionIdParamSchema),
  controller.revokeSession
);

/**
 * @openapi
 * /v1/auth/session:
 *   get:
 *     tags:
 *       - Authentication
 *     summary: Get current session
 *     description: Validate current session token and return user authentication status
 *     security:
 *       - BearerAuth: []
 *     responses:
 *       200:
 *         description: Session valid, user profile retrieved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   $ref: '#/components/schemas/User'
 *       401:
 *         description: Unauthorized - invalid or expired token
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.get('/session', authenticate, controller.me);

/**
 * @openapi
 * /v1/auth/delete-account/initiate:
 *   post:
 *     tags:
 *       - Authentication
 *     summary: Initiate account deletion
 *     description: Verify password and send OTP to confirm account deletion
 *     security:
 *       - BearerAuth: []
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - password
 *             properties:
 *               password:
 *                 type: string
 *                 format: password
 *                 description: The account's current password (checked against the stored password only)
 *                 example: Current#Pass123
 *               confirmation:
 *                 type: string
 *                 deprecated: true
 *                 description: Ignored. Older clients sent "DELETE"; no longer required.
 *     responses:
 *       200:
 *         description: Account deletion initiated
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   type: object
 *                   properties:
 *                     message:
 *                       type: string
 *                       example: Account deletion OTP sent to your email. Please verify to complete deletion.
 *       401:
 *         description: Not signed in or session expired
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 *       403:
 *         description: Wrong password (`error.code` is `INVALID_PASSWORD`)
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 *       422:
 *         description: Validation error
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.post(
  '/delete-account/initiate',
  authenticate,
  passwordGuessLimiter,
  validate(deleteAccountInitiateSchema),
  controller.deleteAccountInitiate
);

/**
 * @openapi
 * /v1/auth/delete-account/confirm:
 *   post:
 *     tags:
 *       - Authentication
 *     summary: Confirm account deletion
 *     description: Verify OTP and permanently delete user account with all data
 *     security:
 *       - BearerAuth: []
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - otp
 *             properties:
 *               otp:
 *                 type: string
 *                 pattern: '^\d{6}$'
 *                 example: "123456"
 *     responses:
 *       200:
 *         description: Account deleted successfully
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success:
 *                   type: boolean
 *                   example: true
 *                 data:
 *                   type: object
 *                   properties:
 *                     message:
 *                       type: string
 *                       example: Account deleted successfully.
 *       401:
 *         description: Unauthorized
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 *       422:
 *         description: Invalid or expired OTP
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.post(
  '/delete-account/confirm',
  authenticate,
  codeAttemptLimiter,
  validate(deleteAccountConfirmSchema),
  controller.deleteAccountConfirm
);

export default router;
