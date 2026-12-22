// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError, CreateSubtaskInput, Task, TaskLabel, TaskPage, TasksApi, TaskUser } from './api';
import ProjectTasks from './ProjectTasks';
import MyTasks from './MyTasks';
import TaskDetailView from './TaskDetail';
import TaskTable from './TaskTable';
import { toDateTimeLocal } from './taskPresentation';
import { boardDropIntent } from './taskBoardModel';

const admin: TaskUser = { id: '1', username: 'admin', display_name: '管理员', active: true };
const bob: TaskUser = { id: '8', username: 'bob', display_name: '李四', active: true };
const carol: TaskUser = { id: '9', username: 'carol', display_name: '王五', active: true };
const parentRef = { id: '31', number: 'FD-000031', title: '发布客户端', status: 'in_progress' as const };
const category = { id: 'c1', name: '发布工作', project_id: '7', task_count: 1 };
const parentLabel: TaskLabel = { id: 'l1', name: '优先处理' };
const otherLabel: TaskLabel = { id: 'l2', name: '需要回归' };

const parentTask: Task = {
  id: '31', number: 'FD-000031', project_id: '7', project_name: '支付平台', project_archived: false,
  title: '发布客户端', description: '按计划完成发布。', priority: 'urgent', status: 'in_progress', due_at: '2026-12-28T04:00:00Z',
  creator: admin, assignee: bob, category, labels: [parentLabel], parent: null, can_create_subtask: true,
  version: 5, overdue: false, can_edit: true, can_assign: false, can_claim: false, can_start: false,
  can_submit: true, can_transfer: true, can_accept: false, can_reject: false, can_cancel: true, can_reopen: false,
  images: [], created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z',
};

function child(overrides: Partial<Task>): Task {
  return {
    ...parentTask, id: '32', number: 'FD-000032', title: '补充安装包验证', description: '', priority: 'normal', status: 'pending',
    due_at: null, parent: parentRef, can_create_subtask: false, can_edit: true, can_assign: true, can_submit: false,
    can_cancel: true, can_transfer: false, can_reopen: false, version: 1, category: null, labels: [], ...overrides,
  };
}

const emptyPage = (): TaskPage => ({ items: [], total: 0, page: 1, page_size: 20 });

function makeApi(overrides: Partial<TasksApi> = {}): TasksApi {
  return {
    listProjectTasks: vi.fn(async () => emptyPage()), listMyTasks: vi.fn(async () => emptyPage()),
    createTask: vi.fn(async () => child({})), getTask: vi.fn(async () => parentTask),
    updateTask: vi.fn(async () => parentTask), assignTask: vi.fn(async () => parentTask), claimTask: vi.fn(async () => parentTask),
    startTask: vi.fn(async () => parentTask), submitTask: vi.fn(async (): Promise<Task> => ({ ...parentTask, status: 'pending_acceptance' })),
    transferTask: vi.fn(async () => parentTask), acceptTask: vi.fn(async () => parentTask), rejectTask: vi.fn(async () => parentTask),
    cancelTask: vi.fn(async (): Promise<Task> => ({ ...parentTask, status: 'cancelled' })), reopenTask: vi.fn(async () => parentTask),
    listTaskHistory: vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 })),
    listTaskComments: vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 })),
    createTaskComment: vi.fn(async () => { throw new Error('unexpected'); }),
    updateTaskComment: vi.fn(async () => { throw new Error('unexpected'); }),
    deleteTaskComment: vi.fn(async () => { throw new Error('unexpected'); }),
    listAssignableMembers: vi.fn(async () => [admin, bob, carol]),
    listTaskCategories: vi.fn(async () => [category, { id: 'c2', name: '日常事务', project_id: '7', task_count: 0 }]),
    listTaskLabels: vi.fn(async () => [parentLabel, otherLabel]),
    listTaskChecklistTemplates: vi.fn(async () => []),
    getImagePolicy: vi.fn(async () => ({ max_bytes: 20 * 1024 * 1024, max_per_upload: 10, max_per_task: 50, max_per_comment: 10, allowed_types: ['image/png'] })),
    uploadTaskImage: vi.fn(async () => { throw new Error('unexpected'); }), getTaskImageBlob: vi.fn(async () => new Blob()),
    deleteTaskImage: vi.fn(async () => undefined), listSubtasks: vi.fn(async () => []),
    createSubtask: vi.fn(async (_parentId, input: CreateSubtaskInput) => child({ ...input, priority: input.priority ?? 'normal', due_at: input.due_at ?? null, parent: parentRef, creator: bob, assignee: input.assignee_id === carol.id ? carol : null })),
    ...overrides,
  };
}

