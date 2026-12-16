import { PrismaClientKnownRequestError } from '@prisma/client/runtime/library';
import {
  ArchivableItem,
  BuiltInListModel,
  CustomizationRepository,
  UsageModel,
} from './customization.repository';
import {
  AppError,
  ForbiddenError,
  NotFoundError,
  ConflictError,
} from '../../core/errors/app-error';
import { CreateSimpleItemDto } from './dto/create-simple-item.dto';
import { CreateOtherPrayerTypeDto } from './dto/create-other-prayer-type.dto';
import { UpdateOtherPrayerTypeDto } from './dto/update-other-prayer-type.dto';
import { CreateSkillTopicDto } from './dto/create-skill-topic.dto';
import { UpdateSkillTopicDto } from './dto/update-skill-topic.dto';

const CONFLICT_MSG = 'Cannot delete: item is referenced in existing tracking logs';
const DUPLICATE_MSG = 'An item with this name already exists';

// How each built-in list names its items in errors and messages.
export const LIST_ITEM_LABEL: Record<BuiltInListModel, string> = {
  prayerLocation: 'Prayer location',
  otherPrayerType: 'Other prayer type',
  dhikrType: 'Dhikr type',
  fastingType: 'Fasting type',
  charityType: 'Charity type',
  islamicStudySubject: 'Islamic study subject',
  studyMode: 'Study mode',
  fitnessActivity: 'Fitness activity',
  nutritionFood: 'Nutrition food',
  fitrahPractice: 'Fitrah practice',
};

/**
 * 409 for a name that's taken. When an archived item of the person's holds
 * the name, details say so and give its id, so the app can offer Unarchive.
 * The code and message stay the same either way.
 */
function duplicateError(clash: ArchivableItem): AppError {
  const details = clash.archivedAt ? { archived: true, id: clash.id } : undefined;
  return new AppError(409, DUPLICATE_MSG, true, undefined, details);
}

function handleUniqueError(error: unknown): never {
  if (error instanceof PrismaClientKnownRequestError && error.code === 'P2002') {
    throw new ConflictError(DUPLICATE_MSG);
  }
  throw error;
}

export class CustomizationService {
  private repo: CustomizationRepository;

  constructor() {
    this.repo = new CustomizationRepository();
  }

  // ─── Name clashes ───────────────────────────────────────────────────────────
  // Names are compared ignoring case, against the person's own items and the
  // built-in items they can see, so "home" can't sit next to the built-in "Home".

  /** Adds usageCount (this person's logs that use the item) to each item of a list. */
  private async withUsage<T extends { id: string }>(
    model: UsageModel,
    userId: string,
    items: T[]
  ): Promise<Array<T & { usageCount: number }>> {
    const counts = await this.repo.countUsage(
      model,
      userId,
      items.map((item) => item.id)
    );
    return items.map((item) => ({ ...item, usageCount: counts.get(item.id) ?? 0 }));
  }

  /**
   * How many of this person's logs stop the item being deleted. For a skill
   * that also counts logs that point at one of its topics under another
   * skill: deleting the skill deletes its topics, and the database refuses
   * that while a log uses one. The API no longer saves such a log, but older
   * data can hold one.
   */
  private async countBlockingUsage(model: UsageModel, id: string, userId: string): Promise<number> {
    if (model === 'skill') return this.repo.countSkillLogsBlockingDelete(id, userId);
    return (await this.repo.countUsage(model, userId, [id])).get(id) ?? 0;
  }

  /** 409 ITEM_IN_USE; canArchive is true only while the item isn't archived yet. */
  private inUseError(item: ArchivableItem, usageCount: number): AppError {
    return new AppError(409, CONFLICT_MSG, true, 'ITEM_IN_USE', {
      usageCount,
      canArchive: item.archivedAt === null,
    });
  }

