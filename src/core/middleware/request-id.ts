import { Request, Response, NextFunction } from 'express';
import crypto from 'crypto';

declare global {
  namespace Express {
    interface Request {
      requestId?: string;
    }
  }
}

// A client's own request ID is kept only when it is short and plain, so
// a long or odd value isn't echoed back or written to the logs.
const CLIENT_ID_PATTERN = /^[A-Za-z0-9._:-]{1,128}$/;

export const requestId = (req: Request, res: Response, next: NextFunction): void => {
  const clientId = req.headers['x-request-id'];
  const id =
    typeof clientId === 'string' && CLIENT_ID_PATTERN.test(clientId)
      ? clientId
      : crypto.randomUUID();
  req.requestId = id;
  res.setHeader('X-Request-ID', id);
  next();
};
