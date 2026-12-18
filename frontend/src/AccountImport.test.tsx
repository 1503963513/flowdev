// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import AccountImport, { credentialCSV } from './AccountImport';
import { AccountsApi, ApiError } from './api';

const bridge = vi.hoisted(() => ({ save: vi.fn() }));
vi.mock('@tauri-apps/api/core', () => ({ isTauri: () => true, invoke: bridge.save }));
afterEach(() => { cleanup(); vi.clearAllMocks(); });

function csvFile(): File {
  const file = new File(['username,display_name\na,A'], 'users.csv', { type: 'text/csv' });
  Object.defineProperty(file, 'text', { value: async () => 'username,display_name\na,A' });
  return file;
}

describe('批量导入账号', () => {
  it('不静默更改无法安全导出的登录名和密码', () => {
    expect(() => credentialCSV([{ username: 'alice', display_name: 'Alice', temporary_password: '=password' }])).toThrow('无法安全导出');
    expect(() => credentialCSV([{ username: '@alice', display_name: 'Alice', temporary_password: 'safe-password' }])).toThrow('无法安全导出');
  });
  it('显示服务端返回的全部行错误，错误时不显示凭据', async () => {
    const api = { importUsers: vi.fn().mockRejectedValue(new ApiError('invalid', 422, 'validation_failed', [
      { line: 2, field: 'username', message: '登录名无效' }, { line: 3, field: 'display_name', message: '名称为空' },
    ])) } as unknown as AccountsApi;
    const user = userEvent.setup();
    render(<AccountImport api={api} onImported={vi.fn()} onSessionExpired={vi.fn()} onAccessDenied={vi.fn()} />);
    await user.click(screen.getByRole('button', { name: '批量导入账号' }));
    await user.upload(screen.getByLabelText('CSV 文件'), csvFile());
    await user.click(screen.getByRole('button', { name: '导入账号' }));
    expect((await screen.findByRole('alert')).textContent).toContain('第 2 行：登录名无效');
    expect(screen.getByRole('alert').textContent).toContain('第 3 行：名称为空');
    expect(screen.queryByRole('region', { name: '批量临时密码' })).toBeNull();
  });

  it('保存失败允许重试，成功后关闭并清除一次性凭据', async () => {
    const credentials = [{ username: 'alice', display_name: '=公式', temporary_password: 'secret-value' }];
    const api = { importUsers: vi.fn().mockResolvedValue(credentials) } as unknown as AccountsApi;
    const imported = vi.fn();
    bridge.save.mockRejectedValueOnce(new Error('write failed')).mockResolvedValueOnce('path');
    const user = userEvent.setup();
    render(<AccountImport api={api} onImported={imported} onSessionExpired={vi.fn()} onAccessDenied={vi.fn()} />);
    await user.click(screen.getByRole('button', { name: '批量导入账号' }));
    await user.upload(screen.getByLabelText('CSV 文件'), csvFile());
    await user.click(screen.getByRole('button', { name: '导入账号' }));
    const result = await screen.findByRole('region', { name: '批量临时密码' });
    expect(imported).toHaveBeenCalledOnce();
    expect((within(result).getByRole('button', { name: '完成并关闭' }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(within(result).getByRole('button', { name: '下载临时密码 CSV' }));
    expect((await within(result).findByRole('alert')).textContent).toContain('保存失败');
    await user.click(within(result).getByRole('button', { name: '下载临时密码 CSV' }));
    expect(await within(result).findByRole('status')).toBeTruthy();
    expect(bridge.save).toHaveBeenLastCalledWith('save_account_credentials', { content: credentialCSV(credentials) });
    expect(credentialCSV(credentials)).toContain('"\'=公式"');
    await user.click(within(result).getByRole('button', { name: '完成并关闭' }));
    expect(screen.queryByRole('region', { name: '批量临时密码' })).toBeNull();
  });
});
