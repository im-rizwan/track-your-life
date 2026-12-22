import { Prisma, type DailyPrayerName, type RoutineKind } from '@prisma/client';
import { prisma } from '../../core/database/prisma.client';
import { BadRequestError, ConflictError, NotFoundError } from '../../core/errors/app-error';
import {
  addDays,
  creditDay,
  dayDate,
  dayString,
  groupLogs,
  milestonesAt,
  reachedOn,
  eachDay,
  spanOn,
  type Day,
  type ItemPlan,
} from '../../core/routine/credit';
import {
  entryKey,
  findCreditLogs,
  findEntries,
  findItemPlans,
  spanOrder,
  toSpan,
} from '../../core/routine/load';
import { MAX_GOAL_DAYS, UNITS_OF } from './dto/routine.dto';
import type {
  CreateGoalDto,
  CreateItemDto,
  GoalStep,
  PlanItemDto,
  SetDayDto,
  UpdateGoalDto,
  UpdateItemDto,
} from './dto/routine.dto';

/** More than anyone could hold on to; it only keeps a mistake from growing without end. */
const MAX_ITEMS = 60;
/** With the ones taken out over the years; every one is read for a report. */
const MAX_KEPT_ITEMS = 300;
const MAX_GOALS = 200;

/** The prayers, Quran and the person's own words have no list of types behind them. */
const standsForListItem = (kind: RoutineKind): boolean =>
  !['PRAYERS', 'QURAN', 'CUSTOM'].includes(kind);

const withSpans = { spans: { orderBy: spanOrder } } as const;
type ItemRow = Prisma.RoutineItemGetPayload<{ include: typeof withSpans }>;
type GoalRow = Prisma.GoalGetPayload<object>;
type Tx = Prisma.TransactionClient;
type Plan = Omit<PlanItemDto, 'from'>;

const itemView = (row: ItemRow) => ({
  id: row.id,
  kind: row.kind,
  name: row.name,
  refId: row.refId,
  part: row.part,
  sortOrder: row.sortOrder,
  archivedAt: row.archivedAt,
  createdAt: row.createdAt,
  spans: row.spans.map(toSpan),
});

const asJson = (value: unknown[]) =>
  value.length ? (value as unknown as Prisma.InputJsonValue) : Prisma.DbNull;

const spanData = (plan: Plan) => ({
  unit: plan.unit,
  target: plan.target,
  days: plan.days,
  prayers: plan.prayers as DailyPrayerName[],
  steps: asJson(plan.steps),
});

/**
 * Makes a plan agree with itself: the five prayers are counted by how many
 * were chosen and a list by how many steps it has, whatever target was sent.
 */
function settlePlan(kind: RoutineKind, plan: Plan): Plan {
  if (kind === 'PRAYERS') {
    if (plan.prayers.length === 0) {
      throw new BadRequestError('Choose at least one prayer', 'ROUTINE_PRAYERS_REQUIRED');
    }
    return { ...plan, unit: 'PRAYERS', target: plan.prayers.length, steps: [] };
  }
  if (plan.unit === 'STEPS') {
    if (plan.steps.length === 0) {
      throw new BadRequestError('Add at least one step', 'ROUTINE_STEPS_REQUIRED');
    }
    return { ...plan, target: plan.steps.length, prayers: [] };
  }
  return { ...plan, prayers: [], steps: [] };
}

export class RoutineService {
  // ─── Items ───────────────────────────────────────────────────────────────

  async listItems(userId: string) {
    const rows = await prisma.routineItem.findMany({
      where: { userId },
      orderBy: [{ sortOrder: 'asc' }, { createdAt: 'asc' }],
      include: withSpans,
    });
    return rows.map(itemView);
  }

  async createItem(userId: string, data: CreateItemDto) {
    const { kind, name, refId = null, part, startDate, ...plan } = data;
    const settled = settlePlan(kind, plan);
    await this.assertRefs(userId, kind, refId, settled);
    return prisma.$transaction(async (tx) => {
      // One at a time per person, so two sent together can't both be the only prayers item
      await this.lockUser(tx, userId);
      const items = await tx.routineItem.findMany({
        where: { userId, archivedAt: null },
        select: { kind: true, sortOrder: true },
      });
      await this.assertRoom(tx, userId, items.length);
      if (kind === 'PRAYERS' && items.some((i) => i.kind === 'PRAYERS')) {
        throw new ConflictError(
          'The five prayers are already in your routine',
          'ROUTINE_PRAYERS_EXIST'
        );
      }
      const row = await tx.routineItem.create({
        data: {
          userId,
          kind,
          name,
          refId: standsForListItem(kind) ? refId : null,
          part,
          sortOrder: Math.max(-1, ...items.map((i) => i.sortOrder)) + 1,
          spans: { create: { startDate: dayDate(startDate), ...spanData(settled) } },
        },
        include: withSpans,
      });
      return itemView(row);
    });
  }

