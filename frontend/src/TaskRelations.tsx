import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ArrowRight, Ban, CircleCheck, Clock3, Link2, Plus, RefreshCw, Search, TriangleAlert, X } from 'lucide-react';
import { Task, TaskRelation, TaskRelationType, TasksApi } from './api';
import { failureStatus, formatDateTime, taskErrorText, taskPriorityClass, taskPriorityLabel, taskStatusClass, taskStatusLabel, taskStatusLabels } from './taskPresentation';
import './task-relations.css';

type Props = {
  api: TasksApi;
  task: Task;
  projectArchived: boolean;
  refreshToken: string;
  onSessionExpired: () => void;
  onOpenTask: (taskId: string) => void;
  onChanged: () => void;
  onCountChange?: (count: number | null | 'error') => void;
};

const relationLabels: Record<TaskRelationType, string> = {
  related: '关联任务',
  blocked_by: '被阻塞于',
  blocks: '正在阻塞',
};

function relationKindText(relation: TaskRelation): string {
  if (relation.type === 'blocked_by' && relation.dependency_state === 'resolved') return '阻塞已解除';
  if (relation.type === 'blocked_by' && relation.dependency_state === 'cancelled') return '依赖已取消，需确认';
  if (relation.type === 'blocked_by') return '等待处理';
  return relation.task.status === 'completed' ? '对方已完成' : relation.task.status === 'cancelled' ? '对方已取消' : '';
}

