import React, { useEffect, useRef, useState } from 'react';
import { Project, ProjectsApi, Task, TaskImage, TaskPriority, TasksApi } from './api';
import { failureStatus, taskErrorText } from './taskPresentation';
import { formatImageSize } from './TaskImages';

type Props = {
  projectsApi: ProjectsApi;
  tasksApi: TasksApi;
  file: File;
  onClose: () => void;
  onCreated: (task: Task) => void;
  onSessionExpired: () => void;
};

export default function QuickScreenshotTask({ projectsApi, tasksApi, file, onClose, onCreated, onSessionExpired }: Props) {
  const [projects, setProjects] = useState<Project[]>([]);
  const [projectsLoading, setProjectsLoading] = useState(true);
  const [projectsError, setProjectsError] = useState('');
  const [projectId, setProjectId] = useState('');
  const [title, setTitle] = useState('');
  const [description, setDescription] = useState('');
  const [priority, setPriority] = useState<TaskPriority>('normal');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [previewUrl, setPreviewUrl] = useState('');
  const [uploaded, setUploaded] = useState<{ projectId: string; image: TaskImage } | null>(null);
  const uploadedRef = useRef<{ projectId: string; image: TaskImage } | null>(null);
  uploadedRef.current = uploaded;
  const completedRef = useRef(false);

  useEffect(() => {
    let url = '';
    try {
      if (typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function') {
        url = URL.createObjectURL(file);
        setPreviewUrl(url);
      }
    } catch { /* preview optional */ }
    return () => {
      if (!url) return;
      try { URL.revokeObjectURL(url); } catch { /* ignore */ }
    };
  }, [file]);

  useEffect(() => {
    let active = true;
    setProjectsLoading(true);
    projectsApi.listProjects({ page: 1, pageSize: 100 }).then(result => {
      if (!active) return;
      const available = result.items.filter(project => !project.archived);
      setProjects(available);
      setProjectId(current => current || available[0]?.id || '');
      setProjectsError('');
    }).catch(failure => {
      if (!active) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setProjectsError(taskErrorText(failure, '无法加载可创建任务的项目，请重试。'));
    }).finally(() => { if (active) setProjectsLoading(false); });
    return () => { active = false; };
  }, [projectsApi, onSessionExpired]);

  function discardUploadedDraft() {
    const draft = uploadedRef.current;
    if (!draft || completedRef.current) return;
    uploadedRef.current = null;
    void tasksApi.deleteTaskImage(draft.image.id).catch(() => undefined);
  }

  function changeProject(nextId: string) {
    if (nextId === projectId) return;
    discardUploadedDraft();
    setUploaded(null);
    setProjectId(nextId);
    setError('');
  }

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    setError('');
    const cleanTitle = title.trim();
    const cleanDescription = description.trim();
    if (!projectId) { setError('请选择要创建任务的项目。'); return; }
    if (!cleanTitle) { setError('请输入任务标题。'); return; }
    if ([...cleanTitle].length > 200) { setError('任务标题不能超过 200 个字符。'); return; }
    if ([...cleanDescription].length > 10000) { setError('任务描述不能超过 10000 个字符。'); return; }
    setBusy(true);
    try {
      let image = uploaded && uploaded.projectId === projectId ? uploaded.image : null;
      if (!image) {
        image = await tasksApi.uploadTaskImage(projectId, file);
        const next = { projectId, image };
        uploadedRef.current = next;
        setUploaded(next);
      }
      const created = await tasksApi.createTask(projectId, {
        title: cleanTitle,
        description: cleanDescription,
        priority,
        image_ids: [image.id],
      });
      completedRef.current = true;
      onCreated(created);
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setError(taskErrorText(failure, '创建截图任务失败，请重试。'));
    } finally {
      setBusy(false);
    }
  }

  function close() {
    if (busy) return;
    discardUploadedDraft();
    onClose();
  }

  return <div className="dialog-backdrop"><div className="confirm-dialog project-dialog task-dialog quick-screenshot-dialog" role="dialog" aria-modal="true" aria-labelledby="quick-screenshot-title">
    <p className="eyebrow">截图建任务</p><h4 id="quick-screenshot-title">用截图创建任务</h4>
    <p className="hint">已捕获一张屏幕截图。选择项目并填写标题后即可创建任务。</p>
    <form className="compact-form" onSubmit={submit}>
      <div className="quick-screenshot-attachment">
        <div className="quick-screenshot-preview">{previewUrl ? <img src={previewUrl} alt="待提交的屏幕截图" /> : <span className="image-loading">正在准备截图预览…</span>}</div>
        <div><strong>{file.name || '屏幕截图.png'}</strong><small>{formatImageSize(file.size)} · 提交时上传到所选项目</small></div>
      </div>
      <label>所属项目<select required autoFocus value={projectId} disabled={busy || projectsLoading || projects.length === 0} onChange={event => changeProject(event.target.value)}><option value="">{projectsLoading ? '正在加载项目…' : projects.length === 0 ? '没有可用的未归档项目' : '请选择项目'}</option>{projects.map(project => <option key={project.id} value={project.id}>{project.name}</option>)}</select></label>
      {projectsError && <p className="error" role="alert">{projectsError}</p>}
      {!projectsLoading && !projectsError && projects.length === 0 && <p className="task-form-warning">你还没有可创建任务的未归档项目。请先让系统管理员或项目管理员将你加入项目。</p>}
      <label>任务标题<input required maxLength={200} value={title} disabled={busy} onChange={event => setTitle(event.target.value)} placeholder="用一句话描述截图中的问题" /></label>
      <label>补充说明（可选）<textarea rows={3} maxLength={10000} value={description} disabled={busy} onChange={event => setDescription(event.target.value)} placeholder="补充复现步骤、期望结果或相关链接" /></label>
      <label>优先级<select value={priority} disabled={busy} onChange={event => setPriority(event.target.value as TaskPriority)}><option value="low">低</option><option value="normal">普通</option><option value="high">高</option><option value="urgent">紧急</option></select></label>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={close}>取消</button><button type="submit" disabled={busy || projectsLoading || !projectId}>{busy ? (uploaded ? '正在创建…' : '正在上传截图…') : '创建任务'}</button></div>
    </form>
  </div></div>;
}