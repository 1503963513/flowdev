import React, { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { CheckCheck, ChevronUp, ExternalLink, Inbox, MailOpen, RefreshCw, Settings2, X, Archive, ArchiveRestore, ArrowLeftRight, Ban, Bell, BellRing, ChevronDown, CircleCheck, CircleCheckBig, CircleX, Clock3, HardDrive, Info, LoaderCircle, MessageCircleMore, Plus, RotateCcw, Send, TriangleAlert, Undo2, UserMinus, type LucideIcon } from 'lucide-react';
import type { NotificationItem } from './api';
import type { NotificationRuntime } from './useNotificationRuntime';
import { formatDateTime } from './taskPresentation';
import { dayLabel, groupMessages, messageCopy, messageType, relativeTime, type MessageCopy, type MessageFilter } from './messagePresentation';
import './message-center.css';

type Props = {
  runtime: NotificationRuntime;
};

type KindMeta = { label: string; icon: LucideIcon; tone: string };

export function notificationKindMeta(kind: string): KindMeta {
  const value = kind.toLowerCase();
  if (value === 'task.overdue_summary') return { label: '恢复后超期汇总', icon: TriangleAlert, tone: 'danger' };
  if (value.includes('overdue') || value.includes('expired')) return { label: '超期提醒', icon: TriangleAlert, tone: 'danger' };
  if (value === 'task.due_changed') return { label: '截止变更', icon: Clock3, tone: 'info' };
  if (value === 'task.due_soon') return { label: '临近截止', icon: Clock3, tone: 'warning' };
  if (value === 'task.due' || value.includes('deadline')) return { label: '到期提醒', icon: Clock3, tone: 'danger' };
  if (value.includes('due')) return { label: '截止提醒', icon: Clock3, tone: 'warning' };
  if (value === 'task.member_removed') return { label: '成员离开后的任务处理', icon: UserMinus, tone: 'warning' };
  if (value === 'task.unassigned') return { label: '负责人已清除', icon: UserMinus, tone: 'warning' };
  if (value.includes('transfer')) return { label: '任务转派', icon: ArrowLeftRight, tone: 'info' };
  if (value.includes('claim')) return { label: '任务认领', icon: CircleCheck, tone: 'info' };
  if (value.includes('reject') || value.includes('return')) return { label: '任务退回', icon: Undo2, tone: 'warning' };
  if (value.includes('accept') || value.includes('approved')) return { label: '验收通过', icon: CircleCheckBig, tone: 'success' };
  if (value.includes('submit') || value.includes('review')) return { label: '提交验收', icon: Send, tone: 'info' };
  if (value.includes('cancel')) return { label: '任务取消', icon: CircleX, tone: 'muted' };
  if (value.includes('reopen')) return { label: '任务重开', icon: RotateCcw, tone: 'info' };
  if (value.includes('comment') || value.includes('discussion') || value.includes('mention')) return { label: '任务讨论', icon: MessageCircleMore, tone: 'info' };
  if (value.includes('assign') || value.includes('dispatch')) return { label: '新任务', icon: Plus, tone: 'primary' };
  if (value.includes('archive') && !value.includes('unarchive')) return { label: '项目归档', icon: Archive, tone: 'muted' };
  if (value.includes('restore') || value.includes('unarchive')) return { label: '项目恢复', icon: ArchiveRestore, tone: 'info' };
  if (value.includes('backup')) return { label: '备份告警', icon: TriangleAlert, tone: 'danger' };
  if (value.includes('disk') || value.includes('space') || value.includes('storage')) return { label: '存储告警', icon: HardDrive, tone: 'danger' };
  if (value.includes('restricted')) return { label: '受限消息', icon: Ban, tone: 'muted' };
  if (value.includes('system')) return { label: '系统消息', icon: Info, tone: 'muted' };
  return { label: '任务通知', icon: Bell, tone: 'primary' };
}

function permissionText(permission: NotificationRuntime['desktopPermission']): string {
  switch (permission) {
    case 'granted': return '系统通知已授权，新消息会在此设备弹出桌面通知。';
    case 'denied': return '系统已拒绝通知权限，请在 Windows 或 macOS 系统设置中允许 FlowDev 发送通知。';
    case 'unavailable': return '桌面通知仅在 Windows 或 macOS 桌面客户端中可用，消息仍会保留在列表中。';
    default: return '尚未获得系统通知权限，授权后才能在此设备弹出桌面通知。';
  }
}

function DeviceSettings({ runtime, onClose }: Props & { onClose: () => void }) {
  const desktopSupported = runtime.desktopPermission !== 'unavailable';
  const dialog = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const element = dialog.current!;
    element.showModal();
    return () => element.close();
  }, []);
  return <dialog ref={dialog} className="inbox-settings" aria-labelledby="message-device-title" onCancel={onClose}
    onClick={event => { if (event.target === event.currentTarget) onClose(); }}>
    <section className="inbox-settings-body">
      <div className="message-device-copy">
        <div>
          <button type="button" className="inbox-icon inbox-close" aria-label="关闭" onClick={onClose}><X size={16} /></button>
          <h4 id="message-device-title">桌面通知设置与测试</h4>
        </div>
        <label className="checkbox message-device-toggle">
          <input type="checkbox" checked={runtime.desktopEnabled} disabled={!desktopSupported} onChange={event => runtime.setDesktopEnabled(event.target.checked)} />
          <span>在此设备上弹出桌面通知</span>
        </label>
        <p className={`hint message-permission-text${runtime.desktopPermission === 'denied' ? ' is-denied' : ''}`}>{permissionText(runtime.desktopPermission)}</p>
        <p className="hint message-device-hint">此开关只影响当前设备；其他设备可以独立设置。关闭后仍会接收并保留消息。</p>
        {desktopSupported && <div className="message-permission-action">
          {runtime.desktopEnabled && runtime.desktopPermission === 'prompt' && <button type="button" className="secondary compact" onClick={() => { void runtime.requestDesktopPermission(); }}>授权系统通知</button>}
          <button type="button" className="secondary compact message-test-button" disabled={runtime.testingNotification} onClick={() => { void runtime.testDesktopNotification(); }}>
            {runtime.testingNotification ? <LoaderCircle className="spin" size={14} aria-hidden="true" /> : <BellRing size={14} aria-hidden="true" />}
            {runtime.testingNotification ? '正在发送…' : '发送测试通知'}
          </button>
        </div>}
        {runtime.testNotificationState === 'sent' && <p className="notice message-test-result" role="status"><BellRing size={14} aria-hidden="true" /><span>已请求发送测试通知，请检查是否出现通知横幅和提示音。若没有，请检查系统通知及声音设置。</span></p>}
      </div>
      <div className="message-summary" aria-label="消息统计">
        <div><strong>{runtime.unreadCount}</strong><span>未读消息</span></div>
        <div><strong>{runtime.total}</strong><span>留存消息</span></div>
      </div>
    </section>
    {runtime.actionError && <p className="error" role="alert">{runtime.actionError}</p>}
  </dialog>;
}

