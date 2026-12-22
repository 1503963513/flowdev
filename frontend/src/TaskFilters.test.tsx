// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MyTaskListParams, Project, ProjectsApi, Task, TaskListParams, TaskPage, TasksApi, TaskUser } from './api';
import MyTasks from './MyTasks';
import ProjectTasks from './ProjectTasks';
import TaskTaxonomyFilters from './TaskTaxonomyFilters';
import { unclassifiedFilter } from './taskTaxonomy';

const admin: TaskUser = { id: '1', username: 'admin', display_name: '管理员', active: true };
const bob: TaskUser = { id: '8', username: 'bob', display_name: '李四', active: true };

function makeTask(overrides: Partial<Task> = {}): Task {
  return {
    id: '31', number: 'FD-000031', project_id: '7', project_name: '支付平台', project_archived: false,
    title: '修复支付回调', description: '说明', priority: 'normal', status: 'pending', due_at: null,
    creator: admin, assignee: bob, version: 5, overdue: false, can_edit: false, can_assign: false,
    can_claim: false, can_start: false, can_submit: false, can_transfer: false, can_accept: false,
    can_reject: false, can_cancel: false, can_reopen: false, images: [],
    created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z', ...overrides,
  };
}

function page(items: Task[], total = items.length, currentPage = 1, pageSize = 10): TaskPage {
  return { items, total, page: currentPage, page_size: pageSize };
}

function makeApi(overrides: Partial<TasksApi> = {}): TasksApi {
  return {
    listProjectTasks: vi.fn(async () => page([])), listMyTasks: vi.fn(async () => page([])),
    createTask: vi.fn(async () => makeTask()), getTask: vi.fn(async () => makeTask()),
    updateTask: vi.fn(async () => makeTask()), assignTask: vi.fn(async () => makeTask()), claimTask: vi.fn(async () => makeTask()),
    startTask: vi.fn(async () => makeTask()), submitTask: vi.fn(async () => makeTask()), transferTask: vi.fn(async () => makeTask()),
    acceptTask: vi.fn(async () => makeTask()), rejectTask: vi.fn(async () => makeTask()), cancelTask: vi.fn(async () => makeTask()),
    reopenTask: vi.fn(async () => makeTask()),
    listTaskHistory: vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 })),
    listTaskComments: vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 })),
    createTaskComment: vi.fn(async () => { throw new Error('unexpected'); }), updateTaskComment: vi.fn(async () => { throw new Error('unexpected'); }),
    deleteTaskComment: vi.fn(async () => { throw new Error('unexpected'); }), listAssignableMembers: vi.fn(async () => [admin, bob]),
    getImagePolicy: vi.fn(async () => ({ max_bytes: 1024, max_per_upload: 10, max_per_task: 50, max_per_comment: 10, allowed_types: ['image/png'] })),
    uploadTaskImage: vi.fn(async () => { throw new Error('unexpected'); }), getTaskImageBlob: vi.fn(async () => new Blob()), deleteTaskImage: vi.fn(async () => undefined),
    ...overrides,
  };
}

