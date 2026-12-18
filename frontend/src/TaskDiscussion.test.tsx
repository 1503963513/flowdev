// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {
  CreateCommentInput, Task, TaskComment, TaskCommentPage, TaskHistoryPage, TaskImage, TaskPage, TasksApi, TaskUser, UpdateCommentInput,
} from './api';
import TaskDiscussion from './TaskDiscussion';
import TaskDetailView from './TaskDetail';
import TaskHistory from './TaskHistory';
import { deliverCapturedScreenshot } from './screenshotShortcut';

const admin: TaskUser = { id: '1', username: 'admin', display_name: '管理员', active: true };
const bob: TaskUser = { id: '8', username: 'bob', display_name: '李四', active: true };
const carol: TaskUser = { id: '9', username: 'carol', display_name: '王五', active: true };

const existingImage: TaskImage = {
  id: 'img-existing', project_id: '7', task_id: null, original_name: 'existing.png', mime_type: 'image/png', size: 2048,
  created_at: '2026-12-17T08:30:00Z',
};
const commentImage: TaskImage = {
  id: 'img-comment', project_id: '7', task_id: null, original_name: 'problem.png', mime_type: 'image/png', size: 4096,
  created_at: '2026-12-17T09:10:00Z',
};
const newImage: TaskImage = {
  id: 'img-c1', project_id: '7', task_id: null, original_name: '微信截图.png', mime_type: 'image/png', size: 4096,
  created_at: '2026-12-17T09:10:00Z',
};

const ownComment: TaskComment = {
  id: 'c-own', task_id: '31', author: admin, content: '我补充一下复现环境。', images: [commentImage], version: 1,
  edited_at: null, deleted: false, deleted_by: null, deleted_at: null, can_edit: true, can_delete: true,
  created_at: '2026-12-17T09:00:00Z', updated_at: '2026-12-17T09:00:00Z',
};
const otherComment: TaskComment = {
  id: 'c-other', task_id: '31', author: carol, content: '这是我之前排查的结果。', images: [], version: 1,
  edited_at: null, deleted: false, deleted_by: null, deleted_at: null, can_edit: false, can_delete: true,
  created_at: '2026-12-17T08:50:00Z', updated_at: '2026-12-17T08:50:00Z',
};
const deletedComment: TaskComment = {
  id: 'c-deleted', task_id: '31', author: bob, content: '', images: [], version: 3,
  edited_at: null, deleted: true, deleted_by: admin, deleted_at: '2026-12-17T09:20:00Z', can_edit: false, can_delete: false,
  created_at: '2026-12-17T08:40:00Z', updated_at: '2026-12-17T09:20:00Z',
};

const emptyTaskPage: TaskPage = { items: [], total: 0, page: 1, page_size: 10 };
const emptyHistory: TaskHistoryPage = { items: [], total: 0, page: 1, page_size: 20 };
const baseTask: Task = {
  id: '31', number: 'FD-000031', project_id: '7', project_name: '支付平台', project_archived: false,
  title: '修复登录失效问题', description: '复现步骤：重新打开客户端后登录状态丢失。', priority: 'high', status: 'pending', due_at: null,
  creator: admin, assignee: null, version: 5, overdue: false, can_edit: true, can_assign: true, can_claim: false,
  can_start: false, can_submit: false, can_transfer: false, can_accept: false, can_reject: false,
  can_cancel: true, can_reopen: false, images: [], created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z',
};

function commentPage(items: TaskComment[], total = items.length, page = 1, pageSize = 20): TaskCommentPage {
  return { items, total, page, page_size: pageSize };
}

