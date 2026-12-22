import React, { useCallback, useEffect, useState } from 'react';
import { Copy, KeyRound, ScrollText, Search, UserPlus, UsersRound } from 'lucide-react';
import { ApiError, AccountsApi, isSystemAdmin, ManagedUser, OneTimePassword } from './api';
import AccountDisableDialog from './AccountDisableDialog';
import AccountImport from './AccountImport';
import AdminAudit from './AdminAudit';
import './account-console.css';

type Props = {
  api: AccountsApi;
  currentUserId: string;
  onSessionExpired: () => void;
  onAccessDenied: () => void;
};

type PendingAction = {
  kind: 'enable' | 'disable' | 'reset' | 'promote' | 'demote' | 'unlock';
  user: ManagedUser;
};

const actionLabels: Record<PendingAction['kind'], { title: string; confirm: string }> = {
  enable: { title: '启用账号', confirm: '确认启用' },
  disable: { title: '停用账号', confirm: '确认停用' },
  reset: { title: '重置密码', confirm: '确认重置' },
  promote: { title: '设为系统管理员', confirm: '确认设为管理员' },
  demote: { title: '取消系统管理员', confirm: '确认取消管理员' },
  unlock: { title: '解除登录限制', confirm: '确认解除' },
};

const pageSize = 50;

