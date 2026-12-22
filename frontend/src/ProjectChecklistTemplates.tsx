import React, { useCallback, useEffect, useState } from 'react';
import { ArrowDown, ArrowUp, ClipboardList, Copy, Eye, Globe2, ListChecks, Pencil, Plus, Trash, X } from 'lucide-react';
import { ApiError, ChecklistTemplate, ChecklistTemplateInput, ChecklistTemplateScope, ProjectsApi } from './api';
import { formatDateTime } from './taskPresentation';
import './checklist-templates.css';

const maxTitleLength = 200;
const maxItemLength = 500;
const maxItems = 200;

type EditorState = { scope: ChecklistTemplateScope; template?: ChecklistTemplate };

function isStaleTemplateFailure(failure: unknown): boolean {
  return failure instanceof ApiError && (failure.status === 404 || failure.status === 409);
}

function templateError(failure: unknown, fallback: string): string {
  if (failure instanceof ApiError) {
    if (failure.status === 401) return '登录状态已过期，请重新登录。';
    if (failure.status === 403) return failure.message || '你没有执行此模板操作的权限，或操作已被当前状态禁止。';
    if (failure.status === 404) return failure.message || '模板不存在，可能已被删除。';
    if (failure.status === 409) return failure.message || '模板已被其他管理员修改，请刷新后重试。';
    if (failure.status === 422 && failure.message) return failure.message;
  }
  return failure instanceof Error && failure.message ? failure.message : fallback;
}

function TemplatePreviewDialog({ template, onClose }: { template: ChecklistTemplate; onClose: () => void }) {
  return <div className="dialog-backdrop"><div className="confirm-dialog checklist-template-preview" role="dialog" aria-modal="true" aria-labelledby="template-preview-title" onKeyDown={event => { if (event.key === 'Escape') { event.stopPropagation(); onClose(); } }}>
    <div className="checklist-template-dialog-heading"><div><p className="eyebrow">{template.scope === 'system' ? '系统模板' : '项目模板'}</p><h4 id="template-preview-title">{template.title}</h4></div><button type="button" className="checklist-template-icon-button" aria-label="关闭模板预览" onClick={onClose}><X size={15} aria-hidden="true" /></button></div>
    <p className="hint">{template.items.length} 个检查项{template.scope === 'system' ? ' · 可复制到项目后按项目需要调整' : ''}</p>
    {template.items.length === 0 ? <div className="checklist-template-empty">这份模板暂时没有检查项。</div> : <ol className="checklist-template-preview-items">{template.items.map(item => <li key={item.id ?? item.position}><span>{item.position + 1}</span><p>{item.title}</p></li>)}</ol>}
    <div className="dialog-actions"><button type="button" className="secondary" autoFocus onClick={onClose}>关闭</button></div>
  </div></div>;
}

