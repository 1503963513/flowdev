import React, { forwardRef, useCallback, useEffect, useImperativeHandle, useMemo, useRef, useState } from 'react';
import { invoke, isTauri } from '@tauri-apps/api/core';
import { ImagePolicy, TaskImage, TasksApi } from './api';
import { failureStatus, formatDateTime, taskErrorText } from './taskPresentation';
import { ChevronLeft, ChevronRight, X } from 'lucide-react';
import { registerScreenshotTarget } from './screenshotShortcut';
import ImageAnnotationEditor from './ImageAnnotationEditor';
import './task-images.css';

export const DEFAULT_IMAGE_POLICY: ImagePolicy = {
  max_bytes: 20 * 1024 * 1024,
  max_per_upload: 10,
  max_per_task: 50,
  max_per_comment: 10,
  allowed_types: ['image/png', 'image/jpeg', 'image/gif', 'image/webp'],
};

const EXTENSION_MIMES: Record<string, string> = {
  png: 'image/png',
  jpg: 'image/jpeg',
  jpeg: 'image/jpeg',
  gif: 'image/gif',
  webp: 'image/webp',
};

export type TaskImageDraftState = {
  images: TaskImage[];
  uploadingCount: number;
  failedCount: number;
  ready: boolean;
};

export type TaskImageEditorHandle = {
  addFiles: (files: File[]) => void;
};

type DraftItem = {
  key: string;
  name: string;
  size: number;
  file?: File;
  previewUrl: string;
  image?: TaskImage;
  existing: boolean;
  status: 'pending' | 'uploading' | 'uploaded' | 'failed';
  error?: string;
};

export function formatImageSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes < 10 * 1024 ? 1 : 0)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function imageExtension(name: string): string {
  const index = name.lastIndexOf('.');
  if (index < 0 || index === name.length - 1) return '';
  return name.slice(index + 1).toLowerCase();
}

function normalizedImageMime(file: File): string {
  const declared = (file.type || '').toLowerCase().trim();
  if (declared === 'image/jpg') return 'image/jpeg';
  if (declared) return declared;
  return EXTENSION_MIMES[imageExtension(file.name)] ?? '';
}

function fileFingerprint(file: File): string {
  return `${file.name}:${file.size}:${file.lastModified}`;
}

