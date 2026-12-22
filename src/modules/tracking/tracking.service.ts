import { Prisma } from '@prisma/client';
import { TrackingRepository } from './tracking.repository';
import { findRangeInsights } from './insights';
import {
  AppError,
  NotFoundError,
  BadRequestError,
  ConflictError,
} from '../../core/errors/app-error';
import { PaginationParams } from './types/tracking.types';
import { CreateDailyPrayerDto, UpdateDailyPrayerDto } from './dto/daily-prayer.dto';
import { CreateOtherPrayerDto, UpdateOtherPrayerDto } from './dto/other-prayer.dto';
import { CreateQuranLogDto, UpdateQuranLogDto } from './dto/quran-log.dto';
import { findSurah } from '../reference/reference.service';
import { CreateDhikrLogDto, UpdateDhikrLogDto } from './dto/dhikr-log.dto';
import { CreateFastingLogDto, UpdateFastingLogDto } from './dto/fasting-log.dto';
import { CreateCharityLogDto, UpdateCharityLogDto } from './dto/charity-log.dto';
import { CreateIslamicStudyLogDto, UpdateIslamicStudyLogDto } from './dto/islamic-study-log.dto';
import { CreateSkillProgressLogDto, UpdateSkillProgressLogDto } from './dto/skill-progress-log.dto';
import { CreateFitnessLogDto, UpdateFitnessLogDto } from './dto/fitness-log.dto';
import { CreateNutritionLogDto, UpdateNutritionLogDto } from './dto/nutrition-log.dto';
import { CreateSleepLogDto, UpdateSleepLogDto } from './dto/sleep-log.dto';
import {
  CreateFitrahPracticeLogDto,
  UpdateFitrahPracticeLogDto,
} from './dto/fitrah-practice-log.dto';
import { CreateTaskDto, UpdateTaskDto } from './dto/task.dto';
import { CreateIntentionLogDto, UpdateIntentionLogDto } from './dto/intention-log.dto';

function surahNameFor(surahNumber: number): string {
  const surah = findSurah(surahNumber);
  if (!surah) throw new BadRequestError('Invalid surah number', 'INVALID_SURAH');
  return surah.name;
}

/** A reading can't have more verses than its surah. */
function checkVersesFit(surahNumber: number, versesCount: number): void {
  const surah = findSurah(surahNumber);
  if (surah && versesCount > surah.verseCount) {
    throw new AppError(
      422,
      `${surah.name} has ${surah.verseCount} verses`,
      true,
      'VERSES_EXCEED_SURAH',
      { verseCount: surah.verseCount }
    );
  }
}

/** A juz given with a reading has to be one the surah falls in. */
function checkJuzFits(surahNumber: number, juzzNumber: number | null | undefined): void {
  if (juzzNumber === null || juzzNumber === undefined) return;
  const surah = findSurah(surahNumber);
  if (surah && (juzzNumber < surah.juzStart || juzzNumber > surah.juzEnd)) {
    const range =
      surah.juzStart === surah.juzEnd
        ? `juz ${surah.juzStart}`
        : `juz ${surah.juzStart} to ${surah.juzEnd}`;
    throw new AppError(422, `${surah.name} is in ${range}`, true, 'JUZ_NOT_IN_SURAH', {
      juzStart: surah.juzStart,
      juzEnd: surah.juzEnd,
    });
  }
}

const MAX_SLEEP_MS = 24 * 60 * 60 * 1000;

/**
 * A new log can't use an archived list item. A log that already uses it keeps
 * it, so an edit that sends the same item again (keptId) still saves. Built-ins
 * the sync set inactive get the same exemption in the repository's
 * findAccessible* lookups (their keptId argument).
 *
 * This checks the item as it was read, and the log is saved by a later
 * query, so an archive that lands between the two lets that one log use the
 * item. That is accepted: the result is a log on an archived item, which
 * older logs already are, and nothing is lost. (A delete in the same gap is
 * refused by the database instead; see the customization service.)
 */
function assertNotArchived(
  item: { id: string; archivedAt: Date | null },
  field: string,
  label: string,
  keptId?: string | null
): void {
  if (item.archivedAt && item.id !== keptId) {
    throw new AppError(
      422,
      `This ${label} is archived; unarchive it to log with it`,
      true,
      'ITEM_ARCHIVED',
      { field, id: item.id }
    );
  }
}

type PrayerName = 'FAJR' | 'ZUHR' | 'ASR' | 'MAGHRIB' | 'ISHA' | 'JUMMAH';
interface PrayerSlot {
  key: string;
  names: PrayerName[];
}

