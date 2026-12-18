import { describe, expect, it } from 'vitest';
import { taskIdFromLink, taskLink } from './taskLinks';

describe('任务链接', () => {
  it('只接受本客户端任务协议和合法数据库编号', () => {
    expect(taskLink('31')).toBe('flowdev://task/31');
    expect(taskIdFromLink('flowdev://task/31')).toBe('31');
    for (const link of ['https://task/31', 'flowdev://task/0', 'flowdev://task/01', 'flowdev://task/31?server=https://evil.test', 'flowdev://task/31/other', 'flowdev://user@task/31', 'flowdev://task/9223372036854775808']) {
      expect(taskIdFromLink(link)).toBeNull();
    }
    expect(() => taskLink('0')).toThrow();
  });
});
