// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {
  ApiError, AssignTaskInput, ClaimTaskInput, CreateTaskInput, MyTaskListParams, Task, TaskHistoryPage,
  TaskPage, TasksApi, TaskUser, TransferTaskInput, UpdateTaskInput,
} from './api';
import MyTasks from './MyTasks';
import ProjectTasks from './ProjectTasks';
import TaskDetailView from './TaskDetail';
import { describeTaskHistory } from './TaskHistory';

const admin: TaskUser = { id: '1', username: 'admin', display_name: '管理员', active: true };
const bob: TaskUser = { id: '8', username: 'bob', display_name: '李四', active: true };
const carol: TaskUser = { id: '9', username: 'carol', display_name: '王五', active: true };

const baseTask: Task = {
  id: '31', number: 'FD-000031', project_id: '7', project_name: '支付平台', project_archived: false,
  title: '修复登录失效问题', description: '复现步骤：重新打开客户端后登录状态丢失。', priority: 'high', status: 'pending', due_at: null,
  creator: admin, assignee: null, version: 5, overdue: false, can_edit: true, can_assign: true, can_claim: false,
  can_start: false, can_submit: false, can_transfer: false, can_accept: false, can_reject: false,
  can_cancel: true, can_reopen: false,
  images: [],
  created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z',
};

const assignedTask: Task = { ...baseTask, assignee: bob, version: 6, can_assign: false };
const emptyHistory: TaskHistoryPage = { items: [], total: 0, page: 1, page_size: 20 };

function page(items: Task[], total = items.length, currentPage = 1, pageSize = 10): TaskPage {
  return { items, total, page: currentPage, page_size: pageSize };
}

function makeApi(overrides: Partial<TasksApi> = {}): TasksApi {
  return {
    listProjectTasks: vi.fn(async (): Promise<TaskPage> => page([], 0, 1, 10)),
    listMyTasks: vi.fn(async (): Promise<TaskPage> => page([], 0, 1, 12)),
    createTask: vi.fn(async (_projectId: string, _input: CreateTaskInput): Promise<Task> => baseTask),
    getTask: vi.fn(async (): Promise<Task> => baseTask),
    updateTask: vi.fn(async (_taskId: string, input: UpdateTaskInput): Promise<Task> => ({
      ...baseTask, ...input, version: baseTask.version + 1,
      due_at: input.due_at === undefined ? baseTask.due_at : input.due_at,
    })),
    assignTask: vi.fn(async (_taskId: string, _input: AssignTaskInput): Promise<Task> => assignedTask),
    claimTask: vi.fn(async (_taskId: string, _input?: ClaimTaskInput): Promise<Task> => ({
      ...baseTask, creator: bob, assignee: admin, can_assign: false, can_claim: false, can_edit: true, version: 6,
    })),
    startTask: vi.fn(async (): Promise<Task> => ({ ...assignedTask, status: 'in_progress', version: 7, can_start: false, can_submit: true })),
    submitTask: vi.fn(async (): Promise<Task> => ({ ...assignedTask, status: 'pending_acceptance', version: 7, can_submit: false, can_transfer: false })),
    transferTask: vi.fn(async (_taskId: string, input: TransferTaskInput): Promise<Task> => ({ ...assignedTask, assignee: carol, version: 7, ...input })),
    acceptTask: vi.fn(async (): Promise<Task> => ({ ...assignedTask, status: 'completed', version: 7, can_reopen: true, can_cancel: false })),
    rejectTask: vi.fn(async (): Promise<Task> => ({ ...assignedTask, status: 'in_progress', version: 7, can_accept: false, can_reject: false, can_submit: true })),
    cancelTask: vi.fn(async (): Promise<Task> => ({ ...assignedTask, status: 'cancelled', version: 7, can_cancel: false, can_reopen: true })),
    reopenTask: vi.fn(async (): Promise<Task> => ({ ...assignedTask, status: 'pending', version: 7, can_reopen: false, can_cancel: true })),
    listTaskLabels: vi.fn(async () => []),
    listTaskHistory: vi.fn(async (): Promise<TaskHistoryPage> => emptyHistory),
    listTaskComments: vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 })),
    createTaskComment: vi.fn(async () => { throw new Error('unexpected comment create'); }),
    updateTaskComment: vi.fn(async () => { throw new Error('unexpected comment update'); }),
    deleteTaskComment: vi.fn(async () => ({ id: 'c0', task_id: '31', author: admin, content: '', images: [], deleted: true, deleted_by: admin, deleted_at: '2026-12-17T09:30:00Z', edited_at: null, can_edit: false, can_delete: false, created_at: '2026-12-17T09:00:00Z', updated_at: '2026-12-17T09:30:00Z' })),
    getImagePolicy: vi.fn(async () => ({ max_bytes: 20 * 1024 * 1024, max_per_upload: 10, max_per_task: 50, max_per_comment: 10, allowed_types: ['image/png', 'image/jpeg', 'image/gif', 'image/webp'] })),
    uploadTaskImage: vi.fn(async (_projectId: string, file: File) => ({ id: 'img-1', project_id: '7', task_id: null, original_name: file.name, mime_type: file.type || 'image/png', size: file.size })),
    getTaskImageBlob: vi.fn(async () => new Blob()),
    deleteTaskImage: vi.fn(async () => undefined),
    listAssignableMembers: vi.fn(async (): Promise<TaskUser[]> => [bob, carol]),
    ...overrides,
  };
}

