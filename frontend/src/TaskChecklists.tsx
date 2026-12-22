import React, { useEffect, useMemo, useState } from 'react';
import { ArrowDown, ArrowUp, Check, ClipboardList, ListChecks, Pencil, Plus, Trash, X } from 'lucide-react';
import TaskChecklistTemplatePicker from './TaskChecklistTemplatePicker';
import { Task, TaskChecklist, TaskChecklistItem, TaskUser, TasksApi } from './api';
import { failureStatus, formatDateTime, taskErrorText } from './taskPresentation';
import './task-checklists.css';

export type TaskChecklistSummary = {
  loaded: boolean;
  loading: boolean;
  checklistCount: number;
  totalItems: number;
  completedItems: number;
  unfinishedItems: number;
  error: string;
};

export const emptyTaskChecklistSummary: TaskChecklistSummary = {
  loaded: false, loading: false, checklistCount: 0, totalItems: 0, completedItems: 0, unfinishedItems: 0, error: '',
};

const maxChecklistTitleLength = 200;
const maxChecklistItemTitleLength = 200;
const maxChecklistsPerTask = 50;
const maxChecklistItems = 200;

function asRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : {};
}

function numberValue(...values: unknown[]): number {
  for (const value of values) if (typeof value === 'number' && Number.isFinite(value)) return value;
  return 0;
}

function timeValue(...values: unknown[]): string | null {
  for (const value of values) if (typeof value === 'string' && value) return value;
  return null;
}

function taskUserFrom(value: unknown): TaskUser | null {
  const raw = asRecord(value);
  const id = raw.id === null || raw.id === undefined ? '' : String(raw.id);
  const username = String(raw.username ?? '');
  const displayName = String(raw.display_name ?? raw.name ?? username);
  if (!id && !username && !displayName) return null;
  return { id, username, display_name: displayName || username || '成员', active: raw.active !== false };
}

export function taskChecklistItemFrom(value: unknown, fallbackChecklistId = ''): TaskChecklistItem | null {
  const raw = asRecord(value);
  const id = raw.id === null || raw.id === undefined ? '' : String(raw.id);
  if (!id) return null;
  const completed = raw.completed === true || raw.checked === true || raw.checked === 1 || raw.is_completed === true;
  const operatedByRaw = raw.operated_by ?? raw.last_operated_by ?? raw.last_operator ?? raw.completed_by ?? raw.updated_by ?? raw.operator;
  const operatedAt = timeValue(raw.operated_at, raw.last_operated_at, raw.last_operation_at, completed ? raw.completed_at : raw.unchecked_at, raw.completed_at, raw.checked_at, raw.updated_at);
  return {
    id, checklist_id: String(raw.checklist_id ?? fallbackChecklistId), title: String(raw.title ?? raw.name ?? raw.content ?? ''),
    position: numberValue(raw.position, raw.sort_order, raw.order, raw.sort_index), completed,
    version: numberValue(raw.version), operated_by: taskUserFrom(operatedByRaw), operated_at: operatedAt,
  };
}

export function taskChecklistFrom(value: unknown, fallbackTaskId = ''): TaskChecklist | null {
  const envelope = asRecord(value);
  const raw = envelope.checklist && typeof envelope.checklist === 'object' && !Array.isArray(envelope.checklist) ? asRecord(envelope.checklist) : envelope;
  const id = raw.id === null || raw.id === undefined ? '' : String(raw.id);
  if (!id) return null;
  const rawItems = Array.isArray(raw.items) ? raw.items : Array.isArray(raw.checklist_items) ? raw.checklist_items : [];
  const items = rawItems.flatMap(item => { const parsed = taskChecklistItemFrom(item, id); return parsed ? [parsed] : []; })
    .sort((left, right) => left.position - right.position || left.id.localeCompare(right.id, undefined, { numeric: true }));
  return {
    id, task_id: String(raw.task_id ?? fallbackTaskId), title: String(raw.title ?? raw.name ?? ''),
    position: numberValue(raw.position, raw.sort_order, raw.order, raw.sort_index), version: numberValue(raw.version), items,
    ...(typeof raw.created_at === 'string' ? { created_at: raw.created_at } : {}),
    ...(typeof raw.updated_at === 'string' ? { updated_at: raw.updated_at } : {}),
  };
}

export function taskChecklistsFrom(value: unknown, fallbackTaskId = ''): TaskChecklist[] {
  const raw = value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : null;
  const items = Array.isArray(value) ? value : Array.isArray(raw?.items) ? raw.items : Array.isArray(raw?.checklists) ? raw.checklists : [];
  return items.flatMap(item => { const parsed = taskChecklistFrom(item, fallbackTaskId); return parsed ? [parsed] : []; })
    .sort((left, right) => left.position - right.position || left.id.localeCompare(right.id, undefined, { numeric: true }));
}

