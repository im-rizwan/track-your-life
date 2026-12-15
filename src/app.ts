import express, { Application } from 'express';
import helmet from 'helmet';
import cors from 'cors';
import rateLimit from 'express-rate-limit';
import { perIpLimiter, perEmailLimiter, rateLimitHandler } from './core/middleware/rate-limiters';
import swaggerUi from 'swagger-ui-express';
import { config } from './core/config/env.config';
import { errorHandler, notFoundHandler } from './core/middleware/error-handler';
import { logger } from './core/utils/logger';
import { swaggerSpec } from './core/config/swagger.config';
import apiRouter from './api/router';
import { requestDuration } from './core/middleware/request-duration';
import { requestId } from './core/middleware/request-id';

export const createApp = (): Application => {
  const app = express();
  app.set('trust proxy', 1);

  // Request ID for tracing
  app.use(requestId);

  // Enhanced security headers
  app.use(
    helmet({
      contentSecurityPolicy: config.isProduction
        ? {
            directives: {
              defaultSrc: ["'self'"],
              styleSrc: ["'self'", "'unsafe-inline'"],
              scriptSrc: ["'self'"],
              imgSrc: ["'self'", 'data:', 'https:'],
            },
          }
        : false, // Disable CSP in dev for Swagger UI
      hsts: {
        maxAge: 31536000, // 1 year
        includeSubDomains: true,
        preload: true,
      },
      frameguard: {
        action: 'deny', // Prevent clickjacking
      },
      noSniff: true, // Prevent MIME sniffing
      xssFilter: true, // Enable XSS filter
    })
  );

  // CORS configuration
  //
  // `credentials: true` was previously combined with a wildcard origin,
  // which browsers reject outright per spec (can't use `*` with
  // credentialed requests) — and it served no purpose anyway, since this
  // API authenticates via a Bearer token in the Authorization header, not
  // cookies. Dropped it; cookies were never part of this app's auth model.
  app.use(
    cors({
      origin: config.cors.origin,
      methods: ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS'],
      allowedHeaders: ['Content-Type', 'Authorization', 'Idempotency-Key', 'X-Request-ID'],
      exposedHeaders: [
        'Idempotent-Replayed',
        'X-Request-ID',
        'RateLimit-Policy',
        'RateLimit-Limit',
        'RateLimit-Remaining',
        'RateLimit-Reset',
      ],
      maxAge: 86400, // 24 hours
    })
  );

  // Rate limiting
  const limiter = rateLimit({
    windowMs: config.rateLimit.windowMs,
    max: config.rateLimit.max,
    handler: rateLimitHandler('Too many requests from this IP, please try again later.'),
    standardHeaders: true,
    legacyHeaders: false,
    // Skip rate limiting for health checks. This middleware is mounted at
    // '/api/', so req.path is relative to the mount (e.g. '/v1/health').
    skip: (req) => req.path.startsWith('/v1/health'),
  });
  app.use('/api/', limiter);

  // Body parsing with configurable size limits (before the per-email limiters,
  // which read `email` from the body)
  app.use(express.json({ limit: config.bodyLimit }));
  app.use(express.urlencoded({ extended: true, limit: config.bodyLimit }));

  // Sensitive endpoints. Strict limits are counted per email (here) or per
  // signed-in user (on the routes themselves); per-IP limits are only a loose
  // backstop so people sharing a network don't block each other. Per-IP runs
  // first so the more specific per-email RateLimit headers win.
  //
  // Wrong passwords at sign-in are not limited here: after 5 wrong passwords an
  // account requires email verification (see AuthService.login).
  app.use(
    '/api/v1/auth/login',
    perIpLimiter({
      max: 100,
      failedOnly: true,
      message: 'Too many sign-in attempts from this network, please try again later.',
    })
  );
  app.use(
    '/api/v1/auth/register',
    perIpLimiter({
      max: 30,
      message: 'Too many sign-up attempts from this network, please try again later.',
    })
  );

  // Code verification attempts: 10 per email per 15 minutes
  for (const path of [
    '/api/v1/auth/verify-email',
    '/api/v1/auth/verify-reset-otp',
    '/api/v1/auth/reset-password',
  ]) {
    app.use(
      path,
      perIpLimiter({ max: 200, message: 'Too many attempts, please try again later.' }),
      perEmailLimiter({
        max: 10,
        message: 'Too many incorrect codes for this email, please try again later.',
      })
    );
  }

  // Emails sent: 5 per email address per 15 minutes
  for (const path of [
    '/api/v1/auth/resend-verification',
    '/api/v1/auth/forgot-password',
    '/api/v1/auth/resend-reset-otp',
  ]) {
    app.use(
      path,
      perIpLimiter({ max: 60, message: 'Too many email requests, please try again later.' }),
      perEmailLimiter({
        max: 5,
        message: 'Too many codes requested for this email, please try again later.',
      })
    );
  }

  // Request logging (skip health checks)
  app.use((req, _res, next) => {
    if (req.path === '/health' || req.path === '/api/v1/health') {
      return next();
    }

    logger.info('Incoming request', {
      requestId: req.requestId,
      method: req.method,
      path: req.path,
      ip: req.ip,
      userAgent: req.get('user-agent'),
    });
    next();
  });
  app.use(requestDuration);
  // Health check (root level, no rate limiting)
  app.get('/health', (_req, res) => {
    res.status(200).json({ status: 'ok', timestamp: new Date().toISOString() });
  });

  // Swagger documentation (disable in production if needed)
  if (config.isDevelopment || process.env.ENABLE_SWAGGER === 'true') {
    app.use(
      '/api-docs',
      swaggerUi.serve,
      swaggerUi.setup(swaggerSpec, {
        customCss: '.swagger-ui .topbar { display: none }',
        customSiteTitle: 'Muhasabah API Docs',
      })
    );

    app.get('/api-docs.json', (_req, res) => {
      res.setHeader('Content-Type', 'application/json');
      res.send(swaggerSpec);
    });
  }

  // Mount API routes
  app.use('/api', apiRouter);

  // Error handlers (must be last)
  app.use(notFoundHandler);
  app.use(errorHandler);

  return app;
};
