import React, { useEffect, useRef, useState } from 'react';
import type { BulkTaskOperation, BulkTaskResult, Task, TaskUser, TasksApi } from './api';
import { failureStatus, fromDateTimeLocal, taskErrorText } from './taskPresentation';
import type { TaskTaxonomyOption } from './taskTaxonomy';

type Props = { api: TasksApi; projectId: string; tasks: Task[]; members: TaskUser[]; categories: TaskTaxonomyOption[]; labels: TaskTaxonomyOption[]; optionsLoading: boolean; optionsError: string; onClose: () => void; onChanged: () => void; onSessionExpired: () => void };
const names: Record<BulkTaskOperation, string> = { assignee:'负责人', priority:'优先级', due_at:'截止时间', category:'分类', add_label:'添加标签', remove_label:'移除标签' };
const priorities = [{id:'low',name:'低'},{id:'normal',name:'普通'},{id:'high',name:'高'},{id:'urgent',name:'紧急'}];

export default function TaskBulkEdit({ api, projectId, tasks, members, categories, labels, optionsLoading, optionsError, onClose, onChanged, onSessionExpired }: Props) {
  const [operation, setOperation] = useState<BulkTaskOperation>('priority');
  const [value, setValue] = useState('normal');
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [uncertain, setUncertain] = useState(false);
  const [results, setResults] = useState<BulkTaskResult[] | null>(null);
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  const choices = operation === 'priority' ? priorities : operation === 'assignee' ? members.map(m => ({id:m.id,name:m.display_name})) : operation === 'category' ? categories : labels;
  const nullable = operation === 'assignee' || operation === 'category' || operation === 'due_at';
  const target = value === '' && nullable ? null : operation === 'due_at' ? fromDateTimeLocal(value) : value;
  const valid = target !== undefined && (target !== '' || nullable) && (operation !== 'add_label' && operation !== 'remove_label' || Boolean(target)) && !(optionsLoading && ['category','add_label','remove_label'].includes(operation)) && !(optionsError && ['category','add_label','remove_label'].includes(operation));
  const targetLabel = target === null ? '清除' : operation === 'due_at' ? value.replace('T', ' ') : choices.find(item => item.id === value)?.name ?? value;
  const failed = results?.filter(result => !result.success) ?? [];

  async function execute(ids: string[]) {
    if (!api.bulkUpdateTasks || !valid || ids.length === 0 || ids.length > 100 || target === undefined) return;
    setBusy(true); setError('');
    try {
      const response = await api.bulkUpdateTasks(projectId, {task_ids:ids, operation, value:target});
      const seen = new Set(response.results.map(result => result.task_id));
      if (response.results.length !== ids.length || seen.size !== ids.length || ids.some(id => !seen.has(id))) throw new Error('服务器返回的结果不完整，请刷新任务后核对。');
      if (!alive.current) return;
      setResults(previous => previous ? [...previous.filter(result => !ids.includes(result.task_id)), ...response.results] : response.results);
      if (response.results.some(result => result.success)) onChanged();
    } catch (failure) {
      if (!alive.current) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setUncertain(true);
      setError(`${taskErrorText(failure, '请求失败。')} 请求结果可能已部分生效，请关闭并刷新任务后核对。`);
      onChanged();
    } finally { if (alive.current) setBusy(false); }
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog project-dialog" role="dialog" aria-modal="true" aria-labelledby="bulk-title">
    <h4 id="bulk-title">批量修改任务</h4>
    {!confirming && !results && <>
      <p className="hint">已选择本页 {tasks.length} 项任务，一次修改一个字段。</p>
      <div className="compact-form">
        <label>修改内容<select value={operation} onChange={event => { const next = event.target.value as BulkTaskOperation; setOperation(next); setValue(next === 'priority' ? 'normal' : ''); setError(''); }}>{Object.entries(names).map(([id,name]) => <option key={id} value={id}>{name}</option>)}</select></label>
        {operation === 'due_at' ? <label>截止时间（留空为清除）<input type="datetime-local" value={value} onChange={event => setValue(event.target.value)} /></label> : <label>目标值<select value={value} onChange={event => setValue(event.target.value)}>{operation !== 'priority' && <option value="">{nullable ? '清除' : '请选择标签'}</option>}{choices.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}</select></label>}
      </div>
      {operation === 'assignee' && value === '' && <p className="hint">进行中的任务不能清除负责人，请改为转派。</p>}
      {optionsError && ['category','add_label','remove_label'].includes(operation) && <p className="error" role="alert">选项加载失败：{optionsError}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" onClick={onClose}>取消</button><button type="button" disabled={!valid} onClick={() => setConfirming(true)}>下一步</button></div>
    </>}
    {confirming && !results && <><p>将对 <strong>{tasks.length}</strong> 项任务执行：<strong>{names[operation]} → {targetLabel}</strong>。</p><p className="hint">每项任务独立校验，可能部分成功。</p><div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={uncertain ? onClose : () => setConfirming(false)}>{uncertain ? '关闭' : '返回'}</button><button type="button" disabled={busy || uncertain} onClick={() => void execute(tasks.map(task => task.id))}>{busy ? '正在处理…' : '确认修改'}</button></div></>}
    {results && <><p role="status">成功 {results.filter(result => result.success).length} 项，失败 {failed.length} 项。</p>{failed.length > 0 && <ul>{failed.map(result => <li key={result.task_id}>{tasks.find(task => task.id === result.task_id)?.number ?? result.task_id}：{result.error?.message || '操作失败，请重试。'}</li>)}</ul>}<div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>关闭</button>{failed.length > 0 && <button type="button" disabled={busy || uncertain || !valid} onClick={() => void execute(failed.map(result => result.task_id))}>{busy ? '正在重试…' : '仅重试失败项'}</button>}</div></>}
    {error && <p className="error" role="alert">{error}</p>}
  </div></div>;
}