/** The daily slot a prayer fills: Zuhr and Jumu'ah fill the same one. */
const prayerSlot = (prayerName: string): PrayerSlot =>
  prayerName === 'ZUHR' || prayerName === 'JUMMAH'
    ? { key: 'ZUHR_OR_JUMMAH', names: ['ZUHR', 'JUMMAH'] }
    : { key: prayerName, names: [prayerName as PrayerName] };

export class TrackingService {
  private repo: TrackingRepository;

  constructor() {
    this.repo = new TrackingRepository();
  }

  // ─── Daily Prayers ───────────────────────────────────────────────────────────

  listDailyPrayers(userId: string, params: PaginationParams) {
    return this.repo.findDailyPrayerLogs(userId, params);
  }

  async getDailyPrayer(id: string, userId: string) {
    const log = await this.repo.findDailyPrayerLogById(id, userId);
    if (!log) throw new NotFoundError('Daily prayer log not found');
    return log;
  }

  async createDailyPrayer(userId: string, data: CreateDailyPrayerDto) {
    const status = await this.repo.findAccessiblePrayerStatus(data.prayerStatusId);
    if (!status) throw new BadRequestError('Invalid prayer status ID');
    if (data.prayerLocationId) {
      const loc = await this.repo.findAccessiblePrayerLocation(data.prayerLocationId, userId);
      if (!loc) throw new BadRequestError('Invalid prayer location ID');
      assertNotArchived(loc, 'prayerLocationId', 'prayer location');
    }
    this.assertJummahOnFriday(data.prayerName, data.date);
    const slot = prayerSlot(data.prayerName);
    return this.repo.withPrayerDayLock(userId, slot.key, data.date, async (tx) => {
      await this.assertPrayerNotLogged(userId, slot, data.date, undefined, tx);
      return this.repo.createDailyPrayerLog(userId, data, tx);
    });
  }

  async updateDailyPrayer(id: string, userId: string, data: UpdateDailyPrayerDto) {
    const log = await this.repo.findDailyPrayerLogById(id, userId);
    if (!log) throw new NotFoundError('Daily prayer log not found');
    if (data.prayerStatusId) {
      const status = await this.repo.findAccessiblePrayerStatus(data.prayerStatusId);
      if (!status) throw new BadRequestError('Invalid prayer status ID');
    }
    if (data.prayerLocationId) {
      const loc = await this.repo.findAccessiblePrayerLocation(
        data.prayerLocationId,
        userId,
        log.prayerLocationId
      );
      if (!loc) throw new BadRequestError('Invalid prayer location ID');
      assertNotArchived(loc, 'prayerLocationId', 'prayer location', log.prayerLocationId);
    }
    const savedDate = log.date.toISOString().split('T')[0];
    const prayerName = data.prayerName ?? log.prayerName;
    const date = data.date ?? savedDate;
    // Only check the prayer and day when one of them actually changes, so a
    // log saved before these checks (Zuhr and Jumu'ah on one Friday) can
    // still be edited.
    if (prayerName !== log.prayerName || date !== savedDate) {
      this.assertJummahOnFriday(prayerName, date);
      const slot = prayerSlot(prayerName);
      return this.repo.withPrayerDayLock(userId, slot.key, date, async (tx) => {
        await this.assertPrayerNotLogged(userId, slot, date, id, tx);
        return this.repo.updateDailyPrayerLog(id, data, tx);
      });
    }
    return this.repo.updateDailyPrayerLog(id, data);
  }

  // Jumu'ah is only prayed on Fridays.
  private assertJummahOnFriday(prayerName: string, date: string) {
    if (prayerName === 'JUMMAH' && new Date(`${date}T00:00:00.000Z`).getUTCDay() !== 5) {
      throw new BadRequestError("Jumu'ah can only be logged on a Friday", 'JUMMAH_NOT_FRIDAY');
    }
  }

  // One log per prayer per day: the app shows one circle per prayer, so a
  // second log for the same prayer and date is a conflict, not a new entry.
  // Zuhr and Jumu'ah share a slot: on a Friday it is one or the other.
  private async assertPrayerNotLogged(
    userId: string,
    slot: PrayerSlot,
    date: string,
    excludeId?: string,
    db?: Prisma.TransactionClient
  ) {
    const existing = await this.repo.findDailyPrayerLogForDay(
      userId,
      slot.names,
      date,
      excludeId,
      db
    );
    if (existing) {
      throw new ConflictError(
        slot.names.length > 1
          ? "Zuhr or Jumu'ah is already logged for this date. Update the existing log instead."
          : 'This prayer is already logged for this date. Update the existing log instead.',
        'PRAYER_ALREADY_LOGGED'
      );
    }
  }

  async deleteDailyPrayer(id: string, userId: string) {
    const log = await this.repo.findDailyPrayerLogById(id, userId);
    if (!log) throw new NotFoundError('Daily prayer log not found');
    await this.repo.deleteDailyPrayerLog(id);
  }

