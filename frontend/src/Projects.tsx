import React, { useCallback, useEffect, useState } from 'react';
import { FolderKanban, X } from 'lucide-react';
import { ApiError, CreateProjectInput, ManagedUser, Project, ProjectPage, ProjectsApi, TasksApi } from './api';
import ProjectDetailView from './ProjectDetail';
import ProjectUserPicker from './ProjectUserPicker';

type Props = {
  api: ProjectsApi;
  tasksApi?: TasksApi;
  currentUserId: string;
  isSystemAdmin: boolean;
  onSessionExpired: () => void;
  openProjectId?: string | null;
  onOpenProjectHandled?: () => void;
};

const pageSize = 12;

export function formatDateTime(value?: string | null): string {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleString('zh-CN', { year: 'numeric', month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

export function roleLabel(role?: string): string {
  return role === 'project_admin' ? '项目管理员' : '成员';
}

function projectErrorMessage(error: unknown, fallback: string): string {
  if (error instanceof ApiError) {
    if (error.status === 403) return '只有项目管理员或系统管理员可以执行此操作，或你的权限已发生变化。';
    if (error.status === 404) return '项目不存在，或你已无权访问该项目。';
    if (error.status === 409) return error.message || '项目状态已发生变化，请刷新后重试。';
    return error.message;
  }
  return error instanceof Error ? error.message : fallback;
}

function CreateProjectDialog({ api, onClose, onCreated, onSessionExpired }: {
  api: ProjectsApi;
  onClose: () => void;
  onCreated: (project: Project) => void;
  onSessionExpired: () => void;
}) {
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [admins, setAdmins] = useState<ManagedUser[]>([]);
  const [members, setMembers] = useState<ManagedUser[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  function addUnique(list: ManagedUser[], user: ManagedUser): ManagedUser[] {
    return list.some(item => item.id === user.id) ? list : [...list, user];
  }

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    setError('');
    const cleanName = name.trim();
    if (!cleanName) { setError('请输入项目名称。'); return; }
    if ([...cleanName].length > 120) { setError('项目名称不能超过 120 个字符。'); return; }
    if ([...description.trim()].length > 5000) { setError('项目描述不能超过 5000 个字符。'); return; }
    if (admins.length === 0) { setError('请至少指定一名项目管理员。'); return; }
    const selectedAdminIds = new Set(admins.map(item => item.id));
    const input: CreateProjectInput = {
      name: cleanName,
      description: description.trim(),
      admin_ids: admins.map(item => item.id),
      member_ids: members.filter(item => !selectedAdminIds.has(item.id)).map(item => item.id),
    };
    setBusy(true);
    try {
      const created = await api.createProject(input);
      onCreated(created);
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setError(projectErrorMessage(failure, '创建项目失败。'));
    } finally { setBusy(false); }
  }

  const selectedIds = [...admins, ...members].map(item => item.id);
  return <div className="dialog-backdrop"><div className="confirm-dialog project-dialog" role="dialog" aria-modal="true" aria-labelledby="create-project-title">
    <p className="eyebrow">新建项目</p><h4 id="create-project-title">创建项目</h4>
    <p className="hint">项目创建后，项目管理员可继续添加成员和代码仓库。</p>
    <form className="compact-form" onSubmit={submit}>
      <label>项目名称<input required autoFocus maxLength={120} value={name} onChange={event => setName(event.target.value)} placeholder="例如 客户端研发" /></label>
      <label>项目描述（可选）<textarea rows={3} maxLength={5000} value={description} onChange={event => setDescription(event.target.value)} placeholder="说明项目目标和协作范围" /></label>
      <div className="picker-section">
        <div className="picker-heading"><strong>项目管理员 <span className="required-mark">*</span></strong><small>至少一名有效账号</small></div>
        {admins.length > 0 && <div className="selected-chips">{admins.map(admin => <span className="selected-chip" key={admin.id}>{admin.display_name}<button type="button" aria-label={`移除管理员：${admin.display_name}`} disabled={busy} onClick={() => setAdmins(current => current.filter(item => item.id !== admin.id))}><X size={12} aria-hidden="true" /></button></span>)}</div>}
        <ProjectUserPicker search={api.searchUsers} selectedIds={selectedIds} label="搜索并添加项目管理员" onSessionExpired={onSessionExpired} onPick={user => setAdmins(current => addUnique(current, user))} />
      </div>
      <div className="picker-section secondary-picker">
        <div className="picker-heading"><strong>其他成员（可选）</strong><small>之后也可继续添加</small></div>
        {members.length > 0 && <div className="selected-chips">{members.map(member => <span className="selected-chip" key={member.id}>{member.display_name}<button type="button" aria-label={`移除成员：${member.display_name}`} disabled={busy} onClick={() => setMembers(current => current.filter(item => item.id !== member.id))}><X size={12} aria-hidden="true" /></button></span>)}</div>}
        <ProjectUserPicker search={api.searchUsers} selectedIds={selectedIds} label="搜索并添加项目成员" onSessionExpired={onSessionExpired} onPick={user => setMembers(current => addUnique(current, user))} />
      </div>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" disabled={busy}>{busy ? '正在创建…' : '创建项目'}</button></div>
    </form>
  </div></div>;
}

export default function Projects({ api, tasksApi, currentUserId, isSystemAdmin, onSessionExpired, openProjectId = null, onOpenProjectHandled }: Props) {
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [projects, setProjects] = useState<Project[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [queryInput, setQueryInput] = useState('');
  const [query, setQuery] = useState('');
  const [refreshKey, setRefreshKey] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [showCreate, setShowCreate] = useState(false);
  const [notice, setNotice] = useState('');

  useEffect(() => {
    if (!openProjectId) return;
    setSelectedId(openProjectId);
    onOpenProjectHandled?.();
  }, [openProjectId, onOpenProjectHandled]);

  const handleFailure = useCallback((failure: unknown, fallback: string) => {
    if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return ''; }
    return projectErrorMessage(failure, fallback);
  }, [onSessionExpired]);

  useEffect(() => {
    const next = queryInput.trim();
    if (next === query) return;
    const timer = window.setTimeout(() => { setQuery(next); setPage(1); }, 280);
    return () => window.clearTimeout(timer);
  }, [queryInput, query]);

  useEffect(() => {
    if (selectedId) return;
    let active = true;
    setLoading(true);
    api.listProjects({ query, page, pageSize }).then((result: ProjectPage) => {
      if (!active) return;
      setProjects(result.items);
      setTotal(result.total);
      setError('');
    }).catch(failure => {
      if (!active) return;
      const message = handleFailure(failure, '无法加载项目列表。');
      if (message) setError(message);
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [api, query, page, refreshKey, selectedId, handleFailure]);

  const totalPages = Math.max(1, Math.ceil(total / pageSize));

  if (selectedId) {
    return <ProjectDetailView api={api} tasksApi={tasksApi} projectId={selectedId} currentUserId={currentUserId} isSystemAdmin={isSystemAdmin} onBack={() => { setNotice(''); setRefreshKey(value => value + 1); setSelectedId(null); }} onSessionExpired={onSessionExpired} />;
  }

  return <div className="projects-page">
    <div className="page-heading">
      <div><p className="eyebrow">项目空间</p><h3>项目</h3><p className="hint">{isSystemAdmin ? '查看全部项目，或创建新项目并指定项目管理员。' : '查看你参与的项目、成员与代码仓库。'}</p></div>
      {isSystemAdmin && <button type="button" onClick={() => { setNotice(''); setShowCreate(true); }}>创建项目</button>}
    </div>
    {notice && <p className="notice" role="status">{notice}</p>}
    {error && <div className="inline-error"><p className="error" role="alert">{error}</p><button type="button" className="secondary compact" onClick={() => { setError(''); setRefreshKey(value => value + 1); }}>重新加载</button></div>}
    <section className="panel projects-panel">
      <div className="list-toolbar">
        <div>共 <strong>{total}</strong> 个项目</div>
        <div className="list-controls"><label className="search-label"><span className="visually-hidden">搜索项目</span><input type="search" value={queryInput} placeholder="搜索项目名称或描述" onChange={event => setQueryInput(event.target.value)} /></label></div>
      </div>
      {loading && projects.length === 0 ? <div className="empty">正在加载项目列表…</div>
        : !loading && !error && projects.length === 0 ? <div className="empty project-empty">{query ? '没有匹配的项目，请调整搜索词。' : isSystemAdmin ? '还没有项目。点击“创建项目”开始组织团队协作。' : '你还没有加入任何项目。请联系系统管理员或项目管理员添加你。'}</div>
        : <div className={`project-grid${loading ? ' is-refreshing' : ''}`} aria-busy={loading}>
          {projects.map(project => <article key={project.id} className="project-card">
            <div className="project-card-top"><span className="project-icon" aria-hidden="true"><FolderKanban size={17} strokeWidth={1.9} /></span><div className="project-badges">
              {project.archived && <span className="badge badge-warning">已归档</span>}
              {project.is_project_admin ? <span className="badge badge-admin">项目管理员</span> : project.can_manage ? <span className="badge badge-admin">系统管理</span> : <span className="badge">成员</span>}
            </div></div>
            <h4>{project.name}</h4>
            <p className="project-description">{project.description || '暂无项目描述。'}</p>
            <div className="project-stats">
              <span><strong>{project.member_count}</strong> 名成员</span><span><strong>{project.repository_count}</strong> 个仓库</span><span><strong>{project.unfinished_task_count}</strong> 项未完成</span>
            </div>
            <div className="project-card-footer"><small>更新于 {formatDateTime(project.updated_at)}</small><button type="button" className="secondary compact" aria-label={`查看项目：${project.name}`} onClick={() => setSelectedId(project.id)}>查看项目</button></div>
          </article>)}
        </div>}
      {total > 0 && <div className="pagination"><span>第 {page} / {totalPages} 页，共 {total} 个项目</span><div><button type="button" className="secondary compact" disabled={page <= 1 || loading} onClick={() => setPage(value => Math.max(1, value - 1))}>上一页</button><button type="button" className="secondary compact" disabled={page >= totalPages || loading} onClick={() => setPage(value => Math.min(totalPages, value + 1))}>下一页</button></div></div>}
    </section>
    {showCreate && <CreateProjectDialog api={api} onSessionExpired={onSessionExpired} onClose={() => setShowCreate(false)} onCreated={project => { setShowCreate(false); setNotice(`项目“${project.name}”已创建。`); setRefreshKey(value => value + 1); setSelectedId(project.id); }} />}
  </div>;
}