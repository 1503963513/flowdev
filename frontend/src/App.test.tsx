// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import App from './App';
import { invoke } from '@tauri-apps/api/core';

const bridge = vi.hoisted(() => ({ stored: null as null | {server: string; token: string}, failSave: false, failDelete: false }));
vi.mock('@tauri-apps/api/core', () => ({
  isTauri: () => true,
  invoke: vi.fn(async (command: string, args?: { session: { server: string; token: string } }) => {
    if (command === 'load_session') return bridge.stored;
    if (command === 'save_session') { if (bridge.failSave) throw new Error('store unavailable'); bridge.stored = args!.session; return; }
    if (command === 'exit_app') return;
    if (command === 'delete_session') { if (bridge.failDelete) throw new Error('store unavailable'); bridge.stored = null; return; }
    throw new Error('unexpected command');
  }),
}));

const user = { id: '1', username: 'tester', display_name: '测试用户' };
async function logoutFromAccountMenu(interaction: ReturnType<typeof userEvent.setup>) {
  await interaction.click(screen.getByRole('button', { name: /账号菜单/ }));
  await interaction.click(within(await screen.findByRole('menu', { name: '账号菜单' })).getByRole('menuitem', { name: '退出登录' }));
}
function json(status: number, value?: object) {
  return new Response(value === undefined ? null : JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

describe('桌面登录会话', () => {
  beforeEach(() => { bridge.stored = null; bridge.failSave = false; bridge.failDelete = false; localStorage.clear(); });
  afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.clearAllMocks(); });

  it('记住账号只保存成功登录的用户名，退出及重启后回填，取消勾选后清除', async () => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.endsWith('/login')) return json(200, { token: 'token', must_change_password: false, user });
      if (url.endsWith('/logout')) return json(204);
      throw new Error('unexpected request');
    }));
    const interaction = userEvent.setup();
    const view = render(<App />);
    await screen.findByText('登录工作空间');
    await interaction.type(screen.getByLabelText('服务器地址'), 'https://example.com');
    await interaction.type(screen.getByLabelText('登录名'), 'tester');
    await interaction.type(screen.getByLabelText('密码'), 'secret password');
    await interaction.click(screen.getByLabelText('记住账号'));
    await interaction.click(screen.getByRole('button', { name: '登录' }));
    await screen.findByText('你好，测试用户');
    expect(localStorage.getItem('flowdev.rememberedUsername')).toBe('tester');
    expect(bridge.stored).toBeNull();
    await logoutFromAccountMenu(interaction);
    await screen.findByText('登录工作空间');
    expect((screen.getByLabelText('登录名') as HTMLInputElement).value).toBe('tester');
    expect((screen.getByLabelText('密码') as HTMLInputElement).value).toBe('');
    view.unmount();
    const reopened = render(<App />);
    await screen.findByText('登录工作空间');
    expect((screen.getByLabelText('登录名') as HTMLInputElement).value).toBe('tester');
    expect((screen.getByLabelText('记住账号') as HTMLInputElement).checked).toBe(true);
    expect((screen.getByLabelText('保持登录') as HTMLInputElement).checked).toBe(false);
    await interaction.click(screen.getByLabelText('记住账号'));
    expect(localStorage.getItem('flowdev.rememberedUsername')).toBeNull();
    reopened.unmount();
    render(<App />);
    await screen.findByText('登录工作空间');
    expect((screen.getByLabelText('登录名') as HTMLInputElement).value).toBe('');
  });

  it('首次改密后保存新会话，重启恢复并在退出时清除', async () => {
    let validToken = 'initial-token';
    vi.stubGlobal('fetch', vi.fn(async (url: string, init: RequestInit) => {
      if (url.endsWith('/login')) {
        expect(JSON.parse(String(init.body)).remember).toBe(true);
        return json(200, { token: validToken, must_change_password: true, user });
      }
      if (url.endsWith('/change-password')) {
        validToken = 'changed-token';
        return json(200, { token: validToken, must_change_password: false, user });
      }
      if (url.endsWith('/me')) {
        expect((init.headers as Record<string, string>).Authorization).toBe('Bearer changed-token');
        return json(200, { must_change_password: false, user });
      }
      if (url.endsWith('/logout')) return json(204);
      throw new Error('unexpected request');
    }));
    const interaction = userEvent.setup();
    const view = render(<App />);
    await screen.findByText('登录工作空间');
    await interaction.type(screen.getByLabelText('服务器地址'), 'https://example.com');
    await interaction.type(screen.getByLabelText('登录名'), 'tester');
    await interaction.type(screen.getByLabelText('密码'), 'initial password');
    await interaction.click(screen.getByLabelText('保持登录'));
    await interaction.click(screen.getByRole('button', { name: '登录' }));
    await screen.findByText('设置新密码');
    expect(bridge.stored).toEqual({ server: 'https://example.com', token: 'initial-token' });
    await interaction.type(screen.getByLabelText('当前密码'), 'initial password');
    await interaction.type(screen.getByLabelText('新密码', { exact: true }), 'a new long password');
    await interaction.type(screen.getByLabelText('确认新密码'), 'a new long password');
    await interaction.click(screen.getByRole('button', { name: '保存新密码' }));
    await screen.findByText('你好，测试用户');
    expect(bridge.stored).toEqual({ server: 'https://example.com', token: 'changed-token' });
    view.unmount();
    render(<App />);
    await screen.findByText('你好，测试用户');
    await logoutFromAccountMenu(interaction);
    await screen.findByText('登录工作空间');
    expect(bridge.stored).toBeNull();
  });

  it('网络不可用时保留会话，令牌失效时清除会话', async () => {
    bridge.stored = { server: 'https://example.com', token: 'existing-token' };
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('offline')));
    const view = render(<App />);
    await screen.findByText(/暂时无法验证已保存的登录/);
    expect(bridge.stored?.token).toBe('existing-token');
    view.unmount();
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(json(401, { error: 'unauthorized' })));
    render(<App />);
    await screen.findByText(/保存的登录已失效/);
    await waitFor(() => expect(bridge.stored).toBeNull());
  });

  it('首次登录无法保存凭据时，在改密页面提示并清除旧凭据', async () => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.endsWith('/me')) throw new Error('offline');
      if (url.endsWith('/login')) return json(200, { token: 'new-token', must_change_password: true, user });
      throw new Error('unexpected request');
    }));
    bridge.stored = { server: 'https://example.com', token: 'old-token' };
    bridge.failSave = true;
    const interaction = userEvent.setup();
    render(<App />);
    await screen.findByText(/暂时无法验证已保存的登录/);
    await interaction.type(screen.getByLabelText('服务器地址'), 'https://example.com');
    await interaction.type(screen.getByLabelText('登录名'), 'tester');
    await interaction.type(screen.getByLabelText('密码'), 'initial password');
    await interaction.click(screen.getByLabelText('保持登录'));
    await interaction.click(screen.getByRole('button', { name: '登录' }));
    await screen.findByText('设置新密码');
    expect(screen.getByRole('status').textContent).toContain('无法保存登录状态');
    expect(bridge.stored).toBeNull();
  });

  it('账号菜单展示身份，支持按 Esc 或点击外部收起', async () => {
    bridge.stored = { server: 'https://example.com', token: 'existing-token' };
    vi.stubGlobal('fetch', vi.fn(async () => json(200, { must_change_password: false, user })));
    const interaction = userEvent.setup();
    render(<App />);
    await screen.findByText('你好，测试用户');
    const trigger = screen.getByRole('button', { name: '账号菜单：测试用户' });
    expect(screen.queryByRole('button', { name: '退出登录' })).toBeNull();
    expect(screen.queryByRole('menu')).toBeNull();

    await interaction.click(trigger);
    const menu = await screen.findByRole('menu', { name: '账号菜单' });
    expect(within(menu).getByText('@tester')).toBeTruthy();
    expect(within(menu).getByText('团队成员')).toBeTruthy();
    expect(document.activeElement).toBe(within(menu).getByRole('menuitem', { name: '账号设置' }));
    expect(within(menu).getAllByRole('menuitem').map(item => item.textContent)).toEqual(['账号设置', '退出登录', '退出客户端']);
    expect(trigger.getAttribute('aria-expanded')).toBe('true');

    await interaction.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(trigger);
    expect(trigger.getAttribute('aria-expanded')).toBe('false');

    await interaction.click(trigger);
    expect(screen.getByRole('menu', { name: '账号菜单' })).toBeTruthy();
    await interaction.click(screen.getByText('你好，测试用户'));
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('从头像菜单打开账号设置并退出客户端', async () => {
    bridge.stored = { server: 'https://example.com', token: 'existing-token' };
    vi.stubGlobal('fetch', vi.fn(async () => json(200, { must_change_password: false, user })));
    const interaction = userEvent.setup();
    render(<App />);
    await screen.findByText('你好，测试用户');
    const trigger = screen.getByRole('button', { name: '账号菜单：测试用户' });
    await interaction.click(trigger);
    await interaction.click(within(screen.getByRole('menu')).getByRole('menuitem', { name: '账号设置' }));
    expect(screen.getByRole('heading', { name: '个人账号' })).toBeTruthy();
    expect(screen.queryByRole('menu')).toBeNull();
    await interaction.click(trigger);
    await interaction.click(within(screen.getByRole('menu')).getByRole('menuitem', { name: '退出客户端' }));
    expect(invoke).toHaveBeenCalledWith('exit_app');
    expect(bridge.stored?.token).toBe('existing-token');
  });

  it('退出时删除凭据失败则保留当前登录并提示', async () => {
    bridge.stored = { server: 'https://example.com', token: 'existing-token' };
    vi.stubGlobal('fetch', vi.fn(async () => json(200, { must_change_password: false, user })));
    const interaction = userEvent.setup();
    render(<App />);
    await screen.findByText('你好，测试用户');
    bridge.failDelete = true;
    await logoutFromAccountMenu(interaction);
    await screen.findByRole('alert');
    expect(screen.getByRole('alert').textContent).toContain('无法删除保存的登录状态');
    expect(screen.getByText('你好，测试用户')).toBeTruthy();
    expect(bridge.stored?.token).toBe('existing-token');
  });
});