function renderDetail(api: TasksApi, taskId = '31', currentUserId = bob.id) {
  return render(<TaskDetailView api={api} taskId={taskId} currentUserId={currentUserId} onBack={vi.fn()} onSessionExpired={vi.fn()} />);
}

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe('子任务：父任务详情与独立处理', () => {
  it('显示子任务列表、状态数量与有效进度，可打开子任务并沿父任务链接返回', async () => {
    const done = child({ id: '33', number: 'FD-000033', title: '完成打包', status: 'completed', assignee: bob });
    const running = child({ id: '34', number: 'FD-000034', title: '复测安装升级', status: 'in_progress', priority: 'high', assignee: carol });
    const cancelled = child({ id: '35', number: 'FD-000035', title: '取消旧渠道发布', status: 'cancelled' });
    const getTask = vi.fn(async (taskId: string) => taskId === '34' ? running : parentTask);
    const api = makeApi({ getTask, listSubtasks: vi.fn(async () => [done, running, cancelled]) });
    renderDetail(api);

    expect(await screen.findByRole('heading', { name: '发布客户端' })).toBeTruthy();
    expect(await screen.findByText('已完成 1 / 2')).toBeTruthy();
    expect(screen.getByRole('progressbar', { name: '子任务完成进度' }).getAttribute('aria-valuenow')).toBe('50');
    expect(screen.getByText('已取消 1 项，不计入进度分母。')).toBeTruthy();
    const counts = screen.getByLabelText('各状态子任务数量');
    expect(within(counts).getByText('待处理 / 待分派 0')).toBeTruthy();
    expect(within(counts).getByText('处理中 1')).toBeTruthy();
    expect(within(counts).getByText('已完成 1')).toBeTruthy();
    expect(within(counts).getByText('已取消 1')).toBeTruthy();
    expect(screen.getByRole('button', { name: '打开子任务 FD-000034：复测安装升级' }).textContent).toContain('王五（@carol）');
    expect(screen.getByText('父任务暂不能提交验收或取消')).toBeTruthy();

    fireEvent.click(within(counts).getByRole('button', { name: '已完成 1' }));
    expect(screen.getByRole('button', { name: '打开子任务 FD-000033：完成打包' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '打开子任务 FD-000034：复测安装升级' })).toBeNull();
    fireEvent.click(within(counts).getByRole('button', { name: '全部 3' }));
    fireEvent.click(screen.getByRole('tab', { name: /检查清单/ }));
    expect(screen.getByRole('tab', { name: /检查清单/ }).getAttribute('aria-selected')).toBe('true');
    expect(screen.queryByRole('button', { name: '打开子任务 FD-000034：复测安装升级' })).toBeNull();
    expect((screen.getByRole('button', { name: '提交验收' }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(screen.getByRole('tab', { name: /子任务/ }));

    fireEvent.click(screen.getByRole('button', { name: '打开子任务 FD-000034：复测安装升级' }));
    expect(await screen.findByRole('heading', { name: '复测安装升级' })).toBeTruthy();
    expect(getTask).toHaveBeenLastCalledWith('34');
    expect(screen.queryByRole('button', { name: '添加子任务' })).toBeNull();
    const parentLink = screen.getByRole('button', { name: '父任务 FD-000031 · 发布客户端' });
    fireEvent.click(parentLink);
    expect(await screen.findByRole('heading', { name: '发布客户端' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '返回上一个任务' })).toBeTruthy();
  });

  it('子任务尚未加载完或仍在处理中时，父任务的提交验收和取消按钮不可用', async () => {
    let resolveSubtasks!: (items: Task[]) => void;
    const pendingLoad = new Promise<Task[]>(resolve => { resolveSubtasks = resolve; });
    const api = makeApi({ listSubtasks: vi.fn(() => pendingLoad) });
    renderDetail(api);

    expect(await screen.findByRole('heading', { name: '发布客户端' })).toBeTruthy();
    const submit = screen.getByRole('button', { name: '提交验收' }) as HTMLButtonElement;
    const cancel = screen.getByRole('button', { name: '取消任务' }) as HTMLButtonElement;
    expect(submit.disabled).toBe(true);
    expect(cancel.disabled).toBe(true);
    resolveSubtasks([child({ status: 'pending' })]);
    expect(await screen.findByText('父任务暂不能提交验收或取消')).toBeTruthy();
    expect(submit.disabled).toBe(true);
    expect(cancel.disabled).toBe(true);
    fireEvent.click(submit); fireEvent.click(cancel);
    expect(api.submitTask).not.toHaveBeenCalled();
    expect(api.cancelTask).not.toHaveBeenCalled();
    expect(screen.getByText(/仍有 1 项子任务未结束/)).toBeTruthy();
  });

  it('全部子任务已完成或取消后才解除父任务限制；全部取消不显示 100%', async () => {
    const noEffective = makeApi({ listSubtasks: vi.fn(async () => [child({ id: '36', status: 'cancelled' }), child({ id: '37', status: 'cancelled' })]) });
    const first = renderDetail(noEffective);
    expect(await screen.findByText('暂无有效子任务')).toBeTruthy();
    expect(screen.getByText('已取消 2 项，暂无正在跟踪的子任务。')).toBeTruthy();
    expect(screen.queryByRole('progressbar', { name: '子任务完成进度' })).toBeNull();
    expect(screen.queryByText('100%')).toBeNull();
    expect(screen.queryByText('父任务暂不能提交验收或取消')).toBeNull();
    first.unmount();

    const closed = [child({ id: '38', status: 'completed' }), child({ id: '39', status: 'cancelled' })];
    const available = makeApi({ listSubtasks: vi.fn(async () => closed) });
    renderDetail(available);
    expect(await screen.findByText('已完成 1 / 1')).toBeTruthy();
    await waitFor(() => expect((screen.getByRole('button', { name: '提交验收' }) as HTMLButtonElement).disabled).toBe(false));
    expect((screen.getByRole('button', { name: '取消任务' }) as HTMLButtonElement).disabled).toBe(false);
    expect(screen.getByRole('progressbar', { name: '子任务完成进度' }).getAttribute('aria-valuenow')).toBe('100');
  });

  it('父任务待验收或已完成时，子任务重开按钮与父任务说明同时锁定', async () => {
    const lockedChild = child({ status: 'completed', can_reopen: true, parent: { ...parentRef, status: 'pending_acceptance' } });
    const api = makeApi({ getTask: vi.fn(async () => lockedChild) });
    renderDetail(api, lockedChild.id);
    expect(await screen.findByRole('heading', { name: '补充安装包验证' })).toBeTruthy();
    expect(screen.getByText(/父任务 FD-000031 当前待验收。请先退回或重新打开父任务，才能重新打开此子任务。/)).toBeTruthy();
    const reopen = screen.getByRole('button', { name: '重新打开' }) as HTMLButtonElement;
    expect(reopen.disabled).toBe(true);
    expect(reopen.getAttribute('aria-describedby')).toBe('subtask-parent-reopen-lock');
    fireEvent.click(reopen);
    expect(api.reopenTask).not.toHaveBeenCalled();
    expect(api.listSubtasks).not.toHaveBeenCalled();
  });

  it('提交验收遇到子任务并发冲突时展示原因、刷新父任务并重新检查限制', async () => {
    let childCreated = false;
    const getTask = vi.fn(async () => childCreated ? { ...parentTask, can_submit: false, version: 6 } : parentTask);
    const listSubtasks = vi.fn(async () => childCreated ? [child({ status: 'pending' })] : []);
    const submitTask = vi.fn(async () => {
      childCreated = true;
      throw new ApiError('父任务仍有未结束的子任务', 409, 'parent_has_unfinished_subtasks');
    });
    const api = makeApi({ getTask, listSubtasks, submitTask });
    renderDetail(api);
    const submit = await screen.findByRole('button', { name: '提交验收' }) as HTMLButtonElement;
    await waitFor(() => expect(submit.disabled).toBe(false));
    fireEvent.click(submit);
    expect(await screen.findByText('父任务仍有未完成或待验收的子任务，请先完成或取消这些子任务。')).toBeTruthy();
    expect(await screen.findByText('父任务暂不能提交验收或取消')).toBeTruthy();
    await waitFor(() => expect(getTask.mock.calls.length).toBeGreaterThanOrEqual(2));
    expect(listSubtasks.mock.calls.length).toBeGreaterThanOrEqual(2);
    expect(screen.queryByRole('button', { name: '提交验收' })).toBeNull();
    expect(screen.getByRole('button', { name: '刷新任务' })).toBeTruthy();
  });
  it('不能新建子任务时隐藏入口，保留只读子任务进度', async () => {
    const parent = { ...parentTask, status: 'pending_acceptance' as const, can_create_subtask: false, can_submit: false };
    const api = makeApi({ getTask: vi.fn(async () => parent), listSubtasks: vi.fn(async () => [child({ status: 'completed' }), child({ id: '40', status: 'pending' })]) });
    renderDetail(api);
    expect(await screen.findByText('已完成 1 / 2')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '添加子任务' })).toBeNull();
  });
});

describe('子任务：创建时继承、调整与独立指派', () => {
  it('默认带入父任务字段但负责人为空，可以清除继承值并指定新负责人', async () => {
    const user = userEvent.setup();
    const api = makeApi();
    renderDetail(api);
    const add = await screen.findByRole('button', { name: '添加子任务' });
    await waitFor(() => expect((add as HTMLButtonElement).disabled).toBe(false));
    await user.click(add);
    const dialog = screen.getByRole('dialog', { name: '添加子任务' });
    expect((within(dialog).getByLabelText('子任务标题') as HTMLInputElement).value).toBe('');
    expect((within(dialog).getByLabelText('优先级') as HTMLSelectElement).value).toBe('urgent');
    expect((within(dialog).getByLabelText('负责人（可选）') as HTMLSelectElement).value).toBe('');
    const due = within(dialog).getByLabelText('截止时间（可选）') as HTMLInputElement;
    expect(due.value).toBe(toDateTimeLocal(parentTask.due_at));
    const categorySelect = within(dialog).getByLabelText('分类（可选）') as HTMLSelectElement;
    await waitFor(() => expect(categorySelect.disabled).toBe(false));
    expect(categorySelect.value).toBe(category.id);
    const parentLabelCheckbox = await within(dialog).findByRole('checkbox', { name: parentLabel.name }) as HTMLInputElement;
    expect(parentLabelCheckbox.checked).toBe(true);
    await within(dialog).findByRole('checkbox', { name: otherLabel.name });

    await user.type(within(dialog).getByLabelText('子任务标题'), '补充安装包验证');
    await user.type(within(dialog).getByLabelText('子任务描述（可选）'), '覆盖全新安装和覆盖升级。');
    fireEvent.change(due, { target: { value: '' } });
    fireEvent.change(categorySelect, { target: { value: '' } });
    await user.click(parentLabelCheckbox);
    await user.selectOptions(within(dialog).getByLabelText('负责人（可选）'), carol.id);
    await user.click(within(dialog).getByRole('button', { name: '创建子任务' }));

    await waitFor(() => expect(api.createSubtask).toHaveBeenCalledWith('31', {
      title: '补充安装包验证', description: '覆盖全新安装和覆盖升级。', priority: 'urgent', due_at: null, category_id: null, label_ids: [], assignee_id: carol.id,
    }));
    expect(api.createTask).not.toHaveBeenCalled();
    expect(await screen.findByText('已创建子任务 FD-000032。')).toBeTruthy();
    expect(screen.queryByRole('dialog', { name: '添加子任务' })).toBeNull();
  });
});

describe('子任务：看板拖放说明', () => {
  it('服务端因未结束子任务或父任务锁定而拒绝时，拖动提示指出实际原因', () => {
    const blockedParent = {
      ...parentTask, can_submit: false, can_cancel: false,
      subtask_progress: { total: 2, pending: 1, in_progress: 1, pending_acceptance: 0, completed: 0, cancelled: 0, effective: 2, remaining: 2, percent: 0 },
    };
    expect(boardDropIntent(blockedParent, 'pending_acceptance', false)).toEqual({ kind: 'invalid', reason: '仍有 2 项子任务未结束，请先完成或取消子任务。' });
    expect(boardDropIntent(blockedParent, 'cancelled', false)).toEqual({ kind: 'invalid', reason: '仍有 2 项子任务未结束，请先完成或取消子任务。' });
    const lockedChild = child({ status: 'completed', can_reopen: false, parent: { ...parentRef, status: 'completed' } });
    expect(boardDropIntent(lockedChild, 'pending', false)).toEqual({ kind: 'invalid', reason: '父任务 FD-000031 正在等待验收或已完成，请先退回或重新打开父任务。' });
  });
});
describe('子任务：列表、看板和我的待办标识', () => {
  const marked = child({ id: '41', number: 'FD-000041', title: '带父任务的子任务', status: 'in_progress' });

  it('列表表格显示父任务编号与标题提示', () => {
    render(<TaskTable tasks={[marked]} showProject onOpen={vi.fn()} emptyMessage="无任务" />);
    const chip = screen.getByText('父任务 FD-000031');
    expect(chip.getAttribute('title')).toBe('父任务：FD-000031 发布客户端');
    expect(screen.getByText('支付平台')).toBeTruthy();
  });

  it('树形视图按本页父子关系展开收起，跨页父任务仍可识别', async () => {
    const user = userEvent.setup();
    const orphan = child({ id: '42', number: 'FD-000042', title: '跨页子任务', parent: { ...parentRef, id: 'other' } });
    render(<TaskTable tasks={[marked, orphan, parentTask]} treeControls onOpen={vi.fn()} emptyMessage="无任务" />);
    const rows = screen.getAllByRole('row');
    const parentIndex = rows.findIndex(row => row.getAttribute('data-task-id') === parentTask.id);
    expect(rows[parentIndex + 1].getAttribute('data-task-id')).toBe(marked.id);
    expect(screen.getByText('跨页子任务')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: /收起任务 FD-000031 的本页子任务/ }));
    expect(screen.queryByText('带父任务的子任务')).toBeNull();
    expect(screen.getByText('跨页子任务')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '平铺列表' }));
    expect(screen.getByText('带父任务的子任务')).toBeTruthy();
    expect(screen.getAllByText('父任务 FD-000031').length).toBeGreaterThan(0);
  });

  it('我的待办独立展示子任务并标明父任务', async () => {
    const api = makeApi({ listMyTasks: vi.fn(async () => ({ items: [marked], total: 1, page: 1, page_size: 12 })) });
    render(<MyTasks api={api} currentUserId={bob.id} onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('带父任务的子任务')).toBeTruthy();
    expect(screen.getByText('父任务 FD-000031')).toBeTruthy();
    expect(api.listMyTasks).toHaveBeenCalledWith(expect.objectContaining({ scope: 'todo' }));
  });

  it('项目看板卡片独立显示子任务并标明父任务', async () => {
    const user = userEvent.setup();
    const listProjectTasks = vi.fn(async (_projectId: string, params: { status?: string } = {}) => params.status === 'in_progress' ? { items: [marked], total: 1, page: 1, page_size: 20 } : emptyPage());
    const api = makeApi({ listProjectTasks });
    render(<ProjectTasks api={api} projectId="7" projectArchived={false} currentUserId={bob.id} onSessionExpired={vi.fn()} />);
    await user.click(await screen.findByRole('button', { name: '看板' }));
    expect(await screen.findByRole('button', { name: '打开任务 FD-000041：带父任务的子任务' })).toBeTruthy();
    expect(screen.getByText('父任务 FD-000031')).toBeTruthy();
  });
});
