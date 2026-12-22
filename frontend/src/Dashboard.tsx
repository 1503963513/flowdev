import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  Activity,
  ArrowUpRight,
  ChartNoAxesColumn,
  ArrowLeftRight,
  ChevronDown,
  CircleAlert,
  CircleCheck,
  Clock3,
  GitBranch,
  Inbox,
  ListTodo,
  PlayCircle,
  RefreshCw,
  RotateCcw,
  Send,
  UserPlus,
  UserRoundCheck,
  XCircle,
} from 'lucide-react';
import { DashboardActivity, DashboardApi, DashboardData, DashboardTask } from './api';
import { describeTaskHistory } from './TaskHistory';
import { deadlineRelative, failureStatus, formatDateTime, taskErrorText, taskPriorityClass, taskPriorityLabel, taskStatusClass, taskStatusLabel } from './taskPresentation';
import './dashboard.css';

type Props = {
  api: DashboardApi;
  displayName: string;
  notice?: string;
  pageError?: string;
  onOpenTask: (taskId: string) => void;
  onOpenTasks: () => void;
  onOpenProjects: () => void;
  onSessionExpired: () => void;
  /** Changes when a live notification arrives so an open dashboard can refresh. */
  refreshSignal?: string;
  refreshIntervalMs?: number;
};

type DeadlineTab = 'due_soon' | 'overdue';

const activityIcons: Record<string, typeof Activity> = {
  'task.assigned': UserPlus,
  'task.claimed': UserRoundCheck,
  'task.transferred': ArrowLeftRight,
  'task.started': PlayCircle,
  'task.submitted': Send,
  'task.accepted': CircleCheck,
  'task.rejected': RotateCcw,
  'task.cancelled': XCircle,
  'task.reopened': GitBranch,
  'task.member_removed': ArrowLeftRight,
};

function formatUpdatedAt(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false });
}