  // ─── Other Prayers ───────────────────────────────────────────────────────────

  listOtherPrayers(userId: string, params: PaginationParams) {
    return this.repo.findOtherPrayerLogs(userId, params);
  }

  async getOtherPrayer(id: string, userId: string) {
    const log = await this.repo.findOtherPrayerLogById(id, userId);
    if (!log) throw new NotFoundError('Other prayer log not found');
    return log;
  }

  async createOtherPrayer(userId: string, data: CreateOtherPrayerDto) {
    const type = await this.repo.findAccessibleOtherPrayerType(data.otherPrayerTypeId, userId);
    if (!type) throw new BadRequestError('Invalid other prayer type ID');
    assertNotArchived(type, 'otherPrayerTypeId', 'prayer type');
    this.assertRakahsGiven(type, data.rakahs);
    return this.repo.createOtherPrayerLog(userId, data);
  }

  async updateOtherPrayer(id: string, userId: string, data: UpdateOtherPrayerDto) {
    const log = await this.repo.findOtherPrayerLogById(id, userId);
    if (!log) throw new NotFoundError('Other prayer log not found');
    let type = log.otherPrayerType;
    if (data.otherPrayerTypeId) {
      const newType = await this.repo.findAccessibleOtherPrayerType(
        data.otherPrayerTypeId,
        userId,
        log.otherPrayerTypeId
      );
      if (!newType) throw new BadRequestError('Invalid other prayer type ID');
      assertNotArchived(newType, 'otherPrayerTypeId', 'prayer type', log.otherPrayerTypeId);
      type = newType;
    }
    this.assertRakahsGiven(type, data.rakahs !== undefined ? data.rakahs : log.rakahs);
    return this.repo.updateOtherPrayerLog(id, data);
  }

  // A prayer type marked requiresRakahCount (Tahajjud, Witr, ...) can't be
  // logged without a rakah count.
  private assertRakahsGiven(
    type: { name: string; requiresRakahCount: boolean },
    rakahs: number | null | undefined
  ) {
    if (type.requiresRakahCount && (rakahs === null || rakahs === undefined)) {
      throw new BadRequestError(`${type.name} needs a rakah count`, 'RAKAHS_REQUIRED');
    }
  }

  async deleteOtherPrayer(id: string, userId: string) {
    const log = await this.repo.findOtherPrayerLogById(id, userId);
    if (!log) throw new NotFoundError('Other prayer log not found');
    await this.repo.deleteOtherPrayerLog(id);
  }

  // ─── Quran Logs ──────────────────────────────────────────────────────────────

  listQuranLogs(userId: string, params: PaginationParams) {
    return this.repo.findQuranLogs(userId, params);
  }

  async getQuranLog(id: string, userId: string) {
    const log = await this.repo.findQuranLogById(id, userId);
    if (!log) throw new NotFoundError('Quran log not found');
    return log;
  }

  async createQuranLog(userId: string, data: CreateQuranLogDto) {
    const type = await this.repo.findAccessibleQuranActivityType(data.quranActivityTypeId);
    if (!type) throw new BadRequestError('Invalid Quran activity type ID');
    checkVersesFit(data.surahNumber, data.versesCount);
    checkJuzFits(data.surahNumber, data.juzzNumber);
    // The name always comes from the number, so the two can't disagree.
    return this.repo.createQuranLog(userId, { ...data, surahName: surahNameFor(data.surahNumber) });
  }

  async updateQuranLog(id: string, userId: string, data: UpdateQuranLogDto) {
    const log = await this.repo.findQuranLogById(id, userId);
    if (!log) throw new NotFoundError('Quran log not found');
    if (data.quranActivityTypeId) {
      const type = await this.repo.findAccessibleQuranActivityType(data.quranActivityTypeId);
      if (!type) throw new BadRequestError('Invalid Quran activity type ID');
    }
    if (data.surahNumber !== undefined || data.versesCount !== undefined) {
      checkVersesFit(data.surahNumber ?? log.surahNumber, data.versesCount ?? log.versesCount);
    }
    if (data.surahNumber !== undefined || data.juzzNumber !== undefined) {
      checkJuzFits(
        data.surahNumber ?? log.surahNumber,
        data.juzzNumber !== undefined ? data.juzzNumber : log.juzzNumber
      );
    }
    const { surahName: _ignored, ...rest } = data;
    return this.repo.updateQuranLog(id, {
      ...rest,
      ...(data.surahNumber !== undefined && { surahName: surahNameFor(data.surahNumber) }),
    });
  }

  async deleteQuranLog(id: string, userId: string) {
    const log = await this.repo.findQuranLogById(id, userId);
    if (!log) throw new NotFoundError('Quran log not found');
    await this.repo.deleteQuranLog(id);
  }

