import { prisma } from '../../core/database/prisma.client';
import { User, RefreshToken, OtpToken, OtpPurpose, Prisma } from '@prisma/client';

export class AuthRepository {
  // Transaction support for atomic operations
  async transaction<T>(
    fn: (tx: Prisma.TransactionClient) => Promise<T>,
    options?: {
      timeout?: number;
      maxWait?: number;
      isolationLevel?: Prisma.TransactionIsolationLevel;
    }
  ): Promise<T> {
    return prisma.$transaction(fn, options);
  }
  // User queries
  async findUserByEmail(email: string): Promise<User | null> {
    return prisma.user.findUnique({
      where: { email },
    });
  }

  async findUserById(id: string): Promise<User | null> {
    return prisma.user.findUnique({
      where: { id },
    });
  }

  async createUser(data: { email: string; password: string }): Promise<User> {
    return prisma.user.create({
      data: {
        email: data.email,
        password: data.password,
        isEmailVerified: false,
      },
    });
  }

  async updateUser(userId: string, data: Partial<User>): Promise<User> {
    return prisma.user.update({
      where: { id: userId },
      data,
    });
  }

  // Refresh token queries
  async createRefreshToken(data: {
    id?: string;
    token: string;
    userId: string;
    expiresAt: Date;
    userAgent?: string;
    ipAddress?: string;
  }): Promise<RefreshToken> {
    return prisma.refreshToken.create({
      data,
    });
  }

  async findRefreshToken(token: string): Promise<RefreshToken | null> {
    return prisma.refreshToken.findUnique({
      where: { token },
    });
  }

  async deleteRefreshToken(token: string): Promise<void> {
    // deleteMany (not delete) so logging out with an already-invalidated or
    // bogus token is idempotent (0 rows affected) instead of throwing a
    // Prisma P2025 "record not found" that previously surfaced as a raw 500.
    await prisma.refreshToken.deleteMany({
      where: { token },
    });
  }

  /**
   * Rotate a refresh token in place (same row id => stable session id).
   * Atomic: only one of several concurrent callers presenting the same old token
   * can win; the rest get `false`.
   */
  async rotateRefreshToken(
    oldToken: string,
    data: { token: string; expiresAt: Date; userAgent?: string; ipAddress?: string }
  ): Promise<boolean> {
    const result = await prisma.refreshToken.updateMany({
      where: { token: oldToken },
      data: {
        token: data.token,
        expiresAt: data.expiresAt,
        lastUsedAt: new Date(),
        ...(data.userAgent !== undefined && { userAgent: data.userAgent }),
        ...(data.ipAddress !== undefined && { ipAddress: data.ipAddress }),
      },
    });
    return result.count === 1;
  }

  async findSessionById(id: string): Promise<{ userId: string } | null> {
    return prisma.refreshToken.findUnique({
      where: { id },
      select: { userId: true },
    });
  }

  async listSessions(
    userId: string
  ): Promise<Pick<RefreshToken, 'id' | 'userAgent' | 'ipAddress' | 'createdAt' | 'lastUsedAt'>[]> {
    return prisma.refreshToken.findMany({
      where: { userId, expiresAt: { gt: new Date() } },
      select: { id: true, userAgent: true, ipAddress: true, createdAt: true, lastUsedAt: true },
      orderBy: { lastUsedAt: 'desc' },
    });
  }

  /** Delete one session. Returns false if it doesn't exist or belongs to someone else. */
  async deleteSession(userId: string, id: string): Promise<boolean> {
    const result = await prisma.refreshToken.deleteMany({ where: { id, userId } });
    return result.count > 0;
  }

  /**
   * Revoke every session of a user: bump tokenVersion (kills all outstanding
   * access tokens) and delete all refresh tokens. Optionally changes other user
   * fields (e.g. the password) in the same transaction. Returns the updated user.
   */
  async revokeAllSessions(userId: string, userData: Partial<User> = {}): Promise<User> {
    const [user] = await prisma.$transaction([
      prisma.user.update({
        where: { id: userId },
        data: { ...userData, tokenVersion: { increment: 1 } },
      }),
      prisma.refreshToken.deleteMany({ where: { userId } }),
    ]);
    return user;
  }

