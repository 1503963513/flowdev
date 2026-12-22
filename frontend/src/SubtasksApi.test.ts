import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError, createTasksApi } from './api';
import { taskErrorText } from './taskPresentation';

const parentRef = { id: '31', number: 'FD-000031', title: '发布客户端', status: 'in_progress' };
const rawChild = {
  id: '32', number: 'FD-000032', project_id: '7', project_name: '支付平台', project_archived: false,
  title: '补充安装包验证', description: '', priority: 'high', status: 'pending', due_at: null,
  creator: { id: '1', username: 'admin', display_name: '管理员', active: true }, assignee: null,
  parent_task: parentRef, can_create_subtask: false, version: 1, overdue: false, images: [],
  created_at: '2026-12-21T08:00:00Z', updated_at: '2026-12-21T08:00:00Z',
};

afterEach(() => { vi.unstubAllGlobals(); vi.clearAllMocks(); });

describe('子任务接口契约', () => {
  it('通过父任务子资源创建独立子任务，保留可清空的继承字段并归一父任务引用', async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify(rawChild), { status: 201 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    const body = {
      title: '补充安装包验证', description: '', priority: 'high' as const,
      due_at: null, category_id: null, label_ids: [], assignee_id: '8',
    };
    const created = await api.createSubtask?.('31', body);
    expect(created?.parent).toEqual(parentRef);
    expect(created?.parent_task_id).toBe('31');
    expect(created?.can_create_subtask).toBe(false);
    const call = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(new URL(call[0]).pathname).toBe('/api/v1/tasks/31/subtasks');
    expect(call[1].method).toBe('POST');
    expect(JSON.parse(String(call[1].body))).toEqual(body);
  });

  it('读取子任务页并保留独立任务字段、父任务引用和状态', async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ items: [rawChild], total: 1, progress: { total: 1, effective: 1, remaining: 1, percent: 0 } }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    const items = await api.listSubtasks?.('31');
    expect(items).toHaveLength(1);
    expect(items?.[0]).toMatchObject({ id: '32', title: '补充安装包验证', priority: 'high', parent: parentRef, assignee: null });
    const call = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(call[0]).toBe('https://example.com/api/v1/tasks/31/subtasks');
    expect(call[1].method).toBe('GET');
  });

  it('项目与待办分页返回的子任务同样保留父任务标识', async () => {
    const page = { items: [rawChild], total: 1, page: 1, page_size: 10 };
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(page), { status: 200 })));
    const api = createTasksApi('https://example.com', 'secret-token');
    expect((await api.listProjectTasks('7')).items[0].parent?.number).toBe('FD-000031');
    expect((await api.listMyTasks({ scope: 'todo' })).items[0].parent?.id).toBe('31');
  });

  it('识别父任务阻塞和父任务锁定重开错误，给出可操作提示', async () => {
    const blocked = new ApiError('conflict', 409, 'parent_has_unfinished_subtasks');
    const locked = new ApiError('conflict', 409, 'parent_locked_for_subtask_reopen');
    expect(taskErrorText(blocked, '失败')).toContain('请先完成或取消这些子任务');
    expect(taskErrorText(locked, '失败')).toContain('请先退回或重新打开父任务');
  });
});
