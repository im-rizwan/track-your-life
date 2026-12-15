import { Request, Response, NextFunction } from 'express';
import { UnauthorizedError } from '../errors/app-error';
import { AuthService } from '../../modules/auth/auth.service';
import { idempotency } from './idempotency';

const authService = new AuthService();

export const authenticate = async (
  req: Request,
  res: Response,
  next: NextFunction
): Promise<void> => {
  try {
    // Get token from Authorization header
    const authHeader = req.headers.authorization;

    if (!authHeader || !authHeader.startsWith('Bearer ')) {
      throw new UnauthorizedError('No token provided');
    }

    const token = authHeader.substring(7); // Remove 'Bearer ' prefix

    // Verifies the JWT and checks, against the database, that the user is
    // active and that neither the user's tokenVersion nor this token's session
    // has been revoked.
    const { user, sessionId } = await authService.authenticateAccessToken(token);

    // Attach user (and session id) to request
    req.user = user;
    req.sessionId = sessionId;

    // Authenticated POSTs can be retried safely with an Idempotency-Key header.
    await idempotency(req, res, next);
  } catch (error) {
    next(error);
  }
};
