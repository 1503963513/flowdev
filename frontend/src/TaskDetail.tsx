import React, { useCallback, useEffect, useRef, useState } from 'react';
import { ArrowLeft, ArrowLeftRight, CornerUpLeft, FileText, Link2, ListChecks, ListTree, Pencil, Shapes, SlidersHorizontal, Tag, TriangleAlert } from 'lucide-react';
import { Task, TaskPriority, TasksApi, TaskUser, UpdateTaskInput } from './api';
import TaskHistory from './TaskHistory';
import TaskSubtasks, { blockingSubtasks, emptySubtaskState, parentBlocksSubtaskReopen, type SubtaskState } from './TaskSubtasks';
import TaskDiscussion from './TaskDiscussion';
import TaskRelations from './TaskRelations';
import TaskCategoryField from './TaskCategoryField';
import TaskLabelField from './TaskLabelField';
import TaskChecklists, { emptyTaskChecklistSummary, summarizeTaskChecklists, taskChecklistsFrom, TaskChecklistSubmitWarningDialog, type TaskChecklistSummary } from './TaskChecklists';
import { clipboardImageFiles, TaskImageEditor, TaskImageGallery, type TaskImageDraftState, type TaskImageEditorHandle } from './TaskImages';
import {
  assignmentReminderHint, deadlineRelative, deadlineReminderHint, failureStatus, formatDateTime, formatTaskDue, fromDateTimeLocal, taskDeadlineState, taskErrorText,
  taskPriorityClass, taskPriorityLabel, taskStatusClass, taskStatusLabel, toDateTimeLocal,
} from './taskPresentation';
import { useCurrentTime } from './useCurrentTime';
import { taskLink } from './taskLinks';
import './task-focus.css';
import './task-detail-compact.css';

type Props = {
  api: TasksApi;
  taskId: string;
  currentUserId: string;
  onBack: () => void;
  onSessionExpired: () => void;
  onChanged?: () => void;
  onLoaded?: (task: Task) => void;
  backLabel?: string;
  projectBreadcrumb?: { name: string; onBackToProjects: () => void };
};