function TemplateEditorDialog({ api, projectId, scope, template, onClose, onSaved, onStale, onSessionExpired }: {
  api: ProjectsApi; projectId: string; scope: ChecklistTemplateScope; template?: ChecklistTemplate;
  onClose: () => void; onSaved: (message: string) => void; onStale: () => void; onSessionExpired: () => void;
}) {
  const [title, setTitle] = useState(template?.title ?? '');
  const [items, setItems] = useState<string[]>(() => template?.items.map(item => item.title) ?? ['']);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  function changeItem(index: number, value: string) { setItems(current => current.map((item, itemIndex) => itemIndex === index ? value : item)); }
  function moveItem(index: number, delta: number) {
    const target = index + delta;
    if (target < 0 || target >= items.length) return;
    setItems(current => { const next = [...current]; [next[index], next[target]] = [next[target], next[index]]; return next; });
  }
  async function save(event: React.FormEvent) {
    event.preventDefault(); if (busy) return; setError('');
    const cleanTitle = title.trim();
    const cleanItems = items.map(item => item.trim()).filter(Boolean);
    if (!cleanTitle) { setError('请输入模板名称。'); return; }
    if ([...cleanTitle].length > maxTitleLength) { setError(`模板名称不能超过 ${maxTitleLength} 个字符。`); return; }
    if (cleanItems.some(item => [...item].length > maxItemLength)) { setError(`每个检查项不能超过 ${maxItemLength} 个字符。`); return; }
    if (cleanItems.length > maxItems) { setError(`一份模板最多包含 ${maxItems} 个检查项。`); return; }
    const input: ChecklistTemplateInput = { title: cleanTitle, items: cleanItems, ...(template ? { version: template.version } : {}) };
    setBusy(true);
    try {
      if (scope === 'system') {
        if (template) await api.updateSystemChecklistTemplate(template.id, input); else await api.createSystemChecklistTemplate(input);
      } else if (template) await api.updateProjectChecklistTemplate(projectId, template.id, input); else await api.createProjectChecklistTemplate(projectId, input);
      onSaved(template ? `模板“${cleanTitle}”已更新。` : `已创建模板“${cleanTitle}”。`);
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      if (isStaleTemplateFailure(failure)) {
        onStale();
        setError('模板已被其他管理员修改或删除，列表正在重新加载。请关闭此窗口后重新打开最新模板。');
        return;
      }
      setError(templateError(failure, '保存模板失败，请重试。'));
    } finally { setBusy(false); }
  }

  const label = scope === 'system' ? '系统模板' : '项目模板';
  return <div className="dialog-backdrop"><div className="confirm-dialog checklist-template-editor" role="dialog" aria-modal="true" aria-labelledby="template-editor-title" onKeyDown={event => { if (event.key === 'Escape' && !busy) { event.stopPropagation(); onClose(); } }}>
    <p className="eyebrow">{label}</p><h4 id="template-editor-title">{template ? `编辑${label}` : `新建${label}`}</h4>
    <p className="hint">{scope === 'system' ? '系统模板供全公司预览和应用；修改或删除不会影响已经生成的检查清单。' : '项目模板仅在当前项目中可用；应用后会生成可独立编辑的检查清单副本。'}</p>
    <form className="compact-form checklist-template-form" onSubmit={save}>
      <label>模板名称<input required autoFocus maxLength={maxTitleLength} value={title} disabled={busy} onChange={event => setTitle(event.target.value)} placeholder="例如：版本发布检查" /></label>
      <div className="checklist-template-editor-items"><div className="checklist-template-items-heading"><span>检查项顺序</span><button type="button" className="link-button" disabled={busy || items.length >= maxItems} onClick={() => setItems(current => [...current, ''])}><Plus size={13} aria-hidden="true" />添加检查项</button></div>
        {items.length === 0 ? <p className="checklist-template-empty">模板暂时没有检查项，可以保存后稍后补充。</p> : <ol className="checklist-template-edit-list">{items.map((item, index) => <li key={index}>
          <span className="checklist-template-item-number" aria-hidden="true">{index + 1}</span>
          <input aria-label={`模板检查项 ${index + 1}`} value={item} maxLength={maxItemLength} disabled={busy} placeholder="填写检查步骤" onChange={event => changeItem(index, event.target.value)} />
          <div className="checklist-template-item-actions"><button type="button" className="checklist-template-icon-button" aria-label={`上移模板检查项 ${index + 1}`} title="上移" disabled={busy || index === 0} onClick={() => moveItem(index, -1)}><ArrowUp size={13} aria-hidden="true" /></button><button type="button" className="checklist-template-icon-button" aria-label={`下移模板检查项 ${index + 1}`} title="下移" disabled={busy || index === items.length - 1} onClick={() => moveItem(index, 1)}><ArrowDown size={13} aria-hidden="true" /></button><button type="button" className="checklist-template-icon-button is-danger" aria-label={`移除模板检查项 ${index + 1}`} title="移除" disabled={busy} onClick={() => setItems(current => current.filter((_, itemIndex) => itemIndex !== index))}><Trash size={13} aria-hidden="true" /></button></div>
        </li>)}</ol>}
        <p className="hint">空白项不会保存；顺序会原样复制到新应用的检查清单，成员之后可以独立调整。最多 {maxItems} 项。</p>
      </div>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={onClose}>取消</button><button type="submit" disabled={busy || !title.trim()}>{busy ? '正在保存…' : template ? '保存模板' : '创建模板'}</button></div>
    </form>
  </div></div>;
}