const filters: Record<MessageFilter, string> = { all: '全部类型', review: '待验收', transfer: '转派', discussion: '讨论' };

function MessageToolbar({ runtime, filter, onFilter, openSettings }: Props & {
  filter: MessageFilter; onFilter: (filter: MessageFilter) => void; openSettings: () => void;
}) {
  return <div className="inbox-toolbar">
    <div className="segmented-tabs" role="tablist" aria-label="消息筛选">
      <button type="button" role="tab" aria-selected={!runtime.unreadOnly} className={!runtime.unreadOnly ? 'active' : ''} onClick={() => runtime.setUnreadOnly(false)}>全部消息</button>
      <button type="button" role="tab" aria-selected={runtime.unreadOnly} className={runtime.unreadOnly ? 'active' : ''} onClick={() => runtime.setUnreadOnly(true)}>
        仅未读 <span className="inbox-count">{runtime.unreadCount}</span>
      </button>
    </div>
    <div className="inbox-filters" role="group" aria-label="消息类型">
      {(Object.keys(filters) as MessageFilter[]).map(key => <button key={key} type="button" aria-pressed={filter === key} onClick={() => onFilter(key)}>{filters[key]}</button>)}
    </div>
    <div className="inbox-tools">
      <span className={`message-sync-state is-${runtime.connection}`}><span className="connection-dot" />{runtime.connection === 'online' ? '已同步' : runtime.connection === 'offline' ? '重连中' : '连接中…'}</span>
      <button type="button" className="inbox-settings-link" aria-haspopup="dialog" onClick={openSettings}><Settings2 size={14} />设置与测试</button>
    </div>
  </div>;
}

