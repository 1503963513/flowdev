// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError, Task, TaskChecklist, TaskChecklistItem, TaskHistoryPage, TasksApi, TaskUser } from './api';
import TaskChecklists from './TaskChecklists';
import TaskDetailView from './TaskDetail';
import { describeTaskHistory } from './TaskHistory';

const admin: TaskUser = { id: '1', username: 'admin', display_name: '管理员', active: true };
const bob: TaskUser = { id: '8', username: 'bob', display_name: '李四', active: true };

const editableTask: Task = {
  id: '31', number: 'FD-000031', project_id: '7', project_name: '支付平台', project_archived: false,
  title: '修复登录失效问题', description: '重新打开客户端后登录状态丢失。', priority: 'high', status: 'in_progress', due_at: null,
  creator: admin, assignee: bob, version: 6, overdue: false, can_edit: true, can_assign: false, can_claim: false,
  can_start: false, can_submit: true, can_transfer: true, can_accept: false, can_reject: false,
  can_cancel: true, can_reopen: false, images: [], created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z',
};

function rawChecklist(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  const items = [
    { id: '201', checklist_id: '101', title: '运行回归测试', completed: true, last_operator: bob, operated_at: '2026-12-21T08:05:00Z', position: 0, created_at: '2026-12-21T08:00:00Z' },
    { id: '202', checklist_id: '101', title: '更新发布说明', completed: false, last_operator: admin, operated_at: '2026-12-21T08:00:00Z', position: 1, created_at: '2026-12-21T08:00:00Z' },
  ];
  return {
    id: '101', task_id: '31', title: '发布前检查', version: 4, items,
    progress: { completed: 1, total: 2, percent: 50 }, created_at: '2026-12-21T08:00:00Z', updated_at: '2026-12-21T08:05:00Z', ...overrides,
  };
}

function checklistService(initial = rawChecklist()) {
  let state = structuredClone(initial) as unknown as TaskChecklist;
  const clone = () => structuredClone(state) as unknown as TaskChecklist;
  const bump = () => { state = { ...state, version: state.version + 1, updated_at: '2026-12-21T09:00:00Z' }; };
  const requireListVersion = (version: number) => {
    if (version !== state.version) throw new ApiError('检查清单已被其他人更新，请刷新后重试。', 409, 'checklist_conflict');
  };
  const list = vi.fn(async () => [clone()]);
  const create = vi.fn(async (_taskId: string, input: { title: string }) => ({
    id: '102', task_id: '31', title: input.title, version: 1, items: [], progress: { completed: 0, total: 0, percent: 0 }, created_at: '2026-12-21T09:00:00Z', updated_at: '2026-12-21T09:00:00Z',
  }) as unknown as TaskChecklist);
  const update = vi.fn(async (_taskId: string, _checklistId: string, input: { title: string; version: number }) => { requireListVersion(input.version); state = { ...state, title: input.title }; bump(); return clone(); });
  const remove = vi.fn(async () => undefined);
  const addItem = vi.fn(async (_taskId: string, _checklistId: string, input: { title: string; version: number }) => {
    requireListVersion(input.version);
    const item = { id: '203', checklist_id: '101', title: input.title, completed: false, version: 1, last_operator: admin, operated_at: '2026-12-21T09:00:00Z', position: state.items.length, created_at: '2026-12-21T09:00:00Z' };
    state = { ...state, items: [...state.items, item as unknown as TaskChecklistItem] }; bump(); return clone();
  });
  const updateItem = vi.fn(async (_taskId: string, _checklistId: string, itemId: string, input: { title?: string; completed?: boolean; version: number }) => {
    requireListVersion(input.version);
    state = { ...state, items: state.items.map(item => item.id === itemId ? { ...item, ...(input.title === undefined ? {} : { title: input.title }), ...(input.completed === undefined ? {} : { completed: input.completed }), version: item.version + 1, operated_at: '2026-12-21T09:00:00Z' } : item) };
    bump(); return clone();
  });
  const removeItem = vi.fn(async (_taskId: string, _checklistId: string, itemId: string, input: { version: number }) => {
    requireListVersion(input.version);
    const positions = new Map(state.items.filter(item => item.id !== itemId).map((item, index) => [item.id, index]));
    state = { ...state, items: state.items.filter(item => item.id !== itemId).map(item => ({ ...item, position: positions.get(item.id) ?? item.position })) }; bump(); return clone();
  });
  const reorder = vi.fn(async (_taskId: string, _checklistId: string, input: { item_ids: string[]; version: number }) => {
    requireListVersion(input.version);
    const byId = new Map(state.items.map(item => [item.id, item]));
    state = { ...state, items: input.item_ids.flatMap((id, index) => { const item = byId.get(id); return item ? [{ ...item, position: index }] : []; }) }; bump(); return clone();
  });
  return { get state() { return clone(); }, list, create, update, remove, addItem, updateItem, removeItem, reorder };
}

