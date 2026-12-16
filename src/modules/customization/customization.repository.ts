import { prisma } from '../../core/database/prisma.client';

// Archived items are left out of a list unless it asks for them.
const notArchived = (includeArchived: boolean) => (includeArchived ? {} : { archivedAt: null });

// Helper: WHERE clause for user-accessible customization items (system defaults + user's own)
const accessibleWhere = (userId: string, includeArchived = false) => ({
  isActive: true,
  OR: [{ userId: null }, { userId }],
  ...notArchived(includeArchived),
});

const accessibleOrderBy = [{ isDefault: 'desc' as const }, { name: 'asc' as const }];

// Lists that hold built-in items (userId = null) next to each person's own items.
export type BuiltInListModel =
  | 'prayerLocation'
  | 'otherPrayerType'
  | 'dhikrType'
  | 'fastingType'
  | 'charityType'
  | 'islamicStudySubject'
  | 'studyMode'
  | 'fitnessActivity'
  | 'nutritionFood'
  | 'fitrahPractice';

type NameLookup = {
  findFirst(args: {
    where: Record<string, unknown>;
    select: typeof clashSelect;
  }): Promise<ArchivableItem | null>;
};

// Where each list's items are used: the log model, its link field and how to keep it to one person.
type UsageSource = { model: string; field: string; userWhere: (userId: string) => object };
const own = (userId: string) => ({ userId });
const USAGE: Record<UsageModel, UsageSource[]> = {
  prayerLocation: [{ model: 'dailyPrayerLog', field: 'prayerLocationId', userWhere: own }],
  otherPrayerType: [{ model: 'otherPrayerLog', field: 'otherPrayerTypeId', userWhere: own }],
  dhikrType: [{ model: 'dhikrLog', field: 'dhikrTypeId', userWhere: own }],
  fastingType: [{ model: 'fastingLog', field: 'fastingTypeId', userWhere: own }],
  charityType: [{ model: 'charityLog', field: 'charityTypeId', userWhere: own }],
  islamicStudySubject: [{ model: 'islamicStudyLog', field: 'subjectId', userWhere: own }],
  studyMode: [{ model: 'islamicStudyLog', field: 'studyModeId', userWhere: own }],
  fitnessActivity: [{ model: 'fitnessLog', field: 'fitnessActivityId', userWhere: own }],
  nutritionFood: [{ model: 'nutritionLog', field: 'nutritionFoodId', userWhere: own }],
  fitrahPractice: [
    {
      model: 'fitrahPracticeOnLog',
      field: 'practiceId',
      userWhere: (userId) => ({ log: { userId } }),
    },
  ],
  skill: [{ model: 'skillProgressLog', field: 'skillId', userWhere: own }],
  skillTopic: [{ model: 'skillProgressLog', field: 'skillTopicId', userWhere: own }],
  intention: [
    { model: 'task', field: 'intentionId', userWhere: own },
    { model: 'intentionLog', field: 'intentionId', userWhere: own },
  ],
};

export type UsageModel = BuiltInListModel | 'skill' | 'skillTopic' | 'intention';

/** The fields archiving reads; every list item, skill, topic and intention has them. */
export type ArchivableItem = { id: string; archivedAt: Date | null };

type ArchiveDelegate = {
  findFirst(args: {
    where: Record<string, unknown>;
  }): Promise<(ArchivableItem & { isDefault: boolean }) | null>;
  update(args: {
    where: { id: string };
    data: { archivedAt: Date | null };
  }): Promise<ArchivableItem>;
};

type GroupByDelegate = {
  groupBy(args: {
    by: string[];
    where: Record<string, unknown>;
    _count: { _all: true };
  }): Promise<Array<Record<string, unknown> & { _count: { _all: number } }>>;
};

// A clash returns archivedAt too, so the 409 can say the name is held by an archived item.
const clashSelect = { id: true, archivedAt: true } as const;
const sameName = (name: string) => ({ equals: name, mode: 'insensitive' as const });
const notSelf = (excludeId?: string) => (excludeId ? { NOT: { id: excludeId } } : {});

export class CustomizationRepository {
  // ─── Usage counts ──────────────────────────────────────────────────────────

  /** How many of this person's logs use each item, by item id (items with none are left out). */
  async countUsage(model: UsageModel, userId: string, ids: string[]): Promise<Map<string, number>> {
    const counts = new Map<string, number>();
    if (ids.length === 0) return counts;
    for (const source of USAGE[model]) {
      const delegate = (prisma as unknown as Record<string, GroupByDelegate>)[source.model];
      const rows = await delegate.groupBy({
        by: [source.field],
        where: { ...source.userWhere(userId), [source.field]: { in: ids } },
        _count: { _all: true },
      });
      for (const row of rows) {
        const id = row[source.field] as string;
        counts.set(id, (counts.get(id) ?? 0) + row._count._all);
      }
    }
    return counts;
  }

