import { useEffect, useState } from 'react';
import { isTauri } from '@tauri-apps/api/core';
import { getVersion } from '@tauri-apps/api/app';
import { openUrl } from '@tauri-apps/plugin-opener';

export type Release = { version: string; download_url: string; notes: string };
const versionPattern = /^(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})$/;

export function newerRelease(value: unknown, currentVersion: string): Release | null {
  if (!value || typeof value !== 'object') return null;
  const release = value as Partial<Release>;
  if (typeof release.version !== 'string' || typeof release.download_url !== 'string' || typeof release.notes !== 'string' || release.notes.length > 2000 || release.download_url.length > 2048) return null;
  const target = versionPattern.exec(release.version);
  const current = versionPattern.exec(currentVersion);
  if (!target || !current) return null;
  let address: URL;
  try { address = new URL(release.download_url); } catch { return null; }
  if (address.protocol !== 'https:' || !address.hostname || address.username || address.password || /[\r\n\t]/.test(release.download_url)) return null;
  for (let i = 1; i <= 3; i++) {
    if (Number(target[i]) > Number(current[i])) return release as Release;
    if (Number(target[i]) < Number(current[i])) return null;
  }
  return null;
}

export function desktopPlatform(userAgent: string): 'windows' | 'macos' | null {
  if (/Windows/i.test(userAgent)) return 'windows';
  if (/Macintosh|Mac OS X/i.test(userAgent)) return 'macos';
  return null;
}

export default function ClientReleaseNotice({ base }: { base: string }) {
  const [release, setRelease] = useState<Release | null>(null);
  const [openError, setOpenError] = useState(false);
  useEffect(() => {
    setRelease(null);
    setOpenError(false);
    if (!isTauri()) return;
    const platform = desktopPlatform(navigator.userAgent);
    if (!platform) return;
    const controller = new AbortController();
    let active = true;
    void (async () => {
      try {
        const [version, response] = await Promise.all([
          getVersion(),
          fetch(`${base}/api/v1/client-release?platform=${platform}`, { signal: controller.signal, cache: 'no-store' }),
        ]);
        if (!response.ok || response.status === 204) return;
        const next = newerRelease(await response.json(), version);
        if (active) setRelease(next);
      } catch { /* Updates are optional; connectivity must not block normal work. */ }
    })();
    return () => { active = false; controller.abort(); };
  }, [base]);
  if (!release) return null;
  return <div className="notice" role="status">
    <span>发现新版本 {release.version}。{release.notes && ` ${release.notes}`}</span>{' '}
    <button type="button" className="secondary compact" onClick={() => {
      const checked = newerRelease(release, '0.0.0');
      if (!checked) { setOpenError(true); return; }
      void openUrl(checked.download_url).catch(() => setOpenError(true));
    }}>打开下载页面</button>{' '}
    <button type="button" className="secondary compact" onClick={() => setRelease(null)}>稍后</button>
    {openError && <span role="alert">无法打开下载地址，请联系管理员。</span>}
  </div>;
}
