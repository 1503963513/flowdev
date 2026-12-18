import React, { useEffect, useState } from 'react';
import { ApiError, ManagedUser } from './api';

type Props = {
  search: (query: string) => Promise<ManagedUser[]>;
  selectedIds: string[];
  onPick: (user: ManagedUser) => void;
  onSessionExpired: () => void;
  label?: string;
  placeholder?: string;
};

export default function ProjectUserPicker({ search, selectedIds, onPick, onSessionExpired, label = '搜索已有账号', placeholder = '输入显示名称或登录名' }: Props) {
  const [query, setQuery] = useState('');
  const [results, setResults] = useState<ManagedUser[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [started, setStarted] = useState(false);

  useEffect(() => {
    let active = true;
    const timer = window.setTimeout(() => {
      setLoading(true);
      setStarted(true);
      search(query.trim()).then(items => {
        if (!active) return;
        setResults(items);
        setError('');
      }).catch(failure => {
        if (!active) return;
        if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
        setResults([]);
        setError(failure instanceof Error ? failure.message : '无法搜索账号，请重试。');
      }).finally(() => { if (active) setLoading(false); });
    }, query ? 260 : 0);
    return () => { active = false; window.clearTimeout(timer); };
  }, [query, search, onSessionExpired]);

  const available = results.filter(user => user.active && !selectedIds.includes(user.id));
  return <div className="user-picker">
    <label>{label}<input type="search" value={query} placeholder={placeholder} onChange={event => setQuery(event.target.value)} /></label>
    {error && <p className="error" role="alert">{error}</p>}
    {!error && <div className="user-results" aria-live="polite">
      {loading && results.length === 0 ? <p className="hint">正在查找账号…</p>
        : started && available.length === 0 ? <p className="hint">{query ? '没有匹配的可添加账号。' : '没有可添加的启用账号。'}</p>
        : available.slice(0, 20).map(user => <button key={user.id} type="button" className="user-result" onClick={() => onPick(user)}>
          <span className="avatar avatar-small">{user.display_name.slice(0, 1).toUpperCase() || '?'}</span>
          <span><strong>{user.display_name}</strong><small>@{user.username}{user.role === 'system_admin' || user.is_system_admin ? ' · 系统管理员' : ''}</small></span>
          <span className="pick-label">添加</span>
        </button>)}
    </div>}
  </div>;
}