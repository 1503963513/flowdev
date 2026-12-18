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