  async updateItem(id: string, userId: string, data: UpdateItemDto) {
    const item = await this.ownItem(prisma, id, userId);
    if (data.refId) await this.assertRefs(userId, item.kind, data.refId, null, item);
    const row = await prisma.routineItem.update({
      where: { id },
      data: {
        name: data.name,
        refId: standsForListItem(item.kind) ? data.refId : undefined,
        part: data.part,
      },
      include: withSpans,
    });
    return itemView(row);
  }

  /** A new size or other days, from a day on. Days before it keep the plan they had. */
  async planItem(id: string, userId: string, { from, ...plan }: PlanItemDto) {
    const owned = await this.ownItem(prisma, id, userId);
    const settled = settlePlan(owned.kind, plan);
    if (!UNITS_OF[owned.kind].includes(settled.unit)) {
      throw new BadRequestError(
        'That unit does not fit this kind of routine',
        'ROUTINE_UNIT_MISMATCH'
      );
    }
    await this.assertRefs(userId, owned.kind, null, settled, owned);
    return this.changeSpans(id, userId, async (tx, item) => {
      this.assertInRoutine(item);
      await this.cutFrom(tx, id, from);
      await tx.routineSpan.create({
        data: { itemId: id, startDate: dayDate(from), ...spanData(settled) },
      });
    });
  }

  /** Pausing ends the plan the day before, or that day if something was done on it. */
  pauseItem(id: string, userId: string, from: Day) {
    return this.changeSpans(id, userId, (tx, item) => this.pause(tx, item, from));
  }

  /** Taking it up again from a day on, at the size it had. */
  resumeItem(id: string, userId: string, from: Day) {
    return this.changeSpans(id, userId, (tx, item) => {
      this.assertInRoutine(item);
      return this.resume(tx, item, from);
    });
  }

  archiveItem(id: string, userId: string, from: Day) {
    return this.changeSpans(id, userId, async (tx, item) => {
      await this.pause(tx, item, from);
      await tx.routineItem.update({
        where: { id },
        data: { archivedAt: item.archivedAt ?? new Date() },
      });
    });
  }

  async unarchiveItem(id: string, userId: string, from: Day) {
    return prisma.$transaction(async (tx) => {
      // One at a time per person, as when adding: two brought back together can't both be the prayers
      await this.lockUser(tx, userId);
      const item = await this.lockItem(tx, id, userId);
      if (item.archivedAt) {
        const others = await tx.routineItem.findMany({
          where: { userId, archivedAt: null },
          select: { kind: true },
        });
        if (item.kind === 'PRAYERS' && others.some((o) => o.kind === 'PRAYERS')) {
          throw new ConflictError(
            'The five prayers are already in your routine',
            'ROUTINE_PRAYERS_EXIST'
          );
        }
        if (others.length >= MAX_ITEMS) throw routineFull();
      }
      await this.resume(tx, item, from);
      await tx.routineItem.update({ where: { id }, data: { archivedAt: null } });
      return itemView(await this.ownItem(tx, id, userId));
    });
  }

  /** Only something never ticked and with no goal is deleted (Undo of adding it); the rest is archived. */
  async deleteItem(id: string, userId: string): Promise<void> {
    await prisma.$transaction(async (tx) => {
      await this.lockItem(tx, id, userId);
      const [entries, goals] = await Promise.all([
        tx.routineEntry.count({ where: { itemId: id } }),
        tx.goal.count({ where: { itemId: id } }),
      ]);
      if (entries + goals > 0) {
        throw new ConflictError(
          'This has days or goals on it. Take it out of your routine instead; its days are kept.',
          'ITEM_IN_USE'
        );
      }
      await tx.routineItem.delete({ where: { id } });
    });
  }

