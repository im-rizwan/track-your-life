import { Router } from 'express';
import { UsersController } from './users.controller';
import { validate } from '../../core/middleware/validator';
import { authenticate } from '../../core/middleware/auth.middleware';
import { perUserLimiter, passwordGuessLimiter } from '../../core/middleware/rate-limiters';
import { updateProfileSchema } from './dto/update-profile.dto';
import { onboardingSchema } from './dto/onboarding.dto';
import { emailChangeRequestSchema } from './dto/email-change-request.dto';
import { emailChangeConfirmSchema } from './dto/email-change-confirm.dto';
// Admin DTOs - preserved for future admin module
// import { createUserSchema } from './dto/create-user.dto';
// import { updateUserSchema } from './dto/update-user.dto';

const router = Router();
const controller = new UsersController();

// Protected routes (require authentication)
router.use(authenticate);

// Per-account limits (runs after authenticate)
const emailRequestLimiter = perUserLimiter({
  max: 5,
  message: 'Too many email requests, please try again later.',
});
const codeAttemptLimiter = perUserLimiter({
  max: 10,
  message: 'Too many attempts, please try again later.',
});

// ============================================================================
// USER PROFILE & ONBOARDING ENDPOINTS (API Spec v2.0)
// ============================================================================

/**
 * @openapi
 * /v1/users/profile:
 *   get:
 *     tags:
 *       - Users
 *     summary: Get current user profile
 *     description: Retrieve the authenticated user's profile information
 *     security:
 *       - BearerAuth: []
 *     responses:
 *       200:
 *         description: Profile retrieved successfully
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
 *         description: Unauthorized
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.get('/profile', controller.getProfile);

/**
 * @openapi
 * /v1/users/profile:
 *   put:
 *     tags:
 *       - Users
 *     summary: Update user profile
 *     description: >-
 *       Update the authenticated user's profile information. Sending new
 *       latitude and longitude clears today's cached prayer times so they follow
 *       the new place at once. Changing city or country without coordinates
 *       clears the stored coordinates and timezone (the app looks up coordinates
 *       for a typed city and sends them with it); calculated prayer times then
 *       need coordinates again.
 *     security:
 *       - BearerAuth: []
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             properties:
 *               displayName:
 *                 type: string
 *                 minLength: 2
 *                 maxLength: 50
 *                 description: Unicode letters and combining marks (Arabic, Urdu, accented Latin, ...), spaces, hyphens and apostrophes
 *                 example: Ā'ishah Abd'Allah
 *               age:
 *                 type: integer
 *                 nullable: true
 *                 minimum: 13
 *                 maximum: 120
 *                 example: 25
 *                 description: Optional. Must be 13 or older. Send null to clear it. A stored age is not re-checked when other fields are saved without it.
 *               birthDate:
 *                 type: string
 *                 format: date
 *                 nullable: true
 *                 example: '1996-04-12'
 *                 description: Optional, YYYY-MM-DD; the same ages as age. Used only for "The time ahead". Send null to clear it.
 *               timeAhead:
 *                 type: boolean
 *                 description: Turns "The time ahead" on or off (off by default)
 *               city:
 *                 type: string
 *                 minLength: 2
 *                 maxLength: 100
 *                 example: New York
 *               country:
 *                 type: string
 *                 minLength: 2
 *                 maxLength: 100
 *                 example: United States
 *               latitude:
 *                 type: number
 *                 minimum: -90
 *                 maximum: 90
 *                 example: 40.7128
 *                 description: User's latitude for prayer times
 *               longitude:
 *                 type: number
 *                 minimum: -180
 *                 maximum: 180
 *                 example: -74.0060
 *                 description: User's longitude for prayer times
 *     responses:
 *       200:
 *         description: Profile updated successfully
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
 *                 message:
 *                   type: string
 *                   example: Profile updated successfully
 *       401:
 *         description: Unauthorized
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
router.put('/profile', validate(updateProfileSchema), controller.updateProfile);

/**
 * @openapi
 * /v1/users/onboarding:
 *   post:
 *     tags:
 *       - Users
 *     summary: Complete user onboarding
 *     description: Submit required profile information for first-time onboarding
 *     security:
 *       - BearerAuth: []
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - displayName
 *               - city
 *               - country
 *             properties:
 *               displayName:
 *                 type: string
 *                 minLength: 2
 *                 maxLength: 50
 *                 description: Unicode letters and combining marks (Arabic, Urdu, accented Latin, ...), spaces, hyphens and apostrophes
 *                 example: Ā'ishah Abd'Allah
 *               age:
 *                 type: integer
 *                 minimum: 13
 *                 maximum: 120
 *                 example: 25
 *                 description: Optional. Must be 13 or older.
 *               city:
 *                 type: string
 *                 minLength: 2
 *                 maxLength: 100
 *                 example: New York
 *               country:
 *                 type: string
 *                 minLength: 2
 *                 maxLength: 100
 *                 example: United States
 *               latitude:
 *                 type: number
 *                 minimum: -90
 *                 maximum: 90
 *                 example: 40.7128
 *                 description: User's latitude (optional, for prayer times)
 *               longitude:
 *                 type: number
 *                 minimum: -180
 *                 maximum: 180
 *                 example: -74.0060
 *                 description: User's longitude (optional, for prayer times)
 *     responses:
 *       200:
 *         description: Onboarding completed successfully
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
 *                 message:
 *                   type: string
 *                   example: Onboarding completed successfully
 *       401:
 *         description: Unauthorized
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 *       409:
 *         description: User has already completed onboarding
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
router.post('/onboarding', validate(onboardingSchema), controller.completeOnboarding);

/**
 * @openapi
 * /v1/users/onboarding/status:
 *   get:
 *     tags:
 *       - Users
 *     summary: Get onboarding status
 *     description: Check if the user has completed onboarding
 *     security:
 *       - BearerAuth: []
 *     responses:
 *       200:
 *         description: Onboarding status retrieved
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
 *                     isOnboarded:
 *                       type: boolean
 *                       example: false
 *       401:
 *         description: Unauthorized
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.get('/onboarding/status', controller.getOnboardingStatus);

/**
 * @openapi
 * /v1/users/email/request:
 *   post:
 *     tags:
 *       - Users
 *     summary: Request email change
 *     description: >-
 *       Initiate an email change by sending a code to the NEW address. Requires the account's
 *       current password. When the change is confirmed, a notice is emailed to the OLD address.
 *       Wrong passwords count against the same 5-per-15-minutes budget as change password and
 *       delete account.
 *     security:
 *       - BearerAuth: []
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required:
 *               - newEmail
 *               - password
 *             properties:
 *               newEmail:
 *                 type: string
 *                 format: email
 *                 example: newemail@example.com
 *               password:
 *                 type: string
 *                 format: password
 *                 description: The account's current password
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
 *                       example: Verification code sent to new email address.
 *                 message:
 *                   type: string
 *                   example: Verification code sent
 *       401:
 *         description: Unauthorized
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
 *       409:
 *         description: Email already in use
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.post(
  '/email/request',
  passwordGuessLimiter,
  emailRequestLimiter,
  validate(emailChangeRequestSchema),
  controller.requestEmailChange
);

/**
 * @openapi
 * /v1/users/email/confirm:
 *   post:
 *     tags:
 *       - Users
 *     summary: Confirm email change
 *     description: Verify OTP and update user email address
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
 *         description: Email updated successfully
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
 *                       example: Email updated successfully.
 *                 message:
 *                   type: string
 *                   example: Email updated successfully
 *       401:
 *         description: Unauthorized
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 *       409:
 *         description: Email already in use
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
  '/email/confirm',
  codeAttemptLimiter,
  validate(emailChangeConfirmSchema),
  controller.confirmEmailChange
);

// ============================================================================
// ADMIN ENDPOINTS (Commented out - not in approved API spec v2.0)
// Preserved for future admin module implementation
// ============================================================================

// router.post('/', validate(createUserSchema), controller.createUser);
// router.get('/', controller.getAllUsers);
// router.get('/:id', controller.getUser);
// router.patch('/:id', validate(updateUserSchema), controller.updateUser);
// router.delete('/:id', controller.deleteUser);

export default router;
