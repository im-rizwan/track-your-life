import { createHash } from 'crypto';
import { Request, Response, NextFunction } from 'express';
import { Prisma } from '@prisma/client';
import { prisma } from '../database/prisma.client';
import { AppError, BadRequestError, ConflictError } from '../errors/app-error';

const HEADER = 'idempotency-key';
const KEEP_HOURS = 24;
const MAX_KEY_LENGTH = 255;
// A request still unfinished after this long was cut off and won't finish.
const STALE_IN_PROGRESS_MS = 2 * 60 * 1000;
// Longest the reply waits for its response to be saved.
const SAVE_WAIT_MS = 5000;

function requestHash(req: Request): string {
  return createHash('sha256')
    .update(`${req.method} ${req.originalUrl}\n${JSON.stringify(req.body ?? null)}`)
    .digest('hex');
}

/**
 * Safe retries for POSTs. When a POST carries an Idempotency-Key header, the
 * first response is saved under that key for 24 hours. A retry with the same
 * key and the same request gets the saved response back, marked with an
 * Idempotent-Replayed: true header, and nothing is saved twice. The same key
 * with a different request is refused with 422, and a retry that arrives
 * while the first request is still running gets 409. Responses of 500 and
 * above aren't kept, so those can be retried.
 *
 * Runs after authentication, because keys belong to one person.
 */
export async function idempotency(req: Request, res: Response, next: NextFunction): Promise<void> {
  const key = req.get(HEADER);
  if (req.method !== 'POST' || key === undefined || !req.user) return next();

  try {
    if (key.trim().length === 0 || key.length > MAX_KEY_LENGTH) {
      throw new BadRequestError(
        `Idempotency-Key must be 1 to ${MAX_KEY_LENGTH} characters`,
        'INVALID_IDEMPOTENCY_KEY'
      );
    }

    const userId = req.user.id;
    const hash = requestHash(req);
    const cutoff = new Date(Date.now() - KEEP_HOURS * 60 * 60 * 1000);
    const staleBefore = new Date(Date.now() - STALE_IN_PROGRESS_MS);

    // Forget this person's keys older than 24 hours.
    await prisma.idempotencyKey.deleteMany({ where: { userId, createdAt: { lt: cutoff } } });

    const existing = await prisma.idempotencyKey.findUnique({
      where: { userId_key: { userId, key } },
    });

    if (existing) {
      if (existing.requestHash !== hash) {
        throw new AppError(
          422,
          'This Idempotency-Key was already used for a different request',
          true,
          'IDEMPOTENCY_KEY_REUSED'
        );
      }
      if (existing.statusCode === null && existing.createdAt >= staleBefore) {
        throw new ConflictError(
          'A request with this Idempotency-Key is still being processed',
          'IDEMPOTENCY_REQUEST_IN_PROGRESS'
        );
      }
      if (existing.statusCode === null) {
        // The first request never finished (the server stopped mid-request),
        // so let this retry run instead of refusing it for a day. Trade-off:
        // if the server stopped after the first request's database write but
        // before its response was saved, the retry runs the write again.
        await prisma.idempotencyKey.deleteMany({ where: { userId, key, statusCode: null } });
        return idempotency(req, res, next);
      }
      res.set('Idempotent-Replayed', 'true');
      if (existing.responseBody === null) {
        res.status(existing.statusCode).end();
      } else {
        res.status(existing.statusCode).json(existing.responseBody);
      }
      return;
    }

    try {
      await prisma.idempotencyKey.create({ data: { userId, key, requestHash: hash } });
    } catch (error) {
      if (error instanceof Prisma.PrismaClientKnownRequestError && error.code === 'P2002') {
        throw new ConflictError(
          'A request with this Idempotency-Key is still being processed',
          'IDEMPOTENCY_REQUEST_IN_PROGRESS'
        );
      }
      throw error;
    }

    let body: unknown = null;
    const originalJson = res.json.bind(res);
    res.json = (payload: unknown) => {
      body = payload;
      return originalJson(payload);
    };

    // Save when the handler sends its response, not on 'finish': 'finish'
    // never fires when the client hangs up first, which used to leave the key
    // "still being processed" for 24 hours while the log had been saved.
    // The reply goes out once the response is saved, so a retry sent right
    // after the reply is replayed rather than refused as still running.
    // Only the first response counts. While it is being saved nothing has
    // been sent yet, so a later attempt to respond (an error after res.json)
    // is ignored instead of going out first.
    let ending = false;
    const originalEnd = res.end.bind(res) as (...args: unknown[]) => Response;
    res.end = ((...args: unknown[]) => {
      if (ending) return res;
      ending = true;
      const status = res.statusCode;
      const where = { userId_key: { userId, key } };
      const save =
        status >= 500
          ? prisma.idempotencyKey.delete({ where })
          : prisma.idempotencyKey.update({
              where,
              data: {
                statusCode: status,
                responseBody: body === null ? Prisma.DbNull : (body as Prisma.InputJsonValue),
              },
            });
      const giveUp = new Promise<void>((resolve) => {
        setTimeout(resolve, SAVE_WAIT_MS).unref();
      });
      void Promise.race([
        save.then(
          () => undefined,
          (error: unknown) => {
            console.error('Failed to save idempotent response', {
              error: error instanceof Error ? error.message : error,
            });
          }
        ),
        giveUp,
      ])
        .finally(() => {
          if (!res.headersSent) res.statusCode = status;
          originalEnd(...args);
        })
        .catch((error: unknown) => {
          console.error('Failed to send idempotent response', {
            error: error instanceof Error ? error.message : error,
          });
        });
      return res;
    }) as Response['end'];

    next();
  } catch (error) {
    next(error);
  }
}