  /** The order they show in. Items left out keep their place after the ones named. */
  async orderItems(userId: string, ids: string[]) {
    await prisma.$transaction(async (tx) => {
      await this.lockUser(tx, userId);
      const rows = await tx.routineItem.findMany({
        where: { userId },
        orderBy: [{ sortOrder: 'asc' }, { createdAt: 'asc' }],
        select: { id: true, sortOrder: true },
      });
      const known = new Map(rows.map((r) => [r.id, r.sortOrder]));
      // An id that isn't theirs, or one deleted since, is passed over
      const named = ids.filter((id) => known.has(id));
      const wanted = [...named, ...rows.map((r) => r.id).filter((id) => !named.includes(id))];
      for (const [i, id] of wanted.entries()) {
        if (known.get(id) !== i) {
          await tx.routineItem.update({ where: { id }, data: { sortOrder: i } });
        }
      }
    });
    return this.listItems(userId);
  }

  // ─── Days ────────────────────────────────────────────────────────────────

  /**
   * Sets what was ticked on a day, as a whole: sending it twice changes nothing.
   * With `raise` a day that already holds more keeps it (a tick made on a device
   * that couldn't read the day first).
   */
  async setDay(id: string, userId: string, date: Day, { amount, steps, raise }: SetDayDto) {
    const item = await this.ownItem(prisma, id, userId);
    if (item.kind === 'PRAYERS') {
      throw new BadRequestError(
        'The five prayers are logged as prayers, one by one',
        'ROUTINE_PRAYERS_ARE_LOGGED'
      );
    }
    // The plan of that day; for a day before it began or while paused, the nearest one
    const spans = item.spans.map(toSpan);
    const { unit } = spanOn(spans, date) ?? spans.find((s) => s.startDate > date) ?? spans.at(-1)!;
    // A list is ticked step by step and anything else by amount, never both
    const asked =
      unit === 'STEPS'
        ? { unit, amount: 0, steps: [...new Set(steps)] }
        : { unit, amount, steps: [] as string[] };
    const day = dayDate(date);
    const where = { itemId_date: { itemId: id, date: day } };
    try {
      return await prisma.$transaction(async (tx) => {
        let entry = asked;
        if (raise) {
          // Held while it is read and written, so two devices adding together both count
          await this.lockItem(tx, id, userId);
          const was = await tx.routineEntry.findUnique({ where });
          if (was && was.unit === unit) {
            entry = {
              unit,
              amount: Math.max(was.amount, asked.amount),
              steps: [...new Set([...was.steps, ...asked.steps])],
            };
          }
        }
        if (entry.amount === 0 && entry.steps.length === 0) {
          await tx.routineEntry.deleteMany({ where: { itemId: id, userId, date: day } });
        } else {
          await tx.routineEntry.upsert({
            where,
            create: { userId, itemId: id, date: day, ...entry },
            update: entry,
          });
        }
        return { itemId: id, date, ...entry };
      });
    } catch (error) {
      // Deleted while this was being saved
      if (isMissingReference(error)) throw new NotFoundError('Routine item not found');
      throw error;
    }
  }

  /** Clearing a day that holds nothing is fine: the answer is the same. */
  async clearDay(id: string, userId: string, date: Day): Promise<void> {
    await this.ownItem(prisma, id, userId);
    await prisma.routineEntry.deleteMany({ where: { itemId: id, userId, date: dayDate(date) } });
  }

  // ─── Goals ───────────────────────────────────────────────────────────────

  async listGoals(userId: string) {
    const goals = await prisma.goal.findMany({
      where: { userId },
      orderBy: [{ startDate: 'desc' }, { createdAt: 'desc' }],
    });
    return this.goalViews(userId, goals);
  }

  async createGoal(userId: string, data: CreateGoalDto) {
    if ((await prisma.goal.count({ where: { userId } })) >= MAX_GOALS) {
      throw new BadRequestError('There are too many goals to add another', 'GOALS_FULL');
    }
    const steps = data.kind === 'STEPS' ? data.steps : [];
    let unit: GoalRow['unit'] = null;
    if (data.kind !== 'STEPS') {
      const item = await this.ownItem(prisma, data.itemId!, userId);
      if (data.kind === 'REACH') {
        unit = item.spans[item.spans.length - 1]?.unit ?? null;
        if (!unit || unit === 'STEPS' || unit === 'TIMES') {
          throw new BadRequestError(
            'A total needs something that is counted, such as pages or minutes',
            'GOAL_NEEDS_AMOUNT'
          );
        }
      }
    }
    const goal = await prisma.goal
      .create({
        data: {
          userId,
          kind: data.kind,
          title: data.title,
          itemId: data.kind === 'STEPS' ? null : data.itemId,
          unit,
          target: data.kind === 'STEPS' ? steps.length : data.target!,
          startDate: dayDate(data.startDate),
          endDate: data.endDate ? dayDate(data.endDate) : null,
          steps: asJson(steps),
        },
      })
      .catch((error: unknown) => {
        if (isMissingReference(error)) throw new NotFoundError('Routine item not found');
        throw error;
      });
    return this.goalView(userId, goal);
  }

