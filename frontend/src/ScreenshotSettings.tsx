import React, { useEffect, useState } from 'react';
import { isTauri } from '@tauri-apps/api/core';
import { isValidScreenshotShortcut, normalizeScreenshotShortcut, type ScreenshotShortcutStatus } from './screenshotShortcut';

type Props = {
  shortcut: string;
  status: ScreenshotShortcutStatus;
  onChange: (shortcut: string) => void;
};

function isMacPlatform(): boolean {
  if (typeof navigator === 'undefined') return false;
  return /mac|iphone|ipad|ipod/i.test(`${navigator.platform} ${navigator.userAgent}`);
}

export default function ScreenshotSettings({ shortcut, status, onChange }: Props) {
  const [draft, setDraft] = useState(shortcut);
  const [localError, setLocalError] = useState('');
  const desktop = isTauri();
  const mac = isMacPlatform();

  useEffect(() => {
    setDraft(shortcut);
    setLocalError('');
  }, [shortcut]);

  function save(event: React.FormEvent) {
    event.preventDefault();
    const normalized = normalizeScreenshotShortcut(draft);
    if (!isValidScreenshotShortcut(normalized)) {
      setLocalError('请输入至少一个修饰键和一个按键，例如 Alt+Shift+S 或 CommandOrControl+Shift+A。');
      return;
    }
    setLocalError('');
    setDraft(normalized);
    onChange(normalized);
  }

  return <section className="panel screenshot-settings-panel" aria-labelledby="screenshot-settings-title">
    <div className="panel-heading"><div><p className="eyebrow">桌面截图</p><h3 id="screenshot-settings-title">全局截图快捷键</h3></div></div>
    <p className="hint">在其他应用中按下快捷键即可截取主屏幕，并打开新建任务窗口；如果任务正在编辑，截图会附加到当前草稿。</p>
    {!desktop ? <p className="hint screenshot-desktop-note">全局快捷键仅在 Windows 或 macOS 桌面客户端中可用。当前客户端仍支持选择、粘贴和拖拽图片。</p>
      : <form className="compact-form screenshot-shortcut-form" onSubmit={save}>
        <label>快捷键<input value={draft} maxLength={64} spellCheck={false} autoComplete="off" onChange={event => { setDraft(event.target.value); setLocalError(''); }} placeholder="Alt+Shift+S" aria-describedby="screenshot-shortcut-hint" /></label>
        <p className="hint" id="screenshot-shortcut-hint">使用“+”连接修饰键和按键，例如 Alt+Shift+S、CommandOrControl+Shift+A。若系统或其他应用已占用该组合，客户端会提示，请修改后保存。</p>
        {(localError || status.state === 'error') && <p className="error" role="status">{localError || status.message}</p>}
        {!localError && status.state === 'ok' && <p className="notice" role="status">{status.message}</p>}
        {status.state === 'idle' && <p className="hint">正在准备截图快捷键…</p>}
        <div className="form-actions"><button type="submit" disabled={normalizeScreenshotShortcut(draft) === shortcut && status.state === 'ok'}>保存快捷键</button></div>
      </form>}
    {mac && <p className="hint screenshot-mac-hint">macOS 首次截图时，请在“系统设置 → 隐私与安全性 → 屏幕录制（或屏幕与系统音频录音）”中允许 FlowDev，然后重试。</p>}
  </section>;
}