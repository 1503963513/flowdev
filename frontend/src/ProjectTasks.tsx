import React, { useCallback, useEffect, useRef, useState } from 'react';
import { CreateTaskInput, Task, TaskListParams, TaskPriority, TaskSort, TaskStatus, TasksApi, TaskUser } from './api';
import { Columns3, Filter, List, Plus, Search, SquarePen, X } from 'lucide-react';
import TaskDetailView from './TaskDetail';
import ProjectTaskBoard, { type BoardScrollSnapshot } from './ProjectTaskBoard';
import TaskTable from './TaskTable';
import TaskBulkEdit from './TaskBulkEdit';
import TaskCategoryField from './TaskCategoryField';
import TaskLabelField from './TaskLabelField';
import TaskTaxonomyFilters from './TaskTaxonomyFilters';
import { hasTaskTaxonomyFilter, taskTaxonomyQuery, type TaskTaxonomySelection } from './taskTaxonomy';
import { useProjectTaskTaxonomyOptions } from './useTaskTaxonomyOptions';
import { clipboardImageFiles, TaskImageEditor, type TaskImageDraftState, type TaskImageEditorHandle } from './TaskImages';
import { deadlineReminderHint, failureStatus, fromDateTimeLocal, taskErrorText, taskPriorityOptions, taskSortOptions, taskStatusOptions } from './taskPresentation';

type Props = {
  api: TasksApi;
  projectId: string;
  projectName?: string;
  onBackToProjects?: () => void;
  projectArchived: boolean;
  currentUserId: string;
  onSessionExpired: () => void;
  onChanged?: () => void;
  onTaskDetailChange?: (open: boolean) => void;
  onViewChange?: (view: 'list' | 'board') => void;
  externalRefreshKey?: number;
};

const pageSize = 10;