function renderPanel(service: ReturnType<typeof checklistService>, overrides: Partial<Task> = {}, onChanged = vi.fn()) {
  const api = {
    listTaskChecklists: service.list, createTaskChecklist: service.create, updateTaskChecklist: service.update, deleteTaskChecklist: service.remove,
    createTaskChecklistItem: service.addItem, updateTaskChecklistItem: service.updateItem, deleteTaskChecklistItem: service.removeItem, reorderTaskChecklistItems: service.reorder,
  } as unknown as TasksApi;
  const task = { ...editableTask, ...overrides };
  const view = render(<TaskChecklists api={api} task={task} currentUserId={admin.id} refreshToken={`${task.version}:0`} onSessionExpired={vi.fn()} onChanged={onChanged} />);
  return { api, task, view, onChanged };
}

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe('任务检查清单', () => {
  it('调整清单顺序后使用服务端返回的顺序和版本', async () => {
    const user = userEvent.setup();
    const first = rawChecklist({ position: 0 });
    const second = rawChecklist({ id: '102', title: '交付资料', version: 2, position: 1, items: [] });
    const move = vi.fn(async () => [
      { ...second, position: 0, version: 3 }, { ...first, position: 1, version: 5 },
    ] as unknown as TaskChecklist[]);
    const api = { listTaskChecklists: vi.fn(async () => [first, second] as unknown as TaskChecklist[]), moveTaskChecklist: move } as unknown as TasksApi;
    render(<TaskChecklists api={api} task={editableTask} currentUserId="1" refreshToken="1" onSessionExpired={vi.fn()} />);
    await screen.findByText('交付资料');
    await user.click(screen.getByRole('button', { name: '上移检查清单：交付资料' }));
    await waitFor(() => expect(move).toHaveBeenCalledWith('31', '102', { version: 2, direction: 'up' }));
    await waitFor(() => expect(screen.getAllByRole('region').map(node => node.getAttribute('aria-label')).filter(Boolean)).toEqual(['检查清单：交付资料', '检查清单：发布前检查']));
    await user.click(screen.getByRole('button', { name: '下移检查清单：交付资料' }));
    await waitFor(() => expect(move).toHaveBeenLastCalledWith('31', '102', { version: 3, direction: 'down' }));
  });
  it('展示多份清单的进度、最后操作人和时间，普通项目成员可勾选并取消检查项', async () => {
    const user = userEvent.setup();
    const service = checklistService();
    const second = rawChecklist({ id: '102', title: '交付资料', version: 2, items: [], progress: { completed: 0, total: 0, percent: 0 } });
    service.list.mockImplementation(async () => [service.state, second] as unknown as TaskChecklist[]);
    const { onChanged } = renderPanel(service, { can_edit: false, assignee: bob, version: 6 });
    expect(await screen.findByText('运行回归测试')).toBeTruthy();
    expect(screen.getByRole('heading', { name: /检查清单/ })).toBeTruthy();
    expect(screen.getByText('发布前检查')).toBeTruthy();
    expect(screen.getByText('交付资料')).toBeTruthy();
    expect(screen.getByText(/完成：李四/)).toBeTruthy();
    expect(screen.getByRole('progressbar', { name: '“发布前检查”完成进度' }).getAttribute('aria-valuenow')).toBe('1');
    expect(screen.getByText(/1\/2 已完成/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: /删除检查清单/ })).toBeNull();
    expect(screen.queryByRole('button', { name: /重命名检查清单/ })).toBeNull();
    expect(screen.queryByLabelText('向“发布前检查”添加检查项')).toBeNull();

    const checkbox = screen.getByRole('checkbox', { name: '标记完成：更新发布说明' }) as HTMLInputElement;
    expect(checkbox.disabled).toBe(false);
    await user.click(checkbox);
    await waitFor(() => expect(service.updateItem).toHaveBeenCalledWith('31', '101', '202', { completed: true, version: 4 }));
    expect((screen.getByRole('checkbox', { name: '取消完成：更新发布说明' }) as HTMLInputElement).checked).toBe(true);
    expect(screen.getByRole('progressbar', { name: '“发布前检查”完成进度' }).getAttribute('aria-valuenow')).toBe('2');
    expect(screen.getByText('所有清单合计：2/2 项已完成（100%）。')).toBeTruthy();
    expect(screen.getByText('全部完成', { exact: false })).toBeTruthy();
    expect(onChanged).toHaveBeenCalled();

    service.updateItem.mockResolvedValueOnce(rawChecklist({ items: [
      { id: '201', checklist_id: '101', title: '运行回归测试', completed: true, last_operator: bob, operated_at: '2026-12-21T08:05:00Z', position: 0, created_at: '2026-12-21T08:00:00Z' },
      { id: '202', checklist_id: '101', title: '更新发布说明', completed: false, last_operator: bob, operated_at: '2026-12-21T09:10:00Z', position: 1, created_at: '2026-12-21T08:00:00Z' },
    ] }) as unknown as TaskChecklist);
    await user.click(screen.getByRole('checkbox', { name: '取消完成：更新发布说明' }));
    await waitFor(() => expect(service.updateItem).toHaveBeenLastCalledWith('31', '101', '202', { completed: false, version: 5 }));
    expect(screen.getByRole('checkbox', { name: '标记完成：更新发布说明' })).toBeTruthy();
  });

  it('任务编辑者可添加清单和检查项、改名、上下移动并确认删除', async () => {
    const user = userEvent.setup();
    const service = checklistService();
    const { onChanged } = renderPanel(service);
    expect(await screen.findByText('发布前检查')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '添加清单' }));
    const newListInput = screen.getByLabelText('新检查清单名称');
    await user.type(newListInput, '安全复核');
    await user.click(screen.getByRole('button', { name: '创建清单' }));
    await waitFor(() => expect(service.create).toHaveBeenCalledWith('31', { title: '安全复核' }));
    expect(screen.getByText('安全复核')).toBeTruthy();
    expect(screen.getByText('已添加检查清单“安全复核”。')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '重命名检查清单：发布前检查' }));
    const renameInput = screen.getByLabelText('检查清单名称');
    await user.clear(renameInput);
    await user.type(renameInput, '上线检查');
    await user.click(screen.getByRole('button', { name: '保存检查清单名称' }));
    await waitFor(() => expect(service.update).toHaveBeenCalledWith('31', '101', { title: '上线检查', version: 4 }));
    expect(await screen.findByText('上线检查')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '删除检查清单：安全复核' }));
    const dialog = screen.getByRole('dialog', { name: '删除检查清单' });
    expect(within(dialog).getByText(/确定删除检查清单“安全复核”吗/)).toBeTruthy();
    expect(service.remove).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('dialog', { name: '删除检查清单' })).toBeNull();
    expect(service.remove).not.toHaveBeenCalled();

    await user.click(screen.getByRole('button', { name: '删除检查清单：安全复核' }));
    await user.click(screen.getByRole('button', { name: '确认删除清单' }));
    await waitFor(() => expect(service.remove).toHaveBeenCalledWith('31', '102', { version: 1 }));
    expect(screen.queryByText('安全复核', { selector: 'h5' })).toBeNull();
    expect(onChanged).toHaveBeenCalled();
  });

  it('维护检查项时携带清单版本而非检查项版本，添加、改标题、排序和删除均在确认后提交', async () => {
    const user = userEvent.setup();
    const service = checklistService();
    renderPanel(service);
    expect(await screen.findByText('运行回归测试')).toBeTruthy();

    const addInput = screen.getByLabelText('在“发布前检查”中填写新检查项');
    await user.type(addInput, '补充截图');
    await user.click(screen.getByRole('button', { name: '向“发布前检查”添加检查项' }));
    await waitFor(() => expect(service.addItem).toHaveBeenCalledWith('31', '101', { title: '补充截图', version: 4 }));
    expect(await screen.findByText('补充截图')).toBeTruthy();
    expect((addInput as HTMLInputElement).value).toBe('');

    await user.click(screen.getByRole('button', { name: '下移检查项：运行回归测试' }));
    await waitFor(() => expect(service.reorder).toHaveBeenCalledWith('31', '101', { item_ids: ['202', '201', '203'], version: 5 }));
    const list = screen.getByRole('list', { name: '“发布前检查”检查项' });
    await waitFor(() => expect(within(list).getAllByRole('listitem').map(item => item.textContent)).toEqual([
      expect.stringContaining('更新发布说明'), expect.stringContaining('运行回归测试'), expect.stringContaining('补充截图'),
    ]));
    expect(screen.getByRole('button', { name: '上移检查项：运行回归测试' })).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '编辑检查项：补充截图' }));
    const editInput = screen.getByLabelText('编辑检查项：补充截图');
    await user.clear(editInput);
    await user.type(editInput, '补充发布截图');
    await user.click(screen.getByRole('button', { name: '保存检查项' }));
    await waitFor(() => expect(service.updateItem).toHaveBeenCalledWith('31', '101', '203', { title: '补充发布截图', version: 6 }));
    expect(await screen.findByText('补充发布截图')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '删除检查项：更新发布说明' }));
    const dialog = screen.getByRole('dialog', { name: '删除检查项' });
    expect(within(dialog).getByText(/确定删除检查清单“发布前检查”中的检查项“更新发布说明”吗/)).toBeTruthy();
    expect(within(dialog).getByText('删除后无法恢复，任务历史会保留名称记录。')).toBeTruthy();
    expect(service.removeItem).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: '确认删除检查项' }));
    await waitFor(() => expect(service.removeItem).toHaveBeenCalledWith('31', '101', '202', { version: 7 }));
    expect(screen.queryByText('更新发布说明')).toBeNull();
    expect(screen.getByText('运行回归测试')).toBeTruthy();
    expect(screen.getByText('补充发布截图')).toBeTruthy();
  });

  it('归档项目与已完成、已取消任务只读，并给出原因', async () => {
    const archivedService = checklistService();
    const archived = renderPanel(archivedService, { project_archived: true });
    expect(await screen.findByText('运行回归测试')).toBeTruthy();
    expect((screen.getByRole('checkbox', { name: '标记完成：更新发布说明' }) as HTMLInputElement).disabled).toBe(true);
    expect(screen.queryByRole('button', { name: '添加清单' })).toBeNull();
    expect(screen.queryByRole('button', { name: /编辑检查项/ })).toBeNull();
    expect(screen.getByText('项目已归档，检查清单仅供查看。')).toBeTruthy();
    archived.view.unmount();

    for (const status of ['completed', 'cancelled'] as const) {
      const terminalService = checklistService();
      const view = renderPanel(terminalService, { status, can_submit: false, can_edit: true });
      expect(await screen.findByText('运行回归测试')).toBeTruthy();
      expect((screen.getByRole('checkbox', { name: '标记完成：更新发布说明' }) as HTMLInputElement).disabled).toBe(true);
      expect(screen.queryByRole('button', { name: '添加清单' })).toBeNull();
      expect(screen.queryByRole('button', { name: '删除检查清单：发布前检查' })).toBeNull();
      expect(screen.getByText('已完成或已取消的任务需先重新打开，才能修改检查清单。')).toBeTruthy();
      view.view.unmount();
    }
  });

  it('并发冲突保留当前勾选状态并提示重新加载', async () => {
    const user = userEvent.setup();
    const service = checklistService();
    service.updateItem.mockRejectedValueOnce(new ApiError('检查清单已被其他人更新，请刷新后重试。', 409, 'checklist_conflict'));
    renderPanel(service);
    expect(await screen.findByText('更新发布说明')).toBeTruthy();
    const checkbox = screen.getByRole('checkbox', { name: '标记完成：更新发布说明' }) as HTMLInputElement;
    await user.click(checkbox);
    expect(await screen.findByText('检查清单已被其他成员修改，请重新加载后再试。')).toBeTruthy();
    expect(checkbox.checked).toBe(false);
    expect(screen.getByRole('button', { name: '刷新清单' })).toBeTruthy();
  });

  it('提交验收前提示未完成检查项但允许继续，取消提示不会提交', async () => {
    const user = userEvent.setup();
    const service = checklistService();
    const getTask = vi.fn(async () => ({ ...editableTask }));
    const submitTask = vi.fn(async () => ({ ...editableTask, status: 'pending_acceptance' as const, version: 7, can_submit: false, can_transfer: false }));
    const api = {
      getTask, submitTask, listTaskChecklists: service.list,
      listTaskHistory: vi.fn(async (): Promise<TaskHistoryPage> => ({ items: [], total: 0, page: 1, page_size: 20 })),
      listTaskComments: vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 })),
      getImagePolicy: vi.fn(async () => ({ max_bytes: 1024, max_per_upload: 10, max_per_task: 50, max_per_comment: 10, allowed_types: ['image/png'] })),
    } as unknown as TasksApi;
    render(<TaskDetailView api={api} taskId="31" currentUserId={bob.id} onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('更新发布说明')).toBeTruthy();
    const submitButton = screen.getByRole('button', { name: '提交验收' });
    await waitFor(() => expect((submitButton as HTMLButtonElement).disabled).toBe(false));
    await user.click(submitButton);
    const dialog = await screen.findByRole('dialog', { name: '仍有未完成检查项' });
    expect(within(dialog).getByText('当前还有 1 项检查项未完成（共 2 项，已完成 1 项）。')).toBeTruthy();
    expect(within(dialog).getByText(/未完成检查项不会阻止提交验收/)).toBeTruthy();
    expect(submitTask).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole('button', { name: '返回检查' }));
    expect(screen.queryByRole('dialog', { name: '仍有未完成检查项' })).toBeNull();
    expect(submitTask).not.toHaveBeenCalled();

    await user.click(screen.getByRole('button', { name: '提交验收' }));
    await user.click(await screen.findByRole('button', { name: '仍然提交验收' }));
    await waitFor(() => expect(submitTask).toHaveBeenCalledWith('31', { version: 6 }));
    expect(await screen.findByText('任务已提交验收，等待创建人或管理员确认。')).toBeTruthy();
  });
});

