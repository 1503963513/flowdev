import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Pencil, Plus, Tag, Trash } from 'lucide-react';
import { ApiError, ProjectLabel, ProjectsApi } from './api';
import './project-labels.css';

type LabelEditor = { label?: ProjectLabel };

const maxLabelNameLength = 40;
const maxProjectLabels = 100;

function labelError(failure: unknown, fallback: string): string {
  if (failure instanceof ApiError) {
    if (failure.status === 403) return '只有项目管理员或系统管理员可以管理标签，或你的权限已发生变化。';
    if (failure.status === 404) return '标签不存在，或你已无权访问该项目。';
    if (failure.status === 409) return failure.message || '同一项目中已存在同名标签。';
    if (failure.message && !failure.message.includes('?') && failure.message.length <= 300) return failure.message;
  }
  return failure instanceof Error && failure.message ? failure.message : fallback;
}

function LabelEditorDialog({ api, projectId, label, onClose, onSaved, onSessionExpired }: {
  api: ProjectsApi;
  projectId: string;
  label?: ProjectLabel;
  onClose: () => void;
  onSaved: (message: string) => void;
  onSessionExpired: () => void;
}) {
  const [name, setName] = useState(label?.name ?? '');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (busy) return;
    setError('');
    const cleanName = name.trim();
    if (!cleanName) { setError('请输入标签名称。'); return; }
    if ([...cleanName].length > maxLabelNameLength) { setError(`标签名称不能超过 ${maxLabelNameLength} 个字符。`); return; }
    if (label && cleanName === label.name) { onClose(); return; }
    setBusy(true);
    try {
      if (label) await api.updateLabel(projectId, label.id, { name: cleanName });
      else await api.addLabel(projectId, { name: cleanName });
      onSaved(label ? `标签已重命名为“${cleanName}”。` : `已添加标签“${cleanName}”。`);
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setError(labelError(failure, '保存标签失败，请重试。'));
    } finally {
      setBusy(false);
    }
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog label-dialog" role="dialog" aria-modal="true" aria-labelledby="label-dialog-title" onKeyDown={event => { if (event.key === 'Escape' && !busy) { event.stopPropagation(); onClose(); } }}>
    <p className="eyebrow">任务标签</p><h4 id="label-dialog-title">{label ? '编辑标签' : '添加标签'}</h4>
    <form className="compact-form" onSubmit={submit}>
      <label>标签名称<input required autoFocus maxLength={maxLabelNameLength} value={name} disabled={busy} onChange={event => setName(event.target.value)} placeholder="例如：紧急跟进" /></label>
      <p className="hint">最多 {maxLabelNameLength} 个字符；同一项目内的标签名称不能重复。任务可以同时选择多个标签，也可以不选。</p>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" disabled={busy}>{busy ? '正在保存…' : label ? '保存标签' : '添加标签'}</button></div>
    </form>
  </div></div>;
}

