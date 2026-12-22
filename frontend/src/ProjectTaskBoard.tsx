import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  closestCorners, DndContext, DragOverlay, KeyboardSensor, PointerSensor, useDraggable, useDroppable,
  useSensor, useSensors, type DragEndEvent, type DragOverEvent, type DragStartEvent,
} from '@dnd-kit/core';
import { CalendarClock, CheckCheck, CircleAlert, Clock3, Ellipsis, GripVertical, Inbox, ListTree, Play, RotateCcw, Send, UserCheck, UserRound, X } from 'lucide-react';
import { ApiError, Task, TaskListParams, TaskPriority, TaskSort, TaskStatus, TasksApi } from './api';
import {
  boardActionLabels, boardDropIntent, boardMenuActions, boardStatusesForFilter,
  type BoardDialogMode, type BoardDirectAction, type BoardMenuAction,
} from './taskBoardModel';
import {
  deadlineRelative, deadlineReminderHint, failureStatus, formatTaskDue, fromDateTimeLocal,
  taskDeadlineState, taskErrorText, taskPriorityClass, taskPriorityLabel, taskStatusLabel, taskStatusLabels, toDateTimeLocal,
} from './taskPresentation';
import { summarizeTaskChecklists, taskChecklistsFrom } from './TaskChecklists';
import { useCurrentTime } from './useCurrentTime';
import { hasTaskTaxonomyFilter, taskTaxonomyQuery, type TaskTaxonomySelection } from './taskTaxonomy';
import './task-board.css';

const boardPageSize = 20;

export type BoardScrollSnapshot = {
  horizontal: number;
  page: number;
  columns: Record<string, number>;
};

type ChecklistSubmitPrompt = {
  task: Task;
  checklistCount: number;
  totalItems: number;
  completedItems: number;
  unfinishedItems: number;
};

type DirectActionOptions = {
  skipChecklistWarning?: boolean;
};

type ColumnState = {
  items: Task[];
  total: number;
  page: number;
  loading: boolean;
  loadingMore: boolean;
  initialized: boolean;
  error: string;
};

type Props = {
  api: TasksApi;
  projectId: string;
  projectArchived: boolean;
  currentUserId: string;
  query: string;
  statusFilter: '' | 'all' | TaskStatus;
  priority: '' | TaskPriority;
  assigneeFilter: string;
  taxonomy: TaskTaxonomySelection;
  sort: TaskSort;
  refreshKey: number;
  scrollSnapshot: { current: BoardScrollSnapshot | null };
  onOpenTask: (taskId: string) => void;
  onRefresh: () => void;
  onChanged?: () => void;
  onNotice: (message: string) => void;
  onSessionExpired: () => void;
};

function columnId(status: TaskStatus): string {
  return `board-column-${status}`;
}

function isColumnId(value: unknown): value is string {
  return typeof value === 'string' && value.startsWith('board-column-');
}

function statusFromColumn(value: unknown): TaskStatus | null {
  if (!isColumnId(value)) return null;
  const candidate = value.slice('board-column-'.length);
  return boardStatusesForFilter('all').includes(candidate as TaskStatus) ? candidate as TaskStatus : null;
}

function staleFailure(failure: unknown): boolean {
  const status = failureStatus(failure);
  if (status === 409 || status === 403 || status === 404) return true;
  return failure instanceof ApiError && Boolean(failure.code && ['task_conflict', 'invalid_task_transition', 'task_not_assignable', 'task_already_assigned'].includes(failure.code));
}

function staleMessage(failure: unknown): string {
  if (failureStatus(failure) === 409 || (failure instanceof ApiError && failure.code === 'task_conflict')) {
    return '任务已被其他人修改，已刷新看板，请确认最新状态后重试。';
  }
  return taskErrorText(failure, '任务状态已发生变化，已刷新看板，请重试。');
}

function columnEmptyText(filtersActive: boolean): string {
  return filtersActive ? '没有符合筛选条件的任务' : '暂无任务';
}

type BoardCardProps = {
  task: Task;
  now: number;
  onOpen: (task: Task) => void;
  onOpenMenu: (task: Task, trigger: HTMLButtonElement) => void;
  onDragStart: () => void;
};

type CardGroup = { task: Task; children: Task[] };

// Keep pagination and status totals on the server's original rows. Only move a
// child into its parent once both are present in the current filtered results.
function groupBoardCards(statuses: TaskStatus[], columns: Partial<Record<TaskStatus, ColumnState>>) {
  const parents = new Map<string, CardGroup>();
  const groups = new Map<TaskStatus, CardGroup[]>();
  for (const status of statuses) {
    for (const task of columns[status]?.items ?? []) {
      if (!task.parent && !task.parent_task_id) parents.set(task.id, { task, children: [] });
    }
  }
  for (const status of statuses) {
    const cards: CardGroup[] = [];
    for (const task of columns[status]?.items ?? []) {
      const parent = parents.get(task.parent?.id ?? task.parent_task_id ?? '');
      if (parent) parent.children.push(task);
      else cards.push(parents.get(task.id) ?? { task, children: [] });
    }
    groups.set(status, cards);
  }
  return groups;
}

