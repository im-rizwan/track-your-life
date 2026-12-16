-- Items that logs or tasks still use can no longer be deleted, even if a log
-- is saved between the app's usage check and the delete. NO ACTION (not
-- RESTRICT) is checked at the end of the statement, so deleting a whole
-- account, which removes the items and their logs together, still works.

-- DropForeignKey
ALTER TABLE "DailyPrayerLog" DROP CONSTRAINT "DailyPrayerLog_prayerLocationId_fkey";

-- DropForeignKey
ALTER TABLE "IntentionLog" DROP CONSTRAINT "IntentionLog_intentionId_fkey";

-- DropForeignKey
ALTER TABLE "SkillProgressLog" DROP CONSTRAINT "SkillProgressLog_skillId_fkey";

-- DropForeignKey
ALTER TABLE "SkillProgressLog" DROP CONSTRAINT "SkillProgressLog_skillTopicId_fkey";

-- DropForeignKey
ALTER TABLE "Task" DROP CONSTRAINT "Task_intentionId_fkey";

-- AddForeignKey
ALTER TABLE "DailyPrayerLog" ADD CONSTRAINT "DailyPrayerLog_prayerLocationId_fkey" FOREIGN KEY ("prayerLocationId") REFERENCES "PrayerLocation"("id") ON DELETE NO ACTION ON UPDATE CASCADE;

-- AddForeignKey
ALTER TABLE "SkillProgressLog" ADD CONSTRAINT "SkillProgressLog_skillId_fkey" FOREIGN KEY ("skillId") REFERENCES "Skill"("id") ON DELETE NO ACTION ON UPDATE CASCADE;

-- AddForeignKey
ALTER TABLE "SkillProgressLog" ADD CONSTRAINT "SkillProgressLog_skillTopicId_fkey" FOREIGN KEY ("skillTopicId") REFERENCES "SkillTopic"("id") ON DELETE NO ACTION ON UPDATE CASCADE;

-- AddForeignKey
ALTER TABLE "Task" ADD CONSTRAINT "Task_intentionId_fkey" FOREIGN KEY ("intentionId") REFERENCES "Intention"("id") ON DELETE NO ACTION ON UPDATE CASCADE;

-- AddForeignKey
ALTER TABLE "IntentionLog" ADD CONSTRAINT "IntentionLog_intentionId_fkey" FOREIGN KEY ("intentionId") REFERENCES "Intention"("id") ON DELETE NO ACTION ON UPDATE CASCADE;
