import React from 'react';
import { Archive, ArchiveRestore, ArrowLeftRight, Ban, Bell, BellRing, ChevronDown, CircleCheck, CircleCheckBig, CircleX, Clock3, HardDrive, Info, LoaderCircle, MessageCircleMore, Plus, RotateCcw, Send, TriangleAlert, Undo2, UserMinus, type LucideIcon } from 'lucide-react';
import { NotificationItem } from './api';
import { NotificationRuntime } from './useNotificationRuntime';
import { formatDateTime } from './taskPresentation';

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
  if (value.includes('archive')) return { label: '项目归档', icon: Archive, tone: 'muted' };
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

function MessageRow({ item, runtime }: { item: NotificationItem; runtime: NotificationRuntime }) {
  const meta = notificationKindMeta(item.kind);
  const KindIcon = meta.icon;
  const acting = runtime.actingId === item.id;
  const canOpen = item.accessible && Boolean(item.task_id);
  return <li className={`message-item${item.read ? '' : ' is-unread'}${item.accessible ? '' : ' is-restricted'}`} data-message-id={item.id}>
    <button
      type="button"
      className="message-main"
      disabled={!item.accessible}
      onClick={() => runtime.activateNotification(item.id)}
      aria-label={item.accessible ? `${item.read ? '' : '未读消息：'}${item.title}${canOpen ? '，打开任务' : ''}` : '受限消息，不可打开任务'}
    >
      <span className={`message-kind-icon tone-${meta.tone}`} aria-hidden="true"><KindIcon size={16} strokeWidth={2} /></span>
      <span className="message-copy">
        <span className="message-meta"><span className={`message-kind tone-${meta.tone}`}>{meta.label}</span><time dateTime={item.created_at}>{formatDateTime(item.created_at)}</time></span>
        <strong>{item.accessible ? item.title : '该消息对应的任务当前不可访问'}</strong>
        {item.accessible && item.body && <span className="message-body">{item.body}</span>}
        {!item.accessible && <span className="message-body">你已失去对应项目的访问权限，消息内容已隐藏；恢复成员权限后可重新查看。</span>}

      </span>
    </button>
    <div className="message-side">
      {!item.read && <span className="unread-dot" aria-label="未读" />}
      {!item.read && <button type="button" className="link-button message-read-button" disabled={acting} onClick={() => { void runtime.markNotificationRead(item.id); }}>{acting ? '处理中…' : '标为已读'}</button>}
    </div>
  </li>;
}

