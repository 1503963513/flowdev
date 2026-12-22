import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Pencil, Plus, Shapes, Trash } from 'lucide-react';
import { ApiError, ProjectCategory, ProjectsApi } from './api';
import './project-categories.css';

type CategoryEditor = { category?: ProjectCategory };

function categoryError(failure: unknown, fallback: string): string {
  if (failure instanceof ApiError) {
    if (failure.status === 403) return '只有项目管理员或系统管理员可以管理分类，或你的权限已发生变化。';
    if (failure.status === 404) return '分类不存在，或你已无权访问该项目。';
    if (failure.status === 409) return failure.message || '同一项目中已存在同名分类。';
    if (failure.message && !failure.message.includes('?') && failure.message.length <= 300) return failure.message;
  }
  return failure instanceof Error && failure.message ? failure.message : fallback;
}

function CategoryEditorDialog({ api, projectId, category, onClose, onSaved, onSessionExpired }: {
  api: ProjectsApi;
  projectId: string;
  category?: ProjectCategory;
  onClose: () => void;
  onSaved: (message: string) => void;
  onSessionExpired: () => void;
}) {
  const [name, setName] = useState(category?.name ?? '');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (busy) return;
    setError('');
    const cleanName = name.trim();
    if (!cleanName) { setError('请输入分类名称。'); return; }
    if ([...cleanName].length > 40) { setError('分类名称不能超过 40 个字符。'); return; }
    if (category && cleanName === category.name) { onClose(); return; }
    setBusy(true);
    try {
      if (category) await api.updateCategory(projectId, category.id, { name: cleanName });
      else await api.addCategory(projectId, { name: cleanName });
      onSaved(category ? `分类已重命名为“${cleanName}”。` : `已添加分类“${cleanName}”。`);
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setError(categoryError(failure, '保存分类失败，请重试。'));
    } finally {
      setBusy(false);
    }
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog category-dialog" role="dialog" aria-modal="true" aria-labelledby="category-dialog-title" onKeyDown={event => { if (event.key === 'Escape' && !busy) { event.stopPropagation(); onClose(); } }}>
    <p className="eyebrow">任务分类</p><h4 id="category-dialog-title">{category ? '编辑分类' : '添加分类'}</h4>
    <form className="compact-form" onSubmit={submit}>
      <label>分类名称<input required autoFocus maxLength={40} value={name} disabled={busy} onChange={event => setName(event.target.value)} placeholder="例如：功能需求" /></label>
      <p className="hint">最多 40 个字符；同一项目内的分类名称不能重复。分类是可选项，任务可以保持未分类。</p>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" disabled={busy}>{busy ? '正在保存…' : category ? '保存分类' : '添加分类'}</button></div>
    </form>
  </div></div>;
}

