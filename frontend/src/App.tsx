import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { invoke, isTauri } from '@tauri-apps/api/core';
import { getCurrentWindow } from '@tauri-apps/api/window';
import { getCurrent, onOpenUrl } from '@tauri-apps/plugin-deep-link';
import { Bell, ChevronDown, ChevronRight, ClipboardList, FolderKanban, Home, ListChecks, LogOut, MessageSquareText, Power, Settings2, UsersRound } from 'lucide-react';
import { ApiError, apiRequest, createAccountsApi, createDashboardApi, createNotificationsApi, createProjectsApi, createTasksApi, isSystemAdmin, Session, Task, User } from './api';
import AccountSettings from './AccountSettings';
import AdminAccounts from './AdminAccounts';
import ProjectChecklistTemplates, { SystemChecklistTemplates } from './ProjectChecklistTemplates';
import Projects from './Projects';
import MyTasks from './MyTasks';
import ScreenshotSettings from './ScreenshotSettings';
import QuickScreenshotTask from './QuickScreenshotTask';
import MessageCenter from './MessageCenter';
import ClientReleaseNotice from './ClientReleaseNotice';
import GlobalSearch from './GlobalSearch';
import WindowControls from './WindowControls';
import FlowDevBrand from './FlowDevBrand';
import TaskDetailView from './TaskDetail';
import Dashboard from './Dashboard';
import { useNotificationRuntime } from './useNotificationRuntime';
import { capturePrimaryScreenFile, deliverCapturedScreenshot, readScreenshotShortcut, registerScreenshotShortcut, screenshotCaptureErrorMessage, storeScreenshotShortcut, type ScreenshotShortcutStatus } from './screenshotShortcut';
import './style.css';
import './workspace-refinement.css';
import './task-taxonomy-filters.css';
import './account-menu.css';
import './project-workspace.css';
import { taskIdFromLink } from './taskLinks';

type SavedSession = { server: string; token: string };
type AuthResult = Session & { token: string };
type View = 'home' | 'settings' | 'accounts' | 'templates' | 'projects' | 'tasks' | 'messages' | 'task';