export function summarizeTaskChecklists(checklists: TaskChecklist[]): Pick<TaskChecklistSummary, 'checklistCount' | 'totalItems' | 'completedItems' | 'unfinishedItems'> {
  let totalItems = 0; let completedItems = 0;
  for (const checklist of checklists) for (const item of checklist.items) { totalItems += 1; if (item.completed) completedItems += 1; }
  return { checklistCount: checklists.length, totalItems, completedItems, unfinishedItems: totalItems - completedItems };
}

type SubmitWarningProps = {
  summary: Pick<TaskChecklistSummary, 'totalItems' | 'completedItems' | 'unfinishedItems'>;
  taskNumber?: string;
  busy?: boolean;
  onBack: () => void;
  onContinue: () => void;
};

/** Shared warning for every submit-for-acceptance entry, including the task detail and board. */
export function TaskChecklistSubmitWarningDialog({ summary, taskNumber, busy = false, onBack, onContinue }: SubmitWarningProps) {
  return <div className="dialog-backdrop"><div className="confirm-dialog task-checklist-submit-dialog" role="dialog" aria-modal="true" aria-labelledby="submit-checklist-warning-title" onKeyDown={event => { if (event.key === 'Escape' && !busy) { event.stopPropagation(); onBack(); } }}>
    <p className="eyebrow">提交验收{taskNumber ? ` · ${taskNumber}` : ''}</p><h4 id="submit-checklist-warning-title">仍有未完成检查项</h4>
    <p className="task-checklist-submit-warning">当前还有 {summary.unfinishedItems} 项检查项未完成（共 {summary.totalItems} 项，已完成 {summary.completedItems} 项）。</p>
    <p className="hint">未完成检查项不会阻止提交验收。提交后任务进入待验收，验收人仍可查看清单的完成情况。</p>
    <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onBack}>返回检查</button><button type="button" disabled={busy} onClick={onContinue}>{busy ? '正在提交…' : '仍然提交验收'}</button></div>
  </div></div>;
}

function sortedChecklists(items: TaskChecklist[]): TaskChecklist[] {
  return [...items].sort((left, right) => left.position - right.position || left.id.localeCompare(right.id, undefined, { numeric: true }));
}
function sortedItems(items: TaskChecklistItem[]): TaskChecklistItem[] {
  return [...items].sort((left, right) => left.position - right.position || left.id.localeCompare(right.id, undefined, { numeric: true }));
}
function checklistFailure(failure: unknown, fallback: string): string {
  const status = failureStatus(failure);
  if (status === 409) return '检查清单已被其他成员修改，请重新加载后再试。';
  if (status === 403) return '你没有执行此操作的权限，或任务当前状态不允许修改检查清单。';
  if (status === 404) return '检查清单不存在，或你已无权访问该任务。';
  return taskErrorText(failure, fallback);
}

type DeleteTarget = { kind: 'checklist'; checklistId: string; checklistTitle: string; itemCount: number; version: number }
  | { kind: 'item'; checklistId: string; checklistTitle: string; item: TaskChecklistItem };

type Props = {
  api: TasksApi; task: Task; currentUserId: string; refreshToken: number | string; onSessionExpired: () => void;
  onSummaryChange?: (summary: TaskChecklistSummary) => void; onChanged?: () => void;
};