function makeApi(overrides: Partial<TasksApi> = {}): TasksApi {
  const unset = vi.fn(async () => { throw new Error('unexpected call'); });
  return {
    listProjectTasks: vi.fn(async () => emptyTaskPage),
    listMyTasks: vi.fn(async () => emptyTaskPage),
    createTask: unset as unknown as TasksApi['createTask'],
    getTask: unset as unknown as TasksApi['getTask'],
    updateTask: unset as unknown as TasksApi['updateTask'],
    assignTask: unset as unknown as TasksApi['assignTask'],
    claimTask: unset as unknown as TasksApi['claimTask'],
    startTask: unset as unknown as TasksApi['startTask'],
    submitTask: unset as unknown as TasksApi['submitTask'],
    transferTask: unset as unknown as TasksApi['transferTask'],
    acceptTask: unset as unknown as TasksApi['acceptTask'],
    rejectTask: unset as unknown as TasksApi['rejectTask'],
    cancelTask: unset as unknown as TasksApi['cancelTask'],
    reopenTask: unset as unknown as TasksApi['reopenTask'],
    listTaskHistory: vi.fn(async () => emptyHistory),
    listTaskComments: vi.fn(async () => commentPage([])),
    createTaskComment: unset as unknown as TasksApi['createTaskComment'],
    updateTaskComment: unset as unknown as TasksApi['updateTaskComment'],
    deleteTaskComment: unset as unknown as TasksApi['deleteTaskComment'],
    listAssignableMembers: vi.fn(async () => [admin, bob, carol]),
    getImagePolicy: vi.fn(async () => ({ max_bytes: 20 * 1024 * 1024, max_per_upload: 10, max_per_task: 50, max_per_comment: 10, allowed_types: ['image/png', 'image/jpeg', 'image/gif', 'image/webp'] })),
    uploadTaskImage: vi.fn(async (_projectId: string, file: File): Promise<TaskImage> => ({ ...newImage, original_name: file.name || newImage.original_name, size: file.size })),
    getTaskImageBlob: vi.fn(async () => new Blob(['image-bytes'], { type: 'image/png' })),
    deleteTaskImage: vi.fn(async () => undefined),
    ...overrides,
  };
}

