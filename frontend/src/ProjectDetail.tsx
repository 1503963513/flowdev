import React, { useCallback, useEffect, useRef, useState } from 'react';
import { isTauri } from '@tauri-apps/api/core';
import { openUrl } from '@tauri-apps/plugin-opener';
import { Archive, ArchiveRestore, ArrowLeft, Ellipsis, ExternalLink, GitBranch, ListChecks, Shapes, SquarePen, Tags, Users, X } from 'lucide-react';
import { ApiError, ManagedUser, ProjectActivity, ProjectDetail, ProjectMember, ProjectRepository, ProjectRepositoryInput, ProjectsApi, TasksApi } from './api';
import ProjectTasks from './ProjectTasks';
import ProjectCategoriesPanel from './ProjectCategories';
import ProjectLabelsPanel from './ProjectLabels';
import ProjectChecklistTemplates from './ProjectChecklistTemplates';
import ProjectUserPicker from './ProjectUserPicker';

type Props = {
  api: ProjectsApi;
  tasksApi?: TasksApi;
  projectId: string;
  currentUserId: string;
  isSystemAdmin: boolean;
  onBack: () => void;
  onSessionExpired: () => void;
};

type PendingConfirm =
  | { kind: 'remove-member'; member: ProjectMember }
  | { kind: 'demote-member'; member: ProjectMember }
  | { kind: 'archive-project' }
  | { kind: 'delete-repository'; repository: ProjectRepository };

function errorText(failure: unknown, fallback: string): string {
  if (failure instanceof ApiError) {
    if (failure.status === 403) return '只有项目管理员或系统管理员可以执行此操作，或你的权限已发生变化。';
    if (failure.status === 404) return '目标不存在，或你已无权访问该项目。';
    return failure.message;
  }
  return failure instanceof Error ? failure.message : fallback;
}

