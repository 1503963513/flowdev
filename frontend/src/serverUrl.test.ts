import { describe, expect, it } from 'vitest';
import { serverUrl } from './App';

describe('服务器地址', () => {
  it('保留并规范化路由前缀', () => {
    expect(serverUrl('https://nodelink.135015.xyz/flowdev/')).toBe('https://nodelink.135015.xyz/flowdev');
    expect(serverUrl('http://127.0.0.1:8080/')).toBe('http://127.0.0.1:8080');
  });
  it('拒绝不安全协议、凭据、查询以及特殊路径', () => {
    for (const value of ['http://example.com/flowdev', 'https://u:p@example.com/flowdev', 'https://example.com/flowdev?x=1', 'https://example.com/flowdev/../admin', 'https://example.com/flowdev/%2e%2e/admin', 'https://example.com/flowdev\\admin']) {
      expect(() => serverUrl(value)).toThrow();
    }
  });
});
