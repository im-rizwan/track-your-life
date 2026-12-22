import { Router } from 'express';
import { authenticate } from '../../core/middleware/auth.middleware';
import { validate } from '../../core/middleware/validator';
import { RoutineController } from './routine.controller';
import {
  clearDaySchema,
  createGoalSchema,
  createItemSchema,
  endGoalSchema,
  fromDaySchema,
  goalStepDoneSchema,
  idSchema,
  orderSchema,
  planItemSchema,
  setDaySchema,
  updateGoalSchema,
  updateItemSchema,
} from './dto/routine.dto';

const router = Router();
const controller = new RoutineController();

/**
 * @openapi
 * /v1/routine/items:
 *   get:
 *     tags: [Routine]
 *     summary: "List the routine"
 *     description: >-
 *       Every item with the plan it had on each stretch of days, archived ones too, in the order
 *       they show.
 *     security: [{ BearerAuth: [] }]
 *     responses:
 *       200:
 *         description: Retrieved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { type: array, items: { $ref: '#/components/schemas/RoutineItem' } }
 *       401: { description: "Unauthorized" }
 */
router.get('/items', authenticate, controller.listItems);

/**
 * @openapi
 * /v1/routine/items:
 *   post:
 *     tags: [Routine]
 *     summary: "Add to the routine"
 *     description: >-
 *       Asks for an amount in a unit that fits the kind: PRAYERS in PRAYERS; QURAN in PAGES,
 *       VERSES, MINUTES or TIMES; DHIKR in COUNT, STEPS or TIMES; OTHER_PRAYER in RAKAHS or TIMES;
 *       FASTING and CHARITY in TIMES; STUDY and MOVEMENT in MINUTES or TIMES; CUSTOM in TIMES,
 *       MINUTES, COUNT or PAGES.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [kind, name, startDate, unit, target]
 *             properties:
 *               kind: { $ref: '#/components/schemas/RoutineKind' }
 *               name: { type: string, minLength: 1, maxLength: 80 }
 *               refId: { type: string, nullable: true }
 *               part: { type: string, enum: [MORNING, DAY, EVENING, ANY] }
 *               startDate: { type: string, format: date }
 *               unit: { $ref: '#/components/schemas/RoutineUnit' }
 *               target: { type: integer, minimum: 1, maximum: 100000, description: 'Worked out for PRAYERS and STEPS' }
 *               days: { type: array, items: { type: integer, minimum: 0, maximum: 6 }, description: 'Days of the week, 0 (Sunday) to 6; every day when left out' }
 *               prayers: { type: array, items: { type: string, enum: [FAJR, ZUHR, ASR, MAGHRIB, ISHA] }, description: 'PRAYERS only' }
 *               steps: { type: array, maxItems: 20, items: { $ref: '#/components/schemas/RoutineStep' }, description: 'STEPS only' }
 *     responses:
 *       201:
 *         description: Saved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/RoutineItem' }
 *       400: { description: "No prayer or step chosen (ROUTINE_PRAYERS_REQUIRED, ROUTINE_STEPS_REQUIRED), an unknown list item (ROUTINE_REF_NOT_FOUND) or a full routine (ROUTINE_FULL)" }
 *       401: { description: "Unauthorized" }
 *       409: { description: "The five prayers are already there (ROUTINE_PRAYERS_EXIST)" }
 *       422: { description: "Validation error" }
 */
router.post('/items', authenticate, validate(createItemSchema), controller.createItem);

/**
 * @openapi
 * /v1/routine/order:
 *   put:
 *     tags: [Routine]
 *     summary: "Save the order"
 *     description: >-
 *       Items left out keep their place after the ones named; ids that aren't yours are passed
 *       over.
 *     security: [{ BearerAuth: [] }]
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [ids]
 *             properties:
 *               ids: { type: array, minItems: 1, maxItems: 100, items: { type: string } }
 *     responses:
 *       200:
 *         description: Saved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { type: array, items: { $ref: '#/components/schemas/RoutineItem' } }
 *       401: { description: "Unauthorized" }
 *       422: { description: "Validation error" }
 */
router.put('/order', authenticate, validate(orderSchema), controller.orderItems);