function DateHeading({ label, unread }: { label: string; unread: number }) {
  return <h4 className="inbox-day">{label}{label === '今天' && unread > 0 && <span>{unread} 条未读</span>}</h4>;
}

function MessageText({ copy, sentence }: { copy: MessageCopy; sentence: string }) {
  const { actor, before, number, taskTitle, after, context } = copy;
  return <span className="inbox-copy">
    <span className="inbox-sentence" title={sentence}>
      {actor && <strong className="inbox-actor">{actor} </strong>}
      <span>{before}</span>
      {number && <code> {number} </code>}
      {taskTitle && <strong className="inbox-task">{taskTitle}</strong>}
      {after && <span> {after}</span>}
    </span>
    {context && <span className="inbox-context" title={context}>{context}</span>}
  </span>;
}

function MessageRow({ items, runtime, now }: Props & { items: NotificationItem[]; now: Date }) {
  const [expanded, setExpanded] = useState(false);
  const item = items[0];
  const copy = messageCopy(items);
  const sentence = [copy.actor, copy.before, copy.number, copy.taskTitle, copy.after].filter(Boolean).join(' ');
  const unread = items.filter(entry => !entry.read);
  const canOpen = item.accessible && Boolean(item.task_id);
  const meta = notificationKindMeta(item.accessible ? item.kind : 'restricted');
  const Icon = meta.icon;
  const type = item.accessible ? messageType(item.kind) : 'all';
  const isGroup = items.length > 1;
  const acting = unread.some(entry => entry.id === runtime.actingId);
  const open = () => runtime.activateNotification(item.id);
  const markRead = async () => {
    // Preserve the runtime's ordering of unread counts; stop on failure to keep its error visible.
    for (const entry of unread) {
      if (!await runtime.markNotificationRead(entry.id)) break;
    }
  };
  return <li data-message-id={item.id}>
    <div className={`inbox-row${unread.length ? ' is-unread' : ''}`}>
      <button type="button" className="inbox-main" disabled={!item.accessible} onClick={open}
        aria-label={item.accessible ? `${unread.length ? '未读消息：' : ''}${sentence}${canOpen ? '，打开任务' : ''}` : '受限消息，不可打开任务'}>
        <span className="inbox-dot-slot">{unread.length > 0 && <span aria-label="未读" />}</span>
        <span className={`message-kind-icon tone-${meta.tone} type-${type}`} title={meta.label} aria-hidden="true"><Icon size={16} /></span>
        <MessageText copy={copy} sentence={sentence} />
      </button>
      {isGroup && <button type="button" className="inbox-expand" aria-expanded={expanded} onClick={event => {
        event.stopPropagation();
        setExpanded(!expanded);
      }}>{expanded ? <>收起 <ChevronUp size={12} /></> : <>展开 {items.length} 条 <ChevronDown size={12} /></>}</button>}
      <div className="inbox-side">
        <time dateTime={item.created_at} title={formatDateTime(item.created_at)}>{relativeTime(new Date(item.created_at), now)}</time>
        {(unread.length > 0 || canOpen) && <div className="inbox-actions" onClick={event => event.stopPropagation()}>
          {unread.length > 0 && <button type="button" className="inbox-icon" aria-label="标为已读" title={isGroup ? `将组内 ${unread.length} 条未读消息标为已读` : '标为已读'}
            disabled={!!runtime.actingId || runtime.markingAll} onClick={() => void markRead()}>{acting ? <LoaderCircle className="spin" size={15} /> : <MailOpen size={15} />}</button>}
          {canOpen && <button type="button" className="inbox-icon" aria-label="打开任务" title="打开任务" onClick={open}><ExternalLink size={15} /></button>}
        </div>}
      </div>
    </div>
    {isGroup && expanded && <ul className="inbox-details" aria-label="消息明细">
      {items.map(entry => <MessageRow key={entry.id} items={[entry]} runtime={runtime} now={now} />)}
    </ul>}
  </li>;
}

