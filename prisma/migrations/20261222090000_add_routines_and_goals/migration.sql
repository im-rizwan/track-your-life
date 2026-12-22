-- Routines (what someone chose to do regularly), the days they ticked, and
-- goals. Only adds: four tables, four enums, and two optional columns on User.
-- Nothing existing is changed or copied, so the version of the server before
-- this one runs on the same database unchanged. (Prisma's own diff also wanted to
-- drop two unused tables from the first migration, "users" and
-- "refresh_tokens"; that is left out on purpose.)

-- CreateEnum
CREATE TYPE "RoutineKind" AS ENUM ('PRAYERS', 'QURAN', 'DHIKR', 'OTHER_PRAYER', 'FASTING', 'CHARITY', 'STUDY', 'MOVEMENT', 'CUSTOM');

-- CreateEnum
CREATE TYPE "RoutineUnit" AS ENUM ('PRAYERS', 'VERSES', 'PAGES', 'MINUTES', 'COUNT', 'RAKAHS', 'STEPS', 'TIMES');

-- CreateEnum
CREATE TYPE "RoutinePart" AS ENUM ('MORNING', 'DAY', 'EVENING', 'ANY');

-- CreateEnum
CREATE TYPE "GoalKind" AS ENUM ('KEEP', 'REACH', 'STEPS');

-- AlterTable
ALTER TABLE "User" ADD COLUMN     "birthDate" DATE,
ADD COLUMN     "timeAhead" BOOLEAN NOT NULL DEFAULT false;

-- CreateTable
CREATE TABLE "RoutineItem" (
    "id" TEXT NOT NULL,
    "userId" TEXT NOT NULL,
    "kind" "RoutineKind" NOT NULL,
    "name" TEXT NOT NULL,
    "refId" TEXT,
    "part" "RoutinePart" NOT NULL DEFAULT 'ANY',
    "sortOrder" INTEGER NOT NULL DEFAULT 0,
    "archivedAt" TIMESTAMP(3),
    "createdAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    "updatedAt" TIMESTAMP(3) NOT NULL,

    CONSTRAINT "RoutineItem_pkey" PRIMARY KEY ("id")
);

-- CreateTable
CREATE TABLE "RoutineSpan" (
    "id" TEXT NOT NULL,
    "itemId" TEXT NOT NULL,
    "startDate" DATE NOT NULL,
    "endDate" DATE,
    "unit" "RoutineUnit" NOT NULL,
    "target" INTEGER NOT NULL,
    "days" INTEGER[],
    "prayers" "DailyPrayerName"[],
    "steps" JSONB,
    "createdAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,

    CONSTRAINT "RoutineSpan_pkey" PRIMARY KEY ("id")
);

-- CreateTable
CREATE TABLE "RoutineEntry" (
    "id" TEXT NOT NULL,
    "userId" TEXT NOT NULL,
    "itemId" TEXT NOT NULL,
    "date" DATE NOT NULL,
    "amount" INTEGER NOT NULL,
    "unit" "RoutineUnit" NOT NULL,
    "steps" TEXT[],
    "createdAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    "updatedAt" TIMESTAMP(3) NOT NULL,

    CONSTRAINT "RoutineEntry_pkey" PRIMARY KEY ("id")
);

-- CreateTable
CREATE TABLE "Goal" (
    "id" TEXT NOT NULL,
    "userId" TEXT NOT NULL,
    "kind" "GoalKind" NOT NULL,
    "title" TEXT NOT NULL,
    "itemId" TEXT,
    "unit" "RoutineUnit",
    "target" INTEGER NOT NULL,
    "startDate" DATE NOT NULL,
    "endDate" DATE,
    "endedOn" DATE,
    "steps" JSONB,
    "createdAt" TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    "updatedAt" TIMESTAMP(3) NOT NULL,

    CONSTRAINT "Goal_pkey" PRIMARY KEY ("id")
);

-- CreateIndex
CREATE INDEX "RoutineItem_userId_archivedAt_sortOrder_idx" ON "RoutineItem"("userId", "archivedAt", "sortOrder");

-- CreateIndex
CREATE INDEX "RoutineSpan_itemId_startDate_idx" ON "RoutineSpan"("itemId", "startDate");

-- CreateIndex
CREATE INDEX "RoutineEntry_userId_date_idx" ON "RoutineEntry"("userId", "date");

-- CreateIndex
CREATE UNIQUE INDEX "RoutineEntry_itemId_date_key" ON "RoutineEntry"("itemId", "date");

-- CreateIndex
CREATE INDEX "Goal_userId_startDate_idx" ON "Goal"("userId", "startDate");

-- CreateIndex
CREATE INDEX "Goal_itemId_idx" ON "Goal"("itemId");

-- AddForeignKey
ALTER TABLE "RoutineItem" ADD CONSTRAINT "RoutineItem_userId_fkey" FOREIGN KEY ("userId") REFERENCES "User"("id") ON DELETE CASCADE ON UPDATE CASCADE;

-- AddForeignKey
ALTER TABLE "RoutineSpan" ADD CONSTRAINT "RoutineSpan_itemId_fkey" FOREIGN KEY ("itemId") REFERENCES "RoutineItem"("id") ON DELETE CASCADE ON UPDATE CASCADE;

-- AddForeignKey
ALTER TABLE "RoutineEntry" ADD CONSTRAINT "RoutineEntry_userId_fkey" FOREIGN KEY ("userId") REFERENCES "User"("id") ON DELETE CASCADE ON UPDATE CASCADE;

-- AddForeignKey
ALTER TABLE "RoutineEntry" ADD CONSTRAINT "RoutineEntry_itemId_fkey" FOREIGN KEY ("itemId") REFERENCES "RoutineItem"("id") ON DELETE CASCADE ON UPDATE CASCADE;

-- AddForeignKey
ALTER TABLE "Goal" ADD CONSTRAINT "Goal_userId_fkey" FOREIGN KEY ("userId") REFERENCES "User"("id") ON DELETE CASCADE ON UPDATE CASCADE;

-- AddForeignKey
ALTER TABLE "Goal" ADD CONSTRAINT "Goal_itemId_fkey" FOREIGN KEY ("itemId") REFERENCES "RoutineItem"("id") ON DELETE CASCADE ON UPDATE CASCADE;

