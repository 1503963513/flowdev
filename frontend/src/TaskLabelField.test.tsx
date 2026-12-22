// @vitest-environment jsdom
import React, { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import TaskLabelField from './TaskLabelField';
import { TaskLabel, TasksApi } from './api';

const sessionExpired = vi.fn();

function Harness({ api, initial = [] }: { api: TasksApi; initial?: string[] }) {
  const [value, setValue] = useState<string[]>(initial);
  return <><TaskLabelField api={api} projectId="7" value={value} onChange={setValue} onSessionExpired={sessionExpired} /><output aria-label="已选标签">{value.join(',')}</output></>;
}

describe('任务标签多选', () => {
  afterEach(() => { cleanup(); vi.clearAllMocks(); });

  it('加载失败后可重试，并支持选择和取消多个标签', async () => {
    const labels: TaskLabel[] = [{ id: 'l1', name: '紧急跟进' }, { id: 'l2', name: '需回归' }, { id: 'l3', name: '客户反馈' }];
    const listTaskLabels = vi.fn()
      .mockRejectedValueOnce(new Error('标签服务不可用'))
      .mockResolvedValueOnce(labels);
    const api = { listTaskLabels } as unknown as TasksApi;
    const interaction = userEvent.setup();
    render(<Harness api={api} />);
    expect(await screen.findByText(/标签加载失败：标签服务不可用/)).toBeTruthy();
    await interaction.click(screen.getByRole('button', { name: '重试' }));
    const urgent = await screen.findByRole('checkbox', { name: '紧急跟进' }) as HTMLInputElement;
    const feedback = screen.getByRole('checkbox', { name: '客户反馈' }) as HTMLInputElement;
    expect(urgent.checked).toBe(false);
    expect(feedback.checked).toBe(false);
    await interaction.click(urgent);
    await interaction.click(feedback);
    expect(screen.getByLabelText('已选标签').textContent).toBe('l1,l3');
    await interaction.click(urgent);
    expect(screen.getByLabelText('已选标签').textContent).toBe('l3');
    expect(listTaskLabels).toHaveBeenCalledTimes(2);
  });

  it('选满 20 个标签后禁用其余标签，取消一个后恢复可选', async () => {
    const labels: TaskLabel[] = Array.from({ length: 21 }, (_, index) => ({ id: `l${index + 1}`, name: `标签${String(index + 1).padStart(2, '0')}` }));
    const api = { listTaskLabels: vi.fn(async () => labels) } as unknown as TasksApi;
    const interaction = userEvent.setup();
    render(<Harness api={api} />);
    for (let index = 0; index < 20; index += 1) {
      const checkbox = await screen.findByRole('checkbox', { name: `标签${String(index + 1).padStart(2, '0')}` });
      await interaction.click(checkbox);
    }
    const last = screen.getByRole('checkbox', { name: '标签21' }) as HTMLInputElement;
    expect(last.checked).toBe(false);
    expect(last.disabled).toBe(true);
    expect(screen.getByText(/已选满 20 个标签/)).toBeTruthy();
    await interaction.click(screen.getByRole('checkbox', { name: '标签01' }));
    expect(last.disabled).toBe(false);
    await interaction.click(last);
    await waitFor(() => expect(last.checked).toBe(true));
    const selected = (screen.getByLabelText('已选标签').textContent ?? '').split(',').filter(Boolean);
    expect(selected).not.toContain('l1');
    expect(selected).toContain('l21');
    expect(selected).toHaveLength(20);
  });

  it('服务不支持任务标签时保留原有标签说明且不阻塞表单', async () => {
    const api = {} as TasksApi;
    render(<Harness api={api} initial={['l1']} />);
    expect(screen.queryByRole('checkbox')).toBeNull();
    expect(screen.getByText(/当前服务暂不支持任务标签/)).toBeTruthy();
    expect(screen.getByLabelText('已选标签').textContent).toBe('l1');
  });
});
