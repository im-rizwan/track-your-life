import { Router } from 'express';
import { CustomizationController } from './customization.controller';
import { authenticate } from '../../core/middleware/auth.middleware';
import { validate } from '../../core/middleware/validator';
import { createSimpleItemSchema } from './dto/create-simple-item.dto';
import { updateSimpleItemSchema } from './dto/update-simple-item.dto';
import { createOtherPrayerTypeSchema } from './dto/create-other-prayer-type.dto';
import { updateOtherPrayerTypeSchema } from './dto/update-other-prayer-type.dto';
import { createSkillSchema } from './dto/create-skill.dto';
import { updateSkillSchema } from './dto/update-skill.dto';
import { createSkillTopicSchema } from './dto/create-skill-topic.dto';
import { updateSkillTopicSchema } from './dto/update-skill-topic.dto';
import { createIntentionSchema } from './dto/create-intention.dto';
import { updateIntentionSchema } from './dto/update-intention.dto';
import { z } from 'zod';
import { cuidSchema } from '../../core/utils/common-schemas';

const router = Router();
const controller = new CustomizationController();

const idParamSchema = z.object({ params: z.object({ id: cuidSchema }) });
const skillIdParamSchema = z.object({ params: z.object({ skillId: cuidSchema }) });
const topicIdParamSchema = z.object({
  params: z.object({ skillId: cuidSchema, topicId: cuidSchema }),
});
// Lists leave archived items out unless includeArchived=true.
const includeArchivedQuery = z.object({
  includeArchived: z.enum(['true', 'false']).optional(),
});
const listQuerySchema = z.object({ query: includeArchivedQuery });
const topicListSchema = skillIdParamSchema.extend({ query: includeArchivedQuery });

// ─── Prayer Locations ──────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/customization/prayer-locations:
 *   get:
 *     tags: [Customization - Prayer Locations]
 *     summary: List prayer locations
 *     description: Returns system defaults (isDefault=true) merged with user's custom items. Each item has usageCount, the number of your logs that use it. Archived items are left out unless includeArchived=true.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IncludeArchived'
 *     responses:
 *       200:
 *         description: Prayer locations retrieved successfully
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: array
 *                   items: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 */
router.get(
  '/prayer-locations',
  authenticate,
  validate(listQuerySchema),
  controller.listPrayerLocations
);

/**
 * @openapi
 * /v1/customization/prayer-locations:
 *   post:
 *     tags: [Customization - Prayer Locations]
 *     summary: Create a custom prayer location
 *     security: [{ BearerAuth: [] }]
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100, example: University Prayer Room }
 *     responses:
 *       201: { description: Created successfully }
 *       401: { description: Unauthorized }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.post(
  '/prayer-locations',
  authenticate,
  validate(createSimpleItemSchema),
  controller.createPrayerLocation
);

/**
 * @openapi
 * /v1/customization/prayer-locations/{id}:
 *   put:
 *     tags: [Customization - Prayer Locations]
 *     summary: Update a custom prayer location
 *     description: Only user-created items can be updated. System defaults return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100 }
 *     responses:
 *       200: { description: Updated successfully }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.put(
  '/prayer-locations/:id',
  authenticate,
  validate(updateSimpleItemSchema),
  controller.updatePrayerLocation
);

/**
 * @openapi
 * /v1/customization/prayer-locations/{id}:
 *   delete:
 *     tags: [Customization - Prayer Locations]
 *     summary: Delete a custom prayer location
 *     description: Only user-created items can be deleted. Items referenced in tracking logs return 409.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       204: { description: Deleted successfully }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot delete system defaults }
 *       409: { description: "Item is used in your logs: code ITEM_IN_USE, details.usageCount says how many and details.canArchive is true unless the item is already archived, so archive it instead" }
 */
router.delete(
  '/prayer-locations/:id',
  authenticate,
  validate(idParamSchema),
  controller.deletePrayerLocation
);

/**
 * @openapi
 * /v1/customization/prayer-locations/{id}/archive:
 *   post:
 *     tags: [Customization - Prayer Locations]
 *     summary: Archive a custom prayer location
 *     description: Hides the prayer location from lists and pickers but keeps it on your logs, which stay readable and editable; new logs can't use it (422 ITEM_ARCHIVED). Archiving an archived prayer location changes nothing. Only your own items can be archived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt set
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/prayer-locations/:id/archive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('prayerLocation', true)
);

/**
 * @openapi
 * /v1/customization/prayer-locations/{id}/unarchive:
 *   post:
 *     tags: [Customization - Prayer Locations]
 *     summary: Unarchive a custom prayer location
 *     description: Puts an archived prayer location back in lists and pickers so new logs can use it again. Unarchiving a prayer location that is not archived changes nothing. Only your own items can be unarchived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt null
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/prayer-locations/:id/unarchive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('prayerLocation', false)
);

// ─── Other Prayer Types ────────────────────────────────────────────────────────

/**
 * @openapi
 * /v1/customization/other-prayer-types:
 *   get:
 *     tags: [Customization - Other Prayer Types]
 *     summary: List other prayer types
 *     description: Returns system defaults (Tahajjud, Duha, Witr, etc.) merged with user's custom types. Each item has usageCount, the number of your logs that use it. Archived items are left out unless includeArchived=true.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IncludeArchived'
 *     responses:
 *       200:
 *         description: Other prayer types retrieved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: array
 *                   items:
 *                     type: object
 *                     properties:
 *                       id: { type: string }
 *                       name: { type: string, example: Tahajjud }
 *                       requiresRakahCount: { type: boolean }
 *                       isDefault: { type: boolean }
 *                       isActive: { type: boolean }
 *       401: { description: Unauthorized }
 */
