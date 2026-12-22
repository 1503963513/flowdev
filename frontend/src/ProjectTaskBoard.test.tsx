// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Task, TaskChecklist, TaskListParams, TaskPage, TasksApi, TaskUser } from './api';
import ProjectTasks from './ProjectTasks';
import { boardDropIntent, boardMenuActions, boardStatusesForFilter } from './taskBoardModel';

const admin: TaskUser = { id: '1', username: 'admin', display_name: '管理员', active: true };
const bob: TaskUser = { id: '8', username: 'bob', display_name: '李四', active: true };

function makeTask(status: Task['status'], overrides: Partial<Task> = {}): Task {
  return {
    id: `task-${status}`, number: 'FD-000031', project_id: '7', project_name: '支付平台', project_archived: false,
    title: '任务标题', description: '说明', priority: 'normal', status, due_at: null, creator: admin, assignee: bob,
    version: 5, overdue: false, can_edit: false, can_assign: false, can_claim: false, can_start: false,
    can_submit: false, can_transfer: false, can_accept: false, can_reject: false, can_cancel: false,
    can_reopen: false, images: [], created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z', ...overrides,
  };
}

function makeChecklist(items: Array<{ title: string; completed: boolean }>): TaskChecklist {
  return {
    id: 'checklist-1', task_id: 'task-in_progress', title: '发布检查', position: 1, version: 5,
    items: items.map((item, index) => ({
      id: `item-${index + 1}`, checklist_id: 'checklist-1', title: item.title, position: index + 1,
      completed: item.completed, version: index + 1, operated_by: bob, operated_at: '2026-12-17T08:30:00Z',
    })),
  };
}

function page(items: Task[], total = items.length, currentPage = 1, pageSize = 20): TaskPage {
  return { items, total, page: currentPage, page_size: pageSize };
}

function makeApi(overrides: Partial<TasksApi> = {}): TasksApi {
  return {
    listProjectTasks: vi.fn(async () => page([])), listMyTasks: vi.fn(async () => page([])),
    createTask: vi.fn(async () => makeTask('pending')), getTask: vi.fn(async () => makeTask('pending')),
    updateTask: vi.fn(async () => makeTask('pending')), assignTask: vi.fn(async () => makeTask('pending')),
    claimTask: vi.fn(async () => makeTask('pending')), startTask: vi.fn(async () => makeTask('in_progress')),
    submitTask: vi.fn(async () => makeTask('pending_acceptance')), transferTask: vi.fn(async () => makeTask('pending')),
    acceptTask: vi.fn(async () => makeTask('completed')), rejectTask: vi.fn(async () => makeTask('in_progress')),
    cancelTask: vi.fn(async () => makeTask('cancelled')), reopenTask: vi.fn(async () => makeTask('pending')),
    listTaskHistory: vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 })),
    listTaskComments: vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 })),
    createTaskComment: vi.fn(async () => { throw new Error('unexpected'); }), updateTaskComment: vi.fn(async () => { throw new Error('unexpected'); }),
    deleteTaskComment: vi.fn(async () => { throw new Error('unexpected'); }), listAssignableMembers: vi.fn(async () => [admin, bob]),
    getImagePolicy: vi.fn(async () => ({ max_bytes: 20 * 1024 * 1024, max_per_upload: 10, max_per_task: 50, max_per_comment: 10, allowed_types: ['image/png'] })),
    uploadTaskImage: vi.fn(async () => { throw new Error('unexpected'); }), getTaskImageBlob: vi.fn(async () => new Blob()), deleteTaskImage: vi.fn(async () => undefined),
    ...overrides,
  };
}

function renderBoard(api: TasksApi, projectArchived = false, onChanged = vi.fn()) {
  render(<ProjectTasks api={api} projectId="7" projectArchived={projectArchived} currentUserId="1" onSessionExpired={() => undefined} onChanged={onChanged} />);
  return onChanged;
}

