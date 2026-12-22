import { Router } from 'express';
import { TrackingController } from './tracking.controller';
import { authenticate } from '../../core/middleware/auth.middleware';
import { validate } from '../../core/middleware/validator';
import { z } from 'zod';
import { cuidSchema } from '../../core/utils/common-schemas';
import {
  createDailyPrayerSchema,
  updateDailyPrayerSchema,
  listDailyPrayerSchema,
} from './dto/daily-prayer.dto';
import {
  createOtherPrayerSchema,
  updateOtherPrayerSchema,
  listOtherPrayerSchema,
} from './dto/other-prayer.dto';
import {
  createQuranLogSchema,
  updateQuranLogSchema,
  listQuranLogSchema,
} from './dto/quran-log.dto';
import {
  createDhikrLogSchema,
  updateDhikrLogSchema,
  listDhikrLogSchema,
} from './dto/dhikr-log.dto';
import {
  createFastingLogSchema,
  updateFastingLogSchema,
  listFastingLogSchema,
} from './dto/fasting-log.dto';
import {
  createCharityLogSchema,
  updateCharityLogSchema,
  listCharityLogSchema,
} from './dto/charity-log.dto';
import {
  createIslamicStudyLogSchema,
  updateIslamicStudyLogSchema,
  listIslamicStudyLogSchema,
} from './dto/islamic-study-log.dto';
import {
  createSkillProgressLogSchema,
  updateSkillProgressLogSchema,
  listSkillProgressLogSchema,
} from './dto/skill-progress-log.dto';
import {
  createFitnessLogSchema,
  updateFitnessLogSchema,
  listFitnessLogSchema,
} from './dto/fitness-log.dto';
import {
  createNutritionLogSchema,
  updateNutritionLogSchema,
  listNutritionLogSchema,
} from './dto/nutrition-log.dto';
import {
  createSleepLogSchema,
  updateSleepLogSchema,
  listSleepLogSchema,
} from './dto/sleep-log.dto';
import {
  createFitrahPracticeLogSchema,
  updateFitrahPracticeLogSchema,
  listFitrahPracticeLogSchema,
} from './dto/fitrah-practice-log.dto';
import { createTaskSchema, updateTaskSchema, listTaskSchema } from './dto/task.dto';
import {
  createIntentionLogSchema,
  updateIntentionLogSchema,
  listIntentionLogSchema,
} from './dto/intention-log.dto';
import { daySummarySchema, daysSummarySchema, rangeInsightsSchema } from './dto/day-summary.dto';

const router = Router();
const controller = new TrackingController();

const idParamSchema = z.object({ params: z.object({ id: cuidSchema }) });

// ─── Day summary ───────────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/summary:
 *   get:
 *     tags: [Tracking - Summary]
 *     summary: Everything logged on one day
 *     description: >-
 *       Returns every log for the given day from all 14 tracking lists in one
 *       call, each list in the same shape as its own GET item, oldest first.
 *       intentions holds every intention hold whose range covers the day, as
 *       the intentions list filter does. Lists are not paginated.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: date
 *         required: true
 *         schema: { type: string, format: date, example: '2026-12-15' }
 *     responses:
 *       200:
 *         description: Day summary retrieved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: object
 *                   properties:
 *                     date: { type: string, format: date }
 *                     dailyPrayers: { type: array, items: { type: object } }
 *                     otherPrayers: { type: array, items: { type: object } }
 *                     quran: { type: array, items: { type: object } }
 *                     dhikr: { type: array, items: { type: object } }
 *                     fasting: { type: array, items: { type: object } }
 *                     charity: { type: array, items: { type: object } }
 *                     islamicStudy: { type: array, items: { type: object } }
 *                     skills: { type: array, items: { type: object } }
 *                     fitness: { type: array, items: { type: object } }
 *                     nutrition: { type: array, items: { type: object } }
 *                     sleep: { type: array, items: { type: object } }
 *                     fitrahPractices: { type: array, items: { type: object } }
 *                     tasks: { type: array, items: { type: object } }
 *                     intentions: { type: array, items: { type: object } }
 *                     routine:
 *                       type: array
 *                       description: What was ticked in the routine that day.
 *                       items: { $ref: '#/components/schemas/RoutineEntry' }
 *       401: { description: Unauthorized }
 *       422: { description: Missing or invalid date }
 */
router.get('/summary', authenticate, validate(daySummarySchema), controller.getDaySummary);

/**
 * @openapi
 * /v1/tracking/summary/days:
 *   get:
 *     tags: [Tracking - Summary]
 *     summary: Entry counts per day over a range
 *     description: >-
 *       For the Rhythm week, month and year views. Returns, for each day in the
 *       range that has at least one entry, how many entries each area has.
 *       Days with no entries are left out. The range can be at most 366 days.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: startDate
 *         required: true
 *         schema: { type: string, format: date, example: '2026-12-01' }
 *       - in: query
 *         name: endDate
 *         required: true
 *         schema: { type: string, format: date, example: '2026-12-31' }
 *     responses:
 *       200:
 *         description: Days summary retrieved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: object
 *                   properties:
 *                     startDate: { type: string, format: date }
 *                     endDate: { type: string, format: date }
 *                     days:
 *                       type: array
 *                       items:
 *                         type: object
 *                         properties:
 *                           date: { type: string, format: date }
 *                           total: { type: integer, example: 7 }
 *                           counts:
 *                             type: object
 *                             description: >-
 *                               Entries per area that day. Keys are dailyPrayers,
 *                               otherPrayers, quran, dhikr, fasting, charity,
 *                               islamicStudy, skills, fitness, nutrition, sleep,
 *                               fitrahPractices, tasks and routine (things ticked in the
 *                               routine); areas with none are left out.
 *                             additionalProperties: { type: integer }
 *       401: { description: Unauthorized }
 *       422: { description: Missing or invalid dates, endDate before startDate, or more than 366 days }
 */
router.get('/summary/days', authenticate, validate(daysSummarySchema), controller.getDaysSummary);

/**
 * @openapi
 * /v1/tracking/summary/first-day:
 *   get:
 *     tags: [Tracking - Summary]
 *     summary: The earliest day with an entry
 *     description: How far back the Rhythm views can go; null before anything is logged.
 *     security: [{ BearerAuth: [] }]
 *     responses:
 *       200:
 *         description: First day retrieved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: object
 *                   required: [date]
 *                   properties:
 *                     date: { type: string, format: date, nullable: true }
 *       401: { description: Unauthorized }
 */