router.get(
  '/other-prayer-types',
  authenticate,
  validate(listQuerySchema),
  controller.listOtherPrayerTypes
);

/**
 * @openapi
 * /v1/customization/other-prayer-types:
 *   post:
 *     tags: [Customization - Other Prayer Types]
 *     summary: Create a custom other prayer type
 *     security: [{ BearerAuth: [] }]
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name, requiresRakahCount]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100, example: Istikhara }
 *               requiresRakahCount: { type: boolean, example: true }
 *     responses:
 *       201: { description: Created successfully }
 *       401: { description: Unauthorized }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.post(
  '/other-prayer-types',
  authenticate,
  validate(createOtherPrayerTypeSchema),
  controller.createOtherPrayerType
);

/**
 * @openapi
 * /v1/customization/other-prayer-types/{id}:
 *   put:
 *     tags: [Customization - Other Prayer Types]
 *     summary: Update a custom other prayer type
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100 }
 *               requiresRakahCount: { type: boolean }
 *     responses:
 *       200: { description: Updated successfully }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.put(
  '/other-prayer-types/:id',
  authenticate,
  validate(updateOtherPrayerTypeSchema),
  controller.updateOtherPrayerType
);

/**
 * @openapi
 * /v1/customization/other-prayer-types/{id}:
 *   delete:
 *     tags: [Customization - Other Prayer Types]
 *     summary: Delete a custom other prayer type
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       204: { description: Deleted successfully }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot delete system defaults }
 *       409: { description: "Item is used in your logs: code ITEM_IN_USE, details.usageCount says how many and details.canArchive is true unless the item is already archived, so archive it instead" }
 */
router.delete(
  '/other-prayer-types/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteOtherPrayerType
);

/**
 * @openapi
 * /v1/customization/other-prayer-types/{id}/archive:
 *   post:
 *     tags: [Customization - Other Prayer Types]
 *     summary: Archive a custom other prayer type
 *     description: Hides the other prayer type from lists and pickers but keeps it on your logs, which stay readable and editable; new logs can't use it (422 ITEM_ARCHIVED). Archiving an archived other prayer type changes nothing. Only your own items can be archived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt set
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/other-prayer-types/:id/archive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('otherPrayerType', true)
);

/**
 * @openapi
 * /v1/customization/other-prayer-types/{id}/unarchive:
 *   post:
 *     tags: [Customization - Other Prayer Types]
 *     summary: Unarchive a custom other prayer type
 *     description: Puts an archived other prayer type back in lists and pickers so new logs can use it again. Unarchiving a other prayer type that is not archived changes nothing. Only your own items can be unarchived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt null
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/other-prayer-types/:id/unarchive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('otherPrayerType', false)
);

// ─── Dhikr Types ───────────────────────────────────────────────────────────────

/** @openapi
 * /v1/customization/dhikr-types:
 *   get:
 *     tags: [Customization - Dhikr Types]
 *     summary: List dhikr types
 *     description: >-
 *       Returns system defaults merged with user's custom dhikr types. Built-in
 *       dhikr types carry arabicText, the Arabic shown on the counter; items
 *       people add have arabicText null. Each item has usageCount, the number
 *       of your logs that use it. Archived items are left out unless
 *       includeArchived=true.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IncludeArchived'
 *     responses:
 *       200:
 *         description: Dhikr types retrieved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: array
 *                   items:
 *                     allOf:
 *                       - $ref: '#/components/schemas/CustomizationItem'
 *                       - type: object
 *                         properties:
 *                           arabicText:
 *                             type: string
 *                             nullable: true
 *                             example: سُبْحَانَ اللَّهِ
 *       401: { description: Unauthorized }
 */
router.get('/dhikr-types', authenticate, validate(listQuerySchema), controller.listDhikrTypes);

/** @openapi
 * /v1/customization/dhikr-types:
 *   post:
 *     tags: [Customization - Dhikr Types]
 *     summary: Create a custom dhikr type
 *     security: [{ BearerAuth: [] }]
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100, example: Istighfar }
 *     responses:
 *       201: { description: Created }
 *       401: { description: Unauthorized }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.post(
  '/dhikr-types',
  authenticate,
  validate(createSimpleItemSchema),
  controller.createDhikrType
);

/** @openapi
 * /v1/customization/dhikr-types/{id}:
 *   put:
 *     tags: [Customization - Dhikr Types]
 *     summary: Update a custom dhikr type
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100 }
 *     responses:
 *       200: { description: Updated }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.put(
  '/dhikr-types/:id',
  authenticate,
  validate(updateSimpleItemSchema),
  controller.updateDhikrType
);

/** @openapi
 * /v1/customization/dhikr-types/{id}:
 *   delete:
 *     tags: [Customization - Dhikr Types]
 *     summary: Delete a custom dhikr type
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot delete system defaults }
 *       409: { description: "Item is used in your logs: code ITEM_IN_USE, details.usageCount says how many and details.canArchive is true unless the item is already archived, so archive it instead" }
 */
router.delete(
  '/dhikr-types/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteDhikrType
);

