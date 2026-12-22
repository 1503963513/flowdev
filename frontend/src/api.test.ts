// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError, apiRequest, createAccountsApi, createProjectsApi, createTasksApi, parseDisableImpact, parseUserPage } from './api';

describe('账号 API 契约', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('批量导入解析后端嵌套凭据并使用管理员令牌查询审计', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ credentials: [{ user: { id: '2', username: 'alice', display_name: '张三' }, temporary_password: 'temp-pass' }] }), { status: 201 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [], total: 0, page: 2, page_size: 20 }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createAccountsApi('https://example.com', 'admin-token');
    expect(await api.importUsers('username,display_name\nalice,张三')).toEqual([{ username: 'alice', display_name: '张三', temporary_password: 'temp-pass' }]);
    const [importUrl, importRequest] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(importUrl).toBe('https://example.com/api/v1/admin/users/import');
    expect(JSON.parse(String(importRequest.body))).toEqual({ csv: 'username,display_name\nalice,张三' });
    expect((importRequest.headers as Record<string, string>).Authorization).toBe('Bearer admin-token');
    await api.listAudit({ action: 'user.reset_password', page: 2, pageSize: 20 });
    const [auditUrl, auditRequest] = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(auditUrl).toBe('https://example.com/api/v1/admin/audit-logs?action=user.reset_password&page=2&page_size=20');
    expect((auditRequest.headers as Record<string, string>).Authorization).toBe('Bearer admin-token');
  });

  it('展示服务端校验错误，并把管理员保护错误转换为可操作提示', async () => {
    vi.stubGlobal('fetch', vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ error: 'validation_failed', fields: [{ line: 3, field: 'username', message: '登录名包含空白。' }, { line: 4, field: 'display_name', message: '显示名称为空。' }] }), { status: 422 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ error: 'last_system_admin', message: 'broken encoding' }), { status: 409 })));
    await expect(apiRequest('https://example.com', 'admin/users/import', { body: { csv: 'bad' }, token: 't' })).rejects.toMatchObject({ status: 422, message: '第 3 行：登录名包含空白。（另有 1 处需要修正）' });
    await expect(apiRequest('https://example.com', 'admin/users/2/role', { body: { is_system_admin: false }, token: 't' })).rejects.toMatchObject({ status: 409, code: 'last_system_admin', message: '至少需要保留一名有效的系统管理员。' });
  });

  it('按后端分页结构解析账号，并发送搜索、启用状态与分页参数', async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ items: [{ id: '2', username: 'alice', display_name: '张三', active: true, is_system_admin: false, must_change_password: true, temporary_password_expires_at: '2026-12-24T08:00:00Z', created_at: '2026-12-17T08:00:00Z' }], total: 101, page: 2, page_size: 50 }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createAccountsApi('https://example.com', 'secret-token');
    const result = await api.listUsers({ query: '张 三', active: true, page: 2, pageSize: 50 });
    expect(result.total).toBe(101);
    expect(result.items[0]).toMatchObject({ id: '2', display_name: '张三', active: true, must_change_password: true });
    const requestUrl = String((fetchMock.mock.calls[0] as unknown as [string])[0]);
    expect(requestUrl).toBe('https://example.com/api/v1/admin/users?q=%E5%BC%A0+%E4%B8%89&active=true&page=2&page_size=50');
    expect(parseUserPage({ users: [] }).items).toHaveLength(0);
  });

  it('无临时密码的异常响应不会被误判为创建成功', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ user: { id: '2', username: 'alice' } }), { status: 201 })));
    const api = createAccountsApi('https://example.com', 'secret-token');
    await expect(api.createUser({ username: 'alice', display_name: '张三', is_system_admin: false })).rejects.toBeInstanceOf(ApiError);
  });

  it('读取停用影响并在逐项交接请求中携带任务版本', async () => {
    const preview = { tasks: [{
      id: '101', number: 'FD-000101', project_id: '7', project_name: '支付平台', title: '修复支付回调',
      status: 'pending_acceptance', version: 4, candidates: [{ id: '9', username: 'bob', display_name: '李四' }],
    }] };
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify(preview), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ id: '8', active: false }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ id: '8', active: true }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createAccountsApi('https://example.com', 'secret-token');
    const impact = await api.getDisableImpact('8');
    expect(impact.tasks).toEqual([{
      id: '101', number: 'FD-000101', project_id: '7', project_name: '支付平台', title: '修复支付回调',
      status: 'pending_acceptance', version: 4, candidates: [{ id: '9', username: 'bob', display_name: '李四' }],
    }]);
    const previewCall = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(previewCall[0]).toBe('https://example.com/api/v1/admin/users/8/disable-impact');
    expect(previewCall[1].method).toBe('GET');
    expect((previewCall[1].headers as Record<string, string>).Authorization).toBe('Bearer secret-token');

    const options = { task_policy: 'manual' as const, assignments: [{ task_id: '101', version: 4, assignee_id: '9' }] };
    await api.setActive('8', false, options);
    const disableCall = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(disableCall[0]).toBe('https://example.com/api/v1/admin/users/8/disable');
    expect(disableCall[1].method).toBe('POST');
    expect(JSON.parse(String(disableCall[1].body))).toEqual(options);

    await api.setActive('8', true);
    const enableCall = fetchMock.mock.calls[2] as unknown as [string, RequestInit];
    expect(enableCall[0]).toBe('https://example.com/api/v1/admin/users/8/enable');
    expect(enableCall[1].method).toBe('POST');
    expect(enableCall[1].body).toBeUndefined();
  });

  it('拒绝缺少任务版本或结构异常的停用预览，避免误当成空清单', () => {
    const task = { id: '101', number: 'FD-000101', project_id: '7', project_name: '支付平台', title: '修复回调', status: 'pending', candidates: [] };
    expect(() => parseDisableImpact({ tasks: [task] }, '8')).toThrow('格式无效');
    expect(() => parseDisableImpact({ tasks: [{ ...task, version: 1 }, { ...task, id: '102', version: 1 }] }, '8')).not.toThrow();
    expect(() => parseDisableImpact({ tasks: [{ ...task, version: 1 }, { ...task, version: 1 }] }, '8')).toThrow('格式无效');
    expect(() => parseDisableImpact({ tasks: [{ ...task, version: 1, status: 'completed' }] }, '8')).toThrow('格式无效');
    expect(() => parseDisableImpact({}, '8')).toThrow('格式无效');
    expect(parseDisableImpact({ items: [] }, '8')).toEqual({ tasks: [] });
  });
});

