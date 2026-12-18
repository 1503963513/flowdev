import { describe, expect, it } from 'vitest';
import { desktopPlatform, newerRelease } from './ClientReleaseNotice';

describe('desktop client releases', () => {
  const release = { version: '1.10.0', download_url: 'https://downloads.example.com/flowdev.exe', notes: '修复问题' };
  it('compares version components numerically and only offers newer versions', () => {
    expect(newerRelease(release, '1.9.8')).toEqual(release);
    expect(newerRelease(release, '1.10.0')).toBeNull();
    expect(newerRelease(release, '2.0.0')).toBeNull();
    expect(newerRelease({ ...release, version: '1.2.3-beta' }, '1.0.0')).toBeNull();
  });
  it('rejects malformed or unsafe download addresses', () => {
    for (const address of ['http://example.com/a', 'https://u:p@example.com/a', 'javascript:alert(1)', 'https:///']) {
      expect(newerRelease({ ...release, download_url: address }, '1.0.0')).toBeNull();
    }
    expect(newerRelease({ ...release, notes: 3 }, '1.0.0')).toBeNull();
  });
  it('recognizes supported desktop platforms', () => {
    expect(desktopPlatform('Mozilla/5.0 (Windows NT 10.0; Win64; x64)')).toBe('windows');
    expect(desktopPlatform('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)')).toBe('macos');
    expect(desktopPlatform('Linux')).toBeNull();
  });
});