/**
 * @openapi
 * /v1/customization/dhikr-types/{id}/archive:
 *   post:
 *     tags: [Customization - Dhikr Types]
 *     summary: Archive a custom dhikr type
 *     description: Hides the dhikr type from lists and pickers but keeps it on your logs, which stay readable and editable; new logs can't use it (422 ITEM_ARCHIVED). Archiving an archived dhikr type changes nothing. Only your own items can be archived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt set
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/dhikr-types/:id/archive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('dhikrType', true)
);

/**
 * @openapi
 * /v1/customization/dhikr-types/{id}/unarchive:
 *   post:
 *     tags: [Customization - Dhikr Types]
 *     summary: Unarchive a custom dhikr type
 *     description: Puts an archived dhikr type back in lists and pickers so new logs can use it again. Unarchiving a dhikr type that is not archived changes nothing. Only your own items can be unarchived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt null
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/dhikr-types/:id/unarchive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('dhikrType', false)
);

// ─── Fasting Types ─────────────────────────────────────────────────────────────

/** @openapi
 * /v1/customization/fasting-types:
 *   get:
 *     tags: [Customization - Fasting Types]
 *     summary: List fasting types
 *     description: Returns system defaults merged with user's custom fasting types. Each item has usageCount, the number of your logs that use it. Archived items are left out unless includeArchived=true.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IncludeArchived'
 *     responses:
 *       200: { description: Fasting types retrieved }
 *       401: { description: Unauthorized }
 */
router.get('/fasting-types', authenticate, validate(listQuerySchema), controller.listFastingTypes);

/** @openapi
 * /v1/customization/fasting-types:
 *   post:
 *     tags: [Customization - Fasting Types]
 *     summary: Create a custom fasting type
 *     security: [{ BearerAuth: [] }]
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100, example: Shawwal Fasting }
 *     responses:
 *       201: { description: Created }
 *       401: { description: Unauthorized }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.post(
  '/fasting-types',
  authenticate,
  validate(createSimpleItemSchema),
  controller.createFastingType
);

/** @openapi
 * /v1/customization/fasting-types/{id}:
 *   put:
 *     tags: [Customization - Fasting Types]
 *     summary: Update a custom fasting type
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100 }
 *     responses:
 *       200: { description: Updated }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.put(
  '/fasting-types/:id',
  authenticate,
  validate(updateSimpleItemSchema),
  controller.updateFastingType
);

/** @openapi
 * /v1/customization/fasting-types/{id}:
 *   delete:
 *     tags: [Customization - Fasting Types]
 *     summary: Delete a custom fasting type
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot delete system defaults }
 *       409: { description: "Item is used in your logs: code ITEM_IN_USE, details.usageCount says how many and details.canArchive is true unless the item is already archived, so archive it instead" }
 */
router.delete(
  '/fasting-types/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteFastingType
);

/**
 * @openapi
 * /v1/customization/fasting-types/{id}/archive:
 *   post:
 *     tags: [Customization - Fasting Types]
 *     summary: Archive a custom fasting type
 *     description: Hides the fasting type from lists and pickers but keeps it on your logs, which stay readable and editable; new logs can't use it (422 ITEM_ARCHIVED). Archiving an archived fasting type changes nothing. Only your own items can be archived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt set
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/fasting-types/:id/archive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('fastingType', true)
);

/**
 * @openapi
 * /v1/customization/fasting-types/{id}/unarchive:
 *   post:
 *     tags: [Customization - Fasting Types]
 *     summary: Unarchive a custom fasting type
 *     description: Puts an archived fasting type back in lists and pickers so new logs can use it again. Unarchiving a fasting type that is not archived changes nothing. Only your own items can be unarchived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt null
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/fasting-types/:id/unarchive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('fastingType', false)
);

// ─── Charity Types ─────────────────────────────────────────────────────────────

/** @openapi
 * /v1/customization/charity-types:
 *   get:
 *     tags: [Customization - Charity Types]
 *     summary: List charity types
 *     description: Returns system defaults merged with user's custom charity types. Each item has usageCount, the number of your logs that use it. Archived items are left out unless includeArchived=true.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IncludeArchived'
 *     responses:
 *       200: { description: Charity types retrieved }
 *       401: { description: Unauthorized }
 */
router.get('/charity-types', authenticate, validate(listQuerySchema), controller.listCharityTypes);

/** @openapi
 * /v1/customization/charity-types:
 *   post:
 *     tags: [Customization - Charity Types]
 *     summary: Create a custom charity type
 *     security: [{ BearerAuth: [] }]
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100, example: Waqf }
 *     responses:
 *       201: { description: Created }
 *       401: { description: Unauthorized }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.post(
  '/charity-types',
  authenticate,
  validate(createSimpleItemSchema),
  controller.createCharityType
);

/** @openapi
 * /v1/customization/charity-types/{id}:
 *   put:
 *     tags: [Customization - Charity Types]
 *     summary: Update a custom charity type
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100 }
 *     responses:
 *       200: { description: Updated }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.put(
  '/charity-types/:id',
  authenticate,
  validate(updateSimpleItemSchema),
  controller.updateCharityType
);

/** @openapi
 * /v1/customization/charity-types/{id}:
 *   delete:
 *     tags: [Customization - Charity Types]
 *     summary: Delete a custom charity type
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot delete system defaults }
 *       409: { description: "Item is used in your logs: code ITEM_IN_USE, details.usageCount says how many and details.canArchive is true unless the item is already archived, so archive it instead" }
 */
router.delete(
  '/charity-types/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteCharityType
);

