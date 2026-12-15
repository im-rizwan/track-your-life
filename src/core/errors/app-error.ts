export class AppError extends Error {
  constructor(
    public statusCode: number,
    public message: string,
    public isOperational = true,
    public code?: string,
    public details?: unknown
  ) {
    super(message);
    Object.setPrototypeOf(this, AppError.prototype);
    Error.captureStackTrace(this, this.constructor);
  }
}

export class BadRequestError extends AppError {
  constructor(message = 'Bad Request', code?: string) {
    super(400, message, true, code);
  }
}

export class UnauthorizedError extends AppError {
  constructor(message = 'Unauthorized', code?: string) {
    super(401, message, true, code);
  }
}

export class ForbiddenError extends AppError {
  constructor(message = 'Forbidden', code?: string) {
    super(403, message, true, code);
  }
}

export class NotFoundError extends AppError {
  constructor(message = 'Resource not found', code?: string) {
    super(404, message, true, code);
  }
}

export class ConflictError extends AppError {
  constructor(message = 'Conflict', code?: string) {
    super(409, message, true, code);
  }
}

export interface ValidationIssue {
  /** Where the bad value was sent: the JSON body, the query string or the path */
  location: 'body' | 'query' | 'params';
  /** Dot path of the field inside that location, e.g. "manualTimes.fajr"; empty for the whole object */
  path: string;
  message: string;
}

export class ValidationError extends AppError {
  constructor(message = 'Validation failed', code?: string, details?: ValidationIssue[]) {
    super(422, message, true, code, details);
  }
}

export class InternalServerError extends AppError {
  constructor(message = 'Internal Server Error', code?: string) {
    super(500, message, false, code);
  }
}

export class ServiceUnavailableError extends AppError {
  constructor(message = 'Service temporarily unavailable', code?: string) {
    super(503, message, true, code);
  }
}
