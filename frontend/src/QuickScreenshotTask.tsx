import React, { useEffect, useRef, useState } from 'react';
import { Project, ProjectsApi, Task, TaskImage, TaskPriority, TasksApi } from './api';
import { failureStatus, taskErrorText } from './taskPresentation';
import { DEFAULT_IMAGE_POLICY, formatImageSize } from './TaskImages';
import TaskLabelField from './TaskLabelField';
import ImageAnnotationEditor from './ImageAnnotationEditor';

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
  const [labelIds, setLabelIds] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [previewUrl, setPreviewUrl] = useState('');
  const [files, setFiles] = useState<File[]>([file]);
  const [annotating, setAnnotating] = useState(false);
  const [failedIndex, setFailedIndex] = useState<number | null>(null);
  const [imagePolicy, setImagePolicy] = useState(DEFAULT_IMAGE_POLICY);
  const [uploaded, setUploaded] = useState<{ projectId: string; index: number; image: TaskImage }[]>([]);
  const uploadedRef = useRef<{ projectId: string; index: number; image: TaskImage }[]>([]);
  uploadedRef.current = uploaded;
  const completedRef = useRef(false);

  useEffect(() => {
    let url = '';
    try {
      if (typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function') {
        url = URL.createObjectURL(files[files.length - 1]);
        setPreviewUrl(url);
      }
    } catch { /* preview optional */ }
    return () => {
      if (!url) return;
      try { URL.revokeObjectURL(url); } catch { /* ignore */ }
    };
  }, [files]);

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

  useEffect(() => {
    let active = true;
    tasksApi.getImagePolicy().then(policy => { if (active) setImagePolicy(policy); }).catch(failure => { if (active && failureStatus(failure) === 401) onSessionExpired(); });
    return () => { active = false; };
  }, [tasksApi, onSessionExpired]);

  function discardUploadedDraft() {
    const draft = uploadedRef.current;
    if (completedRef.current) return;
    uploadedRef.current = [];
    for (const item of draft) void tasksApi.deleteTaskImage(item.image.id).catch(() => undefined);
  }

  function changeProject(nextId: string) {
    if (nextId === projectId) return;
    discardUploadedDraft();
    setUploaded([]);
    setFailedIndex(null);
    setProjectId(nextId);
    setLabelIds([]);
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
      const drafts = [...uploadedRef.current];
      for (let index = 0; index < files.length; index += 1) {
        if (drafts.some(entry => entry.projectId === projectId && entry.index === index)) continue;
        let image: TaskImage;
        try { image = await tasksApi.uploadTaskImage(projectId, files[index]); setFailedIndex(null); }
        catch (failure) { setFailedIndex(index); throw failure; }
        drafts.push({ projectId, index, image });
        uploadedRef.current = [...drafts]; setUploaded([...drafts]);
      }
      const input: Parameters<TasksApi['createTask']>[1] = {
        title: cleanTitle,
        description: cleanDescription,
        priority,
        image_ids: drafts.filter(entry => entry.projectId === projectId).sort((a, b) => a.index - b.index).map(entry => entry.image.id),
      };
      if (labelIds.length > 0) input.label_ids = labelIds;
      const created = await tasksApi.createTask(projectId, input);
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
        <div><strong>{files[files.length - 1].name || '屏幕截图.png'}</strong><small>{formatImageSize(files[files.length - 1].size)} · 提交时上传到所选项目</small></div>
      </div>
      <button type="button" className="secondary compact" disabled={busy} onClick={() => setAnnotating(true)}>标注截图</button>
      <div className="hint">{files.map((item, index) => <p key={`${item.name}-${index}`}>{item.name} · {uploaded.some(entry => entry.projectId === projectId && entry.index === index) ? '已上传' : failedIndex === index ? '上传失败，再次创建时重试' : '待上传'}</p>)}</div>
      <label>所属项目<select required autoFocus value={projectId} disabled={busy || projectsLoading || projects.length === 0} onChange={event => changeProject(event.target.value)}><option value="">{projectsLoading ? '正在加载项目…' : projects.length === 0 ? '没有可用的未归档项目' : '请选择项目'}</option>{projects.map(project => <option key={project.id} value={project.id}>{project.name}</option>)}</select></label>
      {projectsError && <p className="error" role="alert">{projectsError}</p>}
      {!projectsLoading && !projectsError && projects.length === 0 && <p className="task-form-warning">你还没有可创建任务的未归档项目。请先让系统管理员或项目管理员将你加入项目。</p>}
      <label>任务标题<input required maxLength={200} value={title} disabled={busy} onChange={event => setTitle(event.target.value)} placeholder="用一句话描述截图中的问题" /></label>
      <label>补充说明（可选）<textarea rows={3} maxLength={10000} value={description} disabled={busy} onChange={event => setDescription(event.target.value)} placeholder="补充复现步骤、期望结果或相关链接" /></label>
      <label>优先级<select value={priority} disabled={busy} onChange={event => setPriority(event.target.value as TaskPriority)}><option value="low">低</option><option value="normal">普通</option><option value="high">高</option><option value="urgent">紧急</option></select></label>
      {projectId && <TaskLabelField api={tasksApi} projectId={projectId} value={labelIds} disabled={busy} onChange={setLabelIds} onSessionExpired={onSessionExpired} />}
      {error && <p className="error" role="alert">{error}</p>}
      <div className="dialog-actions"><button type="button" className="secondary" disabled={busy} onClick={close}>取消</button><button type="submit" disabled={busy || projectsLoading || !projectId}>{busy ? '正在上传并创建…' : '创建任务'}</button></div>
    </form>
    {annotating && <ImageAnnotationEditor file={file} onCancel={() => setAnnotating(false)} onSave={(annotated, includeOriginal) => {
      if (!annotated.size || annotated.size > imagePolicy.max_bytes || (includeOriginal && imagePolicy.max_per_task < 2)) { setAnnotating(false); setError('\u6807\u6ce8\u56fe\u8d85\u8fc7\u56fe\u7247\u5927\u5c0f\u6216\u6570\u91cf\u4e0a\u9650\uff0c\u8bf7\u8c03\u6574\u540e\u91cd\u8bd5\u3002'); return; }
      discardUploadedDraft(); setUploaded([]); setFailedIndex(null); setFiles(includeOriginal ? [file, annotated] : [annotated]); setAnnotating(false); setError('');
    }} />}
  </div></div>;
}