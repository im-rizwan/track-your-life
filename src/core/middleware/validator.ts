import { Request, Response, NextFunction } from 'express';
import { z, ZodError } from 'zod';
import { ValidationError, ValidationIssue } from '../errors/app-error';

// Postgres can't store the NUL character (\u0000) in text, so a string
// holding one used to reach the database and fail there with a 500.
// Walks the input with a stack instead of recursion, so very deeply nested
// JSON can't overflow the call stack here. Each entry links to its parent, and
// the path is only built for the string that holds a NUL.
type Visit = { value: unknown; key: string; parent: Visit | null };

const pathOf = (visit: Visit): string[] => {
  const path: string[] = [];
  for (let at: Visit | null = visit; at?.parent; at = at.parent) path.unshift(at.key);
  return path;
};

const findNulChar = (root: unknown): string[] | null => {
  const stack: Visit[] = [{ value: root, key: '', parent: null }];
  while (stack.length > 0) {
    const visit = stack.pop()!;
    const { value } = visit;
    if (typeof value === 'string') {
      if (value.includes('\u0000')) return pathOf(visit);
    } else if (value !== null && typeof value === 'object') {
      const entries = Object.entries(value);
      for (let i = entries.length - 1; i >= 0; i--) {
        stack.push({ value: entries[i][1], key: entries[i][0], parent: visit });
      }
    }
  }
  return null;
};

export const validate = (schema: z.ZodTypeAny) => {
  return (req: Request, _res: Response, next: NextFunction): void => {
    for (const location of ['body', 'query', 'params'] as const) {
      const path = findNulChar(req[location]);
      if (path) {
        const message = 'Text must not contain the NUL character (\\u0000)';
        next(
          new ValidationError(message, 'VALIDATION_ERROR', [
            { location, path: path.join('.'), message },
          ])
        );
        return;
      }
    }
    try {
      const parsed = schema.parse({
        body: req.body,
        query: req.query,
        params: req.params,
      }) as { body?: unknown; query?: unknown; params?: unknown };

      // Apply Zod transforms (trim, toLowerCase, etc.) back to request body
      // Note: req.query and req.params are read-only getters in Express 5,
      // so we only apply transforms to req.body where it matters most
      // (email normalization, string trimming, etc.)
      if (parsed.body) req.body = parsed.body;

      next();
    } catch (error) {
      if (error instanceof ZodError) {
        // Keep each issue's field path so a client can show the message under
        // the field it belongs to. The joined message stays for older clients.
        const details: ValidationIssue[] = error.issues.map((issue) => {
          const [location, ...rest] = issue.path.map(String);
          return {
            location: (location as ValidationIssue['location']) ?? 'body',
            path: rest.join('.'),
            message: issue.message,
          };
        });

        next(
          new ValidationError(details.map((d) => d.message).join('; '), 'VALIDATION_ERROR', details)
        );
        return;
      }
      next(error);
    }
  };
};
