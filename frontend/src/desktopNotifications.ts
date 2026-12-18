import { invoke, isTauri } from '@tauri-apps/api/core';
import { listen } from '@tauri-apps/api/event';

export type DesktopPermission = 'granted' | 'denied' | 'prompt' | 'unavailable';

export type DesktopNotification = {
  id: string;
  title: string;
  body: string;
};

export interface DesktopNotifier {
  permission(): Promise<DesktopPermission>;
  requestPermission(): Promise<DesktopPermission>;
  show(notification: DesktopNotification): Promise<boolean>;
  onActivate(handler: (notificationId: string) => void): Promise<() => void>;
}

const NOTIFICATIONS_ENABLED_KEY = 'flowdev.desktopNotifications.enabled';
const NOTIFICATION_PROMPT_KEY = 'flowdev.desktopNotifications.promptSeen';
const NOTIFICATION_ONBOARDING_KEY = 'flowdev.desktopNotifications.onboarded';
const DEVICE_ID_KEY = 'flowdev.deviceId';

function normalizePermission(value: string): DesktopPermission {
  if (value === 'granted' || value === 'denied' || value === 'prompt' || value === 'default') {
    return value === 'default' ? 'prompt' : value;
  }
  return 'unavailable';
}

export function readDesktopNotificationsEnabled(): boolean {
  try {
    return localStorage.getItem(NOTIFICATIONS_ENABLED_KEY) !== 'false';
  } catch {
    return true;
  }
}

export function storeDesktopNotificationsEnabled(enabled: boolean): void {
  try {
    localStorage.setItem(NOTIFICATIONS_ENABLED_KEY, String(enabled));
  } catch {
    // A disabled storage backend still keeps the in-memory toggle for this session.
  }
}

export function readNotificationPromptSeen(): boolean {
  try {
    return localStorage.getItem(NOTIFICATION_PROMPT_KEY) === 'true';
  } catch {
    return false;
  }
}

export function markNotificationPromptSeen(): void {
  try {
    localStorage.setItem(NOTIFICATION_PROMPT_KEY, 'true');
  } catch {
    // The prompt may reappear next launch when storage is unavailable.
  }
}

export function readNotificationOnboardingSeen(): boolean {
  try {
    return localStorage.getItem(NOTIFICATION_ONBOARDING_KEY) === 'true';
  } catch {
    return false;
  }
}

export function markNotificationOnboardingSeen(): void {
  try {
    localStorage.setItem(NOTIFICATION_ONBOARDING_KEY, 'true');
  } catch {
    // The guide may reappear next launch when storage is unavailable.
  }
}
export function readDeviceId(): string {
  try {
    const existing = localStorage.getItem(DEVICE_ID_KEY);
    if (existing && /^[A-Za-z0-9._:-]{1,128}$/.test(existing)) return existing;
    const next = typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
      ? crypto.randomUUID()
      : `device-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`;
    localStorage.setItem(DEVICE_ID_KEY, next);
    return next;
  } catch {
    return 'device-local';
  }
}

export function devicePlatform(): 'windows' | 'macos' | 'web' {
  if (typeof navigator === 'undefined') return 'web';
  const description = `${navigator.platform ?? ''} ${navigator.userAgent ?? ''}`.toLowerCase();
  if (description.includes('mac')) return 'macos';
  if (description.includes('win')) return 'windows';
  return 'web';
}
/** Choose the native desktop sound instead of depending on each OS's notification default. */
export function notificationSoundName(platform = devicePlatform()): string | undefined {
  if (platform === 'windows') return 'Default';
  if (platform === 'macos') return 'Ping';
  return undefined;
}

export function createDesktopNotifier(): DesktopNotifier {
  const nativeIds = new Map<number, string>();
  const reverseIds = new Map<string, number>();
  let nextNativeId = 1000;

  async function plugin() {
    return import('@tauri-apps/plugin-notification');
  }

  return {
    async permission() {
      if (!isTauri()) return 'unavailable';
      try {
        if (devicePlatform() === 'macos') {
          return normalizePermission(await invoke<string>('macos_notification_permission', { request: false }));
        }
        const api = await plugin();
        return await api.isPermissionGranted() ? 'granted' : 'prompt';
      } catch {
        return 'unavailable';
      }
    },
    async requestPermission() {
      if (!isTauri()) return 'unavailable';
      try {
        if (devicePlatform() === 'macos') {
          return normalizePermission(await invoke<string>('macos_notification_permission', { request: true }));
        }
        const api = await plugin();
        return normalizePermission(await api.requestPermission());
      } catch {
        return 'unavailable';
      }
    },
    async show(notification) {
      if (!isTauri() || !notification.title.trim()) return false;
      try {
        const platform = devicePlatform();
        if (platform === 'macos') {
          const permission = normalizePermission(await invoke<string>('macos_notification_permission', { request: false }));
          if (permission !== 'granted') return false;
        } else {
          const api = await plugin();
          if (!(await api.isPermissionGranted())) return false;
        }
        if (platform === 'windows') {
          await invoke('send_windows_notification', {
            id: notification.id,
            title: notification.title.slice(0, 120),
            body: notification.body.slice(0, 500),
          });
          return true;
        }
        let numericId = reverseIds.get(notification.id);
        if (numericId === undefined) {
          numericId = nextNativeId;
          nextNativeId += 1;
          if (nextNativeId > 2_147_483_647) nextNativeId = 1000;
          nativeIds.set(numericId, notification.id);
          reverseIds.set(notification.id, numericId);
        }
        await invoke('send_macos_notification', {
          id: numericId,
          title: notification.title.slice(0, 120),
          body: notification.body.slice(0, 500),
        });
        return true;
      } catch {
        return false;
      }
    },
    async onActivate(handler) {
      if (!isTauri()) return () => undefined;
      try {
        if (devicePlatform() === 'windows') {
          return await listen<string>('flowdev-notification-activated', event => {
            if (typeof event.payload === 'string' && event.payload) handler(event.payload);
          });
        }
        const api = await plugin();
        const listener = await api.onAction(event => {
          if (event.actionId !== 'tap' || typeof event.notification?.id !== 'number') return;
          const notificationId = nativeIds.get(event.notification.id);
          if (notificationId) handler(notificationId);
        });
        return () => { void listener.unregister().catch(() => undefined); };
      } catch {
        return () => undefined;
      }
    },
  };
}
