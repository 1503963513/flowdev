// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import AdminAudit, { type AuditApi, type AuditEntry, type AuditPage, type ListAuditParams } from './AdminAudit';
import { ApiError } from './api';

function entry(overrides: Partial<AuditEntry> = {}): AuditEntry {
  return {
    id: '11',
    actor_id: '1',
    actor_username: 'admin',
    actor_display_name: '管理员',
    target_user_id: '8',
    target_username: 'alice',
    target_display_name: '张三',
    action: 'user.create',
    details: { is_system_admin: false },
    created_at: '2026-12-18T08:00:00Z',
    ...overrides,
  };
}

function makePage(items: AuditEntry[], page = 1, total = items.length): AuditPage {
  return { items, total, page, page_size: 50 };
}

function setup(api: AuditApi) {
  const onSessionExpired = vi.fn();
  const onAccessDenied = vi.fn();
  render(<AdminAudit api={api} onSessionExpired={onSessionExpired} onAccessDenied={onAccessDenied} />);
  return { onSessionExpired, onAccessDenied };
}

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe('管理员审计日志', () => {
  it('展示操作者、对象和时间，按类型筛选并分页', async () => {
    const listAudit = vi.fn(async (params: ListAuditParams = {}) => {
      if (params.action === 'user.disable') return makePage([entry({ id: '14', action: 'user.disable', details: {} })]);
      if (params.page === 2) return makePage([entry({ id: '12', action: 'user.unlock', details: {} })], 2, 51);
      return makePage([
        entry(),
        entry({ id: '13', action: 'user.reset_password', details: { temporary_password: 'must-never-render' } }),
      ], 1, 51);
    });
    const interaction = userEvent.setup();
    setup({ listAudit });

    expect(await screen.findByText('创建了普通成员账号。')).toBeTruthy();
    expect(screen.getByText('生成了一次性临时密码，原有密码和全部登录会话已失效。')).toBeTruthy();
    expect(document.body.textContent).not.toContain('must-never-render');
    expect(screen.getByRole('region', { name: '管理员操作记录' }).textContent).toContain('共 51 条记录');
    const table = screen.getByRole('table');
    expect(within(table).getAllByText('管理员')).toHaveLength(2);
    expect(within(table).getAllByText('张三（@alice）')).toHaveLength(2);
    expect(listAudit).toHaveBeenLastCalledWith({ action: undefined, page: 1, pageSize: 50 });

    await interaction.click(screen.getByRole('button', { name: '下一页' }));
    expect(await screen.findByText('第 2 / 2 页，共 51 条记录')).toBeTruthy();
    expect(listAudit).toHaveBeenLastCalledWith({ action: undefined, page: 2, pageSize: 50 });

    await interaction.selectOptions(screen.getByRole('combobox', { name: '按操作类型筛选' }), 'user.disable');
    expect(await screen.findByText('停用了账号并撤销其登录会话，未完成任务按停用安排处理。')).toBeTruthy();
    expect(listAudit).toHaveBeenLastCalledWith({ action: 'user.disable', page: 1, pageSize: 50 });
    expect((screen.getByRole('button', { name: '下一页' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('没有记录时显示空状态，加载失败时可以重试', async () => {
    const listAudit = vi.fn()
      .mockRejectedValueOnce(new Error('服务暂时不可用。'))
      .mockResolvedValueOnce(makePage([]));
    const interaction = userEvent.setup();
    setup({ listAudit });

    expect((await screen.findByRole('alert')).textContent).toContain('服务暂时不可用。');
    await interaction.click(screen.getByRole('button', { name: '重新加载' }));
    expect(await screen.findByText('还没有账号管理操作记录。')).toBeTruthy();
    expect(listAudit).toHaveBeenCalledTimes(2);
  });

  it('会话失效或失去管理员权限时通知上层处理', async () => {
    const expired = vi.fn().mockRejectedValueOnce(new ApiError('unauthorized', 401)).mockResolvedValueOnce(makePage([]));
    const context = setup({ listAudit: expired });
    await waitFor(() => expect(context.onSessionExpired).toHaveBeenCalledTimes(1));
    expect(context.onAccessDenied).not.toHaveBeenCalled();
    expect(screen.queryByRole('alert')).toBeNull();

    cleanup();
    const denied = vi.fn().mockRejectedValue(new ApiError('forbidden', 403));
    const next = setup({ listAudit: denied });
    await waitFor(() => expect(next.onAccessDenied).toHaveBeenCalledTimes(1));
    expect(next.onSessionExpired).not.toHaveBeenCalled();
  });

  it('安全展示未知操作与缺失对象，不回显任意详情字段', async () => {
    const listAudit = vi.fn().mockResolvedValue(makePage([
      entry({ id: '21', action: 'vendor.custom', target_display_name: null, target_username: null, details: { password: 'secret-value', raw: '<script>alert(1)</script>' } }),
      entry({ id: '22', action: 'user.set_role', details: { is_system_admin: true } }),
    ], 1, 2));
    setup({ listAudit });

    expect(await screen.findByText('已记录一次账号管理操作。')).toBeTruthy();
    expect(screen.getByText('vendor.custom')).toBeTruthy();
    expect(screen.getByText('无指定对象')).toBeTruthy();
    expect(screen.getByText('授予了系统管理员权限。')).toBeTruthy();
    expect(document.body.textContent).not.toContain('secret-value');
    expect(document.body.innerHTML).not.toContain('<script>alert(1)');
  });
});
