// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError, Project, ProjectsApi, Task, TaskImage, TaskPage, TasksApi, TaskUser } from './api';
import ProjectTasks from './ProjectTasks';
import TaskDetailView from './TaskDetail';
import QuickScreenshotTask from './QuickScreenshotTask';

const admin: TaskUser = { id: '1', username: 'admin', display_name: '管理员', active: true };
const existingImage: TaskImage = {
  id: 'img-existing', project_id: '7', task_id: '31', original_name: 'existing.png', mime_type: 'image/png', size: 2048, created_at: '2026-12-17T08:30:00Z',
};
const newImage: TaskImage = {
  id: 'img-new', project_id: '7', task_id: null, original_name: '微信截图.png', mime_type: 'image/png', size: 4096, created_at: '2026-12-17T09:10:00Z',
};
const baseTask: Task = {
  id: '31', number: 'FD-000031', project_id: '7', project_name: '支付平台', project_archived: false,
  title: '修复登录失效问题', description: '复现步骤：重新打开客户端后登录状态丢失。', priority: 'high', status: 'pending', due_at: null,
  creator: admin, assignee: null, version: 5, overdue: false, can_edit: true, can_assign: true, can_claim: false,
  can_start: false, can_submit: false, can_transfer: false, can_accept: false, can_reject: false,
  can_cancel: true, can_reopen: false, images: [], created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z',
};
const emptyTaskPage: TaskPage = { items: [], total: 0, page: 1, page_size: 10 };

function makeTasksApi(overrides: Partial<TasksApi> = {}): TasksApi {
  return {
    listProjectTasks: vi.fn(async () => emptyTaskPage),
    listMyTasks: vi.fn(async () => emptyTaskPage),
    createTask: vi.fn(async () => baseTask),
    getTask: vi.fn(async () => baseTask),
    updateTask: vi.fn(async () => baseTask),
    assignTask: vi.fn(async () => baseTask),
    claimTask: vi.fn(async () => baseTask),
    startTask: vi.fn(async () => baseTask),
    submitTask: vi.fn(async () => baseTask),
    transferTask: vi.fn(async () => baseTask),
    acceptTask: vi.fn(async () => baseTask),
    rejectTask: vi.fn(async () => baseTask),
    cancelTask: vi.fn(async () => baseTask),
    reopenTask: vi.fn(async () => baseTask),
    listTaskHistory: vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 })),
    listTaskComments: vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 })),
    createTaskComment: vi.fn(async () => { throw new Error('unexpected comment create'); }),
    updateTaskComment: vi.fn(async () => { throw new Error('unexpected comment update'); }),
    deleteTaskComment: vi.fn(async () => ({ id: 'c0', task_id: '31', author: admin, content: '', images: [], deleted: true, deleted_by: admin, deleted_at: '2026-12-17T09:30:00Z', edited_at: null, can_edit: false, can_delete: false, created_at: '2026-12-17T09:00:00Z', updated_at: '2026-12-17T09:30:00Z' })),
    listAssignableMembers: vi.fn(async () => [admin]),
    listTaskLabels: vi.fn(async () => []),
    getImagePolicy: vi.fn(async () => ({ max_bytes: 20 * 1024 * 1024, max_per_upload: 10, max_per_task: 50, max_per_comment: 10, allowed_types: ['image/png', 'image/jpeg', 'image/gif', 'image/webp'] })),
    uploadTaskImage: vi.fn(async (projectId: string, file: File): Promise<TaskImage> => ({ ...newImage, project_id: projectId, original_name: file.name || newImage.original_name, size: file.size })),
    getTaskImageBlob: vi.fn(async () => new Blob(['image-bytes'], { type: 'image/png' })),
    deleteTaskImage: vi.fn(async () => undefined),
    ...overrides,
  };
}