  async updateGoal(id: string, userId: string, data: UpdateGoalDto) {
    const row = await prisma.$transaction(async (tx) => {
      const goal = await this.lockGoal(tx, id, userId);
      return tx.goal.update({ where: { id }, data: this.goalChange(goal, data) });
    });
    return this.goalView(userId, row);
  }

  private goalChange(goal: GoalRow, data: UpdateGoalDto): Prisma.GoalUpdateInput {
    const start = dayString(goal.startDate);
    const end =
      data.endDate === undefined ? (goal.endDate ? dayString(goal.endDate) : null) : data.endDate;
    if (end && end < start) {
      throw new BadRequestError('The end date is before the start date', 'GOAL_ENDS_BEFORE_START');
    }
    if (data.endDate && eachDayCount(start, data.endDate) > MAX_GOAL_DAYS) {
      throw new BadRequestError(
        `A goal can run for at most ${MAX_GOAL_DAYS} days`,
        'GOAL_TOO_LONG'
      );
    }
    const target = goal.kind === 'STEPS' ? undefined : (data.target ?? goal.target);
    if (goal.kind === 'KEEP' && end && target! > eachDayCount(start, end)) {
      throw new BadRequestError(
        'There are fewer days than that before the end date',
        'GOAL_TOO_FEW_DAYS'
      );
    }
    const doneOn = new Map(goalSteps(goal).map((s) => [s.id, s.doneOn]));
    const steps =
      goal.kind === 'STEPS'
        ? data.steps?.map((s) => ({
            ...s,
            doneOn: s.doneOn === undefined ? (doneOn.get(s.id) ?? null) : s.doneOn,
          }))
        : undefined;
    return {
      title: data.title,
      endDate: data.endDate === undefined ? undefined : end ? dayDate(end) : null,
      target: steps ? steps.length : target,
      steps: steps ? asJson(steps) : undefined,
    };
  }

  async endGoal(id: string, userId: string, endedOn: Day | null) {
    await this.ownGoal(prisma, id, userId);
    const row = await prisma.goal.update({
      where: { id },
      data: { endedOn: endedOn ? dayDate(endedOn) : null },
    });
    return this.goalView(userId, row);
  }

  /** Ticks one of the person's own milestones, or clears it. */
  async setGoalStep(id: string, userId: string, stepId: string, doneOn: Day | null) {
    const row = await prisma.$transaction(async (tx) => {
      // The list is saved as a whole: locked, so two ticks sent together both land
      const goal = await this.lockGoal(tx, id, userId);
      const steps = goalSteps(goal);
      if (!steps.some((s) => s.id === stepId)) throw new NotFoundError('Milestone not found');
      return tx.goal.update({
        where: { id },
        data: { steps: asJson(steps.map((s) => (s.id === stepId ? { ...s, doneOn } : s))) },
      });
    });
    return this.goalView(userId, row);
  }

  async deleteGoal(id: string, userId: string): Promise<void> {
    await this.ownGoal(prisma, id, userId);
    await prisma.goal.delete({ where: { id } });
  }

  // ─── How far each goal has come ──────────────────────────────────────────

  private async goalView(userId: string, goal: GoalRow) {
    return (await this.goalViews(userId, [goal]))[0]!;
  }