  // ─── Dhikr Logs ──────────────────────────────────────────────────────────────

  listDhikrLogs(userId: string, params: PaginationParams) {
    return this.repo.findDhikrLogs(userId, params);
  }

  async getDhikrLog(id: string, userId: string) {
    const log = await this.repo.findDhikrLogById(id, userId);
    if (!log) throw new NotFoundError('Dhikr log not found');
    return log;
  }

  async createDhikrLog(userId: string, data: CreateDhikrLogDto) {
    const type = await this.repo.findAccessibleDhikrType(data.dhikrTypeId, userId);
    if (!type) throw new BadRequestError('Invalid dhikr type ID');
    assertNotArchived(type, 'dhikrTypeId', 'dhikr type');
    return this.repo.createDhikrLog(userId, data);
  }

  async updateDhikrLog(id: string, userId: string, data: UpdateDhikrLogDto) {
    const log = await this.repo.findDhikrLogById(id, userId);
    if (!log) throw new NotFoundError('Dhikr log not found');
    if (data.dhikrTypeId) {
      const type = await this.repo.findAccessibleDhikrType(
        data.dhikrTypeId,
        userId,
        log.dhikrTypeId
      );
      if (!type) throw new BadRequestError('Invalid dhikr type ID');
      assertNotArchived(type, 'dhikrTypeId', 'dhikr type', log.dhikrTypeId);
    }
    return this.repo.updateDhikrLog(id, data);
  }

  async deleteDhikrLog(id: string, userId: string) {
    const log = await this.repo.findDhikrLogById(id, userId);
    if (!log) throw new NotFoundError('Dhikr log not found');
    await this.repo.deleteDhikrLog(id);
  }

  // ─── Fasting Logs ────────────────────────────────────────────────────────────

  listFastingLogs(userId: string, params: PaginationParams) {
    return this.repo.findFastingLogs(userId, params);
  }

  async getFastingLog(id: string, userId: string) {
    const log = await this.repo.findFastingLogById(id, userId);
    if (!log) throw new NotFoundError('Fasting log not found');
    return log;
  }

  async createFastingLog(userId: string, data: CreateFastingLogDto) {
    const type = await this.repo.findAccessibleFastingType(data.fastingTypeId, userId);
    if (!type) throw new BadRequestError('Invalid fasting type ID');
    assertNotArchived(type, 'fastingTypeId', 'fasting type');
    return this.repo.createFastingLog(userId, data);
  }

  async updateFastingLog(id: string, userId: string, data: UpdateFastingLogDto) {
    const log = await this.repo.findFastingLogById(id, userId);
    if (!log) throw new NotFoundError('Fasting log not found');
    if (data.fastingTypeId) {
      const type = await this.repo.findAccessibleFastingType(
        data.fastingTypeId,
        userId,
        log.fastingTypeId
      );
      if (!type) throw new BadRequestError('Invalid fasting type ID');
      assertNotArchived(type, 'fastingTypeId', 'fasting type', log.fastingTypeId);
    }
    return this.repo.updateFastingLog(id, data);
  }

  async deleteFastingLog(id: string, userId: string) {
    const log = await this.repo.findFastingLogById(id, userId);
    if (!log) throw new NotFoundError('Fasting log not found');
    await this.repo.deleteFastingLog(id);
  }

  // ─── Charity Logs ────────────────────────────────────────────────────────────

  listCharityLogs(userId: string, params: PaginationParams) {
    return this.repo.findCharityLogs(userId, params);
  }

  async getCharityLog(id: string, userId: string) {
    const log = await this.repo.findCharityLogById(id, userId);
    if (!log) throw new NotFoundError('Charity log not found');
    return log;
  }

  async createCharityLog(userId: string, data: CreateCharityLogDto) {
    const type = await this.repo.findAccessibleCharityType(data.charityTypeId, userId);
    if (!type) throw new BadRequestError('Invalid charity type ID');
    assertNotArchived(type, 'charityTypeId', 'charity type');
    return this.repo.createCharityLog(userId, data);
  }

  async updateCharityLog(id: string, userId: string, data: UpdateCharityLogDto) {
    const log = await this.repo.findCharityLogById(id, userId);
    if (!log) throw new NotFoundError('Charity log not found');
    if (data.charityTypeId) {
      const type = await this.repo.findAccessibleCharityType(
        data.charityTypeId,
        userId,
        log.charityTypeId
      );
      if (!type) throw new BadRequestError('Invalid charity type ID');
      assertNotArchived(type, 'charityTypeId', 'charity type', log.charityTypeId);
    }
    return this.repo.updateCharityLog(id, data);
  }