  /**
   * This person's logs that stop a skill being deleted: logs of the skill and
   * logs that point at one of its topics, whichever skill they name.
   */
  countSkillLogsBlockingDelete(skillId: string, userId: string): Promise<number> {
    return prisma.skillProgressLog.count({
      where: { userId, OR: [{ skillId }, { skillTopic: { skillId } }] },
    });
  }

  // ─── Archiving ─────────────────────────────────────────────────────────────

  /** One of the person's own list items, or a built-in one (so archiving a built-in gets 403). */
  findListItemById(model: BuiltInListModel, id: string, userId: string) {
    const delegate = prisma[model] as unknown as ArchiveDelegate;
    return delegate.findFirst({ where: { id, OR: [{ userId }, { isDefault: true }] } });
  }

  /** Sets or clears archivedAt and returns the whole item. */
  setArchivedAt(model: UsageModel, id: string, archivedAt: Date | null) {
    const delegate = prisma[model] as unknown as ArchiveDelegate;
    return delegate.update({ where: { id }, data: { archivedAt } });
  }

  // ─── Name clashes (case-insensitive) ───────────────────────────────────────

  /**
   * Finds one of the person's own items (archived ones too), or an active
   * built-in, with the same name ignoring case.
   */
  findListNameClash(model: BuiltInListModel, userId: string, name: string, excludeId?: string) {
    const delegate = prisma[model] as unknown as NameLookup;
    return delegate.findFirst({
      where: {
        name: sameName(name),
        OR: [{ userId }, { userId: null, isActive: true }],
        ...notSelf(excludeId),
      },
      select: clashSelect,
    });
  }

  findSkillNameClash(userId: string, name: string, excludeId?: string) {
    return prisma.skill.findFirst({
      where: { userId, name: sameName(name), ...notSelf(excludeId) },
      select: clashSelect,
    });
  }

  findTopicNameClash(skillId: string, name: string, excludeId?: string) {
    return prisma.skillTopic.findFirst({
      where: { skillId, name: sameName(name), ...notSelf(excludeId) },
      select: clashSelect,
    });
  }

  findIntentionNameClash(userId: string, name: string, excludeId?: string) {
    return prisma.intention.findFirst({
      where: { userId, name: sameName(name), ...notSelf(excludeId) },
      select: clashSelect,
    });
  }

  // ─── Prayer Locations ───────────────────────────────────────────────────────

  findAllPrayerLocations(userId: string, includeArchived = false) {
    return prisma.prayerLocation.findMany({
      where: accessibleWhere(userId, includeArchived),
      orderBy: accessibleOrderBy,
    });
  }

  createPrayerLocation(userId: string, data: { name: string }) {
    return prisma.prayerLocation.create({
      data: { userId, name: data.name, isDefault: false, isActive: true },
    });
  }

  // The person's own item, or a built-in one, so that changing or deleting a
  // built-in item gets the documented 403 rather than a 404.
  findPrayerLocationById(id: string, userId: string) {
    return prisma.prayerLocation.findFirst({
      where: { id, OR: [{ userId }, { isDefault: true }] },
    });
  }

  updatePrayerLocation(id: string, data: { name: string }) {
    return prisma.prayerLocation.update({ where: { id }, data: { name: data.name } });
  }

  deletePrayerLocation(id: string) {
    return prisma.prayerLocation.delete({ where: { id } });
  }

  // ─── Other Prayer Types ──────────────────────────────────────────────────────

  findAllOtherPrayerTypes(userId: string, includeArchived = false) {
    return prisma.otherPrayerType.findMany({
      where: accessibleWhere(userId, includeArchived),
      orderBy: accessibleOrderBy,
    });
  }

  createOtherPrayerType(userId: string, data: { name: string; requiresRakahCount: boolean }) {
    return prisma.otherPrayerType.create({
      data: {
        userId,
        name: data.name,
        requiresRakahCount: data.requiresRakahCount,
        isDefault: false,
        isActive: true,
      },
    });
  }

  findOtherPrayerTypeById(id: string, userId: string) {
    return prisma.otherPrayerType.findFirst({
      where: { id, OR: [{ userId }, { isDefault: true }] },
    });
  }

  updateOtherPrayerType(id: string, data: { name?: string; requiresRakahCount?: boolean }) {
    return prisma.otherPrayerType.update({ where: { id }, data });
  }

  deleteOtherPrayerType(id: string) {
    return prisma.otherPrayerType.delete({ where: { id } });
  }

  // ─── Dhikr Types ────────────────────────────────────────────────────────────

  findAllDhikrTypes(userId: string, includeArchived = false) {
    return prisma.dhikrType.findMany({
      where: accessibleWhere(userId, includeArchived),
      orderBy: accessibleOrderBy,
    });
  }