/**
 * @openapi
 * /v1/customization/charity-types/{id}/archive:
 *   post:
 *     tags: [Customization - Charity Types]
 *     summary: Archive a custom charity type
 *     description: Hides the charity type from lists and pickers but keeps it on your logs, which stay readable and editable; new logs can't use it (422 ITEM_ARCHIVED). Archiving an archived charity type changes nothing. Only your own items can be archived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt set
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/charity-types/:id/archive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('charityType', true)
);

/**
 * @openapi
 * /v1/customization/charity-types/{id}/unarchive:
 *   post:
 *     tags: [Customization - Charity Types]
 *     summary: Unarchive a custom charity type
 *     description: Puts an archived charity type back in lists and pickers so new logs can use it again. Unarchiving a charity type that is not archived changes nothing. Only your own items can be unarchived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt null
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/charity-types/:id/unarchive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('charityType', false)
);

// ─── Islamic Study Subjects ────────────────────────────────────────────────────

/** @openapi
 * /v1/customization/islamic-study-subjects:
 *   get:
 *     tags: [Customization - Islamic Study Subjects]
 *     summary: List Islamic study subjects
 *     description: Returns system defaults merged with user's custom subjects. Each item has usageCount, the number of your logs that use it. Archived items are left out unless includeArchived=true.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IncludeArchived'
 *     responses:
 *       200: { description: Islamic study subjects retrieved }
 *       401: { description: Unauthorized }
 */
router.get(
  '/islamic-study-subjects',
  authenticate,
  validate(listQuerySchema),
  controller.listIslamicStudySubjects
);

/** @openapi
 * /v1/customization/islamic-study-subjects:
 *   post:
 *     tags: [Customization - Islamic Study Subjects]
 *     summary: Create a custom Islamic study subject
 *     security: [{ BearerAuth: [] }]
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100, example: Usul al-Fiqh }
 *     responses:
 *       201: { description: Created }
 *       401: { description: Unauthorized }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.post(
  '/islamic-study-subjects',
  authenticate,
  validate(createSimpleItemSchema),
  controller.createIslamicStudySubject
);

/** @openapi
 * /v1/customization/islamic-study-subjects/{id}:
 *   put:
 *     tags: [Customization - Islamic Study Subjects]
 *     summary: Update a custom Islamic study subject
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100 }
 *     responses:
 *       200: { description: Updated }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.put(
  '/islamic-study-subjects/:id',
  authenticate,
  validate(updateSimpleItemSchema),
  controller.updateIslamicStudySubject
);

/** @openapi
 * /v1/customization/islamic-study-subjects/{id}:
 *   delete:
 *     tags: [Customization - Islamic Study Subjects]
 *     summary: Delete a custom Islamic study subject
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot delete system defaults }
 *       409: { description: "Item is used in your logs: code ITEM_IN_USE, details.usageCount says how many and details.canArchive is true unless the item is already archived, so archive it instead" }
 */
router.delete(
  '/islamic-study-subjects/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteIslamicStudySubject
);

/**
 * @openapi
 * /v1/customization/islamic-study-subjects/{id}/archive:
 *   post:
 *     tags: [Customization - Islamic Study Subjects]
 *     summary: Archive a custom Islamic study subject
 *     description: Hides the Islamic study subject from lists and pickers but keeps it on your logs, which stay readable and editable; new logs can't use it (422 ITEM_ARCHIVED). Archiving an archived Islamic study subject changes nothing. Only your own items can be archived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt set
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/islamic-study-subjects/:id/archive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('islamicStudySubject', true)
);

/**
 * @openapi
 * /v1/customization/islamic-study-subjects/{id}/unarchive:
 *   post:
 *     tags: [Customization - Islamic Study Subjects]
 *     summary: Unarchive a custom Islamic study subject
 *     description: Puts an archived Islamic study subject back in lists and pickers so new logs can use it again. Unarchiving a Islamic study subject that is not archived changes nothing. Only your own items can be unarchived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt null
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/islamic-study-subjects/:id/unarchive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('islamicStudySubject', false)
);

// ─── Study Modes ───────────────────────────────────────────────────────────────

/** @openapi
 * /v1/customization/study-modes:
 *   get:
 *     tags: [Customization - Study Modes]
 *     summary: List study modes
 *     description: Returns system defaults merged with user's custom study modes. Each item has usageCount, the number of your logs that use it. Archived items are left out unless includeArchived=true.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IncludeArchived'
 *     responses:
 *       200: { description: Study modes retrieved }
 *       401: { description: Unauthorized }
 */
router.get('/study-modes', authenticate, validate(listQuerySchema), controller.listStudyModes);

/** @openapi
 * /v1/customization/study-modes:
 *   post:
 *     tags: [Customization - Study Modes]
 *     summary: Create a custom study mode
 *     security: [{ BearerAuth: [] }]
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100, example: Online Course }
 *     responses:
 *       201: { description: Created }
 *       401: { description: Unauthorized }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.post(
  '/study-modes',
  authenticate,
  validate(createSimpleItemSchema),
  controller.createStudyMode
);

/** @openapi
 * /v1/customization/study-modes/{id}:
 *   put:
 *     tags: [Customization - Study Modes]
 *     summary: Update a custom study mode
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100 }
 *     responses:
 *       200: { description: Updated }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.put(
  '/study-modes/:id',
  authenticate,
  validate(updateSimpleItemSchema),
  controller.updateStudyMode
);

/** @openapi
 * /v1/customization/study-modes/{id}:
 *   delete:
 *     tags: [Customization - Study Modes]
 *     summary: Delete a custom study mode
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot delete system defaults }
 *       409: { description: "Item is used in your logs: code ITEM_IN_USE, details.usageCount says how many and details.canArchive is true unless the item is already archived, so archive it instead" }
 */
router.delete(
  '/study-modes/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteStudyMode
);