  async deleteCharityLog(id: string, userId: string) {
    const log = await this.repo.findCharityLogById(id, userId);
    if (!log) throw new NotFoundError('Charity log not found');
    await this.repo.deleteCharityLog(id);
  }

  // ─── Islamic Study Logs ──────────────────────────────────────────────────────

  listIslamicStudyLogs(userId: string, params: PaginationParams) {
    return this.repo.findIslamicStudyLogs(userId, params);
  }

  async getIslamicStudyLog(id: string, userId: string) {
    const log = await this.repo.findIslamicStudyLogById(id, userId);
    if (!log) throw new NotFoundError('Islamic study log not found');
    return log;
  }

  async createIslamicStudyLog(userId: string, data: CreateIslamicStudyLogDto) {
    const subject = await this.repo.findAccessibleIslamicStudySubject(data.subjectId, userId);
    if (!subject) throw new BadRequestError('Invalid Islamic study subject ID');
    assertNotArchived(subject, 'subjectId', 'study subject');
    const mode = await this.repo.findAccessibleStudyMode(data.studyModeId, userId);
    if (!mode) throw new BadRequestError('Invalid study mode ID');
    assertNotArchived(mode, 'studyModeId', 'study mode');
    return this.repo.createIslamicStudyLog(userId, data);
  }

  async updateIslamicStudyLog(id: string, userId: string, data: UpdateIslamicStudyLogDto) {
    const log = await this.repo.findIslamicStudyLogById(id, userId);
    if (!log) throw new NotFoundError('Islamic study log not found');
    if (data.subjectId) {
      const subject = await this.repo.findAccessibleIslamicStudySubject(
        data.subjectId,
        userId,
        log.subjectId
      );
      if (!subject) throw new BadRequestError('Invalid Islamic study subject ID');
      assertNotArchived(subject, 'subjectId', 'study subject', log.subjectId);
    }
    if (data.studyModeId) {
      const mode = await this.repo.findAccessibleStudyMode(
        data.studyModeId,
        userId,
        log.studyModeId
      );
      if (!mode) throw new BadRequestError('Invalid study mode ID');
      assertNotArchived(mode, 'studyModeId', 'study mode', log.studyModeId);
    }
    return this.repo.updateIslamicStudyLog(id, data);
  }

  async deleteIslamicStudyLog(id: string, userId: string) {
    const log = await this.repo.findIslamicStudyLogById(id, userId);
    if (!log) throw new NotFoundError('Islamic study log not found');
    await this.repo.deleteIslamicStudyLog(id);
  }

  // ─── Skill Progress Logs ─────────────────────────────────────────────────────

  listSkillProgressLogs(userId: string, params: PaginationParams) {
    return this.repo.findSkillProgressLogs(userId, params);
  }

  async getSkillProgressLog(id: string, userId: string) {
    const log = await this.repo.findSkillProgressLogById(id, userId);
    if (!log) throw new NotFoundError('Skill progress log not found');
    return log;
  }

  async createSkillProgressLog(userId: string, data: CreateSkillProgressLogDto) {
    const skill = await this.repo.findUserSkill(data.skillId, userId);
    if (!skill) throw new BadRequestError('Skill not found or not owned by user');
    assertNotArchived(skill, 'skillId', 'skill');
    if (data.skillTopicId) {
      const topic = await this.repo.findSkillTopic(data.skillTopicId, data.skillId);
      if (!topic) throw new BadRequestError('Skill topic does not belong to the specified skill');
      assertNotArchived(topic, 'skillTopicId', 'skill topic');
    }
    return this.repo.createSkillProgressLog(userId, data);
  }

  async updateSkillProgressLog(id: string, userId: string, data: UpdateSkillProgressLogDto) {
    const log = await this.repo.findSkillProgressLogById(id, userId);
    if (!log) throw new NotFoundError('Skill progress log not found');
    const skillId = data.skillId ?? log.skillId;
    if (data.skillId) {
      const skill = await this.repo.findUserSkill(data.skillId, userId);
      if (!skill) throw new BadRequestError('Skill not found or not owned by user');
      assertNotArchived(skill, 'skillId', 'skill', log.skillId);
    }
    // Check the topic the log ends up with, the stored one too when only the
    // skill changes, so a log can't point at another skill's topic.
    const skillTopicId = data.skillTopicId !== undefined ? data.skillTopicId : log.skillTopicId;
    if (skillTopicId) {
      const topic = await this.repo.findSkillTopic(skillTopicId, skillId);
      if (!topic) throw new BadRequestError('Skill topic does not belong to the specified skill');
      assertNotArchived(topic, 'skillTopicId', 'skill topic', log.skillTopicId);
    }
    return this.repo.updateSkillProgressLog(id, data);
  }