router.get('/summary/first-day', authenticate, controller.getFirstDay);

/**
 * @openapi
 * /v1/tracking/summary/insights:
 *   get:
 *     tags: [Tracking - Summary]
 *     summary: Calendars and report totals over a range
 *     description: >-
 *       Everything the Rhythm calendars and reports show for a range, in one
 *       call. Only what was logged is counted. A daily prayer logged as MISSED
 *       is never counted, and Jumu'ah fills the Zuhr slot. A task counts only
 *       once it is done (COMPLETED), on its own date. Daily prayers count
 *       one per day and slot: where older data holds two rows in one slot
 *       (a Friday's Zuhr and Jumu'ah, or two Fajr rows), the one changed
 *       last that isn't MISSED is counted. Health is sleep,
 *       movement (fitness logged in minutes), food and fitrah. days lists only
 *       days with something counted or a routine item planned, oldest first; lists are largest first.
 *       skills holds every skill not archived that existed by the end of the
 *       range (made by then or with an entry dated by then), and any skill,
 *       archived or not, with entries in the range. intentions holds every hold whose range overlaps
 *       it, as the intentions list filter does. The range can be at most 366 days.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: startDate
 *         required: true
 *         schema: { type: string, format: date, example: '2026-12-01' }
 *       - in: query
 *         name: endDate
 *         required: true
 *         schema: { type: string, format: date, example: '2026-12-31' }
 *       - in: query
 *         name: today
 *         required: false
 *         description: >-
 *           The person's own date. A routine item's day still under way counts as
 *           planned only once it is kept. Left out, every day in the range counts.
 *         schema: { type: string, format: date, example: '2026-12-22' }
 *     responses:
 *       200:
 *         description: Range insights retrieved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: object
 *                   required: [startDate, endDate, days, prayers, quran, dhikr, fasting, charity, study, skills, health, tasks, routine, intentions]
 *                   properties:
 *                     startDate: { type: string, format: date }
 *                     endDate: { type: string, format: date }
 *                     days:
 *                       type: array
 *                       items:
 *                         type: object
 *                         required: [date, areas, prayers, quranVerses, tasksDone, routinePlanned, routineKept]
 *                         properties:
 *                           date: { type: string, format: date }
 *                           areas:
 *                             type: array
 *                             description: The areas with something counted that day.
 *                             items: { type: string, enum: [prayer, quran, dhikr, fasting, charity, study, skills, health, tasks] }
 *                           prayers: { type: integer, description: 'How many of the five daily prayers were logged (0 to 5)' }
 *                           quranVerses: { type: integer }
 *                           tasksDone: { type: integer }
 *                           routinePlanned: { type: integer, description: Routine items planned that day }
 *                           routineKept: { type: integer, description: 'Of those, how many were kept' }
 *                     prayers:
 *                       type: object
 *                       required: [logged, days, byPrayer, byStatus, byLocation, byRating, other]
 *                       properties:
 *                         logged: { type: integer, description: 'Daily prayers logged (not MISSED), one per day and slot' }
 *                         days: { type: integer, description: Days with a daily prayer logged }
 *                         byPrayer:
 *                           type: array
 *                           description: Days each of the five was logged, Fajr to Isha.
 *                           items:
 *                             type: object
 *                             required: [name, days]
 *                             properties:
 *                               name: { type: string, enum: [FAJR, ZUHR, ASR, MAGHRIB, ISHA] }
 *                               days: { type: integer }
 *                         byStatus:
 *                           type: array
 *                           items:
 *                             type: object
 *                             required: [name, label, count]
 *                             properties:
 *                               name: { type: string, example: PRAYED_ON_TIME }
 *                               label: { type: string }
 *                               count: { type: integer }
 *                         byLocation:
 *                           type: array
 *                           items:
 *                             type: object
 *                             required: [id, name, isDefault, count]
 *                             properties:
 *                               id: { type: string }
 *                               name: { type: string }
 *                               isDefault: { type: boolean }
 *                               count: { type: integer }
 *                         byRating:
 *                           type: array
 *                           description: Prayers by focus rating, 5 first; ratings with none are left out.
 *                           items:
 *                             type: object
 *                             required: [rating, count]
 *                             properties:
 *                               rating: { type: integer, minimum: 1, maximum: 5 }
 *                               count: { type: integer }
 *                         other: { type: array, items: { type: object, required: [id, name, isDefault, count, days], properties: { id: { type: string }, name: { type: string }, isDefault: { type: boolean }, count: { type: integer }, days: { type: integer } } } }
 *                     quran:
 *                       type: object
 *                       required: [verses, days, byActivity, bySurah]
 *                       properties:
 *                         verses: { type: integer }
 *                         days: { type: integer }
 *                         byActivity:
 *                           type: array
 *                           items:
 *                             type: object
 *                             required: [name, label, verses]
 *                             properties:
 *                               name: { type: string, example: RECITATION }
 *                               label: { type: string }
 *                               verses: { type: integer }
 *                         bySurah:
 *                           type: array
 *                           items:
 *                             type: object
 *                             required: [surahNumber, surahName, verses]
 *                             properties:
 *                               surahNumber: { type: integer }
 *                               surahName: { type: string }
 *                               verses: { type: integer }
 *                     dhikr:
 *                       type: object
 *                       required: [count, days, byType]
 *                       properties:
 *                         count: { type: integer }
 *                         days: { type: integer }
 *                         byType: { type: array, items: { type: object, required: [id, name, count], properties: { id: { type: string }, name: { type: string }, count: { type: integer } } } }
 *                     fasting:
 *                       type: object
 *                       required: [count, byType]
 *                       properties:
 *                         count: { type: integer }
 *                         byType: { type: array, items: { type: object, required: [id, name, count], properties: { id: { type: string }, name: { type: string }, count: { type: integer } } } }
 *                     charity:
 *                       type: object
 *                       required: [count, byType]
 *                       properties:
 *                         count: { type: integer }
 *                         byType: { type: array, items: { type: object, required: [id, name, count], properties: { id: { type: string }, name: { type: string }, count: { type: integer } } } }
 *                     study:
 *                       type: object
 *                       required: [minutes, sessions, days, bySubject]
 *                       properties:
 *                         minutes: { type: integer }
 *                         sessions: { type: integer }
 *                         days: { type: integer }
 *                         bySubject: { type: array, items: { type: object, required: [id, name, minutes], properties: { id: { type: string }, name: { type: string }, minutes: { type: integer } } } }
 *                     skills:
 *                       type: array
 *                       items:
 *                         type: object
 *                         required: [id, name, archived, progressBefore, firstProgress, lastProgress, entries, topicsCovered, topicsTotal]
 *                         properties:
 *                           id: { type: string }
 *                           name: { type: string }
 *                           archived: { type: boolean, description: The skill is archived (listed only for its entries in the range) }
 *                           progressBefore: { type: integer, nullable: true, description: The last entry before the range }
 *                           firstProgress: { type: integer, nullable: true }
 *                           lastProgress: { type: integer, nullable: true }
 *                           entries: { type: integer }
 *                           topicsCovered: { type: integer }
 *                           topicsTotal: { type: integer }
 *                     health:
 *                       type: object
 *                       required: [days, sleep, movement, foods, fitrah]
 *                       properties:
 *                         days: { type: integer }
 *                         sleep:
 *                           type: object
 *                           required: [nights, typicalMinutes, byQuality]
 *                           properties:
 *                             nights: { type: integer }
 *                             typicalMinutes: { type: integer, nullable: true, description: The median night }
 *                             byQuality:
 *                               type: array
 *                               items:
 *                                 type: object
 *                                 required: [quality, nights]
 *                                 properties:
 *                                   quality: { type: integer, minimum: 1, maximum: 5 }
 *                                   nights: { type: integer }
 *                         movement:
 *                           type: object
 *                           required: [minutes, days, byActivity]
 *                           properties:
 *                             minutes: { type: integer }
 *                             days: { type: integer }
 *                             byActivity: { type: array, items: { type: object, required: [id, name, minutes], properties: { id: { type: string }, name: { type: string }, minutes: { type: integer } } } }
 *                         foods: { type: array, items: { type: object, required: [id, name, isDefault, days], properties: { id: { type: string }, name: { type: string }, isDefault: { type: boolean }, days: { type: integer } } } }
 *                         fitrah: { type: array, items: { type: object, required: [id, name, isDefault, days], properties: { id: { type: string }, name: { type: string }, isDefault: { type: boolean }, days: { type: integer } } } }
 *                     tasks:
 *                       type: object
 *                       required: [done]
 *                       properties:
 *                         done: { type: integer }
 *                     routine:
 *                       type: object
 *                       description: What was kept beside what was planned, for the items the person chose.
 *                       required: [planned, kept, items]
 *                       properties:
 *                         planned: { type: integer }
 *                         kept: { type: integer }
 *                         items:
 *                           type: array
 *                           description: Items with a day planned or anything done in the range, in the routine's order.
 *                           items:
 *                             type: object
 *                             required: [id, name, kind, unit, planned, kept, amount, keptDays, partDays]
 *                             properties:
 *                               id: { type: string }
 *                               name: { type: string }
 *                               kind: { $ref: '#/components/schemas/RoutineKind' }
 *                               unit: { $ref: '#/components/schemas/RoutineUnit' }
 *                               planned: { type: integer }
 *                               kept: { type: integer, description: Planned days that were kept }
 *                               amount: { type: integer, description: 'Everything done in the range, logs elsewhere included' }
 *                               keptDays: { type: array, items: { type: string, format: date }, description: 'Every day kept, planned or not' }
 *                               partDays: { type: array, items: { type: string, format: date }, description: Days begun but not all the way }
 *                     intentions:
 *                       type: array
 *                       items:
 *                         type: object
 *                         required: [id, intentionId, name, startDate, endDate, date, tasksDone]
 *                         properties:
 *                           id: { type: string }
 *                           intentionId: { type: string }
 *                           name: { type: string }
 *                           startDate: { type: string, format: date, nullable: true }
 *                           endDate: { type: string, format: date, nullable: true }
 *                           date: { type: string, format: date }
 *                           tasksDone: { type: integer, description: "Tasks done for this intention within this hold's own dates, inside the range" }
 *       401:
 *         description: Unauthorized
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 *       422:
 *         description: Missing or invalid dates, endDate before startDate, or more than 366 days (VALIDATION_ERROR with details)
 *         content:
 *           application/json:
 *             schema:
 *               $ref: '#/components/schemas/Error'
 */