async function switchToBoard(user: ReturnType<typeof userEvent.setup>) {
  const button = await screen.findByRole('button', { name: '看板' });
  await user.click(button);
  expect(button.getAttribute('aria-pressed')).toBe('true');
}

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe('项目任务看板', () => {
  it('跨列子任务只嵌入一次，保留独立操作，单独筛选子任务时恢复独立卡片', async () => {
    const user = userEvent.setup();
    const parent = makeTask('pending', { id: 'parent', title: '准备发布' });
    const child = makeTask('in_progress', { number: 'FD-000032', title: '核对配置', parent, can_submit: true });
    const api = makeApi({ listProjectTasks: vi.fn(async (_: string, params: TaskListParams = {}) =>
      page([parent, child].filter(item => item.status === params.status))) });
    renderBoard(api);
    await switchToBoard(user);
    const children = await screen.findByRole('group', { name: 'FD-000031 的子任务' });
    expect(within(children).getByText('核对配置')).toBeTruthy();
    expect(screen.getAllByText('核对配置')).toHaveLength(1);
    expect(within(children).getByRole('button', { name: '拖动任务 FD-000032 更换状态' })).toBeTruthy();
    await user.click(within(children).getByRole('button', { name: '任务 FD-000032 快捷操作' }));
    expect(screen.getByRole('menuitem', { name: '提交验收' })).toBeTruthy();
    await user.keyboard('{Escape}');
    await user.selectOptions(screen.getByLabelText('按任务状态筛选'), 'in_progress');
    expect(await screen.findByText('父任务 FD-000031')).toBeTruthy();
    expect(screen.getByRole('button', { name: '打开任务 FD-000032：核对配置' })).toBeTruthy();
    expect(screen.queryByText('准备发布')).toBeNull();
  });

  it('默认按四个状态分别加载并按截止时间排序；支持全部状态、已取消列和列内加载更多', async () => {
    const user = userEvent.setup();
    const pending = makeTask('pending', { id: 'p1', number: 'FD-000101', title: '待处理任务 1', due_at: '2026-12-20T08:00:00Z', priority: 'high' });
    const pendingNext = makeTask('pending', { id: 'p2', number: 'FD-000102', title: '待处理任务 2' });
    const progress = makeTask('in_progress', { id: 'i1', number: 'FD-000103', title: '正在处理的任务' });
    const review = makeTask('pending_acceptance', { id: 'r1', number: 'FD-000104', title: '等待验收的任务' });
    const done = makeTask('completed', { id: 'd1', number: 'FD-000105', title: '已经完成的任务' });
    const cancelled = makeTask('cancelled', { id: 'c1', number: 'FD-000106', title: '已经取消的任务' });
    const listProjectTasks = vi.fn(async (_projectId: string, params: { status?: string; page?: number } = {}) => {
      if (params.status === 'pending') return params.page === 2 ? page([pendingNext], 3, 2) : page([pending], 3, 1);
      if (params.status === 'in_progress') return page([progress]);
      if (params.status === 'pending_acceptance') return page([review]);
      if (params.status === 'completed') return page([done]);
      if (params.status === 'cancelled') return page([cancelled]);
      return page([]);
    });
    renderBoard(makeApi({ listProjectTasks }));
    await switchToBoard(user);
    expect(await screen.findByText('待处理任务 1')).toBeTruthy();
    await screen.findByText('正在处理的任务');
    await screen.findByText('等待验收的任务');
    await screen.findByText('已经完成的任务');
    const pendingColumn = screen.getByRole('heading', { name: '待处理' }).closest('section')!;
    const progressColumn = screen.getByRole('heading', { name: '处理中' }).closest('section')!;
    expect(within(pendingColumn).getByLabelText('待处理任务数量').textContent).toBe('3');
    expect(within(progressColumn).getByLabelText('处理中任务数量').textContent).toBe('1');
    for (const status of ['pending', 'in_progress', 'pending_acceptance', 'completed']) {
      expect(listProjectTasks).toHaveBeenCalledWith('7', expect.objectContaining({ status, sort: 'due_asc', page: 1, pageSize: 20 }));
    }
    expect(listProjectTasks).not.toHaveBeenCalledWith('7', expect.objectContaining({ status: 'cancelled' }));
    expect(screen.queryByRole('heading', { name: '已取消' })).toBeNull();
    expect(within(pendingColumn).getByText('高')).toBeTruthy();
    expect(within(pendingColumn).getByText('李四')).toBeTruthy();

    await user.click(within(pendingColumn).getByRole('button', { name: '加载更多（还有 2 项）' }));
    expect(await within(pendingColumn).findByText('待处理任务 2')).toBeTruthy();
    expect(listProjectTasks).toHaveBeenCalledWith('7', expect.objectContaining({ status: 'pending', page: 2, pageSize: 20 }));

    await user.selectOptions(screen.getByLabelText('按任务状态筛选'), 'all');
    expect(await screen.findByText('已经取消的任务')).toBeTruthy();
    expect(screen.getByRole('heading', { name: '已取消' })).toBeTruthy();
    for (const status of ['pending', 'in_progress', 'pending_acceptance', 'completed', 'cancelled']) {
      expect(listProjectTasks).toHaveBeenCalledWith('7', expect.objectContaining({ status, sort: 'due_asc' }));
    }
    await user.selectOptions(screen.getByLabelText('按任务状态筛选'), 'cancelled');
    expect(await screen.findByText('已经取消的任务')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('heading', { name: '处理中' })).toBeNull());
  });

  it('搜索、负责人、优先级与排序筛选会应用到每个状态列', async () => {
    const user = userEvent.setup();
    const listProjectTasks = vi.fn(async (_projectId: string, _params: TaskListParams = {}) => page([]));
    renderBoard(makeApi({ listProjectTasks }));
    await switchToBoard(user);
    await waitFor(() => expect(listProjectTasks).toHaveBeenCalledWith('7', expect.objectContaining({ status: 'completed', pageSize: 20 })));
    expect(listProjectTasks.mock.calls.filter(call => (call[1] as { pageSize?: number }).pageSize === 20)).toHaveLength(4);
    await user.selectOptions(screen.getByLabelText('按负责人筛选'), '8');
    await user.selectOptions(screen.getByLabelText('按优先级筛选'), 'urgent');
    await user.click(screen.getByRole('button', { name: '筛选' }));
    await user.selectOptions(screen.getByLabelText('任务排序'), 'updated_desc');
    await waitFor(() => expect(listProjectTasks).toHaveBeenLastCalledWith('7', expect.objectContaining({ status: 'completed', assignee_id: '8', priority: 'urgent', sort: 'updated_desc' })));
    const search = screen.getByPlaceholderText('搜索任务标题或编号');
    await user.type(search, '登录');
    await waitFor(() => expect(listProjectTasks).toHaveBeenLastCalledWith('7', expect.objectContaining({ status: 'completed', query: '登录' })), { timeout: 1500 });
    expect(listProjectTasks.mock.calls.some(call => (call[1] as { status?: string }).status === 'completed')).toBe(true);
  });

  it('通过卡片操作菜单开始处理、认领和验收，携带版本并刷新看板', async () => {
    const user = userEvent.setup();
    let pending = makeTask('pending', { id: 'p1', number: 'FD-000101', title: '开始处理我', can_start: true, can_claim: true, can_cancel: true });
    let review = makeTask('pending_acceptance', { id: 'r1', number: 'FD-000104', title: '验收我', can_accept: true, can_reject: true });
    const api = makeApi({
      listProjectTasks: vi.fn(async (_projectId: string, params: { status?: string } = {}) => {
        if (params.status === 'pending') return page([pending]);
        if (params.status === 'pending_acceptance') return page([review]);
        return page([]);
      }),
      startTask: vi.fn(async () => { pending = { ...pending, status: 'in_progress', can_start: false }; return pending; }),
      claimTask: vi.fn(async () => { pending = { ...pending, can_claim: false }; return pending; }),
      acceptTask: vi.fn(async () => { review = { ...review, status: 'completed', can_accept: false, can_reject: false }; return review; }),
    });
    const onChanged = renderBoard(api);
    await switchToBoard(user);
    expect(await screen.findByText('开始处理我')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '任务 FD-000101 快捷操作' }));
    const menu = screen.getByRole('menu', { name: '任务 FD-000101 快捷操作' });
    expect(within(menu).getByRole('menuitem', { name: '认领任务' })).toBeTruthy();
    await user.click(within(menu).getByRole('menuitem', { name: '开始处理' }));
    await waitFor(() => expect(api.startTask).toHaveBeenCalledWith('p1', { version: 5 }));
    expect(await screen.findByText('任务 FD-000101 已开始处理。')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());
    expect(onChanged).toHaveBeenCalled();

    const pendingColumn = screen.getByRole('heading', { name: '待处理' }).closest('section')!;
    expect(await within(pendingColumn).findByRole('button', { name: '任务 FD-000101 快捷操作' })).toBeTruthy();
    await user.click(within(pendingColumn).getByRole('button', { name: '任务 FD-000101 快捷操作' }));
    await user.click(within(screen.getByRole('menu')).getByRole('menuitem', { name: '认领任务' }));
    await waitFor(() => expect(api.claimTask).toHaveBeenCalledWith('p1', { version: 5 }));

    await user.click(screen.getByRole('button', { name: '任务 FD-000104 快捷操作' }));
    await user.click(within(screen.getByRole('menu')).getByRole('menuitem', { name: '验收通过…' }));
    const dialog = screen.getByRole('dialog', { name: '验收通过 FD-000104' });
    await user.type(within(dialog).getByLabelText('验收说明（可选）'), '结果符合预期');
    await user.click(within(dialog).getByRole('button', { name: '确认验收通过' }));
    await waitFor(() => expect(api.acceptTask).toHaveBeenCalledWith('r1', { note: '结果符合预期', version: 5 }));
    expect(await screen.findByText('任务 FD-000104 已验收通过。')).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('看板菜单提交验收前读取最新清单并提示未完成项，允许返回检查或仍然提交', async () => {
    const user = userEvent.setup();
    const working = makeTask('in_progress', { id: 'work-1', number: 'FD-000109', title: '准备提交验收', can_submit: true });
    const listTaskChecklists = vi.fn(async () => [makeChecklist([
      { title: '自测通过', completed: true },
      { title: '补充发布说明', completed: false },
    ])]);
    const submitTask = vi.fn(async () => ({ ...working, status: 'pending_acceptance' as const, can_submit: false, version: 6 }));
    const api = makeApi({
      listProjectTasks: vi.fn(async (_projectId: string, params: { status?: string } = {}) => params.status === 'in_progress' ? page([working]) : page([])),
      listTaskChecklists, submitTask,
    });
    renderBoard(api);
    await switchToBoard(user);
    expect(await screen.findByText('准备提交验收')).toBeTruthy();

    const openSubmit = async () => {
      await user.click(screen.getByRole('button', { name: '任务 FD-000109 快捷操作' }));
      await user.click(within(screen.getByRole('menu')).getByRole('menuitem', { name: '提交验收' }));
    };

    await openSubmit();
    let dialog = await screen.findByRole('dialog', { name: '仍有未完成检查项' });
    expect(within(dialog).getByText('任务 FD-000109 还有 1 项检查项未完成（共 2 项，已完成 1 项）。')).toBeTruthy();
    expect(within(dialog).getByText(/未完成检查项不会阻止提交验收/)).toBeTruthy();
    expect(listTaskChecklists).toHaveBeenCalledWith('work-1');
    expect(submitTask).not.toHaveBeenCalled();

    await user.click(within(dialog).getByRole('button', { name: '返回检查' }));
    expect(screen.queryByRole('dialog', { name: '仍有未完成检查项' })).toBeNull();
    expect(submitTask).not.toHaveBeenCalled();

    await openSubmit();
    dialog = await screen.findByRole('dialog', { name: '仍有未完成检查项' });
    await user.click(within(dialog).getByRole('button', { name: '仍然提交验收' }));
    await waitFor(() => expect(submitTask).toHaveBeenCalledWith('work-1', { version: 5 }));
    expect(await screen.findByText('任务 FD-000109 已提交验收，等待创建人或管理员确认。')).toBeTruthy();
    expect(listTaskChecklists).toHaveBeenCalledTimes(2);
  });

  it('看板提交验收在清单全部完成时直接提交，读取失败时提示重试', async () => {
    const user = userEvent.setup();
    const working = makeTask('in_progress', { id: 'work-complete', number: 'FD-000110', title: '清单已全部完成', can_submit: true });
    const submitTask = vi.fn(async () => ({ ...working, status: 'pending_acceptance' as const, can_submit: false, version: 6 }));
    const listTaskChecklists = vi.fn(async () => [makeChecklist([
      { title: '自测通过', completed: true },
      { title: '更新文档', completed: true },
    ])]);
    const api = makeApi({
      listProjectTasks: vi.fn(async (_projectId: string, params: { status?: string } = {}) => params.status === 'in_progress' ? page([working]) : page([])),
      listTaskChecklists, submitTask,
    });
    renderBoard(api);
    await switchToBoard(user);
    await screen.findByText('清单已全部完成');
    await user.click(screen.getByRole('button', { name: '任务 FD-000110 快捷操作' }));
    await user.click(within(screen.getByRole('menu')).getByRole('menuitem', { name: '提交验收' }));
    await waitFor(() => expect(submitTask).toHaveBeenCalledWith('work-complete', { version: 5 }));
    expect(screen.queryByRole('dialog', { name: '仍有未完成检查项' })).toBeNull();
    cleanup();

    const retrySubmit = vi.fn(async () => ({ ...working, status: 'pending_acceptance' as const, can_submit: false, version: 6 }));
    renderBoard(makeApi({
      listProjectTasks: vi.fn(async (_projectId: string, params: { status?: string } = {}) => params.status === 'in_progress' ? page([working]) : page([])),
      listTaskChecklists: vi.fn(async () => { throw new Error('checklist read failed'); }), submitTask: retrySubmit,
    }));
    await switchToBoard(userEvent.setup());
    await screen.findByText('清单已全部完成');
    await user.click(screen.getByRole('button', { name: '任务 FD-000110 快捷操作' }));
    await user.click(within(screen.getByRole('menu')).getByRole('menuitem', { name: '提交验收' }));
    await screen.findByText('无法检查清单状态，请重试提交验收。');
    expect(retrySubmit).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog', { name: '仍有未完成检查项' })).toBeNull();
  });

  it('验收退回必须填写原因；重新打开可调整截止时间', async () => {
    const user = userEvent.setup();
    const review = makeTask('pending_acceptance', { id: 'r1', number: 'FD-000104', title: '需要退回', can_reject: true });
    const done = makeTask('completed', { id: 'd1', number: 'FD-000105', title: '需要重开', can_reopen: true, due_at: '2026-12-20T08:00:00Z' });
    const api = makeApi({ listProjectTasks: vi.fn(async (_p: string, params: { status?: string } = {}) => params.status === 'pending_acceptance' ? page([review]) : params.status === 'completed' ? page([done]) : page([])) });
    renderBoard(api);
    await switchToBoard(user);
    await screen.findByText('需要退回');
    await user.click(screen.getByRole('button', { name: '任务 FD-000104 快捷操作' }));
    await user.click(within(screen.getByRole('menu')).getByRole('menuitem', { name: '验收退回…' }));
    const rejectDialog = screen.getByRole('dialog', { name: '验收退回 FD-000104' });
    await user.click(within(rejectDialog).getByRole('button', { name: '确认退回' }));
    expect(within(rejectDialog).getByRole('alert').textContent).toBe('请填写退回原因。');
    expect(api.rejectTask).not.toHaveBeenCalled();
    await user.type(within(rejectDialog).getByLabelText('退回原因'), '边界情况未覆盖');
    await user.click(within(rejectDialog).getByRole('button', { name: '确认退回' }));
    await waitFor(() => expect(api.rejectTask).toHaveBeenCalledWith('r1', { reason: '边界情况未覆盖', version: 5 }));

    await user.click(screen.getByRole('button', { name: '任务 FD-000105 快捷操作' }));
    await user.click(within(screen.getByRole('menu')).getByRole('menuitem', { name: '重新打开…' }));
    const reopenDialog = screen.getByRole('dialog', { name: '重新打开 FD-000105' });
    const due = within(reopenDialog).getByLabelText('截止时间（可选）');
    await user.clear(due);
    await user.click(within(reopenDialog).getByRole('button', { name: '确认重新打开' }));
    await waitFor(() => expect(api.reopenTask).toHaveBeenCalledWith('d1', { note: '', version: 5, due_at: null }));
  });

  it('打开卡片后返回保留看板模式和筛选条件；归档后卡片只读且不显示快捷操作', async () => {
    const user = userEvent.setup();
    const pending = makeTask('pending', { id: 'p1', number: 'FD-000101', title: '可查看的任务', can_start: true });
    const api = makeApi({
      listProjectTasks: vi.fn(async (_p: string, params: { status?: string } = {}) => params.status === 'pending' ? page([pending]) : page([])),
      getTask: vi.fn(async () => pending),
    });
    renderBoard(api);
    await switchToBoard(user);
    await user.selectOptions(screen.getByLabelText('按优先级筛选'), 'high');
    expect(await screen.findByText('可查看的任务')).toBeTruthy();
    await waitFor(() => expect(api.listProjectTasks).toHaveBeenLastCalledWith('7', expect.objectContaining({ priority: 'high' })));
    await user.click(screen.getByRole('button', { name: '打开任务 FD-000101：可查看的任务' }));
    expect(await screen.findByRole('heading', { name: '可查看的任务' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '返回项目任务' }));
    expect(await screen.findByRole('button', { name: '看板' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '看板' }).getAttribute('aria-pressed')).toBe('true');
    expect((screen.getByLabelText('按优先级筛选') as HTMLSelectElement).value).toBe('high');
    expect(await screen.findByText('可查看的任务')).toBeTruthy();
    cleanup();

    renderBoard(makeApi({ listProjectTasks: vi.fn(async (_p: string, params: { status?: string } = {}) => params.status === 'pending' ? page([{ ...pending, project_archived: true, can_start: false }]) : page([])) }), true);
    const archiveUser = userEvent.setup();
    await switchToBoard(archiveUser);
    expect(await screen.findByText('可查看的任务')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /拖动任务/ })).toBeNull();
    expect(screen.queryByRole('button', { name: /快捷操作/ })).toBeNull();
    expect(screen.getByText('归档项目仅供查看，卡片不能移动。')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /新建任务/ })).toBeNull();
  });
});