describe('检查清单历史摘要', () => {
  it('展示清单和检查项的添加、改名、勾选、排序、删除及提交时未完成数量', () => {
    expect(describeTaskHistory({ action: 'checklist.created', details: { title: '发布检查' } }).text).toBe('添加了检查清单“发布检查”');
    expect(describeTaskHistory({ action: 'checklist.updated', details: { changes: { title: { from: '发布前检查', to: '发布检查' } } } }).text).toBe('将检查清单“发布前检查”重命名为“发布检查”');
    expect(describeTaskHistory({ action: 'checklist.deleted', details: { title: '回归检查', item_count: 3 } }).text).toBe('删除了检查清单“回归检查”及其中的 3 个检查项');
    expect(describeTaskHistory({ action: 'checklist.item_added', details: { checklist_title: '发布检查', title: '代码审查' } }).text).toBe('在“发布检查”中添加了检查项“代码审查”');
    expect(describeTaskHistory({ action: 'checklist.item_updated', details: { checklist_title: '发布检查', title: '代码审查', changes: { completed: { from: false, to: true } } } }).text).toContain('代码审查');
    expect(describeTaskHistory({ action: 'checklist.item_updated', details: { checklist_title: '发布检查', title: '代码审查', changes: { completed: { from: true, to: false } } } }).text).toContain('取消勾选');
    expect(describeTaskHistory({ action: 'checklist.item_updated', details: { checklist_title: '发布检查', title: '旧项', changes: { title: { from: '旧项', to: '新项' } } } }).text).toBe('将“发布检查”中的检查项“旧项”重命名为“新项”');
    expect(describeTaskHistory({ action: 'checklist.item_deleted', details: { checklist_title: '发布检查', title: '代码审查' } }).text).toBe('在“发布检查”中删除了检查项“代码审查”');
    expect(describeTaskHistory({ action: 'checklist.items_reordered', details: { checklist_title: '发布检查', titles: ['甲', '乙'] } }).text).toBe('调整了“发布检查”中的检查项顺序');
    expect(describeTaskHistory({ action: 'task.submitted', details: { unfinished_checklist_items: 2 } }).text).toBe('提交了验收（提交时还有 2 项检查项未完成）');
    expect(describeTaskHistory({ action: 'task.submitted', details: { unfinished_checklist_items: 0 } }).text).toBe('提交了验收');
  });
});