function CreateTaskDialog({ api, projectId, members, membersLoading, membersError, onClose, onCreated, onSessionExpired }: {
  api: TasksApi;
  projectId: string;
  members: TaskUser[];
  membersLoading: boolean;
  membersError: string;
  onClose: () => void;
  onCreated: (task: Task) => void;
  onSessionExpired: () => void;
}) {
  const [title, setTitle] = useState('');
  const [description, setDescription] = useState('');
  const [priority, setPriority] = useState<TaskPriority>('normal');
  const [assigneeId, setAssigneeId] = useState('');
  const [dueAt, setDueAt] = useState('');
  const [categoryId, setCategoryId] = useState('');
  const [labelIds, setLabelIds] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [imageState, setImageState] = useState<TaskImageDraftState>({ images: [], uploadingCount: 0, failedCount: 0, ready: true });
  const imageEditorRef = useRef<TaskImageEditorHandle>(null);
  const parsedDue = fromDateTimeLocal(dueAt);
  const reminderTarget = assigneeId ? '负责人' : '项目管理员';
  const reminderHint = dueAt.trim() === ''
    ? deadlineReminderHint(null, { action: 'create', targetLabel: reminderTarget })
    : parsedDue !== undefined
      ? deadlineReminderHint(parsedDue, { action: 'create', targetLabel: reminderTarget })
      : '请输入有效的截止时间以安排提醒。';

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    setError('');
    const cleanTitle = title.trim();
    const cleanDescription = description.trim();
    if (!cleanTitle) { setError('请输入任务标题。'); return; }
    if ([...cleanTitle].length > 200) { setError('任务标题不能超过 200 个字符。'); return; }
    if ([...cleanDescription].length > 10000) { setError('任务描述不能超过 10000 个字符。'); return; }
    const input: CreateTaskInput = { title: cleanTitle, description: cleanDescription, priority };
    if (assigneeId) input.assignee_id = assigneeId;
    if (categoryId) input.category_id = categoryId;
    if (labelIds.length > 0) input.label_ids = labelIds;
    if (dueAt.trim()) {
      const parsedDue = fromDateTimeLocal(dueAt);
      if (parsedDue === undefined || parsedDue === null) { setError('请输入有效的截止时间。'); return; }
      input.due_at = parsedDue;
    }
    if (!imageState.ready) {
      setError(imageState.uploadingCount > 0 ? '图片还在上传，请等待全部上传成功后再创建任务。' : '有图片上传失败，请重试或移除后再创建任务。');
      return;
    }
    if (imageState.images.length > 0) input.image_ids = imageState.images.map(image => image.id);
    setBusy(true);
    try {
      const created = await api.createTask(projectId, input);
      onCreated(created);
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setError(taskErrorText(failure, '创建任务失败，请重试。'));
    } finally {
      setBusy(false);
    }
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog project-dialog task-dialog" role="dialog" aria-modal="true" aria-labelledby="create-task-title">
    <p className="eyebrow">新建任务</p><h4 id="create-task-title">创建任务</h4>
    <p className="hint">任务编号将在创建后自动生成。未指定负责人时，任务进入待分派。</p>
    <form className="compact-form" onSubmit={submit} onPaste={event => { const files = clipboardImageFiles(event.clipboardData); if (files.length > 0) { event.preventDefault(); imageEditorRef.current?.addFiles(files); } }}>
      <label>任务标题<input required autoFocus maxLength={200} value={title} disabled={busy} onChange={event => setTitle(event.target.value)} placeholder="用一句话说明要解决的问题" /></label>
      <label>任务描述（可选）<textarea rows={6} maxLength={10000} value={description} disabled={busy} onChange={event => setDescription(event.target.value)} placeholder="补充问题背景、复现步骤、期望结果或相关链接。可直接粘贴微信截图或拖拽图片。" /></label>
      <TaskImageEditor ref={imageEditorRef} api={api} projectId={projectId} disabled={busy} onSessionExpired={onSessionExpired} onStateChange={setImageState} />
      <TaskCategoryField api={api} projectId={projectId} value={categoryId} disabled={busy} onChange={setCategoryId} onSessionExpired={onSessionExpired} />
      <TaskLabelField api={api} projectId={projectId} value={labelIds} disabled={busy} onChange={setLabelIds} onSessionExpired={onSessionExpired} />
      <div className="task-form-grid">
        <label>优先级<select value={priority} disabled={busy} onChange={event => setPriority(event.target.value as TaskPriority)}><option value="low">低</option><option value="normal">普通</option><option value="high">高</option><option value="urgent">紧急</option></select></label>
        <label>截止时间（可选）<input type="datetime-local" value={dueAt} disabled={busy} onChange={event => setDueAt(event.target.value)} /></label>
      </div>
      <label>负责人（可选）<select value={assigneeId} disabled={busy || membersLoading} onChange={event => setAssigneeId(event.target.value)}><option value="">{membersLoading ? '正在加载项目成员…' : '暂不分派（进入待分派）'}</option>{members.map(member => <option key={member.id} value={member.id}>{member.display_name}（@{member.username}）</option>)}</select></label>
      <p className="hint deadline-reminder-hint">{reminderHint}</p>
      {membersError && <p className="hint task-form-warning">成员列表加载失败：{membersError}。你仍可先创建未分派任务，稍后再分派。</p>}
      {error && <p className="error" role="alert">{error}</p>}
      {!imageState.ready && <p className="hint task-form-warning" role="status">{imageState.uploadingCount > 0 ? `还有 ${imageState.uploadingCount} 张图片正在上传，全部成功后才能创建任务。` : imageState.failedCount === 0 ? '请先标注图片或选择上传原图。' : `有 ${imageState.failedCount} 张图片上传失败，请重试或移除后再创建任务。`}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" disabled={busy || !imageState.ready}>{imageState.uploadingCount > 0 ? '图片上传中…' : imageState.failedCount > 0 ? '请处理失败图片' : busy ? '正在创建…' : '创建任务'}</button></div>
    </form>
  </div></div>;
}

export default function ProjectTasks({ api, projectId, projectName, onBackToProjects, projectArchived, currentUserId, onSessionExpired, onChanged, onViewChange, onTaskDetailChange, externalRefreshKey = 0 }: Props) {
  const [selectedId, setSelectedId] = useState<string | null>(null);
  useEffect(() => { onTaskDetailChange?.(selectedId !== null); return () => onTaskDetailChange?.(false); }, [selectedId, onTaskDetailChange]);
  const [tasks, setTasks] = useState<Task[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [queryInput, setQueryInput] = useState('');
  const [query, setQuery] = useState('');
  const [status, setStatus] = useState<'' | 'all' | TaskStatus>('');
  const [priority, setPriority] = useState<'' | TaskPriority>('');
  const [assigneeFilter, setAssigneeFilter] = useState('');
  const [sort, setSort] = useState<TaskSort>('default');
  const [taxonomy, setTaxonomy] = useState<TaskTaxonomySelection>({ category: '', labelIds: [], unlabeled: false });
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [taxonomyLabelsOpened, setTaxonomyLabelsOpened] = useState(false);
  const [members, setMembers] = useState<TaskUser[]>([]);
  const [membersLoading, setMembersLoading] = useState(true);
  const [membersError, setMembersError] = useState('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [refreshKey, setRefreshKey] = useState(0);
  const taxonomyOptions = useProjectTaskTaxonomyOptions(api, projectId, refreshKey + externalRefreshKey, onSessionExpired, taxonomyLabelsOpened);
  const [showCreate, setShowCreate] = useState(false);
  const [bulkSelection, setBulkSelection] = useState<string[]>([]);
  const [bulkTasks, setBulkTasks] = useState<Task[] | null>(null);
  const [claimingId, setClaimingId] = useState('');
  const [view, setView] = useState<'list' | 'board'>('list');
  const boardScrollSnapshot = useRef<BoardScrollSnapshot | null>(null);
  const previousArchived = useRef(projectArchived);

  useEffect(() => { setBulkSelection([]); setBulkTasks(null); }, [projectId, projectArchived, page, query, status, priority, assigneeFilter, sort, taxonomy, view]);

  const reload = useCallback(() => {
    setNotice('');
    setError('');
    setRefreshKey(value => value + 1);
  }, []);

  useEffect(() => {
    if (previousArchived.current === projectArchived) return;
    previousArchived.current = projectArchived;
    setSelectedId(null);
    setShowCreate(false);
    setPage(1);
    boardScrollSnapshot.current = null;
    setRefreshKey(value => value + 1);
  }, [projectArchived]);

  useEffect(() => {
    let active = true;
    setMembersLoading(true);
    api.listAssignableMembers(projectId).then(items => {
      if (!active) return;
      setMembers(items);
      setMembersError('');
    }).catch(failure => {
      if (!active) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setMembers([]);
      setMembersError(taskErrorText(failure, '无法加载项目成员。'));
    }).finally(() => { if (active) setMembersLoading(false); });
    return () => { active = false; };
  }, [api, projectId, onSessionExpired, refreshKey]);

  useEffect(() => {
    const next = queryInput.trim();
    if (next === query) return;
    const timer = window.setTimeout(() => { setQuery(next); setPage(1); }, 280);
    return () => window.clearTimeout(timer);
  }, [queryInput, query]);

  useEffect(() => {
    if (selectedId || view !== 'list') return;
    let active = true;
    setLoading(true);
    const params: TaskListParams = { query, status, priority, sort, page, pageSize, ...taskTaxonomyQuery(taxonomy) };
    if (assigneeFilter === '__unassigned__') params.unassigned = true;
    else if (assigneeFilter) params.assignee_id = assigneeFilter;
    api.listProjectTasks(projectId, params).then(result => {
      if (!active) return;
      setTasks(result.items);
      setBulkSelection([]);
      setTotal(result.total);
      setError('');
    }).catch(failure => {
      if (!active) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (failureStatus(failure) === 403 || failureStatus(failure) === 404) { setTasks([]); setTotal(0); }
      setError(taskErrorText(failure, '无法加载项目任务。'));
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [api, projectId, selectedId, view, query, status, priority, assigneeFilter, sort, taxonomy, page, refreshKey, externalRefreshKey, onSessionExpired]);

  function changeView(next: 'list' | 'board') {
    if (next === view) return;
    setNotice('');
    setError('');
    boardScrollSnapshot.current = null;
    setView(next);
    onViewChange?.(next);
  }

  async function claimFromList(task: Task) {
    setClaimingId(task.id);
    setNotice('');
    setError('');
    try {
      await api.claimTask(task.id, { version: task.version });
      setNotice(`你已认领 ${task.number}，成为当前负责人。`);
      setRefreshKey(value => value + 1);
      onChanged?.();
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (failureStatus(failure) === 403 || failureStatus(failure) === 404) { setTasks([]); setTotal(0); }
      setError(taskErrorText(failure, '认领任务失败，请重试。'));
    } finally {
      setClaimingId('');
    }
  }

  const totalPages = Math.max(1, Math.ceil(total / pageSize));
  const filtersActive = Boolean(query || queryInput.trim() || status || priority || assigneeFilter || sort !== 'default' || hasTaskTaxonomyFilter(taxonomy));
  const clearFilters = () => {
    setQueryInput('');
    setQuery('');
    setStatus('');
    setPriority('');
    setAssigneeFilter('');
    setTaxonomy({ category: '', labelIds: [], unlabeled: false });
    setSort('default');
    setPage(1);
  };

  if (selectedId) {
    return <TaskDetailView key={selectedId} api={api} taskId={selectedId} currentUserId={currentUserId} projectBreadcrumb={projectName && onBackToProjects ? { name: projectName, onBackToProjects } : undefined} backLabel="返回项目任务" onBack={() => { setNotice(''); setSelectedId(null); setRefreshKey(value => value + 1); }} onSessionExpired={onSessionExpired} onChanged={() => { setRefreshKey(value => value + 1); onChanged?.(); }} />;
  }

  const emptyText = filtersActive
    ? '没有符合筛选条件的任务，请调整筛选条件或搜索词。'
    : projectArchived ? '项目已归档，当前没有符合条件的任务。' : '项目中还没有任务。项目成员可以创建并分派或认领任务。';

  const advancedCount = Number(sort !== 'default') + Number(Boolean(taxonomy.category)) + Number(taxonomy.unlabeled || taxonomy.labelIds.length > 0);
  const bulkControls = !projectArchived && api.bulkUpdateTasks && <div className="project-bulk-controls">
    <span aria-live="polite" className={bulkSelection.length ? '' : 'visually-hidden'}>已选择 {bulkSelection.length} 项</span>
    <button type="button" className="secondary compact" disabled={loading || !bulkSelection.length || bulkSelection.length > 100}
      onClick={() => { setTaxonomyLabelsOpened(true); setBulkTasks(tasks.filter(task => bulkSelection.includes(task.id))); }}>
      <SquarePen size={14} aria-hidden="true" />批量修改
    </button>
  </div>;

  return <section className="panel project-tasks-panel" aria-label="项目任务">
    <div className="project-task-toolbar" role="search" aria-label="筛选项目任务">
      <div className="task-view-switch" role="group" aria-label="任务视图">
        <button type="button" aria-pressed={view === 'list'} onClick={() => changeView('list')}><List size={14} aria-hidden="true" />列表</button>
        <button type="button" aria-pressed={view === 'board'} onClick={() => changeView('board')}><Columns3 size={14} aria-hidden="true" />看板</button>
      </div>
      <label className="project-task-search">
        <Search size={15} aria-hidden="true" />
        <input type="search" aria-label="搜索任务标题或编号" value={queryInput} placeholder="搜索任务标题或编号" onChange={event => setQueryInput(event.target.value)} />
      </label>
      <button type="button" className="secondary project-filter-toggle" aria-expanded={filtersOpen} aria-controls="project-advanced-filters" onClick={() => setFiltersOpen(open => !open)}>
        <Filter size={14} aria-hidden="true" />筛选{advancedCount > 0 && <span>{advancedCount}</span>}
      </button>
      <label className="filter-label project-status-filter">
        {view === 'board' && <List size={14} aria-hidden="true" />}
        <select aria-label="按任务状态筛选" value={status} onChange={event => { setStatus(event.target.value as '' | 'all' | TaskStatus); setPage(1); }}>
          {taskStatusOptions.map(option => <option key={option.value || 'active'} value={option.value}>{view === 'board' && option.value === '' ? '按状态分组' : option.label}</option>)}
        </select>
      </label>
      <label className="filter-label task-assignee-filter"><span className="visually-hidden">按负责人筛选</span><select aria-label="按负责人筛选" value={assigneeFilter} disabled={membersLoading} onChange={event => { setAssigneeFilter(event.target.value); setPage(1); }}><option value="">全部负责人</option><option value="__unassigned__">未分派</option>{members.map(member => <option key={member.id} value={member.id}>{member.display_name}</option>)}</select></label>
      <label className="filter-label"><span className="visually-hidden">按优先级筛选</span><select aria-label="按优先级筛选" value={priority} onChange={event => { setPriority(event.target.value as '' | TaskPriority); setPage(1); }}>{taskPriorityOptions.map(option => <option key={option.value || 'all'} value={option.value}>{option.label}</option>)}</select></label>
      {filtersActive && <button type="button" className="secondary project-filter-reset" onClick={clearFilters} aria-label="清除筛选" title="清除筛选"><X size={15} aria-hidden="true" /></button>}
      {!projectArchived && <button type="button" className="project-tasks-create" onClick={() => { setNotice(''); setError(''); setShowCreate(true); }}><Plus size={15} aria-hidden="true" />新建任务</button>}
    </div>
    <div className="task-filters project-advanced-filters" id="project-advanced-filters" hidden={!filtersOpen}>
      <label className="filter-label"><span className="visually-hidden">任务排序</span><select aria-label="任务排序" value={sort} onChange={event => { setSort(event.target.value as TaskSort); setPage(1); }}>{taskSortOptions.map(option => <option key={option.value} value={option.value}>{view === 'board' && option.value === 'default' ? '默认（截止）' : option.label}</option>)}</select></label>
      <TaskTaxonomyFilters categories={taxonomyOptions.categories} labels={taxonomyOptions.labels} selection={taxonomy} loading={taxonomyOptions.loading} onOpenOptions={() => setTaxonomyLabelsOpened(true)} onChange={next => { setTaxonomy(next); setPage(1); }} />
    </div>
    {projectArchived && <p className="notice task-notice">项目已归档，任务仅供查看，不能新增或修改。</p>}
    {notice && <p className="notice task-notice" role="status">{notice}</p>}
    {error && <div className="inline-error task-inline-error"><p className="error" role="alert">{error}</p><button type="button" className="secondary compact" onClick={reload}>重新加载</button></div>}
    {taxonomyOptions.error && <p className="hint task-filter-hint task-taxonomy-message" role="status">分类与标签筛选选项未完整加载：{taxonomyOptions.error}<button type="button" className="link-button" onClick={taxonomyOptions.retry}>重试</button></p>}
    {membersError && <p className="hint task-filter-hint">成员筛选暂不可用：{membersError}</p>}
    {view === 'list' ? <>
      <div className={`task-list-wrap${loading ? ' is-refreshing' : ''}`} aria-busy={loading}>
        {loading && tasks.length === 0 ? <div className="empty compact-empty">正在加载任务列表…</div> : <TaskTable treeControls toolbarActions={bulkControls} tasks={tasks} onOpen={task => { setBulkSelection([]); setSelectedId(task.id); }} onClaim={task => void claimFromList(task)} claimingId={claimingId} emptyMessage={emptyText} selection={!projectArchived && api.bulkUpdateTasks ? { ids: bulkSelection, disabled: loading, onToggle: id => setBulkSelection(current => current.includes(id) ? current.filter(item => item !== id) : current.length < 100 ? [...current, id] : current), onToggleAll: () => setBulkSelection(tasks.every(task => bulkSelection.includes(task.id)) ? [] : tasks.slice(0, 100).map(task => task.id)) } : undefined} />}
      </div>
      {total > 0 && <div className="pagination"><span>第 {page} / {totalPages} 页，共 {total} 项任务</span><div><button type="button" className="secondary compact" disabled={page <= 1 || loading} onClick={() => setPage(value => Math.max(1, value - 1))}>上一页</button><button type="button" className="secondary compact" disabled={page >= totalPages || loading} onClick={() => setPage(value => Math.min(totalPages, value + 1))}>下一页</button></div></div>}
    </> : <ProjectTaskBoard
      api={api}
      projectId={projectId}
      projectArchived={projectArchived}
      currentUserId={currentUserId}
      query={query}
      statusFilter={status}
      priority={priority}
      assigneeFilter={assigneeFilter}
      taxonomy={taxonomy}
      sort={sort}
      refreshKey={refreshKey + externalRefreshKey}
      scrollSnapshot={boardScrollSnapshot}
      onOpenTask={setSelectedId}
      onRefresh={() => setRefreshKey(value => value + 1)}
      onChanged={onChanged}
      onNotice={message => { setNotice(message); if (message) setError(''); }}
      onSessionExpired={onSessionExpired}
    />}
    {showCreate && <CreateTaskDialog api={api} projectId={projectId} members={members} membersLoading={membersLoading} membersError={membersError} onSessionExpired={onSessionExpired} onClose={() => setShowCreate(false)} onCreated={task => { setShowCreate(false); setNotice(`任务 ${task.number} 已创建。`); setRefreshKey(value => value + 1); onChanged?.(); }} />}
    {bulkTasks && <TaskBulkEdit api={api} projectId={projectId} tasks={bulkTasks} members={members} categories={taxonomyOptions.categories} labels={taxonomyOptions.labels} optionsLoading={taxonomyOptions.loading} optionsError={taxonomyOptions.error} onSessionExpired={onSessionExpired} onClose={() => { setBulkTasks(null); setBulkSelection([]); }} onChanged={() => { setRefreshKey(value => value + 1); onChanged?.(); }} />}
  </section>;
}