/**
 * @openapi
 * /v1/customization/study-modes/{id}/archive:
 *   post:
 *     tags: [Customization - Study Modes]
 *     summary: Archive a custom study mode
 *     description: Hides the study mode from lists and pickers but keeps it on your logs, which stay readable and editable; new logs can't use it (422 ITEM_ARCHIVED). Archiving an archived study mode changes nothing. Only your own items can be archived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt set
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/study-modes/:id/archive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('studyMode', true)
);

/**
 * @openapi
 * /v1/customization/study-modes/{id}/unarchive:
 *   post:
 *     tags: [Customization - Study Modes]
 *     summary: Unarchive a custom study mode
 *     description: Puts an archived study mode back in lists and pickers so new logs can use it again. Unarchiving a study mode that is not archived changes nothing. Only your own items can be unarchived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt null
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/study-modes/:id/unarchive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('studyMode', false)
);

// ─── Fitness Activities ────────────────────────────────────────────────────────

/** @openapi
 * /v1/customization/fitness-activities:
 *   get:
 *     tags: [Customization - Fitness Activities]
 *     summary: List fitness activities
 *     description: Returns system defaults merged with user's custom fitness activities. Each item has usageCount, the number of your logs that use it. Archived items are left out unless includeArchived=true.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IncludeArchived'
 *     responses:
 *       200: { description: Fitness activities retrieved }
 *       401: { description: Unauthorized }
 */
router.get(
  '/fitness-activities',
  authenticate,
  validate(listQuerySchema),
  controller.listFitnessActivities
);

/** @openapi
 * /v1/customization/fitness-activities:
 *   post:
 *     tags: [Customization - Fitness Activities]
 *     summary: Create a custom fitness activity
 *     security: [{ BearerAuth: [] }]
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100, example: Swimming }
 *     responses:
 *       201: { description: Created }
 *       401: { description: Unauthorized }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.post(
  '/fitness-activities',
  authenticate,
  validate(createSimpleItemSchema),
  controller.createFitnessActivity
);

/** @openapi
 * /v1/customization/fitness-activities/{id}:
 *   put:
 *     tags: [Customization - Fitness Activities]
 *     summary: Update a custom fitness activity
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100 }
 *     responses:
 *       200: { description: Updated }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.put(
  '/fitness-activities/:id',
  authenticate,
  validate(updateSimpleItemSchema),
  controller.updateFitnessActivity
);

/** @openapi
 * /v1/customization/fitness-activities/{id}:
 *   delete:
 *     tags: [Customization - Fitness Activities]
 *     summary: Delete a custom fitness activity
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot delete system defaults }
 *       409: { description: "Item is used in your logs: code ITEM_IN_USE, details.usageCount says how many and details.canArchive is true unless the item is already archived, so archive it instead" }
 */
router.delete(
  '/fitness-activities/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteFitnessActivity
);

/**
 * @openapi
 * /v1/customization/fitness-activities/{id}/archive:
 *   post:
 *     tags: [Customization - Fitness Activities]
 *     summary: Archive a custom fitness activity
 *     description: Hides the fitness activity from lists and pickers but keeps it on your logs, which stay readable and editable; new logs can't use it (422 ITEM_ARCHIVED). Archiving an archived fitness activity changes nothing. Only your own items can be archived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt set
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/fitness-activities/:id/archive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('fitnessActivity', true)
);

/**
 * @openapi
 * /v1/customization/fitness-activities/{id}/unarchive:
 *   post:
 *     tags: [Customization - Fitness Activities]
 *     summary: Unarchive a custom fitness activity
 *     description: Puts an archived fitness activity back in lists and pickers so new logs can use it again. Unarchiving a fitness activity that is not archived changes nothing. Only your own items can be unarchived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt null
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/fitness-activities/:id/unarchive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('fitnessActivity', false)
);

// ─── Nutrition Foods ───────────────────────────────────────────────────────────

/** @openapi
 * /v1/customization/nutrition-foods:
 *   get:
 *     tags: [Customization - Nutrition Foods]
 *     summary: List nutrition foods
 *     description: Returns system defaults merged with user's custom nutrition foods. Each item has usageCount, the number of your logs that use it. Archived items are left out unless includeArchived=true.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IncludeArchived'
 *     responses:
 *       200: { description: Nutrition foods retrieved }
 *       401: { description: Unauthorized }
 */
router.get(
  '/nutrition-foods',
  authenticate,
  validate(listQuerySchema),
  controller.listNutritionFoods
);

/** @openapi
 * /v1/customization/nutrition-foods:
 *   post:
 *     tags: [Customization - Nutrition Foods]
 *     summary: Create a custom nutrition food
 *     security: [{ BearerAuth: [] }]
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100, example: Dates }
 *     responses:
 *       201: { description: Created }
 *       401: { description: Unauthorized }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.post(
  '/nutrition-foods',
  authenticate,
  validate(createSimpleItemSchema),
  controller.createNutritionFood
);

/** @openapi
 * /v1/customization/nutrition-foods/{id}:
 *   put:
 *     tags: [Customization - Nutrition Foods]
 *     summary: Update a custom nutrition food
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100 }
 *     responses:
 *       200: { description: Updated }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.put(
  '/nutrition-foods/:id',
  authenticate,
  validate(updateSimpleItemSchema),
  controller.updateNutritionFood
);

/** @openapi
 * /v1/customization/nutrition-foods/{id}:
 *   delete:
 *     tags: [Customization - Nutrition Foods]
 *     summary: Delete a custom nutrition food
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot delete system defaults }
 *       409: { description: "Item is used in your logs: code ITEM_IN_USE, details.usageCount says how many and details.canArchive is true unless the item is already archived, so archive it instead" }
 */
router.delete(
  '/nutrition-foods/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteNutritionFood
);