type BoardGroupProps = BoardCardProps & {
  subtasks?: Task[];
  busyTaskId: string;
  menuTaskId: string;
};

function BoardCard({ task, now, subtasks, busyTaskId, menuTaskId, onOpen, onOpenMenu, onDragStart }: BoardGroupProps) {
  const busy = task.id === busyTaskId;
  const actionsOpen = task.id === menuTaskId;
  const { attributes, listeners, setNodeRef, setActivatorNodeRef, isDragging } = useDraggable({
    id: `board-task-${task.id}`,
    data: { task },
    disabled: task.project_archived || busy,
  });
  const deadlineState = taskDeadlineState(task, now);
  const overdue = deadlineState === 'overdue';
  const dueSoon = deadlineState === 'due_soon';
  const relative = dueSoon ? deadlineRelative(task.due_at, now)?.text ?? '' : '';
  const actions = boardMenuActions(task);
  const tools = <div className="board-card-tools">
        {!task.project_archived && <button type="button" className="board-card-tool board-drag-handle" aria-label={`拖动任务 ${task.number} 更换状态`} title="拖到其他列以更新任务状态" disabled={busy} ref={setActivatorNodeRef} {...attributes} {...listeners} onPointerDown={event => { onDragStart(); listeners?.onPointerDown?.(event); }}><GripVertical size={14} aria-hidden="true" /></button>}
        {actions.length > 0 && <button type="button" className="board-card-tool" aria-label={`任务 ${task.number} 快捷操作`} aria-haspopup="menu" aria-expanded={actionsOpen} disabled={busy} onClick={event => onOpenMenu(task, event.currentTarget)}><Ellipsis size={15} aria-hidden="true" /></button>}
      </div>;
  if (!subtasks) return <article ref={setNodeRef} className={`board-child${isDragging ? ' is-dragging' : ''}`} data-task-id={task.id} data-task-status={task.status}>
    <div className="board-card-top"><span className="task-number">{task.number}</span>{tools}</div>
    <button type="button" className="board-child-open" aria-label={`打开任务 ${task.number}：${task.title}`} onClick={() => onOpen(task)} disabled={busy}>
      <strong>{task.title}</strong>
      <span>{taskStatusLabel(task)} · {task.assignee?.display_name ?? '未分派'}{overdue ? ' · 已超期' : dueSoon ? ' · 即将截止' : ''}</span>
    </button>
  </article>;
  const progress = task.subtask_progress;
  const childTotal = progress?.total || subtasks.length;
  const childCompleted = progress?.completed ?? subtasks.filter(child => child.status === 'completed').length;
  return <article ref={setNodeRef} className={`board-card${isDragging ? ' is-dragging' : ''}${busy ? ' is-busy' : ''}${overdue ? ' is-overdue' : ''}`} data-task-id={task.id} data-task-status={task.status}>
    <div className="board-card-top">
      <span className="task-number">{task.number}</span>
      {task.category && <span className="task-category-chip">{task.category.name}</span>}
      {overdue && <span className="board-card-flag is-overdue"><CircleAlert size={11} aria-hidden="true" />已超期</span>}
      {dueSoon && <span className="board-card-flag is-due-soon"><Clock3 size={11} aria-hidden="true" />即将截止</span>}
      {tools}
    </div>
    {task.parent && <span className="task-parent-chip board-card-parent" title={`父任务：${task.parent.number} ${task.parent.title}`}>父任务 {task.parent.number}</span>}
    <button type="button" className="board-card-open" aria-label={`打开任务 ${task.number}：${task.title}`} onClick={() => onOpen(task)} disabled={busy}>
      <strong>{task.title}</strong>
    </button>
    {childTotal > 0 && <button type="button" className="board-card-subtasks" onClick={() => onOpen(task)} title="打开父任务查看全部子任务">
      <ListTree size={13} aria-hidden="true" />子任务 {childCompleted}/{childTotal}
    </button>}
    {subtasks.length > 0 && <div className="board-children" role="group" aria-label={`${task.number} 的子任务`}>
      {subtasks.map(child => <BoardCard key={child.id} task={child} now={now} busyTaskId={busyTaskId} menuTaskId={menuTaskId} onOpen={onOpen} onOpenMenu={onOpenMenu} onDragStart={onDragStart} />)}
    </div>}
    {task.labels && task.labels.length > 0 && <div className="task-label-row board-card-labels" aria-label="任务标签">{task.labels.map(label => <span className="task-label-chip" key={label.id}>{label.name}</span>)}</div>}
    {task.due_at && <div className={`board-card-due${overdue ? ' overdue' : dueSoon ? ' due-soon' : ''}`}>
      <CalendarClock size={12} aria-hidden="true" />
      <time dateTime={task.due_at ?? undefined}>{task.due_at ? formatTaskDue(task) : '未设置截止时间'}</time>
      {dueSoon && relative && <small>{relative}</small>}
    </div>}
    <footer className="board-card-footer">
      {task.assignee ? <span className="board-card-assignee" title={`负责人：${task.assignee.display_name}${!task.assignee.active ? '（账号已停用）' : ''}`}><span className="avatar avatar-small">{task.assignee.display_name.slice(0, 1).toUpperCase() || '?'}</span><span>{task.assignee.display_name}</span></span> : <span className="board-card-unassigned"><UserRound size={13} aria-hidden="true" />未分派</span>}
      <span className={`task-priority board-card-priority ${taskPriorityClass(task.priority)}`}>{taskPriorityLabel(task.priority)}</span>
    </footer>
    {busy && <span className="board-card-busy" role="status">正在更新…</span>}
  </article>;
}

