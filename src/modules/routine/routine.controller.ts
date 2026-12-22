import { Request, Response } from 'express';
import { asyncHandler } from '../../core/utils/async-handler';
import { sendCreated, sendNoContent, sendSuccess } from '../../core/utils/response';
import { RoutineService } from './routine.service';

const id = (req: Request): string => req.params.id as string;

export class RoutineController {
  private service = new RoutineService();

  listItems = asyncHandler(async (req: Request, res: Response) => {
    const data = await this.service.listItems(req.user!.id);
    sendSuccess(res, data, 'Routine retrieved successfully');
  });

  createItem = asyncHandler(async (req: Request, res: Response) => {
    const data = await this.service.createItem(req.user!.id, req.body);
    sendCreated(res, data, 'Added to your routine');
  });

  updateItem = asyncHandler(async (req: Request, res: Response) => {
    const data = await this.service.updateItem(id(req), req.user!.id, req.body);
    sendSuccess(res, data, 'Routine item updated successfully');
  });

  planItem = asyncHandler(async (req: Request, res: Response) => {
    const data = await this.service.planItem(id(req), req.user!.id, req.body);
    sendSuccess(res, data, 'Routine item updated successfully');
  });

  /** pause, resume, archive and unarchive: each from a day on. */
  fromDay = (what: 'pauseItem' | 'resumeItem' | 'archiveItem' | 'unarchiveItem') =>
    asyncHandler(async (req: Request, res: Response) => {
      const data = await this.service[what](id(req), req.user!.id, req.body.from);
      sendSuccess(res, data, 'Routine item updated successfully');
    });

  deleteItem = asyncHandler(async (req: Request, res: Response) => {
    await this.service.deleteItem(id(req), req.user!.id);
    sendNoContent(res);
  });

  orderItems = asyncHandler(async (req: Request, res: Response) => {
    const data = await this.service.orderItems(req.user!.id, req.body.ids);
    sendSuccess(res, data, 'Routine order saved successfully');
  });

  setDay = asyncHandler(async (req: Request, res: Response) => {
    const data = await this.service.setDay(
      id(req),
      req.user!.id,
      req.params.date as string,
      req.body
    );
    sendSuccess(res, data, 'Day saved successfully');
  });

  clearDay = asyncHandler(async (req: Request, res: Response) => {
    await this.service.clearDay(id(req), req.user!.id, req.params.date as string);
    sendNoContent(res);
  });

  listGoals = asyncHandler(async (req: Request, res: Response) => {
    const data = await this.service.listGoals(req.user!.id);
    sendSuccess(res, data, 'Goals retrieved successfully');
  });

  createGoal = asyncHandler(async (req: Request, res: Response) => {
    const data = await this.service.createGoal(req.user!.id, req.body);
    sendCreated(res, data, 'Goal created successfully');
  });

  updateGoal = asyncHandler(async (req: Request, res: Response) => {
    const data = await this.service.updateGoal(id(req), req.user!.id, req.body);
    sendSuccess(res, data, 'Goal updated successfully');
  });

  endGoal = asyncHandler(async (req: Request, res: Response) => {
    const data = await this.service.endGoal(id(req), req.user!.id, req.body.endedOn);
    sendSuccess(res, data, 'Goal updated successfully');
  });

  setGoalStep = asyncHandler(async (req: Request, res: Response) => {
    const data = await this.service.setGoalStep(
      id(req),
      req.user!.id,
      req.params.stepId as string,
      req.body.doneOn
    );
    sendSuccess(res, data, 'Milestone saved successfully');
  });

  deleteGoal = asyncHandler(async (req: Request, res: Response) => {
    await this.service.deleteGoal(id(req), req.user!.id);
    sendNoContent(res);
  });
}
