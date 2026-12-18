import { invoke, isTauri } from '@tauri-apps/api/core';
import { devicePlatform } from './desktopNotifications';

export interface TaskbarAttention {
  /** Flash the Windows taskbar icon until FlowDev comes to the foreground. */
  request(): Promise<boolean>;
  clear(): Promise<void>;
}

export function createTaskbarAttention(): TaskbarAttention {
  return {
    async request() {
      if (!isTauri() || devicePlatform() !== 'windows') return false;
      try {
        await invoke('request_message_attention');
        return true;
      } catch {
        return false;
      }
    },
    async clear() {
      if (!isTauri() || devicePlatform() !== 'windows') return;
      try { await invoke('clear_message_attention'); } catch { /* Window may already be closed. */ }
    },
  };
}
