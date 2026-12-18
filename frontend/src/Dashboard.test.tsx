// @vitest-environment jsdom
import React from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError, DashboardApi, DashboardData, TaskUser, dashboardFrom } from './api';
import Dashboard from './Dashboard';

const admin: TaskUser = { id: '1', username: 'admin', display_name: '管理员', active: true };
const bob: TaskUser = { id: '8', username: 'bob', display_name: '李四', active: true };

function dashboard(overrides: Partial<DashboardData> = {}): DashboardData {
  return {
    generated_at: '2026-12-18T10:00:00Z',
    due_soon_until: '2026-12-19T10:00:00Z',
    overview: {
      project_count: 2, unfinished: 5, my_todo: 2, my_review: 1, unassigned: 1, overdue: 1, due_soon: 1,
      by_status: { pending: 2, in_progress: 2, pending_acceptance: 1, completed: 4, cancelled: 1 },
    },
    due_soon: [{
      id: '31', number: 'FD-000031', title: '修复登录失效问题', project_id: '7', project_name: '支付平台',
      status: 'in_progress', priority: 'high', due_at: '2026-12-18T20:00:00Z', assignee: bob, overdue: false,
    }],
    overdue: [{
      id: '32', number: 'FD-000032', title: '核对退款记录', project_id: '8', project_name: '结算中心',
      status: 'pending', priority: 'urgent', due_at: '2026-12-18T08:00:00Z', assignee: null, overdue: true,
    }],
    activities: [
      {
        id: 'h1', task_id: '33', task_number: 'FD-000033', task_title: '优化任务列表加载', project_id: '7', project_name: '支付平台',
        actor_id: admin.id, actor_username: admin.username, actor_name: admin.display_name, action: 'task.assigned',
        details: { assignee_display_name: bob.display_name }, created_at: '2026-12-18T09:55:00Z',
      },
      {
        id: 'h2', task_id: '34', task_number: 'FD-000034', task_title: '补充导出功能', project_id: '8', project_name: '结算中心',
        actor_id: '9', actor_username: 'carol', actor_name: '王五', action: 'task.transferred',
        details: { from: { display_name: '张三' }, to: { display_name: '李四' }, note: '请接手排查' }, created_at: '2026-12-18T09:00:00Z',
      },
    ],
    ...overrides,
  };
}