  private async goalViews(userId: string, goals: GoalRow[]) {
    const tracked = goals.filter((g) => g.itemId !== null);
    const ids = new Set(tracked.map((g) => g.itemId!));
    const plans = ids.size
      ? (await findItemPlans(userId)).filter((p) => ids.has(p.id))
      : ([] as ItemPlan[]);
    const first = tracked.map((g) => dayString(g.startDate)).sort()[0];
    const [logs, entries] = first
      ? await Promise.all([
          findCreditLogs(userId, new Set(plans.map((p) => p.kind)), first, null),
          findEntries(userId, first, null, [...ids]),
        ])
      : [null, new Map<string, never>()];
    const byDay = logs ? groupLogs(logs) : new Map();
    // The last day anything can count for: the newest day a log may have
    const latest = addDays(dayString(new Date()), 1);

    return goals.map((goal) => {
      const start = dayString(goal.startDate);
      const endDate = goal.endDate ? dayString(goal.endDate) : null;
      const endedOn = goal.endedOn ? dayString(goal.endedOn) : null;
      const steps = goalSteps(goal);
      let value: number;
      let milestones: { at: number; title: string | null; reachedOn: Day | null }[];
      if (goal.kind === 'STEPS') {
        value = steps.filter((s) => s.doneOn).length;
        milestones = steps.map((s, i) => ({ at: i + 1, title: s.title, reachedOn: s.doneOn }));
      } else {
        const plan = plans.find((p) => p.id === goal.itemId);
        const last = [endDate, endedOn, latest].filter((d): d is Day => d !== null).sort()[0]!;
        const amounts = plan
          ? eachDay(start, last).flatMap((day) => {
              const credit = creditDay(
                plan,
                day,
                byDay.get(day),
                entries.get(entryKey(plan.id, day))
              );
              if (!credit) return [];
              if (goal.kind === 'KEEP') return credit.kept ? [{ day, amount: 1 }] : [];
              // Days counted in another unit (pages before, minutes now) don't add up
              const unit = plan.spans.find(
                (s) => s.startDate <= day && (s.endDate === null || s.endDate >= day)
              )?.unit;
              return unit === goal.unit && credit.amount > 0
                ? [{ day, amount: credit.amount }]
                : [];
            })
          : [];
        value = amounts.reduce((n, a) => n + a.amount, 0);
        milestones = reachedOn(amounts, milestonesAt(goal.target)).map((m) => ({
          ...m,
          title: null,
        }));
      }
      const all = milestones.map((m) => m.reachedOn);
      return {
        id: goal.id,
        kind: goal.kind,
        title: goal.title,
        itemId: goal.itemId,
        unit: goal.unit,
        target: goal.target,
        startDate: start,
        endDate,
        endedOn,
        steps,
        createdAt: goal.createdAt,
        value,
        /** The day the whole goal was reached; null until then. */
        reachedOn: all.every((d) => d !== null) ? (all as Day[]).sort()[all.length - 1]! : null,
        milestones,
      };
    });
  }

  // ─── Helpers ─────────────────────────────────────────────────────────────

  private async ownItem(tx: Tx, id: string, userId: string): Promise<ItemRow> {
    const item = await tx.routineItem.findFirst({ where: { id, userId }, include: withSpans });
    if (!item) throw new NotFoundError('Routine item not found');
    return item;
  }

  private async ownGoal(tx: Tx, id: string, userId: string): Promise<GoalRow> {
    const goal = await tx.goal.findFirst({ where: { id, userId } });
    if (!goal) throw new NotFoundError('Goal not found');
    return goal;
  }

  private async lockGoal(tx: Tx, id: string, userId: string): Promise<GoalRow> {
    await tx.$queryRaw`SELECT "id" FROM "Goal" WHERE "id" = ${id} FOR UPDATE`;
    return this.ownGoal(tx, id, userId);
  }

  private async assertRoom(tx: Tx, userId: string, active: number): Promise<void> {
    if (
      active >= MAX_ITEMS ||
      (await tx.routineItem.count({ where: { userId } })) >= MAX_KEPT_ITEMS
    )
      throw routineFull();
  }

  /** A change that arrives after the item was taken out must not start it again. */
  private assertInRoutine(item: ItemRow): void {
    if (item.archivedAt) {
      throw new ConflictError(
        'This was taken out of your routine. Bring it back first.',
        'ROUTINE_ITEM_ARCHIVED'
      );
    }
  }

  private lockUser(tx: Tx, userId: string) {
    return tx.$queryRaw`SELECT "id" FROM "User" WHERE "id" = ${userId} FOR UPDATE`;
  }

  private async lockItem(tx: Tx, id: string, userId: string): Promise<ItemRow> {
    await tx.$queryRaw`SELECT "id" FROM "RoutineItem" WHERE "id" = ${id} FOR UPDATE`;
    return this.ownItem(tx, id, userId);
  }

  private changeSpans(
    id: string,
    userId: string,
    change: (tx: Tx, item: ItemRow) => Promise<void>
  ) {
    return prisma.$transaction(async (tx) => {
      const item = await this.lockItem(tx, id, userId);
      await change(tx, item);
      return itemView(await this.ownItem(tx, id, userId));
    });
  }

  /** Clears the way for a plan from a day on: later spans go, the one under way ends the day before. */
  private async cutFrom(tx: Tx, itemId: string, from: Day): Promise<void> {
    const start = dayDate(from);
    await tx.routineSpan.deleteMany({ where: { itemId, startDate: { gte: start } } });
    await tx.routineSpan.updateMany({
      where: { itemId, OR: [{ endDate: null }, { endDate: { gte: start } }] },
      data: { endDate: dayDate(addDays(from, -1)) },
    });
  }

