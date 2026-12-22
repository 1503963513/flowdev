// @vitest-environment jsdom
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, createNotificationsApi, NotificationItem, NotificationStreamEvent, NotificationsApi } from './api';
import MessageCenter from './MessageCenter';
import { DesktopNotifier, DesktopPermission } from './desktopNotifications';
import { TaskbarAttention } from './taskbarAttention';
import { useNotificationRuntime } from './useNotificationRuntime';

const user = { id: '1', username: 'tester', display_name: '测试用户' };

function makeItem(overrides: Partial<NotificationItem> = {}): NotificationItem {
  return {
    id: '1',
    kind: 'task.assigned',
    title: '新任务分派',
    body: '请查看任务 F-101',
    project_id: '7',
    task_id: '31',
    read_at: null,
    read: false,
    accessible: true,
    created_at: '2026-12-17T10:00:00Z',
    ...overrides,
  };
}

function makeNotifier(initial: DesktopPermission = 'granted', requested: DesktopPermission = initial) {
  let activate: ((notificationId: string) => void) | null = null;
  const notifier: DesktopNotifier = {
    permission: vi.fn(async () => initial),
    requestPermission: vi.fn(async () => requested),
    show: vi.fn(async () => true),
    onActivate: vi.fn(async handler => {
      activate = handler;
      return () => { activate = null; };
    }),
  };
  return { notifier, activate: (id: string) => activate?.(id) };
}

function makeFakeApi(initial: NotificationItem[]) {
  let items = initial.map(item => ({ ...item }));
  let emit: ((event: NotificationStreamEvent) => void) | null = null;
  const listNotifications = vi.fn(async (params: { page?: number; pageSize?: number; unreadOnly?: boolean } = {}) => {
    const filtered = params.unreadOnly ? items.filter(item => !item.read) : items;
    return {
      items: filtered,
      total: filtered.length,
      unread_count: items.filter(item => !item.read).length,
      page: params.page ?? 1,
      page_size: params.pageSize ?? 30,
    };
  });
  const markNotificationRead = vi.fn(async (id: string) => {
    const existing = items.find(item => item.id === id);
    const updated = existing ? { ...existing, read: true, read_at: '2026-12-17T10:10:00Z' } : null;
    if (updated) items = items.map(item => item.id === id ? updated : item);
    return { notification: updated, unread_count: items.filter(item => !item.read).length };
  });
  const markAllNotificationsRead = vi.fn(async () => {
    const updated = items.filter(item => !item.read).length;
    items = items.map(item => item.read ? item : { ...item, read: true, read_at: '2026-12-17T10:11:00Z' });
    return { updated, unread_count: 0 };
  });
  const listNotificationDevices = vi.fn(async () => []);
  const updateNotificationDevice = vi.fn(async (deviceId: string, input: { platform?: string; desktop_enabled: boolean }) => ({
    device_id: deviceId,
    platform: input.platform ?? 'web',
    desktop_enabled: input.desktop_enabled,
    updated_at: '2026-12-17T10:00:00Z',
  }));
  const streamNotifications = vi.fn(async ({ signal, onEvent, onOpen }: { signal: AbortSignal; onEvent: (event: NotificationStreamEvent) => void; onOpen?: () => void }) => {
    emit = onEvent;
    onOpen?.();
    await new Promise<void>(resolve => signal.addEventListener('abort', () => resolve(), { once: true }));
  });
  const api: NotificationsApi = {
    listNotifications,
    markNotificationRead,
    markAllNotificationsRead,
    listNotificationDevices,
    updateNotificationDevice,
    streamNotifications,
  };
  return { api, emit: (event: NotificationStreamEvent) => emit?.(event), markNotificationRead, markAllNotificationsRead, updateNotificationDevice, streamNotifications, listNotifications };
}

function Harness({ api, notifier, onOpenTask, attention, pollIntervalMs = 60000 }: {
  api: NotificationsApi;
  notifier: DesktopNotifier;
  onOpenTask: (taskId: string, notificationId: string) => void;
  attention?: TaskbarAttention;
  pollIntervalMs?: number;
}) {
  const runtime = useNotificationRuntime({ api, userId: user.id, notifier, attention, onOpenTask, onSessionExpired: vi.fn(), pollIntervalMs });
  return <>
    <output data-testid="unread-count">{runtime.unreadCount}</output>
    <output data-testid="prompt-open">{runtime.permissionPromptOpen ? "open" : "closed"}</output>
    <MessageCenter runtime={runtime} />
  </>;
}

