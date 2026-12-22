import React, { useEffect, useRef, useState } from 'react';
import { TaskHistoryEntry, TasksApi } from './api';
import { failureStatus, formatDateTime, taskErrorText } from './taskPresentation';

type HistoryEntry = TaskHistoryEntry;

type HistoryDescription = {
  text: string;
  note?: string;
  noteLabel?: string;
};

const pageSize = 20;

function asRecord(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, unknown>;
}

function textValue(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

function personName(value: unknown, fallback = '原成员'): string {
  const person = asRecord(value);
  return textValue(person.display_name) || textValue(person.username) || fallback;
}

function firstText(...values: unknown[]): string {
  for (const value of values) {
    const text = textValue(value);
    if (text) return text;
  }
  return '';
}

function membershipReasonText(value: string): string {
  switch (value) {
    case 'project_member_removed': return '原负责人被移出项目';
    case 'account_disabled': return '原负责人账号已停用';
    default: return value;
  }
}

function priorityText(value: unknown): string {
  switch (value) {
    case 'low': return '低';
    case 'normal': return '普通';
    case 'high': return '高';
    case 'urgent': return '紧急';
    default: return '普通';
  }
}

function dueText(value: unknown): string {
  return typeof value === 'string' && value ? formatDateTime(value) : '未设置';
}

function labelNames(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap(item => {
    const name = typeof item === 'string' ? item : textValue(asRecord(item).name);
    return name ? [name] : [];
  });
}

function labelListText(names: string[]): string {
  return `“${names.join('、')}”`;
}

function changeSummary(value: unknown): string {
  const changes = asRecord(value);
  const parts: string[] = [];
  if (Object.prototype.hasOwnProperty.call(changes, 'title')) {
    const titleChange = asRecord(changes.title);
    const title = textValue(titleChange.to);
    parts.push(title ? `标题改为“${title.length > 60 ? `${title.slice(0, 60)}…` : title}”` : '修改了标题');
  }
  if (Object.prototype.hasOwnProperty.call(changes, 'description')) {
    parts.push('更新了任务描述');
  }
  if (Object.prototype.hasOwnProperty.call(changes, 'images')) {
    const imageChange = asRecord(changes.images);
    const added = Array.isArray(imageChange.added) ? imageChange.added.length : 0;
    const removed = Array.isArray(imageChange.removed) ? imageChange.removed.length : 0;
    if (added) parts.push(`添加了 ${added} 张图片`);
    if (removed) parts.push(`移除了 ${removed} 张图片`);
    if (!added && !removed) parts.push('更新了任务图片');
  }
  if (Object.prototype.hasOwnProperty.call(changes, 'priority')) {
    const priorityChange = asRecord(changes.priority);
    parts.push(`优先级改为${priorityText(priorityChange.to)}`);
  }
  if (Object.prototype.hasOwnProperty.call(changes, 'due_at')) {
    const dueChange = asRecord(changes.due_at);
    const nextDue = dueChange.to;
    parts.push(nextDue ? `截止时间改为 ${dueText(nextDue)}` : '清除了截止时间');
  }
  if (Object.prototype.hasOwnProperty.call(changes, 'category')) {
    const categoryChange = asRecord(changes.category);
    const from = textValue(categoryChange.from);
    const to = textValue(categoryChange.to);
    if (to) parts.push(`分类改为“${to}”`);
    else if (from) parts.push(`清除了分类“${from}”，任务变为未分类`);
    else parts.push('清除了任务分类');
  }
  if (Object.prototype.hasOwnProperty.call(changes, 'labels')) {
    const labelChange = asRecord(changes.labels);
    const before = labelNames(labelChange.from);
    const after = labelNames(labelChange.to);
    const added = after.filter(name => !before.includes(name));
    const removed = before.filter(name => !after.includes(name));
    if (added.length > 0) parts.push(`添加了标签${labelListText(added)}`);
    if (removed.length > 0) parts.push(`移除了标签${labelListText(removed)}`);
    if (added.length === 0 && removed.length === 0) parts.push('更新了任务标签');
  }
  return parts.length > 0 ? parts.join('；') : '修改了任务信息';
}

export function describeTaskHistory(entry: Pick<TaskHistoryEntry, 'action' | 'details'>): HistoryDescription {
  const details = asRecord(entry.details);
  const note = textValue(details.note);
  switch (entry.action) {
    case 'task.created':
      return { text: '创建了任务' };
    case 'task.updated':
      return { text: `修改了任务：${changeSummary(details.changes)}` };
    case 'task.assigned': {
      const assignee = textValue(details.assignee_display_name) || textValue(details.assignee_username);
      return { text: assignee ? `将任务分派给 ${assignee}` : '分派了任务' };
    }
    case 'task.claimed':
      return { text: '认领了任务' };
    case 'task.started':
      return { text: '开始处理任务' };
    case 'task.submitted': {
      const unfinished = typeof details.unfinished_checklist_items === 'number' ? details.unfinished_checklist_items : 0;
      return { text: unfinished > 0 ? `提交了验收（提交时还有 ${unfinished} 项检查项未完成）` : '提交了验收' };
    }
    case 'checklist.created': {
      const title = firstText(details.title, '未命名清单');
      return { text: `添加了检查清单“${title}”` };
    }
    case 'checklist.reordered':
      return { text: '调整了检查清单顺序' };
    case 'checklist.updated': {
      const titleChange = asRecord(asRecord(details.changes).title);
      const from = textValue(titleChange.from);
      const to = textValue(titleChange.to);
      return { text: from && to ? `将检查清单“${from}”重命名为“${to}”` : '重命名了检查清单' };
    }
    case 'checklist.deleted': {
      const title = firstText(details.title, '未命名清单');
      const itemCount = typeof details.item_count === 'number' ? details.item_count : 0;
      return { text: `删除了检查清单“${title}”${itemCount > 0 ? `及其中的 ${itemCount} 个检查项` : ''}` };
    }
    case 'checklist.item_added': {
      const checklistTitle = firstText(details.checklist_title, '检查清单');
      const title = firstText(details.title, '未命名检查项');
      return { text: `在“${checklistTitle}”中添加了检查项“${title}”` };
    }
    case 'checklist.item_updated': {
      const checklistTitle = firstText(details.checklist_title, '检查清单');
      const originalTitle = firstText(details.title, '检查项');
      const changes = asRecord(details.changes);
      const titleChange = asRecord(changes.title);
      const from = textValue(titleChange.from);
      const to = textValue(titleChange.to);
      const completedChange = asRecord(changes.completed);
      const hasCompletion = Object.prototype.hasOwnProperty.call(completedChange, 'to') && typeof completedChange.to === 'boolean';
      const parts: string[] = [];
      if (from && to) parts.push(`重命名为“${to}”`);
      if (hasCompletion) parts.push(completedChange.to === true ? '标记为完成' : '取消勾选');
      if (parts.length === 0) return { text: `更新了“${checklistTitle}”中的检查项“${originalTitle}”` };
      if (from && to && hasCompletion) return { text: `将检查项“${from}”${parts.join('，并')}` };
      if (from && to) return { text: `将“${checklistTitle}”中的检查项“${from}”${parts[0]}` };
      return { text: `${completedChange.to === true ? '勾选完成' : '取消勾选'}了“${checklistTitle}”中的检查项“${originalTitle}”` };
    }
    case 'checklist.item_deleted': {
      const checklistTitle = firstText(details.checklist_title, '检查清单');
      const title = firstText(details.title, '未命名检查项');
      return { text: `在“${checklistTitle}”中删除了检查项“${title}”` };
    }
    case 'checklist.items_reordered': {
      const checklistTitle = firstText(details.checklist_title, '检查清单');
      return { text: `调整了“${checklistTitle}”中的检查项顺序` };
    }
    case 'task.unassigned':
      return { text: `清除了负责人 ${personName(details.from)}` };
    case 'task.transferred': {
      const from = personName(details.from);
      const to = personName(details.to);
      return { text: `将任务由 ${from} 转派给 ${to}`, noteLabel: '转派说明', note };
    }
    case 'task.accepted':
      return { text: '验收通过了任务', noteLabel: '验收说明', note };
    case 'task.rejected':
      return { text: '退回了任务，要求继续处理', noteLabel: '退回原因', note: textValue(details.reason) };
    case 'task.cancelled':
      return { text: '取消了任务', noteLabel: '取消说明', note };
    case 'task.relation_created':
    case 'task.relation_removed': {
      const other = asRecord(details.related_task);
      const number = firstText(other.number, details.related_task_number, details.target_number, details.task_number);
      const title = firstText(other.title, details.related_task_title, details.target_title, details.task_title);
      const reference = [number, title].filter(Boolean).join(' · ') || '另一项任务';
      const kind = firstText(details.kind, details.role);
      const created = entry.action === 'task.relation_created';
      if (kind === 'related') return { text: `${created ? '关联了任务' : '解除了与任务的关联'} ${reference}` };
      if (kind === 'blocked_by' || kind === 'blocked') return { text: created ? `将当前任务标记为被 ${reference} 阻塞` : `解除了当前任务对 ${reference} 的阻塞依赖` };
      if (kind === 'blocks' || kind === 'blocking') return { text: created ? `将当前任务标记为阻塞 ${reference}` : `解除了当前任务对 ${reference} 的阻塞` };
      return { text: `${created ? '添加了任务关系' : '解除了一条任务关系'}：${reference}` };
    }
    case 'comment.created':
    case 'task.comment_created':
      return { text: '发表了评论' };
    case 'comment.updated':
    case 'task.comment_updated': {
      const changes = asRecord(details.changes);
      const edited: string[] = [];
      if (Object.prototype.hasOwnProperty.call(changes, 'content') || Object.prototype.hasOwnProperty.call(changes, 'body')) edited.push('文字内容');
      if (Object.prototype.hasOwnProperty.call(changes, 'images')) {
        const imageChange = asRecord(changes.images);
        const added = typeof imageChange.added === 'number' ? imageChange.added : Array.isArray(imageChange.added) ? imageChange.added.length : 0;
        const removed = typeof imageChange.removed === 'number' ? imageChange.removed : Array.isArray(imageChange.removed) ? imageChange.removed.length : 0;
        if (added) edited.push(`添加了 ${added} 张图片`);
        if (removed) edited.push(`移除了 ${removed} 张图片`);
        if (!added && !removed) edited.push('图片');
      }
      return { text: edited.length > 0 ? `修改了评论：${edited.join('；')}` : '修改了评论' };
    }
    case 'comment.deleted':
    case 'task.comment_deleted':
      return { text: '删除了评论' };
    case 'task.member_removed': {
      const removed = firstText(
        details.removed_display_name,
        details.removed_username,
        details.removed_user_name,
        details.previous_assignee_display_name,
        details.previous_assignee_username,
        personName(details.removed_user, ''),
        personName(details.removed, ''),
      ) || '原负责人';
      const nextAssignee = firstText(
        details.new_assignee_display_name,
        details.new_assignee_username,
        details.new_assignee_name,
        details.assignee_display_name,
        details.assignee_username,
        personName(details.new_assignee, ''),
        personName(details.assignee, ''),
      ) || '其他有效成员';
      const fromStatus = textValue(details.from_status);
      const toStatus = textValue(details.to_status);
      let action: string;
      if (fromStatus === 'pending_acceptance' || toStatus === 'pending_acceptance') {
        const handoff = nextAssignee === '其他有效成员' ? '已交给其他有效成员' : `已交给 ${nextAssignee}`;
        action = `待验收任务${handoff}，并保持待验收`;
      } else if (toStatus === 'pending') {
        action = fromStatus === 'in_progress'
          ? '处理中的任务已设为未分派并回到待处理'
          : '任务已设为未分派并回到待处理';
      } else {
        action = '任务已自动重新安排';
      }
      return {
        text: `${removed}离开项目后，${action}`,
        noteLabel: '处理原因',
        note: membershipReasonText(textValue(details.reason)),
      };
    }
    case 'task.reopened': {
      let description = '重新打开了任务';
      if (details.assignee_cleared === true) description += '，原负责人已不在项目中，任务回到未分派';
      const dueChange = asRecord(details.due_at);
      if (Object.prototype.hasOwnProperty.call(dueChange, 'to') && dueChange.to !== dueChange.from) {
        description += dueChange.to ? `，截止时间调整为 ${dueText(dueChange.to)}` : '，并清除了截止时间';
      }
      return { text: description, noteLabel: '重开说明', note };
    }
    default:
      return { text: '更新了任务' };
  }
}

type Props = {
  api: TasksApi;
  taskId: string;
  refreshToken: number | string;
  onSessionExpired: () => void;
};

export default function TaskHistory({ api, taskId, refreshToken, onSessionExpired }: Props) {
  const [items, setItems] = useState<HistoryEntry[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState('');
  const [reloadKey, setReloadKey] = useState(0);
  const generation = useRef(0);

  useEffect(() => {
    let active = true;
    const currentGeneration = generation.current + 1;
    generation.current = currentGeneration;
    setLoading(true);
    setLoadingMore(false);
    setError('');
    setItems([]);
    setTotal(0);
    setPage(1);
    api.listTaskHistory(taskId, { page: 1, pageSize }).then(result => {
      if (!active || generation.current !== currentGeneration) return;
      setItems(result.items);
      setTotal(result.total);
      setPage(result.page || 1);
    }).catch(failure => {
      if (!active || generation.current !== currentGeneration) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (failureStatus(failure) === 403 || failureStatus(failure) === 404) {
        setError(taskErrorText(failure, '任务不存在，或你已无权查看任务历史。'));
        return;
      }
      setError(taskErrorText(failure, '无法加载任务历史，请重试。'));
    }).finally(() => { if (active && generation.current === currentGeneration) setLoading(false); });
    return () => { active = false; };
  }, [api, taskId, refreshToken, reloadKey, onSessionExpired]);

  async function loadMore() {
    if (loadingMore) return;
    const currentGeneration = generation.current;
    setLoadingMore(true);
    setError('');
    try {
      const nextPage = page + 1;
      const result = await api.listTaskHistory(taskId, { page: nextPage, pageSize });
      if (generation.current !== currentGeneration) return;
      setItems(current => {
        const existing = new Set(current.map(item => item.id));
        return [...current, ...result.items.filter(item => !existing.has(item.id))];
      });
      setTotal(result.total);
      setPage(result.page || nextPage);
    } catch (failure) {
      if (generation.current !== currentGeneration) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      if (failureStatus(failure) === 403 || failureStatus(failure) === 404) {
        setError(taskErrorText(failure, '任务不存在，或你已无权查看任务历史。'));
        return;
      }
      setError(taskErrorText(failure, '无法加载更早的记录，请重试。'));
    } finally {
      if (generation.current === currentGeneration) setLoadingMore(false);
    }
  }

  return <section className="panel task-history-panel" aria-labelledby="task-history-title">
    <div className="panel-heading">
      <div><p className="eyebrow">处理记录</p><h4 id="task-history-title">任务历史 {!loading && !error && total > 0 && <span className="count-pill">{total}</span>}</h4></div>
      {loading && items.length > 0 && <span className="muted small-text">正在同步…</span>}
    </div>
    {loading && items.length === 0 ? <div className="empty compact-empty">正在加载任务历史…</div>
      : error && items.length === 0 ? <div className="empty compact-empty error-block"><p className="error" role="alert">{error}</p><button type="button" className="secondary compact" onClick={() => setReloadKey(value => value + 1)}>重新加载历史</button></div>
        : items.length === 0 ? <div className="empty compact-empty">暂无任务历史记录。</div>
          : <>
            <ol className="task-history-list">{items.map(entry => {
              const description = describeTaskHistory(entry);
              const actor = entry.actor_name || entry.actor_username || '成员';
              return <li key={entry.id}>
                <span className="task-history-dot" aria-hidden="true" />
                <div className="task-history-content">
                  <p><strong>{actor}</strong> {description.text}</p>
                  {description.note && <p className="task-history-note"><span>{description.noteLabel || '说明'}：</span>{description.note}</p>}
                  <time dateTime={entry.created_at}>{formatDateTime(entry.created_at)}</time>
                </div>
              </li>;
            })}</ol>
            {error && <div className="task-history-error"><p className="error" role="alert">{error}</p><button type="button" className="secondary compact" onClick={() => void loadMore()}>重试加载更早记录</button></div>}
            {items.length < total && !loadingMore && !error && <div className="task-history-more"><button type="button" className="secondary compact" onClick={() => void loadMore()}>加载更早的记录</button></div>}
            {loadingMore && <div className="task-history-more"><span className="muted small-text">正在加载更早的记录…</span></div>}
          </>}
  </section>;
}
