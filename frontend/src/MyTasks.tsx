import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { MyTaskListParams, MyTaskScope, ProjectsApi, Task, TaskPriority, TaskSort, TaskStatus, TasksApi } from './api';
import { ClipboardCheck, ListTodo, PenLine, RefreshCw, Search, X } from 'lucide-react';
import './my-tasks.css';
import TaskDetailView from './TaskDetail';
import TaskTable from './TaskTable';
import { failureStatus, taskErrorText, taskPriorityOptions, taskSortOptions } from './taskPresentation';
import TaskTaxonomyFilters from './TaskTaxonomyFilters';
import { hasTaskTaxonomyFilter, mergeTaxonomyOptions, taskTaxonomyQuery, type TaskTaxonomySelection } from './taskTaxonomy';
import { discoveredTaxonomyOptions, useMyTaskTaxonomyOptions } from './useTaskTaxonomyOptions';

type Props = {
  api: TasksApi;
  projectsApi?: ProjectsApi;
  currentUserId: string;
  onSessionExpired: () => void;
};

const pageSize = 12;
const tabIcons = { todo: ListTodo, created: PenLine, review: ClipboardCheck };
const tabs: Array<{ value: MyTaskScope; label: string; hint: string }> = [
  { value: 'todo', label: '我的待办', hint: '分派给我且尚未完成的任务' },
  { value: 'created', label: '我创建的', hint: '由我创建的全部任务' },
  { value: 'review', label: '待我验收', hint: '等待我验收的任务' },
];

const todoStatusOptions: Array<{ value: '' | TaskStatus; label: string }> = [
  { value: '', label: '全部未完成' },
  { value: 'pending', label: '待处理' },
  { value: 'in_progress', label: '处理中' },
  { value: 'pending_acceptance', label: '待验收' },
];

const createdStatusOptions: Array<{ value: '' | TaskStatus; label: string }> = [
  { value: '', label: '全部状态' },
  { value: 'pending', label: '待处理 / 待分派' },
  { value: 'in_progress', label: '处理中' },
  { value: 'pending_acceptance', label: '待验收' },
  { value: 'completed', label: '已完成' },
  { value: 'cancelled', label: '已取消' },
];