/**
 * @openapi
 * /v1/routine/items/{id}:
 *   put:
 *     tags: [Routine]
 *     summary: "Rename an item or move its part of the day"
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - { in: path, name: id, required: true, schema: { type: string } }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             properties:
 *               name: { type: string, minLength: 1, maxLength: 80 }
 *               refId: { type: string, nullable: true }
 *               part: { type: string, enum: [MORNING, DAY, EVENING, ANY] }
 *     responses:
 *       200:
 *         description: Saved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/RoutineItem' }
 *       400: { description: "An unknown list item (ROUTINE_REF_NOT_FOUND)" }
 *       401: { description: "Unauthorized" }
 *       404: { description: "Not found, or someone else's" }
 *       422: { description: "Validation error" }
 */
router.put('/items/:id', authenticate, validate(updateItemSchema), controller.updateItem);

/**
 * @openapi
 * /v1/routine/items/{id}/plan:
 *   put:
 *     tags: [Routine]
 *     summary: "Change its size or days from a day on"
 *     description: >-
 *       Days before from keep the plan they had, so growing or shrinking never changes how the
 *       past is counted. from can be tomorrow, for someone who has already done today's. A paused
 *       item starts again from that day. Plans from later days are replaced, so send changes to
 *       one item in the order they were made.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - { in: path, name: id, required: true, schema: { type: string } }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [from, unit, target]
 *             properties:
 *               from: { type: string, format: date }
 *               unit: { $ref: '#/components/schemas/RoutineUnit' }
 *               target: { type: integer, minimum: 1, maximum: 100000, description: 'Worked out for PRAYERS and STEPS' }
 *               days: { type: array, items: { type: integer, minimum: 0, maximum: 6 }, description: 'Days of the week, 0 (Sunday) to 6; every day when left out' }
 *               prayers: { type: array, items: { type: string, enum: [FAJR, ZUHR, ASR, MAGHRIB, ISHA] }, description: 'PRAYERS only' }
 *               steps: { type: array, maxItems: 20, items: { $ref: '#/components/schemas/RoutineStep' }, description: 'STEPS only' }
 *     responses:
 *       200:
 *         description: Saved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/RoutineItem' }
 *       400: { description: "A unit that does not fit the kind (ROUTINE_UNIT_MISMATCH), no prayer or step chosen, or an unknown list item" }
 *       401: { description: "Unauthorized" }
 *       404: { description: "Not found, or someone else's" }
 *       409: { description: "It was taken out of the routine (ROUTINE_ITEM_ARCHIVED)" }
 *       422: { description: "Validation error" }
 */
router.put('/items/:id/plan', authenticate, validate(planItemSchema), controller.planItem);

/**
 * @openapi
 * /v1/routine/items/{id}/pause:
 *   post:
 *     tags: [Routine]
 *     summary: "Pause an item from a day on"
 *     description: >-
 *       The days so far are kept, and no day from then on is planned. If something was already
 *       done on from, that day still counts and the pause begins the day after.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - { in: path, name: id, required: true, schema: { type: string } }
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [from]
 *             properties:
 *               from: { type: string, format: date }
 *     responses:
 *       200:
 *         description: Saved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/RoutineItem' }
 *       401: { description: "Unauthorized" }
 *       404: { description: "Not found, or someone else's" }
 *       422: { description: "Validation error" }
 */
router.post(
  '/items/:id/pause',
  authenticate,
  validate(fromDaySchema),
  controller.fromDay('pauseItem')
);

/**
 * @openapi
 * /v1/routine/items/{id}/resume:
 *   post:
 *     tags: [Routine]
 *     summary: "Take a paused item up again, at the size it had"
 *     description: >-
 *       Changes nothing when the item isn't paused.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - { in: path, name: id, required: true, schema: { type: string } }
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [from]
 *             properties:
 *               from: { type: string, format: date }
 *     responses:
 *       200:
 *         description: Saved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/RoutineItem' }
 *       401: { description: "Unauthorized" }
 *       404: { description: "Not found, or someone else's" }
 *       409: { description: "It was taken out of the routine (ROUTINE_ITEM_ARCHIVED)" }
 *       422: { description: "Validation error" }
 */
router.post(
  '/items/:id/resume',
  authenticate,
  validate(fromDaySchema),
  controller.fromDay('resumeItem')
);