  createDhikrType(userId: string, data: { name: string }) {
    return prisma.dhikrType.create({
      data: { userId, name: data.name, isDefault: false, isActive: true },
    });
  }

  findDhikrTypeById(id: string, userId: string) {
    return prisma.dhikrType.findFirst({ where: { id, OR: [{ userId }, { isDefault: true }] } });
  }

  updateDhikrType(id: string, data: { name: string }) {
    return prisma.dhikrType.update({ where: { id }, data: { name: data.name } });
  }

  deleteDhikrType(id: string) {
    return prisma.dhikrType.delete({ where: { id } });
  }

  // ─── Fasting Types ──────────────────────────────────────────────────────────

  findAllFastingTypes(userId: string, includeArchived = false) {
    return prisma.fastingType.findMany({
      where: accessibleWhere(userId, includeArchived),
      orderBy: accessibleOrderBy,
    });
  }

  createFastingType(userId: string, data: { name: string }) {
    return prisma.fastingType.create({
      data: { userId, name: data.name, isDefault: false, isActive: true },
    });
  }

  findFastingTypeById(id: string, userId: string) {
    return prisma.fastingType.findFirst({ where: { id, OR: [{ userId }, { isDefault: true }] } });
  }

  updateFastingType(id: string, data: { name: string }) {
    return prisma.fastingType.update({ where: { id }, data: { name: data.name } });
  }

  deleteFastingType(id: string) {
    return prisma.fastingType.delete({ where: { id } });
  }

  // ─── Charity Types ──────────────────────────────────────────────────────────

  findAllCharityTypes(userId: string, includeArchived = false) {
    return prisma.charityType.findMany({
      where: accessibleWhere(userId, includeArchived),
      orderBy: accessibleOrderBy,
    });
  }

  createCharityType(userId: string, data: { name: string }) {
    return prisma.charityType.create({
      data: { userId, name: data.name, isDefault: false, isActive: true },
    });
  }

  findCharityTypeById(id: string, userId: string) {
    return prisma.charityType.findFirst({ where: { id, OR: [{ userId }, { isDefault: true }] } });
  }

  updateCharityType(id: string, data: { name: string }) {
    return prisma.charityType.update({ where: { id }, data: { name: data.name } });
  }

  deleteCharityType(id: string) {
    return prisma.charityType.delete({ where: { id } });
  }

  // ─── Islamic Study Subjects ──────────────────────────────────────────────────

  findAllIslamicStudySubjects(userId: string, includeArchived = false) {
    return prisma.islamicStudySubject.findMany({
      where: accessibleWhere(userId, includeArchived),
      orderBy: accessibleOrderBy,
    });
  }

  createIslamicStudySubject(userId: string, data: { name: string }) {
    return prisma.islamicStudySubject.create({
      data: { userId, name: data.name, isDefault: false, isActive: true },
    });
  }

  findIslamicStudySubjectById(id: string, userId: string) {
    return prisma.islamicStudySubject.findFirst({
      where: { id, OR: [{ userId }, { isDefault: true }] },
    });
  }

  updateIslamicStudySubject(id: string, data: { name: string }) {
    return prisma.islamicStudySubject.update({ where: { id }, data: { name: data.name } });
  }

  deleteIslamicStudySubject(id: string) {
    return prisma.islamicStudySubject.delete({ where: { id } });
  }

  // ─── Study Modes ─────────────────────────────────────────────────────────────

  findAllStudyModes(userId: string, includeArchived = false) {
    return prisma.studyMode.findMany({
      where: accessibleWhere(userId, includeArchived),
      orderBy: accessibleOrderBy,
    });
  }

  createStudyMode(userId: string, data: { name: string }) {
    return prisma.studyMode.create({
      data: { userId, name: data.name, isDefault: false, isActive: true },
    });
  }

  findStudyModeById(id: string, userId: string) {
    return prisma.studyMode.findFirst({ where: { id, OR: [{ userId }, { isDefault: true }] } });
  }

  updateStudyMode(id: string, data: { name: string }) {
    return prisma.studyMode.update({ where: { id }, data: { name: data.name } });
  }

  deleteStudyMode(id: string) {
    return prisma.studyMode.delete({ where: { id } });
  }

  // ─── Fitness Activities ──────────────────────────────────────────────────────

  findAllFitnessActivities(userId: string, includeArchived = false) {
    return prisma.fitnessActivity.findMany({
      where: accessibleWhere(userId, includeArchived),
      orderBy: accessibleOrderBy,
    });
  }

  createFitnessActivity(userId: string, data: { name: string }) {
    return prisma.fitnessActivity.create({
      data: { userId, name: data.name, isDefault: false, isActive: true },
    });
  }