function BoardCardOverlay({ task, now }: { task: Task; now: number }) {
  const overdue = taskDeadlineState(task, now) === 'overdue';
  return <article className={`board-card board-drag-overlay${overdue ? ' is-overdue' : ''}`}>
    <div className="board-card-top"><span className="task-number">{task.number}</span>{task.parent && <span className="task-parent-chip">父任务 {task.parent.number}</span>}<GripVertical size={14} aria-hidden="true" /></div>
    <strong className="board-drag-title">{task.title}</strong>
    {task.labels && task.labels.length > 0 && <div className="task-label-row" aria-label="任务标签">{task.labels.map(label => <span className="task-label-chip" key={label.id}>{label.name}</span>)}</div>}
    <footer className="board-card-footer">{task.assignee ? <span className="board-card-assignee"><span className="avatar avatar-small">{task.assignee.display_name.slice(0, 1).toUpperCase() || '?'}</span><span>{task.assignee.display_name}</span></span> : <span className="board-card-unassigned"><UserRound size={13} aria-hidden="true" />未分派</span>}<span className={`task-priority board-card-priority ${taskPriorityClass(task.priority)}`}>{taskPriorityLabel(task.priority)}</span></footer>
  </article>;
}

type ColumnProps = {
  status: TaskStatus;
  state?: ColumnState;
  cards: CardGroup[];
  now: number;
  filtersActive: boolean;
  activeTask: Task | null;
  overStatus: TaskStatus | null;
  projectArchived: boolean;
  busyTaskId: string;
  menuTaskId: string;
  onOpenTask: (task: Task) => void;
  onOpenMenu: (task: Task, trigger: HTMLButtonElement) => void;
  onTaskPointerDown: () => void;
  onLoadMore: (status: TaskStatus) => void;
  onRetry: (status: TaskStatus) => void;
};