describe('看板状态流转模型', () => {
  it('区分直接流转、弹窗确认、无权限和同列不动，不绕过现有能力标记', () => {
    expect(boardStatusesForFilter('')).toEqual(['pending', 'in_progress', 'pending_acceptance', 'completed']);
    expect(boardStatusesForFilter('all')).toHaveLength(5);
    expect(boardStatusesForFilter('cancelled')).toEqual(['cancelled']);
    const assignedPending = makeTask('pending', { can_start: true });
    expect(boardDropIntent(assignedPending, 'in_progress', false)).toEqual({ kind: 'direct', action: 'start' });
    expect(boardDropIntent(makeTask('pending', { can_claim: true }), 'in_progress', false)).toMatchObject({ kind: 'invalid', reason: expect.stringContaining('先认领') });
    expect(boardDropIntent(makeTask('pending'), 'in_progress', false)).toMatchObject({ kind: 'invalid' });
    expect(boardDropIntent(makeTask('in_progress', { can_submit: true }), 'pending_acceptance', false)).toEqual({ kind: 'direct', action: 'submit' });
    expect(boardDropIntent(makeTask('in_progress'), 'completed', false)).toMatchObject({ kind: 'invalid', reason: expect.stringContaining('提交验收') });
    expect(boardDropIntent(makeTask('pending_acceptance', { can_accept: true }), 'completed', false)).toEqual({ kind: 'dialog', mode: 'accept' });
    expect(boardDropIntent(makeTask('pending_acceptance'), 'completed', false)).toMatchObject({ kind: 'invalid', reason: expect.stringContaining('创建人') });
    expect(boardDropIntent(makeTask('pending_acceptance', { can_reject: true }), 'in_progress', false)).toEqual({ kind: 'dialog', mode: 'reject' });
    expect(boardDropIntent(makeTask('completed', { can_reopen: true }), 'pending', false)).toEqual({ kind: 'dialog', mode: 'reopen' });
    expect(boardDropIntent(makeTask('cancelled'), 'pending', false)).toMatchObject({ kind: 'invalid', reason: expect.stringContaining('重新打开') });
    expect(boardDropIntent(makeTask('pending', { can_cancel: true }), 'cancelled', false)).toEqual({ kind: 'dialog', mode: 'cancel' });
    expect(boardDropIntent(makeTask('pending', { project_archived: true, can_start: true }), 'in_progress', false)).toMatchObject({ kind: 'invalid', reason: expect.stringContaining('归档') });
    expect(boardDropIntent(assignedPending, 'in_progress', true)).toMatchObject({ kind: 'invalid', reason: expect.stringContaining('归档') });
    expect(boardDropIntent(assignedPending, 'pending', false)).toEqual({ kind: 'noop' });
    expect(boardMenuActions(makeTask('pending', { can_start: true, can_cancel: true }))).toEqual([{ kind: 'direct', action: 'start' }, { kind: 'dialog', mode: 'cancel' }]);
    expect(boardMenuActions(makeTask('pending', { project_archived: true, can_start: true }))).toEqual([]);
  });
});