/**
 * @openapi
 * /v1/customization/nutrition-foods/{id}/archive:
 *   post:
 *     tags: [Customization - Nutrition Foods]
 *     summary: Archive a custom nutrition food
 *     description: Hides the nutrition food from lists and pickers but keeps it on your logs, which stay readable and editable; new logs can't use it (422 ITEM_ARCHIVED). Archiving an archived nutrition food changes nothing. Only your own items can be archived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt set
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/nutrition-foods/:id/archive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('nutritionFood', true)
);

/**
 * @openapi
 * /v1/customization/nutrition-foods/{id}/unarchive:
 *   post:
 *     tags: [Customization - Nutrition Foods]
 *     summary: Unarchive a custom nutrition food
 *     description: Puts an archived nutrition food back in lists and pickers so new logs can use it again. Unarchiving a nutrition food that is not archived changes nothing. Only your own items can be unarchived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt null
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/nutrition-foods/:id/unarchive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('nutritionFood', false)
);

// ─── Fitrah Practices ──────────────────────────────────────────────────────────

/** @openapi
 * /v1/customization/fitrah-practices:
 *   get:
 *     tags: [Customization - Fitrah Practices]
 *     summary: List fitrah practices
 *     description: Returns system defaults merged with user's custom fitrah practices. Each item has usageCount, the number of your logs that use it. Archived items are left out unless includeArchived=true.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IncludeArchived'
 *     responses:
 *       200: { description: Fitrah practices retrieved }
 *       401: { description: Unauthorized }
 */
router.get(
  '/fitrah-practices',
  authenticate,
  validate(listQuerySchema),
  controller.listFitrahPractices
);

/** @openapi
 * /v1/customization/fitrah-practices:
 *   post:
 *     tags: [Customization - Fitrah Practices]
 *     summary: Create a custom fitrah practice
 *     security: [{ BearerAuth: [] }]
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100, example: Miswak }
 *     responses:
 *       201: { description: Created }
 *       401: { description: Unauthorized }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.post(
  '/fitrah-practices',
  authenticate,
  validate(createSimpleItemSchema),
  controller.createFitrahPractice
);

/** @openapi
 * /v1/customization/fitrah-practices/{id}:
 *   put:
 *     tags: [Customization - Fitrah Practices]
 *     summary: Update a custom fitrah practice
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100 }
 *     responses:
 *       200: { description: Updated }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 *       409: { description: "The name is already used, ignoring case, by one of your items or a built-in item. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.put(
  '/fitrah-practices/:id',
  authenticate,
  validate(updateSimpleItemSchema),
  controller.updateFitrahPractice
);

/** @openapi
 * /v1/customization/fitrah-practices/{id}:
 *   delete:
 *     tags: [Customization - Fitrah Practices]
 *     summary: Delete a custom fitrah practice
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot delete system defaults }
 *       409: { description: "Item is used in your logs: code ITEM_IN_USE, details.usageCount says how many and details.canArchive is true unless the item is already archived, so archive it instead" }
 */
router.delete(
  '/fitrah-practices/:id',
  authenticate,
  validate(idParamSchema),
  controller.deleteFitrahPractice
);

/**
 * @openapi
 * /v1/customization/fitrah-practices/{id}/archive:
 *   post:
 *     tags: [Customization - Fitrah Practices]
 *     summary: Archive a custom fitrah practice
 *     description: Hides the fitrah practice from lists and pickers but keeps it on your logs, which stay readable and editable; new logs can't use it (422 ITEM_ARCHIVED). Archiving an archived fitrah practice changes nothing. Only your own items can be archived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt set
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/fitrah-practices/:id/archive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('fitrahPractice', true)
);

/**
 * @openapi
 * /v1/customization/fitrah-practices/{id}/unarchive:
 *   post:
 *     tags: [Customization - Fitrah Practices]
 *     summary: Unarchive a custom fitrah practice
 *     description: Puts an archived fitrah practice back in lists and pickers so new logs can use it again. Unarchiving a fitrah practice that is not archived changes nothing. Only your own items can be unarchived; built-in items return 403.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt null
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data: { $ref: '#/components/schemas/CustomizationItem' }
 *       401: { description: Unauthorized }
 *       403: { description: Cannot modify system defaults }
 *       404: { description: Not found }
 */
router.post(
  '/fitrah-practices/:id/unarchive',
  authenticate,
  validate(idParamSchema),
  controller.setListItemArchived('fitrahPractice', false)
);

// ─── Skills ────────────────────────────────────────────────────────────────────

/** @openapi
 * /v1/customization/skills:
 *   get:
 *     tags: [Customization - Skills]
 *     summary: List user's skills
 *     description: Returns all user-owned skills (no system defaults). Each item has usageCount, the number of your logs that use it. Archived items are left out unless includeArchived=true.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IncludeArchived'
 *     responses:
 *       200: { description: Skills retrieved }
 *       401: { description: Unauthorized }
 */
router.get('/skills', authenticate, validate(listQuerySchema), controller.listSkills);

/** @openapi
 * /v1/customization/skills:
 *   post:
 *     tags: [Customization - Skills]
 *     summary: Create a skill
 *     security: [{ BearerAuth: [] }]
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100, example: Arabic Language }
 *     responses:
 *       201: { description: Skill created }
 *       401: { description: Unauthorized }
 *       409: { description: "The name is already used, ignoring case, by another of your items. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.post('/skills', authenticate, validate(createSkillSchema), controller.createSkill);

/** @openapi
 * /v1/customization/skills/{id}:
 *   put:
 *     tags: [Customization - Skills]
 *     summary: Update a skill
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100 }
 *     responses:
 *       200: { description: Updated }
 *       401: { description: Unauthorized }
 *       404: { description: Skill not found }
 *       409: { description: "The name is already used, ignoring case, by another of your items. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.put('/skills/:id', authenticate, validate(updateSkillSchema), controller.updateSkill);

/** @openapi
 * /v1/customization/skills/{id}:
 *   delete:
 *     tags: [Customization - Skills]
 *     summary: Delete a skill
 *     description: Skills referenced in tracking logs cannot be deleted (409).
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Skill not found }
 *       409: { description: "Skill is used in your logs: code ITEM_IN_USE, details.usageCount says how many and details.canArchive is true unless the item is already archived, so archive it instead" }
 */
