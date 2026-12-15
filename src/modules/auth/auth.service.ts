import crypto from 'crypto';
import bcrypt from 'bcryptjs';
import jwt from 'jsonwebtoken';
import { config } from '../../core/config/env.config';
import { OTP_TTL_MS } from '../../core/config/otp.config';
import {
  UnauthorizedError,
  ForbiddenError,
  NotFoundError,
  ConflictError,
  ValidationError,
} from '../../core/errors/app-error';
import {
  TokenPayload,
  AuthTokens,
  AuthResponse,
  DecodedToken,
  JwtSignOptions,
  SessionMeta,
} from './types/auth.types';
import { PublicUser } from '../../core/types/express';
import { RegisterDto } from './dto/register.dto';
import { LoginDto } from './dto/login.dto';
import { User, OtpPurpose } from '@prisma/client';
import { AuthRepository } from './auth.repository';
import { emailService, EmailPurpose } from '../../core/services/email.service';
import { logger } from '../../core/utils/logger';
import { describeDevice } from './utils/device-name';

// Wrong passwords allowed per account in a 15-minute window. The next attempt
// requires verifying the email and choosing a new password instead.
const MAX_FAILED_LOGINS = 5;
const FAILED_LOGIN_WINDOW_MINUTES = 15;
// Minimum gap between automatic "verify it's you" emails for one account
const RESET_EMAIL_MIN_GAP_MINUTES = 10;

/**
 * Failed sign-ins for emails that have no account. Tracked in memory so an
 * unknown email behaves exactly like a real one (same "verification required"
 * response after 5 wrong passwords) and the response never reveals whether an
 * account exists. Bounded in size; entries expire with the window.
 */
class UnknownEmailAttempts {
  private attempts = new Map<string, number[]>();
  private static readonly MAX_ENTRIES = 10000;

  private recent(email: string): number[] {
    const since = Date.now() - FAILED_LOGIN_WINDOW_MINUTES * 60 * 1000;
    const times = (this.attempts.get(email) ?? []).filter((t) => t >= since);
    if (times.length === 0) {
      this.attempts.delete(email);
    } else {
      this.attempts.set(email, times);
    }
    return times;
  }

  isBlocked(email: string): boolean {
    return this.recent(email).length >= MAX_FAILED_LOGINS;
  }

  /** Records a failed attempt; returns the number of recent failures. */
  record(email: string): number {
    if (this.attempts.size >= UnknownEmailAttempts.MAX_ENTRIES && !this.attempts.has(email)) {
      // Drop the oldest entry rather than growing without bound
      const oldest = this.attempts.keys().next().value;
      if (oldest !== undefined) this.attempts.delete(oldest);
    }
    const times = this.recent(email);
    times.push(Date.now());
    this.attempts.set(email, times);
    return times.length;
  }
}

const unknownEmailAttempts = new UnknownEmailAttempts();

const verificationRequired = (): UnauthorizedError =>
  new UnauthorizedError(
    "Too many incorrect passwords. We've emailed a code so you can verify it's you and choose a new password.",
    'PASSWORD_RESET_REQUIRED'
  );

// A hash with the same cost as real passwords, compared against on sign-in
// attempts for unknown emails. Started when the module loads, so the first
// unknown email isn't slower than the rest.
const dummyHash: Promise<string> = bcrypt.hash('not-a-real-password', 12);
const dummyPasswordHash = (): Promise<string> => dummyHash;

export class AuthService {
  private repository: AuthRepository;

  constructor() {
    this.repository = new AuthRepository();
  }

  // Generate JWT access token
  private generateAccessToken(payload: TokenPayload): string {
    const options: JwtSignOptions = {
      expiresIn: config.jwt.expiresIn,
      algorithm: 'HS256',
    };

    // Same rationale as the refresh token's jti: without it, two access
    // tokens issued for the same user in the same wall-clock second are
    // byte-identical, so "refresh" wouldn't actually produce a new access
    // token when called within a second of the original issuance.
    return jwt.sign({ ...payload, jti: crypto.randomUUID() }, config.jwt.secret, options);
  }