export default function ProjectCategoriesPanel({ api, projectId, canManage, archived, onChanged, onSessionExpired }: {
  api: ProjectsApi;
  projectId: string;
  canManage: boolean;
  archived: boolean;
  onChanged?: () => void;
  onSessionExpired: () => void;
}) {
  const [categories, setCategories] = useState<ProjectCategory[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [loader, setLoader] = useState(0);
  const [editor, setEditor] = useState<CategoryEditor | null>(null);
  const [deleting, setDeleting] = useState<ProjectCategory | null>(null);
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
    api.listCategories(projectId).then(items => {
      if (!active) return;
      setCategories(items);
    }).catch(failure => {
      if (!active) return;
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setLoadError(categoryError(failure, '无法加载项目分类。'));
    }).finally(() => {
      if (active) setLoading(false);
    });
    return () => { active = false; };
  }, [api, projectId, loader, onSessionExpired]);

  const canEdit = canManage && !archived;

  function openDelete(category: ProjectCategory) {
    setDeleting(category);
    setImpact(null);
    setImpactError('');
    setDeleteError('');
    setNotice('');
    const request = ++impactRequest.current;
    api.getCategoryDeleteImpact(projectId, category.id).then(result => {
      if (mounted.current && impactRequest.current === request) setImpact({ count: result.task_count });
    }).catch(failure => {
      if (!mounted.current || impactRequest.current !== request) return;
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); setDeleting(null); return; }
      setImpactError(categoryError(failure, '无法确认该分类影响的任务数量。'));
    });
  }

  async function confirmDelete() {
    if (!deleting || !impact || deleteBusy) return;
    setDeleteBusy(true);
    setDeleteError('');
    try {
      await api.deleteCategory(projectId, deleting.id);
      const affected = impact.count;
      const message = affected > 0 ? `已删除分类“${deleting.name}”，${affected} 项任务已变为未分类。` : `已删除分类“${deleting.name}”。`;
      setDeleting(null);
      setNotice(message);
      onChanged?.();
      load();
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      setDeleteError(categoryError(failure, '删除分类失败，请重试。'));
    } finally {
      setDeleteBusy(false);
    }
  }

  return <section className="panel project-categories-panel" aria-labelledby="categories-title">
    <div className="panel-heading">
      <div><p className="eyebrow">任务组织</p><h4 id="categories-title">项目分类 {!loading && !loadError && <span className="count-pill">{categories.length}</span>}</h4></div>
      {canEdit && <button type="button" className="secondary compact category-add-button" disabled={categories.length >= 100} title={categories.length >= 100 ? '每个项目最多创建 100 个分类' : undefined} onClick={() => { setNotice(''); setEditor({}); }}><Plus size={14} aria-hidden="true" />添加分类</button>}
    </div>
    <p className="hint category-panel-hint">分类是任务的选填属性，帮助团队整理工作；新建项目会预置常用分类，可按需调整。</p>
    {loading ? <div className="empty compact-empty" role="status">正在加载项目分类…</div>
      : loadError ? <div className="inline-error category-load-error"><p className="error" role="alert">{loadError}</p><button type="button" className="secondary compact" onClick={load}>重新加载</button></div>
        : categories.length === 0 ? <div className="empty compact-empty">{canManage ? '项目还没有分类。添加分类后，成员可以在创建或编辑任务时选用。' : '项目还没有分类。'}</div>
          : <ul className="category-list" aria-label="项目分类列表">
            {categories.map(category => <li key={category.id} className="category-item">
              <span className="category-icon" aria-hidden="true"><Shapes size={15} /></span>
              <div className="category-copy"><strong>{category.name}</strong><small>{category.task_count > 0 ? `${category.task_count} 项任务正在使用` : '尚未用于任务'}</small></div>
              {canEdit && <div className="category-actions">
                <button type="button" className="secondary compact category-edit-button" aria-label={`编辑分类：${category.name}`} onClick={() => { setNotice(''); setEditor({ category }); }}><Pencil size={13} aria-hidden="true" />重命名</button>
                <button type="button" className="link-button danger-link category-delete-button" aria-label={`删除分类：${category.name}`} onClick={() => openDelete(category)}><Trash size={13} aria-hidden="true" />删除</button>
              </div>}
            </li>)}
          </ul>}
    {!canEdit && canManage && archived && <p className="hint category-readonly-hint">项目已归档，分类仅供查看。</p>}
    {canEdit && categories.length >= 100 && <p className="hint category-readonly-hint">已达到每个项目 100 个分类的上限；如需新增，请先删除或合并现有分类。</p>}
    {!canManage && <p className="hint category-readonly-hint">仅项目管理员可以新增、重命名或删除分类。</p>}
    {notice && <p className="notice category-notice" role="status">{notice}</p>}
    {editor && <CategoryEditorDialog api={api} projectId={projectId} category={editor.category} onSessionExpired={onSessionExpired} onClose={() => setEditor(null)} onSaved={message => { setEditor(null); setNotice(message); onChanged?.(); load(); }} />}
    {deleting && <div className="dialog-backdrop"><div className="confirm-dialog category-delete-dialog" role="dialog" aria-modal="true" aria-labelledby="category-delete-title" onKeyDown={event => { if (event.key === 'Escape' && !deleteBusy) { event.stopPropagation(); setDeleting(null); } }}>
      <p className="eyebrow">请确认</p><h4 id="category-delete-title">删除分类</h4>
      <p className="hint">确定删除分类“{deleting.name}”吗？</p>
      {!impact && !impactError && <p className="hint category-impact-loading" role="status">正在确认受影响的任务…</p>}
      {impact && <p className={impact.count > 0 ? 'category-impact warning' : 'category-impact'}>{impact.count > 0 ? `有 ${impact.count} 项任务正在使用该分类。删除后，这些任务将变为未分类，任务内容、负责人和进度不受影响。` : '当前没有任务使用该分类。删除后不可恢复。'}</p>}
      {impactError && <div className="category-impact-error"><p className="error" role="alert">{impactError}</p><button type="button" className="link-button" onClick={() => openDelete(deleting)}>重试</button></div>}
      {impact && impact.count > 0 && <p className="hint">相关任务的变更历史会记录分类名称；此操作无法撤销。</p>}
      {deleteError && <p className="error" role="alert">{deleteError}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={deleteBusy} onClick={() => setDeleting(null)}>取消</button><button type="button" className="category-confirm-delete" disabled={deleteBusy || !impact} onClick={() => void confirmDelete()}>{deleteBusy ? '正在删除…' : '确认删除'}</button></div>
    </div></div>}
  </section>;
}