describe('任务图片与截图', () => {
  beforeEach(() => {
    let counter = 0;
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, writable: true, value: vi.fn(() => `blob:flowdev-test-${counter += 1}`) });
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, writable: true, value: vi.fn() });
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined);
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it('创建任务时粘贴微信截图，上传成功后才提交并携带 image_ids', async () => {
    const uploadTaskImage = vi.fn(async (_projectId: string, file: File): Promise<TaskImage> => ({ ...newImage, id: 'img-paste', original_name: file.name }));
    const createTask = vi.fn(async (): Promise<Task> => ({ ...baseTask, images: [{ ...newImage, id: 'img-paste' }] }));
    const api = makeTasksApi({ uploadTaskImage, createTask });
    const interaction = userEvent.setup();
    render(<ProjectTasks api={api} projectId="7" projectArchived={false} currentUserId="1" onSessionExpired={vi.fn()} />);
    await screen.findByText(/项目中还没有任务/);
    await interaction.click(screen.getByRole('button', { name: '新建任务' }));
    const dialog = screen.getByRole('dialog');
    await interaction.type(within(dialog).getByLabelText('任务标题'), '截图中的登录问题');
    const file = new File(['png'], '微信截图.png', { type: 'image/png' });
    const form = dialog.querySelector('form') as HTMLFormElement;
    fireEvent.paste(form, { clipboardData: { items: [{ kind: 'file', getAsFile: () => file }], files: [file] } });
    expect(uploadTaskImage).not.toHaveBeenCalled();
    await interaction.click(within(dialog).getByRole('button', { name: '上传原图' }));
    await waitFor(() => expect(uploadTaskImage).toHaveBeenCalledTimes(1));
    expect(uploadTaskImage.mock.calls[0][1]).toBe(file);
    await within(dialog).findByText(/已上传/);
    await waitFor(() => expect((within(dialog).getByRole('button', { name: '创建任务' }) as HTMLButtonElement).disabled).toBe(false));
    await interaction.click(within(dialog).getByRole('button', { name: '创建任务' }));
    await waitFor(() => expect(createTask).toHaveBeenCalledWith('7', expect.objectContaining({
      title: '截图中的登录问题', image_ids: ['img-paste'],
    })));
  });

  it('上传失败时阻止提交，重试成功后使用同一图片创建任务', async () => {
    const uploadTaskImage = vi.fn()
      .mockRejectedValueOnce(new ApiError('图片上传失败，请重试。', 500))
      .mockResolvedValueOnce({ ...newImage, id: 'img-retry' } as TaskImage);
    const createTask = vi.fn(async (): Promise<Task> => ({ ...baseTask, images: [{ ...newImage, id: 'img-retry' }] }));
    const api = makeTasksApi({ uploadTaskImage, createTask });
    const interaction = userEvent.setup();
    render(<ProjectTasks api={api} projectId="7" projectArchived={false} currentUserId="1" onSessionExpired={vi.fn()} />);
    await screen.findByText(/项目中还没有任务/);
    await interaction.click(screen.getByRole('button', { name: '新建任务' }));
    const dialog = screen.getByRole('dialog');
    await interaction.type(within(dialog).getByLabelText('任务标题'), '上传重试任务');
    const input = dialog.querySelector('input[type="file"]') as HTMLInputElement;
    await interaction.upload(input, new File(['png'], 'retry.png', { type: 'image/png' }));
    await interaction.click(within(dialog).getByRole('button', { name: '上传原图' }));
    await within(dialog).findByText('上传失败');
    const blocked = within(dialog).getByRole('button', { name: '请处理失败图片' }) as HTMLButtonElement;
    expect(blocked.disabled).toBe(true);
    expect(createTask).not.toHaveBeenCalled();
    await interaction.click(within(dialog).getByRole('button', { name: '重试上传：retry.png' }));
    await waitFor(() => expect(uploadTaskImage).toHaveBeenCalledTimes(2));
    await within(dialog).findByText(/已上传/);
    await interaction.click(within(dialog).getByRole('button', { name: '创建任务' }));
    await waitFor(() => expect(createTask).toHaveBeenCalledWith('7', expect.objectContaining({ image_ids: ['img-retry'] })));
  });

  it('拒绝不支持的文件格式，并支持拖拽合法图片上传和移除未引用草稿', async () => {
    const uploadTaskImage = vi.fn(async (_projectId: string, file: File): Promise<TaskImage> => ({ ...newImage, id: 'img-drop', original_name: file.name }));
    const deleteTaskImage = vi.fn(async () => undefined);
    const api = makeTasksApi({ uploadTaskImage, deleteTaskImage });
    const interaction = userEvent.setup();
    const { container } = render(<ProjectTasks api={api} projectId="7" projectArchived={false} currentUserId="1" onSessionExpired={vi.fn()} />);
    await screen.findByText(/项目中还没有任务/);
    await interaction.click(screen.getByRole('button', { name: '新建任务' }));
    const dialog = screen.getByRole('dialog');
    const dropzone = dialog.querySelector('.image-dropzone') as HTMLElement;
    fireEvent.drop(dropzone, { dataTransfer: { files: [new File(['text'], 'notes.txt', { type: 'text/plain' })] } });
    expect((await within(dialog).findByRole('alert')).textContent).toContain('不是支持的图片格式');
    expect(uploadTaskImage).not.toHaveBeenCalled();
    const dropped = new File(['png'], 'drag-shot.png', { type: 'image/png' });
    fireEvent.drop(dropzone, { dataTransfer: { files: [dropped] } });
    await interaction.click(within(dialog).getByRole('button', { name: '上传原图' }));
    await waitFor(() => expect(uploadTaskImage).toHaveBeenCalledWith('7', dropped));
    await within(dialog).findByText(/已上传/);
    await interaction.click(within(dialog).getByRole('button', { name: '移除图片：drag-shot.png' }));
    await waitFor(() => expect(deleteTaskImage).toHaveBeenCalledWith('img-drop'));
    expect((within(dialog).getByRole('button', { name: '创建任务' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('任务详情支持图片放大预览和下载原图，编辑时可增删图片', async () => {
    const taskWithImage: Task = { ...baseTask, images: [existingImage] };
    const uploadTaskImage = vi.fn(async (): Promise<TaskImage> => ({ ...newImage, id: 'img-edit' }));
    const updateTask = vi.fn(async (_taskId: string, input: { image_ids?: string[] }): Promise<Task> => ({
      ...taskWithImage, version: 6, images: input.image_ids?.includes('img-edit') ? [{ ...newImage, id: 'img-edit' }] : [],
    }));
    const getTaskImageBlob = vi.fn(async () => new Blob(['image-bytes'], { type: 'image/png' }));
    const api = makeTasksApi({ getTask: vi.fn(async () => taskWithImage), uploadTaskImage, updateTask, getTaskImageBlob });
    const interaction = userEvent.setup();
    render(<TaskDetailView api={api} taskId="31" currentUserId="1" onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    await screen.findByRole('heading', { name: '修复登录失效问题' });
    await interaction.click(await screen.findByRole('button', { name: '预览图片：existing.png' }));
    const lightbox = screen.getByRole('dialog', { name: '图片预览：existing.png' });
    await interaction.click(within(lightbox).getByRole('button', { name: '下载原图' }));
    await waitFor(() => expect(getTaskImageBlob).toHaveBeenCalledWith('img-existing', true));
    await interaction.click(within(lightbox).getByRole('button', { name: '关闭图片预览' }));
    await interaction.click(screen.getByRole('button', { name: '编辑任务' }));
    const editDialog = screen.getByRole('dialog');
    const input = editDialog.querySelector('input[type="file"]') as HTMLInputElement;
    await interaction.upload(input, new File(['png'], 'new-shot.png', { type: 'image/png' }));
    await interaction.click(within(editDialog).getByRole('button', { name: '上传原图' }));
    await within(editDialog).findByText(/已上传/);
    await interaction.click(within(editDialog).getByRole('button', { name: '移除图片：existing.png' }));
    await interaction.click(within(editDialog).getByRole('button', { name: '保存任务' }));
    await waitFor(() => expect(updateTask).toHaveBeenCalledWith('31', expect.objectContaining({ version: 5, image_ids: ['img-edit'] })));
  });

  it('归档项目中的任务保留图片查看，但不提供编辑入口创建标注副本', async () => {
    const archivedTask: Task = { ...baseTask, project_archived: true, can_edit: false, images: [existingImage] };
    const api = makeTasksApi({ getTask: vi.fn(async () => archivedTask) });
    render(<TaskDetailView api={api} taskId="31" currentUserId="1" onBack={vi.fn()} onSessionExpired={vi.fn()} />);
    await screen.findByRole('heading', { name: '修复登录失效问题' });
    expect(screen.getByText('项目已归档，任务、资料和讨论均为只读。')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '编辑任务' })).toBeNull();
    expect(screen.getByRole('button', { name: '预览图片：existing.png' })).toBeTruthy();
  });

  it('全局截图快速建任务在上传后若创建失败会复用已上传图片重试', async () => {
    const project: Project = {
      id: '7', name: '支付平台', description: '项目', archived: false, is_project_admin: true, can_manage: true,
      member_count: 1, repository_count: 0, unfinished_task_count: 0, created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z',
    };
    const projectsApi = { listProjects: vi.fn(async () => ({ items: [project], total: 1, page: 1, page_size: 100 })) } as unknown as ProjectsApi;
    const uploadTaskImage = vi.fn(async (): Promise<TaskImage> => ({ ...newImage, id: 'img-quick' }));
    const createTask = vi.fn()
      .mockRejectedValueOnce(new ApiError('创建超时，请重试。', 500))
      .mockResolvedValueOnce({ ...baseTask, id: '33', number: 'FD-000033', images: [{ ...newImage, id: 'img-quick' }] } as Task);
    const tasksApi = makeTasksApi({ uploadTaskImage, createTask });
    const onCreated = vi.fn();
    const interaction = userEvent.setup();
    render(<QuickScreenshotTask projectsApi={projectsApi} tasksApi={tasksApi} file={new File(['png'], '屏幕截图.png', { type: 'image/png' })} onClose={vi.fn()} onCreated={onCreated} onSessionExpired={vi.fn()} />);
    const dialog = await screen.findByRole('dialog');
    await waitFor(() => expect((within(dialog).getByLabelText('所属项目') as HTMLSelectElement).value).toBe('7'));
    await interaction.type(within(dialog).getByLabelText('任务标题'), '截图中的崩溃');
    await interaction.click(within(dialog).getByRole('button', { name: '创建任务' }));
    expect((await within(dialog).findByRole('alert')).textContent).toContain('创建超时');
    expect(uploadTaskImage).toHaveBeenCalledTimes(1);
    await interaction.click(within(dialog).getByRole('button', { name: '创建任务' }));
    await waitFor(() => expect(onCreated).toHaveBeenCalledTimes(1));
    expect(uploadTaskImage).toHaveBeenCalledTimes(1);
    expect(createTask).toHaveBeenCalledTimes(2);
    expect(createTask.mock.calls[1][1]).toMatchObject({ title: '截图中的崩溃', image_ids: ['img-quick'] });
  });

  it('截图快速建任务可选择当前项目标签，切换项目后清空已选标签', async () => {
    const makeProject = (id: string, name: string): Project => ({
      id, name, description: '项目', archived: false, is_project_admin: true, can_manage: true,
      member_count: 1, repository_count: 0, unfinished_task_count: 0, created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z',
    });
    const projectsApi = { listProjects: vi.fn(async () => ({ items: [makeProject('7', '支付平台'), makeProject('8', '设计中心')], total: 2, page: 1, page_size: 100 })) } as unknown as ProjectsApi;
    const listTaskLabels = vi.fn(async (projectId: string) => projectId === '7' ? [{ id: 'l1', name: '紧急跟进' }] : [{ id: 'l2', name: '设计评审' }]);
    const createTask = vi.fn(async (_projectId: string, input: { label_ids?: string[] }): Promise<Task> => ({ ...baseTask, labels: input.label_ids?.includes('l2') ? [{ id: 'l2', name: '设计评审' }] : [] }));
    const tasksApi = makeTasksApi({ listTaskLabels, createTask });
    const interaction = userEvent.setup();
    render(<QuickScreenshotTask projectsApi={projectsApi} tasksApi={tasksApi} file={new File(['png'], '屏幕截图.png', { type: 'image/png' })} onClose={vi.fn()} onCreated={vi.fn()} onSessionExpired={vi.fn()} />);
    const dialog = await screen.findByRole('dialog');
    await waitFor(() => expect((within(dialog).getByLabelText('所属项目') as HTMLSelectElement).value).toBe('7'));
    const urgent = await within(dialog).findByRole('checkbox', { name: '紧急跟进' }) as HTMLInputElement;
    await interaction.click(urgent);
    expect(urgent.checked).toBe(true);
    await interaction.selectOptions(within(dialog).getByLabelText('所属项目'), '8');
    expect(await within(dialog).findByRole('checkbox', { name: '设计评审' })).toBeTruthy();
    expect(within(dialog).queryByRole('checkbox', { name: '紧急跟进' })).toBeNull();
    const review = within(dialog).getByRole('checkbox', { name: '设计评审' }) as HTMLInputElement;
    expect(review.checked).toBe(false);
    await interaction.click(review);
    await interaction.type(within(dialog).getByLabelText('任务标题'), '设计稿标注不清');
    await interaction.click(within(dialog).getByRole('button', { name: '创建任务' }));
    await waitFor(() => expect(createTask).toHaveBeenCalledWith('8', expect.objectContaining({ title: '设计稿标注不清', label_ids: ['l2'] })));
  });
});