  // Generate JWT refresh token
  private generateRefreshToken(payload: TokenPayload): string {
    const options: JwtSignOptions = {
      expiresIn: config.jwt.refreshExpiresIn,
      algorithm: 'HS256',
    };

    // A random jti guarantees a unique token string even when two refresh
    // tokens are issued for the same user within the same wall-clock second
    // (JWTs are otherwise deterministic from payload + iat, and RefreshToken
    // .token has a @unique constraint — without this, concurrent logins or
    // rapid re-registration/re-verification for one user could collide).
    return jwt.sign({ ...payload, jti: crypto.randomUUID() }, config.jwt.refreshSecret, options);
  }

  // Verify access token
  verifyAccessToken(token: string): DecodedToken {
    try {
      // Explicitly pin the algorithm allowlist (defense-in-depth against
      // algorithm-confusion attacks) rather than letting jwt.verify infer it
      // from the token's own header.
      return jwt.verify(token, config.jwt.secret, { algorithms: ['HS256'] }) as DecodedToken;
    } catch {
      throw new UnauthorizedError('Invalid or expired access token');
    }
  }

  // Verify refresh token
  private verifyRefreshToken(token: string): DecodedToken {
    try {
      return jwt.verify(token, config.jwt.refreshSecret, {
        algorithms: ['HS256'],
      }) as DecodedToken;
    } catch {
      throw new UnauthorizedError('Invalid or expired refresh token');
    }
  }

  // Keep stored client metadata bounded
  private cleanMeta(meta?: SessionMeta): { userAgent?: string; ipAddress?: string } {
    return {
      userAgent: meta?.userAgent?.slice(0, 255),
      ipAddress: meta?.ipAddress?.slice(0, 64),
    };
  }

  // Start a brand-new session (new refresh-token row; its id is the session id)
  private async startSession(user: User, meta?: SessionMeta): Promise<AuthTokens> {
    const sid = crypto.randomUUID();
    const payload: TokenPayload = {
      userId: user.id,
      email: user.email,
      sid,
      tv: user.tokenVersion,
    };

    const accessToken = this.generateAccessToken(payload);
    const refreshToken = this.generateRefreshToken(payload);
    const decoded = this.verifyRefreshToken(refreshToken);

    await this.repository.createRefreshToken({
      id: sid,
      token: refreshToken,
      userId: user.id,
      expiresAt: new Date(decoded.exp * 1000),
      ...this.cleanMeta(meta),
    });

    return { accessToken, refreshToken };
  }

  // Remove password from user object
  private excludePassword(user: User): PublicUser {
    const { password: _password, tokenVersion: _tokenVersion, ...publicUser } = user;
    return publicUser;
  }

  // Generate 6-digit OTP
  private generateOtp(): string {
    return crypto.randomInt(100000, 1000000).toString();
  }

  // Hash OTP before storage (skipped in test mode for DB-readable OTPs)
  private async hashOtp(otp: string): Promise<string> {
    if (config.env === 'test') return otp;
    return bcrypt.hash(otp, 10);
  }

  // Find and verify OTP (bcrypt comparison in production, plaintext in test)
  private async findMatchingOtp(
    userId: string,
    plainOtp: string,
    purpose: OtpPurpose
  ): Promise<{ id: string } | null> {
    if (config.env === 'test') {
      // In test mode OTPs are stored as plaintext
      const token = await this.repository.findOtpToken(userId, plainOtp, purpose);
      return token ? { id: token.id } : null;
    }
    const candidates = await this.repository.findUnusedOtpTokens(userId, purpose);
    for (const candidate of candidates) {
      const matches = await bcrypt.compare(plainOtp, candidate.token);
      if (matches) {
        return { id: candidate.id };
      }
    }
    return null;
  }

  // Send OTP via email using EmailJS
  private async sendOtpEmail(email: string, otp: string, purpose: EmailPurpose): Promise<void> {
    await emailService.sendOtpEmail({
      to: email,
      otp,
      purpose,
    });
  }

