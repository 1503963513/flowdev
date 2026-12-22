// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import App from './App';
import AdminAccounts from './AdminAccounts';
import { AccountsApi, ApiError, DisableImpact, DisableImpactTask, ManagedUser, UserPage } from './api';

const bridge = vi.hoisted(() => ({ stored: null as null | { server: string; token: string } }));
vi.mock('@tauri-apps/api/core', () => ({
  isTauri: () => true,
  invoke: vi.fn(async (command: string, args?: { session: { server: string; token: string } }) => {
    if (command === 'load_session') return bridge.stored;
    if (command === 'save_session') { bridge.stored = args!.session; return; }
    if (command === 'delete_session') { bridge.stored = null; return; }
    throw new Error('unexpected command');
  }),
}));

type FetchCall = { url: string; init: RequestInit };
function json(status: number, value?: object) {
  return new Response(value === undefined ? null : JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}
function bodyOf(init: RequestInit): Record<string, unknown> {
  return JSON.parse(String(init.body)) as Record<string, unknown>;
}
const admin = { id: '1', username: 'admin', display_name: '管理员', is_system_admin: true };
const member = { id: '8', username: 'alice', display_name: '张三', is_system_admin: false };

describe('账号管理界面', () => {
  beforeEach(() => { bridge.stored = null; localStorage.clear(); });
  afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.clearAllMocks(); });

  it('管理员创建账号并一次性展示临时密码，随后可重置、停用和调整角色', async () => {
    bridge.stored = { server: 'https://example.com', token: 'admin-token' };
    let enabled = true;
    let isAdmin = false;
    const calls: FetchCall[] = [];
    vi.stubGlobal('fetch', vi.fn(async (input: string, init: RequestInit = {}) => {
      const url = String(input);
      calls.push({ url, init });
      if (url.endsWith('/auth/me')) return json(200, { must_change_password: false, user: admin });
      if (url.includes('/admin/users?')) {
        return json(200, { items: [{ ...member, active: enabled, is_system_admin: isAdmin, must_change_password: enabled, temporary_password_expires_at: enabled ? '2026-12-24T08:00:00Z' : null }], total: 1, page: 1, page_size: 50 });
      }
      if (url.endsWith('/admin/users') && init.method === 'POST') {
        const body = bodyOf(init);
        expect(body).toEqual({ username: 'lisi', display_name: '李四', is_system_admin: false });
        return json(201, { user: { id: '9', username: 'lisi', display_name: '李四' }, temporary_password: 'Temp-Created-Password-9' });
      }
      if (url.endsWith('/admin/users/8/reset-password')) return json(200, { user: member, temporary_password: 'Temp-Reset-Password-8' });
      if (url.endsWith('/admin/users/8/disable-impact')) return json(200, { tasks: [] });
      if (url.endsWith('/admin/users/8/disable')) { expect(bodyOf(init)).toEqual({ task_policy: 'manual', assignments: [] }); enabled = false; return json(200, { ...member, active: false }); }
      if (url.endsWith('/admin/users/8/enable')) { enabled = true; return json(200, { ...member, active: true }); }
      if (url.endsWith('/admin/users/8/role')) { isAdmin = Boolean(bodyOf(init).is_system_admin); return json(200, { ...member, is_system_admin: isAdmin }); }
      throw new Error(`unexpected request ${url}`);
    }));

    const interaction = userEvent.setup();
    render(<App />);
    await screen.findByText('你好，管理员');
    await interaction.click(screen.getByRole('button', { name: '账号管理' }));
    await screen.findByText('@alice');
    expect(calls.some(call => call.url.includes('page=1&page_size=50') || call.url.includes('page_size=50&page=1'))).toBe(true);
    expect((calls.find(call => call.url.includes('/admin/users?'))!.init.headers as Record<string, string>).Authorization).toBe('Bearer admin-token');

    await interaction.click(screen.getByRole('button', { name: '创建账号' }));
    await interaction.type(screen.getByLabelText('登录名'), 'lisi');
    await interaction.type(screen.getByLabelText('显示名称'), '李四');
    await interaction.click(screen.getByRole('button', { name: '创建账号' }));
    expect(await screen.findByText('Temp-Created-Password-9')).toBeTruthy();
    expect(screen.getByRole('region', { name: '临时密码' }).textContent).toContain('仅显示一次');
    expect(screen.getByRole('status').textContent).toContain('已创建');

    await interaction.click(screen.getByRole('button', { name: '重置密码：张三' }));
    const resetDialog = screen.getByRole('dialog');
    expect(resetDialog.textContent).toContain('所有设备上的登录会话会被撤销');
    await interaction.click(within(resetDialog).getByRole('button', { name: '确认重置' }));
    expect(await screen.findByText('Temp-Reset-Password-8')).toBeTruthy();
    expect(calls.some(call => call.url.endsWith('/admin/users/8/reset-password') && call.init.method === 'POST')).toBe(true);

    await interaction.click(screen.getByRole('button', { name: '停用账号：张三' }));
    const disableDialog = screen.getByRole('dialog');
    expect(disableDialog.textContent).toContain('请逐项处理其未完成任务');
    expect(await within(disableDialog).findByText('该账号没有未完成任务，可以直接停用。')).toBeTruthy();
    await interaction.click(within(disableDialog).getByRole('button', { name: '确认停用' }));
    await screen.findByRole('button', { name: '启用账号：张三' });
    expect(screen.getByRole('status').textContent).toContain('已停用账号 张三');

    await interaction.click(screen.getByRole('button', { name: '设为管理员：张三' }));
    await interaction.click(within(screen.getByRole('dialog')).getByRole('button', { name: '确认设为管理员' }));
    await screen.findByRole('button', { name: '取消管理员：张三' });
    expect(screen.getByRole('button', { name: '取消管理员：张三' })).toBeTruthy();
  });

  it('非管理员看不到账号管理，可验证当前密码后修改密码并更新保持登录令牌', async () => {
    bridge.stored = { server: 'https://example.com', token: 'member-token' };
    let displayName = '张三';
    let wrongOld = false;
    vi.stubGlobal('fetch', vi.fn(async (input: string, init: RequestInit = {}) => {
      const url = String(input);
      if (url.endsWith('/auth/me')) return json(200, { must_change_password: false, user: { ...member, display_name: displayName } });
      if (url.endsWith('/auth/profile')) {
        expect(init.method).toBe('POST');
        expect((init.headers as Record<string, string>).Authorization).toBe('Bearer member-token');
        displayName = String(bodyOf(init).display_name);
        return json(200, { token: 'member-token', must_change_password: false, user: { ...member, display_name: displayName } });
      }
      if (url.endsWith('/auth/change-password')) {
        if (wrongOld) return json(401, { error: 'unauthorized' });
        expect(bodyOf(init)).toEqual({ old_password: 'old long password', new_password: 'new long password' });
        return json(200, { token: 'rotated-token', must_change_password: false, user: { ...member, display_name: displayName } });
      }
      throw new Error(`unexpected request ${url}`);
    }));

    const interaction = userEvent.setup();
    render(<App />);
    await screen.findByText('你好，张三');
    expect(screen.queryByRole('button', { name: '账号管理' })).toBeNull();
    await interaction.click(screen.getByRole('button', { name: '账号菜单：张三' }));
    await interaction.click(within(screen.getByRole('menu', { name: '账号菜单' })).getByRole('menuitem', { name: '账号设置' }));
    await screen.findByRole('heading', { name: '个人账号' });
    expect(screen.getByText('成员', { selector: 'dd' })).toBeTruthy();

    const displayInput = screen.getByLabelText('显示名称');
    await interaction.clear(displayInput);
    await interaction.type(displayInput, '张三丰');
    await interaction.click(screen.getByRole('button', { name: '保存显示名称' }));
    await screen.findByText('显示名称已更新。');
    expect(screen.getAllByText('张三丰').length).toBeGreaterThanOrEqual(1);

    await interaction.type(screen.getByLabelText('当前密码'), 'old long password');
    await interaction.type(screen.getByLabelText('新密码', { exact: true }), 'new long password');
    await interaction.type(screen.getByLabelText('确认新密码'), 'new long password');
    await interaction.click(screen.getByRole('button', { name: '确认修改密码' }));
    await screen.findByText('密码已修改，其他设备上的登录已失效。');
    expect(bridge.stored).toEqual({ server: 'https://example.com', token: 'rotated-token' });

    wrongOld = true;
    await interaction.type(screen.getByLabelText('当前密码'), 'wrong old password');
    await interaction.type(screen.getByLabelText('新密码', { exact: true }), 'another long password');
    await interaction.type(screen.getByLabelText('确认新密码'), 'another long password');
    await interaction.click(screen.getByRole('button', { name: '确认修改密码' }));
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', expect.stringContaining('当前密码不正确'));
    expect(bridge.stored?.token).toBe('rotated-token');
    expect(screen.getByRole('heading', { name: '个人账号' })).toBeTruthy();
  });

  it('账号列表返回 401 时清除本地凭据并回到登录页', async () => {
    bridge.stored = { server: 'https://example.com', token: 'expired-token' };
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const url = String(input);
      if (url.endsWith('/auth/me')) return json(200, { must_change_password: false, user: admin });
      if (url.includes('/admin/users?')) return json(401, { error: 'unauthorized' });
      throw new Error(`unexpected request ${url}`);
    }));
    const interaction = userEvent.setup();
    render(<App />);
    await screen.findByText('你好，管理员');
    await interaction.click(screen.getByRole('button', { name: '账号管理' }));
    await screen.findByText('登录工作空间');
    expect(screen.getByRole('status').textContent).toContain('登录状态已失效');
    await waitFor(() => expect(bridge.stored).toBeNull());
  });
});

