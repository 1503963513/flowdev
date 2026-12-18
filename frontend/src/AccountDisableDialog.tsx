import React, { useCallback, useEffect, useRef, useState } from 'react';
import { AccountsApi, ApiError, DisableImpactTask, DisableTaskHandoff, ManagedUser } from './api';
import { taskStatusLabels } from './taskPresentation';

type Props = {
  api: AccountsApi;
  user: ManagedUser;
  onClose: () => void;
  onDisabled: (message: string) => void;
  onSessionExpired: () => void;
  onAccessDenied?: () => void;
};

type Phase = 'loading' | 'ready' | 'error';

function errorText(error: unknown, fallback: string): string {
  return error instanceof Error && error.message ? error.message : fallback;
}

export default function AccountDisableDialog({ api, user, onClose, onDisabled, onSessionExpired, onAccessDenied }: Props) {
  const [tasks, setTasks] = useState<DisableImpactTask[]>([]);
  const [choices, setChoices] = useState<Record<string, string>>({});
  const [phase, setPhase] = useState<Phase>('loading');
  const [loadError, setLoadError] = useState('');
  const [confirmError, setConfirmError] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [needsReload, setNeedsReload] = useState(false);
  const requestId = useRef(0);

  const handleFailure = useCallback((error: unknown, fallback: string): string => {
    if (error instanceof ApiError && error.status === 401) {
      onSessionExpired();
      return '';
    }
    if (error instanceof ApiError && error.status === 403 && onAccessDenied) {
      onAccessDenied();
      return '';
    }
    return errorText(error, fallback);
  }, [onSessionExpired, onAccessDenied]);

  const load = useCallback(() => {
    const current = ++requestId.current;
    setPhase('loading');
    setLoadError('');
    setConfirmError('');
    setNeedsReload(false);
    api.getDisableImpact(user.id).then(impact => {
      if (current !== requestId.current) return;
      setTasks(impact.tasks);
      setChoices({});
      setPhase('ready');
    }).catch(error => {
      if (current !== requestId.current) return;
      const message = handleFailure(error, '无法加载该账号的未完成任务。');
      if (!message) return;
      setTasks([]);
      setChoices({});
      setPhase('error');
      setLoadError(message);
    });
  }, [api, user.id, handleFailure]);

  useEffect(() => {
    load();
    return () => { requestId.current += 1; };
  }, [load]);

  const impossibleTasks = tasks.filter(task => task.status === 'pending_acceptance' && task.candidates.length === 0);
  const unassignableTasks = tasks.filter(task => task.status !== 'pending_acceptance');

  function setTaskChoice(taskId: string, assigneeId: string) {
    if (needsReload) return;
    setConfirmError('');
    setChoices(current => ({ ...current, [taskId]: assigneeId }));
  }

  function clearAllChoices() {
    if (needsReload) return;
    setConfirmError('');
    setChoices(current => {
      const next = { ...current };
      for (const task of unassignableTasks) next[task.id] = '';
      return next;
    });
  }

  async function confirmDisable() {
    if (phase !== 'ready' || submitting || needsReload) return;
    if (impossibleTasks.length > 0) {
      setConfirmError('存在没有可接替成员的待验收任务，请先补充项目成员后再停用。');
      return;
    }
    const missing = tasks.find(task => task.status === 'pending_acceptance' && !choices[task.id]);
    if (missing) {
      setConfirmError(`请为待验收任务 ${missing.number} 指定接替人。`);
      return;
    }
    const invalid = tasks.find(task => choices[task.id] && !task.candidates.some(candidate => candidate.id === choices[task.id]));
    if (invalid) {
      setConfirmError(`任务 ${invalid.number} 的接替人已失效，请重新选择。`);
      return;
    }
    const assignments: DisableTaskHandoff[] = tasks.map(task => ({
      task_id: task.id,
      version: task.version,
      assignee_id: choices[task.id] || null,
    }));
    setSubmitting(true);
    setConfirmError('');
    try {
      await api.setActive(user.id, false, { task_policy: 'manual', assignments });
      const assignedCount = assignments.filter(item => item.assignee_id !== null).length;
      const successMessage = tasks.length === 0
        ? `已停用账号 ${user.display_name}，该账号没有未完成任务。`
        : `已停用账号 ${user.display_name}，${tasks.length} 项未完成任务已按交接安排处理（转交 ${assignedCount} 项，未分派 ${tasks.length - assignedCount} 项）。`;
      onDisabled(successMessage);
    } catch (error) {
      if (error instanceof ApiError && error.status === 409) setNeedsReload(true);
      const message = handleFailure(error, '停用账号失败。');
      if (message) setConfirmError(message);
    } finally {
      setSubmitting(false);
    }
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog disable-dialog" role="dialog" aria-modal="true" aria-labelledby="confirm-title">
    <p className="eyebrow">停用账号</p>
    <h4 id="confirm-title">停用账号：{user.display_name}</h4>
    <p className="hint">停用后 {user.display_name} 将立即退出所有设备且无法登录。请逐项处理其未完成任务；重新启用后恢复项目成员关系，但已转出或未分派的任务不会自动转回。若其为最后一名有效项目管理员，服务器会拒绝停用。</p>

    {phase === 'loading' && <><div className="disable-state" role="status">正在加载未完成任务和可接替成员…</div><div className="dialog-actions"><button type="button" className="secondary" onClick={onClose}>取消</button></div></>}
    {phase === 'error' && <div className="disable-state error-block">
      <p className="error" role="alert">{loadError}</p>
      <div className="dialog-actions"><button type="button" className="secondary" onClick={onClose}>取消</button><button type="button" onClick={load}>重新加载</button></div>
    </div>}
    {phase === 'ready' && <>
      {tasks.length === 0
        ? <div className="disable-state" role="status">该账号没有未完成任务，可以直接停用。</div>
        : <section className="disable-task-panel" aria-label="未完成任务交接">
          <div className="disable-task-toolbar">
            <div><strong>共 {tasks.length} 项未完成任务</strong><small>待处理和处理中任务可转交或留为未分派；待验收任务必须指定接替人并保持待验收。选择接替人后，待处理和处理中任务保持原状态。</small></div>
            {unassignableTasks.length > 0 && <button type="button" className="secondary compact" disabled={submitting || needsReload} onClick={clearAllChoices}>其余全部设为未分派</button>}
          </div>
          <div className="disable-task-list">
            {tasks.map(task => {
              const selected = choices[task.id] ?? '';
              const candidate = task.candidates.find(item => item.id === selected);
              const needsAssignee = task.status === 'pending_acceptance';
              const noCandidate = needsAssignee && task.candidates.length === 0;
              const outcome = selected
                ? needsAssignee ? `将转交给 ${candidate?.display_name ?? '所选成员'}，并保持待验收。` : `将转交给 ${candidate?.display_name ?? '所选成员'}，并保持${taskStatusLabels[task.status]}。`
                : task.status === 'in_progress' ? '未指定接替人：将设为未分派并回到待处理。' : '未指定接替人：将设为未分派待处理。';
              return <article className={`disable-task-item${noCandidate ? ' disable-task-blocked' : ''}`} key={task.id}>
                <div className="disable-task-main">
                  <div className="disable-task-meta"><span className="task-number">{task.number}</span><span className={`task-status task-status-${task.status.replace(/_/g, '-')}`}>{taskStatusLabels[task.status]}</span></div>
                  <strong>{task.title}</strong>
                  <small>所属项目：{task.project_name} · 当前负责人：{user.display_name}</small>
                </div>
                <label className="disable-task-choice">接替人
                  <select aria-label={`任务 ${task.number} 的接替人`} value={selected} disabled={submitting || needsReload || noCandidate} onChange={event => setTaskChoice(task.id, event.target.value)}>
                    {needsAssignee
                      ? <option value="" disabled>请选择接替人</option>
                      : <option value="">不指定（设为未分派）</option>}
                    {task.candidates.map(item => <option key={item.id} value={item.id}>{item.display_name}{item.username ? ` (@${item.username})` : ''}</option>)}
                  </select>
                </label>
                <p className={`disable-task-outcome${noCandidate ? ' error-inline' : ''}`}>{noCandidate ? '该项目没有其他有效成员，无法接替待验收任务。请先在项目中添加成员并指派负责人，再停用账号。' : outcome}</p>
              </article>;
            })}
          </div>
          {impossibleTasks.length > 0 && <p className="error" role="alert">有 {impossibleTasks.length} 项待验收任务没有可接替成员，当前无法停用该账号。</p>}
        </section>}
      {confirmError && <div className="disable-confirm-error"><p className="error dialog-error" role="alert">{confirmError}</p><button type="button" className="link-button" disabled={submitting} onClick={load}>重新加载任务</button></div>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={submitting} onClick={onClose}>取消</button><button type="button" disabled={submitting || needsReload || impossibleTasks.length > 0} onClick={() => void confirmDisable()}>{submitting ? '正在停用…' : '确认停用'}</button></div>
    </>}
  </div></div>;
}