router.get(
  '/summary/insights',
  authenticate,
  validate(rangeInsightsSchema),
  controller.getRangeInsights
);

// ─── Daily Prayers ─────────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/prayers/daily:
 *   get:
 *     tags: [Tracking - Daily Prayers]
 *     summary: List daily prayer logs
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of daily prayer logs }
 *       401: { description: Unauthorized }
 */
router.get(
  '/prayers/daily',
  authenticate,
  validate(listDailyPrayerSchema),
  controller.listDailyPrayers
);

/**
 * @openapi
 * /v1/tracking/prayers/daily:
 *   post:
 *     tags: [Tracking - Daily Prayers]
 *     summary: Log a daily prayer
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [prayerName, prayerStatusId, date]
 *             properties:
 *               prayerName:
 *                 type: string
 *                 enum: [FAJR, ZUHR, ASR, MAGHRIB, ISHA, JUMMAH]
 *               prayerStatusId: { type: string }
 *               prayerLocationId: { type: string }
 *               khushuRating: { type: integer, minimum: 1, maximum: 5 }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: "Invalid FK IDs, or Jumu'ah on a day that isn't a Friday (code JUMMAH_NOT_FRIDAY)" }
 *       401: { description: Unauthorized }
 *       409: { description: "This prayer is already logged for this date (code PRAYER_ALREADY_LOGGED); update the existing log instead. Zuhr and Jumu'ah count as one prayer on a Friday" }
 *       422: { description: "Validation error, or the log uses an item you archived (code ITEM_ARCHIVED, details.field and details.id); unarchive it first" }
 */
router.post(
  '/prayers/daily',
  authenticate,
  validate(createDailyPrayerSchema),
  controller.createDailyPrayer
);

/**
 * @openapi
 * /v1/tracking/prayers/daily/{id}:
 *   get:
 *     tags: [Tracking - Daily Prayers]
 *     summary: Get a daily prayer log by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the daily prayer log
 *     responses:
 *       200: { description: Daily prayer log details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get('/prayers/daily/:id', authenticate, validate(idParamSchema), controller.getDailyPrayer);

/**
 * @openapi
 * /v1/tracking/prayers/daily/{id}:
 *   put:
 *     tags: [Tracking - Daily Prayers]
 *     summary: Update a daily prayer log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the daily prayer log
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               prayerName:
 *                 type: string
 *                 enum: [FAJR, ZUHR, ASR, MAGHRIB, ISHA, JUMMAH]
 *               prayerStatusId: { type: string }
 *               prayerLocationId: { type: string, nullable: true }
 *               khushuRating: { type: integer, minimum: 1, maximum: 5, nullable: true }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: "Invalid FK IDs, or Jumu'ah on a day that isn't a Friday (code JUMMAH_NOT_FRIDAY)" }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       409: { description: "Another log already has this prayer on this date (code PRAYER_ALREADY_LOGGED). Zuhr and Jumu'ah count as one prayer on a Friday" }
 *       422: { description: "Validation error, or the log is switched to an item you archived (code ITEM_ARCHIVED, details.field and details.id). Keeping an item the log already has still saves after it is archived" }
 */
