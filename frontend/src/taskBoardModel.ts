import type { Task, TaskStatus } from './api';

export const boardActiveStatuses: TaskStatus[] = ['pending', 'in_progress', 'pending_acceptance', 'completed'];
export const boardAllStatuses: TaskStatus[] = [...boardActiveStatuses, 'cancelled'];

export function boardStatusesForFilter(status: '' | 'all' | TaskStatus): TaskStatus[] {
  if (status === '') return boardActiveStatuses;
  if (status === 'all') return boardAllStatuses;
  return [status];
}

export type BoardDirectAction = 'start' | 'submit' | 'claim';
export type BoardDialogMode = 'accept' | 'reject' | 'reopen' | 'cancel';

export type BoardDropIntent =
  | { kind: 'direct'; action: 'start' | 'submit' }
  | { kind: 'dialog'; mode: BoardDialogMode }
  | { kind: 'invalid'; reason: string }
  | { kind: 'noop' };

/** Decide which existing task operation a drop represents. The server remains authoritative. */
export function boardDropIntent(task: Task, target: TaskStatus, projectArchived: boolean): BoardDropIntent {
  if (target === task.status) return { kind: 'noop' };
  if (projectArchived || task.project_archived) return { kind: 'invalid', reason: '项目已归档，任务仅供查看。' };

  if (target === 'pending') {
    if (task.status === 'completed' || task.status === 'cancelled') {
      if (task.can_reopen) return { kind: 'dialog', mode: 'reopen' };
      if (task.parent && (task.parent.status === 'pending_acceptance' || task.parent.status === 'completed')) {
        return { kind: 'invalid', reason: `父任务 ${task.parent.number} 正在等待验收或已完成，请先退回或重新打开父任务。` };
      }
      return { kind: 'invalid', reason: '只有创建人或项目管理员可以重新打开任务。' };
    }
    return { kind: 'invalid', reason: '只有已完成或已取消的任务可以重新打开。' };
  }

  if (target === 'in_progress') {
    if (task.status === 'pending') {
      if (task.can_start) return { kind: 'direct', action: 'start' };
      if (task.can_claim) return { kind: 'invalid', reason: '请先认领或由管理员分派，再开始处理。' };
      return { kind: 'invalid', reason: '只有当前负责人可以开始处理。' };
    }
    if (task.status === 'pending_acceptance') {
      return task.can_reject
        ? { kind: 'dialog', mode: 'reject' }
        : { kind: 'invalid', reason: '只有创建人或项目管理员可以退回待验收任务。' };
    }
    return { kind: 'invalid', reason: '只有待处理或待验收的任务可以进入处理中。' };
  }

  if (target === 'pending_acceptance') {
    if (task.status === 'in_progress') {
      if (task.can_submit) return { kind: 'direct', action: 'submit' };
      if ((task.subtask_progress?.remaining ?? 0) > 0) {
        return { kind: 'invalid', reason: `仍有 ${task.subtask_progress?.remaining} 项子任务未结束，请先完成或取消子任务。` };
      }
      return { kind: 'invalid', reason: '只有当前负责人可以提交验收。' };
    }
    return { kind: 'invalid', reason: '任务需先开始处理，才能提交验收。' };
  }

  if (target === 'completed') {
    if (task.status === 'pending_acceptance') {
      return task.can_accept
        ? { kind: 'dialog', mode: 'accept' }
        : { kind: 'invalid', reason: '只有创建人或项目管理员可以验收。' };
    }
    if (task.status === 'completed') return { kind: 'noop' };
    return { kind: 'invalid', reason: '任务提交验收后才能完成。' };
  }

  if (target === 'cancelled') {
    if (task.can_cancel) return { kind: 'dialog', mode: 'cancel' };
    if ((task.subtask_progress?.remaining ?? 0) > 0) {
      return { kind: 'invalid', reason: `仍有 ${task.subtask_progress?.remaining} 项子任务未结束，请先完成或取消子任务。` };
    }
    return { kind: 'invalid', reason: '当前账号不能取消该任务。' };
  }

  return { kind: 'invalid', reason: '当前任务状态不支持此操作。' };
}

export type BoardMenuAction =
  | { kind: 'direct'; action: BoardDirectAction }
  | { kind: 'dialog'; mode: BoardDialogMode };

/** Quick operations that mirror the action buttons on task details. */
export function boardMenuActions(task: Task): BoardMenuAction[] {
  if (task.project_archived) return [];
  const actions: BoardMenuAction[] = [];
  if (task.can_claim) actions.push({ kind: 'direct', action: 'claim' });
  if (task.can_start) actions.push({ kind: 'direct', action: 'start' });
  if (task.can_submit) actions.push({ kind: 'direct', action: 'submit' });
  if (task.can_accept) actions.push({ kind: 'dialog', mode: 'accept' });
  if (task.can_reject) actions.push({ kind: 'dialog', mode: 'reject' });
  if (task.can_reopen) actions.push({ kind: 'dialog', mode: 'reopen' });
  if (task.can_cancel) actions.push({ kind: 'dialog', mode: 'cancel' });
  return actions;
}

export const boardActionLabels: Record<BoardDirectAction | BoardDialogMode, string> = {
  claim: '认领任务',
  start: '开始处理',
  submit: '提交验收',
  accept: '验收通过…',
  reject: '验收退回…',
  reopen: '重新打开…',
  cancel: '取消任务…',
};
