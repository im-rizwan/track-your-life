import { z } from 'zod';

export const sessionIdParamSchema = z.object({
  params: z.object({
    id: z.string().min(1).max(64),
  }),
});