function setup(api: DashboardApi, overrides: Partial<React.ComponentProps<typeof Dashboard>> = {}) {
  const props: React.ComponentProps<typeof Dashboard> = {
    api, displayName: '测试用户', onOpenTask: vi.fn(), onOpenTasks: vi.fn(), onOpenProjects: vi.fn(), onSessionExpired: vi.fn(), ...overrides,
  };
  const view = render(<Dashboard {...props} />);
  return { ...props, view };
}

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe('Dashboard', () => {
  it('展示真实概览、状态分布、即将到期任务和协作动态，并可打开任务', async () => {
    const api = { getDashboard: vi.fn(async () => dashboard()) };
    const props = setup(api);
    await screen.findByText('修复登录失效问题');

    const unfinished = screen.getByText('未完成任务').closest('article');
    expect(unfinished).not.toBeNull();
    expect(within(unfinished!).getByText('5')).toBeTruthy();
    expect(unfinished!.textContent).toContain('来自 2 个可访问项目');
    const overdue = within(screen.getByLabelText('任务概览')).getByText('已逾期').closest('article');
    expect(within(overdue!).getByText('1')).toBeTruthy();
    expect(screen.getByRole('progressbar', { name: '处理中任务占比' }).getAttribute('aria-valuenow')).toBe('2');
    expect(screen.getByText(/完成 4 · 取消 1/)).toBeTruthy();
    expect(screen.getByText('管理员').closest('.activity-sentence')?.textContent).toContain('李四');
    expect(screen.getByText('请接手排查')).toBeTruthy();

    const user = userEvent.setup();
    await user.click(screen.getByRole('tab', { name: /已逾期/ }));
    expect(screen.getByText('核对退款记录')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '打开任务 FD-000032：核对退款记录' }));
    expect(props.onOpenTask).toHaveBeenCalledWith('32');

    await user.click(screen.getByRole('button', { name: '打开任务 FD-000033：优化任务列表加载' }));
    expect(props.onOpenTask).toHaveBeenCalledWith('33');
    await user.click(screen.getByRole('button', { name: /打开我的待办/ }));
    expect(props.onOpenTasks).toHaveBeenCalledOnce();
  });

  it('空数据时展示说明，且不会把空列表显示为加载失败', async () => {
    const empty = dashboard({
      overview: { project_count: 0, unfinished: 0, my_todo: 0, my_review: 0, unassigned: 0, overdue: 0, due_soon: 0, by_status: { pending: 0, in_progress: 0, pending_acceptance: 0, completed: 0, cancelled: 0 } },
      due_soon: [], overdue: [], activities: [],
    });
    setup({ getDashboard: vi.fn(async () => empty) });
    await screen.findByText('未来 24 小时没有到期任务');
    expect(screen.getByText('目前没有未完成任务')).toBeTruthy();
    expect(screen.getByText('暂无协作动态')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('首次加载失败可以重试，401 则通知会话失效', async () => {
    const api = { getDashboard: vi.fn().mockRejectedValueOnce(new ApiError('服务暂时不可用。', 503)).mockResolvedValueOnce(dashboard()) };
    const props = setup(api);
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', expect.stringContaining('服务暂时不可用'));
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: /重新加载/ }));
    await screen.findByText('修复登录失效问题');

    const unauthorized = setup({ getDashboard: vi.fn(async () => { throw new ApiError('unauthorized', 401); }) }, { onSessionExpired: vi.fn() });
    await waitFor(() => expect(unauthorized.onSessionExpired).toHaveBeenCalledOnce());
  });

  it('刷新失败保留已加载数据，并在新通知信号到来时静默更新概览', async () => {
    const first = dashboard();
    const second = dashboard({ overview: { ...first.overview, unfinished: 9 }, activities: [] });
    const getDashboard = vi.fn().mockResolvedValueOnce(first).mockRejectedValueOnce(new ApiError('网络暂时中断。', 503)).mockResolvedValueOnce(second);
    const api = { getDashboard };
    const props = setup(api);
    await screen.findByText('修复登录失效问题');
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: '刷新' }));
    expect(await screen.findByText(/当前仍显示上次加载的数据/)).toBeTruthy();
    expect(screen.getByText('修复登录失效问题')).toBeTruthy();

    props.view.rerender(<Dashboard {...props} refreshSignal="notification-101" />);
    await waitFor(() => expect(screen.getByText('未完成任务').closest('article')?.textContent).toContain('9'));
    expect(screen.getByText('暂无协作动态')).toBeTruthy();
  });

  it('将服务端快照标准化为驾驶舱数据，保留截止列表与时间边界', () => {
    const parsed = dashboardFrom({
      generated_at: '2026-12-18T10:00:00Z', due_soon_until: '2026-12-19T10:00:00Z',
      overview: { project_count: 1, unfinished: 2, my_todo: 1, my_review: 0, unassigned: 1, overdue: 0, due_soon: 1, by_status: { pending: 1, in_progress: 1, pending_acceptance: 0, completed: 3, cancelled: 0 } },
      due_soon: [{ id: 31, number: 'FD-000031', title: '修复登录失效问题', status: 'in_progress', priority: 'high', due_at: '2026-12-18T20:00:00Z', assignee: { id: 8, username: 'bob', display_name: '李四', active: true }, overdue: false }],
      overdue: [], activity: [{ id: 'h1', task_id: '31', task_number: 'FD-000031', task_title: '修复登录失效问题', actor_name: '管理员', action: 'task.started', details: { from: 'pending', to: 'in_progress' }, created_at: '2026-12-18T09:00:00Z' }],
    });
    expect(parsed.overview.by_status.completed).toBe(3);
    expect(parsed.due_soon[0]).toMatchObject({ id: '31', assignee: { display_name: '李四' }, status: 'in_progress' });
    expect(parsed.activities[0]).toMatchObject({ id: 'h1', task_id: '31', action: 'task.started' });
    expect(parsed.due_soon_until).toBe('2026-12-19T10:00:00Z');
  });
});