  /**
   * Refuses a delete while this person's logs still use the item, with the
   * number of logs; canArchive tells the app it can offer Archive instead.
   * The database also refuses such a delete, so a log saved between this
   * check and the delete can't be erased or cleared; that case reaches
   * throwIfInUse and gets the same 409.
   */
  private async assertNotInUse(
    model: UsageModel,
    item: ArchivableItem,
    userId: string
  ): Promise<void> {
    const usageCount = await this.countBlockingUsage(model, item.id, userId);
    if (usageCount > 0) throw this.inUseError(item, usageCount);
  }

  /** A delete blocked by logs becomes 409 ITEM_IN_USE with how many logs use the item. */
  private async throwIfInUse(
    model: UsageModel,
    item: ArchivableItem,
    userId: string,
    error: unknown
  ): Promise<never> {
    if (error instanceof PrismaClientKnownRequestError && error.code === 'P2003') {
      throw this.inUseError(item, await this.countBlockingUsage(model, item.id, userId));
    }
    throw error;
  }

  private async assertListNameFree(
    model: BuiltInListModel,
    userId: string,
    name: string | undefined,
    excludeId?: string
  ): Promise<void> {
    if (name === undefined) return;
    const clash = await this.repo.findListNameClash(model, userId, name, excludeId);
    if (clash) throw duplicateError(clash);
  }

  // ─── Generic helpers for system-default entities ─────────────────────────────

  private async checkOwnership(
    item: { isDefault: boolean } | null,
    entityName: string
  ): Promise<void> {
    if (!item) throw new NotFoundError(`${entityName} not found`);
    if (item.isDefault) throw new ForbiddenError('Cannot modify system defaults');
  }

  // ─── Archiving ───────────────────────────────────────────────────────────────
  // An archived item leaves the pickers but keeps its logs; new logs can't use
  // it. Archiving an archived item (or unarchiving an active one) changes
  // nothing and returns the item as it is.

  private async applyArchived<T extends ArchivableItem>(
    model: UsageModel,
    item: T,
    archived: boolean
  ): Promise<ArchivableItem> {
    if ((item.archivedAt !== null) === archived) return item;
    return this.repo.setArchivedAt(model, item.id, archived ? new Date() : null);
  }

  /** Archives or unarchives one of the person's own items in a built-in list; built-ins get 403. */
  async setListItemArchived(
    model: BuiltInListModel,
    id: string,
    userId: string,
    archived: boolean
  ) {
    const item = await this.repo.findListItemById(model, id, userId);
    await this.checkOwnership(item, LIST_ITEM_LABEL[model]);
    return this.applyArchived(model, item!, archived);
  }

  async setSkillArchived(id: string, userId: string, archived: boolean) {
    const skill = await this.repo.findSkillById(id, userId);
    if (!skill) throw new NotFoundError('Skill not found');
    return this.applyArchived('skill', skill, archived);
  }

  async setTopicArchived(skillId: string, topicId: string, userId: string, archived: boolean) {
    const skill = await this.repo.findSkillById(skillId, userId);
    if (!skill) throw new NotFoundError('Skill not found');
    const topic = await this.repo.findTopicById(topicId, skillId);
    if (!topic) throw new NotFoundError('Skill topic not found');
    return this.applyArchived('skillTopic', topic, archived);
  }

  async setIntentionArchived(id: string, userId: string, archived: boolean) {
    const intention = await this.repo.findIntentionById(id, userId);
    if (!intention) throw new NotFoundError('Intention not found');
    return this.applyArchived('intention', intention, archived);
  }

  // ─── Prayer Locations ────────────────────────────────────────────────────────

  async listPrayerLocations(userId: string, includeArchived = false) {
    return this.withUsage(
      'prayerLocation',
      userId,
      await this.repo.findAllPrayerLocations(userId, includeArchived)
    );
  }