  findFitnessActivityById(id: string, userId: string) {
    return prisma.fitnessActivity.findFirst({
      where: { id, OR: [{ userId }, { isDefault: true }] },
    });
  }

  updateFitnessActivity(id: string, data: { name: string }) {
    return prisma.fitnessActivity.update({ where: { id }, data: { name: data.name } });
  }

  deleteFitnessActivity(id: string) {
    return prisma.fitnessActivity.delete({ where: { id } });
  }

  // ─── Nutrition Foods ─────────────────────────────────────────────────────────

  findAllNutritionFoods(userId: string, includeArchived = false) {
    return prisma.nutritionFood.findMany({
      where: accessibleWhere(userId, includeArchived),
      orderBy: accessibleOrderBy,
    });
  }

  createNutritionFood(userId: string, data: { name: string }) {
    return prisma.nutritionFood.create({
      data: { userId, name: data.name, isDefault: false, isActive: true },
    });
  }

  findNutritionFoodById(id: string, userId: string) {
    return prisma.nutritionFood.findFirst({ where: { id, OR: [{ userId }, { isDefault: true }] } });
  }

  updateNutritionFood(id: string, data: { name: string }) {
    return prisma.nutritionFood.update({ where: { id }, data: { name: data.name } });
  }

  deleteNutritionFood(id: string) {
    return prisma.nutritionFood.delete({ where: { id } });
  }

  // ─── Fitrah Practices ────────────────────────────────────────────────────────

  findAllFitrahPractices(userId: string, includeArchived = false) {
    return prisma.fitrahPractice.findMany({
      where: accessibleWhere(userId, includeArchived),
      orderBy: accessibleOrderBy,
    });
  }

  createFitrahPractice(userId: string, data: { name: string }) {
    return prisma.fitrahPractice.create({
      data: { userId, name: data.name, isDefault: false, isActive: true },
    });
  }

  findFitrahPracticeById(id: string, userId: string) {
    return prisma.fitrahPractice.findFirst({
      where: { id, OR: [{ userId }, { isDefault: true }] },
    });
  }

  updateFitrahPractice(id: string, data: { name: string }) {
    return prisma.fitrahPractice.update({ where: { id }, data: { name: data.name } });
  }

  deleteFitrahPractice(id: string) {
    return prisma.fitrahPractice.delete({ where: { id } });
  }

  // ─── Skills ──────────────────────────────────────────────────────────────────

  findAllSkills(userId: string, includeArchived = false) {
    return prisma.skill.findMany({
      where: { userId, isActive: true, ...notArchived(includeArchived) },
      orderBy: { name: 'asc' },
    });
  }

  createSkill(userId: string, data: { name: string }) {
    return prisma.skill.create({
      data: { userId, name: data.name, isActive: true },
    });
  }

  findSkillById(id: string, userId: string) {
    return prisma.skill.findFirst({ where: { id, userId } });
  }

  updateSkill(id: string, data: { name: string }) {
    return prisma.skill.update({ where: { id }, data: { name: data.name } });
  }

  deleteSkill(id: string) {
    return prisma.skill.delete({ where: { id } });
  }

  // ─── Skill Topics ────────────────────────────────────────────────────────────

  findTopicsBySkill(skillId: string, includeArchived = false) {
    return prisma.skillTopic.findMany({
      where: { skillId, ...notArchived(includeArchived) },
      orderBy: { name: 'asc' },
    });
  }

  createTopic(skillId: string, data: { name: string }) {
    return prisma.skillTopic.create({
      data: { skillId, name: data.name },
    });
  }

  findTopicById(topicId: string, skillId: string) {
    return prisma.skillTopic.findFirst({ where: { id: topicId, skillId } });
  }

  updateTopic(topicId: string, data: { name?: string; isPending?: boolean }) {
    return prisma.skillTopic.update({ where: { id: topicId }, data });
  }

  deleteTopic(topicId: string) {
    return prisma.skillTopic.delete({ where: { id: topicId } });
  }

  // ─── Intentions ──────────────────────────────────────────────────────────────

  findAllIntentions(userId: string, includeArchived = false) {
    return prisma.intention.findMany({
      where: { userId, isActive: true, ...notArchived(includeArchived) },
      orderBy: { name: 'asc' },
    });
  }

  createIntention(userId: string, data: { name: string }) {
    return prisma.intention.create({
      data: { userId, name: data.name, isActive: true },
    });
  }

  findIntentionById(id: string, userId: string) {
    return prisma.intention.findFirst({ where: { id, userId } });
  }

  updateIntention(id: string, data: { name: string }) {
    return prisma.intention.update({ where: { id }, data: { name: data.name } });
  }

  deleteIntention(id: string) {
    return prisma.intention.delete({ where: { id } });
  }
}