function BoardColumn({ status, state, cards, now, filtersActive, activeTask, overStatus, projectArchived, busyTaskId, menuTaskId, onOpenTask, onOpenMenu, onTaskPointerDown, onLoadMore, onRetry }: ColumnProps) {
  const { setNodeRef, isOver } = useDroppable({ id: columnId(status), data: { status } });
  const label = taskStatusLabels[status];
  const dropIntent = activeTask ? boardDropIntent(activeTask, status, projectArchived) : null;
  const canReceive = dropIntent?.kind === 'direct' || dropIntent?.kind === 'dialog';
  const feedback = activeTask && overStatus === status ? dropIntent : null;
  const feedbackClass = feedback?.kind === 'invalid' ? ' cannot-drop' : feedback && feedback.kind !== 'noop' ? ' can-drop' : '';
  const titleId = `board-column-title-${status}`;
  const items = state?.items ?? [];
  const remaining = Math.max(0, (state?.total ?? 0) - items.length);
  return <section ref={setNodeRef} className={`board-column board-column-${status}${canReceive ? ' can-drop' : ''}${isOver ? ' is-over' : ''}${feedbackClass}`} data-board-column={status} aria-labelledby={titleId} aria-busy={state?.loading || state?.loadingMore || undefined}>
    <header className="board-column-header">
      <div className="board-column-title"><span className="board-column-dot" aria-hidden="true" /><h5 id={titleId}>{label}</h5>{state?.loading && items.length === 0 ? <span className="board-column-count" aria-label="正在统计">…</span> : <span className="board-column-count" aria-label={`${label}任务数量`}>{state?.total ?? 0}</span>}</div>
      <p>{status === 'pending' ? '待分派与尚未开始' : status === 'in_progress' ? '负责人正在处理' : status === 'pending_acceptance' ? '等待确认处理结果' : status === 'completed' ? '已经验收通过' : '不再继续处理的任务'}</p>
    </header>
    <div className="board-column-cards" role="list" aria-label={`${label}任务`}>
      {state?.loading && items.length === 0 && <div className="board-column-state" role="status"><span className="board-loading-dot" aria-hidden="true" />正在加载任务…</div>}
      {!state?.loading && state?.error && items.length === 0 && <div className="board-column-state board-column-error"><CircleAlert size={16} aria-hidden="true" /><span>{state.error}</span><button type="button" className="secondary compact" onClick={() => onRetry(status)}>重新加载</button></div>}
      {!state?.loading && !state?.error && cards.length === 0 && <div className="board-column-state">
        <Inbox size={20} aria-hidden="true" />
        <span>{items.length ? `${items.length} 项子任务已显示在父卡片中` : projectArchived || filtersActive ? columnEmptyText(filtersActive) : '拖入卡片以更新状态'}</span>
      </div>}
      {cards.map(({ task, children }) => <div key={task.id} role="listitem">
        <BoardCard task={task} subtasks={children} now={now} busyTaskId={busyTaskId} menuTaskId={menuTaskId} onOpen={onOpenTask} onOpenMenu={onOpenMenu} onDragStart={onTaskPointerDown} />
      </div>)}
      {remaining > 0 && !state?.loading && <div className="board-column-more">
        {state?.error && <p className="board-more-error" role="alert">{state.error}</p>}
        <button type="button" className="secondary compact" disabled={state?.loadingMore} onClick={() => onLoadMore(status)}>{state?.loadingMore ? '正在加载…' : `加载更多（还有 ${remaining} 项）`}</button>
      </div>}
    </div>
    {feedbackClass && feedback && feedback.kind !== 'noop' && <div className={`board-drop-message${feedback.kind === 'invalid' ? ' invalid' : ''}`} role="status">{feedback.kind === 'invalid' ? feedback.reason : feedback.kind === 'direct' ? (feedback.action === 'start' ? '松开以开始处理' : '松开以提交验收') : feedback.mode === 'accept' ? '松开以验收' : feedback.mode === 'reject' ? '松开以退回' : feedback.mode === 'reopen' ? '松开以重新打开' : '松开以取消任务'}</div>}
  </section>;
}

const dialogCopy: Record<BoardDialogMode, { eyebrow: string; hint: string; noteLabel: string; placeholder: string; confirm: string }> = {
  accept: { eyebrow: '验收通过', hint: '确认负责人提交的处理结果已满足要求。验收后任务将标记为已完成。', noteLabel: '验收说明（可选）', placeholder: '可补充验收结论或后续注意事项', confirm: '确认验收通过' },
  reject: { eyebrow: '验收退回', hint: '退回后任务将回到处理中，由当前负责人继续处理。请说明需要修正的问题。', noteLabel: '退回原因', placeholder: '请说明未通过验收的具体原因和需要修改的内容', confirm: '确认退回' },
  reopen: { eyebrow: '重新打开', hint: '任务将回到待处理。若原负责人仍是有效项目成员则继续由其负责，否则任务回到未分派。', noteLabel: '重开说明（可选）', placeholder: '可补充重新打开的原因或后续目标', confirm: '确认重新打开' },
  cancel: { eyebrow: '取消任务', hint: '取消后任务将变为已取消，不再作为未完成任务处理；后续可由创建人或管理员重新打开。', noteLabel: '取消说明（可选）', placeholder: '可说明取消原因', confirm: '确认取消任务' },
};