describe('消息中心与桌面通知', () => {
  beforeEach(() => {
    localStorage.clear();
    // jsdom does not implement the native dialog top layer.
    HTMLDialogElement.prototype.showModal = function () { this.open = true; };
    HTMLDialogElement.prototype.close = function () { this.open = false; };
  });
  afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.clearAllMocks(); });

  it('聚合相邻讨论，展开后独立跳转，组已读只同步组内未读项', async () => {
    const discussion = { kind: 'comment.created', title: '任务有新讨论', body: '李四 在任务 FD-000002《测试》中发表了评论。' };
    const fake = makeFakeApi([
      makeItem({ ...discussion, id: '4' }), makeItem({ ...discussion, id: '3', read: true }), makeItem({ ...discussion, id: '2' }),
      makeItem({ id: '1', kind: 'task.transferred', body: '张三 将任务 FD-000002《测试》转派给 李四。' }),
    ]);
    const interaction = userEvent.setup();
    const onOpenTask = vi.fn();
    render(<Harness api={fake.api} notifier={makeNotifier().notifier} onOpenTask={onOpenTask} />);
    await screen.findByText('发表了 3 条评论');
    expect(screen.getByText('流转：张三 → 李四')).toBeTruthy();
    await interaction.click(screen.getByRole('button', { name: '讨论' }));
    expect(screen.queryByText('流转：张三 → 李四')).toBeNull();
    await interaction.click(screen.getByRole('button', { name: '展开 3 条' }));
    expect(onOpenTask).not.toHaveBeenCalled();
    const details = within(screen.getByRole('list', { name: '消息明细' }));
    await interaction.click(details.getAllByRole('button', { name: '打开任务' })[1]);
    expect(onOpenTask).toHaveBeenCalledWith('31', '3');
    await interaction.click(screen.getByRole('button', { name: '收起' }));
    await interaction.click(screen.getByRole('button', { name: '标为已读' }));
    await waitFor(() => expect(screen.getByTestId('unread-count').textContent).toBe('1'));
    expect(fake.markNotificationRead.mock.calls).toEqual([['4'], ['2']]);
    expect(fake.markAllNotificationsRead).not.toHaveBeenCalled();
    expect(onOpenTask).toHaveBeenCalledTimes(1);
    await interaction.click(screen.getByRole('button', { name: '待验收' }));
    await interaction.click(screen.getByRole('button', { name: '查看全部消息' }));
    expect(screen.getByText('流转：张三 → 李四')).toBeTruthy();
    expect(fake.listNotifications).toHaveBeenCalledTimes(1);
  });
  it('首次加载不刷屏，实时消息弹出桌面通知，点击通知打开任务并同步已读', async () => {
    const first = makeItem({ id: '1', task_id: '31', body: '请查看复现步骤' });
    const second = makeItem({ id: '2', kind: 'comment.created', title: '任务讨论', body: '请确认这个修复方案', task_id: '32' });
    const third = makeItem({ id: '3', kind: 'task.transferred', title: '任务转派', body: '任务已转派给你', task_id: '33' });
    const fake = makeFakeApi([first]);
    const { notifier, activate } = makeNotifier('granted');
    const onOpenTask = vi.fn();
    render(<Harness api={fake.api} notifier={notifier} onOpenTask={onOpenTask} />);
    await screen.findByText('请查看复现步骤');
    await waitFor(() => expect(fake.streamNotifications).toHaveBeenCalled());
    expect(notifier.show).not.toHaveBeenCalled();
    expect(screen.getByTestId('unread-count').textContent).toBe('1');

    act(() => { fake.emit({ type: 'notification', notification: second }); });
    await screen.findByText('请确认这个修复方案');
    expect(notifier.show).toHaveBeenCalledTimes(1);
    expect(vi.mocked(notifier.show).mock.calls[0][0]).toMatchObject({ id: '2', title: '任务讨论', body: '请确认这个修复方案' });
    expect(screen.getByTestId('unread-count').textContent).toBe('2');

    act(() => { activate('2'); });
    expect(onOpenTask).toHaveBeenCalledWith('32', '2');
    expect(fake.markNotificationRead).not.toHaveBeenCalled();

    const interaction = userEvent.setup();
    const row = screen.getByText('请确认这个修复方案').closest('li')!;
    await interaction.click(within(row).getByRole('button', { name: '标为已读' }));
    await waitFor(() => expect(fake.markNotificationRead).toHaveBeenCalledWith('2'));
    await waitFor(() => expect(screen.getByTestId('unread-count').textContent).toBe('1'));

    act(() => { fake.emit({ type: 'read', id: '1', read_at: '2026-12-17T11:00:00Z', unread_count: 0 }); });
    await waitFor(() => expect(screen.getByTestId('unread-count').textContent).toBe('0'));

    act(() => { fake.emit({ type: 'notification', notification: third }); });
    await screen.findByText('任务已转派给你');
    expect(notifier.show).toHaveBeenCalledTimes(2);
    expect(screen.getByTestId('unread-count').textContent).toBe('1');
    act(() => { fake.emit({ type: 'read_all', unread_count: 0 }); });
    await waitFor(() => expect(screen.getByTestId('unread-count').textContent).toBe('0'));
    expect(screen.queryByLabelText('未读')).toBeNull();
    expect(notifier.show).toHaveBeenCalledTimes(2);
  });

  it('New unread messages request taskbar flashing, excluding initial history, duplicates, read messages and manual tests', async () => {
    const first = makeItem({ id: '1', task_id: '31' });
    const second = makeItem({ id: '2', kind: 'comment.created', title: 'New comment', body: 'Review reproduction', task_id: '32' });
    const alreadyRead = makeItem({ id: '3', title: 'Earlier update', body: 'No alert needed', read: true, task_id: '33' });
    const fake = makeFakeApi([first]);
    const { notifier } = makeNotifier('granted');
    const attention: TaskbarAttention = { request: vi.fn(async () => true), clear: vi.fn(async () => undefined) };
    const interaction = userEvent.setup();
    const view = render(<Harness api={fake.api} notifier={notifier} attention={attention} onOpenTask={vi.fn()} />);
    await screen.findByText(/F-101/);
    await waitFor(() => expect(fake.streamNotifications).toHaveBeenCalled());
    expect(attention.request).not.toHaveBeenCalled();

    act(() => { fake.emit({ type: 'notification', notification: second }); });
    await screen.findByText('Review reproduction');
    expect(attention.request).toHaveBeenCalledTimes(1);

    act(() => { fake.emit({ type: 'notification', notification: { ...second, body: 'Duplicate delivery' } }); });
    act(() => { fake.emit({ type: 'notification', notification: alreadyRead }); });
    await screen.findByText('Earlier update');
    expect(attention.request).toHaveBeenCalledTimes(1);

    await interaction.click(screen.getByText('设置与测试'));
    await interaction.click(screen.getByRole('button', { name: '发送测试通知' }));
    await waitFor(() => expect(notifier.show).toHaveBeenCalledWith(expect.objectContaining({ id: 'flowdev-desktop-test' })));
    expect(attention.request).toHaveBeenCalledTimes(1);
    view.unmount();
    expect(attention.clear).toHaveBeenCalledOnce();
  });

  it('Polling new unread messages also flashes the taskbar, independently of desktop notifications and attention errors', async () => {
    localStorage.setItem('flowdev.desktopNotifications.enabled', 'false');
    const first = makeItem({ id: '1' });
    const second = makeItem({ id: '2', title: 'Polled update', body: 'Please review the new task' });
    const fake = makeFakeApi([first]);
    fake.listNotifications
      .mockResolvedValueOnce({ items: [first], total: 1, unread_count: 1, page: 1, page_size: 30 })
      .mockResolvedValue({ items: [second, first], total: 2, unread_count: 2, page: 1, page_size: 30 });
    const { notifier } = makeNotifier('granted');
    const attention: TaskbarAttention = { request: vi.fn(async () => { throw new Error('attention unavailable'); }), clear: vi.fn(async () => undefined) };
    render(<Harness api={fake.api} notifier={notifier} attention={attention} onOpenTask={vi.fn()} pollIntervalMs={20} />);
    await screen.findByText(/F-101/);
    expect(attention.request).not.toHaveBeenCalled();
    await waitFor(() => expect(attention.request).toHaveBeenCalledTimes(1));
    await screen.findByText('Please review the new task');
    expect(screen.getByTestId('unread-count').textContent).toBe('2');
    expect(notifier.show).not.toHaveBeenCalled();
  });

  it('隐藏失权消息的正文并禁止打开，支持全部已读和仅未读筛选', async () => {
    const visible = makeItem({ id: '1', body: '普通任务消息' });
    const restricted = makeItem({ id: '2', kind: 'restricted', title: '通知内容不可访问', body: '服务器不应泄露的旧正文', task_id: null, accessible: false });
    const alreadyRead = makeItem({ id: '3', body: '已处理过的消息', read: true, read_at: '2026-12-17T09:00:00Z' });
    const fake = makeFakeApi([visible, restricted, alreadyRead]);
    const { notifier } = makeNotifier('granted');
    const onOpenTask = vi.fn();
    render(<Harness api={fake.api} notifier={notifier} onOpenTask={onOpenTask} />);
    await screen.findByText('普通任务消息');
    expect(screen.queryByText('服务器不应泄露的旧正文')).toBeNull();
    const restrictedRow = screen.getByText('该消息对应的任务当前不可访问').closest('li')!;
    expect((within(restrictedRow).getByRole('button', { name: '受限消息，不可打开任务' }) as HTMLButtonElement).disabled).toBe(true);

    const interaction = userEvent.setup();
    await interaction.click(within(restrictedRow).getByRole('button', { name: '标为已读' }));
    await waitFor(() => expect(fake.markNotificationRead).toHaveBeenCalledWith('2'));
    expect(onOpenTask).not.toHaveBeenCalled();
    await waitFor(() => expect(screen.getByTestId('unread-count').textContent).toBe('1'));

    await interaction.click(screen.getByRole('button', { name: /全部标为已读/ }));
    await waitFor(() => expect(fake.markAllNotificationsRead).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.getByTestId('unread-count').textContent).toBe('0'));
    expect(screen.queryByLabelText('未读')).toBeNull();

    await interaction.click(screen.getByRole('tab', { name: /仅未读/ }));
    await screen.findByText('暂无未读消息');
    expect(screen.queryByText('普通任务消息')).toBeNull();
  });

  it('断线后保留离线提示，并在自动重连后同步消息', async () => {
    const first = makeItem({ id: '1', body: '重连后收到的消息' });
    const fake = makeFakeApi([first]);
    fake.listNotifications.mockRejectedValueOnce(new ApiError('无法连接服务器，请检查地址和网络后重试。'));
    const { notifier } = makeNotifier('granted');
    render(<Harness api={fake.api} notifier={notifier} onOpenTask={vi.fn()} pollIntervalMs={30} />);
    expect(await screen.findByText(/无法连接服务器/)).toBeTruthy();
    await waitFor(() => expect(fake.listNotifications.mock.calls.length).toBeGreaterThanOrEqual(2));
    await screen.findByText('重连后收到的消息', {}, { timeout: 2000 });
    await waitFor(() => expect(screen.queryByText(/无法连接服务器/)).toBeNull());
    expect(notifier.show).not.toHaveBeenCalled();
  });

  it('设备通知开关持久化到本机并同步到服务器，首次使用引导系统授权', async () => {
    const fake = makeFakeApi([makeItem()]);
    const firstNotifier = makeNotifier('prompt', 'granted');
    const interaction = userEvent.setup();
    const view = render(<Harness api={fake.api} notifier={firstNotifier.notifier} onOpenTask={vi.fn()} />);
    await screen.findByText('请查看任务 F-101');
    await interaction.click(screen.getByRole('button', { name: '设置与测试' }));
    await waitFor(() => expect((screen.getByRole('button', { name: '授权系统通知' }) as HTMLButtonElement).disabled).toBe(false));
    expect(screen.getByTestId('prompt-open').textContent).toBe('open');
    await interaction.click(screen.getByRole('button', { name: '授权系统通知' }));
    await waitFor(() => expect(firstNotifier.notifier.requestPermission).toHaveBeenCalledTimes(1));
    await screen.findByText(/系统通知已授权/);
    expect(screen.getByTestId('prompt-open').textContent).toBe('closed');
    await waitFor(() => expect(fake.updateNotificationDevice).toHaveBeenCalled());
    expect(fake.updateNotificationDevice.mock.calls[0][1]).toMatchObject({ desktop_enabled: true });

    const toggle = screen.getByLabelText('在此设备上弹出桌面通知');
    expect((toggle as HTMLInputElement).checked).toBe(true);
    await interaction.click(toggle);
    await waitFor(() => expect(fake.updateNotificationDevice).toHaveBeenLastCalledWith(expect.stringMatching(/^[A-Za-z0-9._:-]+$/), expect.objectContaining({ desktop_enabled: false })));
    expect((toggle as HTMLInputElement).checked).toBe(false);
    expect(localStorage.getItem('flowdev.desktopNotifications.enabled')).toBe('false');
    view.unmount();

    const secondNotifier = makeNotifier('granted');
    render(<Harness api={fake.api} notifier={secondNotifier.notifier} onOpenTask={vi.fn()} />);
    await screen.findByText('请查看任务 F-101');
    await interaction.click(screen.getByRole('button', { name: '设置与测试' }));
    expect((screen.getByLabelText('在此设备上弹出桌面通知') as HTMLInputElement).checked).toBe(false);
    await waitFor(() => expect(fake.updateNotificationDevice).toHaveBeenLastCalledWith(expect.any(String), expect.objectContaining({ desktop_enabled: false })));
  });

  it('桌面通知摘要展示正常中文并可展开设置', async () => {
    const fake = makeFakeApi([makeItem()]);
    const { notifier } = makeNotifier('granted');
    const interaction = userEvent.setup();
    render(<Harness api={fake.api} notifier={notifier} onOpenTask={vi.fn()} />);
    await screen.findByText('请查看任务 F-101');
    const summary = screen.getByRole('button', { name: /桌面通知.*已开启/ });
    expect(within(summary).getByText('桌面通知')).toBeTruthy();
    expect(within(summary).getByText('已开启')).toBeTruthy();
    expect(summary.textContent).not.toMatch(/[?\uFFFD]/);
    await interaction.click(summary);
    expect(screen.getByRole('dialog', { name: '桌面通知设置与测试' })).toBeTruthy();
    await interaction.click(screen.getByRole('button', { name: '关闭' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    await interaction.click(screen.getByRole('button', { name: '设置与测试' }));
    expect(screen.getByRole('dialog', { name: '桌面通知设置与测试' })).toBeTruthy();
  });

  it('发送测试通知时先取得系统授权，只弹出系统通知和提示音，不计入消息列表', async () => {
    const fake = makeFakeApi([makeItem()]);
    const { notifier } = makeNotifier('prompt', 'granted');
    const interaction = userEvent.setup();
    render(<Harness api={fake.api} notifier={notifier} onOpenTask={vi.fn()} />);
    await screen.findByText('请查看任务 F-101');
    await interaction.click(screen.getByRole('button', { name: '设置与测试' }));
    await interaction.click(screen.getByRole('button', { name: '发送测试通知' }));
    await waitFor(() => expect(notifier.requestPermission).toHaveBeenCalledTimes(1));
    expect(notifier.show).toHaveBeenCalledWith({
      id: 'flowdev-desktop-test',
      title: 'FlowDev 测试通知',
      body: '如果看到这条消息，请同时留意是否听到系统通知提示音。',
    });
    await screen.findByText(/已请求发送测试通知/);
    expect(screen.getByTestId('unread-count').textContent).toBe('1');
    expect(fake.listNotifications).toHaveBeenCalledTimes(1);
  });

  it('本机通知关闭时提示先开启，避免测试结果与实际消息行为不一致', async () => {
    localStorage.setItem('flowdev.desktopNotifications.enabled', 'false');
    const fake = makeFakeApi([makeItem()]);
    const { notifier } = makeNotifier('granted');
    const interaction = userEvent.setup();
    render(<Harness api={fake.api} notifier={notifier} onOpenTask={vi.fn()} />);
    await screen.findByText('请查看任务 F-101');
    await interaction.click(screen.getByRole('button', { name: '设置与测试' }));
    await interaction.click(screen.getByRole('button', { name: '发送测试通知' }));
    await screen.findByText(/请先开启此设备的桌面通知/);
    expect(notifier.show).not.toHaveBeenCalled();
  });

  it('拒绝系统通知权限或系统发送失败时给出明确提示，不误报测试成功', async () => {
    const fake = makeFakeApi([makeItem()]);
    const denied = makeNotifier('prompt', 'denied');
    const interaction = userEvent.setup();
    const view = render(<Harness api={fake.api} notifier={denied.notifier} onOpenTask={vi.fn()} />);
    await screen.findByText('请查看任务 F-101');
    await interaction.click(screen.getByRole('button', { name: '设置与测试' }));
    await interaction.click(screen.getByRole('button', { name: '发送测试通知' }));
    await screen.findByText(/系统未允许桌面通知/);
    expect(denied.notifier.show).not.toHaveBeenCalled();
    expect(screen.queryByText(/已请求发送测试通知/)).toBeNull();
    expect(screen.getByRole('button', { name: '发送测试通知' })).toBeTruthy();
    view.unmount();

    const failing = makeNotifier('granted');
    vi.mocked(failing.notifier.show).mockResolvedValueOnce(false);
    render(<Harness api={fake.api} notifier={failing.notifier} onOpenTask={vi.fn()} />);
    await screen.findByText('请查看任务 F-101');
    await interaction.click(screen.getByRole('button', { name: '设置与测试' }));
    await interaction.click(screen.getByRole('button', { name: '发送测试通知' }));
    await screen.findByText(/测试通知发送失败/);
    expect(failing.notifier.show).toHaveBeenCalledTimes(1);
    expect(screen.queryByText(/已请求发送测试通知/)).toBeNull();
  });
});

describe('通知 API 契约', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('按后端分页、已读和每设备接口发送请求并解析响应', async () => {
    const item = { id: '11', kind: 'task.assigned', title: '新任务分派', body: '请处理', project_id: '7', task_id: '31', read_at: null, created_at: '2026-12-17T10:00:00Z', accessible: true };
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ items: [item], total: 2, unread_count: 2, page: 1, page_size: 30 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ notification: { ...item, read_at: '2026-12-17T10:03:00Z' }, unread_count: 1 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ updated: 1, unread_count: 0 }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ device_id: 'device-abc', platform: 'windows', desktop_enabled: false, updated_at: '2026-12-17T10:04:00Z' }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createNotificationsApi('https://example.com', 'secret-token');
    const page = await api.listNotifications({ page: 1, pageSize: 30, unreadOnly: true });
    const listUrl = new URL(String((fetchMock.mock.calls[0] as unknown as [string])[0]));
    expect(listUrl.pathname).toBe('/api/v1/notifications');
    expect(listUrl.searchParams.get('status')).toBe('unread');
    expect(listUrl.searchParams.get('page_size')).toBe('30');
    expect(page.items[0]).toMatchObject({ id: '11', read: false, accessible: true, task_id: '31' });

    const read = await api.markNotificationRead('11');
    expect(read.notification?.read).toBe(true);
    expect(read.unread_count).toBe(1);
    expect((fetchMock.mock.calls[1] as unknown as [string, RequestInit])[1].method).toBe('POST');
    const all = await api.markAllNotificationsRead();
    expect(all).toEqual({ updated: 1, unread_count: 0 });

    const device = await api.updateNotificationDevice('device-abc', { platform: 'windows', desktop_enabled: false });
    const deviceCall = fetchMock.mock.calls[3] as unknown as [string, RequestInit];
    expect(new URL(deviceCall[0]).pathname).toBe('/api/v1/notifications/devices/device-abc');
    expect(deviceCall[1].method).toBe('PUT');
    expect(JSON.parse(String(deviceCall[1].body))).toEqual({ platform: 'windows', desktop_enabled: false });
    expect(device.desktop_enabled).toBe(false);
  });

  it('解析 SSE 的新消息、单条已读和全部已读事件', async () => {
    const encoder = new TextEncoder();
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(encoder.encode(': connected\n\n'));
        controller.enqueue(encoder.encode('event: notification\ndata: {"id":"21","kind":"task.due_soon","title":"任务临近截止","body":"请及时处理","task_id":"41","read_at":null,"created_at":"2026-12-17T12:00:00Z","accessible":true}\n\n'));
        controller.enqueue(encoder.encode('event: read\ndata: {"id":"21","read_at":"2026-12-17T12:01:00Z","unread_count":0}\n\n'));
        controller.enqueue(encoder.encode('event: read_all\ndata: {"unread_count":0}\n\n'));
        controller.close();
      },
    });
    const fetchMock = vi.fn(async () => new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } }));
    vi.stubGlobal('fetch', fetchMock);
    const api = createNotificationsApi('https://example.com', 'secret-token');
    const events: NotificationStreamEvent[] = [];
    let opened = false;
    await api.streamNotifications({ signal: new AbortController().signal, onEvent: event => events.push(event), onOpen: () => { opened = true; } });
    expect(opened).toBe(true);
    const request = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(request[0]).toBe('https://example.com/api/v1/notifications/stream');
    expect((request[1].headers as Record<string, string>).Authorization).toBe('Bearer secret-token');
    expect((request[1].headers as Record<string, string>).Accept).toBe('text/event-stream');
    expect(events).toHaveLength(3);
    expect(events[0]).toMatchObject({ type: 'notification', notification: { id: '21', kind: 'task.due_soon', task_id: '41' } });
    expect(events[1]).toEqual({ type: 'read', id: '21', read_at: '2026-12-17T12:01:00Z', unread_count: 0 });
    expect(events[2]).toEqual({ type: 'read_all', unread_count: 0 });
  });
});