describe('项目 API 契约', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('发送项目搜索分页、成员角色和仓库删除请求', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [{ id: '7', name: '支付平台', description: '结算', archived: false, is_project_admin: true, can_manage: true, member_count: 2, repository_count: 1, unfinished_task_count: 0, created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z' }], total: 13, page: 2, page_size: 12 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ project_role: 'project_admin', user_id: '8' }), { status: 200 }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [{ id: 'a1', actor_id: '1', actor_username: 'admin', actor_name: '管理员', action: 'project.updated', details: JSON.stringify({ changes: ['name'] }), created_at: '2026-12-17T09:00:00Z' }], total: 1, page: 1, page_size: 20 }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createProjectsApi('https://example.com', 'secret-token');
    const listed = await api.listProjects({ query: '支付平台', page: 2, pageSize: 12 });
    expect(listed.total).toBe(13);
    expect(listed.items[0]).toMatchObject({ id: '7', name: '支付平台', can_manage: true });
    const listUrl = String((fetchMock.mock.calls[0] as unknown as [string])[0]);
    expect(listUrl).toContain('/api/v1/projects?');
    expect(listUrl).toContain('page=2');
    expect(listUrl).toContain('page_size=12');

    await api.updateMember('7', '8', 'project_admin');
    const roleCall = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(roleCall[0]).toBe('https://example.com/api/v1/projects/7/members/8');
    expect(roleCall[1].method).toBe('PATCH');
    expect(JSON.parse(String(roleCall[1].body))).toEqual({ project_role: 'project_admin' });

    await api.deleteRepository('7', 'r 1');
    const deleteCall = fetchMock.mock.calls[2] as unknown as [string, RequestInit];
    expect(deleteCall[0]).toBe('https://example.com/api/v1/projects/7/repositories/r%201');
    expect(deleteCall[1].method).toBe('DELETE');

    const activity = await api.listActivity('7', { page: 1, pageSize: 20 });
    expect(activity.items[0]).toMatchObject({ action: 'project.updated', details: { changes: ['name'] } });
  });

  it('读取和管理项目分类，并在删除前查询影响及发送确认参数', async () => {
    const category = { id: 'c1', project_id: '7', name: '功能需求', task_count: 2, created_at: '2026-12-21T08:00:00Z', updated_at: '2026-12-21T08:00:00Z' };
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [category] }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ...category, id: 'c2', name: '缺陷问题', task_count: 0 }), { status: 201 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ...category, name: '产品需求' }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ category_id: 'c1', name: '产品需求', task_count: 2 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createProjectsApi('https://example.com', 'secret-token');
    expect(await api.listCategories('7')).toEqual([category]);
    expect((await api.addCategory('7', { name: '缺陷问题' })).name).toBe('缺陷问题');
    expect((await api.updateCategory('7', 'c1', { name: '产品需求' })).name).toBe('产品需求');
    expect(await api.getCategoryDeleteImpact('7', 'c1')).toEqual({ category_id: 'c1', name: '产品需求', task_count: 2 });
    await api.deleteCategory('7', 'c1');

    const calls = fetchMock.mock.calls as unknown as Array<[string, RequestInit]>;
    expect(calls.map(call => [new URL(call[0]).pathname, new URL(call[0]).search, call[1].method])).toEqual([
      ['/api/v1/projects/7/categories', '', 'GET'],
      ['/api/v1/projects/7/categories', '', 'POST'],
      ['/api/v1/projects/7/categories/c1', '', 'PATCH'],
      ['/api/v1/projects/7/categories/c1/impact', '', 'GET'],
      ['/api/v1/projects/7/categories/c1', '?confirmed=true', 'DELETE'],
    ]);
    expect(JSON.parse(String(calls[1][1].body))).toEqual({ name: '缺陷问题' });
    expect(JSON.parse(String(calls[2][1].body))).toEqual({ name: '产品需求' });
  });

  it('读取和管理项目标签，并在删除前查询影响及发送确认参数', async () => {
    const label = { id: 'l1', project_id: '7', name: '紧急跟进', task_count: 2, created_at: '2026-12-21T08:00:00Z', updated_at: '2026-12-21T08:00:00Z' };
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [label] }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ...label, id: 'l2', name: '客户反馈', task_count: 0 }), { status: 201 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ...label, name: '优先处理' }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ label_id: 'l1', name: '优先处理', task_count: 2 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createProjectsApi('https://example.com', 'secret-token');
    expect(await api.listLabels('7')).toEqual([label]);
    expect((await api.addLabel('7', { name: '客户反馈' })).name).toBe('客户反馈');
    expect((await api.updateLabel('7', 'l1', { name: '优先处理' })).name).toBe('优先处理');
    expect(await api.getLabelDeleteImpact('7', 'l1')).toEqual({ label_id: 'l1', name: '优先处理', task_count: 2 });
    await api.deleteLabel('7', 'l1');

    const calls = fetchMock.mock.calls as unknown as Array<[string, RequestInit]>;
    expect(calls.map(call => [new URL(call[0]).pathname, new URL(call[0]).search, call[1].method])).toEqual([
      ['/api/v1/projects/7/labels', '', 'GET'],
      ['/api/v1/projects/7/labels', '', 'POST'],
      ['/api/v1/projects/7/labels/l1', '', 'PATCH'],
      ['/api/v1/projects/7/labels/l1/impact', '', 'GET'],
      ['/api/v1/projects/7/labels/l1', '?confirmed=true', 'DELETE'],
    ]);
    expect(JSON.parse(String(calls[1][1].body))).toEqual({ name: '客户反馈' });
    expect(JSON.parse(String(calls[2][1].body))).toEqual({ name: '优先处理' });
  });

  it('项目管理员从项目专用接口搜索候选成员，创建时从系统账号中搜索', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [{ id: '50', username: 'carol', display_name: '赵六', active: true, is_system_admin: false }], total: 1, page: 1, page_size: 20 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [{ id: '10', username: 'admin', display_name: '王管理', active: true, is_system_admin: true }], total: 1, page: 1, page_size: 20 }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createProjectsApi('https://example.com', 'secret-token');
    const candidates = await api.searchMemberCandidates('7', '赵 六');
    expect(candidates[0]).toMatchObject({ id: '50', display_name: '赵六', active: true });
    const candidateUrl = String((fetchMock.mock.calls[0] as unknown as [string])[0]);
    expect(candidateUrl).toBe('https://example.com/api/v1/projects/7/member-candidates?q=%E8%B5%B5+%E5%85%AD&page=1&page_size=20');
    const admins = await api.searchUsers('王管理');
    expect(admins[0]).toMatchObject({ id: '10', is_system_admin: true });
    expect(String((fetchMock.mock.calls[1] as unknown as [string])[0])).toContain('/api/v1/admin/users?q=');
  });
});