/**
 * @openapi
 * /v1/routine/items/{id}/archive:
 *   post:
 *     tags: [Routine]
 *     summary: "Take an item out of the routine"
 *     description: >-
 *       Its days and goals are kept, that day's too if something was already done on it.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - { in: path, name: id, required: true, schema: { type: string } }
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [from]
 *             properties:
 *               from: { type: string, format: date }
 *     responses:
 *       200:
 *         description: Saved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/RoutineItem' }
 *       401: { description: "Unauthorized" }
 *       404: { description: "Not found, or someone else's" }
 *       422: { description: "Validation error" }
 */
router.post(
  '/items/:id/archive',
  authenticate,
  validate(fromDaySchema),
  controller.fromDay('archiveItem')
);

/**
 * @openapi
 * /v1/routine/items/{id}/unarchive:
 *   post:
 *     tags: [Routine]
 *     summary: "Bring an item back into the routine"
 *     description: >-
 *       It starts again from the day given, at the size it had.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - { in: path, name: id, required: true, schema: { type: string } }
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [from]
 *             properties:
 *               from: { type: string, format: date }
 *     responses:
 *       200:
 *         description: Saved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/RoutineItem' }
 *       401: { description: "Unauthorized" }
 *       404: { description: "Not found, or someone else's" }
 *       409: { description: "The five prayers are already in the routine (ROUTINE_PRAYERS_EXIST)" }
 *       422: { description: "Validation error" }
 */
router.post(
  '/items/:id/unarchive',
  authenticate,
  validate(fromDaySchema),
  controller.fromDay('unarchiveItem')
);

/**
 * @openapi
 * /v1/routine/items/{id}:
 *   delete:
 *     tags: [Routine]
 *     summary: "Delete an item added by mistake"
 *     description: >-
 *       Only an item with no days ticked and no goals; archive any other.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - { in: path, name: id, required: true, schema: { type: string } }
 *     responses:
 *       204: { description: Done }
 *       401: { description: "Unauthorized" }
 *       404: { description: "Not found, or someone else's" }
 *       409: { description: "It has days or goals on it (ITEM_IN_USE)" }
 *       422: { description: "Validation error" }
 */
router.delete('/items/:id', authenticate, validate(idSchema), controller.deleteItem);

/**
 * @openapi
 * /v1/routine/items/{id}/days/{date}:
 *   put:
 *     tags: [Routine]
 *     summary: "Tick an item on a day"
 *     description: >-
 *       Sets the day as a whole, so sending it again changes nothing. amount is on top of what was
 *       logged elsewhere (a Quran or dhikr log counts by itself). An amount of 0 with no steps
 *       clears the day. An item counted by steps takes steps only, any other amount only. With raise,
 *       a day that already holds more keeps it: for a tick made without having read the day.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - { in: path, name: id, required: true, schema: { type: string } }
 *       - { in: path, name: date, required: true, schema: { type: string, format: date } }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             properties:
 *               amount: { type: integer, minimum: 0, maximum: 100000 }
 *               steps: { type: array, maxItems: 20, items: { type: string } }
 *               raise: { type: boolean, default: false }
 *     responses:
 *       200:
 *         description: Saved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/RoutineEntry' }
 *       400: { description: "The five prayers are logged as prayers (ROUTINE_PRAYERS_ARE_LOGGED)" }
 *       401: { description: "Unauthorized" }
 *       404: { description: "Not found, or someone else's" }
 *       422: { description: "Validation error" }
 */
router.put('/items/:id/days/:date', authenticate, validate(setDaySchema), controller.setDay);

/**
 * @openapi
 * /v1/routine/items/{id}/days/{date}:
 *   delete:
 *     tags: [Routine]
 *     summary: "Clear an item's day"
 *     description: >-
 *       Clearing a day that holds nothing succeeds too.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - { in: path, name: id, required: true, schema: { type: string } }
 *       - { in: path, name: date, required: true, schema: { type: string, format: date } }
 *     responses:
 *       204: { description: Done }
 *       401: { description: "Unauthorized" }
 *       404: { description: "Not found, or someone else's" }
 *       422: { description: "Validation error" }
 */
router.delete('/items/:id/days/:date', authenticate, validate(clearDaySchema), controller.clearDay);

/**
 * @openapi
 * /v1/routine/goals:
 *   get:
 *     tags: [Routine]
 *     summary: "List goals"
 *     description: >-
 *       Newest first, each with how far it has come and the day each milestone was reached, worked
 *       out from what was logged.
 *     security: [{ BearerAuth: [] }]
 *     responses:
 *       200:
 *         description: Retrieved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { type: array, items: { $ref: '#/components/schemas/Goal' } }
 *       401: { description: "Unauthorized" }
 */
