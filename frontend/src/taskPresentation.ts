import { ApiError, Task, TaskPriority, TaskStatus } from './api';

export const taskStatusLabels: Record<TaskStatus, string> = {
  pending: '待处理',
  in_progress: '处理中',
  pending_acceptance: '待验收',
  completed: '已完成',
  cancelled: '已取消',
};

export const taskPriorityLabels: Record<TaskPriority, string> = {
  low: '低',
  normal: '普通',
  high: '高',
  urgent: '紧急',
};

export const taskStatusOptions: Array<{ value: '' | 'all' | TaskStatus; label: string }> = [
  { value: '', label: '全部未完成' },
  { value: 'pending', label: '待处理 / 待分派' },
  { value: 'in_progress', label: '处理中' },
  { value: 'pending_acceptance', label: '待验收' },
  { value: 'completed', label: '已完成' },
  { value: 'cancelled', label: '已取消' },
  { value: 'all', label: '全部状态' },
];

export const taskPriorityOptions: Array<{ value: '' | TaskPriority; label: string }> = [
  { value: '', label: '全部优先级' },
  { value: 'urgent', label: '紧急' },
  { value: 'high', label: '高' },
  { value: 'normal', label: '普通' },
  { value: 'low', label: '低' },
];

export const taskSortOptions = [
  { value: 'default', label: '默认排序' },
  { value: 'updated_desc', label: '最近更新' },
  { value: 'created_desc', label: '最近创建' },
  { value: 'due_asc', label: '截止优先' },
  { value: 'priority_desc', label: '优先级优先' },
] as const;

export function taskStatusLabel(task: Pick<Task, 'status' | 'assignee'>): string {
  if (task.status === 'pending' && !task.assignee) return '待分派';
  return taskStatusLabels[task.status] ?? task.status;
}

export function taskStatusClass(task: Pick<Task, 'status' | 'assignee'>): string {
  if (task.status === 'pending') return task.assignee ? 'task-status-pending' : 'task-status-unassigned';
  return `task-status-${task.status.replace(/_/g, '-')}`;
}

export function taskPriorityLabel(priority: TaskPriority): string {
  return taskPriorityLabels[priority] ?? priority;
}

export function taskPriorityClass(priority: TaskPriority): string {
  return `task-priority-${priority}`;
}

export type TaskDeadlineState = 'none' | 'closed' | 'scheduled' | 'due_soon' | 'overdue';

const deadlineSoonWindowMs = 24 * 60 * 60 * 1000;

export function taskDeadlineState(task: Pick<Task, 'due_at' | 'status' | 'overdue'>, now = Date.now()): TaskDeadlineState {
  if (!task.due_at) return 'none';
  const due = new Date(task.due_at).getTime();
  if (Number.isNaN(due)) return 'none';
  if (task.status === 'completed' || task.status === 'cancelled') return 'closed';
  if (task.overdue || due <= now) return 'overdue';
  if (due - now <= deadlineSoonWindowMs) return 'due_soon';
  return 'scheduled';
}

export function isTaskOverdue(task: Pick<Task, 'due_at' | 'status' | 'overdue'>, now = Date.now()): boolean {
  return taskDeadlineState(task, now) === 'overdue';
}

export function formatDeadlineDuration(milliseconds: number): string {
  const absolute = Math.abs(milliseconds);
  if (absolute < 60_000) return '不足 1 分钟';
  const totalMinutes = Math.floor(absolute / 60_000);
  const days = Math.floor(totalMinutes / 1440);
  const hours = Math.floor((totalMinutes % 1440) / 60);
  const minutes = totalMinutes % 60;
  if (days > 0) return hours > 0 ? `${days} 天 ${hours} 小时` : `${days} 天`;
  if (hours > 0) return minutes > 0 ? `${hours} 小时 ${minutes} 分钟` : `${hours} 小时`;
  return `${minutes} 分钟`;
}

export function deadlineRelative(dueAt: string | null | undefined, now = Date.now()): { overdue: boolean; text: string } | null {
  if (!dueAt) return null;
  const due = new Date(dueAt).getTime();
  if (Number.isNaN(due)) return null;
  const delta = due - now;
  if (delta <= 0) return { overdue: true, text: `已超期 ${formatDeadlineDuration(-delta)}` };
  return { overdue: false, text: `剩余 ${formatDeadlineDuration(delta)}` };
}

