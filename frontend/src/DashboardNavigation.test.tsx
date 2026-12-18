// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import App from './App';

const bridge = vi.hoisted(() => ({ stored: { server: 'https://example.com', token: 'session-token' } as null | { server: string; token: string } }));

vi.mock('@tauri-apps/plugin-deep-link', () => ({ getCurrent: vi.fn(async () => null), onOpenUrl: vi.fn(async () => () => undefined) }));
vi.mock('@tauri-apps/api/core', () => ({
  isTauri: () => true,
  invoke: vi.fn(async (command: string) => { if (command === 'load_session') return bridge.stored; throw new Error(`unexpected command: ${command}`); }),
}));
vi.mock('@tauri-apps/api/window', () => ({ getCurrentWindow: () => ({ show: vi.fn(async () => undefined), unminimize: vi.fn(async () => undefined), setFocus: vi.fn(async () => undefined) }) }));

const user = { id: '1', username: 'tester', display_name: '测试用户', active: true };
const task = {
  id: '31', number: 'FD-000031', project_id: '7', project_name: '支付平台', project_archived: false,
  title: '修复登录失效问题', description: '复现步骤：重新打开客户端后登录状态丢失。', priority: 'high', status: 'in_progress', due_at: '2026-12-18T20:00:00Z',
  creator: user, assignee: user, version: 5, overdue: false, can_edit: true, can_assign: true, can_claim: false,
  can_start: false, can_submit: true, can_transfer: true, can_accept: false, can_reject: false,
  can_cancel: true, can_reopen: false, images: [], created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z',
};
function json(status: number, value: unknown) { return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } }); }
function pendingStream(signal?: AbortSignal) {
  return new Response(new ReadableStream<Uint8Array>({ start(controller) { signal?.addEventListener('abort', () => controller.error(new DOMException('aborted', 'AbortError')), { once: true }); } }), { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
}

describe('工作台任务导航', () => {
  beforeEach(() => { bridge.stored = { server: 'https://example.com', token: 'session-token' }; localStorage.clear(); });
  afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.clearAllMocks(); });

  it('从工作台打开截止任务，返回后回到数据概览', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: string, init: RequestInit = {}) => {
      const path = new URL(input).pathname;
      if (path === '/api/v1/auth/me') return json(200, { must_change_password: false, user });
      if (path === '/api/v1/dashboard') return json(200, {
        generated_at: '2026-12-18T10:00:00Z', due_soon_until: '2026-12-19T10:00:00Z',
        overview: { project_count: 1, unfinished: 1, my_todo: 1, my_review: 0, unassigned: 0, overdue: 0, due_soon: 1, by_status: { pending: 0, in_progress: 1, pending_acceptance: 0, completed: 0, cancelled: 0 } },
        due_soon: [task], overdue: [], activity: [],
      });
      if (path === '/api/v1/notifications') return json(200, { items: [], total: 0, unread_count: 0, page: 1, page_size: 30 });
      if (path === '/api/v1/notifications/stream') return pendingStream(init.signal ?? undefined);
      if (path.startsWith('/api/v1/notifications/devices/')) return json(200, {});
      if (path === '/api/v1/tasks/31') return json(200, task);
      if (path.endsWith('/comments') || path.endsWith('/history')) return json(200, { items: [], total: 0, page: 1, page_size: 20 });
      if (path === '/api/v1/images/policy') return json(200, { max_bytes: 20971520, max_per_upload: 10, max_per_task: 50, max_per_comment: 10, allowed_types: ['image/png'] });
      throw new Error(`unexpected request ${path}`);
    }));
    const interaction = userEvent.setup();
    render(<App />);
    await interaction.click(await screen.findByRole('button', { name: '打开任务 FD-000031：修复登录失效问题' }));
    await screen.findByText(/复现步骤：重新打开客户端后登录状态丢失/);
    const back = screen.getAllByRole('button', { name: /返回工作台/ }).find(button => button.classList.contains('back-button'));
    expect(back).toBeTruthy();
    await interaction.click(back!);
    expect(await screen.findByLabelText('任务概览')).toBeTruthy();
    expect(screen.getByRole('button', { name: '打开任务 FD-000031：修复登录失效问题' })).toBeTruthy();
  });
});
