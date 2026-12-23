-- The lists themselves are a file in the code, the same for everyone, changed by a release.
CREATE SCHEMA catalogue;
CREATE TABLE catalogue.app_info (
  one            boolean PRIMARY KEY DEFAULT true CHECK (one),
  oldest_ios     text NOT NULL,
  oldest_android text NOT NULL,
  oldest_web     text NOT NULL
);
INSERT INTO catalogue.app_info (oldest_ios, oldest_android, oldest_web) VALUES ('0.0.0', '0.0.0', '0.0.0');
CREATE TABLE catalogue.notice (
  id          text PRIMARY KEY,
  body        text NOT NULL,
  shown_from  timestamptz NOT NULL DEFAULT now(),
  shown_until timestamptz
);
-- The ids that the old server gave its own items, which readable entries hold. The view shows no item
-- that a person added. Temporary: goes away with the old tables.
CREATE VIEW catalogue.former_item (list, id, name) AS
  SELECT 'prayerLocation', id, name FROM public."PrayerLocation" WHERE "userId" IS NULL
  UNION ALL
  SELECT 'otherPrayerType', id, name FROM public."OtherPrayerType" WHERE "userId" IS NULL
  UNION ALL
  SELECT 'dhikrType', id, name FROM public."DhikrType" WHERE "userId" IS NULL
  UNION ALL
  SELECT 'fastingType', id, name FROM public."FastingType" WHERE "userId" IS NULL
  UNION ALL
  SELECT 'charityType', id, name FROM public."CharityType" WHERE "userId" IS NULL
  UNION ALL
  SELECT 'islamicStudySubject', id, name FROM public."IslamicStudySubject" WHERE "userId" IS NULL
  UNION ALL
  SELECT 'studyMode', id, name FROM public."StudyMode" WHERE "userId" IS NULL
  UNION ALL
  SELECT 'fitnessActivity', id, name FROM public."FitnessActivity" WHERE "userId" IS NULL
  UNION ALL
  SELECT 'nutritionFood', id, name FROM public."NutritionFood" WHERE "userId" IS NULL
  UNION ALL
  SELECT 'fitrahPractice', id, name FROM public."FitrahPractice" WHERE "userId" IS NULL
  UNION ALL
  SELECT 'prayerStatus', id, name FROM public."PrayerStatus"
  UNION ALL
  SELECT 'quranActivityType', id, name FROM public."QuranActivityType"
  UNION ALL
  SELECT 'taskPriority', id, name FROM public."TaskPriority"
  UNION ALL
  SELECT 'taskStatus', id, name FROM public."TaskStatus"
  UNION ALL
  SELECT 'fitnessIntensity', id, name FROM public."FitnessIntensity";

GRANT USAGE ON SCHEMA catalogue TO catalogue_app;
GRANT SELECT ON ALL TABLES IN SCHEMA catalogue TO catalogue_app;