export function deadlineReminderHint(
  dueAt: string | null | undefined,
  options: { action: 'create' | 'update' | 'reopen'; targetLabel?: string; now?: number },
): string {
  const { action, targetLabel = '负责人', now = Date.now() } = options;
  if (!dueAt) {
    if (action === 'create') return '未设置截止时间，不会发送截止提醒。';
    if (action === 'reopen') return '重新打开后不设置截止时间，不会安排新的截止提醒。';
    return '保存后将清除截止时间，并停止后续截止提醒。';
  }
  const due = new Date(dueAt).getTime();
  if (Number.isNaN(due)) return '';
  const remaining = due - now;
  const operatorSuffix = action === 'create' ? '（操作人本人除外）' : '';
  if (remaining <= 0) {
    if (action === 'create') return `截止时间已过，创建后会立即发送一次超期提醒给${targetLabel}${operatorSuffix}，不会每日重复。`;
    if (action === 'reopen') return '新的截止时间已过，重新打开后会立即发送一次超期提醒，不会每日重复。';
    return '新的截止时间已过，保存后会立即发送一次超期提醒，不会每日重复。';
  }
  if (remaining <= deadlineSoonWindowMs) {
    if (action === 'create') return `截止不足 24 小时，创建后会立即发送临近提醒给${targetLabel}，并在到期时再次提醒${operatorSuffix}。`;
    if (action === 'reopen') return '新的截止时间不足 24 小时，重新打开后会立即发送临近提醒，并在到期时再次提醒。';
    return '新的截止时间不足 24 小时，保存后会立即发送临近提醒，并在到期时再次提醒；修改通知与截止提醒分别发送。';
  }
  if (action === 'create') return `将在截止前 24 小时和到期时提醒${targetLabel}${operatorSuffix}，到期后不会每日重复。`;
  if (action === 'reopen') return '重新打开后会按最终截止时间安排提醒：截止前 24 小时和到期时各提醒一次。';
  return '保存后会按新的截止时间重新安排提醒：截止前 24 小时和到期时各提醒一次。';
}

export function assignmentReminderHint(task: Pick<Task, 'due_at' | 'status' | 'overdue' | 'project_archived'>, now = Date.now()): string {
  if (task.project_archived) return '项目已归档，截止提醒当前暂停。';
  const state = taskDeadlineState(task, now);
  if (state === 'none') return '该任务没有截止时间，分派或转派不会安排截止提醒。';
  if (state === 'closed') return '任务已完成或取消，分派或转派不会发送截止提醒。';
  if (state === 'overdue') return '任务已超期：分派或转派消息会注明已超期，已发送过的截止提醒不会重复补发。';
  if (state === 'due_soon') return '任务不足 24 小时截止：临近提醒会合并在分派或转派消息中，到期时再提醒新负责人。';
  return '分派或转派后，将在截止前 24 小时和到期时提醒新负责人。';
}
export function formatDateTime(value?: string | null): string {
  if (!value) return '未设置';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '未设置';
  return date.toLocaleString('zh-CN', { year: 'numeric', month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

export function formatTaskDue(task: Pick<Task, 'due_at'>): string {
  return task.due_at ? formatDateTime(task.due_at) : '未设置';
}

export function toDateTimeLocal(value?: string | null): string {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  const pad = (part: number) => String(part).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export function fromDateTimeLocal(value: string): string | null | undefined {
  const trimmed = value.trim();
  if (!trimmed) return null;
  const date = new Date(trimmed);
  if (Number.isNaN(date.getTime())) return undefined;
  return date.toISOString();
}

export function failureStatus(failure: unknown): number | undefined {
  if (failure && typeof failure === 'object' && 'status' in failure) {
    const status = (failure as { status?: unknown }).status;
    return typeof status === 'number' ? status : undefined;
  }
  return undefined;
}
export function taskErrorText(failure: unknown, fallback: string): string {
  if (failure instanceof ApiError) {
    switch (failure.code) {
      case 'project_archived':
        return '项目已归档，当前只能查看，不能新增或修改内容。';
      case 'task_conflict':
        return '任务已被其他人修改，请刷新后重试。';
      case 'subtask_conflict':
        return '子任务已被其他人修改，请刷新后重试。';
      case 'parent_has_unfinished_subtasks':
        return '父任务仍有未完成或待验收的子任务，请先完成或取消这些子任务。';
      case 'parent_not_accepting_subtasks':
        return '仅待处理或进行中的顶层任务可以新建子任务，请先退回或重开父任务。';
      case 'subtask_depth_exceeded':
        return '子任务下不能继续创建子任务。';
      case 'parent_locked_for_subtask_reopen':
        return '父任务待验收或已完成，请先退回或重新打开父任务后再重开此子任务。';
      case 'task_relation_self':
        return '不能将任务关联到自身。';
      case 'task_relation_cross_project':
        return '只能在同一个项目内建立任务关系。';
      case 'task_relation_duplicate':
        return '该任务关系已存在，请刷新后查看。';
      case 'task_relation_parent_child':
        return '父子任务之间不能建立阻塞关系，可以改为普通关联。';
      case 'task_relation_cycle':
        return '不能建立循环阻塞依赖，请检查双方任务之间的阻塞方向。';
      case 'task_already_assigned':
        return '该任务已有负责人，请刷新后查看最新状态。';
      case 'task_not_assignable':
        return '任务当前状态不允许分派或认领，请刷新后重试。';
      case 'invalid_task_transition':
        return '当前任务状态不允许执行此操作，请刷新后重试。';
      case 'forbidden':
        return '你没有权限执行此操作，或权限已发生变化。';
      case 'not_found':
        return '任务不存在，或你已无权访问该项目。';
    }
    if (failure.status === 403) return '你没有权限执行此操作，或权限已发生变化。';
    if (failure.status === 404) return '任务不存在，或你已无权访问该项目。';
    if (failure.message && !failure.message.includes('?') && failure.message.length <= 300) return failure.message;
    return fallback;
  }
  return failure instanceof Error && failure.message ? failure.message : fallback;
}
