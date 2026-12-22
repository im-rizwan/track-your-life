import { z } from 'zod';

// Common reusable schemas
export const emailSchema = z
  .string()
  .trim()
  .toLowerCase()
  .max(254, 'Email is too long')
  .email('Invalid email address');

export const passwordSchema = z
  .string()
  .min(8, 'Password must be at least 8 characters')
  // bcrypt silently ignores everything past 72 bytes, so reject longer input
  // instead of accepting passwords that differ only in ignored bytes. Measured
  // in bytes (not characters) because non-Latin characters use 2-4 bytes each.
  .refine((val) => Buffer.byteLength(val, 'utf8') <= 72, {
    message:
      'Password is too long (maximum 72 bytes; non-Latin characters count as 2-4 bytes each)',
  })
  .regex(/[A-Z]/, 'Password must contain at least one uppercase letter')
  .regex(/[a-z]/, 'Password must contain at least one lowercase letter')
  .regex(/[0-9]/, 'Password must contain at least one number')
  .regex(/[^A-Za-z0-9]/, 'Password must contain at least one special character');

// Age is optional on the profile. The minimum is 13 (owner decision, 16 Dec
// 2026; the PRD said 6). Only checked when a client sends an age: a stored
// age under 13 from before the change is left as it is, and saving other
// profile fields without an age never re-checks it.
export const MIN_AGE = 13;
export const MAX_AGE = 120;
export const ageSchema = z
  .number()
  .int('Age must be a whole number')
  .min(MIN_AGE, `Age must be between ${MIN_AGE} and ${MAX_AGE}`)
  .max(MAX_AGE, `Age must be between ${MIN_AGE} and ${MAX_AGE}`);

export const cuidSchema = z.string().cuid('Invalid ID format');

export const paginationSchema = z.object({
  page: z.coerce.number().int().min(1).default(1),
  limit: z.coerce.number().int().min(1).max(100).default(10),
});

// Helper function to create sanitized string with custom validations
export const createSanitizedString = (minLength = 1, maxLength = 255) => {
  return z
    .string()
    .trim()
    .min(minLength, `Must be at least ${minLength} character(s)`)
    .max(maxLength, `Must be at most ${maxLength} characters`)
    .transform((val) => val.replace(/\s+/g, ' ')); // Replace multiple spaces with single space
};

// A YYYY-MM-DD date that exists on the calendar, between 1900 and 2100.
// The format check alone let 2026-02-30 through (stored as 2 March) and sent
// 2026-13-01 to the database, which failed with a 500.
export const isCalendarDate = (value: string): boolean => {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value);
  if (!match) return false;
  const [year, month, day] = match.slice(1).map(Number);
  if (year < 1900 || year > 2100) return false;
  const date = new Date(Date.UTC(year, month - 1, day));
  return (
    date.getUTCFullYear() === year && date.getUTCMonth() === month - 1 && date.getUTCDate() === day
  );
};

export const calendarDateSchema = (name = 'Date') =>
  z
    .string()
    .regex(/^\d{4}-\d{2}-\d{2}$/, { message: `${name} must be in YYYY-MM-DD format`, abort: true })
    .refine(isCalendarDate, `${name} is not a real calendar date`);

// A date of birth: the same ages as ageSchema. One day of slack at the young
// end, for people whose own date is ahead of the server's.
export const birthDateSchema = calendarDateSchema('birthDate').refine((date) => {
  const youngest = new Date();
  youngest.setUTCFullYear(youngest.getUTCFullYear() - MIN_AGE);
  youngest.setUTCDate(youngest.getUTCDate() + 1);
  const oldest = new Date();
  oldest.setUTCFullYear(oldest.getUTCFullYear() - MAX_AGE - 1);
  return date <= youngest.toISOString().slice(0, 10) && date > oldest.toISOString().slice(0, 10);
}, `Age must be between ${MIN_AGE} and ${MAX_AGE}`);

// Date string for tracking logs: YYYY-MM-DD, must be ≤ today and ≥ 1 year ago.
//
// "Today" is computed from the server's UTC clock, but clients send their own
// local calendar date. For any timezone ahead of UTC (UTC+1 through UTC+14 —
// most of Europe, Asia, Australia, the Pacific), there's a window every day
// (up to 14 hours, e.g. Kiribati) where the user's real "today" is still "the
// future" from the server's UTC point of view. Since no timezone is ahead of
// UTC+14, allowing one extra day on the upper bound covers every real-world
// offset without needing per-user timezone context at the validation layer
// (the user's stored IANA timezone isn't available here — this schema runs
// before the request reaches a user-aware handler).
export const trackingDateSchema = calendarDateSchema().refine((date) => {
  const tomorrowUtc = new Date();
  tomorrowUtc.setUTCDate(tomorrowUtc.getUTCDate() + 1);
  const maxDate = tomorrowUtc.toISOString().split('T')[0];

  const oneYearAgo = new Date();
  oneYearAgo.setFullYear(oneYearAgo.getFullYear() - 1);
  const oneYearAgoStr = oneYearAgo.toISOString().split('T')[0];

  return date <= maxDate && date >= oneYearAgoStr;
}, 'Date must be between 1 year ago and today');

// The day a change to a routine starts on: like a log's day, or the day after.
// Someone who has already done today's changes it from tomorrow, which can be
// two days ahead of UTC for a time zone ahead of it.
export const changeDateSchema = calendarDateSchema().refine((date) => {
  const latest = new Date();
  latest.setUTCDate(latest.getUTCDate() + 2);
  const yearAgo = new Date();
  yearAgo.setUTCFullYear(yearAgo.getUTCFullYear() - 1);
  return date <= latest.toISOString().slice(0, 10) && date >= yearAgo.toISOString().slice(0, 10);
}, 'Date must be between 1 year ago and tomorrow');

// Date string for a task: YYYY-MM-DD, from 1 year ago up to 1 year ahead.
//
// A task is planned for a day, so unlike a log it can be in the future (the
// app's "Coming up" list and its day picker). The lower bound matches logs;
// the upper bound allows one extra day for time zones ahead of UTC, as
// trackingDateSchema does.
export const taskDateSchema = calendarDateSchema().refine((date) => {
  const yearAheadUtc = new Date();
  yearAheadUtc.setUTCFullYear(yearAheadUtc.getUTCFullYear() + 1);
  yearAheadUtc.setUTCDate(yearAheadUtc.getUTCDate() + 1);
  const maxDate = yearAheadUtc.toISOString().split('T')[0];

  const oneYearAgo = new Date();
  oneYearAgo.setFullYear(oneYearAgo.getFullYear() - 1);
  const oneYearAgoStr = oneYearAgo.toISOString().split('T')[0];

  return date <= maxDate && date >= oneYearAgoStr;
}, 'Date must be between 1 year ago and 1 year ahead');

// Pagination + date filter for tracking list endpoints
export const trackingPaginationSchema = z.object({
  page: z.coerce.number().int().min(1).default(1),
  limit: z.coerce.number().int().min(1).max(100).default(20),
  startDate: calendarDateSchema('startDate').optional(),
  endDate: calendarDateSchema('endDate').optional(),
});

// Display names: any Unicode letter or combining mark (Arabic, Urdu, accented
// Latin, ...), spaces, hyphens, apostrophes (straight and typographic), and
// zero-width non-joiner (used in Urdu/Persian names).
export const DISPLAY_NAME_PATTERN = /^[\p{L}\p{M}\s'’\-\u200C]+$/u;
