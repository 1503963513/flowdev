import React, { useCallback, useEffect, useState } from 'react';
import { ApiError } from './api';
import './AdminAudit.css';

export type AuditEntry = {
  id: string;
  actor_id?: string;
  actor_username: string;
  actor_display_name: string;
  target_user_id?: string | null;
  target_username?: string | null;
  target_display_name?: string | null;
  action: string;
  details?: Record<string, unknown> | null;
  created_at: string;
};

export type AuditPage = {
  items: AuditEntry[];
  total: number;
  page: number;
  page_size: number;
};

export type ListAuditParams = {
  action?: string;
  page?: number;
  pageSize?: number;
};

export type AuditApi = {
  listAudit: (params?: ListAuditParams) => Promise<AuditPage>;
};

type Props = {
  api: AuditApi;
  onSessionExpired: () => void;
  onAccessDenied: () => void;
};

const pageSize = 50;

const actionLabels: Record<string, string> = {
  'user.create': '创建账号',
  'user.reset_password': '重置密码',
  'user.disable': '停用账号',
  'user.enable': '启用账号',
  'user.set_role': '调整管理员权限',
  'user.unlock': '解除登录限制',
};

function actionLabel(action: string): string {
  return actionLabels[action] ?? action;
}

function positiveNumber(value: number, fallback: number): number {
  return Number.isFinite(value) && value > 0 ? Math.floor(value) : fallback;
}

function dateTimeText(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '时间未知';
  return date.toLocaleString('zh-CN', {
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit',
  });
}

function actorText(entry: AuditEntry): string {
  return entry.actor_display_name?.trim() || entry.actor_username?.trim() || '未知操作者';
}

function targetText(entry: AuditEntry): string {
  const name = entry.target_display_name?.trim();
  const username = entry.target_username?.trim();
  if (name && username) return `${name}（@${username}）`;
  return name || (username ? `@${username}` : '无指定对象');
}

// Only expose known, human-readable facts from the audit payload. Never render arbitrary payload fields.
function detailText(entry: AuditEntry): string {
  switch (entry.action) {
    case 'user.create':
      return entry.details?.is_system_admin === true ? '创建了系统管理员账号。' : '创建了普通成员账号。';
    case 'user.reset_password':
      return '生成了一次性临时密码，原有密码和全部登录会话已失效。';
    case 'user.disable':
      return '停用了账号并撤销其登录会话，未完成任务按停用安排处理。';
    case 'user.enable':
      return '重新启用了账号。';
    case 'user.set_role':
      return entry.details?.is_system_admin === true ? '授予了系统管理员权限。' : '取消了系统管理员权限。';
    case 'user.unlock':
      return '解除了暂时性的登录限制。';
    default:
      return '已记录一次账号管理操作。';
  }
}

function parseAuditPage(value: AuditPage, requestedPage: number, requestedSize: number): AuditPage {
  const items = Array.isArray(value?.items) ? value.items : [];
  return {
    items,
    total: typeof value?.total === 'number' && value.total >= 0 ? value.total : items.length,
    page: positiveNumber(value?.page, requestedPage),
    page_size: positiveNumber(value?.page_size, requestedSize),
  };
}

export default function AdminAudit({ api, onSessionExpired, onAccessDenied }: Props) {
  const [action, setAction] = useState('');
  const [page, setPage] = useState(1);
  const [refreshKey, setRefreshKey] = useState(0);
  const [result, setResult] = useState<AuditPage | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  const handleFailure = useCallback((reason: unknown) => {
    if (reason instanceof ApiError && reason.status === 401) { onSessionExpired(); return ''; }
    if (reason instanceof ApiError && reason.status === 403) { onAccessDenied(); return ''; }
    return reason instanceof Error ? reason.message : '无法加载审计日志。';
  }, [onSessionExpired, onAccessDenied]);

  useEffect(() => {
    let active = true;
    setLoading(true);
    setError('');
    api.listAudit({ action: action || undefined, page, pageSize }).then(value => {
      if (!active) return;
      setResult(parseAuditPage(value, page, pageSize));
    }).catch(reason => {
      if (!active) return;
      const message = handleFailure(reason);
      if (message) setError(message);
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [api, action, page, refreshKey, handleFailure]);

  const items = result?.items ?? [];
  const total = result?.total ?? 0;
  const totalPages = Math.max(1, Math.ceil(total / pageSize));

  return <div className="accounts-page audit-page">
    <div className="page-heading">
      <div><p className="eyebrow">系统管理</p><h3>审计日志</h3><p className="hint">查看账号创建、重置密码、启停、角色调整及解除登录限制等管理操作。仅系统管理员可查看。</p></div>
    </div>

    <section className="panel accounts-list audit-list" aria-label="管理员操作记录">
      <div className="list-toolbar">
        <div>共 <strong>{total}</strong> 条记录</div>
        <div className="list-controls">
          <label className="filter-label audit-filter"><span className="visually-hidden">按操作类型筛选</span><select aria-label="按操作类型筛选" value={action} onChange={event => { setAction(event.target.value); setPage(1); }}><option value="">全部操作</option>{Object.entries(actionLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></label>
        </div>
      </div>
      {loading && items.length === 0 ? <div className="empty" role="status">正在加载审计日志…</div>
        : error ? <div className="empty error-block"><p className="error" role="alert">{error}</p><button type="button" className="secondary" onClick={() => setRefreshKey(value => value + 1)}>重新加载</button></div>
        : items.length === 0 ? <div className="empty">{action ? '该操作类型暂无记录。' : '还没有账号管理操作记录。'}</div>
        : <div className={`table-scroll${loading ? ' is-refreshing' : ''}`} aria-busy={loading}><table className="accounts-table audit-table">
            <thead><tr><th>时间</th><th>操作者</th><th>操作</th><th>对象</th><th>说明</th></tr></thead>
            <tbody>{items.map(entry => <tr key={entry.id}>
              <td className="audit-time"><time dateTime={entry.created_at || undefined}>{dateTimeText(entry.created_at)}</time></td>
              <td><div className="audit-actor"><strong>{actorText(entry)}</strong>{entry.actor_username && <small>@{entry.actor_username}</small>}</div></td>
              <td><span className="badge audit-action">{actionLabel(entry.action)}</span></td>
              <td>{targetText(entry)}</td>
              <td>{detailText(entry)}</td>
            </tr>)}</tbody>
          </table></div>}
      {total > 0 && <div className="pagination"><span>第 {page} / {totalPages} 页，共 {total} 条记录</span><div><button type="button" className="secondary compact" disabled={page <= 1 || loading} onClick={() => setPage(value => Math.max(1, value - 1))}>上一页</button><button type="button" className="secondary compact" disabled={page >= totalPages || loading} onClick={() => setPage(value => Math.min(totalPages, value + 1))}>下一页</button></div></div>}
    </section>
  </div>;
}