export default function MessageCenter({ runtime }: Props) {
  const [filter, setFilter] = useState<MessageFilter>('all');
  const [settings, setSettings] = useState(false);
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(new Date()), 60_000);
    return () => window.clearInterval(timer);
  }, []);
  const days = useMemo(() => groupMessages(runtime.items, filter), [runtime.items, filter]);
  const hasMore = runtime.items.length > 0 && runtime.items.length < runtime.total;
  const openSettings = () => setSettings(true);
  const reset = () => {
    setFilter('all');
    if (runtime.unreadOnly) runtime.setUnreadOnly(false);
  };
  return <section className="message-center inbox" aria-labelledby="message-center-title">
    <header className="inbox-heading">
      <h3 id="message-center-title">消息中心</h3>
      <div className="inbox-buttons">
        <button type="button" className="inbox-device" aria-haspopup="dialog" onClick={openSettings}>
          <Bell size={14} />桌面通知 <span className={runtime.desktopEnabled ? 'enabled' : ''}>{runtime.desktopEnabled ? '已开启' : '已关闭'}</span>
        </button>
        <button type="button" className="secondary compact" disabled={runtime.loading} onClick={runtime.refresh}><RefreshCw className={runtime.loading ? 'spin' : ''} size={14} />刷新消息</button>
        <button type="button" className="compact" disabled={!runtime.unreadCount || !!runtime.actingId || runtime.markingAll} onClick={() => void runtime.markAllRead()}>
          <CheckCheck size={15} />{runtime.markingAll ? '正在处理…' : '全部标为已读'}
        </button>
      </div>
    </header>
    {settings && <DeviceSettings runtime={runtime} onClose={() => setSettings(false)} />}
    {runtime.connection === 'offline' && <p className="notice message-connection-notice" role="status">与服务器的连接已中断，正在自动重连。已加载的消息仍可查看，恢复连接后会自动同步。</p>}
    {!settings && runtime.actionError && <p className="error message-action-error" role="alert">{runtime.actionError}</p>}
    <section className="inbox-card" aria-label="消息列表">
      <MessageToolbar runtime={runtime} filter={filter} onFilter={setFilter} openSettings={openSettings} />
      {runtime.error && <p className="error message-load-error" role="alert">{runtime.error}<button type="button" className="secondary compact" onClick={runtime.refresh}>重新加载</button></p>}
      {days.length === 0 && !runtime.error && <div className="inbox-empty" role="status">
        {runtime.loading ? '正在加载消息…' : <>
          <Inbox size={26} strokeWidth={1.5} />
          {filter !== 'all' ? (hasMore ? '已加载的消息中暂无此类型' : '暂无此类型的消息') : runtime.unreadOnly ? '暂无未读消息' : '暂无消息'}
          {(filter !== 'all' || runtime.unreadOnly) && <button type="button" className="link-button" onClick={reset}>查看全部消息</button>}
        </>}
      </div>}
      {days.map(day => {
        const label = dayLabel(day.date, now);
        return <section key={day.key} aria-label={label}>
          <DateHeading label={label} unread={day.groups.reduce((n, items) => n + items.filter(item => !item.read).length, 0)} />
          <ul className="inbox-list">
            {day.groups.map(items => <MessageRow key={items[0].id} items={items} runtime={runtime} now={now} />)}
          </ul>
        </section>;
      })}
      {hasMore && <div className="message-load-more"><button type="button" className="secondary compact" disabled={runtime.loadingMore} onClick={() => void runtime.loadMore()}>{runtime.loadingMore ? '正在加载…' : '加载更早的消息'}</button></div>}
      <footer className="inbox-retention">消息默认保留 180 天（服务器可配置）；到期清理消息不会影响任务和操作历史。</footer>
    </section>
  </section>;
}