  async deleteSkillProgressLog(id: string, userId: string) {
    const log = await this.repo.findSkillProgressLogById(id, userId);
    if (!log) throw new NotFoundError('Skill progress log not found');
    await this.repo.deleteSkillProgressLog(id);
  }

  // ─── Fitness Logs ────────────────────────────────────────────────────────────

  listFitnessLogs(userId: string, params: PaginationParams) {
    return this.repo.findFitnessLogs(userId, params);
  }

  async getFitnessLog(id: string, userId: string) {
    const log = await this.repo.findFitnessLogById(id, userId);
    if (!log) throw new NotFoundError('Fitness log not found');
    return log;
  }

  async createFitnessLog(userId: string, data: CreateFitnessLogDto) {
    const activity = await this.repo.findAccessibleFitnessActivity(data.fitnessActivityId, userId);
    if (!activity) throw new BadRequestError('Invalid fitness activity ID');
    assertNotArchived(activity, 'fitnessActivityId', 'fitness activity');
    if (data.fitnessIntensityId) {
      const intensity = await this.repo.findAccessibleFitnessIntensity(data.fitnessIntensityId);
      if (!intensity) throw new BadRequestError('Invalid fitness intensity ID');
    }
    return this.repo.createFitnessLog(userId, data);
  }

  async updateFitnessLog(id: string, userId: string, data: UpdateFitnessLogDto) {
    const log = await this.repo.findFitnessLogById(id, userId);
    if (!log) throw new NotFoundError('Fitness log not found');
    if (data.fitnessActivityId) {
      const activity = await this.repo.findAccessibleFitnessActivity(
        data.fitnessActivityId,
        userId,
        log.fitnessActivityId
      );
      if (!activity) throw new BadRequestError('Invalid fitness activity ID');
      assertNotArchived(activity, 'fitnessActivityId', 'fitness activity', log.fitnessActivityId);
    }
    if (data.fitnessIntensityId) {
      const intensity = await this.repo.findAccessibleFitnessIntensity(data.fitnessIntensityId);
      if (!intensity) throw new BadRequestError('Invalid fitness intensity ID');
    }
    return this.repo.updateFitnessLog(id, data);
  }

  async deleteFitnessLog(id: string, userId: string) {
    const log = await this.repo.findFitnessLogById(id, userId);
    if (!log) throw new NotFoundError('Fitness log not found');
    await this.repo.deleteFitnessLog(id);
  }

  // ─── Nutrition Logs ──────────────────────────────────────────────────────────

  listNutritionLogs(userId: string, params: PaginationParams) {
    return this.repo.findNutritionLogs(userId, params);
  }

  async getNutritionLog(id: string, userId: string) {
    const log = await this.repo.findNutritionLogById(id, userId);
    if (!log) throw new NotFoundError('Nutrition log not found');
    return log;
  }

  async createNutritionLog(userId: string, data: CreateNutritionLogDto) {
    const food = await this.repo.findAccessibleNutritionFood(data.nutritionFoodId, userId);
    if (!food) throw new BadRequestError('Invalid nutrition food ID');
    assertNotArchived(food, 'nutritionFoodId', 'food');
    return this.repo.createNutritionLog(userId, data);
  }

  async updateNutritionLog(id: string, userId: string, data: UpdateNutritionLogDto) {
    const log = await this.repo.findNutritionLogById(id, userId);
    if (!log) throw new NotFoundError('Nutrition log not found');
    if (data.nutritionFoodId) {
      const food = await this.repo.findAccessibleNutritionFood(
        data.nutritionFoodId,
        userId,
        log.nutritionFoodId
      );
      if (!food) throw new BadRequestError('Invalid nutrition food ID');
      assertNotArchived(food, 'nutritionFoodId', 'food', log.nutritionFoodId);
    }
    return this.repo.updateNutritionLog(id, data);
  }

  async deleteNutritionLog(id: string, userId: string) {
    const log = await this.repo.findNutritionLogById(id, userId);
    if (!log) throw new NotFoundError('Nutrition log not found');
    await this.repo.deleteNutritionLog(id);
  }

  // ─── Sleep Logs ──────────────────────────────────────────────────────────────

  listSleepLogs(userId: string, params: PaginationParams) {
    return this.repo.findSleepLogs(userId, params);
  }

  async getSleepLog(id: string, userId: string) {
    const log = await this.repo.findSleepLogById(id, userId);
    if (!log) throw new NotFoundError('Sleep log not found');
    return log;
  }