  // Register new user
  async register(data: RegisterDto): Promise<{ email: string; message: string }> {
    // Check if user already exists
    const existingUser = await this.repository.findUserByEmail(data.email);

    if (existingUser) {
      throw new ConflictError('User with this email already exists');
    }

    // Hash password
    const hashedPassword = await bcrypt.hash(data.password, 12);

    // Generate OTP before transaction
    const otp = this.generateOtp();
    const hashedOtp = await this.hashOtp(otp);
    const expiresAt = new Date(Date.now() + OTP_TTL_MS);

    // Use transaction for DB atomicity, send email after commit
    const result = await this.repository.transaction(async (tx) => {
      // Create user with unverified email
      const user = await tx.user.create({
        data: {
          email: data.email,
          password: hashedPassword,
        },
      });

      // Store hashed OTP
      await tx.otpToken.create({
        data: {
          userId: user.id,
          token: hashedOtp,
          purpose: OtpPurpose.EMAIL_VERIFICATION,
          expiresAt,
        },
      });

      return {
        email: user.email,
        message: 'Registration successful. Please check your email for verification code.',
      };
    });

    // Send OTP email after transaction commits (non-blocking for DB)
    await this.sendOtpEmail(data.email, otp, EmailPurpose.EMAIL_VERIFICATION);

    return result;
  }

  // Verify email with OTP
  async verifyEmail(email: string, otp: string, meta?: SessionMeta): Promise<AuthResponse> {
    // Find user by email
    const user = await this.repository.findUserByEmail(email);

    if (!user) {
      throw new ValidationError('Invalid email or OTP');
    }

    // Check if already verified
    if (user.isEmailVerified) {
      throw new ConflictError('Email already verified');
    }

    // Find and verify OTP (bcrypt comparison)
    const otpMatch = await this.findMatchingOtp(user.id, otp, OtpPurpose.EMAIL_VERIFICATION);

    if (!otpMatch) {
      throw new ValidationError('Invalid or expired OTP');
    }

    // Atomically claim the OTP — if a concurrent request already won this
    // race, treat it the same as an invalid OTP rather than proceeding.
    const claimed = await this.repository.claimOtp(otpMatch.id);
    if (!claimed) {
      throw new ValidationError('Invalid or expired OTP');
    }

    // Update user email verification status
    const updatedUser = await this.repository.updateUser(user.id, {
      isEmailVerified: true,
    });

    const tokens = await this.startSession(updatedUser, meta);

    return {
      user: this.excludePassword(updatedUser),
      tokens,
    };
  }

  // Resend verification OTP
  async resendVerificationOtp(email: string): Promise<{ message: string }> {
    // Find user by email
    const user = await this.repository.findUserByEmail(email);

    if (!user) {
      // Silently succeed for security (don't reveal if email exists)
      return {
        message: 'If the email exists and is not verified, a new verification code has been sent.',
      };
    }

    // Already verified: respond exactly like the unknown-email case (and send
    // nothing) so this endpoint can't be used to learn which emails have accounts.
    if (user.isEmailVerified) {
      return {
        message: 'If the email exists and is not verified, a new verification code has been sent.',
      };
    }

    // Generate new OTP
    const otp = this.generateOtp();
    const hashedOtp = await this.hashOtp(otp);
    const expiresAt = new Date(Date.now() + OTP_TTL_MS);

    // Use transaction for DB atomicity, send email after commit
    await this.repository.transaction(async (tx) => {
      // Invalidate existing unused EMAIL_VERIFICATION OTPs
      await tx.otpToken.updateMany({
        where: {
          userId: user.id,
          purpose: OtpPurpose.EMAIL_VERIFICATION,
          isUsed: false,
        },
        data: {
          isUsed: true,
          usedAt: new Date(),
        },
      });

      // Store hashed OTP
      await tx.otpToken.create({
        data: {
          userId: user.id,
          token: hashedOtp,
          purpose: OtpPurpose.EMAIL_VERIFICATION,
          expiresAt,
        },
      });
    });

    // Send OTP email after transaction commits
    await this.sendOtpEmail(email, otp, EmailPurpose.EMAIL_VERIFICATION);

    return {
      message: 'If the email exists and is not verified, a new verification code has been sent.',
    };
  }