function AddRelationDialog({ api, task, existing, onClose, onCreated, onStale, onSessionExpired }: {
  api: TasksApi;
  task: Task;
  existing: TaskRelation[];
  onClose: () => void;
  onCreated: (relation: TaskRelation, kind: 'related' | 'blocked_by') => void;
  onStale: () => void;
  onSessionExpired: () => void;
}) {
  const [kind, setKind] = useState<'related' | 'blocked_by'>('related');
  const [query, setQuery] = useState('');
  const [candidates, setCandidates] = useState<Task[]>([]);
  const [page, setPage] = useState(1);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [selectedId, setSelectedId] = useState('');
  const [busy, setBusy] = useState(false);
  const [submitError, setSubmitError] = useState('');
  const [retryKey, setRetryKey] = useState(0);
  const searchGeneration = useRef(0);

  useEffect(() => {
    let active = true;
    const current = ++searchGeneration.current;
    setLoading(true);
    setLoadError('');
    const timer = window.setTimeout(() => {
      api.listProjectTasks(task.project_id, { query: query.trim() || undefined, status: 'all', sort: 'updated_desc', page, pageSize: 20 }).then(page => {
        if (!active || current !== searchGeneration.current) return;
        setCandidates(page.items.filter(item => item.id !== task.id));
        setTotal(page.total);
        setLoading(false);
      }).catch(failure => {
        if (!active || current !== searchGeneration.current) return;
        if (failureStatus(failure) === 401) { onSessionExpired(); return; }
        setCandidates([]);
        setLoading(false);
        setLoadError(taskErrorText(failure, '无法搜索项目任务，请重试。'));
      });
    }, query.trim() ? 220 : 0);
    return () => { active = false; window.clearTimeout(timer); };
  }, [api, task.project_id, task.id, query, page, retryKey, onSessionExpired]);

  const selected = candidates.find(item => item.id === selectedId) ?? null;
  const selectionReason = (candidate: Task): string => {
    if (kind !== 'blocked_by') return '';
    if (candidate.id === task.parent?.id || candidate.parent?.id === task.id) return '父子任务不能互相阻塞，可以选择普通关联。';
    const reverse = existing.some(relation => relation.task.id === candidate.id && relation.type === 'blocks');
    if (reverse) return '两个任务之间已有阻塞关系，不能形成循环。';
    return '';
  };
  const existingKinds = (candidate: Task): string[] => existing.filter(relation => relation.task.id === candidate.id && (kind === 'related' ? relation.type === 'related' : relation.type === 'blocked_by' || relation.type === 'blocks')).map(relation => relationLabels[relation.type]);

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (!selected || busy || selectionReason(selected) || existingKinds(selected).length > 0) return;
    if (!api.createTaskRelation) { setSubmitError('当前服务不支持任务关联，请更新服务后重试。'); return; }
    setBusy(true);
    setSubmitError('');
    try {
      const relation = await api.createTaskRelation(task.id, { task_id: selected.id, kind });
      onCreated(relation, kind);
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setSubmitError(taskErrorText(failure, '添加任务关系失败，请刷新后重试。'));
      if (failureStatus(failure) === 409) onStale();
    } finally { setBusy(false); }
  }

  function choose(next: 'related' | 'blocked_by') {
    if (next === kind) return;
    setKind(next);
    setSelectedId('');
    setSubmitError('');
  }

  return <div className="dialog-backdrop" onMouseDown={event => { if (event.target === event.currentTarget && !busy) onClose(); }}>
    <div className="confirm-dialog project-dialog task-dialog relation-dialog" role="dialog" aria-modal="true" aria-labelledby="add-relation-title">
      <div className="relation-dialog-heading"><div><p className="eyebrow">{task.number}</p><h4 id="add-relation-title">为任务添加关系</h4></div><button type="button" className="relation-icon-button" aria-label="关闭添加关系" disabled={busy} onClick={onClose}><X size={16} aria-hidden="true" /></button></div>
      <p className="hint">只可选择同一项目中的其他任务。阻塞关系仅作提示，不会改变任务状态或流程。</p>
      <form className="compact-form" onSubmit={submit}>
        <fieldset className="relation-kind-picker">
          <legend>关系类型</legend>
          <label className={kind === 'related' ? 'is-selected' : ''}><input type="radio" name="relation-kind" value="related" checked={kind === 'related'} disabled={busy} onChange={() => choose('related')} /><span><strong><Link2 size={14} aria-hidden="true" />关联任务</strong><small>双向显示，方便查阅相关问题。</small></span></label>
          <label className={kind === 'blocked_by' ? 'is-selected' : ''}><input type="radio" name="relation-kind" value="blocked_by" checked={kind === 'blocked_by'} disabled={busy} onChange={() => choose('blocked_by')} /><span><strong><Ban size={14} aria-hidden="true" />被阻塞于</strong><small>当前任务正在等待所选任务完成。</small></span></label>
        </fieldset>
        <div className="relation-task-field">
          <label htmlFor="relation-task-search">选择同项目任务</label>
          <div className="relation-search-box"><Search size={14} aria-hidden="true" /><input id="relation-task-search" autoFocus value={query} disabled={busy} onChange={event => { setQuery(event.target.value); setPage(1); setSelectedId(''); setSubmitError(''); }} placeholder="搜索任务编号或标题" autoComplete="off" /></div>
          <div className="relation-candidates" role="group" aria-label="可选任务">
            {loading && <div className="relation-candidate-state">正在搜索项目任务…</div>}
            {!loading && loadError && <div className="relation-candidate-state is-error" role="alert"><span>{loadError}</span><button type="button" className="secondary compact" onClick={() => setRetryKey(value => value + 1)}><RefreshCw size={12} aria-hidden="true" />重试</button></div>}
            {!loading && !loadError && candidates.length === 0 && <div className="relation-candidate-state">{query.trim() ? '没有找到匹配的任务，试试其他标题或编号。' : '当前项目中暂无其他任务。'}</div>}
            {!loading && !loadError && candidates.map(candidate => {
              const unavailable = selectionReason(candidate);
              const duplicates = existingKinds(candidate);
              const disabled = busy || Boolean(unavailable) || duplicates.length > 0;
              const checked = candidate.id === selectedId;
              return <button key={candidate.id} type="button" className={`relation-candidate${checked ? ' is-selected' : ''}`} aria-pressed={checked} disabled={disabled} onClick={() => { setSelectedId(candidate.id); setSubmitError(''); }}>
                <span className="relation-candidate-radio" aria-hidden="true" />
                <span className="relation-candidate-main"><span><strong>{candidate.number}</strong>{candidate.title}</span><small>{candidate.assignee ? candidate.assignee.display_name : '未分派'}{unavailable ? ` · ${unavailable}` : duplicates.length > 0 ? ` · 已存在：${duplicates.join('、')}` : ''}</small></span>
                <span className="relation-candidate-status"><span className={`task-status ${taskStatusClass(candidate)}`}>{taskStatusLabel(candidate)}</span><span className={`task-priority ${taskPriorityClass(candidate.priority)}`}>{taskPriorityLabel(candidate.priority)}</span></span>
              </button>;
            })}
          </div>
          {total > 20 && <div className="relation-pagination" aria-label="候选任务分页">
            <button type="button" className="secondary compact" disabled={busy || loading || page <= 1} onClick={() => { setSelectedId(''); setPage(value => value - 1); }}>上一页</button>
            <span>第 {page} / {Math.ceil(total / 20)} 页</span>
            <button type="button" className="secondary compact" disabled={busy || loading || page * 20 >= total} onClick={() => { setSelectedId(''); setPage(value => value + 1); }}>下一页</button>
          </div>}
          {loading && candidates.length > 0 && <p className="relation-search-progress" role="status">正在更新搜索结果…</p>}
        </div>
        {submitError && <p className="error relation-form-error" role="alert">{submitError}</p>}
        <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" disabled={busy || !selected || Boolean(selectionReason(selected)) || existingKinds(selected).length > 0}>{busy ? '正在添加…' : kind === 'related' ? '添加关联' : '添加阻塞关系'}</button></div>
      </form>
    </div>
  </div>;
}

