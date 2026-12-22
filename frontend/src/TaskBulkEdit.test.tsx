// @vitest-environment jsdom
import React from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import TaskBulkEdit from './TaskBulkEdit';
import type { Task, TasksApi } from './api';

afterEach(cleanup);

it('确认目标并仅重试失败任务，保留成功结果', async () => {
  const bulkUpdateTasks = vi.fn()
    .mockResolvedValueOnce({results:[{task_id:'1',success:true},{task_id:'2',success:false,error:{code:'forbidden',message:'没有权限'}}]})
    .mockResolvedValueOnce({results:[{task_id:'2',success:true}]});
  const changed = vi.fn();
  const tasks = [{id:'1',number:'FD-1'},{id:'2',number:'FD-2'}] as Task[];
  render(<TaskBulkEdit api={{bulkUpdateTasks} as unknown as TasksApi} projectId="7" tasks={tasks} members={[]} categories={[]} labels={[]} optionsLoading={false} optionsError="" onClose={vi.fn()} onChanged={changed} onSessionExpired={vi.fn()} />);
  const user = userEvent.setup();
  await user.selectOptions(screen.getByLabelText('目标值'),'high');
  await user.click(screen.getByRole('button',{name:'下一步'}));
  expect(screen.getByText(/优先级 → 高/)).toBeTruthy();
  await user.click(screen.getByRole('button',{name:'确认修改'}));
  expect(await screen.findByText(/成功 1 项，失败 1 项/)).toBeTruthy();
  expect(screen.getByText(/FD-2：没有权限/)).toBeTruthy();
  await user.click(screen.getByRole('button',{name:'仅重试失败项'}));
  expect(await screen.findByText(/成功 2 项，失败 0 项/)).toBeTruthy();
  expect(bulkUpdateTasks).toHaveBeenNthCalledWith(1,'7',{task_ids:['1','2'],operation:'priority',value:'high'});
  expect(bulkUpdateTasks).toHaveBeenNthCalledWith(2,'7',{task_ids:['2'],operation:'priority',value:'high'});
  expect(changed).toHaveBeenCalledTimes(2);
});

it('无法确认请求结果时不允许盲目重复提交', async () => {
  const api = {bulkUpdateTasks:vi.fn().mockRejectedValue(new Error('连接中断'))} as unknown as TasksApi;
  render(<TaskBulkEdit api={api} projectId="7" tasks={[{id:'1',number:'FD-1'}] as Task[]} members={[]} categories={[]} labels={[]} optionsLoading={false} optionsError="" onClose={vi.fn()} onChanged={vi.fn()} onSessionExpired={vi.fn()} />);
  const user = userEvent.setup();
  await user.click(screen.getByRole('button',{name:'下一步'}));
  await user.click(screen.getByRole('button',{name:'确认修改'}));
  expect(await screen.findByText(/可能已部分生效/)).toBeTruthy();
  expect((screen.getByRole('button',{name:'确认修改'}) as HTMLButtonElement).disabled).toBe(true);
});