function project(id: string, name: string): Project {
  return { id, name, description: '', archived: false, is_project_admin: false, can_manage: false, member_count: 2, repository_count: 0, unfinished_task_count: 1, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' };
}

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe('项目任务分类与标签筛选', () => {
  it('我的待办使用聚合接口加载跨项目筛选项', async () => {
    const user = userEvent.setup();
    const listTaskFilterOptions = vi.fn(async () => ({
      categories: [{ id: '1', name: '缺陷', project_id: '7', project_name: '支付平台' }, { id: '2', name: '缺陷', project_id: '8', project_name: '运营平台' }],
      labels: [{ id: '3', name: '紧急', project_id: '7', project_name: '支付平台' }, { id: '4', name: '紧急', project_id: '8', project_name: '运营平台' }],
    }));
    const listProjects = vi.fn();
    const listMyTasks = vi.fn(async () => page([]));
    render(<MyTasks api={makeApi({ listTaskFilterOptions, listMyTasks })} projectsApi={{ listProjects } as unknown as ProjectsApi} currentUserId="1" onSessionExpired={vi.fn()} />);
    await screen.findByRole('option', { name: '支付平台 / 缺陷' });
    expect(screen.getByRole('option', { name: '运营平台 / 缺陷' })).toBeTruthy();
    expect(listProjects).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: /按标签筛选/ }));
    await user.click(await screen.findByRole('checkbox', { name: /紧急.*运营平台/ }));
    await waitFor(() => expect(listMyTasks).toHaveBeenLastCalledWith(expect.objectContaining({ label_ids: ['4'] })));
    expect(listTaskFilterOptions).toHaveBeenCalled();
  });
  it('列表支持分类、全部标签、无标签与未分类，切换时回到第一页并保留搜索和其他筛选', async () => {
    const user = userEvent.setup();
    const task = makeTask({ category: { id: 'c1', name: '缺陷问题' }, labels: [{ id: 'l1', name: '紧急跟进' }] });
    const listTaskCategories = vi.fn(async () => [{ id: 'c1', name: '缺陷问题' }, { id: 'c2', name: '功能需求' }]);
    const listTaskLabels = vi.fn(async () => [{ id: 'l1', name: '紧急跟进' }, { id: 'l2', name: '需回归' }]);
    const listProjectTasks = vi.fn(async (_projectId: string, params: TaskListParams = {}) => {
      const taxonomyActive = Boolean(params.category_id || params.uncategorized || params.label_ids?.length || params.unlabeled);
      return taxonomyActive ? page([], 0, params.page ?? 1, 10) : page([task], 25, params.page ?? 1, 10);
    });
    render(<ProjectTasks api={makeApi({ listProjectTasks, listTaskCategories, listTaskLabels })} projectId="7" projectArchived={false} currentUserId="1" onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('修复支付回调')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '筛选' }));
    const category = screen.getByLabelText('按分类筛选') as HTMLSelectElement;
    await waitFor(() => expect(category.options.length).toBe(4));
    expect(category.disabled).toBe(false);

    await user.type(screen.getByPlaceholderText('搜索任务标题或编号'), '登录');
    await waitFor(() => expect(listProjectTasks).toHaveBeenLastCalledWith('7', expect.objectContaining({ query: '登录' })), { timeout: 1500 });
    await user.selectOptions(screen.getByLabelText('按优先级筛选'), 'urgent');
    await user.selectOptions(screen.getByLabelText('任务排序'), 'updated_desc');
    await user.click(screen.getByRole('button', { name: '下一页' }));
    await waitFor(() => expect(listProjectTasks).toHaveBeenLastCalledWith('7', expect.objectContaining({ query: '登录', priority: 'urgent', sort: 'updated_desc', page: 2 })));

    await user.selectOptions(category, 'c1');
    await waitFor(() => expect(listProjectTasks).toHaveBeenLastCalledWith('7', expect.objectContaining({
      query: '登录', priority: 'urgent', sort: 'updated_desc', page: 1, category_id: 'c1',
    })));
    expect(await screen.findByText('没有符合筛选条件的任务，请调整筛选条件或搜索词。')).toBeTruthy();

    const labelButton = screen.getByRole('button', { name: /按标签筛选/ });
    await user.click(labelButton);
    expect(await screen.findByRole('dialog', { name: '选择标签筛选' })).toBeTruthy();
    const urgent = await screen.findByRole('checkbox', { name: '紧急跟进' });
    await user.click(urgent);
    await waitFor(() => expect(listProjectTasks).toHaveBeenLastCalledWith('7', expect.objectContaining({ category_id: 'c1', label_ids: ['l1'] })));
    await user.click(screen.getByRole('checkbox', { name: '需回归' }));
    await waitFor(() => expect(listProjectTasks).toHaveBeenLastCalledWith('7', expect.objectContaining({ category_id: 'c1', label_ids: ['l1', 'l2'] })));
    expect(screen.getByText('已选 2 个标签，只显示同时包含全部标签的任务。')).toBeTruthy();
    expect(labelButton.getAttribute('aria-label')).toBe('按标签筛选，当前：2 个已选标签');

    await user.click(screen.getByRole('checkbox', { name: /^无标签/ }));
    await waitFor(() => {
      const params = listProjectTasks.mock.calls.at(-1)?.[1] as TaskListParams;
      expect(params.unlabeled).toBe(true);
      expect(params.category_id).toBe('c1');
      expect(params.label_ids).toBeUndefined();
    });
    expect(labelButton.getAttribute('aria-label')).toBe('按标签筛选，当前：无标签');

    await user.selectOptions(category, unclassifiedFilter);
    await waitFor(() => {
      const params = listProjectTasks.mock.calls.at(-1)?.[1] as TaskListParams;
      expect(params.uncategorized).toBe(true);
      expect(params.category_id).toBeUndefined();
      expect(params.unlabeled).toBe(true);
    });

    await user.click(screen.getByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      const params = listProjectTasks.mock.calls.at(-1)?.[1] as TaskListParams;
      expect(params).toMatchObject({ query: '', status: '', priority: '', sort: 'default', page: 1 });
      for (const key of ['category_id', 'uncategorized', 'label_ids', 'unlabeled']) expect(params[key as keyof TaskListParams]).toBeUndefined();
    });
    expect(await screen.findByText('修复支付回调')).toBeTruthy();
    expect(category.value).toBe('');
  });

  it('看板每个状态列、加载更多和未分类筛选共用同一组条件', async () => {
    const user = userEvent.setup();
    const pending = makeTask({ id: 'p1', status: 'pending', title: '待处理分页任务' });
    const nextPending = makeTask({ id: 'p2', number: 'FD-000032', status: 'pending', title: '第二页待处理任务' });
    const listProjectTasks = vi.fn(async (_projectId: string, params: TaskListParams = {}) => {
      if (params.status === 'pending') return params.page === 2 ? page([nextPending], 21, 2, 20) : page([pending], 21, 1, 20);
      return page([], 0, params.page ?? 1, 20);
    });
    const api = makeApi({
      listProjectTasks,
      listTaskCategories: vi.fn(async () => [{ id: 'c1', name: '缺陷问题' }]),
      listTaskLabels: vi.fn(async () => [{ id: 'l1', name: '紧急跟进' }, { id: 'l2', name: '需回归' }]),
    });
    render(<ProjectTasks api={api} projectId="7" projectArchived={false} currentUserId="1" onSessionExpired={vi.fn()} />);
    await user.click(await screen.findByRole('button', { name: '看板' }));
    expect(await screen.findByText('待处理分页任务')).toBeTruthy();
    await waitFor(() => expect(listProjectTasks.mock.calls.filter(call => call[1]?.pageSize === 20)).toHaveLength(4));
    await user.click(screen.getByRole('button', { name: '筛选' }));
    const category = screen.getByLabelText('按分类筛选') as HTMLSelectElement;
    await waitFor(() => expect(category.options.length).toBe(3));

    await user.selectOptions(category, 'c1');
    await waitFor(() => expect(listProjectTasks.mock.calls.some(call => call[1]?.status === 'completed' && call[1]?.category_id === 'c1')).toBe(true));
    await user.click(screen.getByRole('button', { name: /按标签筛选/ }));
    await user.click(await screen.findByRole('checkbox', { name: '紧急跟进' }));
    await user.click(screen.getByRole('checkbox', { name: '需回归' }));
    await waitFor(() => expect(listProjectTasks).toHaveBeenLastCalledWith('7', expect.objectContaining({ status: 'completed', category_id: 'c1', label_ids: ['l1', 'l2'], pageSize: 20 })));
    expect(listProjectTasks.mock.calls.filter(call => call[1]?.label_ids?.length === 2 && call[1]?.category_id === 'c1')).toHaveLength(4);

    await user.click(screen.getByRole('button', { name: '加载更多（还有 20 项）' }));
    await waitFor(() => expect(listProjectTasks).toHaveBeenLastCalledWith('7', expect.objectContaining({ status: 'pending', page: 2, category_id: 'c1', label_ids: ['l1', 'l2'], pageSize: 20 })));
    expect(screen.getByText('第二页待处理任务')).toBeTruthy();

    await user.selectOptions(category, unclassifiedFilter);
    await waitFor(() => expect(listProjectTasks).toHaveBeenLastCalledWith('7', expect.objectContaining({ status: 'completed', uncategorized: true, label_ids: ['l1', 'l2'], pageSize: 20 })));
    expect(screen.queryByText('第二页待处理任务')).toBeNull();
  });
});

