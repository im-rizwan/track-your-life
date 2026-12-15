import { PrismaClientKnownRequestError } from '@prisma/client/runtime/library';
import { BuiltInListModel, CustomizationRepository, UsageModel } from './customization.repository';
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
   * Refuses a delete while this person's logs still use the item. Some links
   * don't block a delete in the database: logs of a skill or an intention are
   * deleted with it, and a log's prayer location or skill topic is cleared.
   * So the check runs before the delete instead of relying on a database error.
   */
  private async assertNotInUse(model: UsageModel, id: string, userId: string): Promise<void> {
    const usageCount = (await this.repo.countUsage(model, userId, [id])).get(id) ?? 0;
    if (usageCount > 0) {
      throw new AppError(409, CONFLICT_MSG, true, 'ITEM_IN_USE', { usageCount });
    }
  }

  /** A delete blocked by logs becomes 409 ITEM_IN_USE with how many logs use the item. */
  private async throwIfInUse(
    model: UsageModel,
    id: string,
    userId: string,
    error: unknown
  ): Promise<never> {
    if (error instanceof PrismaClientKnownRequestError && error.code === 'P2003') {
      const counts = await this.repo.countUsage(model, userId, [id]);
      throw new AppError(409, CONFLICT_MSG, true, 'ITEM_IN_USE', {
        usageCount: counts.get(id) ?? 0,
      });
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
    if (await this.repo.findListNameClash(model, userId, name, excludeId)) {
      throw new ConflictError(DUPLICATE_MSG);
    }
  }

  // ─── Generic helpers for system-default entities ─────────────────────────────

  private async checkOwnership(
    item: { isDefault: boolean } | null,
    entityName: string
  ): Promise<void> {
    if (!item) throw new NotFoundError(`${entityName} not found`);
    if (item.isDefault) throw new ForbiddenError('Cannot modify system defaults');
  }

  // ─── Prayer Locations ────────────────────────────────────────────────────────

  async listPrayerLocations(userId: string) {
    return this.withUsage('prayerLocation', userId, await this.repo.findAllPrayerLocations(userId));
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
    await this.assertNotInUse('prayerLocation', id, userId);
    try {
      await this.repo.deletePrayerLocation(id);
    } catch (error) {
      await this.throwIfInUse('prayerLocation', id, userId, error);
    }
  }

  // ─── Other Prayer Types ──────────────────────────────────────────────────────

  async listOtherPrayerTypes(userId: string) {
    return this.withUsage(
      'otherPrayerType',
      userId,
      await this.repo.findAllOtherPrayerTypes(userId)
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
    await this.assertNotInUse('otherPrayerType', id, userId);
    try {
      await this.repo.deleteOtherPrayerType(id);
    } catch (error) {
      await this.throwIfInUse('otherPrayerType', id, userId, error);
    }
  }

  // ─── Dhikr Types ─────────────────────────────────────────────────────────────

  async listDhikrTypes(userId: string) {
    return this.withUsage('dhikrType', userId, await this.repo.findAllDhikrTypes(userId));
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
    await this.assertNotInUse('dhikrType', id, userId);
    try {
      await this.repo.deleteDhikrType(id);
    } catch (error) {
      await this.throwIfInUse('dhikrType', id, userId, error);
    }
  }

  // ─── Fasting Types ───────────────────────────────────────────────────────────

  async listFastingTypes(userId: string) {
    return this.withUsage('fastingType', userId, await this.repo.findAllFastingTypes(userId));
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
    await this.assertNotInUse('fastingType', id, userId);
    try {
      await this.repo.deleteFastingType(id);
    } catch (error) {
      await this.throwIfInUse('fastingType', id, userId, error);
    }
  }

  // ─── Charity Types ───────────────────────────────────────────────────────────

  async listCharityTypes(userId: string) {
    return this.withUsage('charityType', userId, await this.repo.findAllCharityTypes(userId));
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
    await this.assertNotInUse('charityType', id, userId);
    try {
      await this.repo.deleteCharityType(id);
    } catch (error) {
      await this.throwIfInUse('charityType', id, userId, error);
    }
  }

  // ─── Islamic Study Subjects ──────────────────────────────────────────────────

  async listIslamicStudySubjects(userId: string) {
    return this.withUsage(
      'islamicStudySubject',
      userId,
      await this.repo.findAllIslamicStudySubjects(userId)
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
    await this.assertNotInUse('islamicStudySubject', id, userId);
    try {
      await this.repo.deleteIslamicStudySubject(id);
    } catch (error) {
      await this.throwIfInUse('islamicStudySubject', id, userId, error);
    }
  }

  // ─── Study Modes ─────────────────────────────────────────────────────────────

  async listStudyModes(userId: string) {
    return this.withUsage('studyMode', userId, await this.repo.findAllStudyModes(userId));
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
    await this.assertNotInUse('studyMode', id, userId);
    try {
      await this.repo.deleteStudyMode(id);
    } catch (error) {
      await this.throwIfInUse('studyMode', id, userId, error);
    }
  }

  // ─── Fitness Activities ──────────────────────────────────────────────────────

  async listFitnessActivities(userId: string) {
    return this.withUsage(
      'fitnessActivity',
      userId,
      await this.repo.findAllFitnessActivities(userId)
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
    await this.assertNotInUse('fitnessActivity', id, userId);
    try {
      await this.repo.deleteFitnessActivity(id);
    } catch (error) {
      await this.throwIfInUse('fitnessActivity', id, userId, error);
    }
  }

  // ─── Nutrition Foods ─────────────────────────────────────────────────────────

  async listNutritionFoods(userId: string) {
    return this.withUsage('nutritionFood', userId, await this.repo.findAllNutritionFoods(userId));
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
    await this.assertNotInUse('nutritionFood', id, userId);
    try {
      await this.repo.deleteNutritionFood(id);
    } catch (error) {
      await this.throwIfInUse('nutritionFood', id, userId, error);
    }
  }

  // ─── Fitrah Practices ────────────────────────────────────────────────────────

  async listFitrahPractices(userId: string) {
    return this.withUsage('fitrahPractice', userId, await this.repo.findAllFitrahPractices(userId));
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
    await this.assertNotInUse('fitrahPractice', id, userId);
    try {
      await this.repo.deleteFitrahPractice(id);
    } catch (error) {
      await this.throwIfInUse('fitrahPractice', id, userId, error);
    }
  }

  // ─── Skills ──────────────────────────────────────────────────────────────────

  async listSkills(userId: string) {
    return this.withUsage('skill', userId, await this.repo.findAllSkills(userId));
  }

  async createSkill(userId: string, data: { name: string }) {
    if (await this.repo.findSkillNameClash(userId, data.name))
      throw new ConflictError(DUPLICATE_MSG);
    try {
      return await this.repo.createSkill(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateSkill(id: string, userId: string, data: { name: string }) {
    const item = await this.repo.findSkillById(id, userId);
    if (!item) throw new NotFoundError('Skill not found');
    if (await this.repo.findSkillNameClash(userId, data.name, id)) {
      throw new ConflictError(DUPLICATE_MSG);
    }
    try {
      return await this.repo.updateSkill(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteSkill(id: string, userId: string) {
    const item = await this.repo.findSkillById(id, userId);
    if (!item) throw new NotFoundError('Skill not found');
    await this.assertNotInUse('skill', id, userId);
    try {
      await this.repo.deleteSkill(id);
    } catch (error) {
      await this.throwIfInUse('skill', id, userId, error);
    }
  }

  // ─── Skill Topics ────────────────────────────────────────────────────────────

  async listTopics(skillId: string, userId: string) {
    const skill = await this.repo.findSkillById(skillId, userId);
    if (!skill) throw new NotFoundError('Skill not found');
    return this.withUsage('skillTopic', userId, await this.repo.findTopicsBySkill(skillId));
  }

  async createTopic(skillId: string, userId: string, data: CreateSkillTopicDto) {
    const skill = await this.repo.findSkillById(skillId, userId);
    if (!skill) throw new NotFoundError('Skill not found');
    if (await this.repo.findTopicNameClash(skillId, data.name))
      throw new ConflictError(DUPLICATE_MSG);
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
    if (
      data.name !== undefined &&
      (await this.repo.findTopicNameClash(skillId, data.name, topicId))
    ) {
      throw new ConflictError(DUPLICATE_MSG);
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
    await this.assertNotInUse('skillTopic', topicId, userId);
    try {
      await this.repo.deleteTopic(topicId);
    } catch (error) {
      await this.throwIfInUse('skillTopic', topicId, userId, error);
    }
  }

  // ─── Intentions ──────────────────────────────────────────────────────────────

  async listIntentions(userId: string) {
    return this.withUsage('intention', userId, await this.repo.findAllIntentions(userId));
  }

  async createIntention(userId: string, data: { name: string }) {
    if (await this.repo.findIntentionNameClash(userId, data.name)) {
      throw new ConflictError(DUPLICATE_MSG);
    }
    try {
      return await this.repo.createIntention(userId, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async updateIntention(id: string, userId: string, data: { name: string }) {
    const item = await this.repo.findIntentionById(id, userId);
    if (!item) throw new NotFoundError('Intention not found');
    if (await this.repo.findIntentionNameClash(userId, data.name, id)) {
      throw new ConflictError(DUPLICATE_MSG);
    }
    try {
      return await this.repo.updateIntention(id, data);
    } catch (error) {
      handleUniqueError(error);
    }
  }

  async deleteIntention(id: string, userId: string) {
    const item = await this.repo.findIntentionById(id, userId);
    if (!item) throw new NotFoundError('Intention not found');
    await this.assertNotInUse('intention', id, userId);
    try {
      await this.repo.deleteIntention(id);
    } catch (error) {
      await this.throwIfInUse('intention', id, userId, error);
    }
  }
}