function BoardActionDialog({ mode, api, task, onClose, onSaved, onStale, onSessionExpired }: {
  mode: BoardDialogMode;
  api: TasksApi;
  task: Task;
  onClose: () => void;
  onSaved: (task: Task, message: string) => void;
  onStale: (failure: unknown) => void;
  onSessionExpired: () => void;
}) {
  const copy = dialogCopy[mode];
  const [message, setMessage] = useState('');
  const [dueAt, setDueAt] = useState(toDateTimeLocal(task.due_at));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const originalDue = toDateTimeLocal(task.due_at);
  const dueChanged = mode === 'reopen' && dueAt.trim() !== originalDue;
  const parsedDue = fromDateTimeLocal(dueAt);
  const reminderHint = dueChanged && parsedDue !== undefined ? deadlineReminderHint(parsedDue, { action: 'reopen' }) : '';

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (busy) return;
    setError('');
    const cleanMessage = message.trim();
    if (mode === 'reject' && !cleanMessage) { setError('请填写退回原因。'); return; }
    if ([...cleanMessage].length > 2000) { setError(`${mode === 'reject' ? '退回原因' : '说明'}不能超过 2000 个字符。`); return; }
    if (dueChanged && parsedDue === undefined) { setError('请输入有效的截止时间。'); return; }
    setBusy(true);
    try {
      if (mode === 'accept') {
        const updated = await api.acceptTask(task.id, { note: cleanMessage, version: task.version });
        onSaved(updated, `任务 ${task.number} 已验收通过。`);
      } else if (mode === 'reject') {
        const updated = await api.rejectTask(task.id, { reason: cleanMessage, version: task.version });
        onSaved(updated, `任务 ${task.number} 已退回，交由 ${updated.assignee?.display_name ?? '当前负责人'} 继续处理。`);
      } else if (mode === 'cancel') {
        const updated = await api.cancelTask(task.id, { note: cleanMessage, version: task.version });
        onSaved(updated, `任务 ${task.number} 已取消。`);
      } else {
        const input = dueChanged ? { note: cleanMessage, version: task.version, due_at: parsedDue ?? null } : { note: cleanMessage, version: task.version };
        const updated = await api.reopenTask(task.id, input);
        onSaved(updated, updated.assignee ? `任务 ${task.number} 已重新打开。` : `任务 ${task.number} 已重新打开，原负责人已不在项目中，任务回到未分派。`);
      }
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (staleFailure(failure)) { onStale(failure); return; }
      setError(taskErrorText(failure, `${copy.confirm.replace(/^确认/, '')}失败，请重试。`));
    } finally {
      setBusy(false);
    }
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog project-dialog task-dialog board-action-dialog" role="dialog" aria-modal="true" aria-labelledby="board-action-title">
    <p className="eyebrow">{copy.eyebrow}</p><h4 id="board-action-title">{copy.eyebrow} {task.number}</h4>
    <p className="hint">{copy.hint}</p>
    <form className="compact-form" onSubmit={submit}>
      {mode === 'reopen' && <>
        <label>截止时间（可选）<input type="datetime-local" value={dueAt} disabled={busy} onChange={event => setDueAt(event.target.value)} /></label>
        <p className="hint">保持不变则沿用原截止时间；清空后重新打开的任务没有截止时间。</p>
        {reminderHint && <p className="hint deadline-reminder-hint">{reminderHint}</p>}
      </>}
      <label>{copy.noteLabel}<textarea rows={4} maxLength={2000} value={message} disabled={busy} autoFocus onChange={event => setMessage(event.target.value)} placeholder={copy.placeholder} /></label>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" className={mode === 'cancel' || mode === 'reject' ? 'danger-button' : undefined} disabled={busy}>{busy ? '正在处理…' : copy.confirm}</button></div>
    </form>
  </div></div>;
}