function dateTimeText(value?: string | null): string {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleString('zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

export default function AdminAccounts({ api, currentUserId, onSessionExpired, onAccessDenied }: Props) {
  const [users, setUsers] = useState<ManagedUser[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [queryInput, setQueryInput] = useState('');
  const [query, setQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'active' | 'disabled'>('all');
  const [refreshKey, setRefreshKey] = useState(0);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [notice, setNotice] = useState('');
  const [actionError, setActionError] = useState('');
  const [oneTime, setOneTime] = useState<OneTimePassword | null>(null);
  const [copyNotice, setCopyNotice] = useState('');
  const [busy, setBusy] = useState(false);
  const [showCreate, setShowCreate] = useState(false);
  const [showAudit, setShowAudit] = useState(false);
  const [username, setUsername] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [makeAdmin, setMakeAdmin] = useState(false);
  const [createError, setCreateError] = useState('');
  const [pending, setPending] = useState<PendingAction | null>(null);

  const handleFailure = useCallback((error: unknown, fallback: string) => {
    if (error instanceof ApiError && error.status === 401) { onSessionExpired(); return ''; }
    if (error instanceof ApiError && error.status === 403) { onAccessDenied(); return ''; }
    return error instanceof Error ? error.message : fallback;
  }, [onSessionExpired, onAccessDenied]);

  useEffect(() => {
    const next = queryInput.trim();
    if (next === query) return;
    const timer = window.setTimeout(() => {
      setQuery(next);
      setPage(1);
    }, 280);
    return () => window.clearTimeout(timer);
  }, [queryInput]);

  useEffect(() => {
    let active = true;
    setLoading(true);
    api.listUsers({
      query,
      active: statusFilter === 'all' ? undefined : statusFilter === 'active',
      page,
      pageSize,
    }).then(result => {
      if (!active) return;
      setUsers(result.items);
      setTotal(result.total);
      setLoadError('');
    }).catch(error => {
      if (!active) return;
      const message = handleFailure(error, '无法加载账号列表。');
      if (message) setLoadError(message);
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [api, query, statusFilter, page, refreshKey, handleFailure]);

  function refresh() { setRefreshKey(value => value + 1); }

  async function createAccount(event: React.FormEvent) {
    event.preventDefault();
    setCreateError('');
    setNotice('');
    const cleanUsername = username.trim();
    const cleanDisplayName = displayName.trim();
    if (!cleanUsername) { setCreateError('请输入登录名。'); return; }
    if (!cleanDisplayName) { setCreateError('请输入显示名称。'); return; }
    setBusy(true);
    try {
      const created = await api.createUser({ username: cleanUsername, display_name: cleanDisplayName, is_system_admin: makeAdmin });
      setOneTime(created);
      setCopyNotice('');
      setUsername(''); setDisplayName(''); setMakeAdmin(false); setShowCreate(false);
      setNotice(`账号 ${created.username} 已创建。`);
      setQueryInput(''); setQuery(''); setStatusFilter('all'); setPage(1);
      refresh();
    } catch (error) {
      const message = handleFailure(error, '创建账号失败。');
      if (message) setCreateError(message);
    } finally { setBusy(false); }
  }

  async function confirmAction() {
    if (!pending) return;
    setActionError('');
    setNotice('');
    setBusy(true);
    try {
      const { kind, user } = pending;
      if (kind === 'reset') {
        const result = await api.resetPassword(user.id);
        setOneTime(result);
        setCopyNotice('');
        setNotice(`已重置 ${user.display_name} 的密码。`);
      } else if (kind === 'unlock') {
        await api.unlockUser(user.id);
        setNotice(`已解除 ${user.display_name} 的登录限制。`);
      } else if (kind === 'enable') {
        await api.setActive(user.id, true);
        setNotice(`已启用账号 ${user.display_name}，原项目成员关系已恢复。`);
      } else {
        await api.setAdmin(user.id, kind === 'promote');
        setNotice(`已${kind === 'promote' ? '设为系统管理员' : '取消系统管理员'}：${user.display_name}。`);
      }
      setPending(null);
      refresh();
    } catch (error) {
      const message = handleFailure(error, '账号操作失败。');
      if (message) setActionError(message);
      setPending(null);
    } finally { setBusy(false); }
  }

  async function copyPassword() {
    if (!oneTime) return;
    try {
      if (!navigator.clipboard?.writeText) throw new Error('clipboard unavailable');
      await navigator.clipboard.writeText(oneTime.temporary_password);
      setCopyNotice('临时密码已复制，请立即交给员工并提醒其首次登录后修改。');
    } catch {
      setCopyNotice('无法自动复制，请手动选择并复制临时密码。');
    }
  }

  const pendingCopy = pending ? (() => {
    const { kind, user } = pending;
    if (kind === 'disable') return `停用后，${user.display_name} 将立即退出所有设备且无法登录。其负责的待处理和处理中任务会回到未分派待处理，待验收任务会交给其他有效项目成员并保持待验收；若其为最后一名有效项目管理员，服务器会拒绝停用。原有历史记录会保留，重新启用后恢复项目成员关系，但已转出的任务不会自动转回。`;
    if (kind === 'enable') return `启用后，${user.display_name} 可使用原密码登录，并恢复原有的项目成员关系；此前已处理或转出的任务不会自动转回。`;
    if (kind === 'reset') return '原密码将立即失效，所有设备上的登录会话会被撤销。系统会生成一条只显示一次的临时密码。';
    if (kind === 'unlock') return `解除后，${user.display_name} 可以立即重新尝试登录。`;
    if (kind === 'promote') return `${user.display_name} 将获得全部系统管理权限，包括账号管理。`;
    return `${user.display_name} 将失去系统管理权限。若其为最后一名有效系统管理员，服务器会拒绝此操作。`;
  })() : '';

  const totalPages = Math.max(1, Math.ceil(total / pageSize));
  const hasFilter = query !== '' || statusFilter !== 'all';

  return <div className="accounts-page account-console">
    <header className="account-console-heading account-console-tools">
      <h3>账号管理</h3>
      <AccountImport api={api} onImported={() => { setQueryInput(''); setQuery(''); setStatusFilter('all'); setPage(1); refresh(); }} onSessionExpired={onSessionExpired} onAccessDenied={onAccessDenied} />
      <button type="button" className="secondary account-audit-toggle" aria-expanded={showAudit} aria-controls="account-audit-region" onClick={() => setShowAudit(value => !value)}><ScrollText size={15} aria-hidden="true" />{showAudit ? '收起审计日志' : '查看审计日志'}</button>
      <button type="button" className="account-create-button" onClick={() => { setShowCreate(value => !value); setCreateError(''); }} disabled={busy}><UserPlus size={15} aria-hidden="true" />{showCreate ? '收起' : '创建账号'}</button>
    </header>
    {showAudit && <div id="account-audit-region" className="account-audit-region"><AdminAudit api={api} onSessionExpired={onSessionExpired} onAccessDenied={onAccessDenied} /></div>}

    {oneTime && <section className="one-time-panel account-secret-panel" aria-label="临时密码" aria-live="polite">
      <div className="account-secret-content"><span className="account-secret-icon" aria-hidden="true"><KeyRound size={19} /></span><div><p className="eyebrow">仅显示一次</p><h4>{oneTime.display_name}（{oneTime.username}）的临时密码</h4>
        <code className="password-value" aria-label="临时密码值">{oneTime.temporary_password}</code>
        <p className="hint">请立即保存并交给员工。服务器不会再次显示该密码；首次登录后必须修改。关闭或重置后将无法查看。</p>
        {copyNotice && <p className="notice" role="status">{copyNotice}</p>}
      </div></div>
      <div className="one-time-actions"><button type="button" onClick={copyPassword}><Copy size={14} aria-hidden="true" />复制临时密码</button><button type="button" className="secondary" onClick={() => { setOneTime(null); setCopyNotice(''); }}>我已保存</button></div>
    </section>}

    {showCreate && <section className="panel create-panel account-create-card">
      <div className="panel-heading"><div><p className="eyebrow">新成员</p><h4>创建账号</h4></div></div>
      <form className="inline-form" onSubmit={createAccount}>
        <label>登录名<input required value={username} maxLength={64} autoComplete="off" placeholder="例如 zhang.san" onChange={event => setUsername(event.target.value)} /></label>
        <label>显示名称<input required value={displayName} maxLength={100} autoComplete="off" placeholder="例如 张三" onChange={event => setDisplayName(event.target.value)} /></label>
        <label className="checkbox create-admin"><input type="checkbox" checked={makeAdmin} onChange={event => setMakeAdmin(event.target.checked)} />同时设为系统管理员</label>
        <div className="form-actions"><button disabled={busy}><UserPlus size={14} aria-hidden="true" />{busy ? '正在创建…' : '创建账号'}</button></div>
      </form>
      <p className="hint">创建后系统会生成一条临时密码，仅显示一次；员工首次登录时必须修改密码。</p>
      {createError && <p className="error" role="alert">{createError}</p>}
    </section>}

    {notice && <p className="notice" role="status">{notice}</p>}
    {actionError && <p className="error" role="alert">{actionError}</p>}

    <section className="panel accounts-list account-directory" aria-label="账号列表">
      <div className="list-toolbar">
        <div className="account-list-count"><UsersRound size={16} aria-hidden="true" />共 <strong>{total}</strong> 个账号</div>
        <div className="list-controls">
          <label className="filter-label"><span className="visually-hidden">按账号状态筛选</span><select value={statusFilter} onChange={event => { setStatusFilter(event.target.value as 'all' | 'active' | 'disabled'); setPage(1); }}><option value="all">全部状态</option><option value="active">已启用</option><option value="disabled">已停用</option></select></label>
          <label className="search-label"><Search size={15} aria-hidden="true" /><span className="visually-hidden">搜索账号</span><input type="search" value={queryInput} placeholder="搜索登录名或显示名称" onChange={event => setQueryInput(event.target.value)} /></label>
        </div>
      </div>
      {loading && users.length === 0 ? <div className="empty">正在加载账号列表…</div>
        : loadError ? <div className="empty error-block"><p className="error" role="alert">{loadError}</p><button type="button" className="secondary" onClick={refresh}>重新加载</button></div>
        : users.length === 0 ? <div className="empty">{hasFilter ? '没有匹配的账号，请调整搜索词或状态筛选。' : '还没有员工账号，点击“创建账号”添加第一位员工。'}</div>
        : <div className={`table-scroll${loading ? ' is-refreshing' : ''}`} aria-busy={loading}><table className="accounts-table">
            <thead><tr><th>员工</th><th>角色</th><th>状态</th><th>密码</th><th>操作</th></tr></thead>
            <tbody>{users.map(user => {
              const self = user.id === currentUserId;
              const admin = isSystemAdmin(user);
              const expiry = dateTimeText(user.temporary_password_expires_at);
              const locked = dateTimeText(user.locked_until);
              return <tr key={user.id}>
                <td><div className="user-cell"><span className={`avatar${user.active ? '' : ' avatar-muted'}`}>{user.display_name.slice(0, 1).toUpperCase() || '?'}</span><div><strong>{user.display_name}{self && <span className="self-tag">当前账号</span>}</strong><small>@{user.username}</small></div></div></td>
                <td><span className={`badge${admin ? ' badge-admin' : ''}`}>{admin ? '系统管理员' : '成员'}</span></td>
                <td><span className={`status-dot${user.active ? ' status-active' : ''}`} />{user.active ? '已启用' : '已停用'}{locked && <small className="lock-note">登录受限至 {locked}</small>}</td>
                <td>{user.must_change_password ? <><span className="badge badge-warning">待改密</span>{expiry && <small className="expiry">有效至 {expiry}</small>}</> : <span className="muted">已设置</span>}</td>
                <td>{self ? <span className="muted self-note">请前往“账号设置”修改个人资料和密码</span> : <div className="row-actions">
                  {locked && <button type="button" className="link-button" disabled={busy} aria-label={`解除登录限制：${user.display_name}`} onClick={() => { setActionError(''); setPending({ kind: 'unlock', user }); }}>解除限制</button>}
                  <button type="button" className="link-button" disabled={busy} aria-label={`重置密码：${user.display_name}`} onClick={() => { setActionError(''); setPending({ kind: 'reset', user }); }}>重置密码</button>
                  <button type="button" className="link-button" disabled={busy} aria-label={`${user.active ? '停用' : '启用'}账号：${user.display_name}`} onClick={() => { setActionError(''); setPending(user.active ? { kind: 'disable', user } : { kind: 'enable', user }); }}>{user.active ? '停用' : '启用'}</button>
                  <button type="button" className="link-button" disabled={busy} aria-label={`${admin ? '取消管理员' : '设为管理员'}：${user.display_name}`} onClick={() => { setActionError(''); setPending({ kind: admin ? 'demote' : 'promote', user }); }}>{admin ? '取消管理员' : '设为管理员'}</button>
                </div>}</td>
              </tr>;
            })}</tbody>
          </table></div>}
      {total > 0 && <div className="pagination"><span>第 {page} / {totalPages} 页，共 {total} 个账号</span><div><button type="button" className="secondary compact" disabled={page <= 1 || loading} onClick={() => setPage(value => Math.max(1, value - 1))}>上一页</button><button type="button" className="secondary compact" disabled={page >= totalPages || loading} onClick={() => setPage(value => Math.min(totalPages, value + 1))}>下一页</button></div></div>}
    </section>

    {pending?.kind === 'disable' && <AccountDisableDialog
      api={api}
      user={pending.user}
      onClose={() => setPending(null)}
      onDisabled={message => { setPending(null); setNotice(message); refresh(); }}
      onSessionExpired={onSessionExpired}
      onAccessDenied={onAccessDenied}
    />}
    {pending && pending.kind !== 'disable' && <div className="dialog-backdrop"><div className="confirm-dialog" role="dialog" aria-modal="true" aria-labelledby="confirm-title">
      <p className="eyebrow">请确认</p><h4 id="confirm-title">{actionLabels[pending.kind].title}：{pending.user.display_name}</h4>
      <p className="hint">{pendingCopy}</p>
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={() => setPending(null)}>取消</button><button type="button" disabled={busy} onClick={() => void confirmAction()}>{busy ? '正在处理…' : actionLabels[pending.kind].confirm}</button></div>
    </div></div>}
  </div>;
}