  // Initiate password reset
  async initiatePasswordReset(
    email: string,
    options: { afterFailedSignIns?: boolean } = {}
  ): Promise<{ message: string }> {
    // Find user by email
    const user = await this.repository.findUserByEmail(email);

    // Silently succeed even if user not found (security best practice)
    if (!user) {
      return {
        message: 'If the email exists, a password reset code has been sent.',
      };
    }

    // Generate OTP
    const otp = this.generateOtp();
    const hashedOtp = await this.hashOtp(otp);
    const expiresAt = new Date(Date.now() + OTP_TTL_MS);

    // Use transaction for DB atomicity, send email after commit
    await this.repository.transaction(async (tx) => {
      // Invalidate existing unused PASSWORD_RESET OTPs
      await tx.otpToken.updateMany({
        where: {
          userId: user.id,
          purpose: OtpPurpose.PASSWORD_RESET,
          isUsed: false,
        },
        data: {
          isUsed: true,
          usedAt: new Date(),
        },
      });

      // Store hashed OTP
      await tx.otpToken.create({
        data: {
          userId: user.id,
          token: hashedOtp,
          purpose: OtpPurpose.PASSWORD_RESET,
          expiresAt,
        },
      });
    });

    // Send OTP email after transaction commits
    await this.sendOtpEmail(
      email,
      otp,
      options.afterFailedSignIns
        ? EmailPurpose.PASSWORD_RESET_AFTER_FAILED_LOGINS
        : EmailPurpose.PASSWORD_RESET
    );

    return {
      message: 'If the email exists, a password reset code has been sent.',
    };
  }

  // Resend password reset OTP
  async resendResetOtp(email: string): Promise<{ message: string }> {
    // Find user by email
    const user = await this.repository.findUserByEmail(email);

    // Silently succeed even if user not found
    if (!user) {
      return {
        message: 'If the email exists, a new password reset code has been sent.',
      };
    }

    // Generate new OTP
    const otp = this.generateOtp();
    const hashedOtp = await this.hashOtp(otp);
    const expiresAt = new Date(Date.now() + OTP_TTL_MS);

    // Use transaction for DB atomicity, send email after commit
    await this.repository.transaction(async (tx) => {
      // Invalidate existing unused PASSWORD_RESET OTPs
      await tx.otpToken.updateMany({
        where: {
          userId: user.id,
          purpose: OtpPurpose.PASSWORD_RESET,
          isUsed: false,
        },
        data: {
          isUsed: true,
          usedAt: new Date(),
        },
      });

      // Store hashed OTP
      await tx.otpToken.create({
        data: {
          userId: user.id,
          token: hashedOtp,
          purpose: OtpPurpose.PASSWORD_RESET,
          expiresAt,
        },
      });
    });

    // Send OTP email after transaction commits
    await this.sendOtpEmail(email, otp, EmailPurpose.PASSWORD_RESET);

    return {
      message: 'If the email exists, a new password reset code has been sent.',
    };
  }

  // --- Password reset -----------------------------------------------------

  // Reset tokens are signed with a key derived from (but different from) the
  // access-token secret, so a reset token can never be used as an access token.
  private get resetTokenSecret(): string {
    return crypto
      .createHmac('sha256', config.jwt.secret)
      .update('password-reset-token')
      .digest('hex');
  }

  // Fingerprint of the current password hash. Embedded in the reset token so it
  // stops working the moment the password changes (single use, stateless).
  private passwordFingerprint(user: User): string {
    return crypto.createHash('sha256').update(user.password).digest('hex').slice(0, 16);
  }

  private static readonly RESET_TOKEN_TTL_SECONDS = 10 * 60;

