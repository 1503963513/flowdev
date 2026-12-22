import type { NotificationItem } from './api';

export type MessageFilter = 'all' | 'review' | 'discussion' | 'transfer';
type MessageDay = { key: string; date: Date; groups: NotificationItem[][] };
export type MessageCopy = {
  actor?: string;
  before: string;
  number?: string;
  taskTitle?: string;
  after?: string;
  context?: string;
};

export function messageType(kind: string): MessageFilter {
  if (/submit|review/i.test(kind)) return 'review';
  if (/comment|discussion|mention/i.test(kind)) return 'discussion';
  if (/transfer/i.test(kind)) return 'transfer';
  return 'all';
}

const groupWindow = 30 * 60_000;

export function groupMessages(items: NotificationItem[], filter: MessageFilter): MessageDay[] {
  const days: MessageDay[] = [];
  let previous: NotificationItem | undefined;
  for (const item of items) {
    if (filter !== 'all' && (!item.accessible || messageType(item.kind) !== filter)) {
      // A hidden message still interrupts a run of consecutive notifications.
      previous = undefined;
      continue;
    }
    const date = new Date(item.created_at);
    const key = date.toDateString();
    let day = days[days.length - 1];
    if (!day || day.key !== key) {
      day = { key, date, groups: [] };
      days.push(day);
      previous = undefined;
    }
    if (previous?.accessible && item.accessible && item.task_id && item.task_id === previous.task_id
      && item.project_id === previous.project_id && item.kind === previous.kind
      && Math.abs(date.getTime() - Date.parse(previous.created_at)) <= groupWindow) {
      day.groups[day.groups.length - 1].push(item);
    } else {
      day.groups.push([item]);
    }
    previous = item;
  }
  return days;
}

export function dayLabel(date: Date, now: Date): string {
  if (Number.isNaN(date.getTime())) return '日期未知';
  if (date.toDateString() === now.toDateString()) return '今天';
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (date.toDateString() === yesterday.toDateString()) return '昨天';
  const year = date.getFullYear() === now.getFullYear() ? '' : `${date.getFullYear()} 年 `;
  return `${year}${date.getMonth() + 1} 月 ${date.getDate()} 日`;
}

export function relativeTime(date: Date, now: Date): string {
  if (Number.isNaN(date.getTime())) return '时间未知';
  const day = dayLabel(date, now);
  const time = date.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false });
  if (day === '昨天') return `昨天 ${time}`;
  if (day !== '今天' || date > now) return time;
  const minutes = Math.floor((now.getTime() - date.getTime()) / 60_000);
  if (minutes === 0) return '刚刚';
  return minutes < 60 ? `${minutes} 分钟前` : `${Math.floor(minutes / 60)} 小时前`;
}

// Notification bodies are the only source for names and task numbers. Keep nonstandard
// and older messages intact instead of guessing names or deriving a number from an ID.
function describe(item: NotificationItem): MessageCopy {
  if (!item.accessible) return { before: '该消息对应的任务当前不可访问', context: '你已失去对应项目的访问权限，消息内容已隐藏；恢复成员权限后可重新查看。' };
  const body = item.body.trim();
  const type = messageType(item.kind);
  const parts = body.match(/^(.+?) (提交了任务|在任务|将任务) ([\w-]+)《(.+)》(.*)$/s);
  if (parts) {
    const [, actor, verb, number, taskTitle, suffix] = parts;
    const subject = { actor, number, taskTitle };
    if (type === 'review' && verb === '提交了任务' && suffix.startsWith('的验收')) {
      return { ...subject, before: '提交了验收 ·', context: suffix.replace(/^的验收[。：:]?/, '').trim() };
    }
    if (type === 'discussion' && verb === '在任务' && suffix.startsWith('中发表了评论')) {
      return { ...subject, before: '在', after: '发表了评论', context: suffix.replace(/^中发表了评论[。：:]?/, '').trim() };
    }
    if (verb === '将任务') {
      const transfer = suffix.match(/^(转派|分派)给\s*(.+?)(?:。([\s\S]*))?$/);
      if (transfer) {
        const [, action, target, extra] = transfer;
        const path = action === '转派' ? `流转：${actor} → ${target}` : '';
        return { ...subject, before: verb, after: `${action}给${target}`, context: [path, extra?.trim()].filter(Boolean).join(' · ') };
      }
    }
  }
  return { before: item.title, context: body !== item.title ? body : undefined };
}

export function messageCopy(items: NotificationItem[]): MessageCopy {
  const first = describe(items[0]);
  if (items.length === 1 || !items[0].accessible) return first;
  const count = items.length;
  const type = messageType(items[0].kind);
  if (first.taskTitle && (type === 'review' || type === 'discussion')) {
    const actor = items.every(item => describe(item).actor === first.actor) ? first.actor : `${first.actor} 等人`;
    return type === 'discussion'
      ? { ...first, actor, after: `发表了 ${count} 条评论` }
      : { ...first, actor, before: `提交了 ${count} 次验收 ·` };
  }
  if (type === 'transfer' && first.taskTitle) {
    return { ...first, actor: undefined, before: '任务', after: `发生了 ${count} 次转派` };
  }
  return { ...first, after: `${first.after ?? ''} · ${count} 条消息` };
}