function newKey(): string {
  try {
    if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') return crypto.randomUUID();
  } catch { /* fall back below */ }
  return `img-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
}

function createLocalPreview(file: File): string {
  try {
    if (typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function') return URL.createObjectURL(file);
  } catch { /* preview is optional; upload still works */ }
  return '';
}

function revokeLocalPreview(url: string) {
  if (!url) return;
  try { URL.revokeObjectURL(url); } catch { /* ignore */ }
}

export function clipboardImageFiles(data: DataTransfer | null | undefined): File[] {
  if (!data) return [];
  const found: File[] = [];
  const add = (file: File | null) => {
    if (!file) return;
    const mime = normalizedImageMime(file);
    if (mime.startsWith('image/')) found.push(file);
  };
  if (data.items && typeof data.items.length === 'number') {
    for (let index = 0; index < data.items.length; index += 1) {
      const item = data.items[index];
      if (item.kind === 'file') add(item.getAsFile());
    }
  }
  if (data.files && typeof data.files.length === 'number') {
    for (let index = 0; index < data.files.length; index += 1) {
      const file = data.files[index];
      if (!found.includes(file)) add(file);
    }
  }
  return found;
}

function clipboardFileName(file: File): File {
  if (file.name && file.name.trim()) return file;
  const extension = Object.entries(EXTENSION_MIMES).find(([, mime]) => mime === normalizedImageMime(file))?.[0] ?? 'png';
  const now = new Date();
  const pad = (part: number) => String(part).padStart(2, '0');
  const stamp = `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`;
  try {
    return new File([file], `截图-${stamp}.${extension}`, { type: normalizedImageMime(file) || 'image/png', lastModified: Date.now() });
  } catch {
    return file;
  }
}

async function blobToUrl(blob: Blob): Promise<{ url: string; revoke: () => void }> {
  if (typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function') {
    const url = URL.createObjectURL(blob);
    return { url, revoke: () => { try { URL.revokeObjectURL(url); } catch { /* ignore */ } } };
  }
  const dataUrl = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '');
    reader.onerror = () => reject(new Error('图片读取失败'));
    reader.readAsDataURL(blob);
  });
  return { url: dataUrl, revoke: () => undefined };
}

export function AuthenticatedTaskImage({ api, image, alt, className = '', onError }: {
  api: TasksApi;
  image: Pick<TaskImage, 'id' | 'original_name'>;
  alt: string;
  className?: string;
  onError?: (failure: unknown) => void;
}) {
  const [src, setSrc] = useState('');
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false);
  const [retryKey, setRetryKey] = useState(0);
  const onErrorRef = useRef(onError);
  onErrorRef.current = onError;

  useEffect(() => {
    let active = true;
    let revoke: () => void = () => undefined;
    setLoading(true);
    setFailed(false);
    setSrc('');
    api.getTaskImageBlob(image.id).then(async blob => {
      if (!active) return;
      const result = await blobToUrl(blob);
      if (!active) { result.revoke(); return; }
      revoke = result.revoke;
      setSrc(result.url);
      setLoading(false);
    }).catch(failure => {
      if (!active) return;
      setFailed(true);
      setLoading(false);
      onErrorRef.current?.(failure);
    });
    return () => { active = false; revoke(); };
  }, [api, image.id, retryKey]);

  if (src) return <img className={className} src={src} alt={alt} draggable={false} />;
  if (failed) return <span className="image-load-failed" title={`无法加载 ${image.original_name}`}><span>图片加载失败</span><button type="button" className="link-button" aria-label={`重新加载图片：${image.original_name}`} onClick={event => { event.stopPropagation(); setRetryKey(value => value + 1); }}>重试</button></span>;
  if (loading) return <span className="image-loading" aria-label={`正在加载图片：${image.original_name}`}>正在加载…</span>;
  return <span className="image-load-failed">暂无预览</span>;
}

type EditorProps = {
  api: TasksApi;
  projectId: string;
  initialImages?: TaskImage[];
  disabled?: boolean;
  maxImages?: number;
  scope?: 'task' | 'comment';
  registerScreenshot?: boolean;
  onSessionExpired: () => void;
  onStateChange?: (state: TaskImageDraftState) => void;
};

export const TaskImageEditor = forwardRef<TaskImageEditorHandle, EditorProps>(function TaskImageEditor({
  api, projectId, initialImages = [], disabled = false, maxImages, scope = 'task', registerScreenshot = true, onSessionExpired, onStateChange,
}, ref) {
  const [policy, setPolicy] = useState<ImagePolicy>(DEFAULT_IMAGE_POLICY);
  const [items, setItems] = useState<DraftItem[]>(() => initialImages.map(image => ({
    key: `existing-${image.id}`,
    name: image.original_name,
    size: image.size,
    previewUrl: '',
    image,
    existing: true,
    status: 'uploaded' as const,
  })));
  const itemsRef = useRef(items);
  itemsRef.current = items;
  const mountedRef = useRef(true);
  const inputRef = useRef<HTMLInputElement>(null);
  const callbackRef = useRef(onStateChange);
  callbackRef.current = onStateChange;
  const sessionCallbackRef = useRef(onSessionExpired);
  sessionCallbackRef.current = onSessionExpired;
  const [pickerError, setPickerError] = useState('');
  const [dragging, setDragging] = useState(false);
  const [annotation, setAnnotation] = useState<{ key: string; file: File } | null>(null);
  const [annotationLoadingKey, setAnnotationLoadingKey] = useState('');

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      for (const item of itemsRef.current) if (!item.existing) revokeLocalPreview(item.previewUrl);
    };
  }, []);

  useEffect(() => {
    let active = true;
    api.getImagePolicy().then(result => { if (active) setPolicy(result); }).catch(failure => {
      if (active && failureStatus(failure) === 401) sessionCallbackRef.current();
    });
    return () => { active = false; };
  }, [api]);

  const uploadItem = useCallback(async (key: string, file: File) => {
    const target = itemsRef.current.find(item => item.key === key);
    if (!target || (target.status !== 'pending' && target.status !== 'failed')) return;
    itemsRef.current = itemsRef.current.map(item => item.key === key ? { ...item, status: 'uploading', error: undefined } : item);
    setItems(itemsRef.current);
    try {
      const uploaded = await api.uploadTaskImage(projectId, file);
      if (!mountedRef.current || !itemsRef.current.some(item => item.key === key)) {
        void api.deleteTaskImage(uploaded.id).catch(() => undefined);
        return;
      }
      setItems(current => current.map(item => item.key === key ? {
        ...item,
        name: uploaded.original_name || item.name,
        size: typeof uploaded.size === 'number' ? uploaded.size : item.size,
        image: uploaded,
        status: 'uploaded',
        error: undefined,
      } : item));
    } catch (failure) {
      if (!mountedRef.current) return;
      if (failureStatus(failure) === 401) {
        sessionCallbackRef.current();
        return;
      }
      setItems(current => current.map(item => item.key === key ? {
        ...item,
        status: 'failed',
        error: taskErrorText(failure, '图片上传失败，请重试或移除。'),
      } : item));
    }
  }, [api, projectId]);

  const effectiveLimit = Math.max(0, maxImages ?? (scope === 'comment' ? policy.max_per_comment : policy.max_per_task));
  const limitDescription = scope === 'comment' ? '每条评论' : '每个任务';
  const addFiles = useCallback((incoming: File[]): string[] => {
    if (disabled || incoming.length === 0) return [];
    const currentItems = itemsRef.current;
    const messages: string[] = [];
    const known = new Set(currentItems.flatMap(item => item.file ? [fileFingerprint(item.file)] : []));
    let remaining = Math.max(0, effectiveLimit - currentItems.length);
    let selectedInBatch = 0;
    let hitBatchLimit = false;
    let hitTaskLimit = false;
    const nextItems: DraftItem[] = [];
    for (const raw of incoming) {
      if (selectedInBatch >= policy.max_per_upload) { hitBatchLimit = true; continue; }
      const file = clipboardFileName(raw);
      const mime = normalizedImageMime(file);
      if (!policy.allowed_types.includes(mime)) {
        messages.push(`${file.name || '所选文件'} 不是支持的图片格式，仅支持 PNG、JPEG、GIF 或 WebP。`);
        continue;
      }
      if (file.size > policy.max_bytes) {
        messages.push(`${file.name || '所选图片'} 超过单张 ${formatImageSize(policy.max_bytes)} 的大小上限。`);
        continue;
      }
      if (file.size === 0) {
        messages.push(`${file.name || '所选图片'} 是空文件，无法上传。`);
        continue;
      }
      const fingerprint = fileFingerprint(file);
      if (known.has(fingerprint)) {
        messages.push(`已忽略重复图片：${file.name || '图片'}。`);
        continue;
      }
      if (remaining <= 0) { hitTaskLimit = true; continue; }
      known.add(fingerprint);
      remaining -= 1;
      selectedInBatch += 1;
      nextItems.push({
        key: newKey(),
        name: file.name || '截图.png',
        size: file.size,
        file,
        previewUrl: createLocalPreview(file),
        existing: false,
        status: 'pending',
      });
    }
    if (hitBatchLimit) messages.push(`单次最多选择 ${policy.max_per_upload} 张图片，超出部分未添加。`);
    if (hitTaskLimit) messages.push(`${limitDescription}最多 ${effectiveLimit} 张图片，超出部分未添加。`);
    setPickerError(messages.join(' '));
    if (nextItems.length === 0) return [];
    const merged = [...currentItems, ...nextItems];
    itemsRef.current = merged;
    setItems(merged);
    if (scope === 'comment') {
      for (const item of nextItems) if (item.file) void uploadItem(item.key, item.file);
    }
    return nextItems.map(item => item.key);
  }, [disabled, effectiveLimit, limitDescription, policy, scope, uploadItem]);

  useImperativeHandle(ref, () => ({ addFiles }), [addFiles]);

  useEffect(() => {
    if (disabled || !registerScreenshot) return undefined;
    return registerScreenshotTarget(file => {
      const keys = addFiles([file]);
      if (keys.length > 0) void uploadItem(keys[0], file);
    });
  }, [addFiles, disabled, registerScreenshot, uploadItem]);

  const openAnnotation = useCallback(async (item: DraftItem) => {
    if (disabled || annotationLoadingKey) return;
    if (item.file) { setAnnotation({ key: item.key, file: item.file }); return; }
    if (!item.image) return;
    setPickerError('');
    setAnnotationLoadingKey(item.key);
    try {
      const blob = await api.getTaskImageBlob(item.image.id);
      setAnnotation({ key: item.key, file: new File([blob], item.name, { type: blob.type || 'image/png', lastModified: Date.now() }) });
    } catch (failure) {
      if (failureStatus(failure) === 401) sessionCallbackRef.current();
      else setPickerError(taskErrorText(failure, '读取图片失败，请重试。'));
    } finally { setAnnotationLoadingKey(''); }
  }, [api, annotationLoadingKey, disabled]);

  const removeItem = useCallback((item: DraftItem) => {
    if (disabled) return;
    itemsRef.current = itemsRef.current.filter(entry => entry.key !== item.key);
    setItems(itemsRef.current);
    if (!item.existing) revokeLocalPreview(item.previewUrl);
    if (!item.existing && item.image && item.status === 'uploaded') {
      void api.deleteTaskImage(item.image.id).catch(failure => {
        if (mountedRef.current && failureStatus(failure) === 401) sessionCallbackRef.current();
      });
    }
  }, [api, disabled]);

  const state = useMemo<TaskImageDraftState>(() => {
    const images = items.flatMap(item => item.status === 'uploaded' && item.image ? [item.image] : []);
    const uploadingCount = items.filter(item => item.status === 'uploading').length;
    const failedCount = items.filter(item => item.status === 'failed').length;
    return { images, uploadingCount, failedCount, ready: uploadingCount === 0 && failedCount === 0 && !items.some(item => item.status === 'pending') };
  }, [items]);

  useEffect(() => { callbackRef.current?.(state); }, [state]);

  const accept = policy.allowed_types.join(',');
  const atLimit = items.length >= effectiveLimit;

  return <div className={`task-image-editor${dragging ? ' is-dragging' : ''}`}>
    <div className="image-dropzone" onDragEnter={event => { event.preventDefault(); if (!disabled) setDragging(true); }} onDragOver={event => { event.preventDefault(); if (!disabled) setDragging(true); }} onDragLeave={event => { const next = event.relatedTarget; if (!(next instanceof Node) || !event.currentTarget.contains(next)) setDragging(false); }} onDrop={event => { event.preventDefault(); event.stopPropagation(); setDragging(false); if (disabled) return; addFiles(Array.from(event.dataTransfer?.files ?? [])); }}>
      <div className="image-dropzone-copy"><strong>添加截图或图片</strong><span>拖拽图片到此处、直接粘贴截图，或从本地选择</span></div>
      <button type="button" className="secondary compact" disabled={disabled || atLimit} onClick={() => inputRef.current?.click()}>{atLimit ? '已达数量上限' : '选择图片'}</button>
      <input ref={inputRef} type="file" accept={accept} multiple hidden onChange={event => { const files = Array.from(event.target.files ?? []); event.target.value = ''; addFiles(files); }} />
    </div>
    {scope === 'comment' ? <span className="image-policy-compact" tabIndex={0} title={`支持 PNG、JPEG、GIF、WebP；单张最大 ${formatImageSize(policy.max_bytes)}，单次最多 ${policy.max_per_upload} 张，${limitDescription}最多 ${effectiveLimit} 张。图片上传成功后才能提交评论。`}>图片格式与大小说明</span> : <p className="hint image-policy-hint">支持 PNG、JPEG、GIF、WebP；单张最大 {formatImageSize(policy.max_bytes)}，单次最多 {policy.max_per_upload} 张，{limitDescription}最多 {effectiveLimit} 张。图片上传成功后才能提交任务。</p>}
    {pickerError && <p className="error image-picker-error" role="alert">{pickerError}</p>}
    {items.length > 0 && <div className="image-draft-grid" aria-label="已选图片">
      {items.map(item => <figure className={`image-draft-card image-status-${item.status}`} key={item.key}>
        <div className="image-draft-preview">
          {item.previewUrl ? <img src={item.previewUrl} alt={item.name} draggable={false} /> : item.image ? <AuthenticatedTaskImage api={api} image={item.image} alt={item.name} /> : <span className="image-loading">正在准备预览…</span>}
          <button type="button" className="image-remove-button" aria-label={`移除图片：${item.name}`} disabled={disabled} title="移除图片" onClick={() => removeItem(item)}><X size={13} aria-hidden="true" /></button>
          {(item.file && item.status === 'pending' || item.existing && item.status === 'uploaded') && <button type="button" className="image-annotate-button" disabled={disabled || annotationLoadingKey === item.key} onClick={() => void openAnnotation(item)}>{annotationLoadingKey === item.key ? '读取中…' : '标注'}</button>}
          {item.status === 'uploading' && <span className="image-upload-badge">上传中…</span>}
          {item.status === 'failed' && <span className="image-upload-badge is-failed">上传失败</span>}
        </div>
        <figcaption><span title={item.name}>{item.name}</span><small>{formatImageSize(item.size)}{item.existing ? ' · 已保存' : item.status === 'uploaded' ? ' · 已上传' : item.status === 'uploading' ? ' · 正在上传' : item.status === 'pending' ? ' · 待处理' : ' · 待重试'}</small></figcaption>
        {item.status === 'pending' && <button type="button" className="link-button" disabled={disabled} onClick={() => { if (item.file) void uploadItem(item.key, item.file); }}>上传原图</button>}
        {item.status === 'failed' && <div className="image-upload-error"><span role="status">{item.error || '上传失败，请重试或移除。'}</span><button type="button" className="link-button" aria-label={`重试上传：${item.name}`} disabled={disabled} onClick={() => { if (item.file) void uploadItem(item.key, item.file); }}>重试</button></div>}
      </figure>)}
    </div>}
    {annotation && <ImageAnnotationEditor file={annotation.file} onCancel={() => setAnnotation(null)} onSave={(annotated, includeOriginal) => {
      const source = itemsRef.current.find(item => item.key === annotation.key);
      if (!source) { setAnnotation(null); return; }
      if (annotated.size === 0 || annotated.size > policy.max_bytes) { setPickerError(`标注图为空或超过大小上限 ${formatImageSize(policy.max_bytes)}，请重试。`); setAnnotation(null); return; }
      const needsAdditionalSlot = source.existing || includeOriginal;
      if (needsAdditionalSlot && itemsRef.current.length >= effectiveLimit) {
        setPickerError(source.existing
          ? `图片数量已达上限 ${effectiveLimit}，请移除其他图片后再保存标注副本。`
          : `图片数量已达上限 ${effectiveLimit}，请取消同时上传原图或移除其他图片。`);
        setAnnotation(null);
        return;
      }
      setPickerError('');
      const next: DraftItem = { key: newKey(), name: annotated.name, size: annotated.size, file: annotated, previewUrl: createLocalPreview(annotated), existing: false, status: 'pending' };
      const preserveSource = source.existing || includeOriginal;
      const merged = preserveSource ? [...itemsRef.current, next] : itemsRef.current.map(item => item.key === source.key ? next : item);
      if (!preserveSource) revokeLocalPreview(source.previewUrl);
      itemsRef.current = merged; setItems(merged); setAnnotation(null);
      if (!source.existing && includeOriginal && source.file) void uploadItem(source.key, source.file);
      void uploadItem(next.key, annotated);
    }} allowIncludeOriginal={!annotation || !itemsRef.current.find(item => item.key === annotation.key)?.existing} includeOriginalHint="原图仍会保留并对有权成员可见；本次仅新增标注副本。" />}
  </div>;
});

async function downloadBlob(blob: Blob, filename: string) {
  if (isTauri()) {
    const buffer = await blob.arrayBuffer();
    const bytes = new Uint8Array(buffer);
    let binary = '';
    const chunk = 0x8000;
    for (let index = 0; index < bytes.length; index += chunk) {
      binary += String.fromCharCode(...bytes.subarray(index, Math.min(index + chunk, bytes.length)));
    }
    await invoke<string>('save_image_download', { filename, data: btoa(binary) });
    return;
  }
  if (typeof URL === 'undefined' || typeof URL.createObjectURL !== 'function') throw new Error('当前环境无法下载图片');
  const url = URL.createObjectURL(blob);
  try {
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = filename || 'image';
    anchor.style.display = 'none';
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
  } finally {
    window.setTimeout(() => revokeLocalPreview(url), 1000);
  }
}

export function TaskImageGallery({ api, images, onSessionExpired, eyebrow = '问题截图', title = '任务图片', inline = false }: {
  api: TasksApi;
  images: TaskImage[];
  onSessionExpired: () => void;
  eyebrow?: string;
  title?: string;
  inline?: boolean;
}) {
  const [activeIndex, setActiveIndex] = useState<number | null>(null);
  const [downloadingId, setDownloadingId] = useState('');
  const [actionError, setActionError] = useState('');
  const [notice, setNotice] = useState('');
  const activeImage = activeIndex !== null ? images[activeIndex] : undefined;

  useEffect(() => {
    if (activeIndex === null) return;
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === 'Escape') setActiveIndex(null);
      else if (event.key === 'ArrowLeft' && images.length > 1) setActiveIndex(index => index === null ? index : (index - 1 + images.length) % images.length);
      else if (event.key === 'ArrowRight' && images.length > 1) setActiveIndex(index => index === null ? index : (index + 1) % images.length);
    }
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [activeIndex, images.length]);

  useEffect(() => {
    if (activeIndex !== null && !images[activeIndex]) setActiveIndex(null);
  }, [activeIndex, images]);

  async function download(image: TaskImage) {
    if (downloadingId) return;
    setDownloadingId(image.id);
    setActionError('');
    setNotice('');
    try {
      const blob = await api.getTaskImageBlob(image.id, true);
      await downloadBlob(blob, image.original_name);
      setNotice(isTauri() ? `图片已保存到下载目录。` : `已开始下载 ${image.original_name}。`);
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setActionError(taskErrorText(failure, '下载原图失败，请重试。'));
    } finally {
      setDownloadingId('');
    }
  }

  if (images.length === 0) return null;

  return <section className={inline ? 'comment-image-gallery' : 'panel task-image-gallery-panel'} aria-label={inline ? title : undefined} {...(inline ? {} : { 'aria-labelledby': 'task-images-title' })}>
    {!inline && <div className="panel-heading"><div><p className="eyebrow">{eyebrow}</p><h4 id="task-images-title">{title} <span className="count-pill">{images.length}</span></h4></div></div>}
    {notice && <p className="notice" role="status">{notice}</p>}
    {actionError && <p className="error" role="alert">{actionError}</p>}
    <div className={`task-image-grid${inline ? ' is-inline' : ''}`}>
      {images.map((image, index) => <article className="task-image-card" key={image.id}>
        <button type="button" className="task-image-thumb" aria-label={`预览图片：${image.original_name}`} onClick={() => { setActionError(''); setNotice(''); setActiveIndex(index); }}>
          <AuthenticatedTaskImage api={api} image={image} alt={image.original_name} onError={failure => { if (failureStatus(failure) === 401) onSessionExpired(); }} />
        </button>
        <div className="task-image-caption"><span title={image.original_name}>{image.original_name}</span><small>{formatImageSize(image.size)}{image.created_at ? ` · ${formatDateTime(image.created_at)}` : ''}</small></div>
        <div className="task-image-actions"><button type="button" className="link-button" aria-label={`下载原图：${image.original_name}`} disabled={downloadingId === image.id} onClick={() => void download(image)}>{downloadingId === image.id ? '正在下载…' : '下载原图'}</button></div>
      </article>)}
    </div>
    {activeImage && <div className="dialog-backdrop image-lightbox" role="dialog" aria-modal="true" aria-label={`图片预览：${activeImage.original_name}`}>
      <div className="image-lightbox-shell">
        <div className="image-lightbox-header"><div><strong>{activeImage.original_name}</strong><small>{formatImageSize(activeImage.size)} · {activeIndex! + 1} / {images.length}</small></div><button type="button" className="secondary compact" aria-label="关闭图片预览" onClick={() => setActiveIndex(null)}>关闭</button></div>
        <div className="image-lightbox-stage">
          {images.length > 1 && <button type="button" className="secondary image-lightbox-nav" aria-label="上一张图片" onClick={() => setActiveIndex(index => index === null ? index : (index - 1 + images.length) % images.length)}><ChevronLeft size={14} aria-hidden="true" />上一张</button>}
          <div className="image-lightbox-image"><AuthenticatedTaskImage api={api} image={activeImage} alt={activeImage.original_name} onError={failure => { if (failureStatus(failure) === 401) onSessionExpired(); }} /></div>
          {images.length > 1 && <button type="button" className="secondary image-lightbox-nav" aria-label="下一张图片" onClick={() => setActiveIndex(index => index === null ? index : (index + 1) % images.length)}>下一张<ChevronRight size={14} aria-hidden="true" /></button>}
        </div>
        <div className="image-lightbox-footer"><span>按 Esc 关闭，方向键切换图片</span><button type="button" disabled={downloadingId === activeImage.id} onClick={() => void download(activeImage)}>{downloadingId === activeImage.id ? '正在下载…' : '下载原图'}</button></div>
      </div>
    </div>}
  </section>;
}