  // Step 1 of the two-step reset: check the emailed code and swap it for a
  // short-lived reset token. The code is consumed here.
  async verifyResetOtp(
    email: string,
    otp: string
  ): Promise<{ resetToken: string; expiresInSeconds: number }> {
    const user = await this.repository.findUserByEmail(email);

    if (!user) {
      throw new ValidationError('Invalid or expired OTP');
    }

    const otpMatch = await this.findMatchingOtp(user.id, otp, OtpPurpose.PASSWORD_RESET);

    if (!otpMatch) {
      throw new ValidationError('Invalid or expired OTP');
    }

    if (!user.isActive) {
      throw new UnauthorizedError('Account is deactivated', 'ACCOUNT_DEACTIVATED');
    }

    const claimed = await this.repository.claimOtp(otpMatch.id);
    if (!claimed) {
      throw new ValidationError('Invalid or expired OTP');
    }

    const resetToken = jwt.sign(
      { userId: user.id, purpose: 'password_reset', pv: this.passwordFingerprint(user) },
      this.resetTokenSecret,
      { expiresIn: AuthService.RESET_TOKEN_TTL_SECONDS, algorithm: 'HS256' }
    );

    return { resetToken, expiresInSeconds: AuthService.RESET_TOKEN_TTL_SECONDS };
  }

  // Reset the password using either the reset token from verifyResetOtp
  // (preferred) or the raw emailed code (single-step, kept for older clients).
  async resetPassword(
    input: { resetToken?: string; email?: string; otp?: string; newPassword: string },
    meta?: SessionMeta
  ): Promise<AuthResponse> {
    let user: User;

    if (input.resetToken) {
      user = await this.userFromResetToken(input.resetToken);
    } else {
      user = await this.claimUserWithOtp(input.email as string, input.otp as string);
    }

    return this.completePasswordReset(user, input.newPassword, meta);
  }

  private async userFromResetToken(resetToken: string): Promise<User> {
    const invalid = (): ValidationError =>
      new ValidationError('Invalid or expired reset token', 'INVALID_RESET_TOKEN');

    let decoded: { userId?: string; purpose?: string; pv?: string };
    try {
      decoded = jwt.verify(resetToken, this.resetTokenSecret, { algorithms: ['HS256'] }) as {
        userId?: string;
        purpose?: string;
        pv?: string;
      };
    } catch {
      throw invalid();
    }

    if (decoded.purpose !== 'password_reset' || !decoded.userId) {
      throw invalid();
    }

    const user = await this.repository.findUserById(decoded.userId);
    // The fingerprint no longer matches once the password has been changed,
    // which makes each reset token single-use.
    if (!user || decoded.pv !== this.passwordFingerprint(user)) {
      throw invalid();
    }

    if (!user.isActive) {
      throw new UnauthorizedError('Account is deactivated', 'ACCOUNT_DEACTIVATED');
    }

    return user;
  }

  private async claimUserWithOtp(email: string, otp: string): Promise<User> {
    const user = await this.repository.findUserByEmail(email);

    if (!user) {
      throw new ValidationError('Invalid email or OTP');
    }

    const otpMatch = await this.findMatchingOtp(user.id, otp, OtpPurpose.PASSWORD_RESET);

    if (!otpMatch) {
      throw new ValidationError('Invalid or expired OTP');
    }

    // Only someone holding a valid code reaches this point, so it's safe to
    // say why the reset can't proceed. Checked before claiming the code.
    if (!user.isActive) {
      throw new UnauthorizedError('Account is deactivated', 'ACCOUNT_DEACTIVATED');
    }

    // Atomically claim the OTP — if a concurrent request already won this
    // race, treat it the same as an invalid OTP rather than proceeding.
    const claimed = await this.repository.claimOtp(otpMatch.id);
    if (!claimed) {
      throw new ValidationError('Invalid or expired OTP');
    }

    return user;
  }

  // Set the new password, revoke every session (refresh tokens deleted and
  // access tokens invalidated via tokenVersion), mark the email verified (the
  // user just proved they control the inbox) and sign the user in.
  private async completePasswordReset(
    user: User,
    newPassword: string,
    meta?: SessionMeta
  ): Promise<AuthResponse> {
    const hashedPassword = await bcrypt.hash(newPassword, 12);

    const updatedUser = await this.repository.revokeAllSessions(user.id, {
      password: hashedPassword,
      isEmailVerified: true,
    });
    await this.repository.clearFailedLogins(user.id);

    const tokens = await this.startSession(updatedUser, meta);

    return {
      user: this.excludePassword(updatedUser),
      tokens,
    };
  }

