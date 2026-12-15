import { PrismaClient } from '@prisma/client';
import bcrypt from 'bcryptjs';

const prisma = new PrismaClient();

type BuiltInSeed = {
  name: string;
  /** Older built-in names for the same item, renamed in place. */
  renamedFrom?: string[];
  requiresRakahCount?: boolean;
  /** Dhikr only: the Arabic text shown on the counter. */
  arabicText?: string;
};

type BuiltInRow = { id: string; name: string };

// The shape the ten built-in list models share, enough for syncing them.
type BuiltInDelegate = {
  findFirst(args: { where: object }): Promise<BuiltInRow | null>;
  create(args: { data: object }): Promise<BuiltInRow>;
  update(args: { where: { id: string }; data: object }): Promise<BuiltInRow>;
  updateMany(args: { where: object; data: object }): Promise<{ count: number }>;
};

async function syncBuiltIns(
  label: string,
  model: unknown,
  items: BuiltInSeed[]
): Promise<BuiltInRow[]> {
  const delegate = model as BuiltInDelegate;
  const rows: BuiltInRow[] = [];
  for (const { renamedFrom = [], ...item } of items) {
    const data = { ...item, isDefault: true, isActive: true };
    const existing =
      (await delegate.findFirst({
        where: { userId: null, name: { equals: item.name, mode: 'insensitive' } },
      })) ??
      (renamedFrom.length
        ? await delegate.findFirst({ where: { userId: null, name: { in: renamedFrom } } })
        : null);
    rows.push(
      existing
        ? await delegate.update({ where: { id: existing.id }, data })
        : await delegate.create({ data })
    );
  }
  const retired = await delegate.updateMany({
    where: { userId: null, isActive: true, id: { notIn: rows.map((row) => row.id) } },
    data: { isActive: false },
  });
  console.log(`  ✓ ${rows.length} default ${label} (${retired.count} older ones set inactive)`);
  return rows;
}

function builtIn(rows: BuiltInRow[], name: string): BuiltInRow {
  const row = rows.find((r) => r.name === name);
  if (!row) throw new Error(`Built-in item "${name}" was not seeded`);
  return row;
}