router.put(
  '/prayers/daily/:id',
  authenticate,
  validate(updateDailyPrayerSchema),
  controller.updateDailyPrayer
);

/**
 * @openapi
 * /v1/tracking/prayers/daily/{id}:
 *   delete:
 *     tags: [Tracking - Daily Prayers]
 *     summary: Delete a daily prayer log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the daily prayer log
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete(
  '/prayers/daily/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteDailyPrayer
);

// ─── Other Prayers ─────────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/prayers/other:
 *   get:
 *     tags: [Tracking - Other Prayers]
 *     summary: List other prayer logs
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of other prayer logs }
 *       401: { description: Unauthorized }
 */
router.get(
  '/prayers/other',
  authenticate,
  validate(listOtherPrayerSchema),
  controller.listOtherPrayers
);

/**
 * @openapi
 * /v1/tracking/prayers/other:
 *   post:
 *     tags: [Tracking - Other Prayers]
 *     summary: Log an other prayer
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [otherPrayerTypeId, date]
 *             properties:
 *               otherPrayerTypeId: { type: string }
 *               rakahs: { type: integer, minimum: 1, maximum: 12, description: Required when the prayer type has requiresRakahCount }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: "Invalid FK IDs, or the prayer type requires a rakah count and none was sent (code RAKAHS_REQUIRED)" }
 *       401: { description: Unauthorized }
 *       422: { description: "Validation error, or the log uses an item you archived (code ITEM_ARCHIVED, details.field and details.id); unarchive it first" }
 */
router.post(
  '/prayers/other',
  authenticate,
  validate(createOtherPrayerSchema),
  controller.createOtherPrayer
);

/**
 * @openapi
 * /v1/tracking/prayers/other/{id}:
 *   get:
 *     tags: [Tracking - Other Prayers]
 *     summary: Get an other prayer log by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the other prayer log
 *     responses:
 *       200: { description: Other prayer log details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get('/prayers/other/:id', authenticate, validate(idParamSchema), controller.getOtherPrayer);

/**
 * @openapi
 * /v1/tracking/prayers/other/{id}:
 *   put:
 *     tags: [Tracking - Other Prayers]
 *     summary: Update an other prayer log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the other prayer log
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               otherPrayerTypeId: { type: string }
 *               rakahs: { type: integer, minimum: 1, maximum: 12, description: Required when the prayer type has requiresRakahCount, nullable: true }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: "Invalid FK IDs, or the result would have no rakah count for a type that requires one (code RAKAHS_REQUIRED)" }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       422: { description: "Validation error, or the log is switched to an item you archived (code ITEM_ARCHIVED, details.field and details.id). Keeping an item the log already has still saves after it is archived" }
 */
router.put(
  '/prayers/other/:id',
  authenticate,
  validate(updateOtherPrayerSchema),
  controller.updateOtherPrayer
);

/**
 * @openapi
 * /v1/tracking/prayers/other/{id}:
 *   delete:
 *     tags: [Tracking - Other Prayers]
 *     summary: Delete an other prayer log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the other prayer log
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete(
  '/prayers/other/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteOtherPrayer
);

// ─── Quran Logs ────────────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/quran:
 *   get:
 *     tags: [Tracking - Quran]
 *     summary: List Quran logs
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of Quran logs }
 *       401: { description: Unauthorized }
 */
router.get('/quran', authenticate, validate(listQuranLogSchema), controller.listQuranLogs);

/**
 * @openapi
 * /v1/tracking/quran:
 *   post:
 *     tags: [Tracking - Quran]
 *     summary: Log a Quran activity
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [surahNumber, quranActivityTypeId, versesCount, date]
 *             properties:
 *               surahName:
 *                 type: string
 *                 deprecated: true
 *                 description: Ignored. The server sets the name from surahNumber.
 *               surahNumber: { type: integer, minimum: 1, maximum: 114 }
 *               quranActivityTypeId: { type: string }
 *               versesCount: { type: integer, minimum: 1, description: "At most the surah's verse count (verseCount in /reference/surahs)" }
 *               juzzNumber: { type: integer, minimum: 1, maximum: 30 }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       422: { description: "Validation error, VERSES_EXCEED_SURAH when versesCount is more than the surah has (details.verseCount), or JUZ_NOT_IN_SURAH when juzzNumber is outside the surah (details.juzStart, details.juzEnd)" }
 */
router.post('/quran', authenticate, validate(createQuranLogSchema), controller.createQuranLog);

/**
 * @openapi
 * /v1/tracking/quran/{id}:
 *   get:
 *     tags: [Tracking - Quran]
 *     summary: Get a Quran log by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the Quran log
 *     responses:
 *       200: { description: Quran log details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get('/quran/:id', authenticate, validate(idParamSchema), controller.getQuranLog);

/**
 * @openapi
 * /v1/tracking/quran/{id}:
 *   put:
 *     tags: [Tracking - Quran]
 *     summary: Update a Quran log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the Quran log
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               surahName:
 *                 type: string
 *                 deprecated: true
 *                 description: Ignored. The name follows surahNumber.
 *               surahNumber: { type: integer, minimum: 1, maximum: 114 }
 *               quranActivityTypeId: { type: string }
 *               versesCount: { type: integer, minimum: 1, description: "At most the surah's verse count (verseCount in /reference/surahs)" }
 *               juzzNumber: { type: integer, minimum: 1, maximum: 30, nullable: true }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       422: { description: "Validation error, VERSES_EXCEED_SURAH when versesCount is more than the surah has (details.verseCount), or JUZ_NOT_IN_SURAH when juzzNumber is outside the surah (details.juzStart, details.juzEnd)" }
 */
router.put('/quran/:id', authenticate, validate(updateQuranLogSchema), controller.updateQuranLog);

