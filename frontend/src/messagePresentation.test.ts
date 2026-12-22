import { describe, expect, it } from 'vitest';
import type { NotificationItem } from './api';
import { dayLabel, groupMessages, messageCopy, relativeTime } from './messagePresentation';

const now = new Date(2026, 11, 22, 0, 20);
function comment(id: string, minutesAgo: number, overrides: Partial<NotificationItem> = {}): NotificationItem {
  return {
    id, kind: 'comment.created', task_id: '12', project_id: '1', accessible: true,
    read: false, read_at: null, created_at: new Date(now.getTime() - minutesAgo * 60000).toISOString(),
    title: '任务有新讨论', body: '李四 在任务 FD-000002《测试》中发表了评论。', ...overrides,
  };
}

describe('消息中心展示', () => {
  it('以本地午夜为界，昨天显示时分，今天显示相对时间', () => {
    const days = groupMessages([comment('1', 10), comment('2', 21), comment('3', 22), comment('4', 53)], 'all');
    expect(days.map(day => dayLabel(day.date, now))).toEqual(['今天', '昨天']);
    expect(days.map(day => day.groups.map(group => group.length))).toEqual([[1], [2, 1]]);
    expect(relativeTime(days[0].date, now)).toBe('10 分钟前');
    expect(relativeTime(days[1].date, now)).toBe('昨天 23:59');
  });

  it('类型筛选、其他任务、失权和无任务编号的消息都会中断连续聚合', () => {
    const items = [comment('1', 1), comment('2', 2, { kind: 'task.submitted' }), comment('3', 3),
      comment('4', 4, { task_id: '13' }), comment('5', 5, { accessible: false, task_id: '13' }),
      comment('6', 6, { task_id: null }), comment('7', 7, { task_id: null })];
    expect(groupMessages(items, 'discussion')[0].groups.map(group => group[0].id)).toEqual(['1', '3', '4', '6', '7']);
    expect(groupMessages(items, 'all')[0].groups).toHaveLength(7);
    expect(JSON.stringify(messageCopy([items[4]]))).not.toContain('李四');
  });

  it('保留真实标题与增量正文，不把其他人的发言全部归给第一人', () => {
    const first = comment('1', 2, { body: '李四 在任务 FD-000002《测试《含书名号》》中发表了评论：明天复测' });
    const second = comment('2', 5, { body: '王五 在任务 FD-000002《测试》中发表了评论。' });
    expect(messageCopy([first, second])).toMatchObject({ actor: '李四 等人', number: 'FD-000002', taskTitle: '测试《含书名号》', after: '发表了 2 条评论', context: '明天复测' });
    expect(messageCopy([second]).context).toBeFalsy();
    expect(messageCopy([comment('3', 9, { kind: 'task.submitted', body: '李四 提交了任务 FD-000002《检查》的验收。' })])).toMatchObject({ actor: '李四', before: '提交了验收 ·', taskTitle: '检查' });
    expect(messageCopy([comment('4', 10, { kind: 'task.transferred', body: '李四 将任务 FD-000002《检查》转派给你。任务已超期。' })])).toMatchObject({ after: '转派给你', context: '流转：李四 → 你 · 任务已超期。' });
  });
});