  async deleteUserRefreshTokens(userId: string): Promise<void> {
    await prisma.refreshToken.deleteMany({
      where: { userId },
    });
  }

  async deleteExpiredRefreshTokens(): Promise<void> {
    await prisma.refreshToken.deleteMany({
      where: {
        expiresAt: {
          lt: new Date(),
        },
      },
    });
  }
  async updateLastLogin(userId: string): Promise<User> {
    return prisma.user.update({
      where: { id: userId },
      data: { lastLoginAt: new Date() },
    });
  }

  async findRefreshTokenWithUser(token: string): Promise<(RefreshToken & { user: User }) | null> {
    return prisma.refreshToken.findUnique({
      where: { token },
      include: { user: true },
    });
  }

  // OTP Token queries
  async createOtpToken(data: {
    userId: string;
    token: string;
    purpose: OtpPurpose;
    expiresAt: Date;
    metadata?: Prisma.InputJsonValue;
  }): Promise<OtpToken> {
    return prisma.otpToken.create({
      data,
    });
  }

  async findOtpToken(userId: string, token: string, purpose: OtpPurpose): Promise<OtpToken | null> {
    return prisma.otpToken.findFirst({
      where: {
        userId,
        token,
        purpose,
        isUsed: false,
        expiresAt: {
          gt: new Date(),
        },
      },
    });
  }

  async findUnusedOtpTokens(userId: string, purpose: OtpPurpose): Promise<OtpToken[]> {
    return prisma.otpToken.findMany({
      where: {
        userId,
        purpose,
        isUsed: false,
        expiresAt: {
          gt: new Date(),
        },
      },
      orderBy: {
        createdAt: 'desc',
      },
    });
  }

  async findOtpByEmail(
    email: string,
    token: string,
    purpose: OtpPurpose
  ): Promise<OtpToken | null> {
    const user = await this.findUserByEmail(email);
    if (!user) return null;

    return this.findOtpToken(user.id, token, purpose);
  }

  async markOtpUsed(otpId: string): Promise<OtpToken> {
    return prisma.otpToken.update({
      where: { id: otpId },
      data: {
        isUsed: true,
        usedAt: new Date(),
      },
    });
  }

  // Atomically claim an OTP: only succeeds if it's still unused at the moment
  // of the write. Closes the race window between "check it's valid" and "mark
  // it used" — without this, two concurrent requests can both pass the match
  // check and both proceed as if they won.
  async claimOtp(otpId: string): Promise<boolean> {
    const result = await prisma.otpToken.updateMany({
      where: { id: otpId, isUsed: false },
      data: { isUsed: true, usedAt: new Date() },
    });
    return result.count === 1;
  }

  async invalidateUnusedOtps(userId: string, purpose: OtpPurpose): Promise<void> {
    await prisma.otpToken.updateMany({
      where: {
        userId,
        purpose,
        isUsed: false,
      },
      data: {
        isUsed: true,
        usedAt: new Date(),
      },
    });
  }

  // Failed Login Attempt queries
  async recordFailedLogin(data: {
    userId: string;
    ipAddress?: string;
    userAgent?: string;
  }): Promise<void> {
    await prisma.failedLoginAttempt.create({
      data,
    });
  }

  async clearFailedLogins(userId: string): Promise<void> {
    await prisma.failedLoginAttempt.deleteMany({ where: { userId } });
  }

  // Whether a code for this purpose was issued recently (used or not)
  async hasRecentOtp(userId: string, purpose: OtpPurpose, minutesAgo: number): Promise<boolean> {
    const since = new Date(Date.now() - minutesAgo * 60 * 1000);
    const count = await prisma.otpToken.count({
      where: { userId, purpose, createdAt: { gte: since } },
    });
    return count > 0;
  }

  async countRecentFailedAttempts(userId: string, minutesAgo: number): Promise<number> {
    const since = new Date(Date.now() - minutesAgo * 60 * 1000);

    return prisma.failedLoginAttempt.count({
      where: {
        userId,
        attemptedAt: {
          gte: since,
        },
      },
    });
  }

  async deleteUser(userId: string): Promise<void> {
    await prisma.user.delete({
      where: { id: userId },
    });
  }
}