describe('任务与个人待办', () => {
  afterEach(() => { cleanup(); vi.clearAllMocks(); });

  it('项目任务可全选本页并只对所选项发起批量操作，关闭结果后清除选择', async () => {
    const second = { ...baseTask, id: '32', number: 'FD-000032', title: '另一个任务' };
    const bulkUpdateTasks = vi.fn(async () => ({ results: [{ task_id: '31', success: true }, { task_id: '32', success: true }] }));
    const api = makeApi({ listProjectTasks: vi.fn(async () => page([baseTask, second])), bulkUpdateTasks });
    const user = userEvent.setup();
    render(<ProjectTasks api={api} projectId="7" projectArchived={false} currentUserId="1" onSessionExpired={vi.fn()} />);
    await screen.findByRole('checkbox', { name: '全选本页任务' });
    await user.click(screen.getByRole('checkbox', { name: '全选本页任务' }));
    expect(screen.getByText('已选择 2 项')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '批量修改' }));
    await user.selectOptions(screen.getByLabelText('目标值'), 'high');
    await user.click(screen.getByRole('button', { name: '下一步' }));
    await user.click(screen.getByRole('button', { name: '确认修改' }));
    expect(await screen.findByText(/成功 2 项，失败 0 项/)).toBeTruthy();
    expect(bulkUpdateTasks).toHaveBeenCalledWith('7', { task_ids: ['31', '32'], operation: 'priority', value: 'high' });
    await user.click(screen.getByRole('button', { name: '关闭' }));
    expect(screen.getByText('已选择 0 项')).toBeTruthy();
  });

  it('我的待办支持个人入口切换、后端分页和优先级筛选', async () => {
    const createdTask: Task = { ...baseTask, id: '32', number: 'FD-000032', title: '补充对账说明' };
    const listMyTasks = vi.fn(async (params: MyTaskListParams = {}): Promise<TaskPage> => {
      if (params.scope === 'created') return page([createdTask], 1, 1, 12);
      return page([{ ...baseTask, status: 'in_progress', priority: 'urgent', assignee: bob, can_assign: false }], 13, params.page ?? 1, 12);
    });
    const api = makeApi({ listMyTasks });
    const interaction = userEvent.setup();
    render(<MyTasks api={api} currentUserId="1" onSessionExpired={vi.fn()} />);

    expect(await screen.findByText('修复登录失效问题')).toBeTruthy();
    const taskRows = within(screen.getByRole('table'));
    expect(taskRows.getByText('处理中')).toBeTruthy();
    expect(taskRows.getByText('紧急')).toBeTruthy();
    expect(listMyTasks).toHaveBeenCalledWith({ scope: 'todo', query: '', status: '', priority: '', sort: 'default', page: 1, pageSize: 12 });

    await interaction.click(screen.getByRole('button', { name: '下一页' }));
    await waitFor(() => expect(listMyTasks).toHaveBeenLastCalledWith(expect.objectContaining({ scope: 'todo', page: 2 })));

    await interaction.click(screen.getByRole('tab', { name: '我创建的' }));
    expect(await screen.findByText('补充对账说明')).toBeTruthy();
    await waitFor(() => expect(listMyTasks).toHaveBeenLastCalledWith(expect.objectContaining({ scope: 'created', page: 1 })));

    await interaction.selectOptions(screen.getByLabelText('按优先级筛选'), 'urgent');
    await waitFor(() => expect(listMyTasks).toHaveBeenLastCalledWith(expect.objectContaining({ scope: 'created', priority: 'urgent', page: 1 })));
  });

  it('项目成员可创建文字任务并分派给有效项目成员', async () => {
    const createTask = vi.fn(async (_projectId: string, input: CreateTaskInput): Promise<Task> => ({
      ...baseTask, ...input, assignee: input.assignee_id === bob.id ? bob : null, can_assign: !input.assignee_id,
    }));
    const api = makeApi({ createTask });
    const interaction = userEvent.setup();
    render(<ProjectTasks api={api} projectId="7" projectArchived={false} currentUserId="1" onSessionExpired={vi.fn()} />);

    expect(await screen.findByText(/项目中还没有任务/)).toBeTruthy();
    await interaction.click(screen.getByRole('button', { name: '新建任务' }));
    const dialog = screen.getByRole('dialog');
    await interaction.type(within(dialog).getByLabelText('任务标题'), '支持退款任务');
    await interaction.type(within(dialog).getByLabelText('任务描述（可选）'), '用户提交退款后需要更新订单状态。');
    await interaction.selectOptions(within(dialog).getByLabelText('优先级'), 'high');
    await waitFor(() => expect((within(dialog).getByLabelText('负责人（可选）') as HTMLSelectElement).options.length).toBe(3));
    await interaction.selectOptions(within(dialog).getByLabelText('负责人（可选）'), bob.id);
    await interaction.click(within(dialog).getByRole('button', { name: '创建任务' }));

    await waitFor(() => expect(createTask).toHaveBeenCalledWith('7', {
      title: '支持退款任务', description: '用户提交退款后需要更新订单状态。', priority: 'high', assignee_id: bob.id,
    }));
    expect(await screen.findByText('任务 FD-000031 已创建。')).toBeTruthy();
  });

  it('创建任务可选择当前项目分类，也允许保持未分类', async () => {
    const listTaskCategories = vi.fn(async () => [{ id: 'c1', name: '缺陷问题' }, { id: 'c2', name: '功能需求' }]);
    const createTask = vi.fn(async (_projectId: string, input: CreateTaskInput): Promise<Task> => ({ ...baseTask, category: input.category_id ? { id: input.category_id, name: '缺陷问题' } : null }));
    const api = makeApi({ createTask, listTaskCategories });
    const interaction = userEvent.setup();
    render(<ProjectTasks api={api} projectId="7" projectArchived={false} currentUserId="1" onSessionExpired={vi.fn()} />);
    await screen.findByText(/项目中还没有任务/);

    await interaction.click(screen.getByRole('button', { name: '新建任务' }));
    let dialog = screen.getByRole('dialog', { name: '创建任务' });
    await interaction.type(within(dialog).getByLabelText('任务标题'), '排查退款回调失败');
    const category = within(dialog).getByLabelText('分类（可选）') as HTMLSelectElement;
    await waitFor(() => expect(category.options.length).toBe(3));
    expect(category.options[0].text).toBe('未分类');
    await interaction.selectOptions(category, 'c1');
    await interaction.click(within(dialog).getByRole('button', { name: '创建任务' }));
    await waitFor(() => expect(createTask).toHaveBeenCalledWith('7', {
      title: '排查退款回调失败', description: '', priority: 'normal', category_id: 'c1',
    }));

    await interaction.click(screen.getByRole('button', { name: '新建任务' }));
    dialog = screen.getByRole('dialog', { name: '创建任务' });
    await interaction.type(within(dialog).getByLabelText('任务标题'), '暂不归类的事项');
    await waitFor(() => expect((within(dialog).getByLabelText('分类（可选）') as HTMLSelectElement).options.length).toBe(3));
    await interaction.click(within(dialog).getByRole('button', { name: '创建任务' }));
    await waitFor(() => expect(createTask).toHaveBeenLastCalledWith('7', { title: '暂不归类的事项', description: '', priority: 'normal' }));
  });

  it('任务详情按版本保存编辑内容，并在并发冲突时要求刷新重试', async () => {
    const updateTask = vi.fn(async (_taskId: string, input: UpdateTaskInput): Promise<Task> => ({
      ...baseTask, ...input, version: baseTask.version + 1,
      due_at: input.due_at === undefined ? baseTask.due_at : input.due_at,
    }));
    const api = makeApi({ updateTask });
    const interaction = userEvent.setup();
    const view = render(<TaskDetailView api={api} taskId="31" currentUserId="1" onBack={vi.fn()} onSessionExpired={vi.fn()} />);

    expect(await screen.findByRole('heading', { name: '修复登录失效问题' })).toBeTruthy();
    await interaction.click(screen.getByRole('button', { name: '编辑任务' }));
    let dialog = screen.getByRole('dialog');
    const titleInput = within(dialog).getByLabelText('任务标题');
    await interaction.clear(titleInput);
    await interaction.type(titleInput, '修复登录重试问题');
    await interaction.selectOptions(within(dialog).getByLabelText('优先级'), 'urgent');
    await interaction.click(within(dialog).getByRole('button', { name: '保存任务' }));

    await waitFor(() => expect(updateTask).toHaveBeenCalledWith('31', {
      version: 5, title: '修复登录重试问题', description: '复现步骤：重新打开客户端后登录状态丢失。', priority: 'urgent',
    }));
    expect(await screen.findByText('任务信息已更新。')).toBeTruthy();
    expect(screen.getByRole('heading', { name: '修复登录重试问题' })).toBeTruthy();

    updateTask.mockRejectedValueOnce(new ApiError('任务已被其他人修改，请刷新后重试。', 409, 'task_conflict'));
    view.unmount();
    render(<TaskDetailView api={api} taskId="31" currentUserId="1" onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    await screen.findByRole('heading', { name: '修复登录失效问题' });
    await interaction.click(screen.getByRole('button', { name: '编辑任务' }));
    dialog = screen.getByRole('dialog');
    await interaction.type(within(dialog).getByLabelText('任务标题'), '（更新）');
    await interaction.click(within(dialog).getByRole('button', { name: '保存任务' }));
    expect((await screen.findByRole('alert')).textContent).toContain('任务已被其他人修改，请刷新后重试。');
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  it('任务详情显示分类，编辑时可改选其他分类或显式清除为未分类', async () => {
    const defect = { id: 'c1', name: '缺陷问题' };
    const feature = { id: 'c2', name: '功能需求' };
    let stored: Task = { ...baseTask, category: defect };
    const listTaskCategories = vi.fn(async () => [defect, feature]);
    const updateTask = vi.fn(async (_taskId: string, input: UpdateTaskInput): Promise<Task> => {
      let category = stored.category;
      if (input.category_id !== undefined) category = input.category_id === null ? null : input.category_id === 'c2' ? feature : defect;
      stored = { ...stored, ...input, category, version: stored.version + 1 };
      return stored;
    });
    const api = makeApi({ getTask: vi.fn(async () => stored), updateTask, listTaskCategories });
    const interaction = userEvent.setup();
    render(<TaskDetailView api={api} taskId="31" currentUserId="1" onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    await screen.findByRole('heading', { name: '修复登录失效问题' });
    const properties = screen.getByRole('complementary', { name: '任务信息' });
    expect(within(properties).getByText('缺陷问题')).toBeTruthy();

    await interaction.click(screen.getByRole('button', { name: '编辑任务' }));
    let dialog = screen.getByRole('dialog', { name: /修改 FD-000031/ });
    const category = within(dialog).getByLabelText('分类（可选）') as HTMLSelectElement;
    await waitFor(() => expect(category.options.length).toBe(3));
    expect(category.value).toBe('c1');
    await interaction.selectOptions(category, 'c2');
    await interaction.click(within(dialog).getByRole('button', { name: '保存任务' }));
    await waitFor(() => expect(updateTask).toHaveBeenCalledWith('31', expect.objectContaining({ version: 5, category_id: 'c2' })));
    expect(await within(properties).findByText('功能需求')).toBeTruthy();

    await interaction.click(screen.getByRole('button', { name: '编辑任务' }));
    dialog = screen.getByRole('dialog', { name: /修改 FD-000031/ });
    const nextCategory = within(dialog).getByLabelText('分类（可选）') as HTMLSelectElement;
    await waitFor(() => expect(nextCategory.options.length).toBe(3));
    expect(nextCategory.value).toBe('c2');
    await interaction.selectOptions(nextCategory, '');
    await interaction.click(within(dialog).getByRole('button', { name: '保存任务' }));
    await waitFor(() => expect(updateTask).toHaveBeenLastCalledWith('31', expect.objectContaining({ version: 6, category_id: null })));
    expect(await within(properties).findByText('未分类')).toBeTruthy();
  });

  it('创建任务可选择多个项目标签，也可以不选标签', async () => {
    const urgent = { id: 'l1', name: '紧急跟进' };
    const regression = { id: 'l2', name: '需回归' };
    const listTaskLabels = vi.fn(async () => [urgent, regression]);
    const createTask = vi.fn(async (_projectId: string, input: CreateTaskInput): Promise<Task> => ({
      ...baseTask, labels: [urgent, regression].filter(label => input.label_ids?.includes(label.id)),
    }));
    const api = makeApi({ createTask, listTaskLabels });
    const interaction = userEvent.setup();
    render(<ProjectTasks api={api} projectId="7" projectArchived={false} currentUserId="1" onSessionExpired={vi.fn()} />);
    await screen.findByText(/项目中还没有任务/);

    await interaction.click(screen.getByRole('button', { name: '新建任务' }));
    let dialog = screen.getByRole('dialog', { name: '创建任务' });
    await interaction.type(within(dialog).getByLabelText('任务标题'), '退款回调需要回归');
    const urgentBox = await within(dialog).findByRole('checkbox', { name: '紧急跟进' });
    const regressionBox = within(dialog).getByRole('checkbox', { name: '需回归' });
    await interaction.click(urgentBox);
    await interaction.click(regressionBox);
    expect((urgentBox as HTMLInputElement).checked).toBe(true);
    expect((regressionBox as HTMLInputElement).checked).toBe(true);
    await interaction.click(within(dialog).getByRole('button', { name: '创建任务' }));
    await waitFor(() => expect(createTask).toHaveBeenCalledWith('7', {
      title: '退款回调需要回归', description: '', priority: 'normal', label_ids: ['l1', 'l2'],
    }));

    await interaction.click(screen.getByRole('button', { name: '新建任务' }));
    dialog = screen.getByRole('dialog', { name: '创建任务' });
    await interaction.type(within(dialog).getByLabelText('任务标题'), '保持无标签的事项');
    expect(await within(dialog).findByRole('checkbox', { name: '紧急跟进' })).toBeTruthy();
    await interaction.click(within(dialog).getByRole('button', { name: '创建任务' }));
    await waitFor(() => expect(createTask).toHaveBeenLastCalledWith('7', {
      title: '保持无标签的事项', description: '', priority: 'normal',
    }));
  });

  it('标签加载失败时仍可创建无标签任务，重试后可以选择', async () => {
    const listTaskLabels = vi.fn()
      .mockRejectedValueOnce(new Error('标签服务不可用'))
      .mockResolvedValueOnce([{ id: 'l1', name: '紧急跟进' }]);
    const createTask = vi.fn(async (): Promise<Task> => ({ ...baseTask, labels: [] }));
    const interaction = userEvent.setup();
    render(<ProjectTasks api={makeApi({ listTaskLabels, createTask })} projectId="7" projectArchived={false} currentUserId="1" onSessionExpired={vi.fn()} />);
    await screen.findByText(/项目中还没有任务/);
    await interaction.click(screen.getByRole('button', { name: '新建任务' }));
    const dialog = screen.getByRole('dialog', { name: '创建任务' });
    await interaction.type(within(dialog).getByLabelText('任务标题'), '标签加载失败仍可创建');
    expect(await within(dialog).findByText(/标签加载失败：标签服务不可用/)).toBeTruthy();
    await interaction.click(within(dialog).getByRole('button', { name: '创建任务' }));
    await waitFor(() => expect(createTask).toHaveBeenCalledWith('7', { title: '标签加载失败仍可创建', description: '', priority: 'normal' }));
  });

  it('任务详情显示多个标签，编辑时只提交标签变化并可全部清除', async () => {
    const urgent = { id: 'l1', name: '紧急跟进' };
    const regression = { id: 'l2', name: '需回归' };
    const feedback = { id: 'l3', name: '客户反馈' };
    let stored: Task = { ...baseTask, labels: [urgent, regression] };
    const listTaskLabels = vi.fn(async () => [urgent, regression, feedback]);
    const updateTask = vi.fn(async (_taskId: string, input: UpdateTaskInput): Promise<Task> => {
      let labels = stored.labels ?? [];
      if (input.label_ids !== undefined) labels = [urgent, regression, feedback].filter(label => input.label_ids?.includes(label.id));
      stored = { ...stored, ...input, labels, version: stored.version + 1 };
      return stored;
    });
    const api = makeApi({ getTask: vi.fn(async () => stored), updateTask, listTaskLabels });
    const interaction = userEvent.setup();
    render(<TaskDetailView api={api} taskId="31" currentUserId="1" onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    await screen.findByRole('heading', { name: '修复登录失效问题' });
    const properties = screen.getByRole('complementary', { name: '任务信息' });
    expect(within(properties).getByText('紧急跟进')).toBeTruthy();
    expect(within(properties).getByText('需回归')).toBeTruthy();

    await interaction.click(screen.getByRole('button', { name: '编辑任务' }));
    let dialog = screen.getByRole('dialog', { name: /修改 FD-000031/ });
    const urgentBox = await within(dialog).findByRole('checkbox', { name: '紧急跟进' }) as HTMLInputElement;
    expect(urgentBox.checked).toBe(true);
    expect((within(dialog).getByRole('checkbox', { name: '需回归' }) as HTMLInputElement).checked).toBe(true);
    expect((within(dialog).getByRole('checkbox', { name: '客户反馈' }) as HTMLInputElement).checked).toBe(false);
    await interaction.click(within(dialog).getByRole('button', { name: '保存任务' }));
    await waitFor(() => expect(updateTask).toHaveBeenCalledTimes(1));
    expect(updateTask.mock.calls[0][1]).not.toHaveProperty('label_ids');

    await screen.findByText('任务信息已更新。');
    await interaction.click(screen.getByRole('button', { name: '编辑任务' }));
    dialog = screen.getByRole('dialog', { name: /修改 FD-000031/ });
    await interaction.click(await within(dialog).findByRole('checkbox', { name: '客户反馈' }));
    await interaction.click(within(dialog).getByRole('button', { name: '保存任务' }));
    await waitFor(() => expect(updateTask).toHaveBeenLastCalledWith('31', expect.objectContaining({ version: 6, label_ids: ['l1', 'l2', 'l3'] })));
    expect(await within(properties).findByText('客户反馈')).toBeTruthy();

    await interaction.click(screen.getByRole('button', { name: '编辑任务' }));
    dialog = screen.getByRole('dialog', { name: /修改 FD-000031/ });
    for (const name of ['紧急跟进', '需回归', '客户反馈']) {
      const box = await within(dialog).findByRole('checkbox', { name }) as HTMLInputElement;
      if (box.checked) await interaction.click(box);
    }
    await interaction.click(within(dialog).getByRole('button', { name: '保存任务' }));
    await waitFor(() => expect(updateTask).toHaveBeenLastCalledWith('31', expect.objectContaining({ version: 7, label_ids: [] })));
    expect(await within(properties).findByText('无标签')).toBeTruthy();
  });

  it('任务列表和看板显示任务的多个标签', async () => {
    const labels = [{ id: 'l1', name: '紧急跟进' }, { id: 'l2', name: '需回归' }];
    const labelled: Task = { ...baseTask, labels };
    const listProjectTasks = vi.fn(async (_projectId: string, params: { status?: string } = {}) => {
      if (!params.status || params.status === 'pending') return page([labelled]);
      return page([]);
    });
    const interaction = userEvent.setup();
    render(<ProjectTasks api={makeApi({ listProjectTasks })} projectId="7" projectArchived={false} currentUserId="1" onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('紧急跟进')).toBeTruthy();
    expect(screen.getByText('需回归')).toBeTruthy();
    await interaction.click(screen.getByRole('button', { name: '看板' }));
    const card = (await screen.findByText('修复登录失效问题')).closest('article');
    expect(card).toBeTruthy();
    expect(within(card!).getByText('紧急跟进')).toBeTruthy();
    expect(within(card!).getByText('需回归')).toBeTruthy();
  });

  it('任务历史将标签添加、移除和标签删除后的变化显示为可读摘要', () => {
    const both = describeTaskHistory({ action: 'task.updated', details: { changes: { labels: { from: ['紧急跟进', '需回归'], to: ['需回归', '客户反馈'] } } } }).text;
    expect(both).toContain('添加了标签“客户反馈”');
    expect(both).toContain('移除了标签“紧急跟进”');
    expect(describeTaskHistory({ action: 'task.updated', details: { changes: { labels: { from: ['紧急跟进', '需回归'], to: ['需回归'] } }, reason: 'label_deleted' } }).text)
      .toContain('移除了标签“紧急跟进”');
    expect(describeTaskHistory({ action: 'task.updated', details: { changes: { labels: { from: ['紧急跟进'], to: [] } } } }).text)
      .toContain('移除了标签“紧急跟进”');
  });

  it('任务历史将分类变更和删除分类后的清除显示为可读摘要', () => {
    expect(describeTaskHistory({ action: 'task.updated', details: { changes: { category: { from: '缺陷问题', to: '功能需求' } } } }).text)
      .toContain('分类改为“功能需求”');
    expect(describeTaskHistory({ action: 'task.updated', details: { changes: { category: { from: '功能需求', to: null } } } }).text)
      .toContain('清除了分类“功能需求”');
  });

  it('复制任务链接时附带客户端安装和访问提示', async () => {
    const interaction = userEvent.setup();
    render(<TaskDetailView api={makeApi()} taskId="31" currentUserId="1" onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    await screen.findByRole('heading', { name: '修复登录失效问题' });
    await interaction.click(screen.getByRole('button', { name: '复制任务链接' }));
    expect(await navigator.clipboard.readText()).toContain('flowdev://task/31');
    expect(await navigator.clipboard.readText()).toContain('请先安装 FlowDev 客户端');
    expect(await screen.findByText('任务链接和打开提示已复制。')).toBeTruthy();
  });

  it('管理员可分派未分派任务，项目成员可认领任务', async () => {
    const assignTask = vi.fn(async (_taskId: string, _input: AssignTaskInput): Promise<Task> => assignedTask);
    const assignApi = makeApi({ assignTask });
    const interaction = userEvent.setup();
    const first = render(<TaskDetailView api={assignApi} taskId="31" currentUserId="1" onBack={vi.fn()} onSessionExpired={vi.fn()} />);

    await screen.findByRole('heading', { name: '修复登录失效问题' });
    await interaction.click(screen.getByRole('button', { name: '分派负责人' }));
    const dialog = screen.getByRole('dialog');
    await waitFor(() => expect((within(dialog).getByLabelText('负责人') as HTMLSelectElement).options.length).toBe(3));
    await interaction.selectOptions(within(dialog).getByLabelText('负责人'), bob.id);
    await interaction.click(within(dialog).getByRole('button', { name: '确认分派' }));
    await waitFor(() => expect(assignTask).toHaveBeenCalledWith('31', { assignee_id: bob.id, version: 5 }));
    expect(await screen.findByText('已将任务分派给 李四。')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '分派负责人' })).toBeNull();
    expect(assignApi.listAssignableMembers).toHaveBeenCalledWith('7');
    first.unmount();

    const claimable: Task = { ...baseTask, creator: bob, can_edit: false, can_assign: false, can_claim: true };
    const claimed: Task = { ...claimable, assignee: admin, can_claim: false, can_edit: true, version: 6 };
    const claimTask = vi.fn(async (): Promise<Task> => claimed);
    const claimApi = makeApi({ getTask: vi.fn(async () => claimable), claimTask });
    render(<TaskDetailView api={claimApi} taskId="31" currentUserId="1" onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    await screen.findByRole('heading', { name: '修复登录失效问题' });
    expect(screen.queryByRole('button', { name: '编辑任务' })).toBeNull();
    await interaction.click(screen.getByRole('button', { name: '认领任务' }));
    await waitFor(() => expect(claimTask).toHaveBeenCalledWith('31', { version: 5 }));
    expect(await screen.findByText('你已认领该任务，成为当前负责人。')).toBeTruthy();
    expect(screen.getByRole('button', { name: '编辑任务' })).toBeTruthy();
  });

  it('归档项目隐藏新建与编辑分派认领操作，只保留任务查看', async () => {
    const archivedTask: Task = {
      ...baseTask, project_archived: true, can_edit: false, can_assign: false, can_claim: false,
      can_start: false, can_submit: false, can_transfer: false, can_accept: false, can_reject: false,
      can_cancel: false, can_reopen: false,
    };
    const api = makeApi({
      listProjectTasks: vi.fn(async (): Promise<TaskPage> => page([archivedTask], 1, 1, 10)),
      getTask: vi.fn(async (): Promise<Task> => archivedTask),
    });
    const interaction = userEvent.setup();
    render(<ProjectTasks api={api} projectId="7" projectArchived currentUserId="1" onSessionExpired={vi.fn()} />);

    expect(await screen.findByText('修复登录失效问题')).toBeTruthy();
    expect(screen.getByText('项目已归档')).toBeTruthy();
    expect(within(screen.getByRole('table')).getByText('待分派')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '新建任务' })).toBeNull();
    expect(screen.getByText(/项目已归档，任务仅供查看/)).toBeTruthy();
    await interaction.click(screen.getByRole('button', { name: '查看任务 FD-000031' }));
    expect(await screen.findByRole('heading', { name: '修复登录失效问题' })).toBeTruthy();
    expect(screen.getByText(/任务、资料和讨论均为只读/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: '编辑任务' })).toBeNull();
    expect(screen.queryByRole('button', { name: '分派负责人' })).toBeNull();
    expect(screen.queryByRole('button', { name: '认领任务' })).toBeNull();
    expect(screen.queryByRole('button', { name: '开始处理' })).toBeNull();
    expect(screen.queryByRole('button', { name: '提交验收' })).toBeNull();
    expect(screen.queryByRole('button', { name: '转派任务' })).toBeNull();
    expect(screen.queryByRole('button', { name: '验收通过' })).toBeNull();
    expect(screen.queryByRole('button', { name: '验收退回' })).toBeNull();
    expect(screen.queryByRole('button', { name: '取消任务' })).toBeNull();
    expect(screen.queryByRole('button', { name: '重新打开' })).toBeNull();
  });

  it('负责人可开始处理、提交验收，并可把任务转派给其他成员', async () => {
    const ownerPending: Task = {
      ...assignedTask, creator: admin, assignee: bob, status: 'pending', version: 5,
      can_edit: true, can_assign: false, can_claim: false, can_start: true, can_submit: false,
      can_transfer: true, can_accept: false, can_reject: false, can_cancel: false, can_reopen: false,
    };
    const started: Task = { ...ownerPending, status: 'in_progress', version: 6, can_start: false, can_submit: true };
    const submitted: Task = { ...started, status: 'pending_acceptance', version: 7, can_submit: false, can_transfer: false };
    const startTask = vi.fn(async (): Promise<Task> => started);
    const submitTask = vi.fn(async (): Promise<Task> => submitted);
    const interaction = userEvent.setup();
    const view = render(<TaskDetailView api={makeApi({ getTask: vi.fn(async () => ownerPending), startTask, submitTask })} taskId="31" currentUserId={bob.id} onBack={vi.fn()} onSessionExpired={vi.fn()} />);

    await screen.findByRole('heading', { name: '修复登录失效问题' });
    await interaction.click(screen.getByRole('button', { name: '开始处理' }));
    await waitFor(() => expect(startTask).toHaveBeenCalledWith('31', { version: 5 }));
    expect(await screen.findByText('任务已开始处理。')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '开始处理' })).toBeNull();

    await interaction.click(screen.getByRole('button', { name: '提交验收' }));
    await waitFor(() => expect(submitTask).toHaveBeenCalledWith('31', { version: 6 }));
    expect(await screen.findByText('任务已提交验收，等待创建人或管理员确认。')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '提交验收' })).toBeNull();
    view.unmount();

    const transferred: Task = { ...ownerPending, assignee: carol, version: 6, status: 'pending', can_transfer: true };
    const transferTask = vi.fn(async (): Promise<Task> => transferred);
    const transferApi = makeApi({ getTask: vi.fn(async () => ownerPending), transferTask });
    render(<TaskDetailView api={transferApi} taskId="31" currentUserId={admin.id} onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    await screen.findByRole('heading', { name: '修复登录失效问题' });
    await interaction.click(screen.getByRole('button', { name: '转派任务' }));
    const dialog = screen.getByRole('dialog');
    await waitFor(() => expect((within(dialog).getByLabelText('新负责人') as HTMLSelectElement).options.length).toBe(2));
    expect(within(dialog).queryByRole('option', { name: /李四/ })).toBeNull();
    await interaction.selectOptions(within(dialog).getByLabelText('新负责人'), carol.id);
    await interaction.type(within(dialog).getByLabelText('转派说明（可选）'), '请接手排查');
    await interaction.click(within(dialog).getByRole('button', { name: '确认转派' }));
    await waitFor(() => expect(transferTask).toHaveBeenCalledWith('31', { assignee_id: carol.id, note: '请接手排查', version: 5 }));
    expect(await screen.findByText('已将任务转派给 王五。')).toBeTruthy();
    expect(transferApi.listAssignableMembers).toHaveBeenCalledWith('7');
  });

  it('任务流转遇到并发冲突时提示刷新，不静默覆盖最新状态', async () => {
    const ownerPending: Task = {
      ...assignedTask, creator: admin, assignee: bob, status: 'pending', version: 5,
      can_edit: true, can_assign: false, can_claim: false, can_start: true, can_submit: false,
      can_transfer: true, can_accept: false, can_reject: false, can_cancel: false, can_reopen: false,
    };
    const startTask = vi.fn(async (): Promise<Task> => {
      throw new ApiError('任务已被其他人修改，请刷新后重试。', 409, 'task_conflict');
    });
    const interaction = userEvent.setup();
    render(<TaskDetailView api={makeApi({ getTask: vi.fn(async () => ownerPending), startTask })} taskId="31" currentUserId={bob.id} onBack={vi.fn()} onSessionExpired={vi.fn()} />);

    await screen.findByRole('heading', { name: '修复登录失效问题' });
    await interaction.click(screen.getByRole('button', { name: '开始处理' }));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('任务已被其他人修改，请刷新后重试。');
    expect(screen.getByRole('button', { name: '刷新任务' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '开始处理' })).toBeTruthy();
  });

  it('创建人可退回、验收、重新打开并取消任务，重新打开时可调整截止时间', async () => {
    const due = '2027-01-10T08:00:00Z';
    const reviewTask: Task = {
      ...assignedTask, creator: admin, assignee: bob, status: 'pending_acceptance', due_at: due, version: 7,
      can_edit: true, can_assign: false, can_claim: false, can_start: false, can_submit: false,
      can_transfer: false, can_accept: true, can_reject: true, can_cancel: true, can_reopen: false,
    };
    const rejected: Task = {
      ...reviewTask, status: 'in_progress', version: 8, can_accept: false, can_reject: false,
      can_transfer: true, can_submit: true,
    };
    const rejectedTask = vi.fn(async (): Promise<Task> => rejected);
    const interaction = userEvent.setup();
    const first = render(<TaskDetailView api={makeApi({ getTask: vi.fn(async () => reviewTask), rejectTask: rejectedTask })} taskId="31" currentUserId={admin.id} onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    await screen.findByRole('heading', { name: '修复登录失效问题' });
    await interaction.click(screen.getByRole('button', { name: '验收退回' }));
    let dialog = screen.getByRole('dialog');
    await interaction.click(within(dialog).getByRole('button', { name: '确认退回' }));
    expect(rejectedTask).not.toHaveBeenCalled();
    await interaction.type(within(dialog).getByLabelText('退回原因'), '请补充回归测试');
    await interaction.click(within(dialog).getByRole('button', { name: '确认退回' }));
    await waitFor(() => expect(rejectedTask).toHaveBeenCalledWith('31', { reason: '请补充回归测试', version: 7 }));
    expect(await screen.findByText('已退回任务，交由 李四 继续处理。')).toBeTruthy();
    first.unmount();

    const accepted: Task = {
      ...reviewTask, status: 'completed', version: 8, can_accept: false, can_reject: false,
      can_cancel: false, can_reopen: true,
    };
    const reopened: Task = {
      ...accepted, status: 'pending', version: 9, can_reopen: false, can_cancel: true,
      can_transfer: true, can_submit: false,
    };
    const cancelled: Task = { ...reopened, status: 'cancelled', version: 10, can_cancel: false, can_reopen: true };
    const acceptTask = vi.fn(async (): Promise<Task> => accepted);
    const reopenTask = vi.fn(async (): Promise<Task> => reopened);
    const cancelTask = vi.fn(async (): Promise<Task> => cancelled);
    const api = makeApi({ getTask: vi.fn(async () => reviewTask), acceptTask, reopenTask, cancelTask });
    render(<TaskDetailView api={api} taskId="31" currentUserId={admin.id} onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    await screen.findByRole('heading', { name: '修复登录失效问题' });
    await interaction.click(screen.getByRole('button', { name: '验收通过' }));
    dialog = screen.getByRole('dialog');
    await interaction.type(within(dialog).getByLabelText('验收说明（可选）'), '结果符合预期');
    await interaction.click(within(dialog).getByRole('button', { name: '确认验收通过' }));
    await waitFor(() => expect(acceptTask).toHaveBeenCalledWith('31', { note: '结果符合预期', version: 7 }));
    expect(await screen.findByText('任务已验收通过。')).toBeTruthy();

    await interaction.click(screen.getByRole('button', { name: '重新打开' }));
    dialog = screen.getByRole('dialog');
    expect((within(dialog).getByLabelText('截止时间（可选）') as HTMLInputElement).value).not.toBe('');
    fireEvent.change(within(dialog).getByLabelText('截止时间（可选）'), { target: { value: '2027-02-01T10:30' } });
    await interaction.type(within(dialog).getByLabelText('重开说明（可选）'), '继续完成回归');
    await interaction.click(within(dialog).getByRole('button', { name: '确认重新打开' }));
    const expectedDue = new Date('2027-02-01T10:30').toISOString();
    await waitFor(() => expect(reopenTask).toHaveBeenCalledWith('31', { note: '继续完成回归', version: 8, due_at: expectedDue }));
    expect(await screen.findByText('任务已重新打开。')).toBeTruthy();

    await interaction.click(screen.getByRole('button', { name: '取消任务' }));
    dialog = screen.getByRole('dialog');
    await interaction.type(within(dialog).getByLabelText('取消说明（可选）'), '需求已取消');
    await interaction.click(within(dialog).getByRole('button', { name: '确认取消任务' }));
    await waitFor(() => expect(cancelTask).toHaveBeenCalledWith('31', { note: '需求已取消', version: 9 }));
    expect(await screen.findByText('任务已取消。')).toBeTruthy();
  });

  it('任务历史展示操作者、流转说明和字段变更，并支持分页加载更早记录', async () => {
    const firstPage: TaskHistoryPage = {
      items: [
        { id: 'h3', task_id: '31', actor_id: admin.id, actor_username: admin.username, actor_name: admin.display_name, action: 'task.transferred', details: { from: { display_name: '李四', username: 'bob' }, to: { display_name: '王五', username: 'carol' }, note: '请接手排查' }, created_at: '2026-12-17T11:00:00Z' },
        { id: 'h2', task_id: '31', actor_id: admin.id, actor_username: admin.username, actor_name: admin.display_name, action: 'task.rejected', details: { reason: '请补充回归测试' }, created_at: '2026-12-17T10:00:00Z' },
      ],
      total: 3, page: 1, page_size: 20,
    };
    const secondPage: TaskHistoryPage = {
      items: [
        { id: 'h1', task_id: '31', actor_id: admin.id, actor_username: admin.username, actor_name: admin.display_name, action: 'task.updated', details: { changes: { priority: { from: 'high', to: 'urgent' }, due_at: { from: null, to: '2027-01-01T00:00:00Z' } } }, created_at: '2026-12-17T09:00:00Z' },
      ],
      total: 3, page: 2, page_size: 20,
    };
    const listTaskHistory = vi.fn(async (_taskId: string, params: { page?: number; pageSize?: number } = {}): Promise<TaskHistoryPage> => params.page === 2 ? secondPage : firstPage);
    const api = makeApi({ listTaskHistory });
    const interaction = userEvent.setup();
    render(<TaskDetailView api={api} taskId="31" currentUserId={admin.id} onBack={vi.fn()} onSessionExpired={vi.fn()} />);

    const historyHeading = await screen.findByRole('heading', { name: /任务历史/ });
    const historySection = historyHeading.closest('section') as HTMLElement;
    expect(await within(historySection).findByText(/将任务由 李四 转派给 王五/)).toBeTruthy();
    expect(within(historySection).getByText(/请接手排查/)).toBeTruthy();
    expect(within(historySection).getByText(/请补充回归测试/)).toBeTruthy();
    expect(within(historySection).getByText('3')).toBeTruthy();
    expect(listTaskHistory).toHaveBeenCalledWith('31', { page: 1, pageSize: 20 });

    await interaction.click(within(historySection).getByRole('button', { name: '加载更早的记录' }));
    await waitFor(() => expect(listTaskHistory).toHaveBeenLastCalledWith('31', { page: 2, pageSize: 20 }));
    expect(await within(historySection).findByText(/优先级改为紧急/)).toBeTruthy();
    expect(within(historySection).getByText(/截止时间改为/)).toBeTruthy();
    expect(within(historySection).queryByRole('button', { name: '加载更早的记录' })).toBeNull();
  });
});