router.get('/goals', authenticate, controller.listGoals);

/**
 * @openapi
 * /v1/routine/goals:
 *   post:
 *     tags: [Routine]
 *     summary: "Set a goal"
 *     description: >-
 *       KEEP and REACH need itemId and target; STEPS needs steps.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IdempotencyKey'
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [kind, title, startDate]
 *             properties:
 *               kind: { type: string, enum: [KEEP, REACH, STEPS] }
 *               title: { type: string, minLength: 1, maxLength: 120 }
 *               itemId: { type: string }
 *               target: { type: integer, minimum: 1 }
 *               startDate: { type: string, format: date }
 *               endDate: { type: string, format: date, nullable: true }
 *               steps: { type: array, maxItems: 30, items: { $ref: '#/components/schemas/GoalStep' } }
 *     responses:
 *       201:
 *         description: Saved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/Goal' }
 *       400: { description: "A total of something that isn't counted (GOAL_NEEDS_AMOUNT) or too many goals (GOALS_FULL)" }
 *       401: { description: "Unauthorized" }
 *       404: { description: "The routine item was not found" }
 *       422: { description: "Validation error" }
 */
router.post('/goals', authenticate, validate(createGoalSchema), controller.createGoal);

/**
 * @openapi
 * /v1/routine/goals/{id}:
 *   put:
 *     tags: [Routine]
 *     summary: "Change a goal"
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - { in: path, name: id, required: true, schema: { type: string } }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             properties:
 *               title: { type: string, minLength: 1, maxLength: 120 }
 *               target: { type: integer, minimum: 1 }
 *               endDate: { type: string, format: date, nullable: true }
 *               steps: { type: array, maxItems: 30, items: { $ref: '#/components/schemas/GoalStep' } }
 *     responses:
 *       200:
 *         description: Saved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/Goal' }
 *       400: { description: "The end date is before the start (GOAL_ENDS_BEFORE_START), more than 366 days on (GOAL_TOO_LONG) or leaves too few days (GOAL_TOO_FEW_DAYS)" }
 *       401: { description: "Unauthorized" }
 *       404: { description: "Not found, or someone else's" }
 *       422: { description: "Validation error" }
 */
router.put('/goals/:id', authenticate, validate(updateGoalSchema), controller.updateGoal);

/**
 * @openapi
 * /v1/routine/goals/{id}/end:
 *   put:
 *     tags: [Routine]
 *     summary: "Let a goal go, or take it up again"
 *     description: >-
 *       A day lets it go; null takes it up again.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - { in: path, name: id, required: true, schema: { type: string } }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [endedOn]
 *             properties:
 *               endedOn: { type: string, format: date, nullable: true }
 *     responses:
 *       200:
 *         description: Saved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/Goal' }
 *       401: { description: "Unauthorized" }
 *       404: { description: "Not found, or someone else's" }
 *       422: { description: "Validation error" }
 */
router.put('/goals/:id/end', authenticate, validate(endGoalSchema), controller.endGoal);

/**
 * @openapi
 * /v1/routine/goals/{id}/steps/{stepId}:
 *   put:
 *     tags: [Routine]
 *     summary: "Tick one of your own milestones, or clear it"
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - { in: path, name: id, required: true, schema: { type: string } }
 *       - { in: path, name: stepId, required: true, schema: { type: string } }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [doneOn]
 *             properties:
 *               doneOn: { type: string, format: date, nullable: true }
 *     responses:
 *       200:
 *         description: Saved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/Goal' }
 *       401: { description: "Unauthorized" }
 *       404: { description: "Not found, or someone else's" }
 *       422: { description: "Validation error" }
 */
router.put(
  '/goals/:id/steps/:stepId',
  authenticate,
  validate(goalStepDoneSchema),
  controller.setGoalStep
);

/**
 * @openapi
 * /v1/routine/goals/{id}:
 *   delete:
 *     tags: [Routine]
 *     summary: "Delete a goal"
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - { in: path, name: id, required: true, schema: { type: string } }
 *     responses:
 *       204: { description: Done }
 *       401: { description: "Unauthorized" }
 *       404: { description: "Not found, or someone else's" }
 *       422: { description: "Validation error" }
 */
router.delete('/goals/:id', authenticate, validate(idSchema), controller.deleteGoal);

export default router;
