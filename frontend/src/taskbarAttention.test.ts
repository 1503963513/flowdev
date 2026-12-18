// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createTaskbarAttention } from './taskbarAttention';

const bridge = vi.hoisted(() => ({
  tauri: true,
  request: vi.fn(async () => undefined),
}));

vi.mock('@tauri-apps/api/core', () => ({ isTauri: () => bridge.tauri, invoke: bridge.request }));

describe('Windows taskbar attention', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.clearAllMocks();
    bridge.tauri = true;
    bridge.request.mockResolvedValue(undefined);
  });

  it('requests continuous flashing on Windows desktop until the window comes to the foreground', async () => {
    vi.stubGlobal('navigator', { platform: 'Win32', userAgent: 'Windows' });
    await expect(createTaskbarAttention().request()).resolves.toBe(true);
    expect(bridge.request).toHaveBeenCalledWith('request_message_attention');
    await createTaskbarAttention().clear();
    expect(bridge.request).toHaveBeenCalledWith('clear_message_attention');
  });

  it('does not call Windows attention APIs on macOS or in a browser', async () => {
    vi.stubGlobal('navigator', { platform: 'MacIntel', userAgent: 'Macintosh' });
    await expect(createTaskbarAttention().request()).resolves.toBe(false);
    expect(bridge.request).not.toHaveBeenCalled();
  });

  it('turns native failures into a false result without throwing into the message UI', async () => {
    vi.stubGlobal('navigator', { platform: 'Win32', userAgent: 'Windows' });
    bridge.request.mockRejectedValueOnce(new Error('denied'));
    await expect(createTaskbarAttention().request()).resolves.toBe(false);
  });
});
