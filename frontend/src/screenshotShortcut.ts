import { invoke } from '@tauri-apps/api/core';
import { isRegistered, register, unregister } from '@tauri-apps/plugin-global-shortcut';

export const SCREENSHOT_SHORTCUT_STORAGE_KEY = 'flowdev.screenshot.shortcut';
export const DEFAULT_SCREENSHOT_SHORTCUT = 'Alt+Shift+S';

export type ScreenshotShortcutState = 'idle' | 'ok' | 'error';
export type ScreenshotShortcutStatus = { state: ScreenshotShortcutState; message: string };

const MODIFIERS = new Set(['CommandOrControl', 'CmdOrControl', 'Command', 'Cmd', 'Control', 'Ctrl', 'Alt', 'Option', 'Shift', 'Super']);

export function normalizeScreenshotShortcut(value: string): string {
  return value.split('+').map(part => part.trim()).filter(Boolean).join('+');
}

export function isValidScreenshotShortcut(value: string): boolean {
  const parts = normalizeScreenshotShortcut(value).split('+').filter(Boolean);
  if (parts.length < 2) return false;
  let modifiers = 0;
  for (let index = 0; index < parts.length - 1; index += 1) {
    if (!MODIFIERS.has(parts[index])) return false;
    modifiers += 1;
  }
  return modifiers >= 1 && !MODIFIERS.has(parts[parts.length - 1]);
}

export function readScreenshotShortcut(): string {
  try {
    const stored = localStorage.getItem(SCREENSHOT_SHORTCUT_STORAGE_KEY);
    if (stored && isValidScreenshotShortcut(stored)) return normalizeScreenshotShortcut(stored);
  } catch { /* storage unavailable */ }
  return DEFAULT_SCREENSHOT_SHORTCUT;
}

export function storeScreenshotShortcut(shortcut: string): void {
  try { localStorage.setItem(SCREENSHOT_SHORTCUT_STORAGE_KEY, normalizeScreenshotShortcut(shortcut)); } catch { /* storage unavailable */ }
}

const activeScreenshotTargets: Array<(file: File) => void> = [];

export function registerScreenshotTarget(handler: (file: File) => void): () => void {
  activeScreenshotTargets.push(handler);
  return () => {
    const index = activeScreenshotTargets.lastIndexOf(handler);
    if (index >= 0) activeScreenshotTargets.splice(index, 1);
  };
}

export function deliverCapturedScreenshot(file: File): boolean {
  const target = activeScreenshotTargets[activeScreenshotTargets.length - 1];
  if (!target) return false;
  target(file);
  return true;
}

function base64ToFile(encoded: string): File {
  let buffer: ArrayBuffer;
  try {
    const binary = atob(encoded);
    buffer = new ArrayBuffer(binary.length);
    const bytes = new Uint8Array(buffer);
    for (let index = 0; index < binary.length; index += 1) bytes[index] = binary.charCodeAt(index);
  } catch {
    throw new Error('截图数据无效，请重试。');
  }
  const now = new Date();
  const pad = (part: number) => String(part).padStart(2, '0');
  const stamp = `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`;
  return new File([buffer], `截图-${stamp}.png`, { type: 'image/png', lastModified: now.getTime() });
}

export async function capturePrimaryScreenFile(): Promise<File> {
  const encoded = await invoke<string>('capture_primary_screen');
  if (typeof encoded !== 'string' || encoded.length === 0) throw new Error('未截取到屏幕内容，请重试。');
  return base64ToFile(encoded);
}

export async function registerScreenshotShortcut(shortcut: string, onCapture: () => void): Promise<() => Promise<void>> {
  const normalized = normalizeScreenshotShortcut(shortcut);
  if (!isValidScreenshotShortcut(normalized)) throw new Error('快捷键格式无效，请包含至少一个修饰键和一个按键，例如 Alt+Shift+S。');
  await register(normalized, event => {
    if (event.state === 'Pressed') onCapture();
  });
  if (!(await isRegistered(normalized))) {
    await unregister(normalized).catch(() => undefined);
    throw new Error('快捷键已被其他应用占用');
  }
  return () => unregister(normalized);
}

export function screenshotCaptureErrorMessage(failure: unknown): string {
  const raw = failure instanceof Error ? failure.message : typeof failure === 'string' ? failure : '';
  if (/permission|denied|auth|not authorized|隐私|权限/i.test(raw)) return '无法截取屏幕：请先在系统隐私设置中允许 FlowDev 截图或屏幕录制，然后重试。';
  return raw && !raw.includes('?') ? `截图失败：${raw}` : '截图失败，请检查系统截图权限后重试。';
}