// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import App from './App';

const bridge = vi.hoisted(() => ({
  stored: { server: 'https://example.com', token: 'session-token' } as null | { server: string; token: string },
  show: vi.fn(async () => undefined),
  focus: vi.fn(async () => undefined),
  unminimize: vi.fn(async () => undefined),
  initialUrls: null as string[] | null,
  onLink: null as null | ((urls: string[]) => void),
}));

vi.mock('@tauri-apps/plugin-deep-link', () => ({
  getCurrent: vi.fn(async () => bridge.initialUrls),
  onOpenUrl: vi.fn(async (handler: (urls: string[]) => void) => { bridge.onLink = handler; return () => { bridge.onLink = null; }; }),
}));

vi.mock('@tauri-apps/api/core', () => ({
  isTauri: () => true,
  invoke: vi.fn(async (command: string) => {
    if (command === 'load_session') return bridge.stored;
    if (command === 'delete_session') { bridge.stored = null; return; }
    if (command === 'save_session') return;
    throw new Error(`unexpected command: ${command}`);
  }),
}));

vi.mock('@tauri-apps/api/window', () => ({
  getCurrentWindow: () => ({ show: bridge.show, unminimize: bridge.unminimize, setFocus: bridge.focus }),
}));

const currentUser = { id: '1', username: 'tester', display_name: '测试用户', active: true };
const baseTask = {
  id: '31', number: 'FD-000031', project_id: '7', project_name: '支付平台', project_archived: false,
  title: '修复登录失效问题', description: '复现步骤：重新打开客户端后登录状态丢失。', priority: 'high', status: 'pending', due_at: null,
  creator: currentUser, assignee: null, version: 5, overdue: false, can_edit: true, can_assign: true, can_claim: false,
  can_start: false, can_submit: false, can_transfer: false, can_accept: false, can_reject: false,
  can_cancel: true, can_reopen: false, images: [], created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z',
};