router.delete('/skills/:id', authenticate, validate(idParamSchema), controller.deleteSkill);

/**
 * @openapi
 * /v1/customization/skills/{id}/archive:
 *   post:
 *     tags: [Customization - Skills]
 *     summary: Archive a skill
 *     description: Hides the skill from lists and pickers but keeps it on your logs, which stay readable and editable; new logs can't use it (422 ITEM_ARCHIVED). Archiving an archived skill changes nothing.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt set
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: object
 *                   properties:
 *                     id: { type: string }
 *                     name: { type: string }
 *                     archivedAt: { type: string, format: date-time, nullable: true }
 *       401: { description: Unauthorized }
 *       404: { description: Skill not found }
 */
router.post(
  '/skills/:id/archive',
  authenticate,
  validate(idParamSchema),
  controller.setSkillArchived(true)
);

/**
 * @openapi
 * /v1/customization/skills/{id}/unarchive:
 *   post:
 *     tags: [Customization - Skills]
 *     summary: Unarchive a skill
 *     description: Puts an archived skill back in lists and pickers so new logs can use it again. Unarchiving a skill that is not archived changes nothing.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt null
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: object
 *                   properties:
 *                     id: { type: string }
 *                     name: { type: string }
 *                     archivedAt: { type: string, format: date-time, nullable: true }
 *       401: { description: Unauthorized }
 *       404: { description: Skill not found }
 */
router.post(
  '/skills/:id/unarchive',
  authenticate,
  validate(idParamSchema),
  controller.setSkillArchived(false)
);

// ─── Skill Topics (sub-resource) ───────────────────────────────────────────────

/** @openapi
 * /v1/customization/skills/{skillId}/topics:
 *   get:
 *     tags: [Customization - Skills]
 *     summary: List topics for a skill
 *     description: Each item has usageCount, the number of your logs that use it. Archived items are left out unless includeArchived=true.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: skillId
 *         required: true
 *         schema: { type: string }
 *         description: Parent skill ID
 *       - $ref: '#/components/parameters/IncludeArchived'
 *     responses:
 *       200:
 *         description: Skill topics retrieved
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: array
 *                   items:
 *                     type: object
 *                     properties:
 *                       id: { type: string }
 *                       name: { type: string, example: Nahw (Grammar) }
 *                       isPending: { type: boolean, example: true }
 *       401: { description: Unauthorized }
 *       404: { description: Skill not found }
 */
router.get(
  '/skills/:skillId/topics',
  authenticate,
  validate(topicListSchema),
  controller.listTopics
);

/** @openapi
 * /v1/customization/skills/{skillId}/topics:
 *   post:
 *     tags: [Customization - Skills]
 *     summary: Create a topic for a skill
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: skillId
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100, example: Nahw (Grammar) }
 *     responses:
 *       201: { description: Topic created }
 *       401: { description: Unauthorized }
 *       404: { description: Skill not found }
 *       409: { description: "The name is already used, ignoring case, by another topic in this skill. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.post(
  '/skills/:skillId/topics',
  authenticate,
  validate(createSkillTopicSchema),
  controller.createTopic
);

/** @openapi
 * /v1/customization/skills/{skillId}/topics/{topicId}:
 *   patch:
 *     tags: [Customization - Skills]
 *     summary: Update a skill topic
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: skillId
 *         required: true
 *         schema: { type: string }
 *       - in: path
 *         name: topicId
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 100 }
 *               isPending: { type: boolean }
 *     responses:
 *       200: { description: Topic updated }
 *       401: { description: Unauthorized }
 *       404: { description: Topic not found }
 *       409: { description: "The name is already used, ignoring case, by another topic in this skill. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error (name must be 2 to 100 characters) }
 */
router.patch(
  '/skills/:skillId/topics/:topicId',
  authenticate,
  validate(updateSkillTopicSchema),
  controller.updateTopic
);

/** @openapi
 * /v1/customization/skills/{skillId}/topics/{topicId}:
 *   delete:
 *     tags: [Customization - Skills]
 *     summary: Delete a skill topic
 *     description: Topics referenced in tracking logs cannot be deleted (409).
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: skillId
 *         required: true
 *         schema: { type: string }
 *       - in: path
 *         name: topicId
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       204: { description: Topic deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Topic not found }
 *       409: { description: "Topic is used in your logs: code ITEM_IN_USE, details.usageCount says how many and details.canArchive is true unless the item is already archived, so archive it instead" }
 */
router.delete(
  '/skills/:skillId/topics/:topicId',
  authenticate,
  validate(topicIdParamSchema),
  controller.deleteTopic
);

/**
 * @openapi
 * /v1/customization/skills/{skillId}/topics/{topicId}/archive:
 *   post:
 *     tags: [Customization - Skills]
 *     summary: Archive a skill topic
 *     description: Hides the skill topic from lists and pickers but keeps it on your logs, which stay readable and editable; new logs can't use it (422 ITEM_ARCHIVED). Archiving an archived skill topic changes nothing.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: skillId
 *         required: true
 *         schema: { type: string }
 *       - in: path
 *         name: topicId
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt set
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: object
 *                   properties:
 *                     id: { type: string }
 *                     name: { type: string }
 *                     archivedAt: { type: string, format: date-time, nullable: true }
 *       401: { description: Unauthorized }
 *       404: { description: Skill or topic not found }
 */