  async createPrayerLocation(userId: string, data: CreateSimpleItemDto) {
    await this.assertListNameFree('prayerLocation', userId, data.name);
    try {
      return await this.repo.createPrayerLocation(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updatePrayerLocation(id: string, userId: string, data: CreateSimpleItemDto) {
    const item = await this.repo.findPrayerLocationById(id, userId);
    await this.checkOwnership(item, 'Prayer location');
    await this.assertListNameFree('prayerLocation', userId, data.name, id);
    try {
      return await this.repo.updatePrayerLocation(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deletePrayerLocation(id: string, userId: string) {
    const item = await this.repo.findPrayerLocationById(id, userId);
    await this.checkOwnership(item, 'Prayer location');
    await this.assertNotInUse('prayerLocation', item!, userId);
    try {
      await this.repo.deletePrayerLocation(id);
    } catch (error) {
      await this.throwIfInUse('prayerLocation', item!, userId, error);
    }
  }

  // ─── Other Prayer Types ──────────────────────────────────────────────────────

  async listOtherPrayerTypes(userId: string, includeArchived = false) {
    return this.withUsage(
      'otherPrayerType',
      userId,
      await this.repo.findAllOtherPrayerTypes(userId, includeArchived)
    );
  }

  async createOtherPrayerType(userId: string, data: CreateOtherPrayerTypeDto) {
    await this.assertListNameFree('otherPrayerType', userId, data.name);
    try {
      return await this.repo.createOtherPrayerType(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateOtherPrayerType(id: string, userId: string, data: UpdateOtherPrayerTypeDto) {
    const item = await this.repo.findOtherPrayerTypeById(id, userId);
    await this.checkOwnership(item, 'Other prayer type');
    await this.assertListNameFree('otherPrayerType', userId, data.name, id);
    try {
      return await this.repo.updateOtherPrayerType(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteOtherPrayerType(id: string, userId: string) {
    const item = await this.repo.findOtherPrayerTypeById(id, userId);
    await this.checkOwnership(item, 'Other prayer type');
    await this.assertNotInUse('otherPrayerType', item!, userId);
    try {
      await this.repo.deleteOtherPrayerType(id);
    } catch (error) {
      await this.throwIfInUse('otherPrayerType', item!, userId, error);
    }
  }

  // ─── Dhikr Types ─────────────────────────────────────────────────────────────

  async listDhikrTypes(userId: string, includeArchived = false) {
    return this.withUsage(
      'dhikrType',
      userId,
      await this.repo.findAllDhikrTypes(userId, includeArchived)
    );
  }

  async createDhikrType(userId: string, data: CreateSimpleItemDto) {
    await this.assertListNameFree('dhikrType', userId, data.name);
    try {
      return await this.repo.createDhikrType(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateDhikrType(id: string, userId: string, data: CreateSimpleItemDto) {
    const item = await this.repo.findDhikrTypeById(id, userId);
    await this.checkOwnership(item, 'Dhikr type');
    await this.assertListNameFree('dhikrType', userId, data.name, id);
    try {
      return await this.repo.updateDhikrType(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteDhikrType(id: string, userId: string) {
    const item = await this.repo.findDhikrTypeById(id, userId);
    await this.checkOwnership(item, 'Dhikr type');
    await this.assertNotInUse('dhikrType', item!, userId);
    try {
      await this.repo.deleteDhikrType(id);
    } catch (error) {
      await this.throwIfInUse('dhikrType', item!, userId, error);
    }
  }

  // ─── Fasting Types ───────────────────────────────────────────────────────────

  async listFastingTypes(userId: string, includeArchived = false) {
    return this.withUsage(
      'fastingType',
      userId,
      await this.repo.findAllFastingTypes(userId, includeArchived)
    );
  }

  async createFastingType(userId: string, data: CreateSimpleItemDto) {
    await this.assertListNameFree('fastingType', userId, data.name);
    try {
      return await this.repo.createFastingType(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateFastingType(id: string, userId: string, data: CreateSimpleItemDto) {
    const item = await this.repo.findFastingTypeById(id, userId);
    await this.checkOwnership(item, 'Fasting type');
    await this.assertListNameFree('fastingType', userId, data.name, id);
    try {
      return await this.repo.updateFastingType(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteFastingType(id: string, userId: string) {
    const item = await this.repo.findFastingTypeById(id, userId);
    await this.checkOwnership(item, 'Fasting type');
    await this.assertNotInUse('fastingType', item!, userId);
    try {
      await this.repo.deleteFastingType(id);
    } catch (error) {
      await this.throwIfInUse('fastingType', item!, userId, error);
    }
  }

  // ─── Charity Types ───────────────────────────────────────────────────────────

  async listCharityTypes(userId: string, includeArchived = false) {
    return this.withUsage(
      'charityType',
      userId,
      await this.repo.findAllCharityTypes(userId, includeArchived)
    );
  }

  async createCharityType(userId: string, data: CreateSimpleItemDto) {
    await this.assertListNameFree('charityType', userId, data.name);
    try {
      return await this.repo.createCharityType(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateCharityType(id: string, userId: string, data: CreateSimpleItemDto) {
    const item = await this.repo.findCharityTypeById(id, userId);
    await this.checkOwnership(item, 'Charity type');
    await this.assertListNameFree('charityType', userId, data.name, id);
    try {
      return await this.repo.updateCharityType(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteCharityType(id: string, userId: string) {
    const item = await this.repo.findCharityTypeById(id, userId);
    await this.checkOwnership(item, 'Charity type');
    await this.assertNotInUse('charityType', item!, userId);
    try {
      await this.repo.deleteCharityType(id);
    } catch (error) {
      await this.throwIfInUse('charityType', item!, userId, error);
    }
  }

  // ─── Islamic Study Subjects ──────────────────────────────────────────────────

  async listIslamicStudySubjects(userId: string, includeArchived = false) {
    return this.withUsage(
      'islamicStudySubject',
      userId,
      await this.repo.findAllIslamicStudySubjects(userId, includeArchived)
    );
  }

  async createIslamicStudySubject(userId: string, data: CreateSimpleItemDto) {
    await this.assertListNameFree('islamicStudySubject', userId, data.name);
    try {
      return await this.repo.createIslamicStudySubject(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateIslamicStudySubject(id: string, userId: string, data: CreateSimpleItemDto) {
    const item = await this.repo.findIslamicStudySubjectById(id, userId);
    await this.checkOwnership(item, 'Islamic study subject');
    await this.assertListNameFree('islamicStudySubject', userId, data.name, id);
    try {
      return await this.repo.updateIslamicStudySubject(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteIslamicStudySubject(id: string, userId: string) {
    const item = await this.repo.findIslamicStudySubjectById(id, userId);
    await this.checkOwnership(item, 'Islamic study subject');
    await this.assertNotInUse('islamicStudySubject', item!, userId);
    try {
      await this.repo.deleteIslamicStudySubject(id);
    } catch (error) {
      await this.throwIfInUse('islamicStudySubject', item!, userId, error);
    }
  }

  // ─── Study Modes ─────────────────────────────────────────────────────────────

  async listStudyModes(userId: string, includeArchived = false) {
    return this.withUsage(
      'studyMode',
      userId,
      await this.repo.findAllStudyModes(userId, includeArchived)
    );
  }

  async createStudyMode(userId: string, data: CreateSimpleItemDto) {
    await this.assertListNameFree('studyMode', userId, data.name);
    try {
      return await this.repo.createStudyMode(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateStudyMode(id: string, userId: string, data: CreateSimpleItemDto) {
    const item = await this.repo.findStudyModeById(id, userId);
    await this.checkOwnership(item, 'Study mode');
    await this.assertListNameFree('studyMode', userId, data.name, id);
    try {
      return await this.repo.updateStudyMode(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteStudyMode(id: string, userId: string) {
    const item = await this.repo.findStudyModeById(id, userId);
    await this.checkOwnership(item, 'Study mode');
    await this.assertNotInUse('studyMode', item!, userId);
    try {
      await this.repo.deleteStudyMode(id);
    } catch (error) {
      await this.throwIfInUse('studyMode', item!, userId, error);
    }
  }

  // ─── Fitness Activities ──────────────────────────────────────────────────────

  async listFitnessActivities(userId: string, includeArchived = false) {
    return this.withUsage(
      'fitnessActivity',
      userId,
      await this.repo.findAllFitnessActivities(userId, includeArchived)
    );
  }

  async createFitnessActivity(userId: string, data: CreateSimpleItemDto) {
    await this.assertListNameFree('fitnessActivity', userId, data.name);
    try {
      return await this.repo.createFitnessActivity(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateFitnessActivity(id: string, userId: string, data: CreateSimpleItemDto) {
    const item = await this.repo.findFitnessActivityById(id, userId);
    await this.checkOwnership(item, 'Fitness activity');
    await this.assertListNameFree('fitnessActivity', userId, data.name, id);
    try {
      return await this.repo.updateFitnessActivity(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteFitnessActivity(id: string, userId: string) {
    const item = await this.repo.findFitnessActivityById(id, userId);
    await this.checkOwnership(item, 'Fitness activity');
    await this.assertNotInUse('fitnessActivity', item!, userId);
    try {
      await this.repo.deleteFitnessActivity(id);
    } catch (error) {
      await this.throwIfInUse('fitnessActivity', item!, userId, error);
    }
  }

  // ─── Nutrition Foods ─────────────────────────────────────────────────────────

  async listNutritionFoods(userId: string, includeArchived = false) {
    return this.withUsage(
      'nutritionFood',
      userId,
      await this.repo.findAllNutritionFoods(userId, includeArchived)
    );
  }

  async createNutritionFood(userId: string, data: CreateSimpleItemDto) {
    await this.assertListNameFree('nutritionFood', userId, data.name);
    try {
      return await this.repo.createNutritionFood(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateNutritionFood(id: string, userId: string, data: CreateSimpleItemDto) {
    const item = await this.repo.findNutritionFoodById(id, userId);
    await this.checkOwnership(item, 'Nutrition food');
    await this.assertListNameFree('nutritionFood', userId, data.name, id);
    try {
      return await this.repo.updateNutritionFood(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteNutritionFood(id: string, userId: string) {
    const item = await this.repo.findNutritionFoodById(id, userId);
    await this.checkOwnership(item, 'Nutrition food');
    await this.assertNotInUse('nutritionFood', item!, userId);
    try {
      await this.repo.deleteNutritionFood(id);
    } catch (error) {
      await this.throwIfInUse('nutritionFood', item!, userId, error);
    }
  }

  // ─── Fitrah Practices ────────────────────────────────────────────────────────

  async listFitrahPractices(userId: string, includeArchived = false) {
    return this.withUsage(
      'fitrahPractice',
      userId,
      await this.repo.findAllFitrahPractices(userId, includeArchived)
    );
  }

  async createFitrahPractice(userId: string, data: CreateSimpleItemDto) {
    await this.assertListNameFree('fitrahPractice', userId, data.name);
    try {
      return await this.repo.createFitrahPractice(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateFitrahPractice(id: string, userId: string, data: CreateSimpleItemDto) {
    const item = await this.repo.findFitrahPracticeById(id, userId);
    await this.checkOwnership(item, 'Fitrah practice');
    await this.assertListNameFree('fitrahPractice', userId, data.name, id);
    try {
      return await this.repo.updateFitrahPractice(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteFitrahPractice(id: string, userId: string) {
    const item = await this.repo.findFitrahPracticeById(id, userId);
    await this.checkOwnership(item, 'Fitrah practice');
    await this.assertNotInUse('fitrahPractice', item!, userId);
    try {
      await this.repo.deleteFitrahPractice(id);
    } catch (error) {
      await this.throwIfInUse('fitrahPractice', item!, userId, error);
    }
  }

  // ─── Skills ──────────────────────────────────────────────────────────────────

  async listSkills(userId: string, includeArchived = false) {
    return this.withUsage('skill', userId, await this.repo.findAllSkills(userId, includeArchived));
  }

  async createSkill(userId: string, data: { name: string }) {
    const clash = await this.repo.findSkillNameClash(userId, data.name);
    if (clash) throw duplicateError(clash);
    try {
      return await this.repo.createSkill(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateSkill(id: string, userId: string, data: { name: string }) {
    const item = await this.repo.findSkillById(id, userId);
    if (!item) throw new NotFoundError('Skill not found');
    const clash = await this.repo.findSkillNameClash(userId, data.name, id);
    if (clash) throw duplicateError(clash);
    try {
      return await this.repo.updateSkill(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteSkill(id: string, userId: string) {
    const item = await this.repo.findSkillById(id, userId);
    if (!item) throw new NotFoundError('Skill not found');
    await this.assertNotInUse('skill', item, userId);
    try {
      await this.repo.deleteSkill(id);
    } catch (error) {
      await this.throwIfInUse('skill', item, userId, error);
    }
  }

  // ─── Skill Topics ────────────────────────────────────────────────────────────

  async listTopics(skillId: string, userId: string, includeArchived = false) {
    const skill = await this.repo.findSkillById(skillId, userId);
    if (!skill) throw new NotFoundError('Skill not found');
    return this.withUsage(
      'skillTopic',
      userId,
      await this.repo.findTopicsBySkill(skillId, includeArchived)
    );
  }

  async createTopic(skillId: string, userId: string, data: CreateSkillTopicDto) {
    const skill = await this.repo.findSkillById(skillId, userId);
    if (!skill) throw new NotFoundError('Skill not found');
    const clash = await this.repo.findTopicNameClash(skillId, data.name);
    if (clash) throw duplicateError(clash);
    try {
      return await this.repo.createTopic(skillId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateTopic(skillId: string, topicId: string, userId: string, data: UpdateSkillTopicDto) {
    const skill = await this.repo.findSkillById(skillId, userId);
    if (!skill) throw new NotFoundError('Skill not found');
    const topic = await this.repo.findTopicById(topicId, skillId);
    if (!topic) throw new NotFoundError('Skill topic not found');
    if (data.name !== undefined) {
      const clash = await this.repo.findTopicNameClash(skillId, data.name, topicId);
      if (clash) throw duplicateError(clash);
    }
    try {
      return await this.repo.updateTopic(topicId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteTopic(skillId: string, topicId: string, userId: string) {
    const skill = await this.repo.findSkillById(skillId, userId);
    if (!skill) throw new NotFoundError('Skill not found');
    const topic = await this.repo.findTopicById(topicId, skillId);
    if (!topic) throw new NotFoundError('Skill topic not found');
    await this.assertNotInUse('skillTopic', topic, userId);
    try {
      await this.repo.deleteTopic(topicId);
    } catch (error) {
      await this.throwIfInUse('skillTopic', topic, userId, error);
    }
  }

  // ─── Intentions ──────────────────────────────────────────────────────────────

  async listIntentions(userId: string, includeArchived = false) {
    return this.withUsage(
      'intention',
      userId,
      await this.repo.findAllIntentions(userId, includeArchived)
    );
  }

  async createIntention(userId: string, data: { name: string }) {
    const clash = await this.repo.findIntentionNameClash(userId, data.name);
    if (clash) throw duplicateError(clash);
    try {
      return await this.repo.createIntention(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateIntention(id: string, userId: string, data: { name: string }) {
    const item = await this.repo.findIntentionById(id, userId);
    if (!item) throw new NotFoundError('Intention not found');
    const clash = await this.repo.findIntentionNameClash(userId, data.name, id);
    if (clash) throw duplicateError(clash);
    try {
      return await this.repo.updateIntention(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteIntention(id: string, userId: string) {
    const item = await this.repo.findIntentionById(id, userId);
    if (!item) throw new NotFoundError('Intention not found');
    await this.assertNotInUse('intention', item, userId);
    try {
      await this.repo.deleteIntention(id);
    } catch (error) {
      await this.throwIfInUse('intention', item, userId, error);
    }
  }
}