/**
 * @openapi
 * /v1/tracking/quran/{id}:
 *   delete:
 *     tags: [Tracking - Quran]
 *     summary: Delete a Quran log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the Quran log
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete('/quran/:id', authenticate, validate(idParamSchema), controller.deleteQuranLog);

// ─── Dhikr Logs ────────────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/dhikr:
 *   get:
 *     tags: [Tracking - Dhikr]
 *     summary: List dhikr logs
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of dhikr logs }
 *       401: { description: Unauthorized }
 */
router.get('/dhikr', authenticate, validate(listDhikrLogSchema), controller.listDhikrLogs);

/**
 * @openapi
 * /v1/tracking/dhikr:
 *   post:
 *     tags: [Tracking - Dhikr]
 *     summary: Log a dhikr entry
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [dhikrTypeId, count, date]
 *             properties:
 *               dhikrTypeId: { type: string }
 *               count: { type: integer, minimum: 1, maximum: 100000 }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       422: { description: "Validation error, or the log uses an item you archived (code ITEM_ARCHIVED, details.field and details.id); unarchive it first" }
 */
router.post('/dhikr', authenticate, validate(createDhikrLogSchema), controller.createDhikrLog);

/**
 * @openapi
 * /v1/tracking/dhikr/{id}:
 *   get:
 *     tags: [Tracking - Dhikr]
 *     summary: Get a dhikr log by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the dhikr log
 *     responses:
 *       200: { description: Dhikr log details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get('/dhikr/:id', authenticate, validate(idParamSchema), controller.getDhikrLog);

/**
 * @openapi
 * /v1/tracking/dhikr/{id}:
 *   put:
 *     tags: [Tracking - Dhikr]
 *     summary: Update a dhikr log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the dhikr log
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               dhikrTypeId: { type: string }
 *               count: { type: integer, minimum: 1, maximum: 100000 }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       422: { description: "Validation error, or the log is switched to an item you archived (code ITEM_ARCHIVED, details.field and details.id). Keeping an item the log already has still saves after it is archived" }
 */
router.put('/dhikr/:id', authenticate, validate(updateDhikrLogSchema), controller.updateDhikrLog);

/**
 * @openapi
 * /v1/tracking/dhikr/{id}:
 *   delete:
 *     tags: [Tracking - Dhikr]
 *     summary: Delete a dhikr log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the dhikr log
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete('/dhikr/:id', authenticate, validate(idParamSchema), controller.deleteDhikrLog);

// ─── Fasting Logs ──────────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/fasting:
 *   get:
 *     tags: [Tracking - Fasting]
 *     summary: List fasting logs
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of fasting logs }
 *       401: { description: Unauthorized }
 */
router.get('/fasting', authenticate, validate(listFastingLogSchema), controller.listFastingLogs);

/**
 * @openapi
 * /v1/tracking/fasting:
 *   post:
 *     tags: [Tracking - Fasting]
 *     summary: Log a fasting entry
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [fastingTypeId, date]
 *             properties:
 *               fastingTypeId: { type: string }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       422: { description: "Validation error, or the log uses an item you archived (code ITEM_ARCHIVED, details.field and details.id); unarchive it first" }
 */
router.post(
  '/fasting',
  authenticate,
  validate(createFastingLogSchema),
  controller.createFastingLog
);

/**
 * @openapi
 * /v1/tracking/fasting/{id}:
 *   get:
 *     tags: [Tracking - Fasting]
 *     summary: Get a fasting log by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the fasting log
 *     responses:
 *       200: { description: Fasting log details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get('/fasting/:id', authenticate, validate(idParamSchema), controller.getFastingLog);

/**
 * @openapi
 * /v1/tracking/fasting/{id}:
 *   put:
 *     tags: [Tracking - Fasting]
 *     summary: Update a fasting log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the fasting log
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               fastingTypeId: { type: string }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       422: { description: "Validation error, or the log is switched to an item you archived (code ITEM_ARCHIVED, details.field and details.id). Keeping an item the log already has still saves after it is archived" }
 */
router.put(
  '/fasting/:id',
  authenticate,
  validate(updateFastingLogSchema),
  controller.updateFastingLog
);

/**
 * @openapi
 * /v1/tracking/fasting/{id}:
 *   delete:
 *     tags: [Tracking - Fasting]
 *     summary: Delete a fasting log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the fasting log
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete('/fasting/:id', authenticate, validate(idParamSchema), controller.deleteFastingLog);

// ─── Charity Logs ──────────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/charity:
 *   get:
 *     tags: [Tracking - Charity]
 *     summary: List charity logs
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of charity logs }
 *       401: { description: Unauthorized }
 */
router.get('/charity', authenticate, validate(listCharityLogSchema), controller.listCharityLogs);

/**
 * @openapi
 * /v1/tracking/charity:
 *   post:
 *     tags: [Tracking - Charity]
 *     summary: Log a charity entry
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [charityTypeId, date]
 *             properties:
 *               charityTypeId: { type: string }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       422: { description: "Validation error, or the log uses an item you archived (code ITEM_ARCHIVED, details.field and details.id); unarchive it first" }
 */
router.post(
  '/charity',
  authenticate,
  validate(createCharityLogSchema),
  controller.createCharityLog
);

/**
 * @openapi
 * /v1/tracking/charity/{id}:
 *   get:
 *     tags: [Tracking - Charity]
 *     summary: Get a charity log by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the charity log
 *     responses:
 *       200: { description: Charity log details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get('/charity/:id', authenticate, validate(idParamSchema), controller.getCharityLog);

/**
 * @openapi
 * /v1/tracking/charity/{id}:
 *   put:
 *     tags: [Tracking - Charity]
 *     summary: Update a charity log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the charity log
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               charityTypeId: { type: string }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       422: { description: "Validation error, or the log is switched to an item you archived (code ITEM_ARCHIVED, details.field and details.id). Keeping an item the log already has still saves after it is archived" }
 */
router.put(
  '/charity/:id',
  authenticate,
  validate(updateCharityLogSchema),
  controller.updateCharityLog
);

/**
 * @openapi
 * /v1/tracking/charity/{id}:
 *   delete:
 *     tags: [Tracking - Charity]
 *     summary: Delete a charity log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the charity log
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete('/charity/:id', authenticate, validate(idParamSchema), controller.deleteCharityLog);

// ─── Islamic Study Logs ────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/islamic-study:
 *   get:
 *     tags: [Tracking - Islamic Study]
 *     summary: List Islamic study logs
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of Islamic study logs }
 *       401: { description: Unauthorized }
 */