router.post(
  '/skills/:skillId/topics/:topicId/archive',
  authenticate,
  validate(topicIdParamSchema),
  controller.setTopicArchived(true)
);

/**
 * @openapi
 * /v1/customization/skills/{skillId}/topics/{topicId}/unarchive:
 *   post:
 *     tags: [Customization - Skills]
 *     summary: Unarchive a skill topic
 *     description: Puts an archived skill topic back in lists and pickers so new logs can use it again. Unarchiving a skill topic that is not archived changes nothing.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: skillId
 *         required: true
 *         schema: { type: string }
 *       - in: path
 *         name: topicId
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt null
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: object
 *                   properties:
 *                     id: { type: string }
 *                     name: { type: string }
 *                     archivedAt: { type: string, format: date-time, nullable: true }
 *       401: { description: Unauthorized }
 *       404: { description: Skill or topic not found }
 */
router.post(
  '/skills/:skillId/topics/:topicId/unarchive',
  authenticate,
  validate(topicIdParamSchema),
  controller.setTopicArchived(false)
);

// ─── Intentions ────────────────────────────────────────────────────────────────

/** @openapi
 * /v1/customization/intentions:
 *   get:
 *     tags: [Customization - Intentions]
 *     summary: List user's intentions
 *     description: Returns all user-owned intentions (no system defaults). Each item has usageCount, the number of your logs that use it. Archived items are left out unless includeArchived=true.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - $ref: '#/components/parameters/IncludeArchived'
 *     responses:
 *       200: { description: Intentions retrieved }
 *       401: { description: Unauthorized }
 */
router.get('/intentions', authenticate, validate(listQuerySchema), controller.listIntentions);

/** @openapi
 * /v1/customization/intentions:
 *   post:
 *     tags: [Customization - Intentions]
 *     summary: Create an intention
 *     security: [{ BearerAuth: [] }]
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 200, example: Seek knowledge for the sake of Allah }
 *     responses:
 *       201: { description: Intention created }
 *       401: { description: Unauthorized }
 *       409: { description: "The name is already used, ignoring case, by another of your items. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.post(
  '/intentions',
  authenticate,
  validate(createIntentionSchema),
  controller.createIntention
);

/** @openapi
 * /v1/customization/intentions/{id}:
 *   put:
 *     tags: [Customization - Intentions]
 *     summary: Update an intention
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     requestBody:
 *       required: true
 *       content:
 *         application/json:
 *           schema:
 *             type: object
 *             required: [name]
 *             properties:
 *               name: { type: string, minLength: 2, maxLength: 200 }
 *     responses:
 *       200: { description: Updated }
 *       401: { description: Unauthorized }
 *       404: { description: Intention not found }
 *       409: { description: "The name is already used, ignoring case, by another of your items. If one of your archived items holds the name, details.archived is true and details.id is that item, so unarchive it instead" }
 *       422: { description: Validation error }
 */
router.put(
  '/intentions/:id',
  authenticate,
  validate(updateIntentionSchema),
  controller.updateIntention
);

/** @openapi
 * /v1/customization/intentions/{id}:
 *   delete:
 *     tags: [Customization - Intentions]
 *     summary: Delete an intention
 *     description: Intentions referenced in tracking logs or tasks cannot be deleted (409).
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       204: { description: Deleted }
 *       401: { description: Unauthorized }
 *       404: { description: Intention not found }
 *       409: { description: "Intention is used in your logs: code ITEM_IN_USE, details.usageCount says how many and details.canArchive is true unless the item is already archived, so archive it instead" }
 */
router.delete('/intentions/:id', authenticate, validate(idParamSchema), controller.deleteIntention);

/**
 * @openapi
 * /v1/customization/intentions/{id}/archive:
 *   post:
 *     tags: [Customization - Intentions]
 *     summary: Archive a intention
 *     description: Hides the intention from lists and pickers but keeps it on your logs, which stay readable and editable; new logs can't use it (422 ITEM_ARCHIVED). Archiving an archived intention changes nothing.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt set
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: object
 *                   properties:
 *                     id: { type: string }
 *                     name: { type: string }
 *                     archivedAt: { type: string, format: date-time, nullable: true }
 *       401: { description: Unauthorized }
 *       404: { description: Intention not found }
 */
router.post(
  '/intentions/:id/archive',
  authenticate,
  validate(idParamSchema),
  controller.setIntentionArchived(true)
);

/**
 * @openapi
 * /v1/customization/intentions/{id}/unarchive:
 *   post:
 *     tags: [Customization - Intentions]
 *     summary: Unarchive a intention
 *     description: Puts an archived intention back in lists and pickers so new logs can use it again. Unarchiving a intention that is not archived changes nothing.
 *     security: [{ BearerAuth: [] }]
 *     parameters:
 *       - in: path
 *         name: id
 *         required: true
 *         schema: { type: string }
 *     responses:
 *       200:
 *         description: The item with archivedAt null
 *         content:
 *           application/json:
 *             schema:
 *               type: object
 *               properties:
 *                 success: { type: boolean, example: true }
 *                 data:
 *                   type: object
 *                   properties:
 *                     id: { type: string }
 *                     name: { type: string }
 *                     archivedAt: { type: string, format: date-time, nullable: true }
 *       401: { description: Unauthorized }
 *       404: { description: Intention not found }
 */
router.post(
  '/intentions/:id/unarchive',
  authenticate,
  validate(idParamSchema),
  controller.setIntentionArchived(false)
);

export default router;
