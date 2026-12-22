import { useCallback, useEffect, useRef, useState } from 'react';
import { NotificationItem, NotificationsApi, NotificationStreamEvent } from './api';
import {
  createDesktopNotifier,
  DesktopNotifier,
  DesktopPermission,
  devicePlatform,
  markNotificationOnboardingSeen,
  markNotificationPromptSeen,
  readDesktopNotificationsEnabled,
  readDeviceId,
  readNotificationOnboardingSeen,
  readNotificationPromptSeen,
  storeDesktopNotificationsEnabled,
} from './desktopNotifications';
import { failureStatus, taskErrorText } from './taskPresentation';
import { createTaskbarAttention, TaskbarAttention } from './taskbarAttention';

const pageSize = 30;
const defaultNotifier = createDesktopNotifier();
const defaultAttention = createTaskbarAttention();

export type NotificationConnection = 'connecting' | 'online' | 'offline';
export type DesktopNotificationTestState = 'idle' | 'sent' | 'denied' | 'unavailable' | 'failed';

export type NotificationRuntimeState = {
  items: NotificationItem[];
  total: number;
  unreadCount: number;
  page: number;
  loading: boolean;
  loadingMore: boolean;
  unreadOnly: boolean;
  error: string;
  actionError: string;
  connection: NotificationConnection;
  desktopEnabled: boolean;
  desktopPermission: DesktopPermission;
  permissionPromptOpen: boolean;
  actingId: string;
  markingAll: boolean;
  testingNotification: boolean;
  testNotificationState: DesktopNotificationTestState;
};

export type NotificationRuntime = NotificationRuntimeState & {
  refresh: () => void;
  setUnreadOnly: (value: boolean) => void;
  loadMore: () => Promise<void>;
  activateNotification: (notificationId: string) => void;
  markNotificationRead: (notificationId: string) => Promise<boolean>;
  markAllRead: () => Promise<boolean>;
  setDesktopEnabled: (enabled: boolean) => void;
  requestDesktopPermission: () => Promise<void>;
  dismissPermissionPrompt: () => void;
  completeNotificationOnboarding: (enabled: boolean) => Promise<void>;
  testDesktopNotification: () => Promise<void>;
};

type Options = {
  api: NotificationsApi | null;
  userId: string;
  onOpenTask: (taskId: string, notificationId: string) => void;
  onSessionExpired: () => void;
  notifier?: DesktopNotifier;
  attention?: TaskbarAttention;
  pollIntervalMs?: number;
};