function json(status: number, value?: unknown) {
  return new Response(value === undefined ? null : JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

function listResponse(id: string, taskId: string) {
  return {
    items: [{
      id, kind: 'task.assigned', title: '新任务分派', body: `请处理任务 ${taskId}`, project_id: '7', task_id: taskId,
      read_at: null, created_at: '2026-12-17T10:00:00Z', accessible: true,
    }],
    total: 1, unread_count: 1, page: 1, page_size: 30,
  };
}

function pendingEventStream(signal?: AbortSignal) {
  return new Response(new ReadableStream<Uint8Array>({
    start(controller) {
      signal?.addEventListener('abort', () => controller.error(new DOMException('aborted', 'AbortError')), { once: true });
    },
  }), { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
}

describe('消息到任务详情联调', () => {
  beforeEach(() => {
    bridge.stored = { server: 'https://example.com', token: 'session-token' };
    bridge.show.mockClear(); bridge.unminimize.mockClear(); bridge.focus.mockClear();
    bridge.initialUrls = null; bridge.onLink = null;
    localStorage.clear();
  });
  afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.clearAllMocks(); });

  it('冷启动链接在登录后经服务端授权打开任务，运行中失权时不展示任务', async () => {
    bridge.stored = null;
    bridge.initialUrls = ['flowdev://task/31'];
    const requests: string[] = [];
    vi.stubGlobal('fetch', vi.fn(async (input: string, init: RequestInit = {}) => {
      const url = new URL(input); const method = (init.method ?? 'GET').toUpperCase();
      requests.push(url.pathname);
      if (url.pathname === '/api/v1/auth/login') return json(200, { token: 'session-token', must_change_password: false, user: currentUser });
      if (url.pathname === '/api/v1/notifications' && method === 'GET') return json(200, {items: [], total: 0, unread_count: 0, page: 1, page_size: 30});
      if (url.pathname === '/api/v1/notifications/stream') return pendingEventStream(init.signal ?? undefined);
      if (url.pathname.startsWith('/api/v1/notifications/devices/')) return json(200, {});
      if (url.pathname === '/api/v1/tasks/31') return json(200, baseTask);
      if (url.pathname === '/api/v1/tasks/999') return json(403, { error: 'forbidden' });
      if (url.pathname.endsWith('/comments') || url.pathname.endsWith('/history')) return json(200, {items: [], total: 0, page: 1, page_size: 20});
      if (url.pathname === '/api/v1/images/policy') return json(200, { max_bytes: 20971520, max_per_upload: 10, max_per_task: 50, max_per_comment: 10, allowed_types: ['image/png'] });
      throw new Error(`unexpected request ${url.pathname}`);
    }));
    const interaction = userEvent.setup();
    render(<App />);
    await screen.findByText('登录工作空间');
    expect(requests).not.toContain('/api/v1/tasks/31');
    await interaction.type(screen.getByLabelText('服务器地址'), 'https://example.com');
    await interaction.type(screen.getByLabelText('登录名'), 'tester');
    await interaction.type(screen.getByLabelText('密码'), 'password');
    await interaction.click(screen.getByRole('button', {name: '登录'}));
    await screen.findByText('修复登录失效问题');
    expect(requests).toContain('/api/v1/tasks/31');
    bridge.onLink?.(['flowdev://task/999']);
    await waitFor(() => expect(requests).toContain('/api/v1/tasks/999'));
    await screen.findByRole('alert');
    expect(screen.queryByText('修复登录失效问题')).toBeNull();
  });

  it('点击消息后唤起窗口并打开任务，只有任务成功加载后才标记该消息已读', async () => {
    const marked: string[] = [];
    let taskFetched = false;
    vi.stubGlobal('fetch', vi.fn(async (input: string, init: RequestInit = {}) => {
      const url = new URL(input);
      const method = (init.method ?? 'GET').toUpperCase();
      if (url.pathname === '/api/v1/auth/me') return json(200, { must_change_password: false, user: currentUser });
      if (url.pathname === '/api/v1/notifications' && method === 'GET') return json(200, listResponse('2', '31'));
      if (url.pathname === '/api/v1/notifications/stream') return pendingEventStream(init.signal ?? undefined);
      if (url.pathname.startsWith('/api/v1/notifications/devices/') && method === 'PUT') {
        const body = JSON.parse(String(init.body)) as { desktop_enabled: boolean; platform: string };
        return json(200, { device_id: 'test-device', platform: body.platform, desktop_enabled: body.desktop_enabled, updated_at: '2026-12-17T10:00:00Z' });
      }
      if (url.pathname === '/api/v1/notifications/2/read' && method === 'POST') {
        expect(taskFetched).toBe(true);
        marked.push('2');
        return json(200, { notification: { ...listResponse('2', '31').items[0], read_at: '2026-12-17T10:05:00Z' }, unread_count: 0 });
      }
      if (url.pathname === '/api/v1/tasks/31' && method === 'GET') {
        taskFetched = true;
        return json(200, baseTask);
      }
      if (url.pathname === '/api/v1/tasks/31/comments') return json(200, { items: [], total: 0, page: 1, page_size: 20 });
      if (url.pathname === '/api/v1/tasks/31/history') return json(200, { items: [], total: 0, page: 1, page_size: 20 });
      if (url.pathname === '/api/v1/images/policy') return json(200, { max_bytes: 20971520, max_per_upload: 10, max_per_task: 50, max_per_comment: 10, allowed_types: ['image/png'] });
      throw new Error(`unexpected request: ${method} ${url.pathname}`);
    }));
    const interaction = userEvent.setup();
    render(<App />);
    await screen.findByText('你好，测试用户');
    await interaction.click(await screen.findByRole('button', { name: '消息中心，1 条未读' }));
    await screen.findByText('请处理任务 31');
    await interaction.click(screen.getByRole('button', { name: '未读消息：新任务分派，打开任务' }));
    await screen.findByText('修复登录失效问题');
    await waitFor(() => expect(marked).toEqual(['2']));
    expect(bridge.show).toHaveBeenCalledTimes(1);
    expect(bridge.unminimize).toHaveBeenCalledTimes(1);
    expect(bridge.focus).toHaveBeenCalledTimes(1);
  });

  it('任务打开失败时保留消息未读，返回消息中心仍可再次查看', async () => {
    const marked: string[] = [];
    vi.stubGlobal('fetch', vi.fn(async (input: string, init: RequestInit = {}) => {
      const url = new URL(input);
      const method = (init.method ?? 'GET').toUpperCase();
      if (url.pathname === '/api/v1/auth/me') return json(200, { must_change_password: false, user: currentUser });
      if (url.pathname === '/api/v1/notifications' && method === 'GET') return json(200, listResponse('3', '999'));
      if (url.pathname === '/api/v1/notifications/stream') return pendingEventStream(init.signal ?? undefined);
      if (url.pathname.startsWith('/api/v1/notifications/devices/') && method === 'PUT') {
        const body = JSON.parse(String(init.body)) as { desktop_enabled: boolean; platform: string };
        return json(200, { device_id: 'test-device', platform: body.platform, desktop_enabled: body.desktop_enabled, updated_at: '2026-12-17T10:00:00Z' });
      }
      if (url.pathname.includes('/notifications/') && url.pathname.endsWith('/read')) {
        marked.push(url.pathname);
        return json(200, { notification: null, unread_count: 0 });
      }
      if (url.pathname === '/api/v1/tasks/999') return json(404, { error: 'not_found', message: 'missing' });
      throw new Error(`unexpected request: ${method} ${url.pathname}`);
    }));
    const interaction = userEvent.setup();
    render(<App />);
    await screen.findByText('你好，测试用户');
    await interaction.click(await screen.findByRole('button', { name: '消息中心，1 条未读' }));
    await interaction.click(await screen.findByRole('button', { name: '未读消息：新任务分派，打开任务' }));
    await screen.findByText('任务不存在，或你已无权访问该项目。');
    expect(marked).toEqual([]);
    await interaction.click(screen.getByRole('button', { name: /返回消息中心/ }));
    expect(await screen.findByRole('button', { name: '未读消息：新任务分派，打开任务' })).toBeTruthy();
    expect(marked).toEqual([]);
  });
});