  /** Something was ticked or logged for the item that day. */
  private async doneOn(tx: Tx, item: ItemRow, day: Day): Promise<boolean> {
    const plan: ItemPlan = { ...item, spans: item.spans.map(toSpan) };
    const [logs, entry] = await Promise.all([
      findCreditLogs(item.userId, new Set([item.kind]), day, day),
      tx.routineEntry.findUnique({
        where: { itemId_date: { itemId: item.id, date: dayDate(day) } },
      }),
    ]);
    return (creditDay(plan, day, logs, entry ?? undefined)?.amount ?? 0) > 0;
  }

  private async pause(tx: Tx, item: ItemRow, asked: Day): Promise<void> {
    // What was already done that day stays counted: the pause begins the day after
    const from = (await this.doneOn(tx, item, asked)) ? addDays(asked, 1) : asked;
    const start = dayDate(from);
    const plan = item.spans[item.spans.length - 1];
    if (!plan || (plan.endDate !== null && plan.endDate < start)) return;
    await this.cutFrom(tx, item.id, from);
    // Paused on the day it began (or before): an empty span keeps the size for when it's taken up again
    if (plan.startDate >= start) {
      await tx.routineSpan.create({
        data: {
          itemId: item.id,
          startDate: start,
          endDate: dayDate(addDays(from, -1)),
          ...copySpan(plan),
        },
      });
    }
  }

  private async resume(tx: Tx, item: ItemRow, from: Day): Promise<void> {
    const plan = item.spans[item.spans.length - 1];
    if (!plan || plan.endDate === null) return;
    await this.cutFrom(tx, item.id, from);
    await tx.routineSpan.create({
      data: { itemId: item.id, startDate: dayDate(from), ...copySpan(plan) },
    });
  }

  /**
   * The list items a plan stands for must be the person's own or built in.
   * One the item already stands for may have been deleted since; it can stay.
   */
  private async assertRefs(
    userId: string,
    kind: RoutineKind,
    refId: string | null,
    plan: Plan | null,
    item: ItemRow | null = null
  ): Promise<void> {
    const known = new Set([
      item?.refId,
      ...(item?.spans ?? []).flatMap((s) => toSpan(s).steps.map((step) => step.refId)),
    ]);
    const mine = { OR: [{ userId: null }, { userId }] };
    const count = (ids: string[]): Promise<number> => {
      const where = { id: { in: ids }, ...mine };
      switch (kind) {
        case 'DHIKR':
          return prisma.dhikrType.count({ where });
        case 'OTHER_PRAYER':
          return prisma.otherPrayerType.count({ where });
        case 'FASTING':
          return prisma.fastingType.count({ where });
        case 'CHARITY':
          return prisma.charityType.count({ where });
        case 'STUDY':
          return prisma.islamicStudySubject.count({ where });
        case 'MOVEMENT':
          return prisma.fitnessActivity.count({ where });
        default:
          // These kinds stand for no list item; one sent anyway is not kept
          return Promise.resolve(ids.length);
      }
    };
    const ids = [refId, ...(plan?.steps ?? []).map((s) => s.refId)].filter(
      (id): id is string => !!id && !known.has(id)
    );
    const unique = [...new Set(ids)];
    if (unique.length && (await count(unique)) !== unique.length) {
      throw new BadRequestError('That list item was not found', 'ROUTINE_REF_NOT_FOUND');
    }
  }
}

const eachDayCount = (start: Day, end: Day): number =>
  (dayDate(end).getTime() - dayDate(start).getTime()) / 86_400_000 + 1;

const routineFull = () =>
  new BadRequestError(`A routine can hold up to ${MAX_ITEMS} things`, 'ROUTINE_FULL');

const isMissingReference = (error: unknown): boolean =>
  error instanceof Prisma.PrismaClientKnownRequestError && error.code === 'P2003';

const goalSteps = (goal: Pick<GoalRow, 'steps'>): GoalStep[] =>
  (goal.steps as unknown as GoalStep[] | null) ?? [];

const copySpan = (span: ItemRow['spans'][number]) => ({
  unit: span.unit,
  target: span.target,
  days: span.days,
  prayers: span.prayers,
  steps: span.steps === null ? Prisma.DbNull : (span.steps as Prisma.InputJsonValue),
});