router.get(
  '/islamic-study',
  authenticate,
  validate(listIslamicStudyLogSchema),
  controller.listIslamicStudyLogs
);

/**
 * @openapi
 * /v1/tracking/islamic-study:
 *   post:
 *     tags: [Tracking - Islamic Study]
 *     summary: Log an Islamic study session
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [subjectId, studyModeId, durationMins, date]
 *             properties:
 *               subjectId: { type: string }
 *               studyModeId: { type: string }
 *               durationMins: { type: integer, minimum: 1, maximum: 1440 }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       422: { description: "Validation error, or the log uses an item you archived (code ITEM_ARCHIVED, details.field and details.id); unarchive it first" }
 */
router.post(
  '/islamic-study',
  authenticate,
  validate(createIslamicStudyLogSchema),
  controller.createIslamicStudyLog
);

/**
 * @openapi
 * /v1/tracking/islamic-study/{id}:
 *   get:
 *     tags: [Tracking - Islamic Study]
 *     summary: Get an Islamic study log by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the Islamic study log
 *     responses:
 *       200: { description: Islamic study log details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get(
  '/islamic-study/:id',
  authenticate,
  validate(idParamSchema),
  controller.getIslamicStudyLog
);

/**
 * @openapi
 * /v1/tracking/islamic-study/{id}:
 *   put:
 *     tags: [Tracking - Islamic Study]
 *     summary: Update an Islamic study log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the Islamic study log
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               subjectId: { type: string }
 *               studyModeId: { type: string }
 *               durationMins: { type: integer, minimum: 1, maximum: 1440 }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       422: { description: "Validation error, or the log is switched to an item you archived (code ITEM_ARCHIVED, details.field and details.id). Keeping an item the log already has still saves after it is archived" }
 */
router.put(
  '/islamic-study/:id',
  authenticate,
  validate(updateIslamicStudyLogSchema),
  controller.updateIslamicStudyLog
);

/**
 * @openapi
 * /v1/tracking/islamic-study/{id}:
 *   delete:
 *     tags: [Tracking - Islamic Study]
 *     summary: Delete an Islamic study log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the Islamic study log
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete(
  '/islamic-study/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteIslamicStudyLog
);

// ─── Skill Progress Logs ───────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/skills:
 *   get:
 *     tags: [Tracking - Skill Progress]
 *     summary: List skill progress logs
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of skill progress logs }
 *       401: { description: Unauthorized }
 */
router.get(
  '/skills',
  authenticate,
  validate(listSkillProgressLogSchema),
  controller.listSkillProgressLogs
);

/**
 * @openapi
 * /v1/tracking/skills:
 *   post:
 *     tags: [Tracking - Skill Progress]
 *     summary: Log a skill progress entry
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [skillId, progress, date]
 *             properties:
 *               skillId: { type: string }
 *               skillTopicId: { type: string }
 *               progress: { type: integer, minimum: 0, maximum: 100 }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       422: { description: "Validation error, or the log uses an item you archived (code ITEM_ARCHIVED, details.field and details.id); unarchive it first" }
 */
router.post(
  '/skills',
  authenticate,
  validate(createSkillProgressLogSchema),
  controller.createSkillProgressLog
);

/**
 * @openapi
 * /v1/tracking/skills/{id}:
 *   get:
 *     tags: [Tracking - Skill Progress]
 *     summary: Get a skill progress log by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the skill progress log
 *     responses:
 *       200: { description: Skill progress log details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get('/skills/:id', authenticate, validate(idParamSchema), controller.getSkillProgressLog);

/**
 * @openapi
 * /v1/tracking/skills/{id}:
 *   put:
 *     tags: [Tracking - Skill Progress]
 *     summary: Update a skill progress log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the skill progress log
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               skillId: { type: string }
 *               skillTopicId: { type: string, nullable: true }
 *               progress: { type: integer, minimum: 0, maximum: 100 }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       422: { description: "Validation error, or the log is switched to an item you archived (code ITEM_ARCHIVED, details.field and details.id). Keeping an item the log already has still saves after it is archived" }
 */
router.put(
  '/skills/:id',
  authenticate,
  validate(updateSkillProgressLogSchema),
  controller.updateSkillProgressLog
);

/**
 * @openapi
 * /v1/tracking/skills/{id}:
 *   delete:
 *     tags: [Tracking - Skill Progress]
 *     summary: Delete a skill progress log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the skill progress log
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete(
  '/skills/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteSkillProgressLog
);

// ─── Fitness Logs ──────────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/fitness:
 *   get:
 *     tags: [Tracking - Fitness]
 *     summary: List fitness logs
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of fitness logs }
 *       401: { description: Unauthorized }
 */
router.get('/fitness', authenticate, validate(listFitnessLogSchema), controller.listFitnessLogs);

/**
 * @openapi
 * /v1/tracking/fitness:
 *   post:
 *     tags: [Tracking - Fitness]
 *     summary: Log a fitness activity
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [fitnessActivityId, quantity, date]
 *             properties:
 *               fitnessActivityId: { type: string }
 *               fitnessIntensityId: { type: string }
 *               quantity: { type: integer, minimum: 1 }
 *               quantityUnit: { type: string, enum: [minutes, km, laps, steps, reps] }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       422: { description: "Validation error, or the log uses an item you archived (code ITEM_ARCHIVED, details.field and details.id); unarchive it first" }
 */
router.post(
  '/fitness',
  authenticate,
  validate(createFitnessLogSchema),
  controller.createFitnessLog
);

/**
 * @openapi
 * /v1/tracking/fitness/{id}:
 *   get:
 *     tags: [Tracking - Fitness]
 *     summary: Get a fitness log by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the fitness log
 *     responses:
 *       200: { description: Fitness log details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get('/fitness/:id', authenticate, validate(idParamSchema), controller.getFitnessLog);

/**
 * @openapi
 * /v1/tracking/fitness/{id}:
 *   put:
 *     tags: [Tracking - Fitness]
 *     summary: Update a fitness log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the fitness log
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               fitnessActivityId: { type: string }
 *               fitnessIntensityId: { type: string, nullable: true }
 *               quantity: { type: integer, minimum: 1 }
 *               quantityUnit: { type: string, enum: [minutes, km, laps, steps, reps], nullable: true }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       422: { description: "Validation error, or the log is switched to an item you archived (code ITEM_ARCHIVED, details.field and details.id). Keeping an item the log already has still saves after it is archived" }
 */
router.put(
  '/fitness/:id',
  authenticate,
  validate(updateFitnessLogSchema),
  controller.updateFitnessLog
);

