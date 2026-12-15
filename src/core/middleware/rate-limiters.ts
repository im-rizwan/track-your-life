import rateLimit, { ipKeyGenerator } from 'express-rate-limit';
import jwt from 'jsonwebtoken';
import type { Request, RequestHandler } from 'express';
import { config } from '../config/env.config';

/**
 * Rate limiters for sensitive endpoints.
 *
 * Counting everything per IP address punishes people behind shared addresses
 * (mosque/university Wi-Fi, mobile carriers): one person's mistakes would block
 * everyone else. So the strict limits are counted per EMAIL (before sign-in) or
 * per USER (after sign-in), and the per-IP limiters are only a much looser
 * backstop against abuse from a single address. Per-email also stops attackers
 * who spread guesses over many IP addresses.
 */

const WINDOW_MS = 15 * 60 * 1000;

// Relaxed in the test environment so the suite can hammer endpoints
const limit = (n: number): number => (config.env === 'test' ? 10000 : n);

// Rejections use the same JSON error envelope as every other error response.
// `RateLimit-Reset` (seconds until the window resets) is added by the library.
export const rateLimitHandler =
  (message: string): RequestHandler =>
  (_req, res) => {
    res.status(429).json({
      success: false,
      error: { code: 'RATE_LIMITED', message },
    });
  };

const ipOf = (req: Request): string =>
  ipKeyGenerator(req.ip ?? req.socket.remoteAddress ?? 'unknown');

// Email from the (already parsed) JSON body, normalised like the API does
const emailOf = (req: Request): string | null => {
  const email = (req.body as { email?: unknown } | undefined)?.email;
  if (typeof email !== 'string' || !email.trim()) return null;
  return email.trim().toLowerCase().slice(0, 254);
};

interface LimiterOptions {
  max: number;
  message: string;
  /** Count only failed requests (status >= 400); successes don't use up the quota. */
  failedOnly?: boolean;
}

const baseOptions = (o: LimiterOptions) => ({
  windowMs: WINDOW_MS,
  max: limit(o.max),
  handler: rateLimitHandler(o.message),
  skipSuccessfulRequests: o.failedOnly ?? false,
  standardHeaders: true as const,
  legacyHeaders: false,
});

/** Loose per-IP backstop. */
export const perIpLimiter = (o: LimiterOptions): RequestHandler =>
  rateLimit({ ...baseOptions(o), keyGenerator: ipOf });

/**
 * Per-email limiter for endpoints that take `email` in the body. Requests with
 * no email (e.g. reset-password using a reset token) are not counted here.
 * Keyed on whatever string was supplied, whether or not an account exists, so
 * the limiter itself reveals nothing about which emails are registered.
 */
export const perEmailLimiter = (o: LimiterOptions): RequestHandler =>
  rateLimit({
    ...baseOptions(o),
    skip: (req) => emailOf(req) === null,
    keyGenerator: (req) => `email:${emailOf(req)}`,
  });

/** Per-account limiter for signed-in endpoints. Must run after `authenticate`. */
export const perUserLimiter = (o: LimiterOptions): RequestHandler =>
  rateLimit({
    ...baseOptions(o),
    keyGenerator: (req) => (req.user?.id ? `user:${req.user.id}` : `ip:${ipOf(req)}`),
  });

/**
 * One shared per-account budget for every endpoint that checks the current
 * password of a signed-in user (change password, delete account, change email),
 * so guesses can't be spread across them. Counts only failed attempts.
 */
export const passwordGuessLimiter: RequestHandler = perUserLimiter({
  max: 5,
  failedOnly: true,
  message: 'Too many incorrect password attempts, please try again later.',
});

const tokenUsers = new WeakMap<Request, string | null>();

/**
 * The account behind a valid access token, or null. Only reads the token.
 * Checked once per request, so the limit and the key always agree.
 */
const signedInUserOf = (req: Request): string | null => {
  if (tokenUsers.has(req)) return tokenUsers.get(req) ?? null;
  let userId: string | null = null;
  const header = req.get('authorization');
  if (header?.startsWith('Bearer ')) {
    try {
      const decoded = jwt.verify(header.slice(7), config.jwt.secret, {
        algorithms: ['HS256'],
      }) as { userId?: unknown };
      userId = typeof decoded.userId === 'string' ? decoded.userId : null;
    } catch {
      userId = null;
    }
  }
  tokenUsers.set(req, userId);
  return userId;
};

/**
 * The general limit for the whole API. Signed-in requests are counted per
 * account, so people who share one address (mobile carrier, mosque or office
 * Wi-Fi) don't share one budget. Everything else is counted per address.
 */
export const apiLimiter: RequestHandler = rateLimit({
  windowMs: config.rateLimit.windowMs,
  max: (req) => (signedInUserOf(req) ? config.rateLimit.maxPerUser : config.rateLimit.max),
  keyGenerator: (req) => {
    const userId = signedInUserOf(req);
    return userId ? `user:${userId}` : `ip:${ipOf(req)}`;
  },
  handler: rateLimitHandler('Too many requests, please try again later.'),
  standardHeaders: true,
  legacyHeaders: false,
  // Health checks are never limited. Mounted at '/api/', so req.path is
  // relative to the mount (e.g. '/v1/health').
  skip: (req) => req.path.startsWith('/v1/health'),
});
