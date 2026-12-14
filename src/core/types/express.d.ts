import { User } from '@prisma/client';

// Public user type without password
export type PublicUser = Omit<User, 'password' | 'tokenVersion'>;

declare global {
  namespace Express {
    interface Request {
      user?: PublicUser;
      /** Id of the session (refresh-token row) the access token belongs to, if known. */
      sessionId?: string;
      correlationId?: string;
    }
  }
}
