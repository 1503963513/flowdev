// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createDesktopNotifier, notificationSoundName } from './desktopNotifications';

const bridge = vi.hoisted(() => ({
  granted: true,
  sendNotification: vi.fn(),
  invoke: vi.fn(async (command: string): Promise<string | undefined> => command === 'macos_notification_permission' ? 'granted' : undefined),
  listen: vi.fn(),
}));

vi.mock('@tauri-apps/api/core', () => ({ isTauri: () => true, invoke: bridge.invoke }));
vi.mock('@tauri-apps/api/event', () => ({ listen: bridge.listen }));
vi.mock('@tauri-apps/plugin-notification', () => ({
  isPermissionGranted: vi.fn(async () => bridge.granted),
  sendNotification: bridge.sendNotification,
  onAction: vi.fn(async () => ({ unregister: vi.fn(async () => undefined) })),
}));

describe('桌面通知提示音', () => {
  afterEach(() => {
    vi.unstubAllGlobals(); vi.resetAllMocks(); bridge.granted = true;
    bridge.invoke.mockImplementation(async (command: string): Promise<string | undefined> => command === 'macos_notification_permission' ? 'granted' : undefined);
  });

  it('Windows 与 macOS 使用各自的系统提示音，浏览器环境不指定原生声音', () => {
    expect(notificationSoundName('windows')).toBe('Default');
    expect(notificationSoundName('macos')).toBe('Ping');
    expect(notificationSoundName('web')).toBeUndefined();
  });

  it('Windows 等待原生发送结果并传递通知 ID', async () => {
    vi.stubGlobal('navigator', { platform: 'Win32', userAgent: 'Edg/140' });
    const notifier = createDesktopNotifier();
    await expect(notifier.show({ id: 'notice-1', title: '新任务', body: '请查看详情' })).resolves.toBe(true);
    expect(bridge.invoke).toHaveBeenCalledWith('send_windows_notification', { id: 'notice-1', title: '新任务', body: '请查看详情' });
    await expect(notifier.show({ id: 'flowdev-desktop-test', title: '测试通知', body: '提示音测试' })).resolves.toBe(true);
    expect(bridge.invoke).toHaveBeenLastCalledWith('send_windows_notification', { id: 'flowdev-desktop-test', title: '测试通知', body: '提示音测试' });
  });

  it('Windows 原生发送失败时报告失败，避免误报成功', async () => {
    vi.stubGlobal('navigator', { platform: 'Win32', userAgent: 'Edg/140' });
    bridge.invoke.mockRejectedValueOnce(new Error('toast failed'));
    await expect(createDesktopNotifier().show({ id: 'notice-1', title: '新任务', body: '请查看详情' })).resolves.toBe(false);
  });

  it('Windows 点击通知后转发原始消息 ID', async () => {
    vi.stubGlobal('navigator', { platform: 'Win32', userAgent: 'Edg/140' });
    const stop = vi.fn();
    bridge.listen.mockResolvedValueOnce(stop);
    const handler = vi.fn();
    const unsubscribe = await createDesktopNotifier().onActivate(handler);
    expect(bridge.listen).toHaveBeenCalledWith('flowdev-notification-activated', expect.any(Function));
    bridge.listen.mock.calls[0][1]({ payload: 'notice-1' });
    expect(handler).toHaveBeenCalledWith('notice-1');
    unsubscribe();
    expect(stop).toHaveBeenCalledOnce();
  });

  it('macOS 通过原生通知服务发送并等待系统调用结果', async () => {
    vi.stubGlobal('navigator', { platform: 'MacIntel', userAgent: 'Macintosh' });
    await expect(createDesktopNotifier().show({ id: 'notice-1', title: '新任务', body: '请查看详情' })).resolves.toBe(true);
    expect(bridge.invoke).toHaveBeenNthCalledWith(1, 'macos_notification_permission', { request: false });
    expect(bridge.invoke).toHaveBeenCalledWith('send_macos_notification', { id: 1000, title: '新任务', body: '请查看详情' });
    expect(bridge.sendNotification).not.toHaveBeenCalled();
  });

  it('macOS 查询现代通知中心权限并按需请求授权', async () => {
    vi.stubGlobal('navigator', { platform: 'MacIntel', userAgent: 'Macintosh' });
    bridge.invoke.mockResolvedValueOnce('prompt');
    bridge.invoke.mockResolvedValueOnce('granted');
    const notifier = createDesktopNotifier();
    await expect(notifier.permission()).resolves.toBe('prompt');
    await expect(notifier.requestPermission()).resolves.toBe('granted');
    expect(bridge.invoke).toHaveBeenNthCalledWith(1, 'macos_notification_permission', { request: false });
    expect(bridge.invoke).toHaveBeenNthCalledWith(2, 'macos_notification_permission', { request: true });
  });

  it('macOS 原生通知调用失败时返回失败', async () => {
    vi.stubGlobal('navigator', { platform: 'MacIntel', userAgent: 'Macintosh' });
    bridge.invoke.mockResolvedValueOnce('granted');
    bridge.invoke.mockRejectedValueOnce(new Error('notification failed'));
    await expect(createDesktopNotifier().show({ id: 'notice-1', title: '新任务', body: '请查看详情' })).resolves.toBe(false);
  });

  it('系统未授权时不发送通知，也不播放提示音', async () => {
    vi.stubGlobal('navigator', { platform: 'Win32', userAgent: 'Edg/140' });
    bridge.granted = false;
    const notifier = createDesktopNotifier();
    await expect(notifier.show({ id: 'notice-2', title: '新任务', body: '请查看详情' })).resolves.toBe(false);
    expect(bridge.invoke).not.toHaveBeenCalled();
  });
});