export default function ProjectLabelsPanel({ api, projectId, canManage, archived, onChanged, onSessionExpired }: {
  api: ProjectsApi;
  projectId: string;
  canManage: boolean;
  archived: boolean;
  onChanged?: () => void;
  onSessionExpired: () => void;
}) {
  const [labels, setLabels] = useState<ProjectLabel[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [loader, setLoader] = useState(0);
  const [editor, setEditor] = useState<LabelEditor | null>(null);
  const [deleting, setDeleting] = useState<ProjectLabel | null>(null);
  const [impact, setImpact] = useState<{ count: number } | null>(null);
  const [impactError, setImpactError] = useState('');
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [deleteError, setDeleteError] = useState('');
  const [notice, setNotice] = useState('');
  const mounted = useRef(true);
  const impactRequest = useRef(0);

  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);

  const load = useCallback(() => {
    setLoader(value => value + 1);
  }, []);

  useEffect(() => {
    let active = true;
    setLoading(true);
    setLoadError('');
    api.listLabels(projectId).then(items => {
      if (!active) return;
      setLabels(items);
    }).catch(failure => {
      if (!active) return;
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setLoadError(labelError(failure, '无法加载项目标签。'));
    }).finally(() => {
      if (active) setLoading(false);
    });
    return () => { active = false; };
  }, [api, projectId, loader, onSessionExpired]);

  const canEdit = canManage && !archived;

  function openDelete(label: ProjectLabel) {
    setDeleting(label);
    setImpact(null);
    setImpactError('');
    setDeleteError('');
    setNotice('');
    const request = ++impactRequest.current;
    api.getLabelDeleteImpact(projectId, label.id).then(result => {
      if (mounted.current && impactRequest.current === request) setImpact({ count: result.task_count });
    }).catch(failure => {
      if (!mounted.current || impactRequest.current !== request) return;
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); setDeleting(null); return; }
      setImpactError(labelError(failure, '无法确认该标签影响的任务数量。'));
    });
  }

  async function confirmDelete() {
    if (!deleting || !impact || deleteBusy) return;
    setDeleteBusy(true);
    setDeleteError('');
    try {
      await api.deleteLabel(projectId, deleting.id);
      const affected = impact.count;
      const message = affected > 0 ? `已删除标签“${deleting.name}”，${affected} 项任务已移除该标签。` : `已删除标签“${deleting.name}”。`;
      setDeleting(null);
      setNotice(message);
      onChanged?.();
      load();
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setDeleteError(labelError(failure, '删除标签失败，请重试。'));
    } finally {
      setDeleteBusy(false);
    }
  }

  return <section className="panel project-labels-panel" aria-labelledby="labels-title">
    <div className="panel-heading">
      <div><p className="eyebrow">任务组织</p><h4 id="labels-title">项目标签 {!loading && !loadError && <span className="count-pill">{labels.length}</span>}</h4></div>
      {canEdit && <button type="button" className="secondary compact label-add-button" disabled={labels.length >= maxProjectLabels} title={labels.length >= maxProjectLabels ? `每个项目最多创建 ${maxProjectLabels} 个标签` : undefined} onClick={() => { setNotice(''); setEditor({}); }}><Plus size={14} aria-hidden="true" />添加标签</button>}
    </div>
    <p className="hint label-panel-hint">标签是任务的选填属性，支持多选和按需创建；新项目不预置标签，可随团队工作方式逐步补充。</p>
    {loading ? <div className="empty compact-empty" role="status">正在加载项目标签…</div>
      : loadError ? <div className="inline-error label-load-error"><p className="error" role="alert">{loadError}</p><button type="button" className="secondary compact" onClick={load}>重新加载</button></div>
        : labels.length === 0 ? <div className="empty compact-empty">{canManage ? '项目还没有标签。添加标签后，成员可以在创建或编辑任务时选用。' : '项目还没有标签。'}</div>
          : <ul className="label-list" aria-label="项目标签列表">
            {labels.map(label => <li key={label.id} className="label-item">
              <span className="label-icon" aria-hidden="true"><Tag size={15} /></span>
              <div className="label-copy"><strong>{label.name}</strong><small>{label.task_count > 0 ? `${label.task_count} 项任务正在使用` : '尚未用于任务'}</small></div>
              {canEdit && <div className="label-actions">
                <button type="button" className="secondary compact label-edit-button" aria-label={`编辑标签：${label.name}`} onClick={() => { setNotice(''); setEditor({ label }); }}><Pencil size={13} aria-hidden="true" />重命名</button>
                <button type="button" className="link-button danger-link label-delete-button" aria-label={`删除标签：${label.name}`} onClick={() => openDelete(label)}><Trash size={13} aria-hidden="true" />删除</button>
              </div>}
            </li>)}
          </ul>}
    {!canEdit && canManage && archived && <p className="hint label-readonly-hint">项目已归档，标签仅供查看。</p>}
    {canEdit && labels.length >= maxProjectLabels && <p className="hint label-readonly-hint">已达到每个项目 {maxProjectLabels} 个标签的上限；如需新增，请先删除或合并现有标签。</p>}
    {!canManage && <p className="hint label-readonly-hint">仅项目管理员可以新增、重命名或删除标签。</p>}
    {notice && <p className="notice label-notice" role="status">{notice}</p>}
    {editor && <LabelEditorDialog api={api} projectId={projectId} label={editor.label} onSessionExpired={onSessionExpired} onClose={() => setEditor(null)} onSaved={message => { setEditor(null); setNotice(message); onChanged?.(); load(); }} />}
    {deleting && <div className="dialog-backdrop"><div className="confirm-dialog label-delete-dialog" role="dialog" aria-modal="true" aria-labelledby="label-delete-title" onKeyDown={event => { if (event.key === 'Escape' && !deleteBusy) { event.stopPropagation(); setDeleting(null); } }}>
      <p className="eyebrow">请确认</p><h4 id="label-delete-title">删除标签</h4>
      <p className="hint">确定删除标签“{deleting.name}”吗？</p>
      {!impact && !impactError && <p className="hint label-impact-loading" role="status">正在确认受影响的任务…</p>}
      {impact && <p className={impact.count > 0 ? 'label-impact warning' : 'label-impact'}>{impact.count > 0 ? `有 ${impact.count} 项任务正在使用该标签。删除后，这些任务将移除该标签，任务内容、负责人、进度和其他标签不受影响。` : '当前没有任务使用该标签。删除后不可恢复。'}</p>}
      {impactError && <div className="label-impact-error"><p className="error" role="alert">{impactError}</p><button type="button" className="link-button" onClick={() => openDelete(deleting)}>重试</button></div>}
      {impact && impact.count > 0 && <p className="hint">相关任务的变更历史会记录被移除的标签名称；此操作无法撤销。</p>}
      {deleteError && <p className="error" role="alert">{deleteError}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={deleteBusy} onClick={() => setDeleting(null)}>取消</button><button type="button" className="label-confirm-delete" disabled={deleteBusy || !impact} onClick={() => void confirmDelete()}>{deleteBusy ? '正在删除…' : '确认删除'}</button></div>
    </div></div>}
  </section>;
}