export default function TaskChecklists({ api, task, currentUserId, refreshToken, onSessionExpired, onSummaryChange, onChanged }: Props) {
  const [checklists, setChecklists] = useState<TaskChecklist[]>(() => taskChecklistsFrom(task.checklists ?? [], task.id));
  const [loading, setLoading] = useState(Boolean(api.listTaskChecklists));
  const [loaded, setLoaded] = useState(!api.listTaskChecklists);
  const [loadError, setLoadError] = useState('');
  const [reloadKey, setReloadKey] = useState(0);
  const [notice, setNotice] = useState('');
  const [actionError, setActionError] = useState('');
  const [busy, setBusy] = useState('');
  const [addingChecklist, setAddingChecklist] = useState(false);
  const [templatePickerOpen, setTemplatePickerOpen] = useState(false);
  const [newChecklistTitle, setNewChecklistTitle] = useState('');
  const [creatingChecklist, setCreatingChecklist] = useState(false);
  const [editingChecklistId, setEditingChecklistId] = useState<string | null>(null);
  const [checklistTitleDraft, setChecklistTitleDraft] = useState('');
  const [itemDrafts, setItemDrafts] = useState<Record<string, string>>({});
  const [editingItem, setEditingItem] = useState<{ checklistId: string; itemId: string } | null>(null);
  const [itemTitleDraft, setItemTitleDraft] = useState('');
  const [deleting, setDeleting] = useState<DeleteTarget | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [deleteError, setDeleteError] = useState('');

  const loadChecklists = api.listTaskChecklists;
  const supported = Boolean(loadChecklists || api.createTaskChecklist || api.updateTaskChecklist || api.deleteTaskChecklist
    || api.createTaskChecklistItem || api.updateTaskChecklistItem || task.checklists !== undefined);
  const closedTask = task.status === 'completed' || task.status === 'cancelled';
  const canManage = Boolean(task.can_edit) && !task.project_archived && !closedTask;
  const canToggle = !task.project_archived && !closedTask;
  const checklistLimitReached = checklists.length >= maxChecklistsPerTask;
  const canAddChecklist = canManage && Boolean(api.createTaskChecklist) && !checklistLimitReached;
  const canUseTemplates = canManage && Boolean(api.listTaskChecklistTemplates && api.applyTaskChecklistTemplate) && !checklistLimitReached;
  const canRenameChecklist = canManage && Boolean(api.updateTaskChecklist);
  const canDeleteChecklist = canManage && Boolean(api.deleteTaskChecklist);
  const canAddItem = canManage && Boolean(api.createTaskChecklistItem);
  const canEditItemTitle = canManage && Boolean(api.updateTaskChecklistItem);
  const canToggleItems = canToggle && Boolean(api.updateTaskChecklistItem);
  const canDeleteItem = canManage && Boolean(api.deleteTaskChecklistItem);
  const canMoveItems = canManage && Boolean(api.reorderTaskChecklistItems);

  const summary = useMemo(() => summarizeTaskChecklists(checklists), [checklists]);
  useEffect(() => {
    onSummaryChange?.({ ...summary, loaded: loaded || !supported, loading: supported ? loading : false, error: loadError });
  }, [summary, loaded, loading, loadError, supported, onSummaryChange]);

  useEffect(() => {
    let active = true;
    if (!supported) { setChecklists([]); setLoaded(true); setLoading(false); return () => { active = false; }; }
    if (!loadChecklists) {
      setChecklists(taskChecklistsFrom(task.checklists ?? [], task.id)); setLoading(false); setLoaded(true); setLoadError('');
      return () => { active = false; };
    }
    setLoading(true); setLoadError('');
    loadChecklists(task.id).then(result => { if (!active) return; setChecklists(taskChecklistsFrom(result, task.id)); setLoaded(true); })
      .catch(failure => { if (!active) return; if (failureStatus(failure) === 401) { onSessionExpired(); return; } if (failureStatus(failure) === 403 || failureStatus(failure) === 404) setChecklists([]); setLoadError(checklistFailure(failure, '无法加载任务检查清单，请重试。')); })
      .finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [loadChecklists, task.id, refreshToken, reloadKey, onSessionExpired]);

  useEffect(() => {
    if (task.project_archived || closedTask) { setAddingChecklist(false); setEditingChecklistId(null); setEditingItem(null); setDeleting(null); setItemDrafts({}); }
  }, [task.project_archived, closedTask]);

  if (!supported) return null;

  function clearFeedback() { setNotice(''); setActionError(''); }
  function reload() { clearFeedback(); setReloadKey(value => value + 1); }
  function handleFailure(failure: unknown, fallback: string): boolean {
    if (failureStatus(failure) === 401) { onSessionExpired(); return true; }
    setActionError(checklistFailure(failure, fallback)); return true;
  }
  function replaceChecklist(next: TaskChecklist) { setChecklists(current => sortedChecklists([...current.filter(item => item.id !== next.id), next])); }
  function patchChecklistItems(checklistId: string, update: (items: TaskChecklistItem[]) => TaskChecklistItem[]) {
    setChecklists(current => current.map(list => list.id === checklistId ? { ...list, items: sortedItems(update(list.items)) } : list));
  }
  async function moveChecklist(list: TaskChecklist, direction: 'up' | 'down') {
    if (busy || !api.moveTaskChecklist) return;
    clearFeedback();
    setBusy(`checklist:${list.id}`);
    try {
      setChecklists(taskChecklistsFrom(await api.moveTaskChecklist(task.id, list.id, { version: list.version, direction }), task.id));
      onChanged?.();
    } catch (failure) { handleFailure(failure, '调整清单顺序失败，请重试。'); }
    finally { setBusy(''); }
  }
  function applyItemResponse(checklistId: string, itemId: string, raw: unknown): TaskChecklistItem | null {
    const rawRecord = asRecord(raw);
    if (Array.isArray(rawRecord.items) || rawRecord.checklist && typeof rawRecord.checklist === 'object') {
      const checklist = taskChecklistFrom(raw, task.id);
      if (checklist && checklist.id === checklistId) { replaceChecklist(checklist); return checklist.items.find(item => item.id === itemId) ?? null; }
    }
    const item = taskChecklistItemFrom(raw, checklistId) ?? taskChecklistItemFrom(rawRecord.item, checklistId);
    if (item) patchChecklistItems(checklistId, items => [...items.filter(existing => existing.id !== item.id), item]);
    return item;
  }

  async function createChecklist(event: React.FormEvent) {
    event.preventDefault();
    if (creatingChecklist || !api.createTaskChecklist) return;
    clearFeedback();
    const title = newChecklistTitle.trim();
    if (!title) { setActionError('请输入检查清单名称。'); return; }
    if ([...title].length > maxChecklistTitleLength) { setActionError(`检查清单名称不能超过 ${maxChecklistTitleLength} 个字符。`); return; }
    setCreatingChecklist(true);
    try {
      const created = taskChecklistFrom(await api.createTaskChecklist(task.id, { title }), task.id);
      if (created) replaceChecklist(created);
      setNewChecklistTitle(''); setAddingChecklist(false);
      setNotice(created ? `已添加检查清单“${created.title}”。` : '已添加检查清单。'); onChanged?.();
    } catch (failure) { handleFailure(failure, '添加检查清单失败，请重试。'); }
    finally { setCreatingChecklist(false); }
  }

  async function renameChecklist(event: React.FormEvent, list: TaskChecklist) {
    event.preventDefault();
    if (busy || !api.updateTaskChecklist) return;
    clearFeedback();
    const title = checklistTitleDraft.trim();
    if (!title) { setActionError('请输入检查清单名称。'); return; }
    if ([...title].length > maxChecklistTitleLength) { setActionError(`检查清单名称不能超过 ${maxChecklistTitleLength} 个字符。`); return; }
    if (title === list.title) { setEditingChecklistId(null); return; }
    setBusy(`checklist:${list.id}`);
    try {
      const updated = taskChecklistFrom(await api.updateTaskChecklist(task.id, list.id, { title, version: list.version }), task.id);
      if (updated) replaceChecklist(updated); else setChecklists(current => current.map(item => item.id === list.id ? { ...item, title } : item));
      setEditingChecklistId(null); setNotice(`检查清单已重命名为“${title}”。`); onChanged?.();
    } catch (failure) { handleFailure(failure, '重命名检查清单失败，请重试。'); }
    finally { setBusy(''); }
  }

  async function addItem(event: React.FormEvent, list: TaskChecklist) {
    event.preventDefault();
    if (busy || !api.createTaskChecklistItem) return;
    clearFeedback();
    const title = (itemDrafts[list.id] ?? '').trim();
    if (!title) { setActionError('请输入检查项内容。'); return; }
    if ([...title].length > maxChecklistItemTitleLength) { setActionError(`检查项内容不能超过 ${maxChecklistItemTitleLength} 个字符。`); return; }
    setBusy(`item:${list.id}:add`);
    try {
      const raw = await api.createTaskChecklistItem(task.id, list.id, { title, version: list.version });
      const rawRecord = asRecord(raw);
      if (Array.isArray(rawRecord.items) || Array.isArray(rawRecord.checklist_items) || rawRecord.checklist && typeof rawRecord.checklist === 'object') {
        const updated = taskChecklistFrom(raw, task.id); if (updated) replaceChecklist(updated);
      } else {
        const created = taskChecklistItemFrom(raw, list.id) ?? taskChecklistItemFrom(rawRecord.item, list.id);
        if (created) patchChecklistItems(list.id, items => {
          if (items.some(item => item.id === created.id)) return items;
          const maxPosition = items.reduce((max, item) => Math.max(max, item.position), 0);
          return [...items, { ...created, position: created.position || maxPosition + 1 }];
        });
      }
      setItemDrafts(current => ({ ...current, [list.id]: '' }));
      setNotice(`已向“${list.title}”添加检查项。`); onChanged?.();
    } catch (failure) { handleFailure(failure, '添加检查项失败，请重试。'); }
    finally { setBusy(''); }
  }

  async function saveItemTitle(event: React.FormEvent, list: TaskChecklist, item: TaskChecklistItem) {
    event.preventDefault();
    if (busy || !api.updateTaskChecklistItem) return;
    clearFeedback();
    const title = itemTitleDraft.trim();
    if (!title) { setActionError('请输入检查项内容。'); return; }
    if ([...title].length > maxChecklistItemTitleLength) { setActionError(`检查项内容不能超过 ${maxChecklistItemTitleLength} 个字符。`); return; }
    if (title === item.title) { setEditingItem(null); return; }
    setBusy(`item:${item.id}:rename`);
    try {
      applyItemResponse(list.id, item.id, await api.updateTaskChecklistItem(task.id, list.id, item.id, { title, version: list.version }));
      setEditingItem(null); setNotice('检查项已更新。'); onChanged?.();
    } catch (failure) { handleFailure(failure, '保存检查项失败，请重试。'); }
    finally { setBusy(''); }
  }

  async function toggleItem(list: TaskChecklist, item: TaskChecklistItem) {
    if (busy || !api.updateTaskChecklistItem || !canToggleItems) return;
    clearFeedback(); setBusy(`item:${item.id}:toggle`);
    try {
      const result = await api.updateTaskChecklistItem(task.id, list.id, item.id, { completed: !item.completed, version: list.version });
      applyItemResponse(list.id, item.id, result); onChanged?.();
    } catch (failure) { handleFailure(failure, item.completed ? '取消勾选失败，请重试。' : '勾选检查项失败，请重试。'); }
    finally { setBusy(''); }
  }

  async function moveItem(list: TaskChecklist, item: TaskChecklistItem, direction: -1 | 1) {
    if (busy || !api.reorderTaskChecklistItems) return;
    const items = sortedItems(list.items);
    const index = items.findIndex(existing => existing.id === item.id);
    const target = index + direction;
    if (index < 0 || target < 0 || target >= items.length) return;
    clearFeedback(); setBusy(`item:${item.id}:order`);
    try {
      [items[index], items[target]] = [items[target], items[index]];
      const itemIds = items.map(existing => existing.id);
      const response = await api.reorderTaskChecklistItems(task.id, list.id, { item_ids: itemIds, version: list.version });
      const updated = taskChecklistFrom(response, task.id);
      if (updated && updated.id === list.id && updated.items.length === list.items.length) replaceChecklist(updated);
      else patchChecklistItems(list.id, current => {
        const byId = new Map(current.map(existing => [existing.id, existing]));
        return itemIds.flatMap((id, position) => { const existing = byId.get(id); return existing ? [{ ...existing, position }] : []; });
      });
      onChanged?.();
    } catch (failure) { handleFailure(failure, '调整检查项顺序失败，请重试。'); }
    finally { setBusy(''); }
  }

  function requestDeleteChecklist(list: TaskChecklist) {
    clearFeedback(); setDeleteError('');
    setDeleting({ kind: 'checklist', checklistId: list.id, checklistTitle: list.title, itemCount: list.items.length, version: list.version });
  }
  function requestDeleteItem(list: TaskChecklist, item: TaskChecklistItem) {
    clearFeedback(); setDeleteError('');
    setDeleting({ kind: 'item', checklistId: list.id, checklistTitle: list.title, item });
  }
  async function confirmDelete() {
    if (!deleting || deleteBusy) return;
    setDeleteError(''); setDeleteBusy(true);
    try {
      if (deleting.kind === 'checklist') {
        if (!api.deleteTaskChecklist) return;
        await api.deleteTaskChecklist(task.id, deleting.checklistId, { version: deleting.version });
        setChecklists(current => current.filter(list => list.id !== deleting.checklistId));
        if (editingChecklistId === deleting.checklistId) setEditingChecklistId(null);
        setNotice(`已删除检查清单“${deleting.checklistTitle}”。`);
      } else {
        if (!api.deleteTaskChecklistItem) return;
        const list = checklists.find(entry => entry.id === deleting.checklistId);
        if (!list) { setDeleting(null); return; }
        const updated = await api.deleteTaskChecklistItem(task.id, deleting.checklistId, deleting.item.id, { version: list.version });
        const parsed = taskChecklistFrom(updated, task.id);
        if (parsed && parsed.id === deleting.checklistId) replaceChecklist(parsed);
        else patchChecklistItems(deleting.checklistId, items => items.filter(item => item.id !== deleting.item.id));
        if (editingItem?.itemId === deleting.item.id) setEditingItem(null);
        setNotice(`已删除检查项“${deleting.item.title}”。`);
      }
      setDeleting(null); onChanged?.();
    } catch (failure) { if (failureStatus(failure) === 401) { onSessionExpired(); return; } setDeleteError(checklistFailure(failure, '删除失败，请重试。')); }
    finally { setDeleteBusy(false); }
  }

  function operationText(item: TaskChecklistItem): string {
    if (!item.operated_by && !item.operated_at) return '尚未操作';
    const actor = item.operated_by?.display_name || item.operated_by?.username || '成员';
    const mine = item.operated_by?.id === currentUserId ? '（我）' : '';
    const time = item.operated_at ? formatDateTime(item.operated_at) : '';
    return `${item.completed ? '完成' : '最近操作'}：${actor}${mine}${time ? ` · ${time}` : ''}`;
  }

  const overallPercent = summary.totalItems > 0 ? Math.round(summary.completedItems / summary.totalItems * 100) : 0;

  return <section className="task-checklists-panel" aria-labelledby="task-checklists-title">
    {canManage && checklistLimitReached && <p className="task-checklist-limit">单个任务最多创建 {maxChecklistsPerTask} 份检查清单；可删除不需要的清单后再添加。</p>}

    <div className="task-checklist-heading">
      <div>
        <h4 id="task-checklists-title"><ListChecks size={15} aria-hidden="true" />检查清单{loaded && !loadError && <span className="count-pill">{summary.checklistCount} 份</span>}</h4>
        <p className="task-checklist-summary">{summary.totalItems > 0 ? `共 ${summary.totalItems} 项，已完成 ${summary.completedItems} 项${summary.unfinishedItems > 0 ? `，还有 ${summary.unfinishedItems} 项未完成` : '，全部完成'}` : '用清单核对步骤；未完成项不会阻止提交验收。'}</p>
      </div>
      {(canAddChecklist || canUseTemplates) && loaded && !loadError && !addingChecklist && <div className="task-checklist-heading-actions">{canUseTemplates && <button type="button" className="secondary compact task-checklist-template-trigger" onClick={() => { clearFeedback(); setTemplatePickerOpen(true); }}><ClipboardList size={13} aria-hidden="true" />从模板应用</button>}{canAddChecklist && <button type="button" className="secondary compact task-checklist-add-button" onClick={() => { clearFeedback(); setAddingChecklist(true); }}><Plus size={13} aria-hidden="true" />添加清单</button>}</div>}
    </div>

    {loading && checklists.length === 0 && <div className="task-checklists-loading" role="status">正在加载检查清单…</div>}
    {loadError && <div className="task-checklists-error" role="alert"><p>{loadError}</p><button type="button" className="secondary compact" disabled={loading} onClick={reload}>{loading ? '正在加载…' : '重新加载'}</button></div>}
    {actionError && <div className="task-checklists-error" role="alert"><p>{actionError}</p><button type="button" className="link-button" onClick={() => { setActionError(''); reload(); }}>刷新清单</button></div>}
    {notice && <p className="notice task-checklist-feedback" role="status">{notice}</p>}

    {addingChecklist && <form className="task-checklist-new-form" onSubmit={createChecklist}>
      <input autoFocus required maxLength={maxChecklistTitleLength} aria-label="新检查清单名称" placeholder="例如：发布前检查" value={newChecklistTitle} disabled={creatingChecklist} onChange={event => setNewChecklistTitle(event.target.value)} onKeyDown={event => { if (event.key === 'Escape' && !creatingChecklist) { setAddingChecklist(false); setNewChecklistTitle(''); } }} />
      <button type="submit" className="compact" disabled={creatingChecklist || !newChecklistTitle.trim()}>{creatingChecklist ? '正在创建…' : '创建清单'}</button>
      <button type="button" className="secondary compact" disabled={creatingChecklist} onClick={() => { setAddingChecklist(false); setNewChecklistTitle(''); }}>取消</button>
    </form>}

    {loaded && !loading && !loadError && checklists.length === 0 && !addingChecklist && <div className="task-checklists-empty">{canAddChecklist ? '还没有检查清单。可以从空白清单开始，逐项核对工作步骤。' : '当前任务还没有检查清单。'}</div>}

    {checklists.length > 0 && <div className="task-checklists">
      {checklists.map((list, listIndex) => {
        const total = list.items.length;
        const completed = list.items.filter(item => item.completed).length;
        const percent = total > 0 ? Math.round(completed / total * 100) : 0;
        const editingTitle = editingChecklistId === list.id;
        const listBusy = busy.startsWith(`checklist:${list.id}`);
        const itemLimitReached = total >= maxChecklistItems;
        return <section key={list.id} className={`task-checklist${total > 0 && completed === total ? ' is-complete' : ''}`} aria-label={`检查清单：${list.title}`}>
          <div className="task-checklist-header">
            <div className="task-checklist-title-row">
              {editingTitle ? <form className="task-checklist-title-row" style={{ flex: 1 }} onSubmit={event => void renameChecklist(event, list)}>
                <input className="task-checklist-title-input" autoFocus required maxLength={maxChecklistTitleLength} aria-label="检查清单名称" value={checklistTitleDraft} disabled={listBusy} onChange={event => setChecklistTitleDraft(event.target.value)} onKeyDown={event => { if (event.key === 'Escape' && !listBusy) { event.stopPropagation(); setEditingChecklistId(null); } }} />
                <button type="submit" className="task-checklist-icon-button" aria-label="保存检查清单名称" title="保存" disabled={listBusy || !checklistTitleDraft.trim()}><Check size={14} aria-hidden="true" /></button>
                <button type="button" className="task-checklist-icon-button" aria-label="取消重命名检查清单" title="取消" disabled={listBusy} onClick={() => setEditingChecklistId(null)}><X size={14} aria-hidden="true" /></button>
              </form> : <>
                <h5 className="task-checklist-title">{list.title}</h5>
                <div className="task-checklist-actions">
                  {canManage && api.moveTaskChecklist && listIndex > 0 && <button type="button" className="task-checklist-icon-button" aria-label={`上移检查清单：${list.title}`} title="上移" disabled={Boolean(busy)} onClick={() => void moveChecklist(list, 'up')}><ArrowUp size={13} aria-hidden="true" /></button>}
                  {canManage && api.moveTaskChecklist && listIndex < checklists.length - 1 && <button type="button" className="task-checklist-icon-button" aria-label={`下移检查清单：${list.title}`} title="下移" disabled={Boolean(busy)} onClick={() => void moveChecklist(list, 'down')}><ArrowDown size={13} aria-hidden="true" /></button>}
                  {canRenameChecklist && <button type="button" className="task-checklist-icon-button" aria-label={`重命名检查清单：${list.title}`} title="重命名" disabled={Boolean(busy)} onClick={() => { clearFeedback(); setEditingChecklistId(list.id); setChecklistTitleDraft(list.title); }}><Pencil size={13} aria-hidden="true" /></button>}
                  {canDeleteChecklist && <button type="button" className="task-checklist-icon-button is-danger" aria-label={`删除检查清单：${list.title}`} title="删除" disabled={Boolean(busy)} onClick={() => requestDeleteChecklist(list)}><Trash size={13} aria-hidden="true" /></button>}
                </div>
              </>}
            </div>
            <div className="task-checklist-progress-line">
              <div className="task-checklist-progress" role="progressbar" aria-label={`“${list.title}”完成进度`} aria-valuemin={0} aria-valuemax={total} aria-valuenow={completed}><span style={{ width: `${percent}%` }} /></div>
              <span className="task-checklist-progress-text">{total > 0 ? `${completed}/${total} 已完成` : '暂无检查项'}</span>
            </div>
          </div>

          {list.items.length > 0 && <ul className="task-checklist-items" aria-label={`“${list.title}”检查项`}>
            {sortedItems(list.items).map((item, itemIndex) => {
              const editing = editingItem?.checklistId === list.id && editingItem.itemId === item.id;
              const itemBusy = busy.includes(`item:${item.id}:`) || listBusy || deleteBusy;
              return <li key={item.id} className={`task-checklist-item${item.completed ? ' is-completed' : ''}`}>
                <label className="task-checklist-checkbox" title={canToggleItems ? (item.completed ? '取消勾选' : '标记完成') : '当前状态不能修改检查项'}>
                  <input type="checkbox" checked={item.completed} disabled={!canToggleItems || Boolean(busy)} aria-label={`${item.completed ? '取消完成' : '标记完成'}：${item.title}`} onChange={() => void toggleItem(list, item)} />
                  <span aria-hidden="true"><Check size={11} strokeWidth={3} /></span>
                </label>
                <div className="task-checklist-item-copy">
                  {editing ? <form className="task-checklist-item-edit" onSubmit={event => void saveItemTitle(event, list, item)}>
                    <input className="task-checklist-item-input" autoFocus required maxLength={maxChecklistItemTitleLength} aria-label={`编辑检查项：${item.title}`} value={itemTitleDraft} disabled={itemBusy} onChange={event => setItemTitleDraft(event.target.value)} onKeyDown={event => { if (event.key === 'Escape' && !itemBusy) { event.stopPropagation(); setEditingItem(null); } }} />
                    <button type="submit" className="task-checklist-icon-button" aria-label="保存检查项" title="保存" disabled={itemBusy || !itemTitleDraft.trim()}><Check size={14} aria-hidden="true" /></button>
                    <button type="button" className="task-checklist-icon-button" aria-label="取消编辑检查项" title="取消" disabled={itemBusy} onClick={() => setEditingItem(null)}><X size={14} aria-hidden="true" /></button>
                  </form> : <>
                    <span className="task-checklist-item-title">{item.title}</span>
                    <small className="task-checklist-item-meta">{operationText(item)}</small>
                  </>}
                </div>
                {!editing && (canEditItemTitle || canDeleteItem || canMoveItems) && <div className="task-checklist-item-actions">
                  {canMoveItems && itemIndex > 0 && <button type="button" className="task-checklist-icon-button" aria-label={`上移检查项：${item.title}`} title="上移" disabled={Boolean(busy)} onClick={() => void moveItem(list, item, -1)}><ArrowUp size={13} aria-hidden="true" /></button>}
                  {canMoveItems && itemIndex < list.items.length - 1 && <button type="button" className="task-checklist-icon-button" aria-label={`下移检查项：${item.title}`} title="下移" disabled={Boolean(busy)} onClick={() => void moveItem(list, item, 1)}><ArrowDown size={13} aria-hidden="true" /></button>}
                  {canEditItemTitle && <button type="button" className="task-checklist-icon-button" aria-label={`编辑检查项：${item.title}`} title="编辑" disabled={Boolean(busy)} onClick={() => { clearFeedback(); setEditingItem({ checklistId: list.id, itemId: item.id }); setItemTitleDraft(item.title); }}><Pencil size={12} aria-hidden="true" /></button>}
                  {canDeleteItem && <button type="button" className="task-checklist-icon-button is-danger is-delete" aria-label={`删除检查项：${item.title}`} title="删除" disabled={Boolean(busy)} onClick={() => requestDeleteItem(list, item)}><Trash size={12} aria-hidden="true" /></button>}
                </div>}
              </li>;
            })}
          </ul>}

          {canAddItem && !itemLimitReached && <form className="task-checklist-add-item" onSubmit={event => void addItem(event, list)}>
            <Plus size={14} aria-hidden="true" />
            <input aria-label={`在“${list.title}”中填写新检查项`} placeholder="添加检查项，按 Enter 保存" maxLength={maxChecklistItemTitleLength} value={itemDrafts[list.id] ?? ''} disabled={Boolean(busy)} onChange={event => setItemDrafts(current => ({ ...current, [list.id]: event.target.value }))} />
            <button type="submit" className="secondary compact" aria-label={`向“${list.title}”添加检查项`} disabled={Boolean(busy) || !(itemDrafts[list.id] ?? '').trim()}>{busy === `item:${list.id}:add` ? '添加中…' : '添加'}</button>
          </form>}
          {canAddItem && itemLimitReached && <p className="task-checklist-limit">该清单已有 {maxChecklistItems} 个检查项，已达到单份清单上限。</p>}
        </section>;
      })}
    </div>}

    {task.project_archived && <p className="task-checklist-readonly">项目已归档，检查清单仅供查看。</p>}
    {!task.project_archived && closedTask && <p className="task-checklist-readonly">已完成或已取消的任务需先重新打开，才能修改检查清单。</p>}
    {loaded && !loadError && summary.totalItems > 0 && <p className="task-checklist-limit" aria-label={`清单总进度 ${overallPercent}%`}>所有清单合计：{summary.completedItems}/{summary.totalItems} 项已完成（{overallPercent}%）。</p>}

    {templatePickerOpen && <TaskChecklistTemplatePicker api={api} taskId={task.id} taskNumber={task.number} onSessionExpired={onSessionExpired} onClose={() => setTemplatePickerOpen(false)} onApplied={(created, template) => { const checklist = taskChecklistFrom(created, task.id); if (checklist) setChecklists(current => sortedChecklists([...current.filter(item => item.id !== checklist.id), checklist])); setTemplatePickerOpen(false); setNotice(checklist ? `已将模板“${template.title}”应用到任务，生成检查清单“${checklist.title}”。` : `已应用模板“${template.title}”。`); onChanged?.(); }} />}
    {deleting && <div className="dialog-backdrop"><div className="confirm-dialog task-checklist-confirm" role="dialog" aria-modal="true" aria-labelledby="checklist-delete-title" onKeyDown={event => { if (event.key === 'Escape' && !deleteBusy) { event.stopPropagation(); setDeleting(null); } }}>
      <p className="eyebrow">请确认</p>
      <h4 id="checklist-delete-title">{deleting.kind === 'checklist' ? '删除检查清单' : '删除检查项'}</h4>
      <p className="task-checklist-confirm-summary">{deleting.kind === 'checklist' ? `确定删除检查清单“${deleting.checklistTitle}”吗？${deleting.itemCount > 0 ? `其中的 ${deleting.itemCount} 个检查项也会一并删除。` : ''}` : `确定删除检查清单“${deleting.checklistTitle}”中的检查项“${deleting.item.title}”吗？`}</p>
      <p className="task-checklist-confirm-note">删除后无法恢复，任务历史会保留名称记录。</p>
      {deleteError && <p className="error" role="alert">{deleteError}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={deleteBusy} onClick={() => setDeleting(null)}>取消</button><button type="button" className="danger-button" disabled={deleteBusy} onClick={() => void confirmDelete()}>{deleteBusy ? '正在删除…' : deleting.kind === 'checklist' ? '确认删除清单' : '确认删除检查项'}</button></div>
    </div></div>}
  </section>;
}