export function useNotificationRuntime({
  api,
  userId,
  onOpenTask,
  onSessionExpired,
  notifier = defaultNotifier,
  attention = defaultAttention,
  pollIntervalMs = 3000,
}: Options): NotificationRuntime {
  const [items, setItems] = useState<NotificationItem[]>([]);
  const [total, setTotal] = useState(0);
  const [unreadCount, setUnreadCount] = useState(0);
  const [page, setPage] = useState(1);
  const [loading, setLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [unreadOnly, setUnreadOnlyState] = useState(false);
  const [error, setError] = useState('');
  const [actionError, setActionError] = useState('');
  const [connection, setConnection] = useState<NotificationConnection>('connecting');
  const [desktopEnabled, setDesktopEnabledValue] = useState(readDesktopNotificationsEnabled);
  const [desktopPermission, setDesktopPermission] = useState<DesktopPermission>('prompt');
  const [promptSeen, setPromptSeen] = useState(readNotificationPromptSeen);
  const [onboardingSeen, setOnboardingSeen] = useState(readNotificationOnboardingSeen);
  const [actingId, setActingId] = useState('');
  const [markingAll, setMarkingAll] = useState(false);
  const [testingNotification, setTestingNotification] = useState(false);
  const [testNotificationState, setTestNotificationState] = useState<DesktopNotificationTestState>('idle');

  const itemsRef = useRef<NotificationItem[]>([]);
  const seenIdsRef = useRef(new Set<string>());
  const locallyReadRef = useRef(new Set<string>());
  const activeUserRef = useRef('');
  const onOpenTaskRef = useRef(onOpenTask);
  const onSessionExpiredRef = useRef(onSessionExpired);
  const syncRef = useRef<((firstLoad: boolean) => Promise<void>) | null>(null);
  const activateRef = useRef<(notificationId: string) => void>(() => undefined);
  const desktopEnabledRef = useRef(desktopEnabled);
  const desktopPermissionRef = useRef(desktopPermission);
  const pageCountRef = useRef(1);
  const syncingRef = useRef(false);
  const syncGenerationRef = useRef(0);
  const unreadOnlyRef = useRef(unreadOnly);
  const testingNotificationRef = useRef(false);

  onOpenTaskRef.current = onOpenTask;
  onSessionExpiredRef.current = onSessionExpired;
  desktopEnabledRef.current = desktopEnabled;
  desktopPermissionRef.current = desktopPermission;
  unreadOnlyRef.current = unreadOnly;

  const publishItems = useCallback((next: NotificationItem[]) => {
    itemsRef.current = next;
    setItems(next);
  }, []);

  const showDesktopNotification = useCallback((item: NotificationItem) => {
    if (!desktopEnabledRef.current || desktopPermissionRef.current !== 'granted' || item.read) return;
    const title = item.accessible ? item.title : 'FlowDev 消息';
    const body = item.accessible ? item.body : '你有一条新的通知，请打开客户端查看。';
    void notifier.show({ id: item.id, title, body }).catch(() => undefined);
  }, [notifier]);

  const announceNewNotification = useCallback((item: NotificationItem) => {
    // Taskbar attention is a separate background cue, independent of OS toast
    // permission and the device notification toggle.
    if (!item.read) void attention.request().catch(() => undefined);
    showDesktopNotification(item);
  }, [attention, showDesktopNotification]);

  useEffect(() => {
    if (!api || !userId) return;
    return () => { void attention.clear(); };
  }, [api, userId, attention]);

  useEffect(() => {
    if (!api || !userId) {
      syncGenerationRef.current += 1;
      syncingRef.current = false;
      activeUserRef.current = '';
      pageCountRef.current = 1;
      seenIdsRef.current = new Set();
      locallyReadRef.current = new Set();
      publishItems([]);
      setTotal(0);
      setUnreadCount(0);
      setPage(1);
      setLoading(false);
      setLoadingMore(false);
      setError('');
      setActionError('');
      setConnection('connecting');
      syncRef.current = null;
      return;
    }
    if (activeUserRef.current !== userId) {
      activeUserRef.current = userId;
      seenIdsRef.current = new Set();
      locallyReadRef.current = new Set();
    }
    const client = api;
    const generation = ++syncGenerationRef.current;
    let cancelled = false;
    let timer: number | undefined;
    let firstSync = true;

    async function sync(firstLoad: boolean) {
      if (cancelled || syncingRef.current) return;
      syncingRef.current = true;
      if (firstLoad) {
        setLoading(true);
        setConnection('connecting');
        setError('');
      }
      try {
        const pages = Math.max(1, pageCountRef.current);
        const collected: NotificationItem[] = [];
        let latestTotal = 0;
        let latestUnread = 0;
        let lastPage = 1;
        for (let index = 1; index <= pages; index += 1) {
          const result = await client.listNotifications({ page: index, pageSize, unreadOnly: unreadOnlyRef.current });
          if (cancelled || syncGenerationRef.current !== generation) return;
          if (index === 1) {
            latestTotal = result.total;
            latestUnread = result.unread_count;
          }
          lastPage = result.page || index;
          for (const item of result.items) {
            if (!collected.some(existing => existing.id === item.id)) collected.push(item);
          }
          if (result.items.length < pageSize || collected.length >= result.total) break;
        }
        if (cancelled || syncGenerationRef.current !== generation) return;
        const reconciled = collected.map(item => !item.read && locallyReadRef.current.has(item.id) ? { ...item, read: true } : item);
        const isInitialSync = firstSync;
        // Mark the initial sync as complete before publishing the list. This
        // prevents a short polling interval from racing the render update and
        // treating initial history as a newly arrived notification.
        firstSync = false;
        const knownUnread = reconciled.filter(item => !item.read).length;
        if (latestUnread === 0 && knownUnread > 0) latestUnread = knownUnread;
        pageCountRef.current = Math.max(1, lastPage);
        publishItems(reconciled);
        setTotal(latestTotal);
        setUnreadCount(latestUnread);
        setPage(1);
        setError('');
        setConnection('online');

        const seen = seenIdsRef.current;
        const newItems = reconciled.filter(item => !seen.has(item.id));
        for (const item of newItems) seen.add(item.id);
        if (!isInitialSync) {
          // Let the reconciled list commit before raising background attention.
          // This avoids a short polling interval racing the first render of a
          // newly fetched item while preserving the alert for the next turn.
          for (const item of newItems) {
            window.setTimeout(() => {
              if (!cancelled) announceNewNotification(item);
            }, 0);
          }
        }
      } catch (failure) {
        if (cancelled || syncGenerationRef.current !== generation) return;
        if (failureStatus(failure) === 401) {
          onSessionExpiredRef.current();
          return;
        }
        setConnection('offline');
        setError(taskErrorText(failure, '无法加载消息，请检查网络后重试。'));
      } finally {
        const current = syncGenerationRef.current === generation;
        if (current) syncingRef.current = false;
        if (firstLoad && current) setLoading(false);
        if (!cancelled && current) {
          timer = window.setTimeout(() => { void sync(false); }, pollIntervalMs);
        }
      }
    }

    syncRef.current = sync;
    void sync(true);
    return () => {
      cancelled = true;
      syncRef.current = null;
      syncGenerationRef.current += 1;
      syncingRef.current = false;
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [api, userId, unreadOnly, pollIntervalMs, publishItems, announceNewNotification]);

  const reportFailure = useCallback((failure: unknown, fallback: string) => {
    if (failureStatus(failure) === 401) {
      onSessionExpiredRef.current();
      return;
    }
    setActionError(taskErrorText(failure, fallback));
  }, []);

  useEffect(() => {
    if (!api || !userId || connection !== 'online') return;
    const client = api;
    const controller = new AbortController();
    let stopped = false;
    let attempt = 0;
    let retryTimer: number | undefined;

    function applyRemoteRead(id: string, readAt: string | null, nextUnread: number) {
      locallyReadRef.current.add(id);
      const current = itemsRef.current;
      const existing = current.find(item => item.id === id);
      if (existing && !existing.read) {
        if (unreadOnlyRef.current) {
          publishItems(current.filter(item => item.id !== id));
          setTotal(value => Math.max(0, value - 1));
        } else {
          publishItems(current.map(item => item.id === id ? { ...item, read: true, read_at: readAt ?? item.read_at ?? new Date().toISOString() } : item));
        }
      }
      setUnreadCount(Math.max(0, nextUnread));
    }

    function applyRemoteReadAll(nextUnread: number) {
      const current = itemsRef.current;
      const now = new Date().toISOString();
      for (const item of current) locallyReadRef.current.add(item.id);
      if (unreadOnlyRef.current) {
        publishItems([]);
        setTotal(0);
      } else {
        publishItems(current.map(item => item.read ? item : { ...item, read: true, read_at: item.read_at ?? now }));
      }
      setUnreadCount(Math.max(0, nextUnread));
    }

    function ingestLive(notification: NotificationItem) {
      const seen = seenIdsRef.current;
      const isNew = !seen.has(notification.id);
      if (isNew) {
        seen.add(notification.id);
        announceNewNotification(notification);
      }
      const current = itemsRef.current;
      const existing = current.find(item => item.id === notification.id);
      const include = !unreadOnlyRef.current || !notification.read;
      if (existing) {
        if (include) {
          publishItems(current.map(item => item.id === notification.id ? { ...notification, read: item.read || notification.read } : item));
        }
      } else if (include) {
        const limit = Math.max(1, pageCountRef.current) * pageSize;
        publishItems([notification, ...current].slice(0, limit));
        if (isNew) {
          setTotal(value => value + 1);
          if (!notification.read) setUnreadCount(value => value + 1);
        }
      }
    }

    function handleStreamEvent(event: NotificationStreamEvent) {
      if (event.type === 'notification') ingestLive(event.notification);
      else if (event.type === 'read') applyRemoteRead(event.id, event.read_at, event.unread_count);
      else applyRemoteReadAll(event.unread_count);
    }

    async function connect() {
      try {
        await client.streamNotifications({
          signal: controller.signal,
          onOpen: () => {
            if (!stopped) {
              attempt = 0;
              setConnection('online');
              setError('');
            }
          },
          onEvent: handleStreamEvent,
        });
      } catch (failure) {
        if (stopped || controller.signal.aborted) return;
        if (failureStatus(failure) === 401) {
          onSessionExpiredRef.current();
          return;
        }
      }
      if (!stopped) {
        const delay = Math.min(10000, 1000 * (2 ** attempt));
        attempt += 1;
        retryTimer = window.setTimeout(() => { void connect(); }, delay);
      }
    }

    void connect();
    return () => {
      stopped = true;
      controller.abort();
      if (retryTimer !== undefined) window.clearTimeout(retryTimer);
    };
  }, [api, userId, connection, publishItems, announceNewNotification]);

  const refresh = useCallback(() => {
    void syncRef.current?.(false);
  }, []);

  const markNotificationRead = useCallback(async (notificationId: string) => {
    if (!api) return false;
    setActingId(notificationId);
    setActionError('');
    try {
      const result = await api.markNotificationRead(notificationId);
      const updated = result.notification;
      locallyReadRef.current.add(notificationId);
      const current = itemsRef.current;
      const existing = current.find(item => item.id === notificationId);
      if (existing) {
        if (unreadOnlyRef.current) {
          publishItems(current.filter(item => item.id !== notificationId));
          setTotal(value => Math.max(0, value - 1));
        } else {
          publishItems(current.map(item => item.id === notificationId ? {
            ...item,
            read: true,
            read_at: updated?.read_at ?? item.read_at ?? new Date().toISOString(),
          } : item));
        }
      }
      if (result.unread_count !== null) setUnreadCount(result.unread_count);
      else if (existing && !existing.read) setUnreadCount(count => Math.max(0, count - 1));
      return true;
    } catch (failure) {
      reportFailure(failure, '标记消息已读失败，请重试。');
      return false;
    } finally {
      setActingId('');
    }
  }, [api, publishItems, reportFailure]);

  const markAllRead = useCallback(async () => {
    if (!api || markingAll) return false;
    setMarkingAll(true);
    setActionError('');
    try {
      const result = await api.markAllNotificationsRead();
      const now = new Date().toISOString();
      for (const item of itemsRef.current) locallyReadRef.current.add(item.id);
      if (unreadOnlyRef.current) {
        publishItems([]);
        setTotal(0);
      } else {
        publishItems(itemsRef.current.map(item => item.read ? item : { ...item, read: true, read_at: item.read_at ?? now }));
      }
      setUnreadCount(result.unread_count);
      return true;
    } catch (failure) {
      reportFailure(failure, '全部标为已读失败，请重试。');
      return false;
    } finally {
      setMarkingAll(false);
    }
  }, [api, markingAll, publishItems, reportFailure]);

  const activateNotification = useCallback((notificationId: string) => {
    const item = itemsRef.current.find(entry => entry.id === notificationId);
    if (!item) return;
    if (item.accessible && item.task_id) {
      onOpenTaskRef.current(item.task_id, item.id);
      return;
    }
    if (!item.read) void markNotificationRead(item.id);
  }, [markNotificationRead]);
  activateRef.current = activateNotification;

  const setUnreadOnly = useCallback((value: boolean) => {
    pageCountRef.current = 1;
    setUnreadOnlyState(value);
  }, []);

  const loadMore = useCallback(async () => {
    if (!api || loadingMore || loading) return;
    setLoadingMore(true);
    setActionError('');
    try {
      const nextPage = page + 1;
      const result = await api.listNotifications({ page: nextPage, pageSize, unreadOnly });
      const merged = [...itemsRef.current];
      for (const item of result.items) {
        if (!merged.some(existing => existing.id === item.id)) {
          merged.push(!item.read && locallyReadRef.current.has(item.id) ? { ...item, read: true } : item);
        }
      }
      publishItems(merged);
      setTotal(result.total);
      setUnreadCount(result.unread_count);
      setPage(result.page || nextPage);
      pageCountRef.current = Math.max(pageCountRef.current, result.page || nextPage);
    } catch (failure) {
      reportFailure(failure, '加载更早的消息失败，请重试。');
    } finally {
      setLoadingMore(false);
    }
  }, [api, loading, loadingMore, page, publishItems, reportFailure, unreadOnly]);

  const setDesktopEnabled = useCallback((enabled: boolean) => {
    markNotificationOnboardingSeen();
    setOnboardingSeen(true);
    storeDesktopNotificationsEnabled(enabled);
    desktopEnabledRef.current = enabled;
    setDesktopEnabledValue(enabled);
    setActionError('');
    if (!api) return;
    void api.updateNotificationDevice(readDeviceId(), { platform: devicePlatform(), desktop_enabled: enabled }).catch(failure => {
      if (failureStatus(failure) === 401) onSessionExpiredRef.current();
      else setActionError('桌面通知已在此设备生效，但暂时无法同步到服务器；下次更改时会重试。');
    });
  }, [api]);

  const requestDesktopPermission = useCallback(async () => {
    setActionError('');
    markNotificationOnboardingSeen();
    setOnboardingSeen(true);
    markNotificationPromptSeen();
    setPromptSeen(true);
    try {
      const result = await notifier.requestPermission();
      desktopPermissionRef.current = result;
      setDesktopPermission(result);
      if (result !== 'granted') setActionError('系统未允许桌面通知，请在系统设置中允许 FlowDev 发送通知。');
    } catch {
      setActionError('无法请求系统通知权限，请稍后重试。');
    }
  }, [notifier]);

  const testDesktopNotification = useCallback(async () => {
    if (testingNotificationRef.current) return;
    testingNotificationRef.current = true;
    setTestingNotification(true);
    setTestNotificationState('idle');
    setActionError('');
    try {
      if (!desktopEnabledRef.current) {
        setTestNotificationState('failed');
        setActionError('请先开启此设备的桌面通知，再发送测试通知。');
        return;
      }
      let permission = desktopPermissionRef.current;
      if (permission !== 'granted') {
        permission = await notifier.requestPermission();
        desktopPermissionRef.current = permission;
        setDesktopPermission(permission);
        markNotificationPromptSeen();
        markNotificationOnboardingSeen();
        setPromptSeen(true);
        setOnboardingSeen(true);
        if (permission === 'unavailable') {
          setTestNotificationState('unavailable');
          setActionError('当前环境不支持发送系统通知，请在 Windows 或 macOS 桌面客户端中测试。');
          return;
        }
        if (permission !== 'granted') {
          setTestNotificationState('denied');
          setActionError('系统未允许桌面通知。请在系统设置中允许 FlowDev 发送通知，然后再次测试。');
          return;
        }
      }
      const sent = await notifier.show({
        id: 'flowdev-desktop-test',
        title: 'FlowDev 测试通知',
        body: '如果看到这条消息，请同时留意是否听到系统通知提示音。',
      });
      if (!sent) {
        setTestNotificationState('failed');
        setActionError('测试通知发送失败，请检查系统通知权限和客户端安装状态。');
        return;
      }
      setTestNotificationState('sent');
    } catch {
      setTestNotificationState('failed');
      setActionError('无法发送测试通知，请稍后重试。');
    } finally {
      testingNotificationRef.current = false;
      setTestingNotification(false);
    }
  }, [notifier]);
  const dismissPermissionPrompt = useCallback(() => {
    markNotificationOnboardingSeen();
    setOnboardingSeen(true);
    markNotificationPromptSeen();
    setPromptSeen(true);
  }, []);

  const completeNotificationOnboarding = useCallback(async (enabled: boolean) => {
    markNotificationOnboardingSeen();
    setOnboardingSeen(true);
    if (enabled) {
      if (!desktopEnabledRef.current) setDesktopEnabled(true);
      if (desktopPermissionRef.current === 'prompt') await requestDesktopPermission();
    } else if (desktopEnabledRef.current) {
      setDesktopEnabled(false);
    }
  }, [requestDesktopPermission, setDesktopEnabled]);

  useEffect(() => {
    if (!api || !userId) return;
    let active = true;
    void notifier.permission().then(result => {
      if (!active) return;
      desktopPermissionRef.current = result;
      setDesktopPermission(result);
    });
    let unlisten: (() => void) | undefined;
    void notifier.onActivate(notificationId => {
      if (!active) return;
      activateRef.current(notificationId);
    }).then(stop => {
      if (active) unlisten = stop;
      else stop();
    });
    void api.updateNotificationDevice(readDeviceId(), {
      platform: devicePlatform(),
      desktop_enabled: desktopEnabledRef.current,
    }).catch(failure => {
      if (!active) return;
      if (failureStatus(failure) === 401) onSessionExpiredRef.current();
      else setActionError('无法同步此设备的桌面通知设置，将在下次更改时重试。');
    });
    return () => {
      active = false;
      unlisten?.();
    };
  }, [api, userId, notifier]);

  return {
    items,
    total,
    unreadCount,
    page,
    loading,
    loadingMore,
    unreadOnly,
    error,
    actionError,
    connection,
    desktopEnabled,
    desktopPermission,
    permissionPromptOpen: (!onboardingSeen && desktopPermission !== 'unavailable') || (desktopEnabled && desktopPermission === 'prompt' && !promptSeen),
    actingId,
    markingAll,
    testingNotification,
    testNotificationState,
    refresh,
    setUnreadOnly,
    loadMore,
    activateNotification,
    markNotificationRead,
    markAllRead,
    setDesktopEnabled,
    requestDesktopPermission,
    dismissPermissionPrompt,
    completeNotificationOnboarding,
    testDesktopNotification,
  };
}