export function serverUrl(value: string): string {
  const input = value.trim();
  let url: URL;
  try { url = new URL(input); } catch { throw new Error('请输入有效的服务器地址，例如 https://example.com。'); }
  if (!/^https?:\/\/[^/?#\\]+(?:\/[A-Za-z0-9_-]+)*\/?$/i.test(input) || url.username || url.password || url.search || url.hash) {
    throw new Error('请输入有效的服务器地址，不要包含账号信息、查询或特殊路径。');
  }
  if (url.protocol !== 'https:' && !(url.protocol === 'http:' && ['localhost', '127.0.0.1'].includes(url.hostname))) {
    throw new Error('服务器地址必须使用 HTTPS；本机开发可使用 HTTP。');
  }
  return url.origin + url.pathname.replace(/\/+$/, '');
}

export default function App() {
  const [server, setServer] = useState(() => localStorage.getItem('flowdev.server') ?? '');
  const [username, setUsername] = useState(() => localStorage.getItem('flowdev.rememberedUsername') ?? '');
  const [rememberUsername, setRememberUsername] = useState(() => localStorage.getItem('flowdev.rememberedUsername') !== null);
  const [password, setPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [session, setSession] = useState<Session | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [remember, setRemember] = useState(false);
  const [restoring, setRestoring] = useState(isTauri());
  const [notice, setNotice] = useState('');
  const [view, setView] = useState<View>('home');
  const [screenshotShortcut, setScreenshotShortcut] = useState(readScreenshotShortcut);
  const [screenshotStatus, setScreenshotStatus] = useState<ScreenshotShortcutStatus>({ state: 'idle', message: '' });
  const [quickScreenshot, setQuickScreenshot] = useState<File | null>(null);
  const [selectedTaskId, setSelectedTaskId] = useState<string | null>(null);
  const [taskOpenRevision, setTaskOpenRevision] = useState(0);
  const pendingNotificationRef = useRef<string | null>(null);
  const [pendingLink, setPendingLink] = useState<string | null>(null);
  const [taskFromLink, setTaskFromLink] = useState(false);
  const [taskFromHome, setTaskFromHome] = useState(false);
  const [projectTarget, setProjectTarget] = useState<string | null>(null);
  const [accountMenuOpen, setAccountMenuOpen] = useState(false);
  const accountMenuRef = useRef<HTMLDivElement>(null);
  const accountMenuTriggerRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!accountMenuOpen) return;
    accountMenuRef.current?.querySelector<HTMLElement>('[role="menuitem"]')?.focus();
    const closeOnOutsidePointer = (event: PointerEvent) => {
      if (!accountMenuRef.current?.contains(event.target as Node)) setAccountMenuOpen(false);
    };
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      setAccountMenuOpen(false);
      accountMenuTriggerRef.current?.focus();
    };
    document.addEventListener('pointerdown', closeOnOutsidePointer);
    document.addEventListener('keydown', closeOnEscape);
    return () => {
      document.removeEventListener('pointerdown', closeOnOutsidePointer);
      document.removeEventListener('keydown', closeOnEscape);
    };
  }, [accountMenuOpen]);

  useEffect(() => {
    if (!isTauri()) return;
    let disposed = false;
    let unlisten: (() => void) | undefined;
    const receive = (urls: string[]) => {
      if (disposed || urls.length === 0) return;
      const taskId = taskIdFromLink(urls[urls.length - 1]);
      if (!taskId) { setPendingLink(null); setView('home'); setNotice('任务链接无效，请向分享者重新获取。'); return; }
      setPendingLink(taskId);
      const windowHandle = getCurrentWindow();
      void windowHandle.show().then(() => windowHandle.unminimize()).then(() => windowHandle.setFocus()).catch(() => undefined);
    };
    void onOpenUrl(receive).then(stop => {
      if (disposed) { stop(); return; }
      unlisten = stop;
      return getCurrent().then(urls => { if (urls) receive(urls); });
    }).catch(() => { if (!disposed) setNotice('无法接收任务链接，请重新启动客户端。'); });
    return () => { disposed = true; unlisten?.(); };
  }, []);

  useEffect(() => {
    if (!pendingLink || !session?.token || session.must_change_password || restoring) return;
    pendingNotificationRef.current = null;
    setTaskFromLink(true);
    setTaskFromHome(false);
    setSelectedTaskId(pendingLink);
    setTaskOpenRevision(value => value + 1);
    setView('task');
    setPendingLink(null);
  }, [pendingLink, session?.token, session?.must_change_password, restoring]);

  useEffect(() => {
    if (!isTauri()) return;
    let active = true;
    async function restore() {
      try {
        const saved = await invoke<SavedSession | null>('load_session');
        if (!saved) return;
        const base = serverUrl(saved.server);
        try {
          const result = await apiRequest<Omit<Session, 'token'>>(base, 'auth/me', { token: saved.token });
          if (active) { setServer(base); setSession({ ...result, token: saved.token }); setRemember(true); }
        } catch (e) {
          if (e instanceof ApiError && e.status === 401) {
            await invoke('delete_session');
            if (active) setNotice('保存的登录已失效，请重新登录。');
          } else if (active) setNotice('暂时无法验证已保存的登录，请连接服务器后重新打开客户端。');
        }
      } catch {
        if (active) setNotice('无法读取已保存的登录，请检查系统凭据存储。');
      } finally { if (active) setRestoring(false); }
    }
    void restore();
    return () => { active = false; };
  }, []);

  const expireSession = useCallback(async () => {
    if (isTauri()) {
      try { await invoke('delete_session'); } catch { /* the server has already rejected this session */ }
    }
    setAccountMenuOpen(false);
    setSession(null);
    setRemember(false);
    setUsername(localStorage.getItem('flowdev.rememberedUsername') ?? '');
    setView('home');
    setQuickScreenshot(null);
    setScreenshotStatus({ state: 'idle', message: '' });
    setPassword('');
    setNotice('登录状态已失效，请重新登录。');
  }, []);

  const handleSessionExpired = useCallback(() => { void expireSession(); }, [expireSession]);

  const handleAccessDenied = useCallback(() => {
    const token = session?.token;
    if (!token) return;
    void apiRequest<Omit<Session, 'token'>>(serverUrl(server), 'auth/me', { token }).then(result => {
      setSession(current => current && current.token === token ? { ...current, ...result, token, user: { ...current.user, ...result.user } } : current);
      if (!isSystemAdmin(result.user)) { setView('home'); setNotice('账号权限已变化，系统管理功能已不可用。'); }
    }).catch(error => { if (error instanceof ApiError && error.status === 401) void expireSession(); });
  }, [server, session?.token, expireSession]);

  async function login(event: React.FormEvent) {
    event.preventDefault();
    setError('');
    setNotice('');
    setBusy(true);
    try {
      const base = serverUrl(server);
      const result = await apiRequest<AuthResult>(base, 'auth/login', { body: { username: username.trim(), password, remember } });
      if (isTauri()) {
        try {
          if (remember) await invoke('save_session', { session: { server: base, token: result.token } });
          else await invoke('delete_session');
        } catch {
          if (!remember) {
            try { await apiRequest(base, 'auth/logout', { body: {}, token: result.token }); } catch { /* best effort */ }
            throw new Error('无法清除之前保存的登录，请检查系统凭据存储后重试。');
          }
          try { await invoke('delete_session'); }
          catch {
            try { await apiRequest(base, 'auth/logout', { body: {}, token: result.token }); } catch { /* best effort */ }
            throw new Error('无法清除之前保存的登录，请检查系统凭据存储后重试。');
          }
          setNotice('登录成功，但无法保存登录状态；退出客户端后需要重新登录。');
          setRemember(false);
        }
      }
      localStorage.setItem('flowdev.server', base);
      if (rememberUsername) localStorage.setItem('flowdev.rememberedUsername', username.trim());
      else localStorage.removeItem('flowdev.rememberedUsername');
      setServer(base);
      setPassword('');
      setView('home');
      setSession(result);
    } catch (e) { setError(e instanceof Error ? e.message : '登录失败。'); }
    finally { setBusy(false); }
  }

  async function persistChangedToken(updated: Session): Promise<string> {
    if (!(remember && isTauri())) return '密码已修改，其他设备上的登录已失效。';
    if (!updated.token) {
      setRemember(false);
      return '密码已修改，但服务器未返回新的会话令牌；退出客户端后需要重新登录。';
    }
    try {
      await invoke('save_session', { session: { server: serverUrl(server), token: updated.token } });
      return '密码已修改，其他设备上的登录已失效。';
    } catch {
      try { await invoke('delete_session'); } catch { /* stale token is already revoked by server */ }
      setRemember(false);
      return '密码已修改，但无法保存新的登录状态；退出客户端后需要重新登录。';
    }
  }

  async function changePassword(event: React.FormEvent) {
    event.preventDefault();
    if (!session?.token) return;
    if ([...newPassword].length < 12) { setError('新密码至少需要 12 个字符。'); return; }
    if (newPassword !== confirmPassword) { setError('两次输入的新密码不一致。'); return; }
    setError('');
    setBusy(true);
    try {
      const result = await apiRequest<AuthResult>(serverUrl(server), 'auth/change-password', { body: { old_password: password, new_password: newPassword }, token: session.token });
      const updated: Session = { ...session, ...result, must_change_password: false };
      const passwordNotice = await persistChangedToken(updated);
      setSession(updated);
      setPassword('');
      setNewPassword('');
      setConfirmPassword('');
      setNotice(passwordNotice === '密码已修改，其他设备上的登录已失效。' ? '' : passwordNotice);
    } catch (e) { setError(e instanceof Error ? e.message : '修改密码失败。'); }
    finally { setBusy(false); }
  }

  async function handlePasswordChanged(updated: Session): Promise<string> {
    const passwordNotice = await persistChangedToken(updated);
    setSession(updated);
    return passwordNotice;
  }

  function handleUserUpdated(user: User) {
    setSession(current => current ? { ...current, user: { ...current.user, ...user } } : current);
  }

  async function logout() {
    const previous = session;
    setAccountMenuOpen(false);
    setError('');
    setBusy(true);
    try {
      if (isTauri()) {
        try { await invoke('delete_session'); }
        catch { setError('无法删除保存的登录状态，请重试退出。'); return; }
      }
      setSession(null);
      setRemember(false);
      setUsername(rememberUsername ? localStorage.getItem('flowdev.rememberedUsername') ?? '' : '');
      setView('home');
      setQuickScreenshot(null);
      setScreenshotStatus({ state: 'idle', message: '' });
      setNotice('');
      setPassword('');
      if (previous?.token) {
        try { await apiRequest(serverUrl(server), 'auth/logout', { body: {}, token: previous.token }); }
        catch { setError('本地已退出，未能连接服务器撤销会话。'); }
      }
    } finally { setBusy(false); }
  }

  const accountsApi = useMemo(() => {
    if (!session?.token) return null;
    return createAccountsApi(serverUrl(server), session.token);
  }, [server, session?.token]);

  const projectsApi = useMemo(() => {
    if (!session?.token) return null;
    const base = serverUrl(server);
    return createProjectsApi(base, session.token);
  }, [server, session?.token]);

  const tasksApi = useMemo(() => {
    if (!session?.token) return null;
    return createTasksApi(serverUrl(server), session.token);
  }, [server, session?.token]);
  const dashboardApi = useMemo(() => {
    if (!session?.token) return null;
    return createDashboardApi(serverUrl(server), session.token);
  }, [server, session?.token]);

  const notificationsApi = useMemo(() => {
    if (!session?.token) return null;
    return createNotificationsApi(serverUrl(server), session.token);
  }, [server, session?.token]);

  const openNotificationTask = useCallback((taskId: string, notificationId: string) => {
    setTaskFromLink(false);
    setTaskFromHome(false);
    pendingNotificationRef.current = notificationId;
    setSelectedTaskId(taskId);
    setTaskOpenRevision(value => value + 1);
    setView('task');
    if (isTauri()) {
      const windowHandle = getCurrentWindow();
      void windowHandle.show().then(() => windowHandle.unminimize()).then(() => windowHandle.setFocus()).catch(() => undefined);
    }
  }, []);

  const notifications = useNotificationRuntime({
    api: notificationsApi,
    userId: session?.user.id ?? '',
    onOpenTask: openNotificationTask,
    onSessionExpired: handleSessionExpired,
  });

  const openDashboardTask = useCallback((taskId: string) => {
    pendingNotificationRef.current = null;
    setTaskFromLink(false);
    setTaskFromHome(true);
    setSelectedTaskId(taskId);
    setTaskOpenRevision(value => value + 1);
    setView('task');
  }, []);

  const handleNotificationTaskLoaded = useCallback((_task: Task) => {
    const notificationId = pendingNotificationRef.current;
    if (!notificationId) return;
    pendingNotificationRef.current = null;
    void notifications.markNotificationRead(notificationId);
  }, [notifications.markNotificationRead]);

  const handleLinkedTaskSessionExpired = useCallback(() => {
    if (taskFromLink && selectedTaskId) setPendingLink(selectedTaskId);
    handleSessionExpired();
  }, [taskFromLink, selectedTaskId, handleSessionExpired]);

  useEffect(() => {
    if (!isTauri() || !session?.token) {
      setScreenshotStatus({ state: 'idle', message: '' });
      return undefined;
    }
    let cancelled = false;
    let cleanup: (() => Promise<void>) | undefined;
    let registerTimer: number | undefined;
    setScreenshotStatus({ state: 'idle', message: '正在注册截图快捷键…' });
    registerTimer = window.setTimeout(() => {
      if (cancelled) return;
      registerScreenshotShortcut(screenshotShortcut, () => {
        void capturePrimaryScreenFile().then(file => {
          if (cancelled) return;
          const windowHandle = getCurrentWindow();
          void windowHandle.show().then(() => windowHandle.unminimize()).then(() => windowHandle.setFocus()).catch(() => undefined);
          if (!deliverCapturedScreenshot(file)) setQuickScreenshot(file);
          setScreenshotStatus({ state: 'ok', message: `截图快捷键 ${screenshotShortcut} 已启用。` });
        }).catch(failure => {
          if (cancelled) return;
          const message = screenshotCaptureErrorMessage(failure);
          setScreenshotStatus({ state: 'error', message });
          setNotice(message);
        });
      }).then(unregister => {
        cleanup = unregister;
        if (cancelled) { void unregister().catch(() => undefined); return; }
        setScreenshotStatus({ state: 'ok', message: `截图快捷键 ${screenshotShortcut} 已启用。` });
      }).catch(() => {
        if (cancelled) return;
        setScreenshotStatus({ state: 'error', message: `全局快捷键 ${screenshotShortcut} 注册失败，可能已被其他应用占用或格式不受支持，请修改后保存。` });
      });
    }, 0);
    return () => {
      cancelled = true;
      if (registerTimer !== undefined) window.clearTimeout(registerTimer);
      if (cleanup) void cleanup().catch(() => undefined);
    };
  }, [session?.token, screenshotShortcut]);

  function changeScreenshotShortcut(next: string) {
    storeScreenshotShortcut(next);
    setScreenshotShortcut(next);
  }

  if (restoring) {
    return <div className="auth-window"><div className="window-bar" data-tauri-drag-region><div className="window-bar-brand" data-tauri-drag-region><FlowDevBrand variant="icon" className="window-bar-logo" alt="FlowDev" /></div><WindowControls /></div><main className="shell">
      <aside className="intro"><div className="brand"><FlowDevBrand variant="wordmark" className="intro-brand" alt="FlowDev" /></div><div><p className="eyebrow">团队工作空间</p><h1>把问题说清楚，<br />让协作更顺畅。</h1><p className="subtle">任务、截图和进度，集中在一个地方。</p></div><p className="footer">专注每一次交付</p></aside>
      <section className="content"><div className="card"><h2>正在恢复登录…</h2><p className="hint">正在连接团队服务器。</p></div></section>
    </main></div>;
  }

  if (!session) {
    return <div className="auth-window"><div className="window-bar" data-tauri-drag-region><div className="window-bar-brand" data-tauri-drag-region><FlowDevBrand variant="icon" className="window-bar-logo" alt="FlowDev" /></div><WindowControls /></div><main className="shell">
      <aside className="intro"><div className="brand"><FlowDevBrand variant="wordmark" className="intro-brand" alt="FlowDev" /></div><div><p className="eyebrow">团队工作空间</p><h1>把问题说清楚，<br />让协作更顺畅。</h1><p className="subtle">任务、截图和进度，集中在一个地方。</p></div><p className="footer">专注每一次交付</p></aside>
      <section className="content"><div className="card"><p className="eyebrow">欢迎回来</p><h2>登录工作空间</h2><p className="hint">连接团队服务器后开始使用。</p>
        <form onSubmit={login}><label>服务器地址<input required type="url" value={server} onChange={e => setServer(e.target.value)} placeholder="https://example.com" /></label><label>登录名<input required autoComplete="username" value={username} onChange={e => setUsername(e.target.value)} /></label><label>密码<input required type="password" autoComplete="current-password" value={password} onChange={e => setPassword(e.target.value)} /></label><div className="login-options"><label className="checkbox"><input type="checkbox" checked={rememberUsername} onChange={e => { setRememberUsername(e.target.checked); if (!e.target.checked) localStorage.removeItem('flowdev.rememberedUsername'); }} />记住账号</label><label className="checkbox"><input type="checkbox" checked={remember} disabled={!isTauri()} onChange={e => setRemember(e.target.checked)} />保持登录</label></div>{!isTauri() && <p className="hint">保持登录需要桌面客户端。</p>}{notice && <p className="notice" role="status">{notice}</p>}{error && <p className="error" role="alert">{error}</p>}<button disabled={busy}>{busy ? '正在登录…' : '登录'}</button></form>
      </div></section>
    </main></div>;
  }

  if (session.must_change_password) {
    return <div className="auth-window"><div className="window-bar" data-tauri-drag-region><div className="window-bar-brand" data-tauri-drag-region><FlowDevBrand variant="icon" className="window-bar-logo" alt="FlowDev" /></div><WindowControls /></div><main className="shell">
      <aside className="intro"><div className="brand"><FlowDevBrand variant="wordmark" className="intro-brand" alt="FlowDev" /></div><div><p className="eyebrow">团队工作空间</p><h1>把问题说清楚，<br />让协作更顺畅。</h1><p className="subtle">任务、截图和进度，集中在一个地方。</p></div><p className="footer">专注每一次交付</p></aside>
      <section className="content"><div className="card"><p className="eyebrow">保护你的账号</p><h2>设置新密码</h2><p className="hint">首次登录需要验证旧密码并设置新密码。</p>
        <form onSubmit={changePassword}><label>当前密码<input required type="password" autoComplete="current-password" value={password} onChange={e => setPassword(e.target.value)} /></label><label>新密码<input required type="password" autoComplete="new-password" value={newPassword} onChange={e => setNewPassword(e.target.value)} /></label><label>确认新密码<input required type="password" autoComplete="new-password" value={confirmPassword} onChange={e => setConfirmPassword(e.target.value)} /></label><p className="hint">至少 12 个字符，可使用密码短语。</p>{notice && <p className="notice" role="status">{notice}</p>}{error && <p className="error" role="alert">{error}</p>}<button disabled={busy}>{busy ? '正在保存…' : '保存新密码'}</button><button type="button" className="secondary" disabled={busy} onClick={logout}>退出登录</button></form>
      </div></section>
    </main></div>;
  }

  const admin = isSystemAdmin(session.user);
  const activeView: View = (view === 'accounts' || view === 'templates') && !admin ? 'home' : view;
  const navigate = (next: View) => {
    setAccountMenuOpen(false);
    setNotice('');
    if (next !== 'task') {
      pendingNotificationRef.current = null;
      setTaskFromHome(false);
      setSelectedTaskId(null);
    }
    setView(next);
  };
  const connectionLabel = notifications.connection === 'online' ? '已连接团队服务器' : notifications.connection === 'offline' ? '连接中断，正在重连' : '正在连接团队服务器';
  const viewLabel: Record<View, string> = { home: '工作台', tasks: '我的待办', messages: '消息中心', projects: projectTarget ? '项目详情' : '项目', settings: '账号设置', accounts: '账号管理', templates: '清单模板', task: '任务详情' };
  const openProject = (projectId: string) => {
    setAccountMenuOpen(false);
    setNotice('');
    setProjectTarget(projectId);
    setView('projects');
  };

  return <main className="workspace">
    <header className="topbar" data-tauri-drag-region>
      <button type="button" className="brand-button" onClick={() => navigate('home')} aria-label="返回工作台"><FlowDevBrand variant="wordmark" className="brand-wordmark" alt="FlowDev" /><FlowDevBrand variant="icon" className="brand-symbol" /></button>
      <nav className="topbar-breadcrumb" aria-label="当前位置" data-tauri-drag-region>
        <span data-tauri-drag-region>工作空间</span><ChevronRight size={12} aria-hidden="true" /><strong data-tauri-drag-region>{viewLabel[activeView]}</strong>
      </nav>
      <GlobalSearch api={projectsApi!} onOpenProject={openProject} onOpenProjects={() => navigate('projects')} onSessionExpired={handleSessionExpired} />
      <div className="topbar-user">
        <button type="button" className={`topbar-notification-button${activeView === 'messages' ? ' active' : ''}`} onClick={() => navigate('messages')} aria-label={`消息中心${notifications.unreadCount > 0 ? `，${notifications.unreadCount} 条未读` : ''}`} aria-current={activeView === 'messages' ? 'page' : undefined}>
          <Bell size={15} strokeWidth={1.9} aria-hidden="true" /><span className="topbar-notification-label">消息</span>
          {notifications.unreadCount > 0 && <span className="notification-badge">{notifications.unreadCount > 99 ? '99+' : notifications.unreadCount}</span>}
        </button>
        <div className="topbar-account-menu" ref={accountMenuRef}>
          <button ref={accountMenuTriggerRef} type="button" className={`topbar-account-trigger${accountMenuOpen ? ' is-open' : ''}`} aria-label={`账号菜单：${session.user.display_name}`} aria-haspopup="menu" aria-expanded={accountMenuOpen} aria-controls="account-menu" onClick={() => setAccountMenuOpen(open => !open)}>
            <span className="topbar-avatar" aria-hidden="true">{session.user.display_name.slice(0, 1).toUpperCase() || '?'}</span>
            <span className="topbar-account-copy"><strong>{session.user.display_name}</strong><small>{admin ? '系统管理员' : '团队成员'} · @{session.user.username}</small></span>
            <ChevronDown className="topbar-account-chevron" size={13} strokeWidth={2} aria-hidden="true" />
          </button>
          {accountMenuOpen && <div id="account-menu" className="account-menu-popover" role="menu" aria-label="账号菜单" onBlur={event => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setAccountMenuOpen(false); }}>
            <div className="account-menu-profile" role="presentation">
              <span className="account-menu-avatar" aria-hidden="true">{session.user.display_name.slice(0, 1).toUpperCase() || '?'}</span>
              <span className="account-menu-identity"><strong>{session.user.display_name}</strong><small>@{session.user.username}</small><span className="account-menu-role">{admin ? '系统管理员' : '团队成员'}</span></span>
            </div>
            <div className="account-menu-separator" role="separator" />
            <button type="button" role="menuitem" className="account-menu-item" onClick={() => navigate('settings')}><Settings2 size={15} strokeWidth={1.9} aria-hidden="true" /><span>账号设置</span></button>
            <button type="button" role="menuitem" className="account-menu-item" disabled={busy} onClick={() => { void logout(); }}><LogOut size={15} strokeWidth={1.9} aria-hidden="true" /><span>退出登录</span></button>
            {isTauri() && <button type="button" role="menuitem" className="account-menu-item" onClick={() => { setAccountMenuOpen(false); void invoke('exit_app'); }}><Power size={15} strokeWidth={1.9} aria-hidden="true" /><span>退出客户端</span></button>}
          </div>}
        </div>
        <WindowControls />
      </div>
    </header>
    {notifications.permissionPromptOpen && <div className="notification-permission-banner" role="status">
      <div><strong>{notifications.desktopPermission === 'prompt' ? '开启桌面通知' : '启用桌面通知'}</strong><span>{notifications.desktopPermission === 'prompt' ? '允许 FlowDev 在此设备发送系统通知，及时收到任务分派、转派和截止提醒。' : '桌面通知已可用，是否在此设备接收任务分派、转派和截止提醒？'}</span></div>
      <div className="notification-permission-actions"><button type="button" className="compact" onClick={() => { void notifications.completeNotificationOnboarding(true); }}>{notifications.desktopPermission === 'prompt' ? '授权并开启' : '启用通知'}</button><button type="button" className="secondary compact" onClick={() => { void notifications.completeNotificationOnboarding(false); }}>暂不</button></div>
    </div>}
    <div className="workspace-body">
      <aside className="sidebar" aria-label="主导航">
        <p className="nav-group-label">工作空间</p>
        <button type="button" className={`nav-item${activeView === 'home' ? ' active' : ''}`} aria-current={activeView === 'home' ? 'page' : undefined} onClick={() => navigate('home')}><span className="nav-icon" aria-hidden="true"><Home size={16} strokeWidth={1.9} /></span>工作台</button>
        <button type="button" className={`nav-item${activeView === 'tasks' ? ' active' : ''}`} aria-current={activeView === 'tasks' ? 'page' : undefined} onClick={() => navigate('tasks')}><span className="nav-icon" aria-hidden="true"><ListChecks size={16} strokeWidth={1.9} /></span>我的待办</button>
        <button type="button" className={`nav-item${activeView === 'messages' ? ' active' : ''}`} aria-current={activeView === 'messages' ? 'page' : undefined} onClick={() => navigate('messages')}><span className="nav-icon" aria-hidden="true"><MessageSquareText size={16} strokeWidth={1.9} /></span><span>消息中心</span>{notifications.unreadCount > 0 && <span className="nav-badge">{notifications.unreadCount > 99 ? '99+' : notifications.unreadCount}</span>}</button>
        <button type="button" className={`nav-item${activeView === 'projects' ? ' active' : ''}`} aria-current={activeView === 'projects' ? 'page' : undefined} onClick={() => navigate('projects')}><span className="nav-icon" aria-hidden="true"><FolderKanban size={16} strokeWidth={1.9} /></span>项目</button>
        {admin && <><p className="nav-group-label nav-system">系统</p>
          <button type="button" className={`nav-item${activeView === 'accounts' ? ' active' : ''}`} aria-current={activeView === 'accounts' ? 'page' : undefined} onClick={() => navigate('accounts')}><span className="nav-icon" aria-hidden="true"><UsersRound size={16} strokeWidth={1.9} /></span>账号管理</button>
          <button type="button" className={`nav-item${activeView === 'templates' ? ' active' : ''}`} aria-current={activeView === 'templates' ? 'page' : undefined} onClick={() => navigate('templates')}><span className="nav-icon" aria-hidden="true"><ClipboardList size={16} strokeWidth={1.9} /></span>清单模板</button></>}
        <div className={`sidebar-footer connection-${notifications.connection}`}><span className="connection-dot" />{connectionLabel}<small>{server.replace(/^https?:\/\//, '')}</small></div>
      </aside>
      <section className={`workspace-content${activeView === 'projects' ? ' workspace-content-projects' : ''}`}>
        <ClientReleaseNotice base={serverUrl(server)} />
        {activeView === 'home' && dashboardApi && <Dashboard api={dashboardApi} displayName={session.user.display_name} notice={notice} pageError={error} refreshSignal={notifications.items[0]?.id ?? ''} onOpenTask={openDashboardTask} onOpenTasks={() => navigate('tasks')} onOpenProjects={() => navigate('projects')} onSessionExpired={handleSessionExpired} />}
        {activeView === 'tasks' && tasksApi && <MyTasks api={tasksApi} projectsApi={projectsApi ?? undefined} currentUserId={session.user.id} onSessionExpired={handleSessionExpired} />}
        {activeView === 'messages' && <MessageCenter runtime={notifications} />}
        {activeView === 'task' && selectedTaskId && tasksApi && <TaskDetailView key={selectedTaskId + ":" + taskOpenRevision} api={tasksApi} taskId={selectedTaskId} currentUserId={session.user.id} backLabel={taskFromLink || taskFromHome ? '返回工作台' : '返回消息中心'} onBack={() => { pendingNotificationRef.current = null; setSelectedTaskId(null); setView(taskFromLink || taskFromHome ? 'home' : 'messages'); setTaskFromHome(false); notifications.refresh(); }} onSessionExpired={handleLinkedTaskSessionExpired} onLoaded={handleNotificationTaskLoaded} onChanged={notifications.refresh} />}
        {activeView === 'projects' && projectsApi && <Projects api={projectsApi} tasksApi={tasksApi ?? undefined} currentUserId={session.user.id} isSystemAdmin={admin} onSessionExpired={handleSessionExpired} openProjectId={projectTarget} onOpenProjectHandled={() => setProjectTarget(null)} />}
        {activeView === 'settings' && <div className="settings-view"><div className="page-heading"><div><p className="eyebrow">账号设置</p><h3>个人账号</h3><p className="hint">维护显示名称、登录密码和桌面截图快捷键。</p></div></div><AccountSettings base={serverUrl(server)} session={session} onUserUpdated={handleUserUpdated} onPasswordChanged={handlePasswordChanged} onSessionExpired={handleSessionExpired} /><ScreenshotSettings shortcut={screenshotShortcut} status={screenshotStatus} onChange={changeScreenshotShortcut} /></div>}
        {activeView === 'accounts' && admin && accountsApi && <AdminAccounts api={accountsApi} currentUserId={session.user.id} onSessionExpired={handleSessionExpired} onAccessDenied={handleAccessDenied} />}
        {activeView === 'templates' && admin && projectsApi && <SystemChecklistTemplates api={projectsApi} onSessionExpired={handleSessionExpired} onAccessDenied={handleAccessDenied} />}
      </section>
    </div>
    {quickScreenshot && projectsApi && tasksApi && <QuickScreenshotTask projectsApi={projectsApi} tasksApi={tasksApi} file={quickScreenshot} onSessionExpired={handleSessionExpired} onClose={() => setQuickScreenshot(null)} onCreated={task => { setQuickScreenshot(null); setNotice(`已用截图创建任务 ${task.number}。`); setView('home'); }} />}
  </main>;
}
