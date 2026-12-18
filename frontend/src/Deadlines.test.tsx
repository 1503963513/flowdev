// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { Task, TasksApi, TaskUser } from './api';
import ProjectTasks from './ProjectTasks';
import TaskDetailView from './TaskDetail';
import TaskTable from './TaskTable';
import { notificationKindMeta } from './MessageCenter';
import {
  deadlineRelative, deadlineReminderHint, taskDeadlineState, toDateTimeLocal,
} from './taskPresentation';

const admin: TaskUser = { id: '1', username: 'admin', display_name: '管理员', active: true };
const bob: TaskUser = { id: '8', username: 'bob', display_name: '李四', active: true };
const now = Date.parse('2026-12-18T10:00:00Z');
const hour = 60 * 60 * 1000;

function isoAt(offsetMs: number): string {
  return new Date(now + offsetMs).toISOString();
}

const baseTask: Task = {
  id: '31', number: 'FD-000031', project_id: '7', project_name: '支付平台', project_archived: false,
  title: '修复登录失效问题', description: '复现步骤', priority: 'high', status: 'pending', due_at: null,
  creator: admin, assignee: bob, version: 5, overdue: false, can_edit: true, can_assign: false, can_claim: false,
  can_start: true, can_submit: false, can_transfer: true, can_accept: false, can_reject: false,
  can_cancel: true, can_reopen: false, images: [],
  created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z',
};

