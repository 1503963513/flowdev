import React, { useCallback, useEffect, useRef, useState } from 'react';
import { CornerUpLeft, ListTree, Plus, RefreshCw, TriangleAlert } from 'lucide-react';
import { CreateSubtaskInput, Task, TaskPriority, TasksApi, TaskStatus, TaskUser } from './api';
import TaskCategoryField from './TaskCategoryField';
import TaskLabelField from './TaskLabelField';
import { clipboardImageFiles, TaskImageEditor, type TaskImageDraftState, type TaskImageEditorHandle } from './TaskImages';
import {
  deadlineReminderHint, failureStatus, formatDateTime, fromDateTimeLocal, taskErrorText,
  taskPriorityClass, taskPriorityLabel, taskStatusClass, taskStatusLabel, taskStatusLabels, toDateTimeLocal,
} from './taskPresentation';
import './subtasks.css';

export type SubtaskState = {
  items: Task[];
  loading: boolean;
  loaded: boolean;
  error: string;
};

export const emptySubtaskState: SubtaskState = { items: [], loading: false, loaded: false, error: '' };

const blockingStatuses: TaskStatus[] = ['pending', 'in_progress', 'pending_acceptance'];
const countStatuses: TaskStatus[] = ['pending', 'in_progress', 'pending_acceptance', 'completed', 'cancelled'];

export function blockingSubtasks(items: Task[]): Task[] {
  return items.filter(item => blockingStatuses.includes(item.status));
}

export function parentBlocksSubtaskReopen(parent: Task['parent'] | null | undefined): boolean {
  return Boolean(parent && (parent.status === 'pending_acceptance' || parent.status === 'completed'));
}

export function subtaskProgress(items: Task[]) {
  const active = items.filter(item => item.status !== 'cancelled');
  const completed = active.filter(item => item.status === 'completed').length;
  const cancelled = items.length - active.length;
  const counts = Object.fromEntries(countStatuses.map(status => [status, items.filter(item => item.status === status).length])) as Record<TaskStatus, number>;
  return {
    active: active.length,
    completed,
    cancelled,
    counts,
    percent: active.length > 0 ? Math.round((completed / active.length) * 100) : null,
  };
}