export default function MyTasks({ api, projectsApi, currentUserId, onSessionExpired }: Props) {
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [scope, setScope] = useState<MyTaskScope>('todo');
  const [tasks, setTasks] = useState<Task[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [queryInput, setQueryInput] = useState('');
  const [query, setQuery] = useState('');
  const [status, setStatus] = useState<'' | TaskStatus>('');
  const [priority, setPriority] = useState<'' | TaskPriority>('');
  const [sort, setSort] = useState<TaskSort>('default');
  const [taxonomy, setTaxonomy] = useState<TaskTaxonomySelection>({ category: '', labelIds: [], unlabeled: false });
  const [taxonomyLabelsOpened, setTaxonomyLabelsOpened] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [refreshKey, setRefreshKey] = useState(0);
  const [claimingId, setClaimingId] = useState('');
  const taxonomyOptions = useMyTaskTaxonomyOptions(api, projectsApi, refreshKey, onSessionExpired, taxonomyLabelsOpened);
  const discoveredOptions = useMemo(() => discoveredTaxonomyOptions(tasks), [tasks]);
  const categoryOptions = useMemo(() => mergeTaxonomyOptions(taxonomyOptions.categories, discoveredOptions.categories), [taxonomyOptions.categories, discoveredOptions.categories]);
  const labelOptions = useMemo(() => mergeTaxonomyOptions(taxonomyOptions.labels, discoveredOptions.labels), [taxonomyOptions.labels, discoveredOptions.labels]);

  const reload = useCallback(() => {
    setNotice('');
    setError('');
    setRefreshKey(value => value + 1);
  }, []);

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
    const params: MyTaskListParams = { scope, query, status, priority, sort, page, pageSize, ...taskTaxonomyQuery(taxonomy) };
    api.listMyTasks(params).then(result => {
      if (!active) return;
      setTasks(result.items);
      setTotal(result.total);
      setError('');
    }).catch(failure => {
      if (!active) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (failureStatus(failure) === 403 || failureStatus(failure) === 404) { setTasks([]); setTotal(0); }
      setError(taskErrorText(failure, '无法加载个人任务。'));
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [api, scope, query, status, priority, sort, taxonomy, page, refreshKey, selectedId, onSessionExpired]);

  async function claimFromList(task: Task) {
    setClaimingId(task.id);
    setNotice('');
    setError('');
    try {
      await api.claimTask(task.id, { version: task.version });
      setNotice(`你已认领 ${task.number}，成为当前负责人。`);
      setRefreshKey(value => value + 1);
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (failureStatus(failure) === 403 || failureStatus(failure) === 404) { setTasks([]); setTotal(0); }
      setError(taskErrorText(failure, '认领任务失败，请重试。'));
    } finally {
      setClaimingId('');
    }
  }

  if (selectedId) {
    return <div className="my-tasks-view"><TaskDetailView key={selectedId} api={api} taskId={selectedId} currentUserId={currentUserId} onBack={() => { setNotice(''); setSelectedId(null); setRefreshKey(value => value + 1); }} onSessionExpired={onSessionExpired} onChanged={() => setRefreshKey(value => value + 1)} /></div>;
  }

  const activeTab = tabs.find(tab => tab.value === scope) ?? tabs[0];
  const statusOptions = scope === 'todo' ? todoStatusOptions : createdStatusOptions;
  const filtersActive = Boolean(query || queryInput.trim() || status || priority || sort !== 'default' || hasTaskTaxonomyFilter(taxonomy));
  const totalPages = Math.max(1, Math.ceil(total / pageSize));
  const emptyText = filtersActive
    ? '没有符合筛选条件的任务，请调整筛选条件或搜索词。'
    : scope === 'todo' ? '目前没有分派给你的未完成任务。'
      : scope === 'created' ? '你还没有创建任务，可以进入项目空间创建。' : '当前没有等待你验收的任务。';

  function clearFilters() {
    setQueryInput('');
    setQuery('');
    setStatus('');
    setPriority('');
    setTaxonomy({ category: '', labelIds: [], unlabeled: false });
    setSort('default');
    setPage(1);
  }

  return <div className="my-tasks-view personal-tasks">
    <header className="personal-heading">
      <h3>{activeTab.label}</h3>
      {!loading && !error && <span className="personal-total">{total} 项任务</span>}
      <button type="button" className="secondary compact" onClick={reload} disabled={loading}><RefreshCw size={14} aria-hidden="true" />刷新列表</button>
    </header>
    <section className="panel my-tasks-panel">
      <div className="personal-toolbar">
        <div className="segmented-tabs" role="tablist" aria-label="个人任务入口">
          {tabs.map(tab => {
            const Icon = tabIcons[tab.value];
            return <button key={tab.value} type="button" role="tab" aria-selected={scope === tab.value} title={tab.hint}
              className={scope === tab.value ? 'active' : ''} onClick={() => { setScope(tab.value); setStatus(''); setPage(1); setNotice(''); setError(''); }}>
              <Icon size={14} aria-hidden="true" />{tab.label}
            </button>;
          })}
        </div>
        <label className="personal-search"><Search size={15} aria-hidden="true" /><span className="visually-hidden">搜索任务标题或编号</span>
          <input type="search" value={queryInput} placeholder="搜索任务标题或编号" onChange={event => setQueryInput(event.target.value)} />
        </label>
      </div>
      {scope === 'review' && <p className="hint task-scope-hint">包括你创建的任务，以及你作为管理员可验收的任务。</p>}
      {notice && <p className="notice task-notice" role="status">{notice}</p>}
      {error && <div className="inline-error task-inline-error"><p className="error" role="alert">{error}</p><button type="button" className="secondary compact" onClick={reload}>重新加载</button></div>}
      <div className="task-filters my-task-filters" role="search" aria-label="筛选个人任务">
        {scope !== 'review' && <label className="filter-label"><span className="visually-hidden">按任务状态筛选</span><select aria-label="按任务状态筛选" value={status} onChange={event => { setStatus(event.target.value as '' | TaskStatus); setPage(1); }}>{statusOptions.map(option => <option key={option.value || 'all'} value={option.value}>{option.label}</option>)}</select></label>}
        <label className="filter-label"><span className="visually-hidden">按优先级筛选</span><select aria-label="按优先级筛选" value={priority} onChange={event => { setPriority(event.target.value as '' | TaskPriority); setPage(1); }}>{taskPriorityOptions.map(option => <option key={option.value || 'all'} value={option.value}>{option.label}</option>)}</select></label>
        <TaskTaxonomyFilters categories={categoryOptions} labels={labelOptions} selection={taxonomy} loading={taxonomyOptions.loading} onOpenOptions={() => setTaxonomyLabelsOpened(true)} onChange={next => { setTaxonomy(next); setPage(1); }} />
        <label className="filter-label"><span className="visually-hidden">任务排序</span><select aria-label="任务排序" value={sort} onChange={event => { setSort(event.target.value as TaskSort); setPage(1); }}>{taskSortOptions.map(option => <option key={option.value} value={option.value}>{option.label}</option>)}</select></label>
        {filtersActive && <button type="button" className="link-button task-clear-filters" onClick={clearFilters}><X size={13} aria-hidden="true" />清除筛选</button>}
      </div>
      {taxonomyOptions.error && <p className="hint task-filter-hint task-taxonomy-message" role="status">分类与标签筛选选项未完整加载：{taxonomyOptions.error}<button type="button" className="link-button" onClick={taxonomyOptions.retry}>重试</button></p>}
      <div className={`task-list-wrap${loading ? ' is-refreshing' : ''}`} aria-busy={loading}>
        {loading && tasks.length === 0 ? <div className="empty compact-empty">正在加载任务列表…</div> : <TaskTable tasks={tasks} showProject onOpen={task => setSelectedId(task.id)} onClaim={task => void claimFromList(task)} claimingId={claimingId} emptyMessage={emptyText} />}
      </div>
      {total > 0 && <div className="pagination"><span>第 {page} / {totalPages} 页，共 {total} 项任务</span><div><button type="button" className="secondary compact" disabled={page <= 1 || loading} onClick={() => setPage(value => Math.max(1, value - 1))}>上一页</button><button type="button" className="secondary compact" disabled={page >= totalPages || loading} onClick={() => setPage(value => Math.min(totalPages, value + 1))}>下一页</button></div></div>}
    </section>
  </div>;
}