export default function MessageCenter({ runtime }: Props) {
  const hasItems = runtime.items.length > 0;
  const desktopSupported = runtime.desktopPermission !== 'unavailable';
  return <section className="message-center" aria-labelledby="message-center-title">
    <div className="page-heading">
      <div>
        <p className="eyebrow">消息通知</p>
        <h3 id="message-center-title">消息中心</h3>
        <p className="hint">任务变化、讨论和截止提醒集中在这里。已读状态会同步到你的其他设备，离线期间的消息也会保留。</p>
      </div>
      <div className="message-heading-actions">
        <button type="button" className="secondary compact" disabled={runtime.loading} onClick={runtime.refresh}>刷新消息</button>
        <button type="button" className="compact" disabled={runtime.unreadCount === 0 || runtime.markingAll} onClick={() => { void runtime.markAllRead(); }}>{runtime.markingAll ? '正在处理…' : `全部标为已读${runtime.unreadCount > 0 ? `（${runtime.unreadCount}）` : ''}`}</button>
      </div>
    </div>

    <details className="message-device-settings">
      <summary><span className="message-device-summary"><Bell size={15} aria-hidden="true" /><strong>桌面通知</strong><span className="message-device-state">{runtime.desktopEnabled ? '已开启' : '已关闭'}</span></span><span className="message-device-summary-hint">设置与测试</span><ChevronDown className="message-device-chevron" size={15} aria-hidden="true" /></summary>
    <section className="panel message-device-panel" aria-labelledby="message-device-title">
      <div className="message-device-copy">
        <div>
          <p className="eyebrow">此设备</p>
          <h4 id="message-device-title">桌面通知</h4>
        </div>
        <label className="checkbox message-device-toggle">
          <input type="checkbox" checked={runtime.desktopEnabled} disabled={!desktopSupported} onChange={event => runtime.setDesktopEnabled(event.target.checked)} />
          <span>在此设备上弹出桌面通知</span>
        </label>
        <p className={`hint message-permission-text${runtime.desktopPermission === 'denied' ? ' is-denied' : ''}`}>{permissionText(runtime.desktopPermission)}</p>
        <p className="hint message-device-hint">此开关只影响当前设备；其他设备可以独立设置。关闭后仍会接收并保留消息。</p>
        {desktopSupported && <div className="message-permission-action">
          {runtime.desktopEnabled && runtime.desktopPermission === 'prompt' && desktopSupported && <button type="button" className="secondary compact" onClick={() => { void runtime.requestDesktopPermission(); }}>授权系统通知</button>}
          {desktopSupported && <button type="button" className="secondary compact message-test-button" disabled={runtime.testingNotification} onClick={() => { void runtime.testDesktopNotification(); }}>
            {runtime.testingNotification ? <LoaderCircle className="spin" size={14} aria-hidden="true" /> : <BellRing size={14} aria-hidden="true" />}
            {runtime.testingNotification ? '正在发送…' : '发送测试通知'}
          </button>}
        </div>}
        {runtime.testNotificationState === 'sent' && <p className="notice message-test-result" role="status"><BellRing size={14} aria-hidden="true" /><span>已请求发送测试通知，请检查是否出现通知横幅和提示音。若没有，请检查系统通知及声音设置。</span></p>}
      </div>
      <div className="message-summary" aria-label="消息统计">
        <div><strong>{runtime.unreadCount}</strong><span>未读消息</span></div>
        <div><strong>{runtime.total}</strong><span>留存消息</span></div>
      </div>
    </section>
    </details>

    {runtime.connection === 'offline' && <p className="notice message-connection-notice" role="status">与服务器的连接已中断，正在自动重连。已加载的消息仍可查看，恢复连接后会自动同步。</p>}
    {runtime.actionError && <p className="error message-action-error" role="alert">{runtime.actionError}</p>}

    <section className="panel message-list-panel">
      <div className="message-toolbar">
        <div className="segmented-tabs" role="tablist" aria-label="消息筛选">
          <button type="button" role="tab" aria-selected={!runtime.unreadOnly} className={!runtime.unreadOnly ? 'active' : ''} onClick={() => runtime.setUnreadOnly(false)}>全部消息</button>
          <button type="button" role="tab" aria-selected={runtime.unreadOnly} className={runtime.unreadOnly ? 'active' : ''} onClick={() => runtime.setUnreadOnly(true)}>仅未读{runtime.unreadCount > 0 ? ` ${runtime.unreadCount}` : ''}</button>
        </div>
        <span className={`message-sync-state is-${runtime.connection}`}><span className="connection-dot" />{runtime.connection === 'online' ? '已同步' : runtime.connection === 'offline' ? '重连中' : '连接中…'}</span>
      </div>
      {runtime.error && <p className="error message-load-error" role="alert">{runtime.error}<button type="button" className="secondary compact" onClick={runtime.refresh}>重新加载</button></p>}
      {runtime.loading && !hasItems ? <div className="empty">正在加载消息…</div>
        : !hasItems && !runtime.error ? <div className="empty">{runtime.unreadOnly ? '没有未读消息。' : '还没有消息。任务被分派、转派、评论或临期时会在这里提醒你。'}</div>
          : hasItems && <ul className="message-list">{runtime.items.map(item => <MessageRow key={item.id} item={item} runtime={runtime} />)}</ul>}
      {hasItems && runtime.items.length < runtime.total && <div className="message-load-more"><button type="button" className="secondary compact" disabled={runtime.loadingMore} onClick={() => { void runtime.loadMore(); }}>{runtime.loadingMore ? '正在加载…' : '加载更早的消息'}</button></div>}
    </section>
    <p className="hint message-retention-note">消息默认保留 180 天（服务器可配置）；到期清理消息不会影响任务和操作历史。</p>
  </section>;
}
