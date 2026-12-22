import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError, createTasksApi, taskRelationFrom } from './api';
import { taskErrorText } from './taskPresentation';

const other = { id: '32', number: 'FD-000032', title: '准备测试环境', status: 'in_progress', project_id: '7' };
const serverRelation = {
  id: '91', kind: 'blocked_by', role: 'blocked', state: 'waiting', task: other,
  created_by: { id: '1', username: 'admin', display_name: '管理员', active: true },
  created_at: '2026-12-21T08:00:00Z', can_remove: true,
};

afterEach(() => { vi.unstubAllGlobals(); vi.clearAllMocks(); });

describe('任务关系接口契约', () => {
  it('读取当前任务视角的双向关系，并归一动态依赖状态', async () => {
    const released = { ...serverRelation, id: '92', state: 'released', task: { ...other, id: '33', status: 'completed' } };
    const blocking = { ...serverRelation, id: '93', kind: 'blocks', role: 'blocking', state: 'waiting' };
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ items: [serverRelation, released, blocking], total: 3 }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    const items = await api.listTaskRelations?.('31');
    expect(items).toHaveLength(3);
    expect(items?.[0]).toMatchObject({ id: '91', type: 'blocked_by', dependency_state: 'waiting', can_remove: true, task: { id: '32', number: 'FD-000032', status: 'in_progress' } });
    expect(items?.[1]).toMatchObject({ type: 'blocked_by', dependency_state: 'resolved', task: { status: 'completed' } });
    expect(items?.[2]).toMatchObject({ type: 'blocks', dependency_state: 'none' });
    const call = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(call[0]).toBe('https://example.com/api/v1/tasks/31/relations');
    expect(call[1].method).toBe('GET');
    expect((call[1].headers as Record<string, string>).Authorization).toBe('Bearer secret-token');
  });

  it('以 kind 与 task_id 创建关系，解除关系时使用任务和关系编号', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify(serverRelation), { status: 201 }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    const created = await api.createTaskRelation?.('31', { task_id: '32', kind: 'blocked_by' });
    expect(created).toMatchObject({ id: '91', type: 'blocked_by', dependency_state: 'waiting', task: { id: '32' } });
    await api.deleteTaskRelation?.('31', '91');
    const createCall = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(new URL(createCall[0]).pathname).toBe('/api/v1/tasks/31/relations');
    expect(createCall[1].method).toBe('POST');
    expect(JSON.parse(String(createCall[1].body))).toEqual({ task_id: '32', kind: 'blocked_by' });
    const deleteCall = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(new URL(deleteCall[0]).pathname).toBe('/api/v1/tasks/31/relations/91');
    expect(deleteCall[1].method).toBe('DELETE');
  });

  it('普通关联不展示阻塞提示，取消的依赖需要确认', () => {
    expect(taskRelationFrom({ ...serverRelation, kind: 'related', role: 'related', state: 'related' }, '31')?.dependency_state).toBe('none');
    expect(taskRelationFrom({ ...serverRelation, state: 'cancelled', task: { ...other, status: 'cancelled' } }, '31')?.dependency_state).toBe('cancelled');
    expect(taskRelationFrom({ id: '94', kind: 'related', state: 'related', task: { ...other, id: '31' } }, '32')).toMatchObject({ type: 'related', task: { id: '31' } });
  });

  it('把循环、父子阻塞和重复关系错误转换为可操作提示', () => {
    for (const [code, expected] of [['task_relation_cycle', '循环阻塞'], ['task_relation_parent_child', '父子任务'], ['task_relation_duplicate', '已存在'], ['task_relation_cross_project', '同一个项目']] as const) {
      expect(taskErrorText(new ApiError('conflict', 409, code), '失败')).toContain(expected);
    }
  });
});