async function main() {
  console.log('🌱 Starting database seed...\n');

  // ============================================================================
  // PHASE 1: REFERENCE TABLES (System-wide, no user dependencies)
  // ============================================================================

  console.log('📋 Seeding reference tables...');

  // Prayer Status Options
  const prayerStatuses = await Promise.all([
    prisma.prayerStatus.upsert({
      where: { name: 'PRAYED_ON_TIME' },
      update: {},
      create: {
        name: 'PRAYED_ON_TIME',
        label: 'Prayed on Time',
        sortOrder: 1,
        isActive: true,
      },
    }),
    prisma.prayerStatus.upsert({
      where: { name: 'PRAYED_LATE' },
      update: {},
      create: {
        name: 'PRAYED_LATE',
        label: 'Prayed Late',
        sortOrder: 2,
        isActive: true,
      },
    }),
    prisma.prayerStatus.upsert({
      where: { name: 'QADA' },
      update: {},
      create: {
        name: 'QADA',
        label: 'Qada',
        sortOrder: 3,
        isActive: true,
      },
    }),
    prisma.prayerStatus.upsert({
      where: { name: 'MISSED' },
      update: {},
      create: {
        name: 'MISSED',
        label: 'Missed',
        sortOrder: 4,
        isActive: true,
      },
    }),
  ]);
  console.log(`  ✓ Created ${prayerStatuses.length} prayer statuses`);

  // Quran Activity Types
  const quranActivityTypes = await Promise.all([
    prisma.quranActivityType.upsert({
      where: { name: 'RECITATION' },
      update: {},
      create: {
        name: 'RECITATION',
        label: 'Recitation',
        sortOrder: 1,
        isActive: true,
      },
    }),
    prisma.quranActivityType.upsert({
      where: { name: 'MEMORIZATION' },
      update: {},
      create: {
        name: 'MEMORIZATION',
        label: 'Memorization',
        sortOrder: 2,
        isActive: true,
      },
    }),
    prisma.quranActivityType.upsert({
      where: { name: 'REVISION' },
      update: {},
      create: {
        name: 'REVISION',
        label: 'Revision',
        sortOrder: 3,
        isActive: true,
      },
    }),
    prisma.quranActivityType.upsert({
      where: { name: 'TAFSIR' },
      update: {},
      create: {
        name: 'TAFSIR',
        label: 'Tafsir',
        sortOrder: 4,
        isActive: true,
      },
    }),
    prisma.quranActivityType.upsert({
      where: { name: 'TRANSLATION' },
      update: {},
      create: {
        name: 'TRANSLATION',
        label: 'Translation',
        sortOrder: 5,
        isActive: true,
      },
    }),
    prisma.quranActivityType.upsert({
      where: { name: 'LISTENING' },
      update: {},
      create: {
        name: 'LISTENING',
        label: 'Listening',
        sortOrder: 6,
        isActive: true,
      },
    }),
  ]);
  console.log(`  ✓ Created ${quranActivityTypes.length} Quran activity types`);

  // Task Priority Levels
  const taskPriorities = await Promise.all([
    prisma.taskPriority.upsert({
      where: { name: 'HIGH' },
      update: {},
      create: {
        name: 'HIGH',
        label: 'High',
        sortOrder: 1,
        isActive: true,
      },
    }),
    prisma.taskPriority.upsert({
      where: { name: 'MEDIUM' },
      update: {},
      create: {
        name: 'MEDIUM',
        label: 'Medium',
        sortOrder: 2,
        isActive: true,
      },
    }),
    prisma.taskPriority.upsert({
      where: { name: 'LOW' },
      update: {},
      create: {
        name: 'LOW',
        label: 'Low',
        sortOrder: 3,
        isActive: true,
      },
    }),
  ]);
  console.log(`  ✓ Created ${taskPriorities.length} task priorities`);

  // Task Status Options
  const taskStatuses = await Promise.all([
    prisma.taskStatus.upsert({
      where: { name: 'NOT_STARTED' },
      update: {},
      create: {
        name: 'NOT_STARTED',
        label: 'Not Started',
        sortOrder: 1,
        isActive: true,
      },
    }),
    prisma.taskStatus.upsert({
      where: { name: 'IN_PROGRESS' },
      update: {},
      create: {
        name: 'IN_PROGRESS',
        label: 'In Progress',
        sortOrder: 2,
        isActive: true,
      },
    }),
    prisma.taskStatus.upsert({
      where: { name: 'COMPLETED' },
      update: {},
      create: {
        name: 'COMPLETED',
        label: 'Completed',
        sortOrder: 3,
        isActive: true,
      },
    }),
  ]);
  console.log(`  ✓ Created ${taskStatuses.length} task statuses`);

  // Fitness Intensity Levels
  const fitnessIntensities = await Promise.all([
    prisma.fitnessIntensity.upsert({
      where: { name: 'LOW' },
      update: {},
      create: {
        name: 'LOW',
        label: 'Low',
        sortOrder: 1,
        isActive: true,
      },
    }),
    prisma.fitnessIntensity.upsert({
      where: { name: 'MEDIUM' },
      update: {},
      create: {
        name: 'MEDIUM',
        label: 'Medium',
        sortOrder: 2,
        isActive: true,
      },
    }),
    prisma.fitnessIntensity.upsert({
      where: { name: 'HIGH' },
      update: {},
      create: {
        name: 'HIGH',
        label: 'High',
        sortOrder: 3,
        isActive: true,
      },
    }),
  ]);
  console.log(`  ✓ Created ${fitnessIntensities.length} fitness intensities`);

  // ============================================================================
  // PHASE 2: DEFAULT CUSTOMIZATION OPTIONS (userId = null, isDefault = true)
  // ============================================================================

  console.log('\n🎨 Seeding default customization options...');

  // The built-in items match the lists on the app's screens (decided 15 Dec).
  // Each list is synced, not only created: an item already there under the same
  // name (ignoring case) or under an older name in `renamedFrom` is updated in
  // place, so logs that point to it follow the new name. Older built-ins that
  // are no longer on a list are set inactive rather than deleted, because
  // existing logs still point to them.

  const defaultPrayerLocations = await syncBuiltIns('prayer locations', prisma.prayerLocation, [
    { name: 'Home' },
    { name: 'Masjid' },
    { name: 'Work' },
  ]);

  const defaultOtherPrayerTypes = await syncBuiltIns('other prayer types', prisma.otherPrayerType, [
    { name: 'Sunnah', requiresRakahCount: true },
    { name: 'Witr', requiresRakahCount: true },
    { name: 'Duha', requiresRakahCount: true },
    { name: 'Tahajjud', requiresRakahCount: true },
    { name: 'Istikhara', requiresRakahCount: true },
  ]);

  await syncBuiltIns('dhikr types', prisma.dhikrType, [
    { name: 'Subhanallah', arabicText: 'سُبْحَانَ اللَّهِ' },
    { name: 'Alhamdulillah', arabicText: 'الْحَمْدُ لِلَّهِ' },
    { name: 'Allahu akbar', arabicText: 'اللَّهُ أَكْبَرُ' },
    { name: 'Istighfar', arabicText: 'أَسْتَغْفِرُ اللَّهَ' },
    { name: 'Salawat', arabicText: 'اللَّهُمَّ صَلِّ عَلَى مُحَمَّدٍ' },
  ]);

  const defaultFastingTypes = await syncBuiltIns('fasting types', prisma.fastingType, [
    { name: 'Monday or Thursday' },
    { name: 'White days', renamedFrom: ['Ayyam Al Bidh'] },
    { name: 'Making up a Ramadan fast' },
    { name: 'Ramadan' },
    { name: 'Arafah' },
    { name: 'Ashura' },
    { name: 'Shawwal six' },
  ]);

  const defaultCharityTypes = await syncBuiltIns('charity types', prisma.charityType, [
    { name: 'Sadaqah' },
    { name: 'Zakat', renamedFrom: ['Zakah'] },
    { name: 'Sadaqah jariyah' },
    { name: 'Helping someone' },
    { name: 'Time given' },
    { name: 'A kind word' },
  ]);

  const defaultIslamicStudySubjects = await syncBuiltIns(
    'Islamic study subjects',
    prisma.islamicStudySubject,
    [
      { name: 'Tafsir' },
      { name: 'Hadith', renamedFrom: ['Hadith Studies'] },
      { name: 'Fiqh of prayer' },
      { name: 'Seerah' },
      { name: 'Aqeedah' },
      { name: 'Arabic' },
    ]
  );

  const defaultStudyModes = await syncBuiltIns('study modes', prisma.studyMode, [
    { name: 'With a teacher', renamedFrom: ['One on One with Teacher'] },
    { name: 'Class' },
    { name: 'Book', renamedFrom: ['Reading Book'] },
    { name: 'Online lecture', renamedFrom: ['Lecture Video'] },
    { name: 'Podcast' },
  ]);

  const defaultFitnessActivities = await syncBuiltIns(
    'fitness activities',
    prisma.fitnessActivity,
    [
      { name: 'Walking' },
      { name: 'Running' },
      { name: 'Gym' },
      { name: 'Swimming' },
      { name: 'Cycling' },
      { name: 'Football' },
    ]
  );

  const defaultNutritionFoods = await syncBuiltIns('nutrition foods', prisma.nutritionFood, [
    { name: 'Dates' },
    { name: 'Honey' },
    { name: 'Water' },
    { name: 'Black seed' },
    { name: 'Olive oil' },
    { name: 'Milk' },
  ]);

  const defaultFitrahPractices = await syncBuiltIns('fitrah practices', prisma.fitrahPractice, [
    { name: 'Miswak' },
    { name: 'Clipping nails', renamedFrom: ['Trimming Nails'] },
    { name: 'Trimming the moustache' },
    { name: 'Removing underarm hair' },
    { name: 'Removing pubic hair' },
  ]);

  // ============================================================================
  // PHASE 3: USER ACCOUNTS
  // ============================================================================

  console.log('\n👤 Seeding users...');

  const hashedPassword = await bcrypt.hash('Test@123', 10);

  const user1 = await prisma.user.upsert({
    where: { email: 'ahmed@muhasabah.app' },
    update: {},
    create: {
      email: 'ahmed@muhasabah.app',
      password: hashedPassword,
      isEmailVerified: true,
      displayName: 'Ahmed Khan',
      age: 28,
      city: 'Jeddah',
      country: 'Saudi Arabia',
      isOnboarded: true,
      isActive: true,
      lastLoginAt: new Date('2026-02-04T10:00:00Z'),
    },
  });
  console.log(`  ✓ Created user: ${user1.email}`);

  const user2 = await prisma.user.upsert({
    where: { email: 'fatima@muhasabah.app' },
    update: {},
    create: {
      email: 'fatima@muhasabah.app',
      password: hashedPassword,
      isEmailVerified: true,
      displayName: 'Fatima Zahra',
      age: 24,
      city: 'Kuala Lumpur',
      country: 'Malaysia',
      isOnboarded: true,
      isActive: true,
      lastLoginAt: new Date('2026-02-03T14:30:00Z'),
    },
  });
  console.log(`  ✓ Created user: ${user2.email}`);

  // ============================================================================
  // PHASE 4: USER-SPECIFIC CONFIGURATION
  // ============================================================================

  console.log('\n⚙️  Seeding user configurations...');

  // Prayer Times Config for User 1 (Automatic)
  await prisma.prayerTimesConfig.upsert({
    where: { userId: user1.id },
    update: {},
    create: {
      userId: user1.id,
      calculationMode: 'AUTOMATIC',
      apiMethod: 'MWL',
      lastFetchedAt: new Date('2026-02-04T00:00:00Z'),
      fajrAdjustment: 0,
      zuhrAdjustment: 0,
      asrAdjustment: 0,
      maghribAdjustment: 0,
      ishaAdjustment: 5, // 5 minutes delay
    },
  });
  console.log(`  ✓ Created prayer times config for ${user1.displayName} (Automatic)`);

  // Prayer Times Config for User 2 (Manual)
  await prisma.prayerTimesConfig.upsert({
    where: { userId: user2.id },
    update: {},
    create: {
      userId: user2.id,
      calculationMode: 'MANUAL',
      manualFajr: '05:45',
      manualZuhr: '13:15',
      manualAsr: '16:30',
      manualMaghrib: '19:00',
      manualIsha: '20:15',
      fajrAdjustment: 0,
      zuhrAdjustment: 0,
      asrAdjustment: 0,
      maghribAdjustment: 0,
      ishaAdjustment: 0,
    },
  });
  console.log(`  ✓ Created prayer times config for ${user2.displayName} (Manual)`);

  // ============================================================================
  // PHASE 5: USER CUSTOMIZATIONS
  // ============================================================================

  console.log('\n🎨 Seeding user-specific customizations...');

  // Custom Prayer Location for User 1
  const customLocation = await prisma.prayerLocation.upsert({
    where: { userId_name: { userId: user1.id, name: 'University Prayer Room' } },
    update: {},
    create: {
      userId: user1.id,
      name: 'University Prayer Room',
      isDefault: false,
      isActive: true,
    },
  });
  console.log(`  ✓ Created custom prayer location for ${user1.displayName}`);

  // Custom Dhikr Type for User 2
  const customDhikr = await prisma.dhikrType.upsert({
    where: { userId_name: { userId: user2.id, name: 'Salawat on Prophet' } },
    update: {},
    create: {
      userId: user2.id,
      name: 'Salawat on Prophet',
      isDefault: false,
      isActive: true,
    },
  });
  console.log(`  ✓ Created custom dhikr type for ${user2.displayName}`);

  // Skills for User 1
  const skillTypeScript = await prisma.skill.upsert({
    where: { userId_name: { userId: user1.id, name: 'TypeScript' } },
    update: {},
    create: {
      userId: user1.id,
      name: 'TypeScript',
      isActive: true,
    },
  });

  await prisma.skillTopic.upsert({
    where: { skillId_name: { skillId: skillTypeScript.id, name: 'Advanced Types' } },
    update: {},
    create: { skillId: skillTypeScript.id, name: 'Advanced Types', isPending: false },
  });
  await prisma.skillTopic.upsert({
    where: { skillId_name: { skillId: skillTypeScript.id, name: 'Generics' } },
    update: {},
    create: { skillId: skillTypeScript.id, name: 'Generics', isPending: true },
  });
  console.log(`  ✓ Created skill 'TypeScript' with 2 topics for ${user1.displayName}`);

  // Intentions for User 1
  const intentionFitness = await prisma.intention.upsert({
    where: { userId_name: { userId: user1.id, name: 'Get fit for Hajj' } },
    update: {},
    create: {
      userId: user1.id,
      name: 'Get fit for Hajj',
      isActive: true,
    },
  });
  console.log(`  ✓ Created intention for ${user1.displayName}`);

  // ============================================================================
  // PHASE 6: TRACKING LOGS
  // ============================================================================

  console.log('\n📊 Seeding tracking logs...');

  // Daily Prayer Logs for User 1
  await prisma.dailyPrayerLog.createMany({
    data: [
      {
        userId: user1.id,
        prayerName: 'FAJR',
        prayerStatusId: prayerStatuses[0].id, // PRAYED_ON_TIME
        prayerLocationId: builtIn(defaultPrayerLocations, 'Masjid').id,
        khushuRating: 4,
        date: new Date('2026-02-04'),
        notes: 'Alhamdulillah, very peaceful prayer',
      },
      {
        userId: user1.id,
        prayerName: 'ZUHR',
        prayerStatusId: prayerStatuses[1].id, // PRAYED_LATE
        prayerLocationId: builtIn(defaultPrayerLocations, 'Work').id,
        khushuRating: 3,
        date: new Date('2026-02-04'),
        notes: 'Meeting ran late',
      },
      {
        userId: user1.id,
        prayerName: 'ASR',
        prayerStatusId: prayerStatuses[0].id, // PRAYED_ON_TIME
        prayerLocationId: customLocation.id, // Custom location
        khushuRating: 5,
        date: new Date('2026-02-04'),
      },
    ],
  });
  console.log(`  ✓ Created 3 daily prayer logs for ${user1.displayName}`);

  // Other Prayer Log for User 2
  await prisma.otherPrayerLog.create({
    data: {
      userId: user2.id,
      otherPrayerTypeId: builtIn(defaultOtherPrayerTypes, 'Tahajjud').id,
      rakahs: 8,
      date: new Date('2026-02-04'),
      notes: 'Last third of the night',
    },
  });
  console.log(`  ✓ Created other prayer log for ${user2.displayName}`);

  // Quran Log for User 1
  await prisma.quranLog.createMany({
    data: [
      {
        userId: user1.id,
        surahName: 'Al-Baqarah',
        surahNumber: 2,
        quranActivityTypeId: quranActivityTypes[0].id, // RECITATION
        versesCount: 50,
        juzzNumber: 1,
        date: new Date('2026-02-04'),
        notes: 'After Fajr',
      },
      {
        userId: user2.id,
        surahName: 'Al-Mulk',
        surahNumber: 67,
        quranActivityTypeId: quranActivityTypes[1].id, // MEMORIZATION
        versesCount: 10,
        juzzNumber: 29,
        date: new Date('2026-02-03'),
        notes: 'First 10 verses memorized',
      },
    ],
  });
  console.log(`  ✓ Created 2 Quran logs`);

  // Dhikr Log for User 2
  await prisma.dhikrLog.create({
    data: {
      userId: user2.id,
      dhikrTypeId: customDhikr.id, // Custom Salawat
      count: 100,
      date: new Date('2026-02-04'),
      notes: 'After Maghrib',
    },
  });
  console.log(`  ✓ Created dhikr log for ${user2.displayName}`);

  // Fasting Log for User 1
  await prisma.fastingLog.create({
    data: {
      userId: user1.id,
      fastingTypeId: builtIn(defaultFastingTypes, 'White days').id,
      date: new Date('2026-02-03'),
      notes: '13th of the month',
    },
  });
  console.log(`  ✓ Created fasting log for ${user1.displayName}`);

  // Charity Log for User 2
  await prisma.charityLog.create({
    data: {
      userId: user2.id,
      charityTypeId: builtIn(defaultCharityTypes, 'Sadaqah').id,
      date: new Date('2026-02-04'),
      notes: 'Donated to local masjid',
    },
  });
  console.log(`  ✓ Created charity log for ${user2.displayName}`);

  // Islamic Study Log for User 1
  await prisma.islamicStudyLog.create({
    data: {
      userId: user1.id,
      subjectId: builtIn(defaultIslamicStudySubjects, 'Fiqh of prayer').id,
      studyModeId: builtIn(defaultStudyModes, 'Book').id,
      durationMins: 45,
      date: new Date('2026-02-04'),
      notes: 'Studied purification chapter',
    },
  });
  console.log(`  ✓ Created Islamic study log for ${user1.displayName}`);

  // Skill Progress Log for User 1
  const topicAdvancedTypes = await prisma.skillTopic.findFirst({
    where: {
      skillId: skillTypeScript.id,
      name: 'Advanced Types',
    },
  });

  await prisma.skillProgressLog.create({
    data: {
      userId: user1.id,
      skillId: skillTypeScript.id,
      skillTopicId: topicAdvancedTypes?.id,
      progress: 75,
      date: new Date('2026-02-04'),
      notes: 'Completed union and intersection types',
    },
  });
  console.log(`  ✓ Created skill progress log for ${user1.displayName}`);

  // Fitness Log for User 1
  await prisma.fitnessLog.create({
    data: {
      userId: user1.id,
      fitnessActivityId: builtIn(defaultFitnessActivities, 'Running').id,
      fitnessIntensityId: fitnessIntensities[1].id, // MEDIUM
      quantity: 30,
      quantityUnit: 'minutes',
      date: new Date('2026-02-04'),
      notes: '5km run',
    },
  });
  console.log(`  ✓ Created fitness log for ${user1.displayName}`);

  // Nutrition Log for User 2
  await prisma.nutritionLog.create({
    data: {
      userId: user2.id,
      nutritionFoodId: builtIn(defaultNutritionFoods, 'Dates').id,
      quantity: '7 dates',
      date: new Date('2026-02-04'),
      notes: 'For iftar',
    },
  });
  console.log(`  ✓ Created nutrition log for ${user2.displayName}`);

  // Sleep Log for User 1
  await prisma.sleepLog.create({
    data: {
      userId: user1.id,
      bedtime: new Date('2026-02-03T23:00:00Z'),
      wakeupTime: new Date('2026-02-04T05:30:00Z'),
      sleepQuality: 4,
      date: new Date('2026-02-04'),
      notes: 'Good quality sleep',
    },
  });
  console.log(`  ✓ Created sleep log for ${user1.displayName}`);

  // Fitrah Practice Log for User 2 (many-to-many)
  const fitrahLog = await prisma.fitrahPracticeLog.create({
    data: {
      userId: user2.id,
      date: new Date('2026-02-04'),
      notes: 'Friday routine',
    },
  });

  await prisma.fitrahPracticeOnLog.createMany({
    data: [
      {
        logId: fitrahLog.id,
        practiceId: builtIn(defaultFitrahPractices, 'Miswak').id,
      },
      {
        logId: fitrahLog.id,
        practiceId: builtIn(defaultFitrahPractices, 'Clipping nails').id,
      },
    ],
  });
  console.log(`  ✓ Created fitrah practice log with 2 practices for ${user2.displayName}`);

  // Task for User 1 (linked to intention)
  await prisma.task.create({
    data: {
      userId: user1.id,
      intentionId: intentionFitness.id,
      title: 'Complete 30-minute cardio workout',
      taskPriorityId: taskPriorities[0].id, // HIGH
      taskStatusId: taskStatuses[2].id, // COMPLETED
      date: new Date('2026-02-04'),
      notes: 'Part of fitness journey',
    },
  });
  console.log(`  ✓ Created task for ${user1.displayName}`);

  // Intention Log for User 1
  await prisma.intentionLog.create({
    data: {
      userId: user1.id,
      intentionId: intentionFitness.id,
      startDate: new Date('2026-02-01'),
      endDate: new Date('2026-08-31'),
      date: new Date('2026-02-04'),
      notes: 'Seven-month fitness journey for Hajj preparation',
    },
  });
  console.log(`  ✓ Created intention log for ${user1.displayName}`);

  // ============================================================================
  // PHASE 7: AUDIT LOGS
  // ============================================================================

  console.log('\n📝 Seeding audit logs...');

  await prisma.auditLog.createMany({
    data: [
      {
        userId: user1.id,
        action: 'USER_REGISTERED',
        entity: 'User',
        entityId: user1.id,
        metadata: {
          ip: '192.168.1.100',
          userAgent: 'Mozilla/5.0',
        },
      },
      {
        userId: user1.id,
        action: 'PRAYER_LOGGED',
        entity: 'DailyPrayerLog',
        entityId: 'log-001',
        metadata: {
          prayerName: 'FAJR',
          status: 'PRAYED_ON_TIME',
        },
      },
      {
        userId: user2.id,
        action: 'USER_REGISTERED',
        entity: 'User',
        entityId: user2.id,
        metadata: {
          ip: '192.168.1.101',
          userAgent: 'Mozilla/5.0',
        },
      },
    ],
  });
  console.log(`  ✓ Created 3 audit logs`);

  // ============================================================================
  // SEEDING COMPLETE
  // ============================================================================

  console.log('\n✅ Database seeding completed successfully!\n');
  console.log('📊 Summary:');
  console.log('  • Reference tables populated with system defaults');
  console.log('  • 2 test users created (password: Test@123)');
  console.log('  • User configurations and customizations added');
  console.log('  • Sample tracking logs across all categories created');
  console.log('  • Audit trail initialized\n');
  console.log('🔐 Test Credentials:');
  console.log('  Email: ahmed@muhasabah.app | Password: Test@123');
  console.log('  Email: fatima@muhasabah.app | Password: Test@123\n');
}

main()
  .catch((e) => {
    console.error('❌ Error during seeding:');
    console.error(e);
    process.exit(1);
  })
  .finally(async () => {
    await prisma.$disconnect();
  });