export default function TaskRelations({ api, task, projectArchived, refreshToken, onSessionExpired, onOpenTask, onChanged, onCountChange }: Props) {
  const [items, setItems] = useState<TaskRelation[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [actionError, setActionError] = useState('');
  const [adding, setAdding] = useState(false);
  const [confirmingId, setConfirmingId] = useState('');
  const [removingId, setRemovingId] = useState('');
  const requestId = useRef(0);
  const listRelations = api.listTaskRelations;

  const reload = useCallback(() => {
    const current = ++requestId.current;
    if (!listRelations) { setItems([]); setLoading(false); setError('当前服务不支持任务关联，请更新服务。'); return; }
    setLoading(true);
    setError('');
    listRelations(task.id).then(result => {
      if (current !== requestId.current) return;
      setItems(result); setLoading(false);
    }).catch(failure => {
      if (current !== requestId.current) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setLoading(false);
      setError(taskErrorText(failure, '无法加载任务关系，请重试。'));
    });
  }, [listRelations, task.id, onSessionExpired]);

  useEffect(() => {
    reload();
    return () => { requestId.current += 1; };
    // refreshToken is the parent's explicit signal to reload relations.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [task.id, refreshToken, listRelations]);

  useEffect(() => { setAdding(false); setConfirmingId(''); setActionError(''); setNotice(''); }, [task.id]);

  useEffect(() => { onCountChange?.(error ? 'error' : loading ? null : items.length); }, [items.length, loading, error, onCountChange]);

  const waiting = useMemo(() => items.filter(relation => relation.type === 'blocked_by' && relation.dependency_state === 'waiting'), [items]);
  const cancelled = useMemo(() => items.filter(relation => relation.type === 'blocked_by' && relation.dependency_state === 'cancelled'), [items]);
  const canManage = task.can_edit && !projectArchived && Boolean(api.createTaskRelation && api.deleteTaskRelation);

  async function remove(relation: TaskRelation) {
    if (!api.deleteTaskRelation || removingId) return;
    setRemovingId(relation.id); setNotice(''); setActionError('');
    try {
      await api.deleteTaskRelation(task.id, relation.id);
      setConfirmingId('');
      setNotice(`已解除与 ${relation.task.number} · ${relation.task.title} 的${relation.type === 'related' ? '关联' : '阻塞关系'}。`);
      reload(); onChanged();
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setConfirmingId('');
      const status = failureStatus(failure);
      setActionError(status === 404 ? '该任务关系已不存在，可能已被其他成员解除。' : taskErrorText(failure, '解除任务关系失败，请刷新后重试。'));
      if (status === 404 || status === 409) { reload(); onChanged(); }
    } finally { setRemovingId(''); }
  }

  const warningCount = waiting.length + cancelled.length;
  return <section className="task-relations-panel" aria-labelledby="task-relations-title">
    <div className="task-relations-heading">
      <div><p className="eyebrow">上下文与依赖</p><h4 id="task-relations-title"><Link2 size={15} aria-hidden="true" />任务关联<span className="count-pill">{items.length}</span></h4><p className="task-relations-summary">查看相关任务与等待原因。阻塞仅作提示，不会改变任务状态或阻止处理。</p></div>
      {canManage && api.createTaskRelation && <button type="button" className="secondary compact task-relations-add" disabled={loading} onClick={() => { setNotice(''); setActionError(''); setAdding(true); }}><Plus size={14} aria-hidden="true" />添加关系</button>}
    </div>

    {warningCount > 0 && <div className="task-dependency-alert" role="status"><TriangleAlert size={16} aria-hidden="true" /><div>{waiting.length > 0 && <strong>当前任务被 {waiting.length} 项任务阻塞</strong>}{cancelled.length > 0 && <strong>{cancelled.length} 项依赖任务已取消，需确认后续安排</strong>}<p>{waiting.length > 0 ? '以下依赖尚未完成，可查看详情或解除关系；任务仍可继续处理。' : '请确认是否解除阻塞关系或调整计划；任务状态没有被自动修改。'}</p></div></div>}

    {notice && <p className="notice task-relations-notice" role="status">{notice}</p>}
    {actionError && <p className="error task-relations-error" role="alert">{actionError}</p>}
    {loading && items.length === 0 && <div className="task-relations-state">正在加载任务关系…</div>}
    {error && <div className="task-relations-load-error" role="alert"><p>{error}</p><button type="button" className="secondary compact" onClick={reload}><RefreshCw size={13} aria-hidden="true" />重新加载</button></div>}
    {!loading && !error && items.length === 0 && <div className="task-relations-state task-relations-empty"><span className="relation-empty-icon"><Link2 size={16} aria-hidden="true" /></span><span>还没有关联任务。{canManage ? '添加相关的任务，或标明当前工作正在等待哪项任务。' : ''}</span></div>}

    {items.length > 0 && <ul className="task-relations-list" aria-label="任务关系列表">
      {items.map(relation => {
        const hint = relationKindText(relation);
        const relatedStatusTask = { status: relation.task.status, assignee: relation.task.assignee ?? null };
        const relatedStatusClass = relation.task.assignee === undefined && relation.task.status === 'pending' ? 'task-status-pending' : taskStatusClass(relatedStatusTask);
        const isDirected = relation.type !== 'related';
        return <li key={relation.id} className={`task-relation-row relation-${relation.type} state-${relation.dependency_state}`} data-relation-type={relation.type} data-relation-state={relation.dependency_state}>
          <span className={`task-relation-direction${isDirected ? ' is-directed' : ''}`}><span className="relation-direction-icon" aria-hidden="true">{relation.type === 'related' ? <Link2 size={13} /> : relation.type === 'blocks' ? <ArrowRight size={13} /> : <Ban size={13} />}</span><span>{relationLabels[relation.type]}</span></span>
          <button type="button" className="task-relation-open" onClick={() => onOpenTask(relation.task.id)} aria-label={relation.type === 'related' ? `打开关联任务 ${relation.task.number}：${relation.task.title}` : relation.type === 'blocked_by' ? `打开阻塞依赖 ${relation.task.number}：${relation.task.title}` : `打开被当前任务阻塞的 ${relation.task.number}：${relation.task.title}`}>
            <span className="task-relation-number">{relation.task.number}</span>
            <span className="task-relation-main"><strong>{relation.task.title}</strong><small>{relation.created_at ? `关系建立于 ${formatDateTime(relation.created_at)}` : '同项目任务'}</small></span>
            <span className="task-relation-badges"><span className={`task-status ${relatedStatusClass}`}>{relation.task.assignee === undefined && relation.task.status === 'pending' ? taskStatusLabels.pending : taskStatusLabel(relatedStatusTask)}</span>{hint && <span className={`task-relation-hint hint-${relation.dependency_state}`}>{relation.type === 'blocked_by' && relation.dependency_state === 'waiting' ? <Clock3 size={11} aria-hidden="true" /> : relation.type === 'blocked_by' && relation.dependency_state === 'resolved' ? <CircleCheck size={11} aria-hidden="true" /> : relation.dependency_state === 'cancelled' ? <TriangleAlert size={11} aria-hidden="true" /> : null}{hint}</span>}</span>
          </button>
          {canManage && api.deleteTaskRelation && (confirmingId === relation.id ? <span className="task-relation-confirm" role="group" aria-label={`确认解除与 ${relation.task.number} 的关系`}><button type="button" className="secondary compact" disabled={Boolean(removingId)} onClick={() => setConfirmingId('')}>保留</button><button type="button" className="compact relation-remove-confirm" disabled={Boolean(removingId)} onClick={() => void remove(relation)}>{removingId === relation.id ? '解除中…' : '确认解除'}</button></span> : relation.can_remove && <button type="button" className="secondary compact task-relation-remove" disabled={Boolean(removingId)} aria-label={`解除与 ${relation.task.number} 的${relation.type === 'related' ? '关联' : '阻塞关系'}`} onClick={() => { setNotice(''); setActionError(''); setConfirmingId(relation.id); }}>解除</button>)}
        </li>;
      })}
    </ul>}

    {adding && <AddRelationDialog api={api} task={task} existing={items} onSessionExpired={onSessionExpired} onClose={() => setAdding(false)} onStale={() => { reload(); onChanged(); }} onCreated={(relation, kind) => { setAdding(false); setNotice(kind === 'related' ? `已关联任务 ${relation.task.number} · ${relation.task.title}。` : `已标记为被 ${relation.task.number} · ${relation.task.title} 阻塞。`); reload(); onChanged(); }} />}
  </section>;
}