function formatCompactDeadline(value: string | null): string {
  if (!value) return '未设置截止时间';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '未设置截止时间';
  return date.toLocaleString('zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false });
}

function formatActivityTime(value: string, referenceMs: number): string {
  const time = new Date(value).getTime();
  if (Number.isNaN(time)) return '';
  const delta = Math.max(0, referenceMs - time);
  if (delta < 60_000) return '刚刚';
  if (delta < 3_600_000) return `${Math.floor(delta / 60_000)} 分钟前`;
  if (delta < 86_400_000) return `${Math.floor(delta / 3_600_000)} 小时前`;
  if (delta < 7 * 86_400_000) return `${Math.floor(delta / 86_400_000)} 天前`;
  return formatDateTime(value);
}

function activityTone(action: string): string {
  if (action === 'task.accepted') return 'success';
  if (action === 'task.rejected' || action === 'task.cancelled') return 'danger';
  if (action === 'task.submitted' || action === 'task.member_removed') return 'warning';
  if (action === 'task.transferred' || action === 'task.reopened') return 'violet';
  if (action === 'task.assigned' || action === 'task.claimed') return 'indigo';
  return 'neutral';
}

function taskAssigneeLabel(task: DashboardTask): string {
  return task.assignee?.display_name || task.assignee?.username || '未分派';
}

function DashboardSkeleton() {
  return <div className="dashboard-loading" aria-busy="true" aria-label="正在加载工作台数据">
    <div className="dashboard-skeleton-metrics">{Array.from({ length: 5 }, (_, index) => <div className="dashboard-skeleton-card" key={index}><span /><span /><span /></div>)}</div>
    <div className="dashboard-skeleton-panels"><div className="dashboard-skeleton-panel"><span /><span /><span /><span /></div><div className="dashboard-skeleton-panel"><span /><span /><span /></div></div>
    <span className="visually-hidden" role="status">正在加载工作台数据…</span>
  </div>;
}

export default function Dashboard({
  api, displayName, notice = '', pageError = '', onOpenTask, onOpenTasks, onOpenProjects, onSessionExpired, refreshSignal = '', refreshIntervalMs = 60_000,
}: Props) {
  const [data, setData] = useState<DashboardData | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState('');
  const [deadlineTab, setDeadlineTab] = useState<DeadlineTab>('due_soon');
  const [showAllActivity, setShowAllActivity] = useState(false);
  const requestRef = useRef(0);
  const dataRef = useRef<DashboardData | null>(null);
  dataRef.current = data;

  const load = useCallback(async (silent = false) => {
    const requestId = ++requestRef.current;
    if (silent && dataRef.current) setRefreshing(true);
    else setLoading(true);
    setError('');
    try {
      const next = await api.getDashboard();
      if (requestRef.current !== requestId) return;
      setData(next);
    } catch (failure) {
      if (requestRef.current !== requestId) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setError(taskErrorText(failure, '无法加载工作台数据，请稍后重试。'));
    } finally {
      if (requestRef.current === requestId) {
        setLoading(false);
        setRefreshing(false);
      }
    }
  }, [api, onSessionExpired]);

  useEffect(() => {
    void load();
    return () => { requestRef.current += 1; };
  }, [load]);

  useEffect(() => {
    if (!refreshSignal) return;
    void load(true);
  }, [refreshSignal, load]);

  useEffect(() => {
    const refreshIfVisible = () => {
      if (document.visibilityState === 'visible') void load(true);
    };
    const timer = window.setInterval(refreshIfVisible, Math.max(15_000, refreshIntervalMs));
    window.addEventListener('focus', refreshIfVisible);
    document.addEventListener('visibilitychange', refreshIfVisible);
    return () => {
      window.clearInterval(timer);
      window.removeEventListener('focus', refreshIfVisible);
      document.removeEventListener('visibilitychange', refreshIfVisible);
    };
  }, [load, refreshIntervalMs]);

  const header = <header className="dashboard-heading">
    <div>
      <h3>你好，{displayName}</h3>
    </div>
    <div className="dashboard-heading-actions">
      {data && <span className="dashboard-updated" title={formatDateTime(data.generated_at)} aria-live="polite"><Clock3 size={12} aria-hidden="true" />更新于 {formatUpdatedAt(data.generated_at)}</span>}
      <button type="button" className="secondary compact dashboard-refresh" disabled={loading || refreshing} onClick={() => { void load(true); }}><RefreshCw size={13} className={refreshing ? 'is-spinning' : undefined} aria-hidden="true" />{refreshing ? '刷新中…' : '刷新'}</button>
    </div>
  </header>;

  if (loading && !data) {
    return <div className="dashboard-view">{header}<DashboardSkeleton /></div>;
  }

  if (!data) {
    return <div className="dashboard-view">{header}{pageError && <p className="error dashboard-app-error" role="alert">{pageError}</p>}{notice && <p className="notice dashboard-notice" role="status">{notice}</p>}<section className="dashboard-panel dashboard-fatal" role="alert">
      <span className="dashboard-fatal-icon" aria-hidden="true"><CircleAlert size={20} /></span>
      <h4>暂时无法加载工作台</h4>
      <p>{error || '无法获取概览数据，请稍后重试。'}</p>
      {error && <button type="button" className="secondary compact" onClick={() => { void load(); }} disabled={loading}><RefreshCw size={13} aria-hidden="true" />重新加载</button>}
    </section></div>;
  }

  const { overview } = data;
  const byStatus = overview.by_status;
  const referenceMs = Date.parse(data.generated_at) || Date.now();
  const statusTotal = byStatus.pending + byStatus.in_progress + byStatus.pending_acceptance;
  const finishedTotal = byStatus.completed + byStatus.cancelled;
  const metrics = [
    { key: 'unfinished', label: '未完成任务', value: overview.unfinished, hint: overview.project_count > 0 ? `来自 ${overview.project_count} 个可访问项目` : '暂无可访问的未归档项目', icon: ListTodo, tone: 'indigo' },
    { key: 'due-soon', label: '即将到期', value: overview.due_soon, hint: '未来 24 小时内到期', icon: Clock3, tone: 'amber' },
    { key: 'overdue', label: '已逾期', value: overview.overdue, hint: overview.overdue > 0 ? '建议优先跟进处理' : '目前没有逾期任务', icon: CircleAlert, tone: 'rose' },
    { key: 'my-todo', label: '我的待办', value: overview.my_todo, hint: '由我负责的未完成任务', icon: UserRoundCheck, tone: 'sky' },
    { key: 'my-review', label: '待我验收', value: overview.my_review, hint: '等待我确认结果', icon: CircleCheck, tone: 'teal' },
  ];
  const statusRows: Array<{ key: 'pending' | 'in_progress' | 'pending_acceptance'; label: string; count: number }> = [
    { key: 'pending', label: '待处理', count: byStatus.pending },
    { key: 'in_progress', label: '处理中', count: byStatus.in_progress },
    { key: 'pending_acceptance', label: '待验收', count: byStatus.pending_acceptance },
  ];
  const activeTasks = deadlineTab === 'overdue' ? data.overdue : data.due_soon;
  const activeCount = deadlineTab === 'overdue' ? overview.overdue : overview.due_soon;
  const activityPreview = showAllActivity ? data.activities : data.activities.slice(0, 8);

  return <div className="dashboard-view">
    {header}
    {pageError && <p className="error dashboard-app-error" role="alert">{pageError}</p>}
    {notice && <p className="notice dashboard-notice" role="status">{notice}</p>}
    {error && <div className="dashboard-inline-error" role="alert"><CircleAlert size={15} aria-hidden="true" /><span>{error} 当前仍显示上次加载的数据。</span><button type="button" className="link-button" onClick={() => { void load(true); }} disabled={refreshing}>重试</button></div>}

    <section className="dashboard-metrics" aria-label="任务概览">
      {metrics.map(metric => {
        const Icon = metric.icon;
        return <article className={`dashboard-metric metric-${metric.tone}`} key={metric.key}>
          <div className="dashboard-metric-top"><span className="dashboard-metric-label">{metric.label}</span><span className="dashboard-metric-icon" aria-hidden="true"><Icon size={16} strokeWidth={1.9} /></span></div>
          <strong className="dashboard-metric-value">{metric.value}</strong>
          <span className="dashboard-metric-hint" title={metric.hint}>{metric.hint}</span>
        </article>;
      })}
    </section>

    <div className="dashboard-primary-grid">
      <section className="dashboard-panel deadline-panel" aria-labelledby="dashboard-deadline-title">
        <div className="dashboard-panel-heading">
          <h4 id="dashboard-deadline-title"><Clock3 size={16} aria-hidden="true" />截止关注</h4>
          <div className="deadline-tabs" role="tablist" aria-label="截止任务范围">
            <button type="button" role="tab" id="deadline-tab-due-soon" aria-selected={deadlineTab === 'due_soon'} aria-controls="dashboard-deadline-list" className={deadlineTab === 'due_soon' ? 'active' : ''} onClick={() => setDeadlineTab('due_soon')}>即将到期<span>{overview.due_soon}</span></button>
            <button type="button" role="tab" id="deadline-tab-overdue" aria-selected={deadlineTab === 'overdue'} aria-controls="dashboard-deadline-list" className={deadlineTab === 'overdue' ? 'active' : ''} onClick={() => setDeadlineTab('overdue')}>已逾期<span>{overview.overdue}</span></button>
          </div>
        </div>
        <div id="dashboard-deadline-list" role="tabpanel" aria-labelledby={deadlineTab === 'overdue' ? 'deadline-tab-overdue' : 'deadline-tab-due-soon'} className="deadline-list">
          {activeTasks.length === 0 ? <div className="dashboard-empty">
            <span className="dashboard-empty-icon" aria-hidden="true">{deadlineTab === 'overdue' ? <CircleCheck size={21} /> : <Inbox size={21} />}</span>
            <strong>{deadlineTab === 'overdue' ? '目前没有逾期任务' : '未来 24 小时没有到期任务'}</strong>
            <span>{deadlineTab === 'overdue' ? '可访问项目中暂无超过截止时间且未完成的任务。' : '有明确截止时间的任务临近到期时，会出现在这里。'}</span>
          </div> : <>
            {activeTasks.map(task => {
              const relative = deadlineRelative(task.due_at, referenceMs);
              return <button type="button" className={`deadline-row deadline-row-${deadlineTab}`} key={task.id} onClick={() => onOpenTask(task.id)} aria-label={`打开任务 ${task.number}：${task.title}`}>
                <span className="deadline-row-mark" aria-hidden="true">{deadlineTab === 'overdue' ? <CircleAlert size={16} /> : <Clock3 size={16} />}</span>
                <span className="deadline-row-main">
                  <strong title={task.title}>{task.title}</strong>
                  <span className="deadline-row-details"><span className="deadline-row-meta"><span className="mono-ref">{task.number || '任务'}</span><span className="meta-separator">·</span><span className="meta-project">{task.project_name || '未知项目'}</span><span className="meta-separator">·</span><span>{taskAssigneeLabel(task)}</span></span>
                  <span className="deadline-row-tags"><span className={`task-status ${taskStatusClass(task)}`}>{taskStatusLabel(task)}</span><span className={`task-priority ${taskPriorityClass(task.priority)}`}>{taskPriorityLabel(task.priority)}</span></span></span>
                </span>
                <span className="deadline-row-time">
                  <strong>{relative?.text || (deadlineTab === 'overdue' ? '已逾期' : '即将到期')}</strong>
                  <small>{formatCompactDeadline(task.due_at)}</small>
                </span>
              </button>;
            })}
            {activeCount > activeTasks.length && <p className="dashboard-list-note">当前显示 {activeTasks.length} 项，共 {activeCount} 项；可前往项目查看其他任务。</p>}
          </>}
        </div>
      </section>

      <section className="dashboard-panel status-panel" aria-labelledby="dashboard-status-title">
        <div className="dashboard-panel-heading">
          <h4 id="dashboard-status-title"><ChartNoAxesColumn size={16} aria-hidden="true" />任务状态分布</h4>
          <span className="dashboard-total-chip">共 {overview.unfinished} 项</span>
        </div>
        {statusTotal === 0 ? <div className="dashboard-empty status-empty">
          <span className="dashboard-empty-icon" aria-hidden="true"><CircleCheck size={21} /></span>
          <strong>目前没有未完成任务</strong>
          <span>{overview.project_count > 0 ? '新任务创建后会在这里按状态汇总。' : '加入项目后，这里会显示你可查看的任务进展。'}</span>
        </div> : <div className="status-bars">
          {statusRows.map(row => {
            const percent = statusTotal > 0 ? Math.round((row.count / statusTotal) * 100) : 0;
            return <div className="status-bar-row" key={row.key}>
              <div className="status-bar-label"><span><i className={`status-swatch swatch-${row.key}`} aria-hidden="true" />{row.label}</span><strong>{row.count}<small>{percent}%</small></strong></div>
              <div className="status-bar-track" role="progressbar" aria-label={`${row.label}任务占比`} aria-valuemin={0} aria-valuemax={statusTotal} aria-valuenow={row.count}><span className={`status-bar-fill fill-${row.key}`} style={{ width: `${percent}%` }} /></div>
            </div>;
          })}
        </div>}
        <div className="status-panel-footer">
          <div><span>未分派</span><strong>{overview.unassigned}</strong></div>
          <div><span>已结束</span><strong>{finishedTotal}<small>完成 {byStatus.completed} · 取消 {byStatus.cancelled}</small></strong></div>
        </div>
        <div className="dashboard-panel-actions">
          <button type="button" className="link-button" onClick={onOpenTasks}>打开我的待办 <ArrowUpRight size={13} aria-hidden="true" /></button>
          <button type="button" className="link-button" onClick={onOpenProjects}>浏览项目 <ArrowUpRight size={13} aria-hidden="true" /></button>
        </div>
      </section>
    </div>

    <section className="dashboard-panel activity-panel" aria-labelledby="dashboard-activity-title">
      <div className="dashboard-panel-heading">
        <h4 id="dashboard-activity-title"><Activity size={16} aria-hidden="true" />协作动态</h4>
        {data.activities.length > 0 && <span className="dashboard-total-chip">最近 {data.activities.length} 条</span>}
      </div>
      {data.activities.length === 0 ? <div className="dashboard-empty activity-empty">
        <span className="dashboard-empty-icon" aria-hidden="true"><Activity size={21} /></span>
        <strong>暂无协作动态</strong>
        <span>项目内任务被分派、转派或发生状态变化后，会显示在这里。</span>
      </div> : <>
        <div className="activity-list">
          {activityPreview.map(entry => <ActivityRow key={entry.id} entry={entry} referenceMs={referenceMs} onOpenTask={onOpenTask} />)}
        </div>
        {data.activities.length > 8 && <button type="button" className="activity-more secondary compact" onClick={() => setShowAllActivity(value => !value)}><ChevronDown size={14} className={showAllActivity ? 'chevron-up' : undefined} aria-hidden="true" />{showAllActivity ? '收起较早动态' : `查看更早动态（还有 ${data.activities.length - 8} 条）`}</button>}
      </>}
    </section>
  </div>;
}

function ActivityRow({ entry, referenceMs, onOpenTask }: { entry: DashboardActivity; referenceMs: number; onOpenTask: (taskId: string) => void }) {
  const Icon = activityIcons[entry.action] || Activity;
  const description = describeTaskHistory({ action: entry.action, details: entry.details });
  const timestamp = formatActivityTime(entry.created_at, referenceMs);
  return <button type="button" className="activity-row" onClick={() => onOpenTask(entry.task_id)} aria-label={`打开任务 ${entry.task_number}：${entry.task_title}`}>
    <span className={`activity-icon activity-${activityTone(entry.action)}`} aria-hidden="true"><Icon size={15} strokeWidth={1.9} /></span>
    <span className="activity-body">
      <span className="activity-sentence"><strong>{entry.actor_name}</strong> {description.text}</span>
      <span className="activity-task"><span className="mono-ref">{entry.task_number || '任务'}</span><span className="activity-task-title" title={entry.task_title}>{entry.task_title}</span></span>
      {description.note && <span className="activity-note" title={description.note}>{description.note}</span>}
    </span>
    <span className="activity-time"><span>{entry.project_name}</span><time dateTime={entry.created_at} title={formatDateTime(entry.created_at)}>{timestamp}</time></span>
  </button>;
}