function formatDateTime(value?: string | null): string {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleString('zh-CN', { year: 'numeric', month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

function roleText(role?: string): string {
  return role === 'project_admin' ? '项目管理员' : '普通成员';
}

function safeWebUrl(value: string): string | null {
  try {
    const parsed = new URL(value);
    if ((parsed.protocol === 'http:' || parsed.protocol === 'https:') && parsed.hostname && !parsed.username && !parsed.password) return parsed.href;
  } catch { /* invalid URL */ }
  return null;
}

function activityDescription(entry: ProjectActivity): string {
  const details = entry.details || {};
  const targetName = typeof details.display_name === 'string' && details.display_name
    ? details.display_name
    : typeof details.username === 'string' ? details.username : '成员';
  const repositoryName = typeof details.name === 'string' && details.name ? details.name : '仓库';
  const changes = details.changes && typeof details.changes === 'object' && !Array.isArray(details.changes) ? details.changes as Record<string, unknown> : {};
  const nameChange = changes.name && typeof changes.name === 'object' && !Array.isArray(changes.name) ? changes.name as Record<string, unknown> : {};
  const itemNaming = (fallback: string) => {
    const currentName = typeof nameChange.to === 'string' && nameChange.to ? nameChange.to : typeof details.name === 'string' && details.name ? details.name : fallback;
    const previousName = typeof details.name === 'string' && details.name ? details.name : typeof nameChange.from === 'string' ? nameChange.from : '';
    return { currentName, previousName };
  };
  const categoryNaming = itemNaming('分类');
  const categoryName = categoryNaming.currentName;
  const categoryPreviousName = categoryNaming.previousName;
  const labelNaming = itemNaming('标签');
  const labelName = labelNaming.currentName;
  const labelPreviousName = labelNaming.previousName;
  switch (entry.action) {
    case 'project.created': return '创建了项目';
    case 'project.updated': return '修改了项目资料';
    case 'project.member_added': return `添加成员 ${targetName} 为${roleText(typeof details.project_role === 'string' ? details.project_role : undefined)}`;
    case 'project.member_role_changed': return `将 ${targetName} 从${roleText(typeof details.from === 'string' ? details.from : undefined)}调整为${roleText(typeof details.to === 'string' ? details.to : undefined)}`;
    case 'project.member_removed': return `移除了成员 ${targetName}`;
    case 'project.archived': return '归档了项目';
    case 'project.restored': return '恢复了项目';
    case 'project.repository_added': return `添加了仓库 ${repositoryName}`;
    case 'project.repository_updated': return `修改了仓库 ${repositoryName} 的信息`;
    case 'project.repository_removed': return `移除了仓库 ${repositoryName}`;
    case 'project.category_added': return `添加了分类 ${categoryName}`;
    case 'project.category_updated': return `将分类 ${categoryPreviousName || '未命名'} 重命名为 ${categoryName}`;
    case 'project.category_removed': return `删除了分类 ${categoryPreviousName || categoryName}`;
    case 'project.label_added': return `添加了标签 ${labelName}`;
    case 'project.label_updated': return `将标签 ${labelPreviousName || '未命名'} 重命名为 ${labelName}`;
    case 'project.label_removed': return `删除了标签 ${labelPreviousName || labelName}`;
    default: return '更新了项目资料';
  }
}

function RepositoryDialog({ api, projectId, repository, onClose, onSaved, onSessionExpired }: {
  api: ProjectsApi;
  projectId: string;
  repository?: ProjectRepository;
  onClose: () => void;
  onSaved: (message: string) => void;
  onSessionExpired: () => void;
}) {
  const [name, setName] = useState(repository?.name ?? '');
  const [url, setUrl] = useState(repository?.url ?? '');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    setError('');
    const cleanName = name.trim();
    const cleanUrl = url.trim();
    if (!cleanName) { setError('请输入仓库名称。'); return; }
    if ([...cleanName].length > 100) { setError('仓库名称不能超过 100 个字符。'); return; }
    if (!safeWebUrl(cleanUrl)) { setError('仓库链接必须是有效的 HTTP 或 HTTPS 地址，且不能包含账号信息。'); return; }
    setBusy(true);
    try {
      const input: ProjectRepositoryInput = { name: cleanName, url: cleanUrl };
      if (repository) await api.updateRepository(projectId, repository.id, input);
      else await api.addRepository(projectId, input);
      onSaved(repository ? '仓库信息已更新。' : '仓库已添加。');
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setError(errorText(failure, '保存仓库失败。'));
    } finally { setBusy(false); }
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog" role="dialog" aria-modal="true" aria-labelledby="repo-dialog-title">
    <p className="eyebrow">代码仓库</p><h4 id="repo-dialog-title">{repository ? '编辑仓库' : '添加仓库'}</h4>
    <form className="compact-form" onSubmit={submit}>
      <label>仓库名称<input required autoFocus maxLength={100} value={name} onChange={event => setName(event.target.value)} placeholder="例如 flowdev-backend" /></label>
      <label>仓库链接<input required type="url" maxLength={2048} value={url} onChange={event => setUrl(event.target.value)} placeholder="https://git.example.com/team/repo" /></label>
      <p className="hint">仅支持 HTTP 或 HTTPS 地址，成员可通过默认浏览器打开。</p>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" disabled={busy}>{busy ? '正在保存…' : repository ? '保存仓库' : '添加仓库'}</button></div>
    </form>
  </div></div>;
}

function AddMemberDialog({ api, projectId, existingIds, onClose, onAdded, onSessionExpired }: {
  api: ProjectsApi;
  projectId: string;
  existingIds: string[];
  onClose: () => void;
  onAdded: (message: string) => void;
  onSessionExpired: () => void;
}) {
  const [selected, setSelected] = useState<ManagedUser | null>(null);
  const [role, setRole] = useState<'member' | 'project_admin'>('member');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    setError('');
    if (!selected) { setError('请先搜索并选择要添加的成员。'); return; }
    setBusy(true);
    try {
      const member = await api.addMember(projectId, { user_id: selected.id, project_role: role });
      onAdded(`已将 ${member.display_name} 添加为${roleText(member.project_role)}。`);
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setError(errorText(failure, '添加成员失败。'));
    } finally { setBusy(false); }
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog project-dialog" role="dialog" aria-modal="true" aria-labelledby="member-dialog-title">
    <p className="eyebrow">项目成员</p><h4 id="member-dialog-title">添加成员</h4>
    <p className="hint">搜索公司内已有账号加入项目，无需发送邀请。</p>
    <form className="compact-form" onSubmit={submit}>
      {selected ? <div className="picked-user"><span className="avatar avatar-small">{selected.display_name.slice(0, 1).toUpperCase() || '?'}</span><div><strong>{selected.display_name}</strong><small>@{selected.username}</small></div><button type="button" className="link-button" disabled={busy} onClick={() => { setSelected(null); setError(''); }}>重新选择</button></div>
        : <ProjectUserPicker search={query => api.searchMemberCandidates(projectId, query)} selectedIds={existingIds} label="搜索已有账号" onSessionExpired={onSessionExpired} onPick={user => { setSelected(user); setError(''); }} />}
      <label>项目角色<select value={role} disabled={busy} onChange={event => setRole(event.target.value as 'member' | 'project_admin')}><option value="member">普通成员</option><option value="project_admin">项目管理员</option></select></label>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" disabled={busy || !selected}>{busy ? '正在添加…' : '添加成员'}</button></div>
    </form>
  </div></div>;
}

export default function ProjectDetailView({ api, tasksApi, projectId, currentUserId, isSystemAdmin, onBack, onSessionExpired }: Props) {
  const [managementPanel, setManagementPanel] = useState<'repositories' | 'members' | 'categories' | 'labels' | 'templates' | null>(null);
  const drawerRef = useRef<HTMLDivElement>(null);
  const drawerTrigger = useRef<HTMLElement | null>(null);
  const [detail, setDetail] = useState<ProjectDetail | null>(null);
  const [activity, setActivity] = useState<ProjectActivity[]>([]);
  const [activityTotal, setActivityTotal] = useState(0);
  const [activityPage, setActivityPage] = useState(1);
  const [activityLoading, setActivityLoading] = useState(false);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [refreshKey, setRefreshKey] = useState(0);
  const [notice, setNotice] = useState('');
  const [taskDetailOpen, setTaskDetailOpen] = useState(false);
  const [taskView, setTaskView] = useState<'list' | 'board'>('list');
  const [actionError, setActionError] = useState('');
  const [actionBusy, setActionBusy] = useState('');
  const [editing, setEditing] = useState(false);
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [infoBusy, setInfoBusy] = useState(false);
  const [infoError, setInfoError] = useState('');
  const [repoDialog, setRepoDialog] = useState<{ repository?: ProjectRepository } | null>(null);
  const [showAddMember, setShowAddMember] = useState(false);
  const [pending, setPending] = useState<PendingConfirm | null>(null);
  const [confirmBusy, setConfirmBusy] = useState(false);
  const [confirmError, setConfirmError] = useState('');
  const nestedDialogWasOpen = useRef(false);

  const [moreOpen, setMoreOpen] = useState(false);
  const moreRef = useRef<HTMLDivElement>(null);
  const moreButton = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!moreOpen) return;
    function closeOutside(event: PointerEvent) {
      if (event.target instanceof Node && !moreRef.current?.contains(event.target)) setMoreOpen(false);
    }
    function closeOnEscape(event: KeyboardEvent) {
      if (event.key !== 'Escape') return;
      setMoreOpen(false);
      moreButton.current?.focus();
    }
    document.addEventListener('pointerdown', closeOutside);
    document.addEventListener('keydown', closeOnEscape);
    return () => {
      document.removeEventListener('pointerdown', closeOutside);
      document.removeEventListener('keydown', closeOnEscape);
    };
  }, [moreOpen]);

  const managementOpen = managementPanel !== null;
  useEffect(() => {
    if (!managementOpen) return;
    drawerRef.current?.querySelector<HTMLButtonElement>('.project-drawer-close')?.focus();
    return () => { drawerTrigger.current?.focus(); };
  }, [managementOpen]);

  useEffect(() => {
    const nestedOpen = Boolean(repoDialog || showAddMember || pending);
    if (managementPanel && nestedDialogWasOpen.current && !nestedOpen) {
      drawerRef.current?.querySelector<HTMLButtonElement>('.project-drawer-close')?.focus();
    }
    nestedDialogWasOpen.current = nestedOpen;
  }, [managementPanel, repoDialog, showAddMember, pending]);

  function openManagement(panel: 'repositories' | 'members' | 'categories' | 'labels' | 'templates') {
    drawerTrigger.current = moreOpen ? moreButton.current : document.activeElement instanceof HTMLElement ? document.activeElement : null;
    setMoreOpen(false);
    setManagementPanel(panel);
  }

  function drawerKeyDown(event: React.KeyboardEvent<HTMLDivElement>) {
    if (event.target instanceof Element && event.target.closest('.dialog-backdrop')) return;
    if (event.key === 'Escape') { event.stopPropagation(); setManagementPanel(null); return; }
    if (event.key !== 'Tab') return;
    const controls = Array.from(event.currentTarget.querySelectorAll<HTMLElement>('button:not(:disabled), a[href], input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])'));
    if (!controls.length) { event.preventDefault(); return; }
    if (event.shiftKey && document.activeElement === controls[0]) { event.preventDefault(); controls[controls.length - 1].focus(); }
    else if (!event.shiftKey && document.activeElement === controls[controls.length - 1]) { event.preventDefault(); controls[0].focus(); }
  }

  const refresh = useCallback(() => {
    setNotice('');
    setActionError('');
    setRefreshKey(value => value + 1);
  }, []);

  useEffect(() => {
    let active = true;
    if (!detail) setLoading(true); else setRefreshing(true);
    setActivityLoading(true);
    Promise.all([
      api.getProject(projectId),
      api.listActivity(projectId, { page: 1, pageSize: 20 }),
    ]).then(([nextDetail, nextActivity]) => {
      if (!active) return;
      setDetail(nextDetail);
      setActivity(nextActivity.items);
      setActivityTotal(nextActivity.total);
      setActivityPage(1);
      setLoadError('');
    }).catch(failure => {
      if (!active) return;
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setLoadError(errorText(failure, '无法加载项目详情。'));
    }).finally(() => {
      if (!active) return;
      setLoading(false);
      setRefreshing(false);
      setActivityLoading(false);
    });
    return () => { active = false; };
  }, [api, projectId, refreshKey, onSessionExpired]);

  async function loadMoreActivity() {
    setActivityLoading(true);
    try {
      const next = await api.listActivity(projectId, { page: activityPage + 1, pageSize: 20 });
      setActivity(current => {
        const known = new Set(current.map(item => item.id));
        return [...current, ...next.items.filter(item => !known.has(item.id))];
      });
      setActivityTotal(next.total);
      setActivityPage(value => value + 1);
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setActionError(errorText(failure, '无法加载更多变更记录。'));
    } finally { setActivityLoading(false); }
  }

  function beginEdit() {
    if (!detail) return;
    setName(detail.project.name);
    setDescription(detail.project.description);
    setInfoError('');
    setEditing(true);
  }

  async function saveProjectInfo(event: React.FormEvent) {
    event.preventDefault();
    if (!detail) return;
    setInfoError('');
    const cleanName = name.trim();
    const cleanDescription = description.trim();
    if (!cleanName) { setInfoError('请输入项目名称。'); return; }
    if ([...cleanName].length > 120) { setInfoError('项目名称不能超过 120 个字符。'); return; }
    if ([...cleanDescription].length > 5000) { setInfoError('项目描述不能超过 5000 个字符。'); return; }
    setInfoBusy(true);
    try {
      await api.updateProject(projectId, { name: cleanName, description: cleanDescription });
      setEditing(false);
      setNotice('项目资料已更新。');
      setRefreshKey(value => value + 1);
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setInfoError(errorText(failure, '保存项目资料失败。'));
    } finally { setInfoBusy(false); }
  }

  async function openExternal(event: React.MouseEvent<HTMLAnchorElement>, href: string) {
    if (!isTauri()) return;
    event.preventDefault();
    setNotice('');
    setActionError('');
    try { await openUrl(href); }
    catch { setActionError('无法使用系统默认浏览器打开仓库链接，请检查系统默认浏览器设置。'); }
  }
  async function promoteMember(member: ProjectMember) {
    setActionError(''); setNotice(''); setActionBusy(`role-${member.user_id}`);
    try {
      await api.updateMember(projectId, member.user_id, 'project_admin');
      setNotice(`已将 ${member.display_name} 设为项目管理员。`);
      setRefreshKey(value => value + 1);
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setActionError(errorText(failure, '调整项目角色失败。'));
    } finally { setActionBusy(''); }
  }

  async function confirmPending() {
    if (!pending) return;
    setConfirmBusy(true); setConfirmError('');
    try {
      if (pending.kind === 'remove-member') {
        await api.removeMember(projectId, pending.member.user_id);
        setNotice(`已从项目中移除 ${pending.member.display_name}，其未完成任务已按规则处理。`);
      } else if (pending.kind === 'demote-member') {
        await api.updateMember(projectId, pending.member.user_id, 'member');
        setNotice(`已将 ${pending.member.display_name} 调整为普通成员。`);
      } else if (pending.kind === 'archive-project') {
        await api.archiveProject(projectId);
        setNotice('项目已归档，内容已设为只读，截止提醒已暂停。');
      } else {
        await api.deleteRepository(projectId, pending.repository.id);
        setNotice(`已删除仓库 ${pending.repository.name}。`);
      }
      setPending(null);
      setRefreshKey(value => value + 1);
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setConfirmError(errorText(failure, '操作失败，请重试。'));
    } finally { setConfirmBusy(false); }
  }

  if (loading && !detail) return <div className="project-detail-view"><button type="button" className="link-button back-button" onClick={onBack}><ArrowLeft size={14} aria-hidden="true" />返回项目列表</button><section className="panel"><div className="empty">正在加载项目详情…</div></section></div>;

  if (loadError || !detail) return <div className="project-detail-view"><button type="button" className="link-button back-button" onClick={onBack}><ArrowLeft size={14} aria-hidden="true" />返回项目列表</button><section className="panel"><div className="empty error-block"><p className="error" role="alert">{loadError || '项目不存在，或你已无权访问该项目。'}</p><div className="form-actions"><button type="button" className="secondary" onClick={onBack}>返回项目列表</button><button type="button" onClick={refresh}>重新加载</button></div></div></section></div>;

  const { project, members, repositories } = detail;
  const canManage = project.can_manage;
  const canEditArchivedContent = canManage && !project.archived;
  const pendingTitle = pending?.kind === 'remove-member' ? '移除项目成员'
    : pending?.kind === 'demote-member' ? '取消项目管理员'
      : pending?.kind === 'archive-project' ? '归档项目'
        : pending?.kind === 'delete-repository' ? '删除仓库' : '';
  const pendingCopy = pending?.kind === 'remove-member'
    ? `确定将 ${pending.member.display_name} 移出项目吗？移除后对方将立即无法访问项目、任务、图片和消息中的项目内容。`
    : pending?.kind === 'demote-member'
      ? `确定取消 ${pending.member.display_name} 的项目管理员身份吗？每个项目至少保留一名有效项目管理员；若对方是最后一名，请先指定替代者。`
      : pending?.kind === 'archive-project'
        ? '归档后项目资料、仓库、任务和讨论全部变为只读，不能新增或修改；截止提醒会暂停。为撤销访问，归档期间仍可管理成员和管理员。'
        : pending?.kind === 'delete-repository'
          ? `确定删除仓库“${pending.repository.name}”吗？删除后成员将无法从项目打开该链接。`
          : '';
  const pendingConfirmLabel = pending?.kind === 'demote-member' ? '确认降为成员'
    : pending?.kind === 'archive-project' ? '确认归档'
      : pending?.kind === 'delete-repository' ? '确认删除' : '确认移除';

  return <div className={`project-detail-view${taskView === 'board' ? ' is-board-view' : ''}`}>
    {!taskDetailOpen && <header className="project-summary">
      <div className="project-summary-info">
        <div className="project-summary-title">
          <button type="button" className="project-summary-back" onClick={onBack} title="返回项目列表" aria-label="返回项目列表"><ArrowLeft size={16} /></button>
          <h3>{project.name}</h3>
          {project.archived && <span className="badge badge-warning">已归档</span>}
          <span className="badge">{project.is_project_admin ? '项目管理员' : '成员'}</span>
          {isSystemAdmin && !project.is_project_admin && <span className="badge">系统管理员</span>}
        </div>
        <div className="project-overview-meta">
          <div className="project-avatar-stack" aria-label={`项目成员 ${members.length} 人`}>
            {members.slice(0, 6).map((member, index) => <span key={member.user_id} className={`project-stack-avatar project-stack-color-${index % 5}`} title={member.display_name} aria-hidden="true">{member.display_name.slice(0, 1).toUpperCase() || '?'}</span>)}
            {members.length > 6 && <span className="project-stack-avatar project-stack-more" aria-hidden="true">+{members.length - 6}</span>}
          </div>
          <span>{members.length} 位成员</span><span>·</span><span>更新于 {formatDateTime(project.updated_at)}</span>
        </div>
      </div>
      <div className="project-summary-actions">
        <button type="button" className="secondary" onClick={() => openManagement('repositories')}><GitBranch size={14} />Git 仓库 <span>{repositories.length}</span></button>
        <button type="button" className="secondary" onClick={() => openManagement('members')}><Users size={14} />团队成员管理 <span>{members.length}</span></button>
        {canEditArchivedContent && !editing && <button type="button" className="secondary" onClick={beginEdit}><SquarePen size={14} />编辑项目资料</button>}
      {canManage && <button type="button" className="secondary" disabled={confirmBusy} onClick={async () => { setActionError(''); if (!project.archived) { setConfirmError(''); setPending({ kind: 'archive-project' }); return; } try { await api.restoreProject(projectId); setNotice('项目已恢复，成员权限和截止提醒已按当前设置生效。'); setRefreshKey(value => value + 1); } catch (failure) { if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; } setActionError(errorText(failure, '项目状态更新失败。')); } }}>{project.archived ? <ArchiveRestore size={14} /> : <Archive size={14} />}{project.archived ? '恢复项目' : '归档项目'}</button>}
        <div className="project-more" ref={moreRef} onBlur={event => {
          if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) setMoreOpen(false);
        }}>
          <button type="button" className="secondary project-more-trigger" ref={moreButton} aria-expanded={moreOpen} aria-label="更多项目资料" title="更多项目资料" onClick={() => setMoreOpen(open => !open)}><Ellipsis size={17} /></button>
          {moreOpen && <div className="project-more-panel">
            <strong>项目描述</strong>
            <p className="project-overview-description">{project.description || '暂无项目描述。'}</p>
            <button type="button" onClick={() => openManagement('categories')}><Shapes size={14} />任务分类</button>
            <button type="button" onClick={() => openManagement('labels')}><Tags size={14} />任务标签</button>
            <button type="button" onClick={() => openManagement('templates')}><ListChecks size={14} />清单模板</button>
          </div>}
        </div>
      </div>
    </header>}
    {project.archived && <p className="notice project-archived-notice">项目已归档，任务、资料、仓库和讨论均为只读，截止提醒已暂停；仍可管理成员和管理员。</p>}
    {notice && <p className="notice project-notice" role="status">{notice}</p>}
    {actionError && <div className="inline-error"><p className="error" role="alert">{actionError}</p><button type="button" className="secondary compact" onClick={refresh}>刷新数据</button></div>}

    {editing && !taskDetailOpen && <section className="panel project-info-panel" aria-label="项目资料">
      <form className="compact-form" onSubmit={saveProjectInfo}>
        <div className="panel-heading"><div><p className="eyebrow">项目资料</p><h4>编辑项目信息</h4></div></div>
        <label>项目名称<input required autoFocus maxLength={120} value={name} onChange={event => setName(event.target.value)} /></label>
        <label>项目描述<textarea rows={5} maxLength={5000} value={description} onChange={event => setDescription(event.target.value)} placeholder="说明项目目标和协作范围" /></label>
        {infoError && <p className="error" role="alert">{infoError}</p>}
        <div className="form-actions"><button type="button" className="secondary" disabled={infoBusy} onClick={() => { setEditing(false); setInfoError(''); }}>取消</button><button type="submit" disabled={infoBusy}>{infoBusy ? '正在保存…' : '保存项目资料'}</button></div>
      </form>
    </section>}

    {tasksApi && <ProjectTasks api={tasksApi} projectId={projectId} projectName={project.name} onBackToProjects={onBack} projectArchived={project.archived} currentUserId={currentUserId} onSessionExpired={onSessionExpired} onChanged={() => setRefreshKey(value => value + 1)} onViewChange={setTaskView} onTaskDetailChange={setTaskDetailOpen} externalRefreshKey={refreshKey} />}

    {managementPanel && <div className="project-drawer-backdrop" onMouseDown={event => { if (event.target === event.currentTarget) setManagementPanel(null); }}>
      <div ref={drawerRef} className="project-management-drawer" role="dialog" aria-modal="true" aria-label={managementPanel === 'repositories' ? 'Git 仓库管理' : managementPanel === 'members' ? '团队成员管理' : managementPanel === 'categories' ? '项目分类管理' : managementPanel === 'labels' ? '项目标签管理' : '检查清单模板管理'} aria-hidden={Boolean(repoDialog || showAddMember || pending) || undefined} inert={Boolean(repoDialog || showAddMember || pending) || undefined} onKeyDown={drawerKeyDown}>
        <div className="project-drawer-top"><div><p className="eyebrow">{project.name}</p><h3>{managementPanel === 'repositories' ? 'Git 仓库' : managementPanel === 'members' ? '团队成员' : managementPanel === 'categories' ? '任务分类' : managementPanel === 'labels' ? '任务标签' : '检查清单模板'}</h3><p className="hint">{managementPanel === 'repositories' ? '管理与项目关联的代码仓库' : managementPanel === 'members' ? '查看项目成员及其角色' : managementPanel === 'categories' ? (canEditArchivedContent ? '维护任务可选用的分类，删除前会显示影响范围' : '查看项目任务可选用的分类') : managementPanel === 'labels' ? (canEditArchivedContent ? '维护任务可多选的标签，删除前会显示影响范围' : '查看项目任务可选用的标签') : (canEditArchivedContent ? '维护项目检查清单模板，也可从系统模板复制后调整' : '查看项目与系统模板，应用到任务时生成独立清单')}</p></div><button type="button" className="secondary compact project-drawer-close" aria-label="关闭管理面板" onClick={() => setManagementPanel(null)}><X size={16} aria-hidden="true" /></button></div>
        <div className="project-drawer-tabs" role="tablist" aria-label="项目资料管理">
          <button type="button" role="tab" aria-selected={managementPanel === 'repositories'} className={managementPanel === 'repositories' ? 'active' : ''} onClick={() => setManagementPanel('repositories')}>Git 仓库</button>
          <button type="button" role="tab" aria-selected={managementPanel === 'members'} className={managementPanel === 'members' ? 'active' : ''} onClick={() => setManagementPanel('members')}>团队成员</button>
          <button type="button" role="tab" aria-selected={managementPanel === 'categories'} className={managementPanel === 'categories' ? 'active' : ''} onClick={() => setManagementPanel('categories')}>任务分类</button>
          <button type="button" role="tab" aria-selected={managementPanel === 'labels'} className={managementPanel === 'labels' ? 'active' : ''} onClick={() => setManagementPanel('labels')}>任务标签</button>
          <button type="button" role="tab" aria-selected={managementPanel === 'templates'} className={managementPanel === 'templates' ? 'active' : ''} onClick={() => setManagementPanel('templates')}>清单模板</button>
        </div>
      {managementPanel === 'repositories' && <section className="panel project-repositories-panel" aria-labelledby="repositories-title">
        <div className="panel-heading"><div><p className="eyebrow">Git 仓库</p><h4 id="repositories-title">代码仓库 <span className="count-pill">{repositories.length}</span></h4></div>{canEditArchivedContent && <button type="button" className="secondary compact" onClick={() => setRepoDialog({})}>添加仓库</button>}</div>
        {repositories.length === 0 ? <div className="empty compact-empty">{canManage ? '还没有关联仓库。添加仓库后，成员可直接打开代码地址。' : '项目还没有关联代码仓库。'}</div>
          : <div className="repository-list">{repositories.map(repository => {
            const href = safeWebUrl(repository.url);
            return <article className="repository-item" key={repository.id}>
              <div className="repository-main"><span className="repository-icon" aria-hidden="true"><GitBranch size={15} /></span><div><strong>{repository.name}</strong><small>{repository.url}</small></div></div>
              <div className="repository-actions">{href ? <a className="repository-link" href={href} target="_blank" rel="noopener noreferrer" aria-label="打开仓库 ↗" onClick={event => void openExternal(event, href)}><ExternalLink size={12} aria-hidden="true" />打开仓库</a> : <span className="muted">链接无效</span>}{canEditArchivedContent && <><button type="button" className="link-button" aria-label={`编辑仓库：${repository.name}`} disabled={actionBusy !== ''} onClick={() => setRepoDialog({ repository })}>编辑</button><button type="button" className="link-button danger-link" aria-label={`删除仓库：${repository.name}`} disabled={actionBusy !== ''} onClick={() => { setConfirmError(''); setPending({ kind: 'delete-repository', repository }); }}>删除</button></>}</div>
            </article>;
          })}</div>}
      </section>}

      {managementPanel === 'members' && <section className="panel project-members-panel" aria-labelledby="members-title">
        <div className="panel-heading"><div><p className="eyebrow">团队成员</p><h4 id="members-title">项目成员 <span className="count-pill">{members.length}</span></h4></div>{canManage && <button type="button" className="secondary compact" onClick={() => setShowAddMember(true)}>添加成员</button>}</div>
        {members.length === 0 ? <div className="empty compact-empty">项目暂时没有成员。</div> : <div className="table-scroll"><table className="accounts-table project-members-table"><thead><tr><th>成员</th><th>项目角色</th><th>账号状态</th><th>操作</th></tr></thead><tbody>
          {members.map(member => {
            const isProjectAdmin = member.project_role === 'project_admin';
            const inactive = !member.active || !member.account_active;
            const rowBusy = actionBusy === `role-${member.user_id}`;
            return <tr key={member.user_id}>
              <td><div className="user-cell"><span className={`avatar${inactive ? ' avatar-muted' : ''}`}>{member.display_name.slice(0, 1).toUpperCase() || '?'}</span><div><strong>{member.display_name}{member.user_id === currentUserId && <span className="self-tag">当前账号</span>}</strong><small>@{member.username}{member.is_system_admin ? ' · 系统管理员' : ''}</small></div></div></td>
              <td><span className={`badge${isProjectAdmin ? ' badge-admin' : ''}`}>{isProjectAdmin ? '项目管理员' : '成员'}</span></td>
              <td><span className={`status-dot${inactive ? '' : ' status-active'}`} />{inactive ? '已停用' : '已启用'}</td>
              <td>{canManage ? <div className="row-actions">{isProjectAdmin ? <button type="button" className="link-button" aria-label={`降为普通成员：${member.display_name}`} disabled={rowBusy || confirmBusy} onClick={() => { setConfirmError(''); setPending({ kind: 'demote-member', member }); }}>降为成员</button> : <button type="button" className="link-button" aria-label={`设为项目管理员：${member.display_name}`} disabled={rowBusy || confirmBusy} onClick={() => void promoteMember(member)}>{rowBusy ? '处理中…' : '设为管理员'}</button>}<button type="button" className="link-button danger-link" aria-label={`移除成员：${member.display_name}`} disabled={rowBusy || confirmBusy} onClick={() => { setConfirmError(''); setPending({ kind: 'remove-member', member }); }}>移除</button></div> : <span className="muted">仅查看</span>}</td>
            </tr>;
          })}</tbody></table></div>}
      </section>}
      {managementPanel === 'categories' && <ProjectCategoriesPanel api={api} projectId={projectId} canManage={canManage} archived={project.archived} onSessionExpired={onSessionExpired} onChanged={() => setRefreshKey(value => value + 1)} />}
      {managementPanel === 'labels' && <ProjectLabelsPanel api={api} projectId={projectId} canManage={canManage} archived={project.archived} onSessionExpired={onSessionExpired} onChanged={() => setRefreshKey(value => value + 1)} />}
      {managementPanel === 'templates' && <ProjectChecklistTemplates api={api} projectId={projectId} canManage={canManage} archived={project.archived} isSystemAdmin={isSystemAdmin} onSessionExpired={onSessionExpired} />}
      </div>
    </div>}

    <details className="project-activity-disclosure"><summary>项目动态 <span>查看变更记录</span></summary><section className="panel project-activity-panel" aria-labelledby="activity-title">
      <div className="panel-heading"><div><p className="eyebrow">变更记录</p><h4 id="activity-title">项目动态</h4></div>{refreshing && <span className="muted small-text">正在同步…</span>}</div>
      {activity.length === 0 ? <div className="empty compact-empty">暂无项目变更记录。</div> : <ol className="activity-list">{activity.map(entry => <li key={entry.id}><span className="activity-dot" aria-hidden="true" /><div className="activity-content"><p><strong>{entry.actor_name || entry.actor_username}</strong> {activityDescription(entry)}</p><time dateTime={entry.created_at}>{formatDateTime(entry.created_at)}</time></div></li>)}</ol>}
      {activityTotal > activity.length && <div className="activity-more"><button type="button" className="secondary compact" disabled={activityLoading} onClick={() => void loadMoreActivity()}>{activityLoading ? '正在加载…' : '加载更早的记录'}</button></div>}
    </section></details>

    {repoDialog && <RepositoryDialog api={api} projectId={projectId} repository={repoDialog.repository} onSessionExpired={onSessionExpired} onClose={() => setRepoDialog(null)} onSaved={message => { setRepoDialog(null); setNotice(message); setRefreshKey(value => value + 1); }} />}
    {showAddMember && <AddMemberDialog api={api} projectId={projectId} existingIds={members.map(member => member.user_id)} onSessionExpired={onSessionExpired} onClose={() => setShowAddMember(false)} onAdded={message => { setShowAddMember(false); setNotice(message); setRefreshKey(value => value + 1); }} />}
    {pending && <div className="dialog-backdrop"><div className="confirm-dialog" role="dialog" aria-modal="true" aria-labelledby="confirm-project-action-title">
      <p className="eyebrow">请确认</p><h4 id="confirm-project-action-title">{pendingTitle}</h4>
      <p className="hint">{pendingCopy}</p>
      {pending.kind === 'remove-member' && <ul className="dialog-impact-list">
        <li>待处理和处理中的任务会设为未分派并回到待处理。</li>
        <li>待验收任务会直接交给其他有效项目成员并保持待验收。</li>
        <li>已完成和已取消任务不受影响，任务历史会记录处理原因。</li>
        <li>若对方是最后一名有效项目管理员，服务器会拒绝移除。</li>
      </ul>}
      {pending.kind === 'archive-project' && <ul className="dialog-impact-list">
        <li>项目资料、仓库、任务、评论和图片上传全部只读。</li>
        <li>截止提醒暂停；恢复后继续尚未触发的提醒，超期任务会收到汇总提醒。</li>
        <li>归档不会撤销成员权限；需要撤销访问时，可继续移除成员或停用账号。</li>
      </ul>}
      {confirmError && <p className="error dialog-error" role="alert">{confirmError}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={confirmBusy} onClick={() => { setPending(null); setConfirmError(''); }}>取消</button><button type="button" disabled={confirmBusy} onClick={() => void confirmPending()}>{confirmBusy ? '正在处理…' : pendingConfirmLabel}</button></div>
    </div></div>}
  </div>;
}