function CreateSubtaskDialog({ api, parent, members, membersLoading, membersError, onClose, onCreated, onSessionExpired }: {
  api: TasksApi;
  parent: Task;
  members: TaskUser[];
  membersLoading: boolean;
  membersError: string;
  onClose: () => void;
  onCreated: (task: Task) => void;
  onSessionExpired: () => void;
}) {
  const [title, setTitle] = useState('');
  const [description, setDescription] = useState('');
  const [priority, setPriority] = useState<TaskPriority>(parent.priority);
  const [assigneeId, setAssigneeId] = useState('');
  const [dueAt, setDueAt] = useState(() => toDateTimeLocal(parent.due_at));
  const [categoryId, setCategoryId] = useState(parent.category?.id ?? '');
  const [labelIds, setLabelIds] = useState<string[]>(() => (parent.labels ?? []).map(label => label.id));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [imageState, setImageState] = useState<TaskImageDraftState>({ images: [], uploadingCount: 0, failedCount: 0, ready: true });
  const imageEditorRef = useRef<TaskImageEditorHandle>(null);
  const parsedDue = fromDateTimeLocal(dueAt);
  const reminderHint = dueAt.trim() === ''
    ? deadlineReminderHint(null, { action: 'create', targetLabel: assigneeId ? '负责人' : '项目管理员' })
    : parsedDue !== undefined
      ? deadlineReminderHint(parsedDue, { action: 'create', targetLabel: assigneeId ? '负责人' : '项目管理员' })
      : '请输入有效的截止时间以安排提醒。';

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (busy) return;
    setError('');
    const cleanTitle = title.trim();
    const cleanDescription = description.trim();
    if (!cleanTitle) { setError('请输入子任务标题。'); return; }
    if ([...cleanTitle].length > 200) { setError('子任务标题不能超过 200 个字符。'); return; }
    if ([...cleanDescription].length > 10000) { setError('子任务描述不能超过 10000 个字符。'); return; }
    let due: string | null = null;
    if (dueAt.trim()) {
      const parsed = fromDateTimeLocal(dueAt);
      if (parsed === undefined || parsed === null) { setError('请输入有效的截止时间。'); return; }
      due = parsed;
    }
    if (!api.createSubtask) { setError('当前服务不支持创建子任务，请更新服务后重试。'); return; }
    // Always send adjustable inherited fields: null/[] explicitly clears a parent value.
    const input: CreateSubtaskInput = {
      title: cleanTitle, description: cleanDescription, priority,
      due_at: due, category_id: categoryId || null, label_ids: [...labelIds],
    };
    if (assigneeId) input.assignee_id = assigneeId;
    if (!imageState.ready) {
      setError(imageState.uploadingCount > 0 ? '图片还在上传，请等待全部上传成功后再创建子任务。' : '有图片上传失败，请重试或移除后再创建子任务。');
      return;
    }
    if (imageState.images.length > 0) input.image_ids = imageState.images.map(image => image.id);
    setBusy(true);
    try {
      const created = await api.createSubtask(parent.id, input);
      onCreated(created);
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setError(taskErrorText(failure, '创建子任务失败，请刷新任务后重试。'));
    } finally {
      setBusy(false);
    }
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog project-dialog task-dialog subtask-dialog" role="dialog" aria-modal="true" aria-labelledby="create-subtask-title">
    <p className="eyebrow">父任务 {parent.number}</p><h4 id="create-subtask-title">添加子任务</h4>
    <p className="hint">子任务将独立分派、处理和验收。已带入父任务的分类、标签、优先级和截止时间，可按需调整；负责人默认为空。</p>
    <form className="compact-form" onSubmit={submit} onPaste={event => { const files = clipboardImageFiles(event.clipboardData); if (files.length > 0) { event.preventDefault(); imageEditorRef.current?.addFiles(files); } }}>
      <label>子任务标题<input required autoFocus maxLength={200} value={title} disabled={busy} onChange={event => setTitle(event.target.value)} placeholder="用一句话说明这项独立工作" /></label>
      <label>子任务描述（可选）<textarea rows={6} maxLength={10000} value={description} disabled={busy} onChange={event => setDescription(event.target.value)} placeholder="补充完成标准、复现步骤、交付要求或相关链接。可直接粘贴截图或拖拽图片。" /></label>
      <TaskImageEditor ref={imageEditorRef} api={api} projectId={parent.project_id} disabled={busy} onSessionExpired={onSessionExpired} onStateChange={setImageState} />
      <TaskCategoryField api={api} projectId={parent.project_id} value={categoryId} initialCategory={parent.category} disabled={busy} onChange={setCategoryId} onSessionExpired={onSessionExpired} />
      <TaskLabelField api={api} projectId={parent.project_id} value={labelIds} initialLabels={parent.labels ?? []} disabled={busy} onChange={setLabelIds} onSessionExpired={onSessionExpired} />
      <div className="task-form-grid">
        <label>优先级<select value={priority} disabled={busy} onChange={event => setPriority(event.target.value as TaskPriority)}><option value="low">低</option><option value="normal">普通</option><option value="high">高</option><option value="urgent">紧急</option></select></label>
        <label>截止时间（可选）<input type="datetime-local" value={dueAt} disabled={busy} onChange={event => setDueAt(event.target.value)} /></label>
      </div>
      <label>负责人（可选）<select value={assigneeId} disabled={busy || membersLoading} onChange={event => setAssigneeId(event.target.value)}><option value="">{membersLoading ? '正在加载项目成员…' : '暂不分派（进入待分派）'}</option>{members.map(member => <option key={member.id} value={member.id}>{member.display_name}（@{member.username}）</option>)}</select></label>
      <p className="hint deadline-reminder-hint">{reminderHint}</p>
      {membersError && <p className="hint task-form-warning">成员列表加载失败：{membersError}。你仍可先创建未分派子任务，稍后再分派。</p>}
      {error && <p className="error" role="alert">{error}</p>}
      {!imageState.ready && <p className="hint task-form-warning" role="status">{imageState.uploadingCount > 0 ? `还有 ${imageState.uploadingCount} 张图片正在上传，全部成功后才能创建子任务。` : imageState.failedCount === 0 ? '请先标注图片或选择上传原图。' : `有 ${imageState.failedCount} 张图片上传失败，请重试或移除后再创建子任务。`}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" disabled={busy || !imageState.ready}>{imageState.uploadingCount > 0 ? '图片上传中…' : imageState.failedCount > 0 ? '请处理失败图片' : busy ? '正在创建…' : '创建子任务'}</button></div>
    </form>
  </div></div>;
}

type Props = {
  api: TasksApi;
  task: Task;
  projectArchived: boolean;
  refreshToken: string;
  onSessionExpired: () => void;
  onChanged: () => void;
  onOpenTask: (taskId: string) => void;
  onStateChange: (state: SubtaskState) => void;
};

export default function TaskSubtasks({ api, task, projectArchived, refreshToken, onSessionExpired, onChanged, onOpenTask, onStateChange }: Props) {
  const [items, setItems] = useState<Task[]>(() => task.subtasks ?? []);
  const [loading, setLoading] = useState(Boolean(api.listSubtasks));
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [creating, setCreating] = useState(false);
  const [statusFilter, setStatusFilter] = useState<TaskStatus | 'all'>('all');
  const [members, setMembers] = useState<TaskUser[]>([]);
  const [membersLoading, setMembersLoading] = useState(false);
  const [membersError, setMembersError] = useState('');
  const requestId = useRef(0);
  const loadSubtasks = api.listSubtasks;

  useEffect(() => { setStatusFilter('all'); }, [task.id]);

  const reload = useCallback(() => {
    const current = ++requestId.current;
    if (!loadSubtasks) {
      const embedded = task.subtasks ?? [];
      setItems(embedded);
      setLoading(false);
      setError('');
      onStateChange({ items: embedded, loading: false, loaded: true, error: '' });
      return;
    }
    setLoading(true);
    setError('');
    onStateChange({ items, loading: true, loaded: false, error: '' });
    loadSubtasks(task.id).then(result => {
      if (current !== requestId.current) return;
      setItems(result);
      setLoading(false);
      onStateChange({ items: result, loading: false, loaded: true, error: '' });
    }).catch(failure => {
      if (current !== requestId.current) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      const message = taskErrorText(failure, '无法加载子任务，请重试。');
      setLoading(false);
      setError(message);
      onStateChange({ items, loading: false, loaded: false, error: message });
    });
  }, [loadSubtasks, task.id, task.subtasks, items, onSessionExpired, onStateChange]);

  useEffect(() => {
    reload();
    return () => { requestId.current += 1; };
    // refreshToken is the explicit signal that the parent has changed.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [task.id, refreshToken, loadSubtasks]);

  const canAdd = Boolean(api.createSubtask) && !projectArchived && (task.can_create_subtask ?? (!task.parent && (task.status === 'pending' || task.status === 'in_progress')));
  const progress = subtaskProgress(items);
  const blocking = blockingSubtasks(items);

  async function openCreate() {
    setNotice('');
    setError('');
    setCreating(true);
    if (!api.listAssignableMembers) { setMembers([]); setMembersLoading(false); return; }
    setMembersLoading(true);
    setMembersError('');
    try {
      const list = await api.listAssignableMembers(task.project_id);
      setMembers(list.filter(member => member.active !== false));
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setMembers([]);
      setMembersError(taskErrorText(failure, '无法加载项目成员。'));
    } finally {
      setMembersLoading(false);
    }
  }

  return <section className="task-subtasks-panel" aria-labelledby="task-subtasks-title">
    <div className="task-subtasks-heading">
      <div>
        <p className="eyebrow">独立分派与验收</p>
        <h4 id="task-subtasks-title"><ListTree size={15} aria-hidden="true" />子任务<span className="count-pill">{items.length}</span></h4>
        <p className="task-subtasks-summary">每个子任务都有自己的负责人、状态、讨论和验收记录。</p>
      </div>
      {canAdd && <button type="button" className="secondary compact task-subtasks-add" disabled={loading && items.length === 0} onClick={() => void openCreate()}><Plus size={14} aria-hidden="true" />添加子任务</button>}
    </div>

    {!loading && !error && items.length > 0 && progress.percent !== null && <div className="task-subtask-progress" aria-label={`子任务进度：已完成 ${progress.completed}/${progress.active}，${progress.percent}%`}>
      <div className="task-subtask-progress-top"><strong>已完成 {progress.completed} / {progress.active}</strong><span>{progress.percent}%</span></div>
      <div className="task-subtask-progress-track" role="progressbar" aria-label="子任务完成进度" aria-valuemin={0} aria-valuemax={100} aria-valuenow={progress.percent}><span style={{ width: `${progress.percent}%` }} /></div>
      {progress.cancelled > 0 && <small>已取消 {progress.cancelled} 项，不计入进度分母。</small>}
    </div>}

    {!loading && !error && items.length > 0 && progress.percent === null && <div className="task-subtask-empty-progress" role="status"><strong>暂无有效子任务</strong><span>{items.length === 0 ? '添加子任务后，这里会显示整体完成进度。' : `已取消 ${progress.cancelled} 项，暂无正在跟踪的子任务。`}</span></div>}

    {!loading && items.length > 0 && <div className="task-subtask-counts" aria-label="各状态子任务数量"><button type="button" className={`task-subtask-count${statusFilter === 'all' ? ' is-active' : ''}`} aria-pressed={statusFilter === 'all'} onClick={() => setStatusFilter('all')}>全部 {items.length}</button>{countStatuses.map(status => <button type="button" key={status} className={`task-subtask-count${statusFilter === status ? ' is-active' : ''}`} aria-pressed={statusFilter === status} onClick={() => setStatusFilter(status)}>{status === 'pending' ? '待处理 / 待分派' : taskStatusLabels[status]} {progress.counts[status]}</button>)}</div>}

    {loading && items.length === 0 && <div className="task-subtasks-state">正在加载子任务…</div>}
    {error && <div className="task-subtasks-error" role="alert"><p>{error}</p><button type="button" className="secondary compact" onClick={reload}><RefreshCw size={13} aria-hidden="true" />重新加载</button></div>}
    {notice && <p className="notice task-subtasks-notice" role="status">{notice}</p>}

    {blocking.length > 0 && <div className="task-subtask-blocker" role="status"><TriangleAlert size={14} aria-hidden="true" /><span><strong>父任务暂不能提交验收或取消</strong>：仍有 {blocking.length} 项子任务未结束，请先完成或取消。</span></div>}

    {items.length > 0 && <ul className="task-subtask-list" aria-label="子任务列表">
      {items.filter(item => statusFilter === 'all' || item.status === statusFilter).map(item => {
        const blocked = blockingStatuses.includes(item.status);
        return <li key={item.id} className={`task-subtask-row${blocked ? ' is-blocking' : ''}`} data-subtask-status={item.status}>
          <button type="button" className="task-subtask-open" aria-label={`打开子任务 ${item.number}：${item.title}`} onClick={() => onOpenTask(item.id)}>
            <span className="task-subtask-number">{item.number}</span>
            <span className="task-subtask-main"><strong>{item.title}</strong><small>{item.assignee ? `${item.assignee.display_name}（@${item.assignee.username}）` : '未分派'} · {formatDateTime(item.updated_at)}</small></span>
            <span className={`task-priority ${taskPriorityClass(item.priority)}`}>{taskPriorityLabel(item.priority)}</span>
            <span className={`task-status ${taskStatusClass(item)}`}>{taskStatusLabel(item)}</span>
            <CornerUpLeft className="task-subtask-open-icon" size={14} aria-hidden="true" />
          </button>
        </li>;
      })}
    </ul>}

    {!loading && !error && items.length === 0 && <div className="task-subtasks-state task-subtasks-empty">还没有子任务。</div>}
    {!loading && !error && items.length > 0 && statusFilter !== 'all' && progress.counts[statusFilter] === 0 && <div className="task-subtasks-state">此状态下暂无子任务。</div>}

    {creating && <CreateSubtaskDialog api={api} parent={task} members={members} membersLoading={membersLoading} membersError={membersError} onSessionExpired={onSessionExpired} onClose={() => setCreating(false)} onCreated={created => {
      setCreating(false);
      setNotice(`已创建子任务 ${created.number}。`);
      reload();
      onChanged();
    }} />}
  </section>;
}