export default function ProjectTaskBoard({ api, projectId, projectArchived, query, statusFilter, priority, assigneeFilter, taxonomy, sort, refreshKey, scrollSnapshot, onOpenTask, onRefresh, onChanged, onNotice, onSessionExpired }: Props) {
  const now = useCurrentTime();
  const [columns, setColumns] = useState<Partial<Record<TaskStatus, ColumnState>>>({});
  const [activeTask, setActiveTask] = useState<Task | null>(null);
  const [overStatus, setOverStatus] = useState<TaskStatus | null>(null);
  const [busyTaskId, setBusyTaskId] = useState('');
  const [actionError, setActionError] = useState('');
  const [dialog, setDialog] = useState<{ task: Task; mode: BoardDialogMode } | null>(null);
  const [menu, setMenu] = useState<{ task: Task; top: number; left: number } | null>(null);
  const [submitPrompt, setSubmitPrompt] = useState<ChecklistSubmitPrompt | null>(null);
  const generation = useRef(0);
  const boardScrollRef = useRef<HTMLDivElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const restoredSnapshot = useRef(false);
  const visibleStatuses = useMemo(() => boardStatusesForFilter(statusFilter), [statusFilter]);
  const groupedCards = useMemo(() => groupBoardCards(visibleStatuses, columns), [visibleStatuses, columns]);
  const filtersActive = Boolean(query || statusFilter || priority || assigneeFilter || hasTaskTaxonomyFilter(taxonomy));
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 6 } }),
    useSensor(KeyboardSensor),
  );

  const requestParams = useCallback((status: TaskStatus, page: number): TaskListParams => {
    const params: TaskListParams = {
      query,
      status,
      priority,
      sort: sort === 'default' ? 'due_asc' : sort,
      ...taskTaxonomyQuery(taxonomy),
      page,
      pageSize: boardPageSize,
    };
    if (assigneeFilter === '__unassigned__') params.unassigned = true;
    else if (assigneeFilter) params.assignee_id = assigneeFilter;
    return params;
  }, [assigneeFilter, priority, query, sort, taxonomy]);

  const reportFailure = useCallback((failure: unknown, fallback: string): string => {
    if (failureStatus(failure) === 401) { onSessionExpired(); return ''; }
    if (staleFailure(failure)) {
      onRefresh();
      return staleMessage(failure);
    }
    return taskErrorText(failure, fallback);
  }, [onRefresh, onSessionExpired]);

  useEffect(() => {
    const current = ++generation.current;
    const empty = {} as Partial<Record<TaskStatus, ColumnState>>;
    for (const status of visibleStatuses) empty[status] = { items: [], total: 0, page: 1, loading: true, loadingMore: false, initialized: false, error: '' };
    setColumns(empty);
    setActionError('');
    setMenu(null);
    visibleStatuses.forEach(status => {
      api.listProjectTasks(projectId, requestParams(status, 1)).then(result => {
        if (generation.current !== current) return;
        setColumns(previous => ({ ...previous, [status]: { items: result.items, total: result.total, page: 1, loading: false, loadingMore: false, initialized: true, error: '' } }));
      }).catch(failure => {
        if (generation.current !== current) return;
        if (failureStatus(failure) === 401) { onSessionExpired(); return; }
        setColumns(previous => ({ ...previous, [status]: { items: [], total: 0, page: 1, loading: false, loadingMore: false, initialized: true, error: taskErrorText(failure, '无法加载此列任务。') } }));
      });
    });
    return () => { generation.current += 1; };
  }, [api, projectId, visibleStatuses, requestParams, refreshKey, onSessionExpired]);

  useEffect(() => {
    const snapshot = scrollSnapshot.current;
    if (!snapshot || restoredSnapshot.current || visibleStatuses.some(status => !columns[status]?.initialized)) return;
    restoredSnapshot.current = true;
    const frame = window.requestAnimationFrame(() => {
      const board = boardScrollRef.current;
      if (!board) return;
      board.scrollLeft = snapshot.horizontal;
      board.querySelectorAll<HTMLElement>('[data-board-column]').forEach(column => {
        const status = column.dataset.boardColumn;
        if (status && snapshot.columns[status]) column.querySelector<HTMLElement>('.board-column-cards')!.scrollTop = snapshot.columns[status];
      });
      const content = board.closest<HTMLElement>('.workspace-content');
      if (content) content.scrollTop = snapshot.page;
    });
    return () => window.cancelAnimationFrame(frame);
  }, [columns, scrollSnapshot, visibleStatuses]);

  useEffect(() => {
    if (!menu) return;
    menuRef.current?.querySelector<HTMLButtonElement>('[role="menuitem"]')?.focus();
    const closeOnOutside = (event: PointerEvent) => {
      if (event.target instanceof Element && event.target.closest('.board-action-menu')) return;
      setMenu(null);
    };
    const closeOnKey = (event: KeyboardEvent) => { if (event.key === 'Escape') setMenu(null); };
    const close = () => setMenu(null);
    window.addEventListener('pointerdown', closeOnOutside);
    window.addEventListener('keydown', closeOnKey);
    window.addEventListener('resize', close);
    boardScrollRef.current?.addEventListener('scroll', close);
    return () => {
      window.removeEventListener('pointerdown', closeOnOutside);
      window.removeEventListener('keydown', closeOnKey);
      window.removeEventListener('resize', close);
      boardScrollRef.current?.removeEventListener('scroll', close);
    };
  }, [menu]);

  function rememberScroll() {
    const board = boardScrollRef.current;
    if (!board) return;
    const positions: Record<string, number> = {};
    board.querySelectorAll<HTMLElement>('[data-board-column]').forEach(column => {
      const status = column.dataset.boardColumn;
      if (status) positions[status] = column.querySelector<HTMLElement>('.board-column-cards')?.scrollTop ?? 0;
    });
    scrollSnapshot.current = { horizontal: board.scrollLeft, page: board.closest<HTMLElement>('.workspace-content')?.scrollTop ?? 0, columns: positions };
  }

  function openTask(task: Task) {
    rememberScroll();
    onOpenTask(task.id);
  }

  async function runDirect(task: Task, action: BoardDirectAction, options: DirectActionOptions = {}) {
    if (busyTaskId) return;
    setBusyTaskId(task.id);
    setActionError('');
    onNotice('');
    try {
      if (action === 'submit' && !options.skipChecklistWarning) {
        let summary: ReturnType<typeof summarizeTaskChecklists> | null = null;
        try {
          if (api.listTaskChecklists) {
            summary = summarizeTaskChecklists(taskChecklistsFrom(await api.listTaskChecklists(task.id), task.id));
          } else if (task.checklists !== undefined) {
            summary = summarizeTaskChecklists(taskChecklistsFrom(task.checklists, task.id));
          }
        } catch (failure) {
          if (failureStatus(failure) === 401) { onSessionExpired(); return; }
          setActionError('无法检查清单状态，请重试提交验收。');
          return;
        }
        if (summary && summary.unfinishedItems > 0) {
          setSubmitPrompt({ task, ...summary });
          return;
        }
      }
      if (action === 'start') await api.startTask(task.id, { version: task.version });
      else if (action === 'submit') await api.submitTask(task.id, { version: task.version });
      else await api.claimTask(task.id, { version: task.version });
      onNotice(action === 'start' ? `任务 ${task.number} 已开始处理。` : action === 'submit' ? `任务 ${task.number} 已提交验收，等待创建人或管理员确认。` : `你已认领 ${task.number}，成为当前负责人。`);
      onRefresh();
      onChanged?.();
    } catch (failure) {
      const message = reportFailure(failure, action === 'start' ? '开始处理任务失败，请重试。' : action === 'submit' ? '提交验收失败，请重试。' : '认领任务失败，请重试。');
      if (message) setActionError(message);
    } finally {
      setBusyTaskId('');
    }
  }

  function confirmChecklistSubmit() {
    const pending = submitPrompt;
    if (!pending || busyTaskId) return;
    setSubmitPrompt(null);
    setActionError('');
    onNotice('');
    void runDirect(pending.task, 'submit', { skipChecklistWarning: true });
  }

  function handleMenuAction(task: Task, action: BoardMenuAction) {
    setMenu(null);
    if (action.kind === 'direct') void runDirect(task, action.action);
    else { setActionError(''); setDialog({ task, mode: action.mode }); }
  }

  function openMenu(task: Task, trigger: HTMLButtonElement) {
    const rect = trigger.getBoundingClientRect();
    const actions = boardMenuActions(task);
    const menuHeight = 42 + actions.length * 34;
    const width = 176;
    const left = Math.max(8, Math.min(window.innerWidth - width - 8, rect.right - width));
    const top = rect.bottom + 4 + menuHeight > window.innerHeight ? Math.max(8, rect.top - menuHeight - 4) : rect.bottom + 4;
    setMenu({ task, top, left });
  }

  function handleDragStart(event: DragStartEvent) {
    setActionError('');
    setActiveTask((event.active.data.current?.task as Task | undefined) ?? null);
  }

  function handleDragOver(event: DragOverEvent) {
    setOverStatus(statusFromColumn(event.over?.id));
  }

  function handleDragEnd(event: DragEndEvent) {
    const task = event.active.data.current?.task as Task | undefined;
    setActiveTask(null);
    setOverStatus(null);
    if (!task) return;
    const target = statusFromColumn(event.over?.id);
    if (!target) return;
    const intent = boardDropIntent(task, target, projectArchived);
    if (intent.kind === 'noop') return;
    if (intent.kind === 'invalid') { setActionError(`无法将 ${task.number} 移至「${taskStatusLabels[target]}」：${intent.reason}`); return; }
    setActionError('');
    if (intent.kind === 'direct') void runDirect(task, intent.action);
    else setDialog({ task, mode: intent.mode });
  }

  async function loadMore(status: TaskStatus) {
    const current = columns[status];
    if (!current || current.loading || current.loadingMore) return;
    const requestGeneration = generation.current;
    setColumns(previous => ({ ...previous, [status]: { ...current, loadingMore: true, error: '' } }));
    try {
      const result = await api.listProjectTasks(projectId, requestParams(status, current.page + 1));
      if (generation.current !== requestGeneration) return;
      setColumns(previous => {
        const latest = previous[status];
        if (!latest) return previous;
        const seen = new Set(latest.items.map(task => task.id));
        return { ...previous, [status]: { ...latest, items: [...latest.items, ...result.items.filter(task => !seen.has(task.id))], total: result.total, page: result.page, loadingMore: false, initialized: true, error: '' } };
      });
    } catch (failure) {
      if (generation.current !== requestGeneration) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setColumns(previous => {
        const latest = previous[status];
        return latest ? { ...previous, [status]: { ...latest, loadingMore: false, error: taskErrorText(failure, '加载更多任务失败，请重试。') } } : previous;
      });
    }
  }

  async function retryColumn(status: TaskStatus) {
    const requestGeneration = generation.current;
    setColumns(previous => {
      const latest = previous[status];
      return latest ? { ...previous, [status]: { ...latest, loading: true, error: '' } } : previous;
    });
    try {
      const result = await api.listProjectTasks(projectId, requestParams(status, 1));
      if (generation.current !== requestGeneration) return;
      setColumns(previous => ({ ...previous, [status]: { items: result.items, total: result.total, page: 1, loading: false, loadingMore: false, initialized: true, error: '' } }));
    } catch (failure) {
      if (generation.current !== requestGeneration) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setColumns(previous => ({ ...previous, [status]: { items: [], total: 0, page: 1, loading: false, loadingMore: false, initialized: true, error: taskErrorText(failure, '无法加载此列任务。') } }));
    }
  }

  function handleSaved(updated: Task, message: string) {
    setDialog(null);
    setActionError('');
    onNotice(message);
    onRefresh();
    onChanged?.();
    void updated;
  }

  function handleStale(failure: unknown) {
    setDialog(null);
    setActionError(staleMessage(failure));
    onRefresh();
  }

  return <div className="board-view">
    {actionError && <div className="inline-error board-action-error"><p className="error" role="alert">{actionError}</p><button type="button" className="secondary compact" onClick={() => { setActionError(''); onRefresh(); }}>刷新看板</button></div>}
    <DndContext sensors={sensors} collisionDetection={closestCorners} onDragStart={handleDragStart} onDragOver={handleDragOver} onDragEnd={handleDragEnd} onDragCancel={() => { setActiveTask(null); setOverStatus(null); }}>
      <div ref={boardScrollRef} className={`board-scroll${activeTask ? ' is-dragging' : ''}`} aria-label="任务看板" aria-describedby="board-keyboard-hint">
        <div className="board-columns" data-count={visibleStatuses.length}>
          {visibleStatuses.map(status => <BoardColumn key={status} status={status} state={columns[status]} cards={groupedCards.get(status) ?? []} now={now} filtersActive={filtersActive} activeTask={activeTask} overStatus={overStatus} projectArchived={projectArchived} busyTaskId={busyTaskId} menuTaskId={menu?.task.id ?? ''} onOpenTask={openTask} onOpenMenu={openMenu} onTaskPointerDown={() => setMenu(null)} onLoadMore={status => void loadMore(status)} onRetry={status => void retryColumn(status)} />)}
        </div>
      </div>
      <DragOverlay dropAnimation={null}>{activeTask ? <BoardCardOverlay task={activeTask} now={now} /> : null}</DragOverlay>
    </DndContext>
    <p id="board-keyboard-hint" className="visually-hidden">拖动卡片到其他列可更新状态；也可以使用卡片上的操作菜单。每次流转都会保留到任务历史，并沿用现有权限与提醒规则。</p>
    {projectArchived && <p className="board-archived-hint">归档项目仅供查看，卡片不能移动。</p>}
    {dialog && <BoardActionDialog key={`${dialog.mode}-${dialog.task.id}`} mode={dialog.mode} api={api} task={dialog.task} onClose={() => setDialog(null)} onSaved={handleSaved} onStale={handleStale} onSessionExpired={onSessionExpired} />}
    {submitPrompt && <div className="dialog-backdrop"><div className="confirm-dialog task-checklist-submit-dialog" role="dialog" aria-modal="true" aria-labelledby="board-submit-checklist-warning-title" onKeyDown={event => { if (event.key === 'Escape' && !busyTaskId) { event.stopPropagation(); setSubmitPrompt(null); } }}>
      <p className="eyebrow">提交验收</p><h4 id="board-submit-checklist-warning-title">仍有未完成检查项</h4>
      <p className="task-checklist-submit-warning">任务 {submitPrompt.task.number} 还有 {submitPrompt.unfinishedItems} 项检查项未完成（共 {submitPrompt.totalItems} 项，已完成 {submitPrompt.completedItems} 项）。</p>
      <p className="hint">未完成检查项不会阻止提交验收。继续后任务将进入待验收，验收人仍可查看清单完成情况。</p>
      <div className="dialog-actions"><button type="button" className="secondary" disabled={Boolean(busyTaskId)} autoFocus onClick={() => setSubmitPrompt(null)}>返回检查</button><button type="button" disabled={Boolean(busyTaskId)} onClick={confirmChecklistSubmit}>仍然提交验收</button></div>
    </div></div>}
    {menu && createPortal(<div ref={menuRef} className="board-action-menu" role="menu" aria-label={`任务 ${menu.task.number} 快捷操作`} style={{ top: menu.top, left: menu.left }}>
      <div className="board-action-menu-title"><span>{menu.task.number}</span><strong>{menu.task.title}</strong></div>
      {boardMenuActions(menu.task).map(action => {
        const label = boardActionLabels[action.kind === 'direct' ? action.action : action.mode];
        const Icon = action.kind === 'direct' ? action.action === 'claim' ? UserCheck : action.action === 'start' ? Play : Send : action.mode === 'accept' ? CheckCheck : action.mode === 'reject' ? RotateCcw : action.mode === 'reopen' ? RotateCcw : X;
        return <button key={label} type="button" role="menuitem" className={action.kind === 'dialog' && (action.mode === 'cancel' || action.mode === 'reject') ? 'board-menu-danger' : undefined} onClick={() => handleMenuAction(menu.task, action)}><Icon size={14} aria-hidden="true" />{label}</button>;
      })}
    </div>, document.body)}
  </div>;
}
