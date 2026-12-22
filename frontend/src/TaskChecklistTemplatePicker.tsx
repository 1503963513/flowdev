import React, { useCallback, useEffect, useState } from 'react';
import { ArrowRight, ClipboardList, RefreshCw, X } from 'lucide-react';
import { ApiError, ChecklistTemplate, TaskChecklist, TasksApi } from './api';
import { formatDateTime } from './taskPresentation';

type Props = {
  api: TasksApi;
  taskId: string;
  taskNumber: string;
  onClose: () => void;
  onApplied: (checklist: TaskChecklist, template: ChecklistTemplate) => void;
  onSessionExpired: () => void;
};

function pickerFailure(failure: unknown, fallback: string): string {
  if (failure instanceof ApiError) {
    if (failure.status === 403) return failure.message || '你没有权限应用此模板，或任务当前状态不允许新增检查清单。';
    if (failure.status === 404) return failure.message || '模板不存在或已被删除，请刷新模板列表。';
    if (failure.status === 409) return failure.message || '模板或任务已发生变化，请刷新后重试。';
    if (failure.status === 422 && failure.message) return failure.message;
  }
  return failure instanceof Error && failure.message ? failure.message : fallback;
}

export default function TaskChecklistTemplatePicker({ api, taskId, taskNumber, onClose, onApplied, onSessionExpired }: Props) {
  const [templates, setTemplates] = useState<ChecklistTemplate[]>([]);
  const [selected, setSelected] = useState<ChecklistTemplate | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [actionError, setActionError] = useState('');
  const [applying, setApplying] = useState(false);
  const [reloadKey, setReloadKey] = useState(0);
  const load = useCallback(() => { setLoadError(''); setActionError(''); setReloadKey(value => value + 1); }, []);

  useEffect(() => {
    let active = true; setLoading(true); setLoadError('');
    api.listTaskChecklistTemplates!(taskId).then(items => {
      if (!active) return;
      const sorted = [...items].sort((left, right) => (left.scope === right.scope ? 0 : left.scope === 'project' ? -1 : 1) || left.title.localeCompare(right.title, 'zh-Hans-CN') || left.id.localeCompare(right.id, undefined, { numeric: true }));
      setTemplates(sorted);
      setSelected(current => sorted.find(item => current && item.id === current.id && item.scope === current.scope) ?? sorted[0] ?? null);
    }).catch(failure => {
      if (!active) return;
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setTemplates([]); setSelected(null); setLoadError(pickerFailure(failure, '无法加载可用模板，请重试。'));
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [api, taskId, reloadKey, onSessionExpired]);

  async function apply() {
    if (!selected || applying || !api.applyTaskChecklistTemplate) return;
    setApplying(true); setActionError('');
    try {
      const created = await api.applyTaskChecklistTemplate(taskId, { template_id: selected.id, template_scope: selected.scope, version: selected.version });
      onApplied(created, selected);
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      if (failure instanceof ApiError && (failure.status === 404 || failure.status === 409)) setReloadKey(value => value + 1);
      setActionError(pickerFailure(failure, '应用模板失败，请重试。'));
    } finally { setApplying(false); }
  }

  const projectTemplates = templates.filter(template => template.scope === 'project');
  const systemTemplates = templates.filter(template => template.scope === 'system');

  return <div className="dialog-backdrop task-checklist-template-dialog-backdrop"><div className="confirm-dialog task-checklist-template-picker" role="dialog" aria-modal="true" aria-labelledby="task-checklist-template-picker-title" onKeyDown={event => { if (event.key === 'Escape' && !applying) { event.stopPropagation(); onClose(); } }}>
    <div className="task-checklist-template-picker-heading"><div><p className="eyebrow">检查清单 · {taskNumber}</p><h4 id="task-checklist-template-picker-title">从模板应用检查清单</h4><p>先预览模板中的检查项；应用后会新建一份可独立勾选和编辑的清单，不会修改原模板。</p></div><button type="button" className="checklist-template-icon-button" aria-label="关闭模板选择" disabled={applying} onClick={onClose}><X size={15} aria-hidden="true" /></button></div>
    {loading ? <div className="task-checklist-template-picker-state" role="status">正在加载可用模板…</div>
      : loadError ? <div className="task-checklist-template-picker-state"><p className="error" role="alert">{loadError}</p><button type="button" className="secondary compact" onClick={load}><RefreshCw size={13} aria-hidden="true" />重新加载模板</button></div>
        : templates.length === 0 ? <div className="task-checklist-template-picker-state"><ClipboardList size={22} aria-hidden="true" /><p>当前没有可用模板。<br />项目管理员可以在项目资料的“清单模板”中新建项目模板，或从系统模板复制一份。</p><button type="button" className="secondary compact" onClick={onClose}>返回任务</button></div>
          : <>
            <div className="task-checklist-template-picker-body">
              <div className="task-checklist-template-pick-list" role="listbox" aria-label="可用检查清单模板">
                {projectTemplates.length > 0 && <><p className="task-checklist-template-group-label">项目模板</p>{projectTemplates.map(template => { const checked = selected?.id === template.id && selected.scope === template.scope; return <button type="button" role="option" aria-selected={checked} key={`${template.scope}:${template.id}`} className={`task-checklist-template-pick${checked ? ' is-selected' : ''}`} onClick={() => { setSelected(template); setActionError(''); }}><strong>{template.title}</strong><small>{template.items.length} 个检查项 · 当前项目</small></button>; })}</>}
                {systemTemplates.length > 0 && <><p className="task-checklist-template-group-label">系统模板</p>{systemTemplates.map(template => { const checked = selected?.id === template.id && selected.scope === template.scope; return <button type="button" role="option" aria-selected={checked} key={`${template.scope}:${template.id}`} className={`task-checklist-template-pick${checked ? ' is-selected' : ''}`} onClick={() => { setSelected(template); setActionError(''); }}><strong>{template.title}</strong><small>{template.items.length} 个检查项 · 全公司通用</small></button>; }) }</>}
              </div>
              {selected && <div className="task-checklist-template-preview-pane" aria-label={`模板预览：${selected.title}`}>
                <p className="eyebrow">{selected.scope === 'system' ? '系统模板' : '项目模板'}</p><h5>{selected.title}</h5><p>{selected.items.length > 0 ? `包含 ${selected.items.length} 个检查项，应用后全部为未完成` : '这份模板没有检查项，应用后会生成一份空白清单。'}{selected.updated_at ? ` · 更新于 ${formatDateTime(selected.updated_at)}` : ''}</p>
                {selected.items.length > 0 ? <ol>{selected.items.map(item => <li key={item.id ?? item.position}><span aria-hidden="true">{item.position + 1}</span><p>{item.title}</p></li>)}</ol> : <div className="checklist-template-empty">暂无检查项，仍可应用后自行添加。</div>}
              </div>}
              {!selected && <div className="task-checklist-template-picker-state">请选择一份模板查看检查项。</div>}
            </div>
            <div className="task-checklist-template-picker-footer"><p>{actionError ? <span className="error" role="alert">{actionError}</span> : '同一模板可以多次应用，每次都会生成彼此独立的清单。'}</p><div><button type="button" className="secondary" disabled={applying} onClick={onClose}>取消</button><button type="button" disabled={!selected || applying} onClick={() => void apply()}>{applying ? '正在应用…' : <><ArrowRight size={14} aria-hidden="true" />应用到任务</>}</button></div></div>
          </>}
  </div></div>;
}