  async createSleepLog(userId: string, data: CreateSleepLogDto) {
    if (new Date(data.wakeupTime) <= new Date(data.bedtime)) {
      throw new BadRequestError('Wake up time must be after bedtime');
    }
    if (new Date(data.wakeupTime).getTime() - new Date(data.bedtime).getTime() > MAX_SLEEP_MS) {
      throw new BadRequestError('A night of sleep can be at most 24 hours');
    }
    return this.repo.withSleepLock(userId, async (tx) => {
      await this.assertNoSleepOverlap(userId, data.bedtime, data.wakeupTime, undefined, tx);
      return this.repo.createSleepLog(userId, data, tx);
    });
  }

  async updateSleepLog(id: string, userId: string, data: UpdateSleepLogDto) {
    const log = await this.repo.findSleepLogById(id, userId);
    if (!log) throw new NotFoundError('Sleep log not found');
    const bedtime = data.bedtime ?? log.bedtime.toISOString();
    const wakeupTime = data.wakeupTime ?? log.wakeupTime.toISOString();
    if (new Date(wakeupTime) <= new Date(bedtime)) {
      throw new BadRequestError('Wake up time must be after bedtime');
    }
    if (new Date(wakeupTime).getTime() - new Date(bedtime).getTime() > MAX_SLEEP_MS) {
      throw new BadRequestError('A night of sleep can be at most 24 hours');
    }
    if (data.bedtime || data.wakeupTime) {
      return this.repo.withSleepLock(userId, async (tx) => {
        await this.assertNoSleepOverlap(userId, bedtime, wakeupTime, id, tx);
        return this.repo.updateSleepLog(id, data, tx);
      });
    }
    return this.repo.updateSleepLog(id, data);
  }

  // Two nights of sleep for the same person cannot share any time.
  private async assertNoSleepOverlap(
    userId: string,
    bedtime: string,
    wakeupTime: string,
    excludeId: string | undefined,
    db: Prisma.TransactionClient
  ) {
    const other = await this.repo.findOverlappingSleepLog(
      userId,
      new Date(bedtime),
      new Date(wakeupTime),
      excludeId,
      db
    );
    if (other) {
      throw new AppError(
        409,
        'This sleep overlaps another sleep log. Change the times or update the existing log instead.',
        true,
        'SLEEP_OVERLAP',
        {
          conflictingLogId: other.id,
          bedtime: other.bedtime.toISOString(),
          wakeupTime: other.wakeupTime.toISOString(),
        }
      );
    }
  }

  async deleteSleepLog(id: string, userId: string) {
    const log = await this.repo.findSleepLogById(id, userId);
    if (!log) throw new NotFoundError('Sleep log not found');
    await this.repo.deleteSleepLog(id);
  }

  // ─── Fitrah Practice Logs ────────────────────────────────────────────────────

  listFitrahPracticeLogs(userId: string, params: PaginationParams) {
    return this.repo.findFitrahPracticeLogs(userId, params);
  }

  async getFitrahPracticeLog(id: string, userId: string) {
    const log = await this.repo.findFitrahPracticeLogById(id, userId);
    if (!log) throw new NotFoundError('Fitrah practice log not found');
    return log;
  }

  async createFitrahPracticeLog(userId: string, data: CreateFitrahPracticeLogDto) {
    for (const practiceId of data.practices) {
      const practice = await this.repo.findAccessibleFitrahPractice(practiceId, userId);
      if (!practice) throw new BadRequestError(`Invalid fitrah practice ID: ${practiceId}`);
      assertNotArchived(practice, 'practices', 'fitrah practice');
    }
    return this.repo.createFitrahPracticeLog(userId, data);
  }

  async updateFitrahPracticeLog(id: string, userId: string, data: UpdateFitrahPracticeLogDto) {
    const log = await this.repo.findFitrahPracticeLogById(id, userId);
    if (!log) throw new NotFoundError('Fitrah practice log not found');
    if (data.practices) {
      // Practices the log already has may stay on it even if archived or
      // (a built-in) set inactive since.
      const kept = new Set(log.practices.map((p) => p.practiceId));
      for (const practiceId of data.practices) {
        const practice = await this.repo.findAccessibleFitrahPractice(
          practiceId,
          userId,
          kept.has(practiceId) ? practiceId : null
        );
        if (!practice) throw new BadRequestError(`Invalid fitrah practice ID: ${practiceId}`);
        if (!kept.has(practiceId)) assertNotArchived(practice, 'practices', 'fitrah practice');
      }
    }
    return this.repo.updateFitrahPracticeLog(id, data);
  }

  async deleteFitrahPracticeLog(id: string, userId: string) {
    const log = await this.repo.findFitrahPracticeLogById(id, userId);
    if (!log) throw new NotFoundError('Fitrah practice log not found');
    await this.repo.deleteFitrahPracticeLog(id);
  }

  // ─── Tasks ───────────────────────────────────────────────────────────────────

  listTasks(userId: string, params: PaginationParams) {
    return this.repo.findTasks(userId, params);
  }

