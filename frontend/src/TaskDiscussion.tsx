import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Minus } from 'lucide-react';
import { TaskComment, TasksApi } from './api';
import { clipboardImageFiles, TaskImageEditor, TaskImageGallery, type TaskImageDraftState, type TaskImageEditorHandle } from './TaskImages';
import { failureStatus, formatDateTime, taskErrorText } from './taskPresentation';

const pageSize = 20;
const maxCommentLength = 10000;

type Props = {
  api: TasksApi;
  taskId: string;
  projectId: string;
  projectArchived: boolean;
  currentUserId: string;
  refreshToken: number | string;
  onSessionExpired: () => void;
  onChanged?: () => void;
};

const emptyImageState: TaskImageDraftState = { images: [], uploadingCount: 0, failedCount: 0, ready: true };

function authorName(comment: TaskComment): string {
  return comment.author.display_name || comment.author.username || '原成员';
}

function wasEdited(comment: TaskComment): boolean {
  return Boolean(comment.edited_at);
}

function commentLength(value: string): number {
  return [...value].length;
}

function EditCommentForm({ api, taskId, projectId, comment, onCancel, onSaved, onSessionExpired }: {
  api: TasksApi;
  taskId: string;
  projectId: string;
  comment: TaskComment;
  onCancel: () => void;
  onSaved: (updated: TaskComment) => void;
  onSessionExpired: () => void;
}) {
  const [body, setBody] = useState(comment.content);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const initialImages = comment.images;
  const [imageState, setImageState] = useState<TaskImageDraftState>({
    images: initialImages, uploadingCount: 0, failedCount: 0, ready: true,
  });
  const imageEditorRef = useRef<TaskImageEditorHandle>(null);

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (busy) return;
    setError('');
    const cleanBody = body.trim();
    if (commentLength(cleanBody) > maxCommentLength) {
      setError(`评论内容不能超过 ${maxCommentLength} 个字符。`);
      return;
    }
    if (!cleanBody && imageState.images.length === 0) {
      setError('请输入评论内容或添加至少一张图片。');
      return;
    }
    if (!imageState.ready) {
      setError(imageState.uploadingCount > 0 ? '图片还在上传，请等待全部上传成功后再保存。' : '有图片上传失败，请重试或移除后再保存。');
      return;
    }
    setBusy(true);
    try {
      const updated = await api.updateTaskComment(taskId, comment.id, {
        content: cleanBody,
        image_ids: imageState.images.map(image => image.id),
        ...(typeof comment.version === 'number' ? { version: comment.version } : {}),
      });
      onSaved(updated);
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (failureStatus(failure) === 403 || failureStatus(failure) === 404) {
        setError(taskErrorText(failure, '评论不存在，或你已无权编辑该评论。'));
        return;
      }
      setError(taskErrorText(failure, '保存评论失败，请重试。'));
    } finally {
      setBusy(false);
    }
  }

  return <form className="compact-form task-comment-edit-form" onSubmit={submit} onPaste={event => {
    const files = clipboardImageFiles(event.clipboardData);
    if (files.length > 0) { event.preventDefault(); imageEditorRef.current?.addFiles(files); }
  }}>
    <label>编辑评论<textarea autoFocus rows={4} maxLength={maxCommentLength} value={body} disabled={busy} onChange={event => setBody(event.target.value)} placeholder="修改评论内容，也可以继续粘贴或拖入截图。" /></label>
    <TaskImageEditor ref={imageEditorRef} api={api} projectId={projectId} initialImages={initialImages} disabled={busy} scope="comment" onSessionExpired={onSessionExpired} onStateChange={setImageState} />
    {error && <p className="error" role="alert">{error}</p>}
    <div className="dialog-actions">
      <button type="button" className="secondary compact" disabled={busy} onClick={onCancel}>取消编辑</button>
      <button type="submit" className="compact" disabled={busy || !imageState.ready || (!body.trim() && imageState.images.length === 0)}>{busy ? '正在保存…' : imageState.uploadingCount > 0 ? '图片上传中…' : imageState.failedCount > 0 ? '请处理失败图片' : '保存评论'}</button>
    </div>
  </form>;
}