  // Change password for a signed-in user. Revokes every other session and
  // returns fresh tokens for the current device.
  async changePassword(
    userId: string,
    currentPassword: string,
    newPassword: string,
    meta?: SessionMeta
  ): Promise<AuthResponse> {
    const user = await this.repository.findUserById(userId);

    if (!user) {
      throw new UnauthorizedError('User not found');
    }

    const isCurrentValid = await bcrypt.compare(currentPassword, user.password);
    if (!isCurrentValid) {
      throw new ForbiddenError('Current password is incorrect', 'INVALID_PASSWORD');
    }

    if (currentPassword === newPassword) {
      throw new ValidationError(
        'New password must be different from the current password',
        'PASSWORD_UNCHANGED'
      );
    }

    const hashedPassword = await bcrypt.hash(newPassword, 12);

    const updatedUser = await this.repository.revokeAllSessions(userId, {
      password: hashedPassword,
    });

    const tokens = await this.startSession(updatedUser, meta);

    return {
      user: this.excludePassword(updatedUser),
      tokens,
    };
  }

  // Initiate account deletion
  async initiateAccountDeletion(userId: string, password: string): Promise<{ message: string }> {
    // Get user
    const user = await this.repository.findUserById(userId);

    if (!user) {
      throw new UnauthorizedError('User not found');
    }

    // Verify password
    const isPasswordValid = await bcrypt.compare(password, user.password);
    if (!isPasswordValid) {
      // 403, not 401: the user IS authenticated, so clients can tell "wrong
      // password" apart from "session expired" (which is 401).
      throw new ForbiddenError('Invalid password', 'INVALID_PASSWORD');
    }

    // Generate OTP
    const otp = this.generateOtp();
    const hashedOtp = await this.hashOtp(otp);
    const expiresAt = new Date(Date.now() + OTP_TTL_MS);

    // Use transaction for DB atomicity, send email after commit
    await this.repository.transaction(async (tx) => {
      // Invalidate existing unused ACCOUNT_DELETION OTPs
      await tx.otpToken.updateMany({
        where: {
          userId,
          purpose: OtpPurpose.ACCOUNT_DELETION,
          isUsed: false,
        },
        data: {
          isUsed: true,
          usedAt: new Date(),
        },
      });

      // Store hashed OTP
      await tx.otpToken.create({
        data: {
          userId,
          token: hashedOtp,
          purpose: OtpPurpose.ACCOUNT_DELETION,
          expiresAt,
        },
      });
    });

    // Send OTP email after transaction commits
    await this.sendOtpEmail(user.email, otp, EmailPurpose.ACCOUNT_DELETION);

    return {
      message: 'Account deletion OTP sent to your email. Please verify to complete deletion.',
    };
  }

  // Confirm account deletion
  async confirmAccountDeletion(userId: string, otp: string): Promise<{ message: string }> {
    // Get user
    const user = await this.repository.findUserById(userId);

    if (!user) {
      throw new UnauthorizedError('User not found');
    }

    // Find and verify OTP (bcrypt comparison)
    const otpMatch = await this.findMatchingOtp(userId, otp, OtpPurpose.ACCOUNT_DELETION);

    if (!otpMatch) {
      throw new ValidationError('Invalid or expired OTP');
    }

    // Atomically claim the OTP — if a concurrent request already won this
    // race, treat it the same as an invalid OTP rather than proceeding.
    const claimed = await this.repository.claimOtp(otpMatch.id);
    if (!claimed) {
      throw new ValidationError('Invalid or expired OTP');
    }

    // Delete user (cascade will handle all related data)
    await this.repository.deleteUser(userId);

    // Send confirmation email
    await emailService.sendAccountDeletedConfirmation(user.email);

    return {
      message: 'Account deleted successfully.',
    };
  }