/**
 * @openapi
 * /v1/tracking/fitness/{id}:
 *   delete:
 *     tags: [Tracking - Fitness]
 *     summary: Delete a fitness log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the fitness log
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete('/fitness/:id', authenticate, validate(idParamSchema), controller.deleteFitnessLog);

// ─── Nutrition Logs ────────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/nutrition:
 *   get:
 *     tags: [Tracking - Nutrition]
 *     summary: List nutrition logs
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of nutrition logs }
 *       401: { description: Unauthorized }
 */
router.get(
  '/nutrition',
  authenticate,
  validate(listNutritionLogSchema),
  controller.listNutritionLogs
);

/**
 * @openapi
 * /v1/tracking/nutrition:
 *   post:
 *     tags: [Tracking - Nutrition]
 *     summary: Log a nutrition entry
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [nutritionFoodId, date]
 *             properties:
 *               nutritionFoodId: { type: string }
 *               quantity: { type: string, maxLength: 50 }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       422: { description: "Validation error, or the log uses an item you archived (code ITEM_ARCHIVED, details.field and details.id); unarchive it first" }
 */
router.post(
  '/nutrition',
  authenticate,
  validate(createNutritionLogSchema),
  controller.createNutritionLog
);

/**
 * @openapi
 * /v1/tracking/nutrition/{id}:
 *   get:
 *     tags: [Tracking - Nutrition]
 *     summary: Get a nutrition log by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the nutrition log
 *     responses:
 *       200: { description: Nutrition log details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get('/nutrition/:id', authenticate, validate(idParamSchema), controller.getNutritionLog);

/**
 * @openapi
 * /v1/tracking/nutrition/{id}:
 *   put:
 *     tags: [Tracking - Nutrition]
 *     summary: Update a nutrition log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the nutrition log
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               nutritionFoodId: { type: string }
 *               quantity: { type: string, maxLength: 50, nullable: true }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       422: { description: "Validation error, or the log is switched to an item you archived (code ITEM_ARCHIVED, details.field and details.id). Keeping an item the log already has still saves after it is archived" }
 */
router.put(
  '/nutrition/:id',
  authenticate,
  validate(updateNutritionLogSchema),
  controller.updateNutritionLog
);

/**
 * @openapi
 * /v1/tracking/nutrition/{id}:
 *   delete:
 *     tags: [Tracking - Nutrition]
 *     summary: Delete a nutrition log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the nutrition log
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete(
  '/nutrition/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteNutritionLog
);

// ─── Sleep Logs ────────────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/sleep:
 *   get:
 *     tags: [Tracking - Sleep]
 *     summary: List sleep logs
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of sleep logs }
 *       401: { description: Unauthorized }
 */
router.get('/sleep', authenticate, validate(listSleepLogSchema), controller.listSleepLogs);

/**
 * @openapi
 * /v1/tracking/sleep:
 *   post:
 *     tags: [Tracking - Sleep]
 *     summary: Log a sleep entry
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [bedtime, wakeupTime, date]
 *             properties:
 *               bedtime: { type: string, format: date-time }
 *               wakeupTime: { type: string, format: date-time, description: 'After bedtime, and at most 24 hours later (400)' }
 *               sleepQuality: { type: integer, minimum: 1, maximum: 5 }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       409: { description: "The night overlaps another of your sleep logs (code SLEEP_OVERLAP, details.conflictingLogId)" }
 *       422: { description: Validation error }
 */
router.post('/sleep', authenticate, validate(createSleepLogSchema), controller.createSleepLog);

/**
 * @openapi
 * /v1/tracking/sleep/{id}:
 *   get:
 *     tags: [Tracking - Sleep]
 *     summary: Get a sleep log by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the sleep log
 *     responses:
 *       200: { description: Sleep log details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get('/sleep/:id', authenticate, validate(idParamSchema), controller.getSleepLog);

/**
 * @openapi
 * /v1/tracking/sleep/{id}:
 *   put:
 *     tags: [Tracking - Sleep]
 *     summary: Update a sleep log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the sleep log
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               bedtime: { type: string, format: date-time }
 *               wakeupTime: { type: string, format: date-time, description: 'After bedtime, and at most 24 hours later (400)' }
 *               sleepQuality: { type: integer, minimum: 1, maximum: 5, nullable: true }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       409: { description: "The new times overlap another of your sleep logs (code SLEEP_OVERLAP, details.conflictingLogId)" }
 *       422: { description: Validation error }
 */
router.put('/sleep/:id', authenticate, validate(updateSleepLogSchema), controller.updateSleepLog);

/**
 * @openapi
 * /v1/tracking/sleep/{id}:
 *   delete:
 *     tags: [Tracking - Sleep]
 *     summary: Delete a sleep log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the sleep log
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete('/sleep/:id', authenticate, validate(idParamSchema), controller.deleteSleepLog);

// ─── Fitrah Practice Logs ──────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/fitrah-practices:
 *   get:
 *     tags: [Tracking - Fitrah Practices]
 *     summary: List fitrah practice logs
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of fitrah practice logs }
 *       401: { description: Unauthorized }
 */
router.get(
  '/fitrah-practices',
  authenticate,
  validate(listFitrahPracticeLogSchema),
  controller.listFitrahPracticeLogs
);

/**
 * @openapi
 * /v1/tracking/fitrah-practices:
 *   post:
 *     tags: [Tracking - Fitrah Practices]
 *     summary: Log fitrah practices
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [practices, date]
 *             properties:
 *               practices:
 *                 type: array
 *                 items: { type: string }
 *                 minItems: 1
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       422: { description: "Validation error, or the log uses an item you archived (code ITEM_ARCHIVED, details.field and details.id); unarchive it first" }
 */
router.post(
  '/fitrah-practices',
  authenticate,
  validate(createFitrahPracticeLogSchema),
  controller.createFitrahPracticeLog
);

/**
 * @openapi
 * /v1/tracking/fitrah-practices/{id}:
 *   get:
 *     tags: [Tracking - Fitrah Practices]
 *     summary: Get a fitrah practice log by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the fitrah practice log
 *     responses:
 *       200: { description: Fitrah practice log details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get(
  '/fitrah-practices/:id',
  authenticate,
  validate(idParamSchema),
  controller.getFitrahPracticeLog
);

/**
 * @openapi
 * /v1/tracking/fitrah-practices/{id}:
 *   put:
 *     tags: [Tracking - Fitrah Practices]
 *     summary: Update a fitrah practice log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the fitrah practice log
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               practices:
 *                 type: array
 *                 items: { type: string }
 *                 minItems: 1
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       422: { description: "Validation error, or the log is switched to an item you archived (code ITEM_ARCHIVED, details.field and details.id). Keeping an item the log already has still saves after it is archived" }
 */