describe('标签筛选选择器交互', () => {
  it('标签选择达到后端上限时禁用新增，并支持按 Escape 关闭', async () => {
    const user = userEvent.setup();
    const selected = Array.from({ length: 100 }, (_, index) => `l${index + 1}`);
    const labels = [...selected.map((id, index) => ({ id, name: `标签${index + 1}` })), { id: 'l101', name: '标签101' }];
    const onChange = vi.fn();
    render(<TaskTaxonomyFilters categories={[]} labels={labels} selection={{ category: '', labelIds: selected, unlabeled: false }} onChange={onChange} />);
    const trigger = screen.getByRole('button', { name: /按标签筛选/ });
    await user.click(trigger);
    expect(screen.getByRole('dialog', { name: '选择标签筛选' })).toBeTruthy();
    const extra = screen.getByRole('checkbox', { name: '标签101' }) as HTMLInputElement;
    expect(extra.disabled).toBe(true);
    expect(screen.getByText(/达到上限 100 个/)).toBeTruthy();
    await user.click(extra);
    expect(onChange).not.toHaveBeenCalled();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: '选择标签筛选' })).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });
});

describe('我的待办跨项目分类与标签筛选', () => {
  function optionsApi(projects: Project[] = [project('7', '支付平台'), project('8', '设计中心')]) {
    const listProjects = vi.fn(async () => ({ items: projects, total: projects.length, page: 1, page_size: 100 }));
    return { api: { listProjects } as unknown as ProjectsApi, listProjects };
  }

  it('同名分类和标签显示所属项目，并提交选中的具体项目选项', async () => {
    const user = userEvent.setup();
    const { api: projectsApi, listProjects } = optionsApi();
    const listMyTasks = vi.fn(async (params: MyTaskListParams = {}) => page([], 0, params.page ?? 1, 12));
    const listTaskCategories = vi.fn(async (projectId: string) => projectId === '7' ? [{ id: 'c1', name: '缺陷问题' }] : [{ id: 'c2', name: '缺陷问题' }]);
    const listTaskLabels = vi.fn(async (projectId: string) => projectId === '7' ? [{ id: 'l1', name: '紧急' }] : [{ id: 'l2', name: '紧急' }]);
    const api = makeApi({ listMyTasks, listTaskCategories, listTaskLabels });
    render(<MyTasks api={api} projectsApi={projectsApi} currentUserId="1" onSessionExpired={vi.fn()} />);
    expect(await screen.findByRole('option', { name: '支付平台 / 缺陷问题' })).toBeTruthy();
    expect(screen.getByRole('option', { name: '设计中心 / 缺陷问题' })).toBeTruthy();
    expect(listProjects).toHaveBeenCalledWith({ page: 1, pageSize: 100 });
    await waitFor(() => expect(listMyTasks).toHaveBeenCalledWith(expect.objectContaining({ scope: 'todo', page: 1, pageSize: 12 })));

    await user.selectOptions(screen.getByLabelText('按分类筛选'), 'c2');
    await waitFor(() => expect(listMyTasks).toHaveBeenLastCalledWith(expect.objectContaining({ scope: 'todo', category_id: 'c2', page: 1 })));

    const labelButton = screen.getByRole('button', { name: /按标签筛选/ });
    await waitFor(() => expect(labelButton.hasAttribute('disabled')).toBe(false));
    await user.click(labelButton);
    const designCheckbox = await screen.findByRole('checkbox', { name: /紧急.*设计中心/ });
    expect(screen.getByRole('checkbox', { name: /紧急.*支付平台/ })).toBeTruthy();
    await user.click(designCheckbox);
    await waitFor(() => expect(listMyTasks).toHaveBeenLastCalledWith(expect.objectContaining({ category_id: 'c2', label_ids: ['l2'], page: 1 })));
    await user.click(screen.getByRole('checkbox', { name: /紧急.*支付平台/ }));
    await waitFor(() => expect(listMyTasks).toHaveBeenLastCalledWith(expect.objectContaining({ category_id: 'c2', label_ids: ['l2', 'l1'], page: 1 })));
    expect(labelButton.getAttribute('aria-label')).toBe('按标签筛选，当前：2 个已选标签');

    await user.click(screen.getByRole('checkbox', { name: /^无标签/ }));
    await waitFor(() => {
      const params = listMyTasks.mock.calls.at(-1)?.[0] as MyTaskListParams;
      expect(params.unlabeled).toBe(true);
      expect(params.category_id).toBe('c2');
      expect(params.label_ids).toBeUndefined();
    });
    expect(labelButton.getAttribute('aria-label')).toBe('按标签筛选，当前：无标签');

    await user.selectOptions(screen.getByLabelText('按分类筛选'), '');
    await waitFor(() => {
      const params = listMyTasks.mock.calls.at(-1)?.[0] as MyTaskListParams;
      expect(params.category_id).toBeUndefined();
      expect(params.unlabeled).toBe(true);
    });
    await user.click(screen.getByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      const params = listMyTasks.mock.calls.at(-1)?.[0] as MyTaskListParams;
      expect(params).toMatchObject({ scope: 'todo', status: '', priority: '', sort: 'default', page: 1 });
      expect(params.unlabeled).toBeUndefined();
    });
  });

  it('部分项目的筛选选项加载失败时保留可用选项，并可重试恢复', async () => {
    const user = userEvent.setup();
    const { api: projectsApi } = optionsApi();
    let failDesign = true;
    const listTaskCategories = vi.fn(async (projectId: string) => {
      if (projectId === '8' && failDesign) { failDesign = false; throw new Error('设计中心选项暂时不可用'); }
      return projectId === '7' ? [{ id: 'c1', name: '缺陷问题' }] : [{ id: 'c2', name: '功能需求' }];
    });
    const api = makeApi({ listTaskCategories, listMyTasks: vi.fn(async () => page([])) });
    render(<MyTasks api={api} projectsApi={projectsApi} currentUserId="1" onSessionExpired={vi.fn()} />);
    expect(await screen.findByRole('option', { name: '支付平台 / 缺陷问题' })).toBeTruthy();
    expect((await screen.findByRole('status')).textContent).toContain('分类与标签筛选选项未完整加载：设计中心选项暂时不可用');
    expect(screen.queryByRole('option', { name: '设计中心 / 功能需求' })).toBeNull();

    await user.click(within(screen.getByRole('status')).getByRole('button', { name: '重试' }));
    expect(await screen.findByRole('option', { name: '设计中心 / 功能需求' })).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('status')).toBeNull());
  });
});