function makeApi(overrides: Partial<TasksApi> = {}): TasksApi {
  return {
    listProjectTasks: vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 10 })),
    listAssignableMembers: vi.fn(async () => [admin, bob]),
    getTask: vi.fn(async () => baseTask),
    createTask: vi.fn(async () => baseTask),
    updateTask: vi.fn(async () => baseTask),
    listTaskHistory: vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 })),
    listTaskComments: vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 })),
    getImagePolicy: vi.fn(async () => ({
      max_bytes: 20 * 1024 * 1024, max_per_upload: 10, max_per_task: 50, max_per_comment: 10,
      allowed_types: ['image/png', 'image/jpeg', 'image/gif', 'image/webp'],
    })),
    ...overrides,
  } as unknown as TasksApi;
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('截止时间提醒展示', () => {
  it('按 24 小时边界区分未设置、远期、临期、超期与已结束任务', () => {
    const state = (offset: number | null, overrides: Partial<Pick<Task, 'status' | 'overdue'>> = {}) => taskDeadlineState({
      due_at: offset === null ? null : isoAt(offset), status: 'pending', overdue: false, ...overrides,
    }, now);

    expect(state(null)).toBe('none');
    expect(state(30 * hour)).toBe('scheduled');
    expect(state(24 * hour)).toBe('due_soon');
    expect(state(2 * hour)).toBe('due_soon');
    expect(state(0)).toBe('overdue');
    expect(state(-hour)).toBe('overdue');
    expect(state(hour, { overdue: true })).toBe('overdue');
    expect(state(-hour, { status: 'completed' })).toBe('closed');
    expect(state(-hour, { status: 'cancelled' })).toBe('closed');
    expect(deadlineRelative(isoAt(2 * hour), now)).toEqual({ overdue: false, text: '剩余 2 小时' });
    expect(deadlineRelative(isoAt(-hour), now)).toEqual({ overdue: true, text: '已超期 1 小时' });
  });

  it('创建、修改和重开表单按最终截止时间说明提醒结果', () => {
    expect(deadlineReminderHint(null, { action: 'create', targetLabel: '负责人', now }))
      .toBe('未设置截止时间，不会发送截止提醒。');
    const near = deadlineReminderHint(isoAt(2 * hour), { action: 'create', targetLabel: '项目管理员', now });
    expect(near).toContain('临近提醒给项目管理员');
    expect(near).toContain('操作人本人除外');
    expect(deadlineReminderHint(isoAt(30 * hour), { action: 'create', targetLabel: '负责人', now }))
      .toContain('提醒负责人（操作人本人除外）');
    expect(deadlineReminderHint(isoAt(-hour), { action: 'create', targetLabel: '负责人', now }))
      .toContain('超期提醒给负责人');
    expect(deadlineReminderHint(isoAt(-hour), { action: 'update', now })).toContain('保存后会立即发送一次超期提醒');
    expect(deadlineReminderHint(isoAt(2 * hour), { action: 'update', now })).toContain('修改通知与截止提醒分别发送');
    expect(deadlineReminderHint(isoAt(30 * hour), { action: 'update', now })).toContain('重新安排提醒');
    expect(deadlineReminderHint(null, { action: 'update', now })).toContain('停止后续截止提醒');
    expect(deadlineReminderHint(isoAt(2 * hour), { action: 'reopen', now })).toContain('重新打开后会立即发送临近提醒');
  });

  it('消息中心区分临近、到期、超期汇总和截止变更', () => {
    expect(notificationKindMeta('task.due_soon')).toMatchObject({ label: '临近截止', tone: 'warning' });
    expect(notificationKindMeta('task.due')).toMatchObject({ label: '到期提醒', tone: 'danger' });
    expect(notificationKindMeta('task.overdue')).toMatchObject({ label: '超期提醒', tone: 'danger' });
    expect(notificationKindMeta('task.overdue_summary')).toMatchObject({ label: '恢复后超期汇总', tone: 'danger' });
    expect(notificationKindMeta('task.due_changed')).toMatchObject({ label: '截止变更', tone: 'info' });
  });

  it('任务列表展示临期倒计时和超期标记，已结束任务不重复提醒', () => {
    vi.spyOn(Date, 'now').mockReturnValue(now);
    const tasks: Task[] = [
      { ...baseTask, id: '1', title: '临期任务', due_at: isoAt(2 * hour) },
      { ...baseTask, id: '2', title: '超期任务', due_at: isoAt(-hour), overdue: true },
      { ...baseTask, id: '3', title: '已完成任务', status: 'completed', due_at: isoAt(-hour) },
      { ...baseTask, id: '4', title: '远期任务', due_at: isoAt(30 * hour) },
    ];
    render(<TaskTable tasks={tasks} onOpen={vi.fn()} emptyMessage="无任务" />);

    const dueSoonRow = screen.getByRole('button', { name: /临期任务/ }).closest('tr')!;
    expect(within(dueSoonRow).getByText('即将截止 · 剩余 2 小时')).toBeTruthy();
    const overdueRow = screen.getByRole('button', { name: /超期任务/ }).closest('tr')!;
    expect(within(overdueRow).getByText('已超期')).toBeTruthy();
    const completedRow = screen.getByRole('button', { name: /已完成任务/ }).closest('tr')!;
    expect(within(completedRow).queryByText('已超期')).toBeNull();
    const laterRow = screen.getByRole('button', { name: /远期任务/ }).closest('tr')!;
    expect(within(laterRow).queryByText(/即将截止/)).toBeNull();
  });

  it('任务详情展示临期提示、到期再次提醒说明和归档暂停状态', async () => {
    vi.spyOn(Date, 'now').mockReturnValue(now);
    const dueSoonTask: Task = { ...baseTask, due_at: isoAt(2 * hour) };
    const view = render(<TaskDetailView api={makeApi({ getTask: vi.fn(async () => dueSoonTask) })} taskId="31" currentUserId={admin.id} onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    expect(await screen.findByRole('heading', { name: '修复登录失效问题' })).toBeTruthy();
    expect(screen.getByText('即将截止')).toBeTruthy();
    expect(screen.getByText('即将截止 · 剩余 2 小时，到期时还会提醒')).toBeTruthy();
    view.unmount();

    const archivedTask: Task = { ...dueSoonTask, project_archived: true, can_edit: false, can_start: false, can_transfer: false, can_cancel: false };
    render(<TaskDetailView api={makeApi({ getTask: vi.fn(async () => archivedTask) })} taskId="31" currentUserId={admin.id} onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('项目已归档，截止提醒已暂停。')).toBeTruthy();
  });

  it('创建任务表单按截止时间与负责人实时更新提醒说明', async () => {
    vi.spyOn(Date, 'now').mockReturnValue(now);
    render(<ProjectTasks api={makeApi()} projectId="7" projectArchived={false} currentUserId={admin.id} onSessionExpired={vi.fn()} />);
    fireEvent.click(await screen.findByRole('button', { name: '新建任务' }));
    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByText('未设置截止时间，不会发送截止提醒。')).toBeTruthy();
    const dueInput = within(dialog).getByLabelText('截止时间（可选）');
    fireEvent.change(dueInput, { target: { value: toDateTimeLocal(isoAt(30 * hour)) } });
    expect(within(dialog).getByText(/将在截止前 24 小时和到期时提醒项目管理员（操作人本人除外）/)).toBeTruthy();
    const assigneeSelect = within(dialog).getByLabelText('负责人（可选）') as HTMLSelectElement;
    await waitFor(() => expect(assigneeSelect.options.length).toBe(3));
    fireEvent.change(assigneeSelect, { target: { value: bob.id } });
    expect(within(dialog).getByText(/提醒负责人（操作人本人除外）/)).toBeTruthy();
    fireEvent.change(dueInput, { target: { value: toDateTimeLocal(isoAt(2 * hour)) } });
    expect(within(dialog).getByText(/临近提醒给负责人/)).toBeTruthy();
    fireEvent.change(dueInput, { target: { value: toDateTimeLocal(isoAt(-hour)) } });
    expect(within(dialog).getByText(/超期提醒给负责人/)).toBeTruthy();
  });

  it('分派时说明已有截止时间的提醒影响', async () => {
    vi.spyOn(Date, 'now').mockReturnValue(now);
    const api = makeApi({ getTask: vi.fn(async () => ({ ...baseTask, can_assign: true, due_at: isoAt(2 * hour) })) });
    render(<TaskDetailView api={api} taskId="31" currentUserId={admin.id} onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    fireEvent.click(await screen.findByRole('button', { name: '分派负责人' }));
    expect(within(screen.getByRole('dialog')).getByText(/临近提醒会合并在分派或转派消息中/)).toBeTruthy();
  });
});