router.put(
  '/fitrah-practices/:id',
  authenticate,
  validate(updateFitrahPracticeLogSchema),
  controller.updateFitrahPracticeLog
);

/**
 * @openapi
 * /v1/tracking/fitrah-practices/{id}:
 *   delete:
 *     tags: [Tracking - Fitrah Practices]
 *     summary: Delete a fitrah practice log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the fitrah practice log
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete(
  '/fitrah-practices/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteFitrahPracticeLog
);

// ─── Tasks ─────────────────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/tasks:
 *   get:
 *     tags: [Tracking - Tasks]
 *     summary: List tasks
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of tasks }
 *       401: { description: Unauthorized }
 */
router.get('/tasks', authenticate, validate(listTaskSchema), controller.listTasks);

/**
 * @openapi
 * /v1/tracking/tasks:
 *   post:
 *     tags: [Tracking - Tasks]
 *     summary: Create a task
 *     description: A task is planned for one day, which can be in the past year or up to a year ahead.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [title, date]
 *             properties:
 *               title: { type: string, minLength: 1, maxLength: 200 }
 *               intentionId: { type: string }
 *               taskPriorityId: { type: string }
 *               taskStatusId: { type: string }
 *               date: { type: string, format: date, description: "The day the task is planned for, from 1 year ago up to 1 year ahead (tasks can be planned for days to come)" }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       422: { description: "Validation error, or the task uses an intention you archived (code ITEM_ARCHIVED, details.field and details.id); unarchive it first" }
 */
router.post('/tasks', authenticate, validate(createTaskSchema), controller.createTask);

/**
 * @openapi
 * /v1/tracking/tasks/{id}:
 *   get:
 *     tags: [Tracking - Tasks]
 *     summary: Get a task by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the task
 *     responses:
 *       200: { description: Task details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get('/tasks/:id', authenticate, validate(idParamSchema), controller.getTask);

/**
 * @openapi
 * /v1/tracking/tasks/{id}:
 *   put:
 *     tags: [Tracking - Tasks]
 *     summary: Update a task
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the task
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               title: { type: string, minLength: 1, maxLength: 200 }
 *               intentionId: { type: string, nullable: true }
 *               taskPriorityId: { type: string, nullable: true }
 *               taskStatusId: { type: string, nullable: true }
 *               date: { type: string, format: date, description: "The day the task is planned for, from 1 year ago up to 1 year ahead (tasks can be planned for days to come)" }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       422: { description: "Validation error, or the task is switched to an intention you archived (code ITEM_ARCHIVED, details.field and details.id). Keeping the intention the task already has still saves after it is archived" }
 */
router.put('/tasks/:id', authenticate, validate(updateTaskSchema), controller.updateTask);

/**
 * @openapi
 * /v1/tracking/tasks/{id}:
 *   delete:
 *     tags: [Tracking - Tasks]
 *     summary: Delete a task
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the task
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete('/tasks/:id', authenticate, validate(idParamSchema), controller.deleteTask);

// ─── Intention Logs ────────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/tracking/intentions:
 *   get:
 *     tags: [Tracking - Intentions]
 *     summary: List intention logs
 *     description: >-
 *       startDate and endDate keep every hold whose range overlaps them, so
 *       startDate=endDate=today lists what is held now. A hold runs from its
 *       startDate (or its log date) to its endDate; with a startDate and no
 *       endDate it is still going, and with neither it covers its log date.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: query
 *         name: page
 *         schema: { type: integer, default: 1 }
 *       - in: query
 *         name: limit
 *         schema: { type: integer, default: 20, maximum: 100 }
 *       - in: query
 *         name: startDate
 *         schema: { type: string, format: date }
 *       - in: query
 *         name: endDate
 *         schema: { type: string, format: date }
 *     responses:
 *       200: { description: Paginated list of intention logs }
 *       401: { description: Unauthorized }
 */
router.get(
  '/intentions',
  authenticate,
  validate(listIntentionLogSchema),
  controller.listIntentionLogs
);

/**
 * @openapi
 * /v1/tracking/intentions:
 *   post:
 *     tags: [Tracking - Intentions]
 *     summary: Log an intention
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [intentionId, date]
 *             properties:
 *               intentionId: { type: string }
 *               startDate: { type: string, format: date }
 *               endDate: { type: string, format: date }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500 }
 *     responses:
 *       201: { description: Created }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       422: { description: "Validation error, or the log uses an item you archived (code ITEM_ARCHIVED, details.field and details.id); unarchive it first" }
 */
router.post(
  '/intentions',
  authenticate,
  validate(createIntentionLogSchema),
  controller.createIntentionLog
);

/**
 * @openapi
 * /v1/tracking/intentions/{id}:
 *   get:
 *     tags: [Tracking - Intentions]
 *     summary: Get an intention log by ID
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the intention log
 *     responses:
 *       200: { description: Intention log details }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.get('/intentions/:id', authenticate, validate(idParamSchema), controller.getIntentionLog);

/**
 * @openapi
 * /v1/tracking/intentions/{id}:
 *   put:
 *     tags: [Tracking - Intentions]
 *     summary: Update an intention log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the intention log
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             description: All fields optional. Send null to clear an optional field.
 *             properties:
 *               intentionId: { type: string, nullable: true }
 *               startDate: { type: string, format: date, nullable: true }
 *               endDate: { type: string, format: date, nullable: true }
 *               date: { type: string, format: date }
 *               notes: { type: string, maxLength: 500, nullable: true }
 *     responses:
 *       200: { description: Updated }
 *       400: { description: Invalid FK IDs }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 *       422: { description: "Validation error, or the log is switched to an item you archived (code ITEM_ARCHIVED, details.field and details.id). Keeping an item the log already has still saves after it is archived" }
 */
router.put(
  '/intentions/:id',
  authenticate,
  validate(updateIntentionLogSchema),
  controller.updateIntentionLog
);

/**
 * @openapi
 * /v1/tracking/intentions/{id}:
 *   delete:
 *     tags: [Tracking - Intentions]
 *     summary: Delete an intention log
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *         description: CUID of the intention log
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Not found }
 */
router.delete(
  '/intentions/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteIntentionLog
);

export default router;