describe('任务讨论', () => {
  beforeEach(() => {
    let counter = 0;
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, writable: true, value: vi.fn(() => `blob:flowdev-comment-${counter += 1}`) });
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, writable: true, value: vi.fn() });
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it('展示文字、鉴权图片和已删除占位，并按服务端权限提供本人编辑与管理员删除', async () => {
    const api = makeApi({ listTaskComments: vi.fn(async () => commentPage([ownComment, otherComment, deletedComment], 3)) });
    render(<TaskDiscussion api={api} taskId="31" projectId="7" projectArchived={false} currentUserId={admin.id} refreshToken="5:0" onSessionExpired={vi.fn()} />);

    expect(await screen.findByText('我补充一下复现环境。')).toBeTruthy();
    const own = document.querySelector('[data-comment-id="c-own"]') as HTMLElement;
    const other = document.querySelector('[data-comment-id="c-other"]') as HTMLElement;
    const deleted = document.querySelector('[data-comment-id="c-deleted"]') as HTMLElement;
    expect(within(own).getByRole('button', { name: '编辑' })).toBeTruthy();
    expect(within(own).getByRole('button', { name: '删除' })).toBeTruthy();
    expect(within(other).queryByRole('button', { name: '编辑' })).toBeNull();
    expect(within(other).getByRole('button', { name: '删除' })).toBeTruthy();
    expect(await within(own).findByAltText('problem.png')).toBeTruthy();
    expect(deleted.textContent).toContain('该评论已删除。');
    expect(deleted.textContent).toContain('删除人：管理员');
    expect(screen.queryByText('不应显示的已删除内容')).toBeNull();

    const user = userEvent.setup();
    await user.click(within(own).getByRole('button', { name: '预览图片：problem.png' }));
    const lightbox = await screen.findByRole('dialog', { name: '图片预览：problem.png' });
    expect(within(lightbox).getByRole('button', { name: '下载原图' })).toBeTruthy();
    await user.click(within(lightbox).getByRole('button', { name: '关闭图片预览' }));
    expect(deliverCapturedScreenshot(new File(['png'], '空闲截图.png', { type: 'image/png' }))).toBe(false);
  });

  it('发表评论时支持全局截图追加到当前草稿，等待上传完成后携带图片提交', async () => {
    let resolveUpload: (image: TaskImage) => void = () => undefined;
    const uploadTaskImage = vi.fn((_projectId: string, _file: File) => new Promise<TaskImage>(resolve => { resolveUpload = resolve; }));
    let published = false;
    const createdComment: TaskComment = { ...ownComment, id: 'c-new', content: '补充复现步骤', images: [newImage], can_edit: true };
    const listTaskComments = vi.fn(async () => published ? commentPage([createdComment], 1) : commentPage([]));
    const createTaskComment = vi.fn(async (_taskId: string, _input: CreateCommentInput): Promise<TaskComment> => { published = true; return createdComment; });
    const onChanged = vi.fn();
    const api = makeApi({ uploadTaskImage, listTaskComments, createTaskComment });
    const user = userEvent.setup();
    render(<TaskDiscussion api={api} taskId="31" projectId="7" projectArchived={false} currentUserId={admin.id} refreshToken="5:0" onSessionExpired={vi.fn()} onChanged={onChanged} />);

    expect(await screen.findByText(/还没有评论/)).toBeTruthy();
    await user.type(screen.getByLabelText('发表评论'), '补充复现步骤');
    const screenshot = new File(['png'], '截图-评论草稿.png', { type: 'image/png' });
    await waitFor(() => expect(deliverCapturedScreenshot(screenshot)).toBe(true));
    await waitFor(() => expect(uploadTaskImage).toHaveBeenCalledTimes(1));
    expect(uploadTaskImage.mock.calls[0][0]).toBe('7');
    expect(uploadTaskImage.mock.calls[0][1].name).toBe('截图-评论草稿.png');
    const uploading = await screen.findByRole('button', { name: '图片上传中…' }) as HTMLButtonElement;
    expect(uploading.disabled).toBe(true);
    resolveUpload({ ...newImage, id: 'img-c1', original_name: '截图-评论草稿.png' });
    await screen.findByText(/已上传/);
    const publish = await screen.findByRole('button', { name: '发布评论' }) as HTMLButtonElement;
    await waitFor(() => expect(publish.disabled).toBe(false));
    await user.click(publish);

    await waitFor(() => expect(createTaskComment).toHaveBeenCalledWith('31', { content: '补充复现步骤', image_ids: ['img-c1'] }));
    expect(await screen.findByText('评论已发布。')).toBeTruthy();
    expect(await screen.findByText('补充复现步骤')).toBeTruthy();
    expect((screen.getByLabelText('发表评论') as HTMLTextAreaElement).value).toBe('');
    expect(screen.queryByText(/已上传/)).toBeNull();
    await waitFor(() => expect(onChanged).toHaveBeenCalledTimes(1));
  });

  it('评论图片上传失败时阻止发布，重试成功后提交同一张图片并遵守评论图片上限', async () => {
    const uploadTaskImage = vi.fn()
      .mockRejectedValueOnce(new Error('上传失败'))
      .mockResolvedValueOnce({ ...newImage, id: 'img-retry', original_name: 'retry.png' } as TaskImage)
      .mockResolvedValueOnce({ ...newImage, id: 'img-second', original_name: 'second.png' } as TaskImage);
    const createTaskComment = vi.fn(async (): Promise<TaskComment> => ({ ...ownComment, id: 'c-retry', content: '', images: [{ ...newImage, id: 'img-retry' }] }));
    const api = makeApi({
      uploadTaskImage, createTaskComment,
      getImagePolicy: vi.fn(async () => ({ max_bytes: 20 * 1024 * 1024, max_per_upload: 10, max_per_task: 50, max_per_comment: 1, allowed_types: ['image/png', 'image/jpeg', 'image/gif', 'image/webp'] })),
    });
    const user = userEvent.setup();
    render(<TaskDiscussion api={api} taskId="31" projectId="7" projectArchived={false} currentUserId={admin.id} refreshToken="5:0" onSessionExpired={vi.fn()} />);
    await screen.findByText(/还没有评论/);
    const composer = screen.getByLabelText('发表评论').closest('form') as HTMLFormElement;
    const retryFile = new File(['png'], 'retry.png', { type: 'image/png' });
    fireEvent.paste(composer, { clipboardData: { items: [{ kind: 'file', getAsFile: () => retryFile }], files: [retryFile] } });
    expect((await screen.findAllByText('上传失败')).length).toBeGreaterThan(0);
    await waitFor(() => expect((screen.getByRole('button', { name: '请处理失败图片' }) as HTMLButtonElement).disabled).toBe(true));
    expect(createTaskComment).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: '重试上传：retry.png' }));
    await waitFor(() => expect(uploadTaskImage).toHaveBeenCalledTimes(2));
    await screen.findByText(/已上传/);
    await waitFor(() => expect((screen.getByRole('button', { name: '发布评论' }) as HTMLButtonElement).disabled).toBe(false));

    const secondFile = new File(['png'], 'second.png', { type: 'image/png' });
    fireEvent.paste(composer, { clipboardData: { items: [{ kind: 'file', getAsFile: () => secondFile }], files: [secondFile] } });
    expect((await screen.findByRole('alert')).textContent).toContain('每条评论最多 1 张图片');
    expect(uploadTaskImage).toHaveBeenCalledTimes(2);
    await user.click(screen.getByRole('button', { name: '发布评论' }));
    await waitFor(() => expect(createTaskComment).toHaveBeenCalledWith('31', { content: '', image_ids: ['img-retry'] }));
  });

  it('本人可编辑评论文字和图片并检测版本，删除后显示已删除占位且不再展示原文', async () => {
    let current: TaskComment = { ...ownComment, images: [existingImage] };
    const updatedComment: TaskComment = {
      ...current, content: '更新后的内容', images: [{ ...newImage, id: 'img-edit', original_name: '编辑截图.png' }], version: 2,
      edited_at: '2026-12-17T09:30:00Z', updated_at: '2026-12-17T09:30:00Z',
    };
    const removedComment: TaskComment = {
      ...updatedComment, content: '', images: [], version: 3, deleted: true, deleted_by: admin, deleted_at: '2026-12-17T09:40:00Z',
      can_edit: false, can_delete: false, updated_at: '2026-12-17T09:40:00Z',
    };
    const listTaskComments = vi.fn(async () => commentPage([current], 1));
    const uploadTaskImage = vi.fn(async (_projectId: string, _file: File): Promise<TaskImage> => ({ ...newImage, id: 'img-edit', original_name: '编辑截图.png' }));
    const updateTaskComment = vi.fn(async (_taskId: string, _commentId: string, input: UpdateCommentInput): Promise<TaskComment> => {
      current = { ...current, content: input.content ?? current.content, images: (input.image_ids ?? []).map(() => updatedComment.images[0]), version: 2, edited_at: updatedComment.edited_at! };
      return current;
    });
    const deleteTaskComment = vi.fn(async (): Promise<TaskComment> => { current = removedComment; return removedComment; });
    const onChanged = vi.fn();
    const api = makeApi({ listTaskComments, uploadTaskImage, updateTaskComment, deleteTaskComment });
    const user = userEvent.setup();
    render(<TaskDiscussion api={api} taskId="31" projectId="7" projectArchived={false} currentUserId={admin.id} refreshToken="5:0" onSessionExpired={vi.fn()} onChanged={onChanged} />);

    await screen.findByText('我补充一下复现环境。');
    await user.click(screen.getByRole('button', { name: '编辑' }));
    const editor = screen.getByLabelText('编辑评论') as HTMLTextAreaElement;
    expect(editor.value).toBe('我补充一下复现环境。');
    await user.clear(editor);
    await user.type(editor, '更新后的内容');
    await user.click(screen.getByRole('button', { name: '移除图片：existing.png' }));
    const editScreenshot = new File(['png'], '编辑截图.png', { type: 'image/png' });
    await waitFor(() => expect(deliverCapturedScreenshot(editScreenshot)).toBe(true));
    await waitFor(() => expect(uploadTaskImage).toHaveBeenCalledTimes(1));
    expect(uploadTaskImage.mock.calls[0][0]).toBe('7');
    await screen.findByText(/已上传/);
    await user.click(screen.getByRole('button', { name: '保存评论' }));
    await waitFor(() => expect(updateTaskComment).toHaveBeenCalledWith('31', 'c-own', {
      content: '更新后的内容', image_ids: ['img-edit'], version: 1,
    }));
    expect(await screen.findByText('更新后的内容')).toBeTruthy();
    expect(screen.getByText('已编辑')).toBeTruthy();
    expect(await screen.findByText('评论已更新。')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '删除' }));
    const confirm = screen.getByRole('group', { name: '确认删除评论' });
    await user.click(within(confirm).getByRole('button', { name: '确认删除' }));
    await waitFor(() => expect(deleteTaskComment).toHaveBeenCalledWith('31', 'c-own'));
    expect(await screen.findByText('该评论已删除。')).toBeTruthy();
    expect(screen.getByText(/删除人：管理员/)).toBeTruthy();
    expect(screen.queryByText('更新后的内容')).toBeNull();
    expect(screen.queryByText('我补充一下复现环境。')).toBeNull();
    expect(document.querySelector('[data-comment-id="c-own"] img')).toBeNull();
    await waitFor(() => expect(onChanged).toHaveBeenCalledTimes(2));
  });

  it('已归档项目中的讨论保持只读，不显示发布、编辑或删除入口', async () => {
    const api = makeApi({ listTaskComments: vi.fn(async () => commentPage([ownComment], 1)) });
    render(<TaskDiscussion api={api} taskId="31" projectId="7" projectArchived currentUserId={admin.id} refreshToken="5:0" onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('我补充一下复现环境。')).toBeTruthy();
    expect(screen.getByText('项目已归档，讨论当前为只读。')).toBeTruthy();
    expect(screen.queryByLabelText('发表评论')).toBeNull();
    expect(screen.queryByRole('button', { name: '编辑' })).toBeNull();
    expect(screen.queryByRole('button', { name: '删除' })).toBeNull();
    expect(deliverCapturedScreenshot(new File(['png'], '归档截图.png', { type: 'image/png' }))).toBe(false);
  });

  it('任务详情整合讨论与历史，评论发布后同步刷新处理记录', async () => {
    let published = false;
    const createdComment: TaskComment = { ...ownComment, id: 'c-detail', content: '任务详情中的新评论', images: [], can_delete: true };
    const listTaskComments = vi.fn(async () => published ? commentPage([createdComment], 1) : commentPage([]));
    const createTaskComment = vi.fn(async (): Promise<TaskComment> => { published = true; return createdComment; });
    const listTaskHistory = vi.fn(async () => emptyHistory);
    const api = makeApi({ getTask: vi.fn(async () => baseTask), listTaskComments, createTaskComment, listTaskHistory });
    const onChanged = vi.fn();
    const user = userEvent.setup();
    render(<TaskDetailView api={api} taskId="31" currentUserId={admin.id} onBack={vi.fn()} onSessionExpired={vi.fn()} onChanged={onChanged} />);

    await screen.findByText('修复登录失效问题');
    expect(await screen.findByText(/还没有评论/)).toBeTruthy();
    await waitFor(() => expect(listTaskHistory).toHaveBeenCalledTimes(1));
    await user.type(screen.getByLabelText('发表评论'), '任务详情中的新评论');
    await user.click(screen.getByRole('button', { name: '发布评论' }));
    await waitFor(() => expect(createTaskComment).toHaveBeenCalledWith('31', { content: '任务详情中的新评论', image_ids: [] }));
    expect(await screen.findByText('任务详情中的新评论')).toBeTruthy();
    await waitFor(() => expect(listTaskHistory).toHaveBeenCalledTimes(2));
    expect(onChanged).toHaveBeenCalled();
  });

  it('任务历史按时间线描述评论发布、修改和删除事件', async () => {
    const api = makeApi({ listTaskHistory: vi.fn(async () => ({
      items: [
        { id: 'h4', task_id: '31', actor_id: admin.id, actor_username: admin.username, actor_name: admin.display_name, action: 'comment.deleted', details: { comment_id: '61' }, created_at: '2026-12-17T10:04:00Z' },
        { id: 'h3', task_id: '31', actor_id: bob.id, actor_username: bob.username, actor_name: bob.display_name, action: 'comment.updated', details: { comment_id: '61', changes: { content: true, images: { added: 1, removed: 2 } } }, created_at: '2026-12-17T10:03:00Z' },
        { id: 'h2', task_id: '31', actor_id: bob.id, actor_username: bob.username, actor_name: bob.display_name, action: 'comment.updated', details: { comment_id: '61', changes: { images: { added: 0, removed: 0 } } }, created_at: '2026-12-17T10:02:00Z' },
        { id: 'h1', task_id: '31', actor_id: bob.id, actor_username: bob.username, actor_name: bob.display_name, action: 'comment.created', details: { comment_id: '61' }, created_at: '2026-12-17T10:01:00Z' },
      ], total: 4, page: 1, page_size: 20,
    })) });
    render(<TaskHistory api={api} taskId="31" refreshToken="5:1" onSessionExpired={vi.fn()} />);
    expect(await screen.findByText(/发表了评论/)).toBeTruthy();
    expect(screen.getByText(/修改了评论：文字内容；添加了 1 张图片；移除了 2 张图片/)).toBeTruthy();
    expect(screen.getByText(/修改了评论：图片/)).toBeTruthy();
    expect(screen.getByText(/删除了评论/)).toBeTruthy();
  });

  it('任务历史说明成员离开后的未分派、待验收转交及处理原因', async () => {
    const api = makeApi({ listTaskHistory: vi.fn(async () => ({
      items: [
        { id: 'h3', task_id: '31', actor_id: admin.id, actor_username: admin.username, actor_name: admin.display_name, action: 'task.member_removed', details: { removed_user_id: '8', from_status: 'in_progress', to_status: 'pending', reason: 'account_disabled' }, created_at: '2026-12-17T10:03:00Z' },
        { id: 'h2', task_id: '31', actor_id: admin.id, actor_username: admin.username, actor_name: admin.display_name, action: 'task.member_removed', details: { removed_display_name: '李四', new_assignee_display_name: '王管理', from_status: 'pending_acceptance', to_status: 'pending_acceptance', reason: 'project_member_removed' }, created_at: '2026-12-17T10:02:00Z' },
        { id: 'h1', task_id: '31', actor_id: admin.id, actor_username: admin.username, actor_name: admin.display_name, action: 'task.member_removed', details: { removed_username: 'bob', from_status: 'pending', to_status: 'pending', reason: 'project_member_removed' }, created_at: '2026-12-17T10:01:00Z' },
      ], total: 3, page: 1, page_size: 20,
    })) });
    render(<TaskHistory api={api} taskId="31" refreshToken="5:1" onSessionExpired={vi.fn()} />);
    expect(await screen.findByText(/原负责人离开项目后，处理中的任务已设为未分派并回到待处理/)).toBeTruthy();
    expect(screen.getByText(/李四离开项目后，待验收任务已交给 王管理，并保持待验收/)).toBeTruthy();
    expect(screen.getByText(/bob离开项目后，任务已设为未分派并回到待处理/)).toBeTruthy();
    expect(screen.getByText(/原负责人账号已停用/)).toBeTruthy();
    expect(screen.getAllByText(/原负责人被移出项目/)).toHaveLength(2);
  });
});