  async getTask(id: string, userId: string) {
    const task = await this.repo.findTaskById(id, userId);
    if (!task) throw new NotFoundError('Task not found');
    return task;
  }

  async createTask(userId: string, data: CreateTaskDto) {
    if (data.intentionId) {
      const intention = await this.repo.findUserIntention(data.intentionId, userId);
      if (!intention) throw new BadRequestError('Intention not found or not owned by user');
      assertNotArchived(intention, 'intentionId', 'intention');
    }
    if (data.taskPriorityId) {
      const priority = await this.repo.findUserTaskPriority(data.taskPriorityId);
      if (!priority) throw new BadRequestError('Invalid task priority ID');
    }
    if (data.taskStatusId) {
      const status = await this.repo.findUserTaskStatus(data.taskStatusId);
      if (!status) throw new BadRequestError('Invalid task status ID');
    }
    return this.repo.createTask(userId, data);
  }

  async updateTask(id: string, userId: string, data: UpdateTaskDto) {
    const task = await this.repo.findTaskById(id, userId);
    if (!task) throw new NotFoundError('Task not found');
    if (data.intentionId) {
      const intention = await this.repo.findUserIntention(data.intentionId, userId);
      if (!intention) throw new BadRequestError('Intention not found or not owned by user');
      assertNotArchived(intention, 'intentionId', 'intention', task.intentionId);
    }
    if (data.taskPriorityId) {
      const priority = await this.repo.findUserTaskPriority(data.taskPriorityId);
      if (!priority) throw new BadRequestError('Invalid task priority ID');
    }
    if (data.taskStatusId) {
      const status = await this.repo.findUserTaskStatus(data.taskStatusId);
      if (!status) throw new BadRequestError('Invalid task status ID');
    }
    return this.repo.updateTask(id, data);
  }

  async deleteTask(id: string, userId: string) {
    const task = await this.repo.findTaskById(id, userId);
    if (!task) throw new NotFoundError('Task not found');
    await this.repo.deleteTask(id);
  }

  // ─── Intention Logs ──────────────────────────────────────────────────────────

  listIntentionLogs(userId: string, params: PaginationParams) {
    return this.repo.findIntentionLogs(userId, params);
  }

  async getIntentionLog(id: string, userId: string) {
    const log = await this.repo.findIntentionLogById(id, userId);
    if (!log) throw new NotFoundError('Intention log not found');
    return log;
  }

  async createIntentionLog(userId: string, data: CreateIntentionLogDto) {
    const intention = await this.repo.findUserIntention(data.intentionId, userId);
    if (!intention) throw new BadRequestError('Intention not found or not owned by user');
    assertNotArchived(intention, 'intentionId', 'intention');
    if (data.startDate && data.endDate && data.endDate < data.startDate) {
      throw new BadRequestError('endDate must be on or after startDate');
    }
    return this.repo.createIntentionLog(userId, data);
  }

  async updateIntentionLog(id: string, userId: string, data: UpdateIntentionLogDto) {
    const log = await this.repo.findIntentionLogById(id, userId);
    if (!log) throw new NotFoundError('Intention log not found');
    if (data.intentionId) {
      const intention = await this.repo.findUserIntention(data.intentionId, userId);
      if (!intention) throw new BadRequestError('Intention not found or not owned by user');
      assertNotArchived(intention, 'intentionId', 'intention', log.intentionId);
    }
    // null clears a date, so only fall back to the stored value when the field is absent
    const startDate =
      data.startDate !== undefined ? data.startDate : log.startDate?.toISOString().split('T')[0];
    const endDate =
      data.endDate !== undefined ? data.endDate : log.endDate?.toISOString().split('T')[0];
    if (startDate && endDate && endDate < startDate) {
      throw new BadRequestError('endDate must be on or after startDate');
    }
    return this.repo.updateIntentionLog(id, data);
  }

  async deleteIntentionLog(id: string, userId: string) {
    const log = await this.repo.findIntentionLogById(id, userId);
    if (!log) throw new NotFoundError('Intention log not found');
    await this.repo.deleteIntentionLog(id);
  }

  // ─── Day summary ─────────────────────────────────────────────────────────────

  getDaySummary(userId: string, date: string) {
    return this.repo.findDaySummary(userId, date);
  }

  getDaysSummary(userId: string, startDate: string, endDate: string) {
    return this.repo.findDaysSummary(userId, startDate, endDate);
  }

  /** Calendars and report totals for the Rhythm views (see insights.ts for what counts). */
  getRangeInsights(userId: string, startDate: string, endDate: string, today?: string) {
    return findRangeInsights(userId, startDate, endDate, today ?? null);
  }

  async getFirstDay(userId: string) {
    return { date: await this.repo.findFirstDay(userId) };
  }
}