type ColumnProps = {
  scope: ChecklistTemplateScope; templates: ChecklistTemplate[]; loading: boolean; error: string; onRetry: () => void;
  canEdit: boolean; canCopy: boolean; busyId: string;
  onPreview: (template: ChecklistTemplate) => void; onEdit: (template: ChecklistTemplate) => void; onDelete: (template: ChecklistTemplate) => void; onCopy: (template: ChecklistTemplate) => void;
};

function sortTemplates(items: ChecklistTemplate[]): ChecklistTemplate[] {
  return [...items].sort((left, right) => left.title.localeCompare(right.title, 'zh-Hans-CN') || left.id.localeCompare(right.id, undefined, { numeric: true }));
}

function TemplateSection({ scope, templates, loading, error, onRetry, canEdit, canCopy, busyId, onPreview, onEdit, onDelete, onCopy }: ColumnProps) {
  const system = scope === 'system';
  return <section className={`checklist-template-section is-${scope}`} aria-labelledby={`${scope}-templates-title`}>
    <div className="checklist-template-section-heading">
      <div className="checklist-template-section-title">
        <span className="checklist-template-section-icon" aria-hidden="true">{system ? <Globe2 size={15} /> : <ClipboardList size={15} />}</span>
        <h5 id={`${scope}-templates-title`}>{system ? '系统模板' : '项目模板'}</h5>
        {!loading && !error && <span className="count-pill">{templates.length}</span>}
      </div>
      {!system && <p>仅用于当前项目，应用到任务后会生成一份独立清单。</p>}
      {system && canCopy && <p>可复制到当前项目后调整。</p>}
    </div>
    {loading ? <div className="checklist-template-state" role="status">正在加载{system ? '系统' : '项目'}模板…</div>
      : error ? <div className="inline-error checklist-template-error"><p className="error" role="alert">{error}</p><button type="button" className="secondary compact" onClick={onRetry}>重新加载</button></div>
        : templates.length === 0 ? <div className="checklist-template-state is-empty">{system ? '暂无系统模板。' : '项目还没有专属模板。可以新建一份空白模板，或从系统模板复制后按项目需要修改。'}</div>
          : <div className="checklist-template-cards">{templates.map(template => <article key={template.id} className="checklist-template-card" data-template-id={template.id}>
            <div className="checklist-template-card-icon" aria-hidden="true"><ClipboardList size={16} /></div>
            <div className="checklist-template-card-copy">
              <h6 title={template.title}>{template.title}</h6>
              <p>{template.items.length > 0 ? <><span className="checklist-template-item-count"><ListChecks size={12} aria-hidden="true" />{template.items.length} 个检查项</span>{template.items[0]?.title && <span className="checklist-template-excerpt" title={template.items[0].title}>{template.items[0].title}{template.items.length > 1 ? ' 等' : ''}</span>}</> : '暂无检查项'}</p>
              {template.updated_at && <small>更新于 {formatDateTime(template.updated_at)}</small>}
            </div>
            <div className="checklist-template-card-actions">
              <button type="button" className="secondary compact checklist-template-preview-action" aria-label={`预览模板：${template.title}`} onClick={() => onPreview(template)}><Eye size={13} aria-hidden="true" />预览</button>
              {system && canCopy && <button type="button" className="secondary compact" aria-label={`复制到项目：${template.title}`} disabled={Boolean(busyId)} onClick={() => onCopy(template)}><Copy size={13} aria-hidden="true" />{busyId === `copy:${template.id}` ? '正在复制…' : '复制到项目'}</button>}
              {canEdit && <><button type="button" className="checklist-template-action" aria-label={`编辑模板：${template.title}`} disabled={Boolean(busyId)} onClick={() => onEdit(template)}><Pencil size={13} aria-hidden="true" />编辑</button><button type="button" className="checklist-template-action is-danger" aria-label={`删除模板：${template.title}`} title="删除模板" disabled={Boolean(busyId)} onClick={() => onDelete(template)}><Trash size={13} aria-hidden="true" /></button></>}
            </div>
          </article>)}</div>}
  </section>;
}
export default function ProjectChecklistTemplates({ api, projectId, canManage, archived, isSystemAdmin, onSessionExpired }: {
  api: ProjectsApi; projectId: string; canManage: boolean; archived: boolean; isSystemAdmin: boolean; onSessionExpired: () => void;
}) {
  const [systemTemplates, setSystemTemplates] = useState<ChecklistTemplate[]>([]);
  const [projectTemplates, setProjectTemplates] = useState<ChecklistTemplate[]>([]);
  const [loading, setLoading] = useState(true);
  const [systemError, setSystemError] = useState('');
  const [projectError, setProjectError] = useState('');
  const [reloadKey, setReloadKey] = useState(0);
  const [editor, setEditor] = useState<EditorState | null>(null);
  const [preview, setPreview] = useState<ChecklistTemplate | null>(null);
  const [deleting, setDeleting] = useState<ChecklistTemplate | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [deleteError, setDeleteError] = useState('');
  const [busyId, setBusyId] = useState('');
  const [notice, setNotice] = useState('');
  const [actionError, setActionError] = useState('');

  const reload = useCallback(() => { setNotice(''); setReloadKey(value => value + 1); }, []);
  useEffect(() => {
    let active = true; setLoading(true); setSystemError(''); setProjectError('');
    Promise.allSettled([api.listSystemChecklistTemplates(), api.listProjectChecklistTemplates(projectId)]).then(([systemResult, projectResult]) => {
      if (!active) return;
      const unauthorized = [systemResult, projectResult].some(result => result.status === 'rejected' && result.reason instanceof ApiError && result.reason.status === 401);
      if (unauthorized) { onSessionExpired(); return; }
      if (systemResult.status === 'fulfilled') setSystemTemplates(sortTemplates(systemResult.value)); else setSystemError(templateError(systemResult.reason, '无法加载系统模板。'));
      if (projectResult.status === 'fulfilled') setProjectTemplates(sortTemplates(projectResult.value)); else setProjectError(templateError(projectResult.reason, '无法加载项目模板。'));
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [api, projectId, reloadKey, onSessionExpired]);

  const canManageProject = canManage && !archived;
  const canManageSystem = isSystemAdmin;

  async function copyTemplate(template: ChecklistTemplate) {
    if (busyId) return; setNotice(''); setActionError(''); setBusyId(`copy:${template.id}`);
    try { const copied = await api.copySystemChecklistTemplate(projectId, template.id, template.version); setProjectTemplates(current => sortTemplates([...current.filter(item => item.id !== copied.id), copied])); setNotice(`已将“${template.title}”复制为项目模板“${copied.title}”，可继续编辑。`); }
    catch (failure) { if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; } if (failure instanceof ApiError && (failure.status === 404 || failure.status === 409)) setReloadKey(value => value + 1); setActionError(templateError(failure, '复制模板失败，请重试。')); }
    finally { setBusyId(''); }
  }

  async function confirmDelete() {
    if (!deleting || deleteBusy) return; setDeleteBusy(true); setDeleteError(''); setActionError('');
    try {
      if (deleting.scope === 'system') await api.deleteSystemChecklistTemplate(deleting.id, deleting.version); else await api.deleteProjectChecklistTemplate(projectId, deleting.id, deleting.version);
      if (deleting.scope === 'system') setSystemTemplates(current => current.filter(item => item.id !== deleting.id)); else setProjectTemplates(current => current.filter(item => item.id !== deleting.id));
      setNotice(`模板“${deleting.title}”已删除，已生成的检查清单不受影响。`); setDeleting(null);
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      if (isStaleTemplateFailure(failure)) {
        setDeleting(null);
        setReloadKey(value => value + 1);
        setActionError('模板已被其他管理员修改或删除，列表正在重新加载。请确认最新内容后再操作。');
        return;
      }
      setDeleteError(templateError(failure, '删除模板失败，请重试。'));
    } finally { setDeleteBusy(false); }
  }

  return <section className="panel project-checklist-templates-panel" aria-labelledby="checklist-templates-title">
    <div className="panel-heading"><div><p className="eyebrow">检查清单</p><h4 id="checklist-templates-title">检查清单模板</h4></div>{canManageProject && <button type="button" className="secondary compact checklist-template-new" onClick={() => { setNotice(''); setActionError(''); setEditor({ scope: 'project' }); }}><Plus size={14} aria-hidden="true" />新建项目模板</button>}</div>
    <p className="hint checklist-template-panel-hint">模板是可复用的检查步骤。应用到任务后会生成独立清单，之后修改或删除模板都不会改变已有清单。</p>
    {notice && <p className="notice checklist-template-notice" role="status">{notice}</p>}
    {actionError && <div className="inline-error checklist-template-action-error"><p className="error" role="alert">{actionError}</p><button type="button" className="link-button" onClick={() => setActionError('')}>关闭提示</button></div>}
    <div className="checklist-template-groups">
    <TemplateSection scope="project" templates={projectTemplates} loading={loading} error={projectError} onRetry={reload} canEdit={canManageProject} canCopy={false} busyId={busyId} onPreview={setPreview} onEdit={template => { setActionError(''); setEditor({ scope: 'project', template }); }} onDelete={template => { setDeleteError(''); setDeleting(template); }} onCopy={copyTemplate} />
    <TemplateSection scope="system" templates={systemTemplates} loading={loading} error={systemError} onRetry={reload} canEdit={canManageSystem} canCopy={canManageProject} busyId={busyId} onPreview={setPreview} onEdit={template => { setActionError(''); setEditor({ scope: 'system', template }); }} onDelete={template => { setDeleteError(''); setDeleting(template); }} onCopy={copyTemplate} />
    </div>
    {archived && <p className="hint checklist-template-readonly">项目已归档，不能新建、修改、删除或复制项目模板；已有检查清单仍可查看。</p>}
    {!canManageProject && !archived && <p className="hint checklist-template-readonly">项目模板由项目管理员维护；你可以预览模板，并在有任务编辑权限时将其应用到任务。</p>}
    {editor && <TemplateEditorDialog key={`${editor.scope}:${editor.template?.id ?? 'new'}`} api={api} projectId={projectId} scope={editor.scope} template={editor.template} onSessionExpired={onSessionExpired} onClose={() => setEditor(null)} onSaved={message => { setEditor(null); setNotice(message); setReloadKey(value => value + 1); }} onStale={() => setReloadKey(value => value + 1)} />}
    {preview && <TemplatePreviewDialog template={preview} onClose={() => setPreview(null)} />}
    {deleting && <div className="dialog-backdrop"><div className="confirm-dialog checklist-template-delete" role="dialog" aria-modal="true" aria-labelledby="template-delete-title" onKeyDown={event => { if (event.key === 'Escape' && !deleteBusy) { event.stopPropagation(); setDeleting(null); } }}>
      <p className="eyebrow">{deleting.scope === 'system' ? '系统模板' : '项目模板'}</p><h4 id="template-delete-title">删除模板</h4><p>确定删除模板“{deleting.title}”吗？</p><p className="hint">删除后无法恢复；已经应用到任务的检查清单会保留，模板的修改或删除不会影响它们。删除后也不能再从这份模板生成新清单。</p>
      {deleteError && <p className="error" role="alert">{deleteError}</p>}<div className="dialog-actions"><button type="button" className="secondary" disabled={deleteBusy} onClick={() => setDeleting(null)}>取消</button><button type="button" className="danger-button" disabled={deleteBusy} onClick={() => void confirmDelete()}>{deleteBusy ? '正在删除…' : '确认删除模板'}</button></div>
    </div></div>}
  </section>;
}

export function SystemChecklistTemplates({ api, onSessionExpired, onAccessDenied }: {
  api: ProjectsApi; onSessionExpired: () => void; onAccessDenied?: () => void;
}) {
  const [templates, setTemplates] = useState<ChecklistTemplate[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [reloadKey, setReloadKey] = useState(0);
  const [editor, setEditor] = useState<ChecklistTemplate | null | undefined>(undefined);
  const [preview, setPreview] = useState<ChecklistTemplate | null>(null);
  const [deleting, setDeleting] = useState<ChecklistTemplate | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [deleteError, setDeleteError] = useState('');
  const [notice, setNotice] = useState('');
  const [actionError, setActionError] = useState('');

  const reload = useCallback(() => { setNotice(''); setReloadKey(value => value + 1); }, []);
  useEffect(() => {
    let active = true; setLoading(true); setError('');
    api.listSystemChecklistTemplates().then(items => {
      if (active) setTemplates(sortTemplates(items));
    }).catch(failure => {
      if (!active) return;
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      if (failure instanceof ApiError && failure.status === 403 && onAccessDenied) { onAccessDenied(); return; }
      setError(templateError(failure, '无法加载系统模板。'));
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [api, onSessionExpired, onAccessDenied, reloadKey]);

  async function confirmDelete() {
    if (!deleting || deleteBusy) return;
    setDeleteBusy(true); setDeleteError(''); setActionError('');
    try {
      await api.deleteSystemChecklistTemplate(deleting.id, deleting.version);
      setTemplates(current => current.filter(item => item.id !== deleting.id));
      setNotice(`模板“${deleting.title}”已删除，已生成的检查清单不受影响。`);
      setDeleting(null);
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) { onSessionExpired(); return; }
      if (failure instanceof ApiError && failure.status === 403 && onAccessDenied) { onAccessDenied(); return; }
      if (isStaleTemplateFailure(failure)) {
        setDeleting(null);
        setReloadKey(value => value + 1);
        setActionError('模板已被其他管理员修改或删除，列表正在重新加载。请确认最新内容后再操作。');
        return;
      }
      setDeleteError(templateError(failure, '删除模板失败，请重试。'));
    } finally { setDeleteBusy(false); }
  }

  return <div className="checklist-templates-page">
    <div className="page-heading">
      <h3>检查清单模板</h3>
      <button type="button" className="checklist-template-new" onClick={() => { setNotice(''); setActionError(''); setEditor(null); }}><Plus size={14} aria-hidden="true" />新建系统模板</button>
    </div>
    {notice && <p className="notice checklist-template-notice" role="status">{notice}</p>}
    {actionError && <div className="inline-error checklist-template-action-error"><p className="error" role="alert">{actionError}</p><button type="button" className="link-button" onClick={() => setActionError('')}>关闭提示</button></div>}
    <section className="checklist-template-global-panel">
      <TemplateSection scope="system" templates={templates} loading={loading} error={error} onRetry={reload} canEdit canCopy={false} busyId={deleteBusy ? `delete:${deleting?.id ?? ''}` : ''} onPreview={setPreview} onEdit={template => { setActionError(''); setEditor(template); }} onDelete={template => { setDeleteError(''); setDeleting(template); }} onCopy={() => undefined} />
      <p className="hint checklist-template-readonly">系统模板供全公司使用，修改或删除后不影响已有任务清单。</p>
    </section>
    {editor !== undefined && <TemplateEditorDialog key={editor?.id ?? 'new'} api={api} projectId="" scope="system" template={editor ?? undefined} onSessionExpired={onSessionExpired} onClose={() => setEditor(undefined)} onSaved={message => { setEditor(undefined); setNotice(message); setReloadKey(value => value + 1); }} onStale={() => setReloadKey(value => value + 1)} />}
    {preview && <TemplatePreviewDialog template={preview} onClose={() => setPreview(null)} />}
    {deleting && <div className="dialog-backdrop"><div className="confirm-dialog checklist-template-delete" role="dialog" aria-modal="true" aria-labelledby="template-delete-title" onKeyDown={event => { if (event.key === 'Escape' && !deleteBusy) { event.stopPropagation(); setDeleting(null); } }}>
      <p className="eyebrow">系统模板</p><h4 id="template-delete-title">删除模板</h4><p>确定删除模板“{deleting.title}”吗？</p><p className="hint">删除后无法恢复；已经应用到任务的检查清单会保留，模板的修改或删除不会影响它们。删除后也不能再从这份模板生成新清单。</p>
      {deleteError && <p className="error" role="alert">{deleteError}</p>}<div className="dialog-actions"><button type="button" className="secondary" disabled={deleteBusy} onClick={() => setDeleting(null)}>取消</button><button type="button" className="danger-button" disabled={deleteBusy} onClick={() => void confirmDelete()}>{deleteBusy ? '正在删除…' : '确认删除模板'}</button></div>
    </div></div>}
  </div>;
}
