import { afterEach, describe, expect, it, vi } from 'vitest';
import { createTasksApi } from './api';

const rawChecklist = {
  id: '101', task_id: '31', title: '发布前检查', version: 5,
  items: [{ id: '201', checklist_id: '101', title: '运行回归测试', completed: false, last_operator: { id: '1', username: 'admin', display_name: '管理员', active: true }, operated_at: '2026-12-21T08:00:00Z', position: 0, created_at: '2026-12-21T08:00:00Z' }],
  progress: { completed: 0, total: 1, percent: 0 }, created_at: '2026-12-21T08:00:00Z', updated_at: '2026-12-21T08:00:00Z',
};

afterEach(() => { vi.unstubAllGlobals(); vi.clearAllMocks(); });

describe('任务检查清单 API', () => {
  it('使用约定的清单与检查项路径、版本和确认参数', async () => {
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(json({ items: [rawChecklist] }))
      .mockResolvedValueOnce(json({ ...rawChecklist, id: '102', title: '发布复核', version: 1, items: [], progress: { completed: 0, total: 0, percent: 0 } }, 201))
      .mockResolvedValueOnce(json({ ...rawChecklist, title: '上线检查', version: 6 }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }))
      .mockResolvedValueOnce(json({ ...rawChecklist, items: [...rawChecklist.items, { ...rawChecklist.items[0], id: '202', title: '保存发布说明', position: 1 }], version: 7 }, 201))
      .mockResolvedValueOnce(json({ ...rawChecklist, items: [{ ...rawChecklist.items[0], completed: true }], version: 8 }))
      .mockResolvedValueOnce(json({ ...rawChecklist, items: [], version: 9 }))
      .mockResolvedValueOnce(json({ ...rawChecklist, items: [{ ...rawChecklist.items[0], position: 0 }], version: 10 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');

    const listed = await api.listTaskChecklists!('31');
    expect(listed).toHaveLength(1);
    expect(listed[0]).toMatchObject({ id: '101', title: '发布前检查', version: 5 });

    await api.createTaskChecklist!('31', { title: '发布复核' });
    await api.updateTaskChecklist!('31', '101', { title: '上线检查', version: 5 });
    await api.deleteTaskChecklist!('31', '101', { version: 6 });
    await api.createTaskChecklistItem!('31', '101', { title: '保存发布说明', version: 6 });
    await api.updateTaskChecklistItem!('31', '101', '201', { completed: true, version: 7 });
    await api.deleteTaskChecklistItem!('31', '101', '201', { version: 8 });
    await api.reorderTaskChecklistItems!('31', '101', { item_ids: ['201'], version: 9 });

    const calls = fetchMock.mock.calls as Array<[string, RequestInit]>;
    const path = (index: number) => new URL(calls[index][0]);
    expect(path(0).pathname).toBe('/api/v1/tasks/31/checklists');
    expect(calls[0][1].method).toBe('GET');
    expect(path(1).pathname).toBe('/api/v1/tasks/31/checklists');
    expect(calls[1][1].method).toBe('POST');
    expect(JSON.parse(String(calls[1][1].body))).toEqual({ title: '发布复核' });
    expect(path(2).pathname).toBe('/api/v1/tasks/31/checklists/101');
    expect(calls[2][1].method).toBe('PATCH');
    expect(JSON.parse(String(calls[2][1].body))).toEqual({ title: '上线检查', version: 5 });
    expect(path(3).pathname).toBe('/api/v1/tasks/31/checklists/101');
    expect(calls[3][1].method).toBe('DELETE');
    expect(path(3).searchParams.get('confirmed')).toBe('true');
    expect(path(3).searchParams.get('version')).toBe('6');
    expect(path(4).pathname).toBe('/api/v1/tasks/31/checklists/101/items');
    expect(calls[4][1].method).toBe('POST');
    expect(JSON.parse(String(calls[4][1].body))).toEqual({ title: '保存发布说明', version: 6 });
    expect(path(5).pathname).toBe('/api/v1/tasks/31/checklists/101/items/201');
    expect(calls[5][1].method).toBe('PATCH');
    expect(JSON.parse(String(calls[5][1].body))).toEqual({ completed: true, version: 7 });
    expect(path(6).pathname).toBe('/api/v1/tasks/31/checklists/101/items/201');
    expect(calls[6][1].method).toBe('DELETE');
    expect(path(6).searchParams.get('confirmed')).toBe('true');
    expect(path(6).searchParams.get('version')).toBe('8');
    expect(path(7).pathname).toBe('/api/v1/tasks/31/checklists/101/items/reorder');
    expect(calls[7][1].method).toBe('PATCH');
    expect(JSON.parse(String(calls[7][1].body))).toEqual({ item_ids: ['201'], version: 9 });
    expect(calls[0][1].headers).toMatchObject({ Authorization: 'Bearer secret-token' });
  });

  it('把检查清单并发冲突转换为可操作提示', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'checklist_conflict', message: 'conflict' }), { status: 409 })));
    const api = createTasksApi('https://example.com', 'secret-token');
    await expect(api.updateTaskChecklist!('31', '101', { title: '改名', version: 1 })).rejects.toMatchObject({
      status: 409, code: 'checklist_conflict', message: '检查清单已被其他人更新，请刷新后重试。',
    });
  });
});