describe('账号列表分页、筛选与错误提示', () => {
  afterEach(() => { cleanup(); vi.clearAllMocks(); });

  function page(items: ManagedUser[], total: number, current = 1): UserPage { return { items, total, page: current, page_size: 50 }; }

  it('把搜索、状态筛选和分页参数交给服务端，并展示服务端管理员保护提示', async () => {
    const firstPage = Array.from({ length: 50 }, (_, index) => ({ id: String(index + 2), username: `user${index + 2}`, display_name: `员工${index + 2}`, active: true, is_system_admin: false, must_change_password: false }));
    const listUsers = vi.fn(async (params?: { query?: string; active?: boolean; page?: number; pageSize?: number }) => {
      if (params?.page === 2) return page([{ ...member, active: false }], total, 2);
      if (params?.query === 'alice') return page([{ ...member, active: true, locked_until: '2026-12-17T16:00:00Z' }], 1, 1);
      return page(firstPage, total, 1);
    });
    const api: AccountsApi = {
      listUsers,
      createUser: vi.fn(),
      importUsers: vi.fn(),
      listAudit: vi.fn(),
      getDisableImpact: vi.fn(async () => ({ tasks: [] })),
      setActive: vi.fn(),
      setAdmin: vi.fn(async () => { throw new Error('至少需要保留一名有效的系统管理员。'); }),
      unlockUser: vi.fn(),
      resetPassword: vi.fn(),
    };
    const total = 51;
    const interaction = userEvent.setup();
    render(<AdminAccounts api={api} currentUserId="1" onSessionExpired={vi.fn()} onAccessDenied={vi.fn()} />);
    await screen.findByText('员工2');
    expect(screen.getByText('第 1 / 2 页，共 51 个账号')).toBeTruthy();
    await interaction.click(screen.getByRole('button', { name: '下一页' }));
    await screen.findByText('@alice');
    expect(listUsers).toHaveBeenLastCalledWith({ query: '', active: undefined, page: 2, pageSize: 50 });

    const search = screen.getByRole('searchbox', { name: '搜索账号' });
    await interaction.type(search, 'alice');
    await waitFor(() => expect(listUsers).toHaveBeenCalledWith({ query: 'alice', active: undefined, page: 1, pageSize: 50 }), { timeout: 1500 });
    expect(await screen.findByRole('button', { name: '解除登录限制：张三' })).toBeTruthy();

    await interaction.click(screen.getByRole('button', { name: '设为管理员：张三' }));
    await interaction.click(within(screen.getByRole('dialog')).getByRole('button', { name: '确认设为管理员' }));
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', expect.stringContaining('至少需要保留一名有效的系统管理员'));
    expect(screen.getByRole('alert').textContent).toContain('至少需要保留一名有效的系统管理员');

    await interaction.selectOptions(screen.getByLabelText('按账号状态筛选'), 'disabled');
    await waitFor(() => expect(listUsers).toHaveBeenLastCalledWith({ query: 'alice', active: false, page: 1, pageSize: 50 }));
  });
});