export default function TaskDiscussion({ api, taskId, projectId, projectArchived, currentUserId, refreshToken, onSessionExpired, onChanged }: Props) {
  const [comments, setComments] = useState<TaskComment[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [reloadKey, setReloadKey] = useState(0);
  const [body, setBody] = useState('');
  const [posting, setPosting] = useState(false);
  const [composerError, setComposerError] = useState('');
  const [imageState, setImageState] = useState<TaskImageDraftState>(emptyImageState);
  const [composerKey, setComposerKey] = useState(0);
  const [composerFocused, setComposerFocused] = useState(false);
  const [notice, setNotice] = useState('');
  const [actionError, setActionError] = useState('');
  const [editingId, setEditingId] = useState<string | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [deletingId, setDeletingId] = useState('');
  const imageEditorRef = useRef<TaskImageEditorHandle>(null);
  const generation = useRef(0);

  const reload = useCallback(() => setReloadKey(value => value + 1), []);

  useEffect(() => {
    let active = true;
    const currentGeneration = generation.current + 1;
    generation.current = currentGeneration;
    setLoading(true);
    setLoadingMore(false);
    setLoadError('');
    setComments([]);
    setTotal(0);
    setPage(1);
    api.listTaskComments(taskId, { page: 1, pageSize }).then(result => {
      if (!active || generation.current !== currentGeneration) return;
      setComments(result.items);
      setTotal(result.total);
      setPage(result.page || 1);
    }).catch(failure => {
      if (!active || generation.current !== currentGeneration) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (failureStatus(failure) === 403 || failureStatus(failure) === 404) {
        setLoadError(taskErrorText(failure, '任务不存在，或你已无权查看任务讨论。'));
        return;
      }
      setLoadError(taskErrorText(failure, '无法加载任务讨论，请重试。'));
    }).finally(() => { if (active && generation.current === currentGeneration) setLoading(false); });
    return () => { active = false; };
  }, [api, taskId, refreshToken, reloadKey, onSessionExpired]);

  useEffect(() => {
    if (projectArchived) setEditingId(null);
  }, [projectArchived]);

  useEffect(() => {
    if (editingId && !loading && !comments.some(comment => comment.id === editingId && !comment.deleted)) setEditingId(null);
  }, [comments, editingId, loading]);

  async function loadMore() {
    if (loadingMore) return;
    const currentGeneration = generation.current;
    setLoadingMore(true);
    setLoadError('');
    try {
      const nextPage = page + 1;
      const result = await api.listTaskComments(taskId, { page: nextPage, pageSize });
      if (generation.current !== currentGeneration) return;
      setComments(current => {
        const existing = new Set(current.map(comment => comment.id));
        return [...current, ...result.items.filter(comment => !existing.has(comment.id))];
      });
      setTotal(result.total);
      setPage(result.page || nextPage);
    } catch (failure) {
      if (generation.current !== currentGeneration) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (failureStatus(failure) === 403 || failureStatus(failure) === 404) {
        setLoadError(taskErrorText(failure, '任务不存在，或你已无权查看任务讨论。'));
        return;
      }
      setLoadError(taskErrorText(failure, '无法加载更早的评论，请重试。'));
    } finally {
      if (generation.current === currentGeneration) setLoadingMore(false);
    }
  }

  function commentChanged(message: string) {
    setNotice(message);
    setActionError('');
    setComposerError('');
    reload();
    onChanged?.();
  }

  async function submitComment(event: React.FormEvent) {
    event.preventDefault();
    if (posting) return;
    setComposerError('');
    setNotice('');
    setActionError('');
    const cleanBody = body.trim();
    if (commentLength(cleanBody) > maxCommentLength) {
      setComposerError(`评论内容不能超过 ${maxCommentLength} 个字符。`);
      return;
    }
    if (!cleanBody && imageState.images.length === 0) {
      setComposerError('请输入评论内容或添加至少一张图片。');
      return;
    }
    if (!imageState.ready) {
      setComposerError(imageState.uploadingCount > 0 ? '图片还在上传，请等待全部上传成功后再发布评论。' : '有图片上传失败，请重试或移除后再发布评论。');
      return;
    }
    setPosting(true);
    try {
      await api.createTaskComment(taskId, { content: cleanBody, image_ids: imageState.images.map(image => image.id) });
      setBody('');
      setImageState(emptyImageState);
      setComposerKey(value => value + 1);
      commentChanged('评论已发布。');
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setComposerError(taskErrorText(failure, '发布评论失败，请重试。'));
    } finally {
      setPosting(false);
    }
  }

  async function removeComment(comment: TaskComment) {
    if (deletingId) return;
    setDeletingId(comment.id);
    setActionError('');
    setNotice('');
    try {
      await api.deleteTaskComment(taskId, comment.id);
      setConfirmDeleteId(null);
      if (editingId === comment.id) setEditingId(null);
      commentChanged('评论已删除。');
    } catch (failure) {
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (failureStatus(failure) === 403 || failureStatus(failure) === 404) {
        setActionError(taskErrorText(failure, '评论不存在，或你已无权删除该评论。'));
        return;
      }
      setActionError(taskErrorText(failure, '删除评论失败，请重试。'));
    } finally {
      setDeletingId('');
    }
  }

  function startEdit(comment: TaskComment) {
    setNotice('');
    setActionError('');
    setComposerError('');
    setConfirmDeleteId(null);
    setEditingId(comment.id);
  }

  return <section className="panel task-discussion-panel" aria-labelledby="task-discussion-title">
    <div className="panel-heading">
      <div><p className="eyebrow">讨论</p><h4 id="task-discussion-title">任务讨论 {!loading && !loadError && total > 0 && <span className="count-pill">{total}</span>}</h4></div>
      {loading && comments.length > 0 && <span className="muted small-text">正在同步…</span>}
    </div>
    {notice && <p className="notice" role="status">{notice}</p>}
    {actionError && <p className="error" role="alert">{actionError}</p>}

    {projectArchived ? <p className="notice task-comment-readonly">项目已归档，讨论当前为只读。</p>
      : !editingId && <form className="compact-form task-comment-composer" onSubmit={submitComment} onFocus={() => setComposerFocused(true)} onBlur={event => { if (!(event.relatedTarget instanceof Node) || !event.currentTarget.contains(event.relatedTarget)) setComposerFocused(false); }} onPaste={event => {
        const files = clipboardImageFiles(event.clipboardData);
        if (files.length > 0) { event.preventDefault(); imageEditorRef.current?.addFiles(files); }
      }}>
        <label>发表评论<textarea rows={3} maxLength={maxCommentLength} value={body} disabled={posting} onChange={event => setBody(event.target.value)} placeholder="补充处理思路、复现结果或需要确认的问题。可直接粘贴微信截图或拖拽图片。" /></label>
        <TaskImageEditor key={composerKey} ref={imageEditorRef} api={api} projectId={projectId} disabled={posting} scope="comment" registerScreenshot={composerFocused || Boolean(body.trim()) || imageState.images.length > 0 || !imageState.ready} onSessionExpired={onSessionExpired} onStateChange={setImageState} />
        {composerError && <p className="error" role="alert">{composerError}</p>}
        <div className="task-comment-composer-actions">
          <span className="hint">{commentLength(body)} / {maxCommentLength} 个字符</span>
          <button type="submit" className="compact" disabled={posting || !imageState.ready || (!body.trim() && imageState.images.length === 0)}>{posting ? '正在发布…' : imageState.uploadingCount > 0 ? '图片上传中…' : imageState.failedCount > 0 ? '请处理失败图片' : '发布评论'}</button>
        </div>
      </form>}

    {loading && comments.length === 0 ? <div className="empty compact-empty">正在加载任务讨论…</div>
      : loadError && comments.length === 0 ? <div className="empty compact-empty error-block"><p className="error" role="alert">{loadError}</p><button type="button" className="secondary compact" onClick={reload}>重新加载讨论</button></div>
        : comments.length === 0 ? <div className="empty compact-empty">还没有评论，添加文字或截图开始讨论。</div>
          : <ol className="task-comment-list">{comments.map(comment => {
            const author = authorName(comment);
            const edited = wasEdited(comment);
            const canEdit = !projectArchived && !comment.deleted && (comment.can_edit ?? comment.author.id === currentUserId);
            const canDelete = !projectArchived && !comment.deleted && (comment.can_delete ?? comment.author.id === currentUserId);
            const isEditing = editingId === comment.id && !projectArchived;
            const deleting = deletingId === comment.id;
            if (comment.deleted) {
              const removedBy = comment.deleted_by?.display_name || comment.deleted_by?.username || author;
              return <li className="task-comment is-deleted" key={comment.id} data-comment-id={comment.id}>
                <span className="task-comment-avatar" aria-hidden="true"><Minus size={13} /></span>
                <div className="task-comment-main">
                  <header><strong>{author}</strong>{!comment.author.active && <span className="member-inactive-tag">账号已停用</span>}<time dateTime={comment.created_at}>{formatDateTime(comment.created_at)}</time></header>
                  <p className="task-comment-deleted">该评论已删除。</p>
                  <small className="task-comment-deletion-meta">删除人：{removedBy} · {formatDateTime(comment.deleted_at || comment.updated_at || comment.created_at)}</small>
                </div>
              </li>;
            }
            return <li className={`task-comment${isEditing ? ' is-editing' : ''}`} key={comment.id} data-comment-id={comment.id}>
              <span className="task-comment-avatar" aria-hidden="true">{author.slice(0, 1).toUpperCase() || '?'}</span>
              <div className="task-comment-main">
                <header>
                  <strong>{author}</strong>
                  {comment.author.id === currentUserId && <span className="self-tag">当前账号</span>}
                  {!comment.author.active && <span className="member-inactive-tag">账号已停用</span>}
                  <span className="task-comment-author-handle">@{comment.author.username || 'unknown'}</span>
                  <time dateTime={comment.created_at}>{formatDateTime(comment.created_at)}</time>
                  {edited && <span className="task-comment-edited">已编辑</span>}
                </header>
                {isEditing ? <EditCommentForm key={`edit-${comment.id}-${comment.version ?? 0}`} api={api} taskId={taskId} projectId={projectId} comment={comment} onCancel={() => setEditingId(null)} onSaved={() => { setEditingId(null); commentChanged('评论已更新。'); }} onSessionExpired={onSessionExpired} />
                  : <>
                    {comment.content && <p className="task-comment-body">{comment.content}</p>}
                    {comment.images.length > 0 && <TaskImageGallery api={api} images={comment.images} onSessionExpired={onSessionExpired} title={`${author} 的评论图片`} inline />}
                    {(canEdit || canDelete) && <div className="task-comment-actions">
                      {canEdit && <button type="button" className="link-button" disabled={Boolean(deletingId)} onClick={() => startEdit(comment)}>编辑</button>}
                      {canDelete && confirmDeleteId !== comment.id && <button type="button" className="link-button danger-link" disabled={Boolean(deletingId)} onClick={() => { setConfirmDeleteId(comment.id); setEditingId(null); setActionError(''); }}>删除</button>}
                    </div>}
                    {canDelete && confirmDeleteId === comment.id && <div className="task-comment-delete-confirm" role="group" aria-label="确认删除评论">
                      <span>删除后只保留“已删除”记录，评论文字和图片将不再显示。</span>
                      <button type="button" className="danger-button compact" disabled={deleting} onClick={() => void removeComment(comment)}>{deleting ? '正在删除…' : '确认删除'}</button>
                      <button type="button" className="secondary compact" disabled={deleting} onClick={() => setConfirmDeleteId(null)}>取消</button>
                    </div>}
                  </>}
              </div>
            </li>;
          })}</ol>}

    {loadError && comments.length > 0 && <div className="task-history-error"><p className="error" role="alert">{loadError}</p><button type="button" className="secondary compact" onClick={() => void loadMore()}>重试加载更早评论</button></div>}
    {comments.length < total && !loadingMore && !loadError && comments.length > 0 && <div className="task-history-more"><button type="button" className="secondary compact" onClick={() => void loadMore()}>加载更早的评论</button></div>}
    {loadingMore && <div className="task-history-more"><span className="muted small-text">正在加载更早的评论…</span></div>}
  </section>;
}