  // Send the "verify it's you" code after too many wrong passwords. At most
  // one email per RESET_EMAIL_MIN_GAP_MINUTES per account, so failed sign-ins
  // can't be used to flood someone's inbox. Never throws: a mail failure must
  // not change the sign-in response.
  private async sendVerificationCodeAfterFailures(user: User): Promise<void> {
    try {
      const alreadySent = await this.repository.hasRecentOtp(
        user.id,
        OtpPurpose.PASSWORD_RESET,
        RESET_EMAIL_MIN_GAP_MINUTES
      );
      if (!alreadySent) {
        await this.initiatePasswordReset(user.email, { afterFailedSignIns: true });
      }
    } catch (error) {
      logger.warn('Failed to send verification code after failed sign-ins', {
        userId: user.id,
        error: error instanceof Error ? error.message : String(error),
      });
    }
  }

  // Login user.
  //
  // After MAX_FAILED_LOGINS wrong passwords on an account within 15 minutes the
  // account stops accepting passwords (even the right one) and the owner must
  // verify their email and choose a new password (PASSWORD_RESET_REQUIRED). A
  // code is emailed automatically. Attempts refused this way are not recorded,
  // so the window doesn't extend. Completing a reset clears the counter.
  async login(data: LoginDto, ipAddress?: string, userAgent?: string): Promise<AuthResponse> {
    // Find user by email
    const user = await this.repository.findUserByEmail(data.email);

    if (!user) {
      // Behave exactly like a real account (see UnknownEmailAttempts)
      if (unknownEmailAttempts.isBlocked(data.email)) {
        throw verificationRequired();
      }
      const attempts = unknownEmailAttempts.record(data.email);
      // Spend the same bcrypt time a real account would, including on the
      // attempt that locks it, so response time doesn't tell which emails
      // are registered.
      await bcrypt.compare(data.password, await dummyPasswordHash());
      if (attempts >= MAX_FAILED_LOGINS) {
        throw verificationRequired();
      }
      throw new UnauthorizedError('Invalid email or password', 'INVALID_CREDENTIALS');
    }

    const recentFailedAttempts = await this.repository.countRecentFailedAttempts(
      user.id,
      FAILED_LOGIN_WINDOW_MINUTES
    );
    if (recentFailedAttempts >= MAX_FAILED_LOGINS) {
      throw verificationRequired();
    }

    // Verify the password FIRST. Account state (unverified / deactivated) is
    // only revealed to someone who knows the password; otherwise anyone could
    // probe which emails are registered-but-unverified.
    const isPasswordValid = await bcrypt.compare(data.password, user.password);
    if (!isPasswordValid) {
      // Record failed login attempt
      await this.repository.recordFailedLogin({
        userId: user.id,
        ipAddress,
        userAgent,
      });

      if (recentFailedAttempts + 1 >= MAX_FAILED_LOGINS) {
        await this.sendVerificationCodeAfterFailures(user);
        throw verificationRequired();
      }

      throw new UnauthorizedError('Invalid email or password', 'INVALID_CREDENTIALS');
    }

    // Correct password: forget earlier typos
    await this.repository.clearFailedLogins(user.id);

    // Check if account is active
    if (!user.isActive) {
      throw new UnauthorizedError('Account is deactivated', 'ACCOUNT_DEACTIVATED');
    }

    // Check if email is verified (the client routes to the verify-email screen)
    if (!user.isEmailVerified) {
      throw new UnauthorizedError('Please verify your email first', 'EMAIL_NOT_VERIFIED');
    }

    // Update last login
    await this.repository.updateLastLogin(user.id);

    const tokens = await this.startSession(user, { ipAddress, userAgent });

    return {
      user: this.excludePassword(user),
      tokens,
    };
  }

