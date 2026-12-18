// @vitest-environment jsdom
﻿import React from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import ClientReleaseNotice from './ClientReleaseNotice';

vi.mock('@tauri-apps/api/core', () => ({ isTauri: () => true }));
vi.mock('@tauri-apps/api/app', () => ({ getVersion: async () => '1.0.0' }));
const openUrl = vi.hoisted(() => vi.fn(async (_url: string) => {}));
vi.mock('@tauri-apps/plugin-opener', () => ({ openUrl }));

afterEach(() => { cleanup(); vi.unstubAllGlobals(); openUrl.mockClear(); });

describe('release notification', () => {
  it('shows a newer release and opens its download only after a click', async () => {
    vi.stubGlobal('navigator', { userAgent: 'Windows NT 10.0' });
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify({ version: '1.2.0', download_url: 'https://company.example/download', notes: '更新说明' }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    render(<ClientReleaseNotice base="https://server.example" />);
    expect(await screen.findByText(/发现新版本 1.2.0/)).toBeTruthy();
    expect(openUrl).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: '打开下载页面' }));
    await waitFor(() => expect(openUrl).toHaveBeenCalledWith('https://company.example/download'));
    expect(fetchMock.mock.calls[0][0]).toBe('https://server.example/api/v1/client-release?platform=windows');
  });
  it('ignores unavailable release information', async () => {
    vi.stubGlobal('navigator', { userAgent: 'Windows NT 10.0' });
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 204 })));
    const { container } = render(<ClientReleaseNotice base="https://server.example" />);
    await waitFor(() => expect(fetch).toHaveBeenCalled());
    expect(container.textContent).toBe('');
  });
});
