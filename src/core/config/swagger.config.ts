import swaggerJsdoc from 'swagger-jsdoc';
import { config } from './env.config';

const swaggerDefinition = {
  openapi: '3.0.0',
  info: {
    title: 'Muhasabah API',
    version: '1.0.0',
    description: [
      'REST API for the Muhasabah app.',
      '',
      '**Auth lifetimes:** access token 15 minutes; refresh token 7 days (rotated on every refresh; there is no "remember me" option). Email codes (verification, password reset, account deletion, email change) are valid for 10 minutes; there is no server-side resend cooldown.',
      '',
      '**Rate limits (per 15 minutes).** Strict limits are counted per email address (before sign-in) or per account (after sign-in), so people sharing a network do not block each other: 10 code attempts per email, 5 code emails per email address, 5 wrong current-password attempts per account (change password / delete account). Looser per-network ceilings apply on top (100 failed sign-ins, 30 sign-ups). Overall, each signed-in account may make 600 requests from any network, and each network may make 1,500 requests without sign-in. Exceeding a limit returns HTTP 429 with `error.code = RATE_LIMITED` and a `RateLimit-Reset` header.',
      '',
      '**Wrong passwords at sign-in:** after 5 wrong passwords on an account within 15 minutes, sign-in is refused with `PASSWORD_RESET_REQUIRED` (even for the correct password) and a reset code is emailed automatically (at most once per 10 minutes). The user verifies the code (`POST /auth/verify-reset-otp`) and sets a new password (`POST /auth/reset-password`), which signs them in and clears the counter. Unknown emails behave identically.',
      '',
      '**Safe retries:** any signed-in POST can carry an `Idempotency-Key` header (1-255 characters, for example a UUID made when the entry is first saved on the phone). The first response is kept for 24 hours under that key; a retry with the same key and body gets it back with `Idempotent-Replayed: true` and nothing is saved twice. The same key with a different body gets 422 `IDEMPOTENCY_KEY_REUSED`; a retry while the first request is still running gets 409 `IDEMPOTENCY_REQUEST_IN_PROGRESS`. Responses of 500 and above are not kept, so those can be retried with the same key.',
      '',
      '**Passwords:** 8-72 bytes (non-Latin characters take 2-4 bytes each), with an uppercase letter, a lowercase letter, a digit and a special character. Spaces and Unicode are allowed.',
    ].join('\n'),
    contact: {
      name: 'Muhasabah API Support',
    },
    license: {
      name: 'MIT',
      url: 'https://opensource.org/licenses/MIT',
    },
  },
  servers: [
    {
      url: config.isDevelopment
        ? `http://localhost:${config.port}/api`
        : 'https://your-production-domain.com/api',
      description: config.isDevelopment ? 'Development server' : 'Production server',
    },
    {
      url: 'https://track-your-life.onrender.com/api',
    },
  ],
  components: {
    parameters: {
      IdempotencyKey: {
        in: 'header',
        name: 'Idempotency-Key',
        required: false,
        description:
          'Makes a retried POST safe: the same key and body within 24 hours returns the first response instead of saving again. See Safe retries above.',
        schema: { type: 'string', minLength: 1, maxLength: 255 },
        example: '3f1c9a52-6a8e-4c4e-9a0e-1d2b7f6c8e41',
      },
      IncludeArchived: {
        in: 'query',
        name: 'includeArchived',
        required: false,
        description:
          'Set to true to list your archived items too (archivedAt is set on them). Archived items are left out by default.',
        schema: { type: 'string', enum: ['true', 'false'], default: 'false' },
      },
    },
    securitySchemes: {
      BearerAuth: {
        type: 'http',
        scheme: 'bearer',
        bearerFormat: 'JWT',
        description: 'Enter your JWT token in the format: Bearer <token>',
      },
    },
    schemas: {
      Error: {
        type: 'object',
        properties: {
          success: {
            type: 'boolean',
            example: false,
          },
          error: {
            type: 'object',
            properties: {
              code: {
                type: 'string',
                example: 'VALIDATION_ERROR',
              },
              message: {
                type: 'string',
                example: 'Validation failed',
              },
              details: {
                type: 'array',
                description:
                  'Only on request validation errors (code VALIDATION_ERROR, HTTP 422): one entry per invalid field, so each message can be shown under its field.',
                items: {
                  type: 'object',
                  properties: {
                    location: {
                      type: 'string',
                      enum: ['body', 'query', 'params'],
                      example: 'body',
                    },
                    path: {
                      type: 'string',
                      description:
                        'Dot path of the field inside location; empty for the whole object',
                      example: 'manualTimes.fajr',
                    },
                    message: {
                      type: 'string',
                      example: 'Time must be in HH:mm format',
                    },
                  },
                },
              },
            },
          },
        },
      },
      SuccessResponse: {
        type: 'object',
        properties: {
          success: {
            type: 'boolean',
            example: true,
          },
          data: {
            type: 'object',
          },
          message: {
            type: 'string',
          },
        },
      },
      Password: {
        type: 'string',
        format: 'password',
        minLength: 8,
        maxLength: 72,
        pattern: '^(?=.*[a-z])(?=.*[A-Z])(?=.*[0-9])(?=.*[^A-Za-z0-9]).{8,72}$',
        example: 'Secur3Pass!',
        description:
          '8 to 72 bytes (the server counts bytes, so non-Latin characters count as 2-4 each), containing at least one lowercase letter, one uppercase letter, one digit and one special character (any character that is not a letter or digit; spaces and Unicode are allowed).',
      },
      User: {
        type: 'object',
        description: 'The signed-in user as returned by the API (never includes the password).',
        properties: {
          id: { type: 'string', example: 'clxxx123456789' },
          email: { type: 'string', format: 'email', example: 'user@example.com' },
          isEmailVerified: { type: 'boolean', example: true },
          isOnboarded: {
            type: 'boolean',
            description: 'True once onboarding has been completed',
            example: false,
          },
          displayName: { type: 'string', nullable: true, example: "Ā'ishah" },
          age: {
            type: 'integer',
            nullable: true,
            description:
              'Optional. New values must be 13 or older; an account saved before that rule may still hold a lower age.',
            example: 25,
          },
          birthDate: {
            type: 'string',
            format: 'date-time',
            nullable: true,
            description:
              'Midnight UTC of the date of birth. Asked for only when someone turns on "The time ahead"',
          },
          timeAhead: {
            type: 'boolean',
            description: 'The person turned on "The time ahead" (off by default)',
            example: false,
          },
          city: { type: 'string', nullable: true, example: 'London' },
          country: { type: 'string', nullable: true, example: 'United Kingdom' },
          latitude: { type: 'number', nullable: true, example: 51.5074 },
          longitude: { type: 'number', nullable: true, example: -0.1278 },
          timezone: {
            type: 'string',
            nullable: true,
            description: 'IANA timezone, derived from the coordinates',
            example: 'Europe/London',
          },
          isActive: { type: 'boolean', example: true },
          lastLoginAt: { type: 'string', format: 'date-time', nullable: true },
          createdAt: {
            type: 'string',
            format: 'date-time',
            description:
              'When the account was created. Use it as the account start date, for example to mark days before the person joined.',
          },
          updatedAt: { type: 'string', format: 'date-time' },
        },
      },
      Tokens: {
        type: 'object',
        properties: {
          accessToken: {
            type: 'string',
            example: 'eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...',
          },
          refreshToken: {
            type: 'string',
            example: 'eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...',
          },
        },
      },
      AuthResponse: {
        type: 'object',
        properties: {
          user: {
            $ref: '#/components/schemas/User',
          },
          tokens: {
            $ref: '#/components/schemas/Tokens',
          },
        },
      },
      CustomizationItem: {
        type: 'object',
        properties: {
          id: { type: 'string', example: 'clxxx123456789' },
          name: { type: 'string', example: 'Masjid' },
          isDefault: { type: 'boolean', example: true },
          isActive: { type: 'boolean', example: true },
          userId: { type: 'string', nullable: true },
          archivedAt: {
            type: 'string',
            format: 'date-time',
            nullable: true,
            description:
              'When you archived the item; null if it is not archived. Archived items keep their logs but new logs cannot use them',
          },
          usageCount: {
            type: 'integer',
            example: 14,
            description: 'How many of your logs use this item (list responses only)',
          },
          createdAt: { type: 'string', format: 'date-time' },
          updatedAt: { type: 'string', format: 'date-time' },
        },
      },
      RoutineStep: {
        type: 'object',
        required: ['id', 'name', 'count'],
        properties: {
          id: { type: 'string', description: 'Made by the client; unique within the list' },
          name: { type: 'string', maxLength: 80 },
          count: { type: 'integer', minimum: 1 },
          refId: {
            type: 'string',
            nullable: true,
            description: 'The dhikr type it stands for; null when it is only words',
          },
        },
      },
      RoutineSpan: {
        type: 'object',
        description:
          'What a routine item asks for between two dates, both included. endDate null means still going. A span whose endDate is before its startDate covers no day: it remembers the size of an item paused on the day it began.',
        required: ['startDate', 'endDate', 'unit', 'target', 'days', 'prayers', 'steps'],
        properties: {
          startDate: { type: 'string', format: 'date' },
          endDate: { type: 'string', format: 'date', nullable: true },
          unit: { $ref: '#/components/schemas/RoutineUnit' },
          target: { type: 'integer', minimum: 1 },
          days: {
            type: 'array',
            description: 'Days of the week, 0 (Sunday) to 6 (Saturday)',
            items: { type: 'integer', minimum: 0, maximum: 6 },
          },
          prayers: {
            type: 'array',
            items: { type: 'string', enum: ['FAJR', 'ZUHR', 'ASR', 'MAGHRIB', 'ISHA'] },
          },
          steps: { type: 'array', items: { $ref: '#/components/schemas/RoutineStep' } },
        },
      },
      RoutineUnit: {
        type: 'string',
        enum: ['PRAYERS', 'VERSES', 'PAGES', 'MINUTES', 'COUNT', 'RAKAHS', 'STEPS', 'TIMES'],
      },
      RoutineKind: {
        type: 'string',
        enum: [
          'PRAYERS',
          'QURAN',
          'DHIKR',
          'OTHER_PRAYER',
          'FASTING',
          'CHARITY',
          'STUDY',
          'MOVEMENT',
          'CUSTOM',
        ],
      },
      RoutineItem: {
        type: 'object',
        required: [
          'id',
          'kind',
          'name',
          'refId',
          'part',
          'sortOrder',
          'archivedAt',
          'createdAt',
          'spans',
        ],
        properties: {
          id: { type: 'string' },
          kind: { $ref: '#/components/schemas/RoutineKind' },
          name: { type: 'string' },
          refId: {
            type: 'string',
            nullable: true,
            description:
              'The list item it stands for (a dhikr, fasting, charity or other-prayer type, a study subject or a fitness activity); null means any',
          },
          part: { type: 'string', enum: ['MORNING', 'DAY', 'EVENING', 'ANY'] },
          sortOrder: { type: 'integer' },
          archivedAt: { type: 'string', format: 'date-time', nullable: true },
          createdAt: { type: 'string', format: 'date-time' },
          spans: {
            type: 'array',
            description: 'Oldest first; never overlapping',
            items: { $ref: '#/components/schemas/RoutineSpan' },
          },
        },
      },
      RoutineEntry: {
        type: 'object',
        required: ['itemId', 'date', 'amount', 'unit', 'steps'],
        properties: {
          itemId: { type: 'string' },
          date: { type: 'string', format: 'date' },
          amount: { type: 'integer', minimum: 0 },
          unit: {
            allOf: [{ $ref: '#/components/schemas/RoutineUnit' }],
            description:
              "What the amount is in: the item's unit when it was ticked. It counts only on days in the same unit.",
          },
          steps: {
            type: 'array',
            description: 'Ids of the steps ticked',
            items: { type: 'string' },
          },
        },
      },
      GoalStep: {
        type: 'object',
        required: ['id', 'title'],
        properties: {
          id: { type: 'string', description: 'Made by the client; unique within the goal' },
          title: { type: 'string', maxLength: 120 },
          doneOn: {
            type: 'string',
            format: 'date',
            nullable: true,
            description: 'Left out of a change, a milestone keeps the day it has',
          },
        },
      },
      Goal: {
        type: 'object',
        required: [
          'id',
          'kind',
          'title',
          'itemId',
          'unit',
          'target',
          'startDate',
          'endDate',
          'endedOn',
          'steps',
          'createdAt',
          'value',
          'reachedOn',
          'milestones',
        ],
        properties: {
          id: { type: 'string' },
          kind: {
            type: 'string',
            enum: ['KEEP', 'REACH', 'STEPS'],
            description:
              "KEEP: keep a routine item on target days. REACH: a total in the item's unit. STEPS: the person's own milestones.",
          },
          title: { type: 'string' },
          itemId: { type: 'string', nullable: true },
          unit: {
            nullable: true,
            allOf: [{ $ref: '#/components/schemas/RoutineUnit' }],
            description: 'REACH only',
          },
          target: { type: 'integer' },
          startDate: { type: 'string', format: 'date' },
          endDate: { type: 'string', format: 'date', nullable: true },
          endedOn: {
            type: 'string',
            format: 'date',
            nullable: true,
            description: 'The day it was let go; null while it stands',
          },
          steps: { type: 'array', items: { $ref: '#/components/schemas/GoalStep' } },
          createdAt: { type: 'string', format: 'date-time' },
          value: { type: 'integer', description: 'How far it has come, from what was logged' },
          reachedOn: { type: 'string', format: 'date', nullable: true },
          milestones: {
            type: 'array',
            items: {
              type: 'object',
              required: ['at', 'title', 'reachedOn'],
              properties: {
                at: { type: 'integer' },
                title: { type: 'string', nullable: true },
                reachedOn: { type: 'string', format: 'date', nullable: true },
              },
            },
          },
        },
      },
      PaginatedResponse: {
        type: 'object',
        properties: {
          success: { type: 'boolean', example: true },
          data: {
            type: 'object',
            properties: {
              items: { type: 'array', items: { type: 'object' } },
              total: { type: 'integer', example: 50 },
              page: { type: 'integer', example: 1 },
              totalPages: { type: 'integer', example: 3 },
              limit: { type: 'integer', example: 20 },
            },
          },
          message: { type: 'string' },
        },
      },
    },
  },
  tags: [
    { name: 'Authentication', description: 'User authentication and authorization endpoints' },
    { name: 'Users', description: 'User profile and account management (protected)' },
    { name: 'Health', description: 'Health check endpoints' },
    { name: 'Prayer Times', description: 'Prayer times configuration and retrieval' },
    { name: 'Reference', description: 'System reference data (read-only lookups)' },
    {
      name: 'Customization - Prayer Locations',
      description: 'Manage prayer location options (system defaults + custom)',
    },
    {
      name: 'Customization - Other Prayer Types',
      description: 'Manage other prayer type options (system defaults + custom)',
    },
    {
      name: 'Customization - Dhikr Types',
      description: 'Manage dhikr type options (system defaults + custom)',
    },
    {
      name: 'Customization - Fasting Types',
      description: 'Manage fasting type options (system defaults + custom)',
    },
    {
      name: 'Customization - Charity Types',
      description: 'Manage charity type options (system defaults + custom)',
    },
    {
      name: 'Customization - Islamic Study Subjects',
      description: 'Manage Islamic study subject options (system defaults + custom)',
    },
    {
      name: 'Customization - Study Modes',
      description: 'Manage study mode options (system defaults + custom)',
    },
    {
      name: 'Customization - Fitness Activities',
      description: 'Manage fitness activity options (system defaults + custom)',
    },
    {
      name: 'Customization - Nutrition Foods',
      description: 'Manage nutrition food options (system defaults + custom)',
    },
    {
      name: 'Customization - Fitrah Practices',
      description: 'Manage fitrah practice options (system defaults + custom)',
    },
    { name: 'Customization - Skills', description: 'Manage user-owned skills and their topics' },
    { name: 'Customization - Intentions', description: 'Manage user-owned intentions' },
    {
      name: 'Tracking - Daily Prayers',
      description: 'Log and manage daily obligatory prayer records',
    },
    {
      name: 'Tracking - Other Prayers',
      description: 'Log and manage voluntary/sunnah prayer records',
    },
    { name: 'Tracking - Quran', description: 'Log and manage Quran reading/memorization records' },
    { name: 'Tracking - Dhikr', description: 'Log and manage dhikr (remembrance) records' },
    { name: 'Tracking - Fasting', description: 'Log and manage fasting records' },
    { name: 'Tracking - Charity', description: 'Log and manage charity/sadaqah records' },
    {
      name: 'Tracking - Islamic Study',
      description: 'Log and manage Islamic study session records',
    },
    {
      name: 'Tracking - Skill Progress',
      description: 'Log and manage skill learning progress records',
    },
    { name: 'Tracking - Fitness', description: 'Log and manage fitness/exercise records' },
    { name: 'Tracking - Nutrition', description: 'Log and manage nutrition/food intake records' },
    { name: 'Tracking - Sleep', description: 'Log and manage sleep records' },
    {
      name: 'Tracking - Fitrah Practices',
      description: 'Log and manage fitrah (natural hygiene) practice records',
    },
    { name: 'Tracking - Tasks', description: 'Log and manage daily task records' },
    { name: 'Tracking - Intentions', description: 'Log and manage intention tracking records' },
    {
      name: 'Routine',
      description: 'What someone chose to do regularly, the days they ticked, and their goals',
    },
    {
      name: 'Tracking - Summary',
      description: 'Everything logged on one day, across all tracking lists',
    },
  ],
};

const options = {
  definition: swaggerDefinition,
  // Throw on a doc comment whose YAML doesn't parse, instead of printing a
  // warning and leaving that route out of the spec.
  failOnErrors: true,
  apis: ['./src/modules/**/*.routes.ts', './src/modules/**/*.routes.js'],
};

export const swaggerSpec = swaggerJsdoc(options);
