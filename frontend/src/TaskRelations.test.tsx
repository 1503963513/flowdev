// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError, Task, TaskPage, TaskRelation, TasksApi, TaskUser } from './api';
import TaskRelations from './TaskRelations';
import { describeTaskHistory } from './TaskHistory';

const admin: TaskUser = { id: '1', username: 'admin', display_name: '管理员', active: true };
const bob: TaskUser = { id: '8', username: 'bob', display_name: '李四', active: true };
const baseTask: Task = {
  id: '31', number: 'FD-000031', project_id: '7', project_name: '支付平台', project_archived: false,
  title: '发布客户端', description: '', priority: 'high', status: 'in_progress', due_at: null,
  creator: admin, assignee: bob, version: 4, overdue: false, can_edit: true, can_assign: false, can_claim: false,
  can_start: false, can_submit: true, can_transfer: true, can_accept: false, can_reject: false, can_cancel: true, can_reopen: false,
  images: [], created_at: '2026-12-21T08:00:00Z', updated_at: '2026-12-21T09:00:00Z',
};
const emptyPage: TaskPage = { items: [], total: 0, page: 1, page_size: 20 };

function relation(overrides: Partial<TaskRelation> & { id: string }): TaskRelation {
  return { type: 'related', task: { id: '32', number: 'FD-000032', title: '准备测试环境', status: 'in_progress' }, dependency_state: 'none', can_remove: true, created_at: '2026-12-21T09:10:00Z', ...overrides };
}
function setup(overrides: { relations?: TaskRelation[]; after?: TaskRelation[]; tasks?: Task[]; task?: Partial<Task>; create?: TasksApi['createTaskRelation']; remove?: TasksApi['deleteTaskRelation'] } = {}) {
  const listTaskRelations = vi.fn().mockResolvedValueOnce(overrides.relations ?? []).mockResolvedValue(overrides.after ?? overrides.relations ?? []);
  const createTaskRelation = vi.fn(overrides.create ?? (async (_taskId, input) => relation({ id: 'new', type: input.kind === 'blocked_by' ? 'blocked_by' : 'related', dependency_state: input.kind === 'blocked_by' ? 'waiting' : 'none' })));
  const deleteTaskRelation = vi.fn(overrides.remove ?? (async () => undefined));
  const listProjectTasks = vi.fn(async (_project: string, _options: Parameters<TasksApi['listProjectTasks']>[1]) => ({ ...emptyPage, items: overrides.tasks ?? [], total: (overrides.tasks ?? []).length }));
  const api = { listTaskRelations, createTaskRelation, deleteTaskRelation, listProjectTasks } as unknown as TasksApi;
  const props = { api, task: { ...baseTask, ...overrides.task }, projectArchived: false, refreshToken: '4:0', onSessionExpired: vi.fn(), onOpenTask: vi.fn(), onChanged: vi.fn() };
  return { ...props, listTaskRelations, createTaskRelation, deleteTaskRelation, listProjectTasks };
}
afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe('任务关联与阻塞提示', () => {
  it('展示双方视角与动态依赖状态：等待、解除、取消和普通关联', async () => {
    const user = userEvent.setup();
    const waiting = relation({ id: '1', type: 'blocked_by', dependency_state: 'waiting' });
    const resolved = relation({ id: '2', type: 'blocked_by', dependency_state: 'resolved', task: { id: '33', number: 'FD-000033', title: '完成接口评审', status: 'completed' } });
    const cancelled = relation({ id: '3', type: 'blocked_by', dependency_state: 'cancelled', task: { id: '34', number: 'FD-000034', title: '申请测试账号', status: 'cancelled' } });
    const blocks = relation({ id: '4', type: 'blocks', task: { id: '35', number: 'FD-000035', title: '执行回归测试', status: 'pending' } });
    const related = relation({ id: '5', task: { id: '36', number: 'FD-000036', title: '更新发布公告', status: 'pending_acceptance' } });
    const props = setup({ relations: [waiting, resolved, cancelled, blocks, related] });
    render(<TaskRelations {...props} />);
    expect(await screen.findByText('当前任务被 1 项任务阻塞')).toBeTruthy();
    expect(screen.getByText('1 项依赖任务已取消，需确认后续安排')).toBeTruthy();
    expect(screen.getByText('等待处理')).toBeTruthy();
    expect(screen.getByText('阻塞已解除')).toBeTruthy();
    expect(screen.getByText('依赖已取消，需确认')).toBeTruthy();
    expect(screen.getByText('正在阻塞')).toBeTruthy();
    expect(screen.getByText('关联任务')).toBeTruthy();
    expect(screen.getByRole('heading', { name: /任务关联/ }).textContent).toContain('5');
    expect(screen.getByText(/仅作提示，不会改变任务状态或阻止处理/)).toBeTruthy();
    expect(screen.queryByText('项目已归档')).toBeNull();
    await user.click(screen.getByRole('button', { name: '打开阻塞依赖 FD-000032：准备测试环境' }));
    expect(props.onOpenTask).toHaveBeenCalledWith('32');
  });

  it('添加被阻塞于关系只搜索当前项目，排除自身和父子阻塞，并提交服务端契约', async () => {
    const user = userEvent.setup();
    const self = { ...baseTask };
    const child = { ...baseTask, id: '35', number: 'FD-000035', title: '子任务验收', status: 'pending' as const, parent: { id: '31', number: 'FD-000031', title: '发布客户端', status: 'in_progress' as const }, parent_task_id: '31' };
    const prerequisite = { ...baseTask, id: '32', number: 'FD-000032', title: '准备测试环境', status: 'pending' as const };
    const created = relation({ id: 'new', type: 'blocked_by', dependency_state: 'waiting', created_at: '2026-12-21T10:00:00Z' });
    const props = setup({ tasks: [self, child, prerequisite], after: [created] });
    render(<TaskRelations {...props} />);
    await screen.findByText(/还没有关联任务/);
    await user.click(screen.getByRole('button', { name: '添加关系' }));
    const dialog = await screen.findByRole('dialog', { name: '为任务添加关系' });
    expect(await within(dialog).findByRole('button', { name: /FD-000032.*准备测试环境/ })).toBeTruthy();
    expect(within(dialog).queryByRole('button', { name: /FD-000031.*发布客户端/ })).toBeNull();
    await user.click(within(dialog).getByRole('radio', { name: /被阻塞于/ }));
    expect((within(dialog).getByRole('button', { name: /FD-000035.*子任务验收/ }) as HTMLButtonElement).disabled).toBe(true);
    expect(within(dialog).getByText(/父子任务不能互相阻塞/)).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: /FD-000032.*准备测试环境/ }));
    await user.click(within(dialog).getByRole('button', { name: '添加阻塞关系' }));
    await waitFor(() => expect(props.createTaskRelation).toHaveBeenCalledWith('31', { task_id: '32', kind: 'blocked_by' }));
    expect(props.listProjectTasks).toHaveBeenCalledWith('7', expect.objectContaining({ query: undefined, status: 'all', page: 1, pageSize: 20 }));
    expect(await screen.findByText('已标记为被 FD-000032 · 准备测试环境 阻塞。')).toBeTruthy();
    await waitFor(() => expect(props.listTaskRelations).toHaveBeenCalledTimes(2));
    expect(props.onChanged).toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('不能重复添加已有关系；并发冲突时保留弹窗并刷新关系', async () => {
    const user = userEvent.setup();
    const existing = relation({ id: '1', task: { id: '32', number: 'FD-000032', title: '准备测试环境', status: 'pending' } });
    const candidate = { ...baseTask, id: '32', number: 'FD-000032', title: '准备测试环境', status: 'pending' as const };
    const props = setup({ relations: [existing], tasks: [candidate] });
    render(<TaskRelations {...props} />);
    await screen.findByText('解除');
    await user.click(screen.getByRole('button', { name: '添加关系' }));
    const dialog = await screen.findByRole('dialog', { name: '为任务添加关系' });
    const row = await within(dialog).findByRole('button', { name: /FD-000032.*准备测试环境/ });
    expect((row as HTMLButtonElement).disabled).toBe(true);
    expect(within(dialog).getByText(/已存在：关联任务/)).toBeTruthy();
    cleanup();

    const stale = setup({ tasks: [candidate], create: async () => { throw new ApiError('循环依赖', 409, 'task_relation_cycle'); } });
    render(<TaskRelations {...stale} />);
    await screen.findByText(/还没有关联任务/);
    await user.click(screen.getByRole('button', { name: '添加关系' }));
    const retryDialog = await screen.findByRole('dialog', { name: '为任务添加关系' });
    await user.click(await within(retryDialog).findByRole('button', { name: /FD-000032.*准备测试环境/ }));
    await user.click(within(retryDialog).getByRole('button', { name: '添加关联' }));
    expect(await within(retryDialog).findByRole('alert')).toHaveProperty('textContent', '不能建立循环阻塞依赖，请检查双方任务之间的阻塞方向。');
    await waitFor(() => expect(stale.listTaskRelations).toHaveBeenCalledTimes(2));
    expect(stale.onChanged).toHaveBeenCalled();
    expect(screen.getByRole('dialog', { name: '为任务添加关系' })).toBeTruthy();
  });

  it('解除前明确确认，只删除确认的关系并提示归档项目只读', async () => {
    const user = userEvent.setup();
    const existing = relation({ id: '91', type: 'blocked_by', dependency_state: 'resolved', task: { id: '32', number: 'FD-000032', title: '准备测试环境', status: 'completed' } });
    const current = relation({ id: '92', task: { id: '33', number: 'FD-000033', title: '相关公告', status: 'pending' } });
    const props = setup({ relations: [existing, current], after: [current], remove: async () => { throw new ApiError('已不存在', 404, 'not_found'); } });
    const view = render(<TaskRelations {...props} />);
    await screen.findAllByText('解除');
    const remove = screen.getByRole('button', { name: '解除与 FD-000032 的阻塞关系' });
    await user.click(remove);
    expect(props.deleteTaskRelation).not.toHaveBeenCalled();
    expect(screen.getByRole('group', { name: /确认解除与 FD-000032 的关系/ })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '保留' }));
    expect(props.deleteTaskRelation).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: '解除与 FD-000032 的阻塞关系' }));
    await user.click(screen.getByRole('button', { name: '确认解除' }));
    await waitFor(() => expect(props.deleteTaskRelation).toHaveBeenCalledWith('31', '91'));
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', '该任务关系已不存在，可能已被其他成员解除。');
    await waitFor(() => expect(props.listTaskRelations).toHaveBeenCalledTimes(2));
    view.unmount();

    const archived = setup({ relations: [existing], task: { project_archived: true } });
    render(<TaskRelations {...archived} projectArchived />);
    await screen.findByText('阻塞已解除');
    expect(screen.queryByRole('button', { name: '添加关系' })).toBeNull();
    expect(screen.queryByRole('button', { name: /解除与/ })).toBeNull();
  });

  it('paginates candidates and resets search to first page', async () => {
    const user = userEvent.setup();
    const props = setup();
    props.listProjectTasks.mockImplementation(async (_project: string, options: any) => ({
      ...emptyPage, page: options.page, total: options.query ? 1 : 21,
      items: [{ ...baseTask, id: options.page === 2 ? '33' : '32', number: options.page === 2 ? 'FD-000033' : 'FD-000032', title: options.page === 2 ? 'Second page task' : 'First page task' }],
    }));
    render(<TaskRelations {...props} />);
    await screen.findByRole('button', { name: /\u6dfb\u52a0\u5173\u7cfb/ });
    await user.click(screen.getByRole('button', { name: /\u6dfb\u52a0\u5173\u7cfb/ }));
    await screen.findByText('First page task');
    await user.click(screen.getByRole('button', { name: /\u4e0b\u4e00\u9875/ }));
    await screen.findByText('Second page task');
    await user.type(screen.getByRole('textbox'), 'query');
    await waitFor(() => expect(props.listProjectTasks).toHaveBeenLastCalledWith('7', expect.objectContaining({ page: 1, query: 'query' })));
  });

  it('双方历史用当时的任务名称快照描述关系建立和解除', () => {
    const created = { action: 'task.relation_created', details: { kind: 'blocked_by', related_task: { id: '32', number: 'FD-000032', title: '准备测试环境' } } };
    expect(describeTaskHistory(created).text).toBe('将当前任务标记为被 FD-000032 · 准备测试环境 阻塞');
    expect(describeTaskHistory({ ...created, details: { ...created.details, kind: 'blocks' } }).text).toBe('将当前任务标记为阻塞 FD-000032 · 准备测试环境');
    const removed = { action: 'task.relation_removed', details: { kind: 'related', related_task: { id: '32', number: 'FD-000032', title: '旧名称快照' } } };
    expect(describeTaskHistory(removed).text).toBe('解除了与任务的关联 FD-000032 · 旧名称快照');
    expect(describeTaskHistory({ ...removed, details: { ...removed.details, kind: 'blocked_by' } }).text).toBe('解除了当前任务对 FD-000032 · 旧名称快照 的阻塞依赖');
  });
});