function EditTaskDialog({ api, task, onClose, onSaved, onSessionExpired }: {
  api: TasksApi;
  task: Task;
  onClose: () => void;
  onSaved: (task: Task) => void;
  onSessionExpired: () => void;
}) {
  const [title, setTitle] = useState(task.title);
  const [description, setDescription] = useState(task.description);
  const [priority, setPriority] = useState<TaskPriority>(task.priority);
  const [dueAt, setDueAt] = useState(toDateTimeLocal(task.due_at));
  const [categoryId, setCategoryId] = useState(task.category?.id ?? '');
  const [labelIds, setLabelIds] = useState<string[]>(() => (task.labels ?? []).map(label => label.id));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const initialImages = task.images ?? [];
  const [imageState, setImageState] = useState<TaskImageDraftState>({ images: initialImages, uploadingCount: 0, failedCount: 0, ready: true });
  const imageEditorRef = useRef<TaskImageEditorHandle>(null);
  const dueChanged = dueAt.trim() !== toDateTimeLocal(task.due_at);
  const parsedDueDraft = fromDateTimeLocal(dueAt);
  const reminderHint = dueChanged && parsedDueDraft !== undefined
    ? deadlineReminderHint(parsedDueDraft, { action: 'update' })
    : '';

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    setError('');
    const cleanTitle = title.trim();
    const cleanDescription = description.trim();
    if (!cleanTitle) { setError('请输入任务标题。'); return; }
    if ([...cleanTitle].length > 200) { setError('任务标题不能超过 200 个字符。'); return; }
    if ([...cleanDescription].length > 10000) { setError('任务描述不能超过 10000 个字符。'); return; }
    const input: UpdateTaskInput = { version: task.version, title: cleanTitle, description: cleanDescription, priority };
    if (dueAt.trim() !== toDateTimeLocal(task.due_at)) {
      const parsedDue = fromDateTimeLocal(dueAt);
      if (parsedDue === undefined) { setError('请输入有效的截止时间。'); return; }
      input.due_at = parsedDue;
    }
    const initialCategoryId = task.category?.id ?? '';
    if (categoryId !== initialCategoryId) input.category_id = categoryId || null;
    const initialLabelIds = (task.labels ?? []).map(label => label.id).sort();
    const nextLabelIds = [...new Set(labelIds)].sort();
    if (initialLabelIds.length !== nextLabelIds.length || nextLabelIds.some((id, index) => id !== initialLabelIds[index])) input.label_ids = [...labelIds];
    if (!imageState.ready) {
      setError(imageState.uploadingCount > 0 ? '图片还在上传，请等待全部上传成功后再保存任务。' : '有图片上传失败，请重试或移除后再保存任务。');
      return;
    }
    const initialIds = initialImages.map(image => image.id);
    const nextIds = imageState.images.map(image => image.id);
    if (initialIds.length !== nextIds.length || nextIds.some((id, index) => id !== initialIds[index])) input.image_ids = nextIds;
    setBusy(true);
    try {
      const updated = await api.updateTask(task.id, input);
      onSaved(updated);
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setError(taskErrorText(failure, '保存任务失败，请重试。'));
    } finally {
      setBusy(false);
    }
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog project-dialog task-dialog" role="dialog" aria-modal="true" aria-labelledby="edit-task-title">
    <p className="eyebrow">编辑任务</p><h4 id="edit-task-title">修改 {task.number}</h4>
    <form className="compact-form" onSubmit={submit} onPaste={event => { const files = clipboardImageFiles(event.clipboardData); if (files.length > 0) { event.preventDefault(); imageEditorRef.current?.addFiles(files); } }}>
      <label>任务标题<input required autoFocus maxLength={200} value={title} disabled={busy} onChange={event => setTitle(event.target.value)} /></label>
      <label>任务描述<textarea rows={6} maxLength={10000} value={description} disabled={busy} onChange={event => setDescription(event.target.value)} placeholder="补充问题背景、复现步骤或期望结果。可直接粘贴微信截图或拖拽图片。" /></label>
      <TaskImageEditor ref={imageEditorRef} api={api} projectId={task.project_id} initialImages={initialImages} disabled={busy} onSessionExpired={onSessionExpired} onStateChange={setImageState} />
      <TaskCategoryField api={api} projectId={task.project_id} value={categoryId} initialCategory={task.category} disabled={busy} onChange={setCategoryId} onSessionExpired={onSessionExpired} />
      <TaskLabelField api={api} projectId={task.project_id} value={labelIds} initialLabels={task.labels ?? []} disabled={busy} onChange={setLabelIds} onSessionExpired={onSessionExpired} />
      <div className="task-form-grid">
        <label>优先级<select value={priority} disabled={busy} onChange={event => setPriority(event.target.value as TaskPriority)}><option value="low">低</option><option value="normal">普通</option><option value="high">高</option><option value="urgent">紧急</option></select></label>
        <label>截止时间<input type="datetime-local" value={dueAt} disabled={busy} onChange={event => setDueAt(event.target.value)} /></label>
      </div>
      <p className="hint">清空截止时间即可取消截止限制。保存时会检查任务是否已被其他人修改。</p>
      {reminderHint && <p className="hint deadline-reminder-hint">{reminderHint}</p>}
      {!imageState.ready && <p className="hint task-form-warning" role="status">{imageState.uploadingCount > 0 ? `还有 ${imageState.uploadingCount} 张图片正在上传，全部成功后才能保存任务。` : imageState.failedCount === 0 ? '请先标注图片或选择上传原图。' : `有 ${imageState.failedCount} 张图片上传失败，请重试或移除后再保存任务。`}</p>}
      {error && <p className="error" role="alert">{error}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" disabled={busy || !imageState.ready}>{imageState.uploadingCount > 0 ? '图片上传中…' : imageState.failedCount > 0 ? '请处理失败图片' : busy ? '正在保存…' : '保存任务'}</button></div>
    </form>
  </div></div>;
}

function AssignTaskDialog({ api, task, onClose, onSaved, onSessionExpired }: {
  api: TasksApi;
  task: Task;
  onClose: () => void;
  onSaved: (task: Task) => void;
  onSessionExpired: () => void;
}) {
  const [members, setMembers] = useState<TaskUser[]>([]);
  const [selectedId, setSelectedId] = useState('');
  const [loadingMembers, setLoadingMembers] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const reminderHint = assignmentReminderHint(task);

  useEffect(() => {
    let active = true;
    api.listAssignableMembers(task.project_id).then(items => {
      if (!active) return;
      setMembers(items);
      setLoadError('');
    }).catch(failure => {
      if (!active) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setLoadError(taskErrorText(failure, '无法加载项目成员，请重试。'));
    }).finally(() => { if (active) setLoadingMembers(false); });
    return () => { active = false; };
  }, [api, task.project_id, onSessionExpired]);

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    setError('');
    if (!selectedId) { setError('请选择一名有效项目成员。'); return; }
    setBusy(true);
    try {
      const updated = await api.assignTask(task.id, { assignee_id: selectedId, version: task.version });
      onSaved(updated);
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setError(taskErrorText(failure, '分派任务失败，请重试。'));
    } finally {
      setBusy(false);
    }
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog project-dialog task-dialog" role="dialog" aria-modal="true" aria-labelledby="assign-task-title">
    <p className="eyebrow">分派任务</p><h4 id="assign-task-title">为 {task.number} 指定负责人</h4>
    <p className="hint">只能分派给当前有效的项目成员。分派后，该成员将负责处理任务。</p>
    <form className="compact-form" onSubmit={submit}>
      <label>负责人<select required autoFocus value={selectedId} disabled={busy || loadingMembers} onChange={event => setSelectedId(event.target.value)}><option value="">{loadingMembers ? '正在加载项目成员…' : '请选择项目成员'}</option>{members.map(member => <option key={member.id} value={member.id}>{member.display_name}（@{member.username}）</option>)}</select></label>
      {!loadingMembers && !loadError && members.length === 0 && <p className="hint">当前没有可分派的有效项目成员。</p>}
      {loadError && <p className="error" role="alert">{loadError}</p>}
      <p className="hint deadline-reminder-hint">{reminderHint}</p>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" disabled={busy || loadingMembers || Boolean(loadError) || members.length === 0}>{busy ? '正在分派…' : '确认分派'}</button></div>
    </form>
  </div></div>;
}

type WorkflowDialogKind = 'transfer' | 'accept' | 'reject' | 'cancel' | 'reopen';

function TransferTaskDialog({ api, task, onClose, onSaved, onSessionExpired }: {
  api: TasksApi;
  task: Task;
  onClose: () => void;
  onSaved: (task: Task, message: string) => void;
  onSessionExpired: () => void;
}) {
  const [members, setMembers] = useState<TaskUser[]>([]);
  const [selectedId, setSelectedId] = useState('');
  const [note, setNote] = useState('');
  const [loadingMembers, setLoadingMembers] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const reminderHint = assignmentReminderHint(task);

  useEffect(() => {
    let active = true;
    api.listAssignableMembers(task.project_id).then(items => {
      if (!active) return;
      setMembers(items.filter(member => member.id !== task.assignee?.id));
      setLoadError('');
    }).catch(failure => {
      if (!active) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setLoadError(taskErrorText(failure, '无法加载项目成员，请重试。'));
    }).finally(() => { if (active) setLoadingMembers(false); });
    return () => { active = false; };
  }, [api, task.project_id, task.assignee?.id, onSessionExpired]);

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    setError('');
    const cleanNote = note.trim();
    if (!selectedId) { setError('请选择一名新的负责人。'); return; }
    if ([...cleanNote].length > 2000) { setError('转派说明不能超过 2000 个字符。'); return; }
    setBusy(true);
    try {
      const updated = await api.transferTask(task.id, { assignee_id: selectedId, note: cleanNote, version: task.version });
      onSaved(updated, `已将任务转派给 ${updated.assignee?.display_name ?? '新负责人'}。`);
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setError(taskErrorText(failure, '转派任务失败，请重试。'));
    } finally {
      setBusy(false);
    }
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog project-dialog task-dialog" role="dialog" aria-modal="true" aria-labelledby="transfer-task-title">
    <p className="eyebrow">转派任务</p><h4 id="transfer-task-title">转派 {task.number}</h4>
    <p className="hint">当前负责人：{task.assignee?.display_name ?? '未分派'}。转派后由新负责人负责处理，任务当前状态保持不变。</p>
    <form className="compact-form" onSubmit={submit}>
      <label>新负责人<select required autoFocus value={selectedId} disabled={busy || loadingMembers} onChange={event => setSelectedId(event.target.value)}><option value="">{loadingMembers ? '正在加载项目成员…' : '请选择新负责人'}</option>{members.map(member => <option key={member.id} value={member.id}>{member.display_name}（@{member.username}）</option>)}</select></label>
      {!loadingMembers && !loadError && members.length === 0 && <p className="hint">当前没有其他可分派的有效项目成员。</p>}
      {loadError && <p className="error" role="alert">{loadError}</p>}
      <p className="hint deadline-reminder-hint">{reminderHint}</p>
      <label>转派说明（可选）<textarea rows={3} maxLength={2000} value={note} disabled={busy} onChange={event => setNote(event.target.value)} placeholder="补充交接背景、已知信息或排查方向" /></label>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" disabled={busy || loadingMembers || Boolean(loadError) || members.length === 0}>{busy ? '正在转派…' : '确认转派'}</button></div>
    </form>
  </div></div>;
}

const actionDialogCopy: Record<Exclude<WorkflowDialogKind, 'transfer'>, { eyebrow: string; verb: string; hint: string; noteLabel: string; placeholder: string; confirm: string }> = {
  accept: {
    eyebrow: '验收通过', verb: '验收通过', hint: '确认负责人提交的处理结果已满足要求。验收后任务将标记为已完成。',
    noteLabel: '验收说明（可选）', placeholder: '可补充验收结论或后续注意事项', confirm: '确认验收通过',
  },
  reject: {
    eyebrow: '验收退回', verb: '退回任务', hint: '退回后任务将回到处理中，由当前负责人继续处理。请说明需要修正的问题。',
    noteLabel: '退回原因', placeholder: '请说明未通过验收的具体原因和需要修改的内容', confirm: '确认退回',
  },
  cancel: {
    eyebrow: '取消任务', verb: '取消任务', hint: '取消后任务将变为已取消，不再作为未完成任务处理；后续可由创建人或管理员重新打开。',
    noteLabel: '取消说明（可选）', placeholder: '可说明取消原因', confirm: '确认取消任务',
  },
  reopen: {
    eyebrow: '重新打开', verb: '重新打开任务', hint: '任务将回到待处理。若原负责人仍是有效项目成员则继续由其负责，否则任务回到未分派。',
    noteLabel: '重开说明（可选）', placeholder: '可补充重新打开的原因或后续目标', confirm: '确认重新打开',
  },
};

function TaskActionDialog({ mode, api, task, onClose, onSaved, onStale, onSessionExpired }: {
  mode: Exclude<WorkflowDialogKind, 'transfer'>;
  api: TasksApi;
  task: Task;
  onClose: () => void;
  onSaved: (task: Task, message: string) => void;
  onStale?: (message: string) => void;
  onSessionExpired: () => void;
}) {
  const copy = actionDialogCopy[mode];
  const [message, setMessage] = useState('');
  const [dueAt, setDueAt] = useState(toDateTimeLocal(task.due_at));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const reopenDueChanged = mode === 'reopen' && dueAt.trim() !== toDateTimeLocal(task.due_at);
  const parsedReopenDue = fromDateTimeLocal(dueAt);
  const reopeningReminderHint = reopenDueChanged && parsedReopenDue !== undefined
    ? deadlineReminderHint(parsedReopenDue, { action: 'reopen' })
    : '';
  const originalDueOverdue = mode === 'reopen' && !reopenDueChanged && Boolean(task.due_at) && new Date(task.due_at as string).getTime() < Date.now();

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    setError('');
    const cleanMessage = message.trim();
    if (mode === 'reject' && !cleanMessage) { setError('请填写退回原因。'); return; }
    if ([...cleanMessage].length > 2000) { setError(`${mode === 'reject' ? '退回原因' : '说明'}不能超过 2000 个字符。`); return; }
    const dueChanged = mode === 'reopen' && dueAt.trim() !== toDateTimeLocal(task.due_at);
    const parsedDue = fromDateTimeLocal(dueAt);
    if (dueChanged && parsedDue === undefined) { setError('请输入有效的截止时间。'); return; }
    setBusy(true);
    try {
      if (mode === 'accept') {
        const updated = await api.acceptTask(task.id, { note: cleanMessage, version: task.version });
        onSaved(updated, '任务已验收通过。');
      } else if (mode === 'reject') {
        const updated = await api.rejectTask(task.id, { reason: cleanMessage, version: task.version });
        onSaved(updated, `已退回任务，交由 ${updated.assignee?.display_name ?? '当前负责人'} 继续处理。`);
      } else if (mode === 'cancel') {
        const updated = await api.cancelTask(task.id, { note: cleanMessage, version: task.version });
        onSaved(updated, '任务已取消。');
      } else {
        const input = dueChanged
          ? { note: cleanMessage, version: task.version, due_at: parsedDue ?? null }
          : { note: cleanMessage, version: task.version };
        const updated = await api.reopenTask(task.id, input);
        onSaved(updated, updated.assignee ? '任务已重新打开。' : '任务已重新打开，原负责人已不在项目中，任务回到未分派。');
      }
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      const message = taskErrorText(failure, `${copy.verb}失败，请重试。`);
      if (failureStatus(failure) === 409 && onStale) { onStale(message); return; }
      setError(message);
    } finally {
      setBusy(false);
    }
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog project-dialog task-dialog" role="dialog" aria-modal="true" aria-labelledby="workflow-action-title">
    <p className="eyebrow">{copy.eyebrow}</p><h4 id="workflow-action-title">{copy.verb} {task.number}</h4>
    <p className="hint">{copy.hint}</p>
    <form className="compact-form" onSubmit={submit}>
      {mode === 'reopen' && <>
        <label>截止时间（可选）<input type="datetime-local" value={dueAt} disabled={busy} onChange={event => setDueAt(event.target.value)} /></label>
        <p className="hint">保持不变则沿用原截止时间；清空后重新打开的任务没有截止时间。</p>
        {originalDueOverdue && <p className="task-form-warning">原截止时间已过期，重新打开后任务会提示超期。可在上方设置新的截止时间。</p>}
        {reopeningReminderHint && <p className="hint deadline-reminder-hint">{reopeningReminderHint}</p>}
      </>}
      <label>{copy.noteLabel}<textarea required={mode === 'reject'} autoFocus rows={4} maxLength={2000} value={message} disabled={busy} onChange={event => setMessage(event.target.value)} placeholder={copy.placeholder} /></label>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" className={mode === 'cancel' || mode === 'reject' ? 'danger-button' : undefined} disabled={busy}>{busy ? '正在处理…' : copy.confirm}</button></div>
    </form>
  </div></div>;
}

export default function TaskDetailView({ api, taskId, currentUserId, onBack, onSessionExpired, onChanged, onLoaded, projectBreadcrumb, backLabel = '返回任务列表' }: Props) {
  const now = useCurrentTime();
  const [task, setTask] = useState<Task | null>(null);
  const [relatedIds, setRelatedIds] = useState<string[]>([]);
  const activeTaskId = relatedIds.length > 0 ? relatedIds[relatedIds.length - 1] : taskId;
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [notice, setNotice] = useState('');
  const [actionError, setActionError] = useState('');
  const [actionBusy, setActionBusy] = useState('');
  const [refreshKey, setRefreshKey] = useState(0);
  const [editing, setEditing] = useState(false);
  const [assigning, setAssigning] = useState(false);
  const [workflowDialog, setWorkflowDialog] = useState<WorkflowDialogKind | null>(null);
  const [discussionRevision, setDiscussionRevision] = useState(0);
  const [activityRevision, setActivityRevision] = useState(0);
  const [checklistSummary, setChecklistSummary] = useState<TaskChecklistSummary>(() => ({ ...emptyTaskChecklistSummary }));
  const [submitPrompt, setSubmitPrompt] = useState(false);
  const [workspaceTab, setWorkspaceTab] = useState<'subtasks' | 'relations' | 'checklists' | null>(null);
  const [relationCount, setRelationCount] = useState<number | null | 'error'>(null);
  const handleRelationCount = useCallback((count: number | null | 'error') => setRelationCount(count), []);
  useEffect(() => { setWorkspaceTab(null); setRelationCount(null); }, [activeTaskId]);
  const [subtaskState, setSubtaskState] = useState<SubtaskState>(emptySubtaskState);
  const handleSubtaskState = useCallback((next: SubtaskState) => setSubtaskState(next), []);

  function openRelatedTask(nextTaskId: string) {
    if (nextTaskId === activeTaskId) return;
    setEditing(false);
    setAssigning(false);
    setWorkflowDialog(null);
    setSubmitPrompt(false);
    setTask(null);
    setLoading(true);
    setRefreshing(false);
    setLoadError('');
    setNotice('');
    setActionError('');
    setActionBusy('');
    setSubtaskState(emptySubtaskState);
    setRelatedIds(current => [...current, nextTaskId]);
  }

  function goBack() {
    if (relatedIds.length === 0) { onBack(); return; }
    setEditing(false);
    setAssigning(false);
    setWorkflowDialog(null);
    setSubmitPrompt(false);
    setTask(null);
    setLoading(true);
    setRefreshing(false);
    setLoadError('');
    setNotice('');
    setActionError('');
    setActionBusy('');
    setSubtaskState(emptySubtaskState);
    setRelatedIds(current => current.slice(0, -1));
  }

  useEffect(() => {
    let active = true;
    if (!task) setLoading(true); else setRefreshing(true);
    api.getTask(activeTaskId).then(result => {
      if (!active) return;
      setTask(result);
      setLoadError('');
      if (activeTaskId === taskId) onLoaded?.(result);
    }).catch(failure => {
      if (!active) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (failureStatus(failure) === 403 || failureStatus(failure) === 404) setTask(null);
      setLoadError(taskErrorText(failure, '无法加载任务详情。'));
    }).finally(() => {
      if (!active) return;
      setLoading(false);
      setRefreshing(false);
    });
    return () => { active = false; };
  }, [api, activeTaskId, taskId, refreshKey, onSessionExpired, onLoaded]);

  function refresh() {
    setNotice('');
    setActionError('');
    setLoadError('');
    setRefreshKey(value => value + 1);
  }

  function handleWorkflowStale(message: string) {
    setWorkflowDialog(null);
    setSubmitPrompt(false);
    setNotice('');
    setActionError(message);
    setRefreshKey(value => value + 1);
  }

  function handleUpdated(updated: Task, message: string) {
    setTask(updated);
    setEditing(false);
    setAssigning(false);
    setWorkflowDialog(null);
    setSubmitPrompt(false);
    setNotice(message);
    setActionError('');
    onChanged?.();
  }

  async function claim() {
    if (!task) return;
    setActionBusy('claim');
    setNotice('');
    setActionError('');
    try {
      const updated = await api.claimTask(task.id, { version: task.version });
      handleUpdated(updated, '你已认领该任务，成为当前负责人。');
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (failureStatus(failure) === 403 || failureStatus(failure) === 404) {
        setTask(null);
        setLoadError(taskErrorText(failure, '任务不存在，或你已无权访问该项目。'));
        return;
      }
      setActionError(taskErrorText(failure, '认领任务失败，请重试。'));
    } finally {
      setActionBusy('');
    }
  }

  async function runSimpleAction(action: 'start' | 'submit') {
    if (!task) return;
    if (action === 'submit' && !task.parent && blockingSubtasks(subtaskState.items).length > 0) {
      setActionError('仍有未结束的子任务，请先完成或取消这些子任务，再提交父任务验收。');
      return;
    }
    setActionBusy(action);
    setNotice('');
    setActionError('');
    try {
      const updated = action === 'start'
        ? await api.startTask(task.id, { version: task.version })
        : await api.submitTask(task.id, { version: task.version });
      handleUpdated(updated, action === 'start' ? '任务已开始处理。' : '任务已提交验收，等待创建人或管理员确认。');
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (failureStatus(failure) === 403 || failureStatus(failure) === 404) {
        setTask(null);
        setLoadError(taskErrorText(failure, '任务不存在，或你已无权访问该项目。'));
        return;
      }
      if (failureStatus(failure) === 409) setRefreshKey(value => value + 1);
      setActionError(taskErrorText(failure, action === 'start' ? '开始处理任务失败，请重试。' : '提交验收失败，请重试。'));
    } finally {
      setActionBusy('');
    }
  }

  async function prepareSubmit() {
    if (!task) return;
    if (!task.parent && blockingSubtasks(subtaskState.items).length > 0) {
      setActionError('仍有未结束的子任务，请先完成或取消这些子任务，再提交父任务验收。');
      return;
    }
    setActionError('');
    if (!api.listTaskChecklists) { if (checklistSummary.unfinishedItems > 0) setSubmitPrompt(true); else void runSimpleAction('submit'); return; }
    setActionBusy('submit');
    try {
      const summary = summarizeTaskChecklists(taskChecklistsFrom(await api.listTaskChecklists(task.id), task.id));
      if (summary.unfinishedItems > 0) {
        setChecklistSummary({ ...summary, loaded: true, loading: false, error: '' });
        setSubmitPrompt(true);
      } else {
        await runSimpleAction('submit');
      }
    } catch (failure) {
      if (failureStatus(failure) === 401) onSessionExpired();
      else setActionError('无法检查清单状态，请重试提交验收。');
    } finally { setActionBusy(''); }
  }

  const effectiveBackLabel = relatedIds.length > 0 ? '返回上一个任务' : backLabel;
  if (loading && !task) return <section className="panel task-detail-shell task-focus task-focus-state">
    <div className="task-focus-topline"><button type="button" className="link-button back-button" onClick={goBack}><ArrowLeft size={14} aria-hidden="true" />{effectiveBackLabel}</button></div>
    <div className="empty">正在加载任务详情…</div>
  </section>;
  if (!task) return <section className="panel task-detail-shell task-focus task-focus-state">
    <div className="task-focus-topline"><button type="button" className="link-button back-button" onClick={goBack}><ArrowLeft size={14} aria-hidden="true" />{effectiveBackLabel}</button></div>
    <div className="empty error-block"><p className="error" role="alert">{loadError || '任务不存在，或你已无权访问该项目。'}</p><div className="form-actions"><button type="button" className="secondary" onClick={goBack}>返回</button><button type="button" onClick={refresh}>重新加载</button></div></div>
  </section>;

  const deadlineState = taskDeadlineState(task, now);
  const overdue = deadlineState === 'overdue';
  const dueSoon = deadlineState === 'due_soon';
  const relative = deadlineRelative(task.due_at, now);
  const statusText = taskStatusLabel(task);
  const assignee = task.assignee;
  const supportsSubtasks = !task.parent && Boolean(api.listSubtasks || task.subtasks !== undefined);
  const blockingChildren = blockingSubtasks(subtaskState.items);
  const subtaskRestrictionPending = supportsSubtasks && !subtaskState.loaded && !subtaskState.error;
  const submitBlocked = !task.parent && (blockingChildren.length > 0 || subtaskRestrictionPending);
  const cancelBlocked = !task.parent && (blockingChildren.length > 0 || subtaskRestrictionPending);
  const childReopenLocked = Boolean(task.parent && parentBlocksSubtaskReopen(task.parent) && (task.status === 'completed' || task.status === 'cancelled'));
  const selectedWorkspaceTab = workspaceTab ?? (supportsSubtasks && subtaskState.items.length ? 'subtasks' : relationCount === 'error' || (typeof relationCount === 'number' && relationCount > 0) ? 'relations' : checklistSummary.checklistCount ? 'checklists' : supportsSubtasks ? 'subtasks' : api.listTaskRelations ? 'relations' : 'checklists');
  return <section className="panel task-detail-shell task-focus" aria-label="任务详情">
    {submitBlocked && <span id="subtask-action-restriction" className="task-restriction-accessible">{subtaskRestrictionPending ? '正在检查子任务状态。' : '仍有未结束的子任务，请先完成或取消。'}</span>}
    {projectBreadcrumb && <nav className="task-project-breadcrumb" aria-label="任务路径">
      <button type="button" onClick={projectBreadcrumb.onBackToProjects}>项目列表</button><span aria-hidden="true">/</span>
      <button type="button" onClick={onBack}>{projectBreadcrumb.name}</button><span aria-hidden="true">/</span>
      {task.parent && <><button type="button" title={`打开父任务 ${task.parent.number} ${task.parent.title}`} onClick={() => openRelatedTask(task.parent!.id)}>{task.parent.title || task.parent.number}</button><span aria-hidden="true">/</span></>}
      <span className="task-breadcrumb-current" title={task.title} aria-current="page">{task.parent ? `子任务（${task.title}）` : task.title}</span>
    </nav>}
    <header className="task-detail-heading task-focus-header">
      <div className="task-focus-topline">
      {(!projectBreadcrumb || relatedIds.length > 0) && <button type="button" className="link-button back-button" onClick={goBack}><ArrowLeft size={14} aria-hidden="true" />{effectiveBackLabel}</button>}
      <div className="task-detail-title">
        {task.parent && !projectBreadcrumb && <button type="button" className="task-parent-link" onClick={() => openRelatedTask(task.parent!.id)} title={`打开父任务 ${task.parent.number} ${task.parent.title}`}><CornerUpLeft size={13} aria-hidden="true" /><span>父任务 {task.parent.number || '详情'} · {task.parent.title || '查看父任务'}</span></button>}
        <div className="task-number-line"><span className="task-number">{task.number}</span><span className={`task-status ${taskStatusClass(task)}`}>{statusText}</span><span className={`task-priority ${taskPriorityClass(task.priority)}`}>{taskPriorityLabel(task.priority)}</span>{dueSoon && <span className="badge badge-warning">即将截止</span>}{overdue && <span className="badge badge-danger">已超期</span>}{task.project_archived && <span className="badge badge-warning">项目已归档</span>}</div>
        <h3>{task.title}</h3>
      </div>
      <div className="task-heading-actions">
        <div className="task-focus-top-actions">
        {refreshing && <span className="muted small-text">正在同步…</span>}
        <button type="button" className="secondary compact task-focus-copy" onClick={() => {
          void (async () => { try { await navigator.clipboard.writeText(`${taskLink(task.id)}\n请先安装 FlowDev 客户端并连接同一服务器；登录且有项目访问权限后即可打开任务。`); setNotice('任务链接和打开提示已复制。'); } catch { setActionError('无法复制链接，请检查系统剪贴板权限。'); } })();
        }}><Link2 size={13} aria-hidden="true" />复制任务链接</button>
        </div>
      <div className="task-detail-actions" aria-label="任务操作">
        {task.can_start && <button type="button" className="compact" disabled={Boolean(actionBusy)} onClick={() => void runSimpleAction('start')}>{actionBusy === 'start' ? '正在开始…' : '开始处理'}</button>}
        {task.can_submit && <button type="button" className="compact" disabled={Boolean(actionBusy) || checklistSummary.loading || submitBlocked} aria-describedby={submitBlocked ? 'subtask-action-restriction' : undefined} onClick={() => void prepareSubmit()}>{actionBusy === 'submit' ? '正在提交…' : '提交验收'}</button>}
        {task.can_accept && <button type="button" className="compact" disabled={Boolean(actionBusy)} onClick={() => { setActionError(''); setWorkflowDialog('accept'); }}>验收通过</button>}
        {task.can_reject && <button type="button" className="secondary compact" disabled={Boolean(actionBusy)} onClick={() => { setActionError(''); setWorkflowDialog('reject'); }}>验收退回</button>}
        {task.can_edit && <button type="button" className="secondary compact" disabled={Boolean(actionBusy)} onClick={() => { setActionError(''); setEditing(true); }}><Pencil size={13} aria-hidden="true" />编辑任务</button>}
        {task.can_assign && <button type="button" className="compact" disabled={Boolean(actionBusy)} onClick={() => { setActionError(''); setAssigning(true); }}>分派负责人</button>}
        {task.can_transfer && <button type="button" className="secondary compact" disabled={Boolean(actionBusy)} onClick={() => { setActionError(''); setWorkflowDialog('transfer'); }}><ArrowLeftRight size={13} aria-hidden="true" />转派任务</button>}
        {task.can_claim && <button type="button" className="compact" disabled={Boolean(actionBusy)} onClick={() => void claim()}>{actionBusy === 'claim' ? '正在认领…' : '认领任务'}</button>}
        {task.can_reopen && <button type="button" className="compact" disabled={Boolean(actionBusy) || childReopenLocked} aria-describedby={childReopenLocked ? 'subtask-parent-reopen-lock' : undefined} onClick={() => { if (childReopenLocked) return; setActionError(''); setWorkflowDialog('reopen'); }}>重新打开</button>}
        {task.can_cancel && <button type="button" className="secondary compact task-cancel-button" disabled={Boolean(actionBusy) || cancelBlocked} aria-describedby={cancelBlocked ? 'subtask-action-restriction' : undefined} onClick={() => { if (cancelBlocked) return; setActionError(''); setWorkflowDialog('cancel'); }}>取消任务</button>}
      </div>
      </div>
      </div>
    </header>

    {notice && <p className="notice task-notice" role="status">{notice}</p>}
    {task.project_archived && <p className="notice task-notice">项目已归档，任务、资料和讨论均为只读。</p>}
    {loadError && <div className="inline-error task-inline-error"><p className="error" role="alert">{loadError}</p><button type="button" className="secondary compact" onClick={refresh}>刷新任务</button></div>}
    {actionError && <div className="inline-error task-inline-error"><p className="error" role="alert">{actionError}</p><button type="button" className="secondary compact" onClick={refresh}>刷新任务</button></div>}
    {childReopenLocked && task.parent && <p className="task-parent-lock" id="subtask-parent-reopen-lock" role="status"><TriangleAlert size={14} aria-hidden="true" /><span>父任务 {task.parent.number} 当前{task.parent.status === 'pending_acceptance' ? '待验收' : '已完成'}。请先退回或重新打开父任务，才能重新打开此子任务。</span></p>}

    <div className="task-focus-body">
      <div className="task-focus-primary">
        <article className="task-description-panel" aria-labelledby="task-description-title">
          <h4 id="task-description-title"><FileText size={15} aria-hidden="true" />任务描述</h4>
          <p className={`task-full-description${task.description ? '' : ' muted'}`}>{task.description || '暂无补充说明。'}</p>
        </article>

        <div className="task-workspace-card">
          <div className="task-workspace-tabs" role="tablist" aria-label="任务协作">
            {supportsSubtasks && <button type="button" role="tab" id="workspace-tab-subtasks" aria-controls="workspace-subtasks" aria-selected={selectedWorkspaceTab === 'subtasks'} onClick={() => setWorkspaceTab('subtasks')}><ListTree size={14} aria-hidden="true" />子任务 <span>{subtaskState.loaded ? subtaskState.items.length : '…'}</span></button>}
            {Boolean(api.listTaskRelations) && <button type="button" role="tab" id="workspace-tab-relations" aria-controls="workspace-relations" aria-selected={selectedWorkspaceTab === 'relations'} onClick={() => setWorkspaceTab('relations')}><Link2 size={14} aria-hidden="true" />任务关联 <span aria-label={relationCount === 'error' ? '加载失败' : undefined}>{relationCount === 'error' ? '!' : relationCount ?? '…'}</span></button>}
            <button type="button" role="tab" id="workspace-tab-checklists" aria-controls="workspace-checklists" aria-selected={selectedWorkspaceTab === 'checklists'} onClick={() => setWorkspaceTab('checklists')}><ListChecks size={14} aria-hidden="true" />检查清单 <span>{checklistSummary.loaded ? checklistSummary.checklistCount : '…'}</span></button>
          </div>
        {supportsSubtasks && <div role="tabpanel" id="workspace-subtasks" aria-labelledby="workspace-tab-subtasks" hidden={selectedWorkspaceTab !== 'subtasks'}><TaskSubtasks api={api} task={task} projectArchived={task.project_archived} refreshToken={`${task.version}:${refreshKey}`} onSessionExpired={onSessionExpired} onOpenTask={openRelatedTask} onStateChange={handleSubtaskState} onChanged={() => { setRefreshKey(value => value + 1); setActivityRevision(value => value + 1); onChanged?.(); }} /></div>}

        {Boolean(api.listTaskRelations) && <div role="tabpanel" id="workspace-relations" aria-labelledby="workspace-tab-relations" hidden={selectedWorkspaceTab !== 'relations'}><TaskRelations onCountChange={handleRelationCount} key={task.id} api={api} task={task} projectArchived={task.project_archived} refreshToken={`${task.version}:${refreshKey}`} onSessionExpired={onSessionExpired} onOpenTask={openRelatedTask} onChanged={() => { setRefreshKey(value => value + 1); setActivityRevision(value => value + 1); onChanged?.(); }} /></div>}

        <div role="tabpanel" id="workspace-checklists" aria-labelledby="workspace-tab-checklists" hidden={selectedWorkspaceTab !== 'checklists'}><TaskChecklists api={api} task={task} currentUserId={currentUserId} refreshToken={`${task.version}:${refreshKey}`} onSessionExpired={onSessionExpired} onSummaryChange={setChecklistSummary} onChanged={() => { setActivityRevision(value => value + 1); onChanged?.(); }} /></div>

        </div>

        <TaskImageGallery api={api} images={task.images ?? []} onSessionExpired={onSessionExpired} />

        <TaskDiscussion api={api} taskId={task.id} projectId={task.project_id} projectArchived={task.project_archived} currentUserId={currentUserId} refreshToken={`${task.version}:${discussionRevision}:${refreshKey}`} onSessionExpired={onSessionExpired} onChanged={() => { setDiscussionRevision(value => value + 1); onChanged?.(); }} />
      </div>

      <div className="task-focus-sidebar">
        <aside className="task-meta-panel task-focus-properties" aria-label="任务信息">
          <h4 className="task-properties-title"><SlidersHorizontal size={15} aria-hidden="true" />任务属性</h4>
          <dl className="task-meta-list">
            <div><dt>所属项目</dt><dd>{task.project_name}</dd></div>
            <div><dt>分类</dt><dd>{task.category ? <span className="task-category-value"><Shapes size={13} aria-hidden="true" />{task.category.name}</span> : <span className="task-category-empty">未分类</span>}</dd></div>
            <div><dt>标签</dt><dd>{task.labels && task.labels.length > 0 ? <span className="task-label-values" aria-label="任务标签">{task.labels.map(label => <span className="task-label-value" key={label.id}><Tag size={12} aria-hidden="true" />{label.name}</span>)}</span> : <span className="task-label-none">无标签</span>}</dd></div>
            <div><dt>负责人</dt><dd>{assignee ? <span className="task-person"><span className="avatar avatar-small">{assignee.display_name.slice(0, 1).toUpperCase() || '?'}</span><span><strong>{assignee.display_name}{assignee.id === currentUserId && <span className="self-tag">当前账号</span>}</strong><small>@{assignee.username}{!assignee.active ? ' · 账号已停用' : ''}</small></span></span> : <span className="unassigned-label">未分派</span>}</dd></div>
            <div><dt>创建人</dt><dd><span className="task-person"><span className="avatar avatar-small">{task.creator.display_name.slice(0, 1).toUpperCase() || '?'}</span><span><strong>{task.creator.display_name}{task.creator.id === currentUserId && <span className="self-tag">当前账号</span>}</strong><small>@{task.creator.username}</small></span></span></dd></div>
            <div><dt>截止时间</dt><dd className={`task-deadline-text${overdue ? ' task-overdue-text' : dueSoon ? ' task-due-soon-text' : ''}`}><time dateTime={task.due_at ?? undefined}>{formatTaskDue(task)}</time>{overdue && <small className="expiry">已超过截止时间{relative ? ` · ${relative.text}` : ''}</small>}{dueSoon && relative && <small className="expiry">即将截止 · {relative.text}，到期时还会提醒</small>}{deadlineState === 'scheduled' && relative && <small>{relative.text}</small>}{task.project_archived && deadlineState !== 'none' && deadlineState !== 'closed' && <small className="deadline-paused">项目已归档，截止提醒已暂停。</small>}</dd></div>
            <div><dt>创建于</dt><dd>{formatDateTime(task.created_at)}</dd></div>
            <div><dt>更新于</dt><dd>{formatDateTime(task.updated_at)}</dd></div>
          </dl>
        </aside>

        <TaskHistory api={api} taskId={task.id} refreshToken={`${task.version}:${discussionRevision}:${activityRevision}:${refreshKey}`} onSessionExpired={onSessionExpired} />
      </div>
    </div>

    {editing && <EditTaskDialog api={api} task={task} onSessionExpired={onSessionExpired} onClose={() => setEditing(false)} onSaved={updated => handleUpdated(updated, '任务信息已更新。')} />}
    {assigning && <AssignTaskDialog api={api} task={task} onSessionExpired={onSessionExpired} onClose={() => setAssigning(false)} onSaved={updated => handleUpdated(updated, `已将任务分派给 ${updated.assignee?.display_name ?? '所选成员'}。`)} />}
    {workflowDialog === 'transfer' && <TransferTaskDialog api={api} task={task} onSessionExpired={onSessionExpired} onClose={() => setWorkflowDialog(null)} onSaved={handleUpdated} />}
    {workflowDialog && workflowDialog !== 'transfer' && <TaskActionDialog mode={workflowDialog} api={api} task={task} onSessionExpired={onSessionExpired} onClose={() => setWorkflowDialog(null)} onSaved={handleUpdated} onStale={handleWorkflowStale} />}
    {submitPrompt && <TaskChecklistSubmitWarningDialog summary={checklistSummary} busy={actionBusy === 'submit'} onBack={() => setSubmitPrompt(false)} onContinue={() => { setSubmitPrompt(false); void runSimpleAction('submit'); }} />}
  </section>;
}
