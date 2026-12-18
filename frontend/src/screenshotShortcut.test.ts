// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import {
  DEFAULT_SCREENSHOT_SHORTCUT, deliverCapturedScreenshot, isValidScreenshotShortcut, normalizeScreenshotShortcut,
  registerScreenshotTarget,
} from './screenshotShortcut';

describe('全局截图快捷键', () => {
  const unregisters: Array<() => void> = [];
  afterEach(() => { while (unregisters.length) unregisters.pop()?.(); });

  it('校验并标准化快捷键格式', () => {
    expect(DEFAULT_SCREENSHOT_SHORTCUT).toBe('Alt+Shift+S');
    expect(normalizeScreenshotShortcut(' Alt + Shift + S ')).toBe('Alt+Shift+S');
    expect(isValidScreenshotShortcut('Alt+Shift+S')).toBe(true);
    expect(isValidScreenshotShortcut('CommandOrControl+Shift+A')).toBe(true);
    expect(isValidScreenshotShortcut('S')).toBe(false);
    expect(isValidScreenshotShortcut('Alt+Shift+UnknownModifier+S')).toBe(false);
    expect(isValidScreenshotShortcut('Alt+Shift')).toBe(false);
  });

  it('把截图交给当前打开的草稿编辑器，没有编辑器时交给快速建任务流程', () => {
    const file = new File(['png'], '截图.png', { type: 'image/png' });
    expect(deliverCapturedScreenshot(file)).toBe(false);
    const first: File[] = [];
    const second: File[] = [];
    unregisters.push(registerScreenshotTarget(received => first.push(received)));
    expect(deliverCapturedScreenshot(file)).toBe(true);
    expect(first).toEqual([file]);
    unregisters.push(registerScreenshotTarget(received => second.push(received)));
    expect(deliverCapturedScreenshot(file)).toBe(true);
    expect(first).toHaveLength(1);
    expect(second).toEqual([file]);
    unregisters.pop()?.();
    expect(deliverCapturedScreenshot(file)).toBe(true);
    expect(first).toEqual([file, file]);
  });
});