  // Refresh access token. The refresh token is rotated in place, so the
  // session id stays the same for the life of the session.
  async refreshAccessToken(refreshToken: string, meta?: SessionMeta): Promise<AuthTokens> {
    // Verify refresh token
    const decoded = this.verifyRefreshToken(refreshToken);

    // Check if refresh token exists in database
    const storedToken = await this.repository.findRefreshTokenWithUser(refreshToken);

    if (!storedToken) {
      throw new UnauthorizedError('Invalid refresh token');
    }

    // Check if token is expired
    if (storedToken.expiresAt < new Date()) {
      await this.repository.deleteRefreshToken(refreshToken);
      throw new UnauthorizedError('Refresh token expired');
    }

    // Check if user is active
    if (!storedToken.user.isActive) {
      throw new UnauthorizedError('Account is deactivated');
    }

    // Generate new tokens, bound to the same session and the current tokenVersion
    const tokenPayload: TokenPayload = {
      userId: decoded.userId,
      email: storedToken.user.email,
      sid: storedToken.id,
      tv: storedToken.user.tokenVersion,
    };

    const newAccessToken = this.generateAccessToken(tokenPayload);
    const newRefreshToken = this.generateRefreshToken(tokenPayload);
    const newDecoded = this.verifyRefreshToken(newRefreshToken);

    // Atomic swap: if a concurrent request already rotated this token, fail
    const rotated = await this.repository.rotateRefreshToken(refreshToken, {
      token: newRefreshToken,
      expiresAt: new Date(newDecoded.exp * 1000),
      ...this.cleanMeta(meta),
    });
    if (!rotated) {
      throw new UnauthorizedError('Invalid refresh token');
    }

    return {
      accessToken: newAccessToken,
      refreshToken: newRefreshToken,
    };
  }

  // Logout user (invalidate refresh token)
  async logout(refreshToken: string): Promise<void> {
    await this.repository.deleteRefreshToken(refreshToken);
  }

  // Logout from all devices: delete all refresh tokens AND invalidate every
  // outstanding access token (tokenVersion bump), effective immediately.
  async logoutAll(userId: string): Promise<void> {
    await this.repository.revokeAllSessions(userId);
  }

  // Authenticate a bearer access token for the auth middleware. Beyond the JWT
  // signature/expiry this checks, against the database, that the user exists and
  // is active, the token's tokenVersion is current, and its session still exists.
  async authenticateAccessToken(token: string): Promise<{ user: PublicUser; sessionId?: string }> {
    const decoded = this.verifyAccessToken(token);

    const user = await this.repository.findUserById(decoded.userId);

    if (!user) {
      throw new UnauthorizedError('User not found');
    }

    // login() already blocks deactivated accounts, but a token issued before
    // deactivation would otherwise keep working until it expires.
    if (!user.isActive) {
      throw new UnauthorizedError('Account is deactivated');
    }

    // Tokens issued before tokenVersion existed carry no `tv`; treat as 0.
    if ((decoded.tv ?? 0) !== user.tokenVersion) {
      throw new UnauthorizedError('Session has been revoked', 'SESSION_REVOKED');
    }

    // The session may have been signed out individually. Tokens issued before
    // sessions carried an id (no `sid`) skip this check.
    if (decoded.sid) {
      const session = await this.repository.findSessionById(decoded.sid);
      if (!session || session.userId !== user.id) {
        throw new UnauthorizedError('Session has been revoked', 'SESSION_REVOKED');
      }
    }

    return { user: this.excludePassword(user), sessionId: decoded.sid };
  }

  // --- Sessions ---------------------------------------------------------------

  async listSessions(userId: string, currentSessionId?: string) {
    const sessions = await this.repository.listSessions(userId);
    return sessions.map((session) => ({
      id: session.id,
      ...describeDevice(session.userAgent),
      userAgent: session.userAgent,
      ipAddress: session.ipAddress,
      createdAt: session.createdAt,
      lastUsedAt: session.lastUsedAt,
      current: session.id === currentSessionId,
    }));
  }

  async revokeSession(userId: string, sessionId: string): Promise<void> {
    const deleted = await this.repository.deleteSession(userId, sessionId);
    if (!deleted) {
      throw new NotFoundError('Session not found', 'SESSION_NOT_FOUND');
    }
  }
}
