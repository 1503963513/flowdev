import { afterEach, describe, expect, it, vi } from 'vitest';
import { createProjectsApi, createTasksApi } from './api';

const systemTemplate = {
  id: '9', scope: 'system', project_id: null, title: '设计团队', version: 3,
  items: [{ id: '91', template_id: '9', title: '明确需求', position: 0 }, { id: '92', template_id: '9', title: '完成设计', position: 1 }],
  created_at: '2026-12-21T08:00:00Z', updated_at: '2026-12-21T09:00:00Z',
};
const projectTemplate = { ...systemTemplate, id: '19', scope: 'project', project_id: '7', title: '版本发布', version: 1, items: [{ id: '191', template_id: '19', title: '打包', position: 0 }] };

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

afterEach(() => { vi.unstubAllGlobals(); vi.clearAllMocks(); });

describe('检查清单模板 API', () => {
  it('系统与项目模板使用约定的字段、版本和确认删除参数', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(json({ items: [systemTemplate] }))
      .mockResolvedValueOnce(json({ items: [projectTemplate] }))
      .mockResolvedValueOnce(json(projectTemplate, 201))
      .mockResolvedValueOnce(json({ ...projectTemplate, title: '上线发布', version: 2, items: [...projectTemplate.items, { id: '192', template_id: '19', title: '发布', position: 1 }] }))
      .mockResolvedValueOnce(json({ ...projectTemplate, id: '20', items: systemTemplate.items }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createProjectsApi('https://example.com', 'secret-token');

    expect(await api.listSystemChecklistTemplates()).toEqual([expect.objectContaining({ id: '9', scope: 'system', title: '设计团队', version: 3, items: [expect.objectContaining({ id: '91', title: '明确需求' }), expect.objectContaining({ id: '92', title: '完成设计' })] })]);
    expect(await api.listProjectChecklistTemplates('7')).toEqual([expect.objectContaining({ id: '19', project_id: '7', scope: 'project', version: 1 })]);
    const created = await api.createProjectChecklistTemplate('7', { title: '版本发布', items: ['打包', '发布'] });
    const updated = await api.updateProjectChecklistTemplate('7', '19', { title: '上线发布', items: ['打包', '发布'], version: 1 });
    const copied = await api.copySystemChecklistTemplate('7', '9', 3);
    expect(created).toMatchObject({ id: '19', project_id: '7', scope: 'project', title: '版本发布', version: 1 });
    expect(created.items.map(item => item.title)).toEqual(['打包']);
    expect(updated).toMatchObject({ id: '19', scope: 'project', title: '上线发布', version: 2 });
    expect(updated.items.map(item => item.title)).toEqual(['打包', '发布']);
    expect(copied).toMatchObject({ id: '20', project_id: '7', scope: 'project', title: '版本发布' });
    expect(copied.items.map(item => item.title)).toEqual(['明确需求', '完成设计']);
    await api.deleteProjectChecklistTemplate('7', '19', 2);
    await api.deleteSystemChecklistTemplate('9', 3);

    const calls = fetchMock.mock.calls as Array<[string, RequestInit]>;
    const path = (index: number) => new URL(calls[index][0]);
    expect(path(0).pathname).toBe('/api/v1/checklist-templates');
    expect(path(2).pathname).toBe('/api/v1/projects/7/checklist-templates');
    expect(calls[2][1].method).toBe('POST');
    expect(JSON.parse(String(calls[2][1].body))).toEqual({ title: '版本发布', items: ['打包', '发布'] });
    expect(path(3).pathname).toBe('/api/v1/projects/7/checklist-templates/19');
    expect(calls[3][1].method).toBe('PATCH');
    expect(JSON.parse(String(calls[3][1].body))).toEqual({ title: '上线发布', items: ['打包', '发布'], version: 1 });
    expect(path(4).pathname).toBe('/api/v1/projects/7/checklist-templates/copy');
    expect(JSON.parse(String(calls[4][1].body))).toEqual({ template_id: '9', source_template_id: '9', version: 3 });
    expect(path(5).pathname).toBe('/api/v1/projects/7/checklist-templates/19');
    expect(calls[5][1].method).toBe('DELETE');
    expect(path(5).searchParams.get('confirmed')).toBe('true');
    expect(path(5).searchParams.get('version')).toBe('2');
    expect(path(6).pathname).toBe('/api/v1/checklist-templates/9');
    expect(path(6).searchParams.get('confirmed')).toBe('true');
    expect(path(6).searchParams.get('version')).toBe('3');
    expect(calls[0][1].headers).toMatchObject({ Authorization: 'Bearer secret-token' });
  });

  it('任务可用模板由服务端按项目权限汇总，应用时携带来源与版本', async () => {
    const createdChecklist = { id: '31', task_id: '101', title: '设计团队', position: 0, version: 1, items: [], progress: { completed: 0, total: 2, percent: 0 } };
    const fetchMock = vi.fn().mockResolvedValueOnce(json({ items: [projectTemplate, systemTemplate] })).mockResolvedValueOnce(json(createdChecklist, 201));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    const available = await api.listTaskChecklistTemplates!('101');
    expect(available.map(item => `${item.scope}:${item.title}`)).toEqual(['project:版本发布', 'system:设计团队']);
    expect(await api.applyTaskChecklistTemplate!('101', { template_id: '9', template_scope: 'system', version: 3 })).toMatchObject({ id: '31', title: '设计团队' });
    const calls = fetchMock.mock.calls as Array<[string, RequestInit]>;
    expect(new URL(calls[0][0]).pathname).toBe('/api/v1/tasks/101/checklist-templates');
    expect(new URL(calls[1][0]).pathname).toBe('/api/v1/tasks/101/checklists/from-template');
    expect(JSON.parse(String(calls[1][1].body))).toEqual({ template_id: '9', template_scope: 'system', version: 3 });
  });

  it('system template create and update return the template even when it has no items', async () => {
    const emptyCreated = { ...systemTemplate, id: '41', title: 'Blank', version: 1, items: [] };
    const emptyUpdated = { ...emptyCreated, title: 'Blank renamed', version: 2 };
    const fetchMock = vi.fn().mockResolvedValueOnce(json(emptyCreated, 201)).mockResolvedValueOnce(json(emptyUpdated));
    vi.stubGlobal('fetch', fetchMock);
    const api = createProjectsApi('https://example.com', 'secret-token');
    expect(await api.createSystemChecklistTemplate({ title: 'Blank', items: [] })).toMatchObject({ id: '41', scope: 'system', title: 'Blank', version: 1, items: [] });
    expect(await api.updateSystemChecklistTemplate('41', { title: 'Blank renamed', items: [], version: 1 })).toMatchObject({ id: '41', scope: 'system', title: 'Blank renamed', version: 2, items: [] });
    const calls = fetchMock.mock.calls as Array<[string, RequestInit]>;
    expect(new URL(calls[0][0]).pathname).toBe('/api/v1/checklist-templates');
    expect(calls[0][1].method).toBe('POST');
    expect(new URL(calls[1][0]).pathname).toBe('/api/v1/checklist-templates/41');
    expect(calls[1][1].method).toBe('PATCH');
  });
})