describe('任务 API 契约', () => {
  afterEach(() => vi.unstubAllGlobals());

  const task = {
    id: '31', number: 'FD-000031', project_id: '7', project_name: '支付平台', project_archived: false,
    title: '修复登录失效', description: '复现步骤', priority: 'high', status: 'pending', due_at: null,
    creator: { id: '1', username: 'admin', display_name: '管理员', active: true }, assignee: null,
    version: 5, overdue: false, can_edit: true, can_assign: true, can_claim: false,
    created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z',
  };

  it('按项目筛选任务时发送搜索、状态、优先级、未分派与分页参数', async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ items: [task], total: 11, page: 2, page_size: 10 }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    const result = await api.listProjectTasks('7', { query: '登录', status: 'pending', priority: 'high', unassigned: true, sort: 'due_asc', page: 2, pageSize: 10 });
    expect(result.total).toBe(11);
    expect(result.items[0]).toMatchObject({ id: '31', number: 'FD-000031', can_assign: true });
    const requestUrl = new URL(String((fetchMock.mock.calls[0] as unknown as [string])[0]));
    expect(requestUrl.pathname).toBe('/api/v1/projects/7/tasks');
    expect(requestUrl.searchParams.get('q')).toBe('登录');
    expect(requestUrl.searchParams.get('status')).toBe('pending');
    expect(requestUrl.searchParams.get('priority')).toBe('high');
    expect(requestUrl.searchParams.get('unassigned')).toBe('true');
    expect(requestUrl.searchParams.get('assignee_id')).toBeNull();
    expect(requestUrl.searchParams.get('sort')).toBe('due_asc');
    expect(requestUrl.searchParams.get('page')).toBe('2');
    expect(requestUrl.searchParams.get('page_size')).toBe('10');
  });

  it('任务与个人待办提交分类、全部标签、未分类和无标签筛选', async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ items: [task], total: 1, page: 1, page_size: 20 }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    await api.listProjectTasks('7', { category_id: '12', label_ids: ['3', '4', '3'], sort: 'updated_desc', page: 1, pageSize: 20 });
    let requestUrl = new URL(String((fetchMock.mock.calls[0] as unknown as [string])[0]));
    expect(requestUrl.searchParams.get('category_id')).toBe('12');
    expect(requestUrl.searchParams.get('label_ids')).toBe('3,4');
    expect(requestUrl.searchParams.get('uncategorized')).toBeNull();
    expect(requestUrl.searchParams.get('unlabeled')).toBeNull();

    await api.listMyTasks({ scope: 'created', uncategorized: true, unlabeled: true, page: 2, pageSize: 12 });
    requestUrl = new URL(String((fetchMock.mock.calls[1] as unknown as [string])[0]));
    expect(requestUrl.pathname).toBe('/api/v1/tasks');
    expect(requestUrl.searchParams.get('scope')).toBe('created');
    expect(requestUrl.searchParams.get('uncategorized')).toBe('true');
    expect(requestUrl.searchParams.get('unlabeled')).toBe('true');
    expect(requestUrl.searchParams.get('category_id')).toBeNull();
    expect(requestUrl.searchParams.get('label_ids')).toBeNull();
  });

  it('发送个人任务范围、版本化更新、分派与认领请求', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [task], total: 1, page: 1, page_size: 12 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ...task, title: '新标题', version: 6 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ...task, assignee: { id: '8', username: 'bob', display_name: '李四', active: true }, version: 7 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ...task, assignee: { id: '1', username: 'admin', display_name: '管理员', active: true }, version: 8 }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    await api.listMyTasks({ scope: 'review', projectId: '7', priority: 'urgent', sort: 'updated_desc', page: 1, pageSize: 12 });
    const listUrl = new URL(String((fetchMock.mock.calls[0] as unknown as [string])[0]));
    expect(listUrl.pathname).toBe('/api/v1/tasks');
    expect(listUrl.searchParams.get('scope')).toBe('review');
    expect(listUrl.searchParams.get('project_id')).toBe('7');
    expect(listUrl.searchParams.get('priority')).toBe('urgent');
    expect(listUrl.searchParams.get('sort')).toBe('updated_desc');

    await api.updateTask('31', { version: 5, title: '新标题', description: '', priority: 'urgent', due_at: null });
    const updateCall = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(updateCall[0]).toBe('https://example.com/api/v1/tasks/31');
    expect(updateCall[1].method).toBe('PATCH');
    expect(JSON.parse(String(updateCall[1].body))).toEqual({ version: 5, title: '新标题', description: '', priority: 'urgent', due_at: null });

    await api.assignTask('31', { assignee_id: '8', version: 6 });
    const assignCall = fetchMock.mock.calls[2] as unknown as [string, RequestInit];
    expect(assignCall[0]).toBe('https://example.com/api/v1/tasks/31/assign');
    expect(assignCall[1].method).toBe('POST');
    expect(JSON.parse(String(assignCall[1].body))).toEqual({ assignee_id: '8', version: 6 });

    const claimed = await api.claimTask('31', { version: 7 });
    const claimCall = fetchMock.mock.calls[3] as unknown as [string, RequestInit];
    expect(claimCall[0]).toBe('https://example.com/api/v1/tasks/31/claim');
    expect(JSON.parse(String(claimCall[1].body))).toEqual({ version: 7 });
    expect(claimed.assignee?.id).toBe('1');
  });


  it('读取项目分类并在任务创建、修改中提交分类或显式清除', async () => {
    const category = { id: 'c1', name: '功能需求' };
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [{ ...category, project_id: '7', task_count: 1 }] }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ...task, category }), { status: 201 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ...task, category: null, version: 6 }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    expect(await api.listTaskCategories?.('7')).toEqual([category]);
    expect((await api.createTask('7', { title: '带分类任务', description: '', category_id: 'c1' })).category).toEqual(category);
    expect((await api.updateTask('31', { version: 5, category_id: null })).category).toBeNull();
    const calls = fetchMock.mock.calls as unknown as Array<[string, RequestInit]>;
    expect(calls.map(call => [new URL(call[0]).pathname, call[1].method])).toEqual([
      ['/api/v1/projects/7/categories', 'GET'],
      ['/api/v1/projects/7/tasks', 'POST'],
      ['/api/v1/tasks/31', 'PATCH'],
    ]);
    expect(JSON.parse(String(calls[1][1].body))).toEqual({ title: '带分类任务', description: '', category_id: 'c1' });
    expect(JSON.parse(String(calls[2][1].body))).toEqual({ version: 5, category_id: null });
  });

  it('读取项目标签并在任务创建、修改中提交多个标签或显式清除', async () => {
    const urgent = { id: 'l1', name: '紧急跟进' };
    const regression = { id: 'l2', name: '需回归' };
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [{ ...urgent, project_id: '7', task_count: 1 }, regression] }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ...task, labels: [urgent, regression] }), { status: 201 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ ...task, labels: [], version: 6 }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    expect(await api.listTaskLabels?.('7')).toEqual([urgent, regression]);
    expect((await api.createTask('7', { title: '带标签任务', description: '', label_ids: ['l1', 'l2'] })).labels).toEqual([urgent, regression]);
    expect((await api.updateTask('31', { version: 5, label_ids: [] })).labels).toEqual([]);
    const calls = fetchMock.mock.calls as unknown as Array<[string, RequestInit]>;
    expect(calls.map(call => [new URL(call[0]).pathname, call[1].method])).toEqual([
      ['/api/v1/projects/7/labels', 'GET'],
      ['/api/v1/projects/7/tasks', 'POST'],
      ['/api/v1/tasks/31', 'PATCH'],
    ]);
    expect(JSON.parse(String(calls[1][1].body))).toEqual({ title: '带标签任务', description: '', label_ids: ['l1', 'l2'] });
    expect(JSON.parse(String(calls[2][1].body))).toEqual({ version: 5, label_ids: [] });
  });

  it('发送开始、提交、转派、验收、退回、取消、重开请求并携带版本与说明', async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ ...task, version: 6 }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');

    await api.startTask('31', { version: 5 });
    await api.submitTask('31', { version: 6 });
    await api.transferTask('31', { assignee_id: '8', note: '临时交接', version: 7 });
    await api.acceptTask('31', { note: '验收通过', version: 8 });
    await api.rejectTask('31', { reason: '补充回归测试', version: 9 });
    await api.cancelTask('31', { note: '需求已取消', version: 10 });
    await api.reopenTask('31', { due_at: null, note: '继续处理', version: 11 });

    const expected: Array<[string, string, object]> = [
      ['/api/v1/tasks/31/start', 'POST', { version: 5 }],
      ['/api/v1/tasks/31/submit', 'POST', { version: 6 }],
      ['/api/v1/tasks/31/transfer', 'POST', { assignee_id: '8', note: '临时交接', version: 7 }],
      ['/api/v1/tasks/31/accept', 'POST', { note: '验收通过', version: 8 }],
      ['/api/v1/tasks/31/reject', 'POST', { reason: '补充回归测试', version: 9 }],
      ['/api/v1/tasks/31/cancel', 'POST', { note: '需求已取消', version: 10 }],
      ['/api/v1/tasks/31/reopen', 'POST', { due_at: null, note: '继续处理', version: 11 }],
    ];
    expect(fetchMock).toHaveBeenCalledTimes(expected.length);
    expected.forEach(([pathname, method, body], index) => {
      const call = fetchMock.mock.calls[index] as unknown as [string, RequestInit];
      expect(new URL(call[0]).pathname).toBe(pathname);
      expect(call[1].method).toBe(method);
      expect(JSON.parse(String(call[1].body))).toEqual(body);
    });
  });

  it('按分页读取任务历史并解析对象或字符串形式的变化详情', async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({
      items: [
        { id: 'h2', task_id: '31', actor_id: '8', actor_username: 'bob', actor_name: '李四', action: 'task.rejected', details: { reason: '请补充回归测试' }, created_at: '2026-12-17T10:00:00Z' },
        { id: 'h1', task_id: '31', actor_id: '1', actor_username: 'admin', actor_name: '管理员', action: 'task.updated', details: '{"changes":{"priority":{"from":"high","to":"urgent"}}}', created_at: '2026-12-17T09:00:00Z' },
      ], total: 41, page: 2, page_size: 20,
    }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    const history = await api.listTaskHistory('31', { page: 2, pageSize: 20 });

    const requestUrl = new URL(String((fetchMock.mock.calls[0] as unknown as [string])[0]));
    expect(requestUrl.pathname).toBe('/api/v1/tasks/31/history');
    expect(requestUrl.searchParams.get('page')).toBe('2');
    expect(requestUrl.searchParams.get('page_size')).toBe('20');
    expect(history).toMatchObject({ total: 41, page: 2, page_size: 20 });
    expect(history.items[0]).toMatchObject({ actor_name: '李四', action: 'task.rejected', details: { reason: '请补充回归测试' } });
    expect(history.items[1].details).toEqual({ changes: { priority: { from: 'high', to: 'urgent' } } });
  });

  it('向调用方暴露非法任务流转和并发冲突的可操作错误', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ error: 'invalid_task_transition', message: '当前任务状态不允许执行此操作。' }), { status: 409 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ error: 'task_conflict', message: '任务已被其他人更新，请刷新后重试。' }), { status: 409 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    await expect(api.transferTask('31', { assignee_id: '8', version: 5 })).rejects.toMatchObject({
      status: 409, code: 'invalid_task_transition', message: '当前任务状态不允许执行此操作，请刷新后重试。',
    });
    await expect(api.acceptTask('31', { version: 5 })).rejects.toMatchObject({
      status: 409, code: 'task_conflict', message: '任务已被其他人修改，请刷新后重试。',
    });
  });

  it('读取项目成员作为负责人候选时只保留有效账号', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ items: [
      { user_id: '8', id: '8', username: 'bob', display_name: '李四', active: true, account_active: true },
      { user_id: '9', id: '9', username: 'old', display_name: '停用成员', active: false, account_active: false },
    ] }), { status: 200 })));
    const api = createTasksApi('https://example.com', 'secret-token');
    const members = await api.listAssignableMembers('7');
    expect(members).toEqual([{ id: '8', username: 'bob', display_name: '李四', active: true }]);
  });
  it('读取图片策略、以 multipart 上传图片、鉴权读取原图并删除未使用草稿', async () => {
    const image = { id: '91', project_id: '7', task_id: null, original_name: '微信截图.png', mime_type: 'image/png', size: 2048, url: '/api/v1/images/91', download_url: '/api/v1/images/91?download=1', created_at: '2026-12-17T10:00:00Z' };
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ max_bytes: 20971520, max_per_upload: 10, max_per_task: 50, allowed_types: ['image/png', 'image/jpeg', 'image/gif', 'image/webp'] }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify(image), { status: 201 }))
      .mockResolvedValueOnce(new Response('png-bytes', { status: 200, headers: { 'Content-Type': 'image/png' } }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    const policy = await api.getImagePolicy();
    expect(policy).toMatchObject({ max_bytes: 20971520, max_per_upload: 10, max_per_task: 50, max_per_comment: 10 });
    const file = new File(['png'], '微信截图.png', { type: 'image/png' });
    const uploaded = await api.uploadTaskImage('7', file);
    expect(uploaded).toMatchObject({ id: '91', original_name: '微信截图.png', mime_type: 'image/png' });
    const uploadCall = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(uploadCall[0]).toBe('https://example.com/api/v1/projects/7/images');
    expect(uploadCall[1].method).toBe('POST');
    expect((uploadCall[1].headers as Record<string, string>).Authorization).toBe('Bearer secret-token');
    expect(uploadCall[1].body).toBeInstanceOf(FormData);
    expect((uploadCall[1].body as FormData).get('file')).toBeInstanceOf(File);
    expect(((uploadCall[1].body as FormData).get('file') as File).name).toBe('微信截图.png');
    const blob = await api.getTaskImageBlob('91', true);
    expect(blob.size).toBeGreaterThan(0);
    const blobCall = fetchMock.mock.calls[2] as unknown as [string, RequestInit];
    expect(blobCall[0]).toBe('https://example.com/api/v1/images/91?download=1');
    expect((blobCall[1].headers as Record<string, string>).Authorization).toBe('Bearer secret-token');
    await api.deleteTaskImage('91');
    const deleteCall = fetchMock.mock.calls[3] as unknown as [string, RequestInit];
    expect(deleteCall[0]).toBe('https://example.com/api/v1/images/91');
    expect(deleteCall[1].method).toBe('DELETE');
  });

  it('按任务读取、发布、编辑和删除评论，并解析删除占位与图片元数据', async () => {
    const author = { id: '8', username: 'bob', display_name: '李四', active: true };
    const image = { id: '91', project_id: '7', task_id: null, comment_id: '61', original_name: '复现截图.png', mime_type: 'image/png', size: 2048, created_at: '2026-12-17T10:00:00Z' };
    const createdPayload = { id: '61', task_id: '31', author, content: '补充复现步骤', images: [image], version: 1, edited_at: null, deleted: false, deleted_at: null, deleted_by: null, can_edit: true, can_delete: true, created_at: '2026-12-17T10:01:00Z', updated_at: '2026-12-17T10:01:00Z' };
    const updatedPayload = { ...createdPayload, content: '已更新内容', version: 2, edited_at: '2026-12-17T10:02:00Z', updated_at: '2026-12-17T10:05:00Z' };
    const deletedPayload = { ...updatedPayload, content: '', images: [], version: 3, deleted: true, deleted_by: author, deleted_at: '2026-12-17T10:06:00Z', can_edit: false, can_delete: false };
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [{ ...createdPayload, can_delete: true }, { ...deletedPayload, content: '不应显示的原评论' }], total: 21, page: 2, page_size: 20 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify(createdPayload), { status: 201 }))
      .mockResolvedValueOnce(new Response(JSON.stringify(updatedPayload), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify(deletedPayload), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createTasksApi('https://example.com', 'secret-token');
    const comments = await api.listTaskComments('31', { page: 2, pageSize: 20 });
    const listUrl = new URL(String((fetchMock.mock.calls[0] as unknown as [string])[0]));
    expect(listUrl.pathname).toBe('/api/v1/tasks/31/comments');
    expect(listUrl.searchParams.get('page')).toBe('2');
    expect(listUrl.searchParams.get('page_size')).toBe('20');
    expect(comments).toMatchObject({ total: 21, page: 2, page_size: 20 });
    expect(comments.items[0]).toMatchObject({ content: '补充复现步骤', deleted: false, version: 1, edited_at: null, can_edit: true, can_delete: true });
    expect(comments.items[0].images[0]).toMatchObject({ id: '91', original_name: '复现截图.png', mime_type: 'image/png' });
    expect(comments.items[1]).toMatchObject({ deleted: true, content: '', images: [], deleted_by: author, can_edit: false });
    await api.createTaskComment('31', { content: '补充复现步骤', image_ids: ['91'] });
    const createdCall = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(new URL(createdCall[0]).pathname).toBe('/api/v1/tasks/31/comments');
    expect(createdCall[1].method).toBe('POST');
    expect(JSON.parse(String(createdCall[1].body))).toEqual({ content: '补充复现步骤', image_ids: ['91'] });
    await api.updateTaskComment('31', '61', { content: '已更新内容', image_ids: [], version: 1 });
    const updatedCall = fetchMock.mock.calls[2] as unknown as [string, RequestInit];
    expect(new URL(updatedCall[0]).pathname).toBe('/api/v1/tasks/31/comments/61');
    expect(updatedCall[1].method).toBe('PATCH');
    expect(JSON.parse(String(updatedCall[1].body))).toEqual({ content: '已更新内容', image_ids: [], version: 1 });
    const deleted = await api.deleteTaskComment('31', '61');
    const deleteCall = fetchMock.mock.calls[3] as unknown as [string, RequestInit];
    expect(new URL(deleteCall[0]).pathname).toBe('/api/v1/tasks/31/comments/61');
    expect(deleteCall[1].method).toBe('DELETE');
    expect(deleted).toMatchObject({ deleted: true, content: '', images: [], deleted_by: author, can_delete: false });
  });

  it('把评论并发冲突和已删除错误转换为可操作提示', async () => {
    vi.stubGlobal('fetch', vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ error: 'comment_conflict', message: 'conflict' }), { status: 409 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ error: 'comment_deleted', message: 'deleted' }), { status: 409 })));
    const api = createTasksApi('https://example.com', 'secret-token');
    await expect(api.updateTaskComment('31', '61', { content: '更新', version: 1 })).rejects.toMatchObject({ status: 409, code: 'comment_conflict', message: '评论已被其他人修改，请刷新后重试。' });
    await expect(api.updateTaskComment('31', '61', { content: '更新', version: 2 })).rejects.toMatchObject({ status: 409, code: 'comment_deleted', message: '评论已删除，无法继续编辑。' });
  });

  it('把图片超限错误转换为可操作提示', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'image_too_large', message: 'bad' }), { status: 413 })));
    const api = createTasksApi('https://example.com', 'secret-token');
    await expect(api.uploadTaskImage('7', new File(['x'], 'large.png', { type: 'image/png' }))).rejects.toMatchObject({
      status: 413, code: 'image_too_large', message: '图片超过允许的大小上限，请压缩或选择更小的图片。',
    });
  });
});