describe('停用账号逐项交接', () => {
  afterEach(() => { cleanup(); vi.clearAllMocks(); });

  const activeMember: ManagedUser = { ...member, active: true, must_change_password: false };
  const userPage: UserPage = { items: [activeMember], total: 1, page: 1, page_size: 50 };
  const candidates = [
    { id: '9', username: 'bob', display_name: '李四' },
    { id: '10', username: 'carol', display_name: '王五' },
  ];

  function makeTask(id: string, number: string, status: DisableImpactTask['status'], version: number, candidatesForTask = candidates): DisableImpactTask {
    return {
      id, number, status, version, candidates: candidatesForTask,
      project_id: `p-${id}`, project_name: '支付平台', title: `任务 ${number}`,
    };
  }

  function makeDisableApi(getDisableImpact: ReturnType<typeof vi.fn>, setActive = vi.fn(async () => undefined)) {
    return {
      listUsers: vi.fn(async () => userPage),
      createUser: vi.fn(),
      setActive,
      setAdmin: vi.fn(),
      unlockUser: vi.fn(),
      resetPassword: vi.fn(),
      getDisableImpact,
    } as unknown as AccountsApi;
  }

  it('加载全部未完成任务，校验待验收任务必须指定接替人，并携带任务版本提交交接安排', async () => {
    const impact: DisableImpact = { tasks: [
      makeTask('101', 'FD-000101', 'pending', 11),
      makeTask('102', 'FD-000102', 'in_progress', 12),
      makeTask('103', 'FD-000103', 'pending_acceptance', 13),
    ] };
    const getDisableImpact = vi.fn(async () => impact);
    const setActive = vi.fn(async () => undefined);
    const api = makeDisableApi(getDisableImpact, setActive);
    const interaction = userEvent.setup();
    render(<AdminAccounts api={api} currentUserId="1" onSessionExpired={vi.fn()} onAccessDenied={vi.fn()} />);
    await screen.findByText('@alice');

    await interaction.click(screen.getByRole('button', { name: '停用账号：张三' }));
    const dialog = screen.getByRole('dialog', { name: '停用账号：张三' });
    expect(await within(dialog).findByText('共 3 项未完成任务')).toBeTruthy();
    expect(getDisableImpact).toHaveBeenCalledWith('8');

    const pendingSelect = within(dialog).getByLabelText('任务 FD-000101 的接替人') as HTMLSelectElement;
    const progressSelect = within(dialog).getByLabelText('任务 FD-000102 的接替人') as HTMLSelectElement;
    const reviewSelect = within(dialog).getByLabelText('任务 FD-000103 的接替人') as HTMLSelectElement;
    expect(pendingSelect.value).toBe('');
    expect(progressSelect.value).toBe('');
    expect(reviewSelect.value).toBe('');

    await interaction.click(within(dialog).getByRole('button', { name: '确认停用' }));
    expect((await within(dialog).findByRole('alert')).textContent).toContain('请为待验收任务 FD-000103 指定接替人');
    expect(setActive).not.toHaveBeenCalled();

    await interaction.selectOptions(pendingSelect, '9');
    await interaction.selectOptions(reviewSelect, '10');
    await interaction.click(within(dialog).getByRole('button', { name: '确认停用' }));
    await waitFor(() => expect(setActive).toHaveBeenCalledWith('8', false, {
      task_policy: 'manual',
      assignments: [
        { task_id: '101', version: 11, assignee_id: '9' },
        { task_id: '102', version: 12, assignee_id: null },
        { task_id: '103', version: 13, assignee_id: '10' },
      ],
    }));
    expect(await screen.findByRole('status')).toHaveProperty('textContent', expect.stringContaining('3 项未完成任务已按交接安排处理（转交 2 项，未分派 1 项）'));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('没有可接替成员的待验收任务会阻止停用，批量设为未分派不会改动待验收选择', async () => {
    const getDisableImpact = vi.fn(async (): Promise<DisableImpact> => ({ tasks: [
      makeTask('201', 'FD-000201', 'pending', 21),
      makeTask('202', 'FD-000202', 'pending_acceptance', 22),
      makeTask('203', 'FD-000203', 'pending_acceptance', 23, []),
    ] }));
    const setActive = vi.fn(async () => undefined);
    const api = makeDisableApi(getDisableImpact, setActive);
    const interaction = userEvent.setup();
    render(<AdminAccounts api={api} currentUserId="1" onSessionExpired={vi.fn()} onAccessDenied={vi.fn()} />);
    await screen.findByText('@alice');
    await interaction.click(screen.getByRole('button', { name: '停用账号：张三' }));
    const dialog = screen.getByRole('dialog', { name: '停用账号：张三' });
    expect(await within(dialog).findByText(/有 1 项待验收任务没有可接替成员/)).toBeTruthy();
    expect((within(dialog).getByRole('button', { name: '确认停用' }) as HTMLButtonElement).disabled).toBe(true);
    expect((within(dialog).getByLabelText('任务 FD-000203 的接替人') as HTMLSelectElement).disabled).toBe(true);

    const pendingSelect = within(dialog).getByLabelText('任务 FD-000201 的接替人') as HTMLSelectElement;
    const reviewSelect = within(dialog).getByLabelText('任务 FD-000202 的接替人') as HTMLSelectElement;
    await interaction.selectOptions(pendingSelect, '9');
    await interaction.selectOptions(reviewSelect, '10');
    await interaction.click(within(dialog).getByRole('button', { name: '其余全部设为未分派' }));
    expect(pendingSelect.value).toBe('');
    expect(reviewSelect.value).toBe('10');
    expect(setActive).not.toHaveBeenCalled();
  });

  it('加载交接任务失败时显示错误并支持重新加载', async () => {
    const getDisableImpact = vi.fn()
      .mockRejectedValueOnce(new Error('网络暂时不可用。'))
      .mockResolvedValueOnce({ tasks: [] });
    const api = makeDisableApi(getDisableImpact);
    const interaction = userEvent.setup();
    render(<AdminAccounts api={api} currentUserId="1" onSessionExpired={vi.fn()} onAccessDenied={vi.fn()} />);
    await screen.findByText('@alice');
    await interaction.click(screen.getByRole('button', { name: '停用账号：张三' }));
    const dialog = screen.getByRole('dialog', { name: '停用账号：张三' });
    expect((await within(dialog).findByRole('alert')).textContent).toContain('网络暂时不可用');
    expect(within(dialog).queryByRole('button', { name: '确认停用' })).toBeNull();
    await interaction.click(within(dialog).getByRole('button', { name: '重新加载' }));
    expect(await within(dialog).findByText('该账号没有未完成任务，可以直接停用。')).toBeTruthy();
    expect(getDisableImpact).toHaveBeenCalledTimes(2);
  });

  it('任务在预览后发生变化时提示冲突，重新加载后使用最新版本重新选择', async () => {
    const getDisableImpact = vi.fn()
      .mockResolvedValueOnce({ tasks: [makeTask('301', 'FD-000301', 'pending_acceptance', 1)] })
      .mockResolvedValueOnce({ tasks: [makeTask('301', 'FD-000301', 'pending_acceptance', 2)] });
    const setActive = vi.fn()
      .mockRejectedValueOnce(new ApiError('任务已被其他人修改，请刷新后重试。', 409, 'task_conflict'))
      .mockResolvedValueOnce(undefined);
    const api = makeDisableApi(getDisableImpact, setActive);
    const interaction = userEvent.setup();
    render(<AdminAccounts api={api} currentUserId="1" onSessionExpired={vi.fn()} onAccessDenied={vi.fn()} />);
    await screen.findByText('@alice');
    await interaction.click(screen.getByRole('button', { name: '停用账号：张三' }));
    const dialog = screen.getByRole('dialog', { name: '停用账号：张三' });

    await interaction.selectOptions(await within(dialog).findByLabelText('任务 FD-000301 的接替人'), '9');
    await interaction.click(within(dialog).getByRole('button', { name: '确认停用' }));
    expect((await within(dialog).findByRole('alert')).textContent).toContain('任务已被其他人修改');
    expect((within(dialog).getByRole('button', { name: '确认停用' }) as HTMLButtonElement).disabled).toBe(true);
    expect((within(dialog).getByLabelText('任务 FD-000301 的接替人') as HTMLSelectElement).disabled).toBe(true);
    expect(setActive).toHaveBeenNthCalledWith(1, '8', false, {
      task_policy: 'manual', assignments: [{ task_id: '301', version: 1, assignee_id: '9' }],
    });

    await interaction.click(within(dialog).getByRole('button', { name: '重新加载任务' }));
    const reloadedSelect = await within(dialog).findByLabelText('任务 FD-000301 的接替人') as HTMLSelectElement;
    expect(reloadedSelect.value).toBe('');
    await interaction.selectOptions(reloadedSelect, '10');
    await interaction.click(within(dialog).getByRole('button', { name: '确认停用' }));
    await waitFor(() => expect(setActive).toHaveBeenNthCalledWith(2, '8', false, {
      task_policy: 'manual', assignments: [{ task_id: '301', version: 2, assignee_id: '10' }],
    }));
    expect(await screen.findByRole('status')).toHaveProperty('textContent', expect.stringContaining('已停用账号 张三'));
    expect(getDisableImpact).toHaveBeenCalledTimes(2);
  });

  it('系统管理员可从系统导航独立进入清单模板管理，无需先创建或进入项目', async () => {
    bridge.stored = { server: 'https://example.com', token: 'admin-token' };
    const calls: FetchCall[] = [];
    vi.stubGlobal('fetch', vi.fn(async (input: string, init: RequestInit = {}) => {
      const url = String(input);
      calls.push({ url, init });
      if (url.endsWith('/auth/me')) return json(200, { must_change_password: false, user: admin });
      if (url.endsWith('/checklist-templates') && (init.method ?? 'GET') === 'GET') {
        return json(200, { items: [{ id: '9', scope: 'system', project_id: null, title: '开发团队', version: 1, items: [{ id: '91', title: '明确需求', position: 0 }] }] });
      }
      throw new Error(`unexpected request ${url}`);
    }));
    const interaction = userEvent.setup();
    render(<App />);
    await screen.findByText('你好，管理员');
    await interaction.click(screen.getByRole('button', { name: '清单模板' }));
    expect(await screen.findByRole('heading', { name: '检查清单模板' })).toBeTruthy();
    expect(await screen.findByText('开发团队')).toBeTruthy();
    expect(screen.getByRole('button', { name: '新建系统模板' })).toBeTruthy();
    const templateCall = calls.find(call => call.url.endsWith('/checklist-templates'));
    expect(templateCall?.url).toBe('https://example.com/api/v1/checklist-templates');
    expect((templateCall?.init.headers as Record<string, string>).Authorization).toBe('Bearer admin-token');
    expect(calls.some(call => new URL(call.url).pathname.startsWith('/api/v1/projects'))).toBe(false);
  });
});
