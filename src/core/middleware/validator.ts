import { Request, Response, NextFunction } from 'express';
import { z, ZodError } from 'zod';
import { ValidationError, ValidationIssue } from '../errors/app-error';

export const validate = (schema: z.ZodTypeAny) => {
  return (req: Request, _res: Response, next: NextFunction): void => {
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
          new ValidationError(
            details.map((d) => d.message).join('; '),
            'VALIDATION_ERROR',
            details
          )
        );
        return;
      }
      next(error);
    }
  };
};
