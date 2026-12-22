// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import ProjectCategoriesPanel from './ProjectCategories';
import { ProjectCategory, ProjectsApi } from './api';

const initialCategories: ProjectCategory[] = [
  { id: 'c1', project_id: '7', name: '功能需求', task_count: 2 },
  { id: 'c2', project_id: '7', name: '缺陷问题', task_count: 0 },
];

function makeApi(overrides: Partial<ProjectsApi> = {}): ProjectsApi {
  return {
    listCategories: vi.fn(async () => initialCategories),
    addCategory: vi.fn(async (_projectId: string, input: { name: string }) => ({ id: 'c3', project_id: '7', name: input.name, task_count: 0 })),
    updateCategory: vi.fn(async (_projectId: string, categoryId: string, input: { name: string }) => ({ id: categoryId, project_id: '7', name: input.name, task_count: 2 })),
    getCategoryDeleteImpact: vi.fn(async (_projectId: string, categoryId: string) => ({ category_id: categoryId, name: '缺陷问题', task_count: 3 })),
    deleteCategory: vi.fn(async () => undefined),
    ...overrides,
  } as unknown as ProjectsApi;
}

describe('项目分类管理', () => {
  afterEach(() => { cleanup(); vi.clearAllMocks(); });

  it('展示分类与使用数量，加载失败后可重试', async () => {
    const listCategories = vi.fn()
      .mockRejectedValueOnce(new Error('网络暂时不可用'))
      .mockResolvedValueOnce(initialCategories);
    const api = makeApi({ listCategories });
    const interaction = userEvent.setup();
    render(<ProjectCategoriesPanel api={api} projectId="7" canManage archived={false} onSessionExpired={vi.fn()} />);

    expect((await screen.findByRole('alert')).textContent).toContain('网络暂时不可用');
    await interaction.click(screen.getByRole('button', { name: '重新加载' }));
    expect(await screen.findByText('功能需求')).toBeTruthy();
    expect(screen.getByText('2 项任务正在使用')).toBeTruthy();
    expect(screen.getByText('尚未用于任务')).toBeTruthy();
    expect(screen.getByRole('button', { name: '编辑分类：功能需求' })).toBeTruthy();
  });

  it('管理员可添加、重命名分类，并在删除前看到受影响任务数量', async () => {
    let items = [...initialCategories];
    const listCategories = vi.fn(async () => items.map(item => ({ ...item })));
    const addCategory = vi.fn(async (_projectId: string, input: { name: string }) => {
      const next = { id: 'c3', project_id: '7', name: input.name, task_count: 0 };
      items = [...items, next];
      return next;
    });
    const updateCategory = vi.fn(async (_projectId: string, categoryId: string, input: { name: string }) => {
      items = items.map(item => item.id === categoryId ? { ...item, name: input.name } : item);
      return items.find(item => item.id === categoryId)!;
    });
    const getCategoryDeleteImpact = vi.fn(async () => ({ category_id: 'c2', name: '缺陷问题', task_count: 3 }));
    const deleteCategory = vi.fn(async (_projectId: string, categoryId: string) => {
      items = items.filter(item => item.id !== categoryId);
    });
    const changed = vi.fn();
    const api = makeApi({ listCategories, addCategory, updateCategory, getCategoryDeleteImpact, deleteCategory });
    const interaction = userEvent.setup();
    render(<ProjectCategoriesPanel api={api} projectId="7" canManage archived={false} onChanged={changed} onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('功能需求')).toBeTruthy();

    await interaction.click(screen.getByRole('button', { name: '添加分类' }));
    let dialog = screen.getByRole('dialog', { name: '添加分类' });
    await interaction.type(within(dialog).getByLabelText('分类名称'), ' 人事事项 ');
    await interaction.click(within(dialog).getByRole('button', { name: '添加分类' }));
    await waitFor(() => expect(addCategory).toHaveBeenCalledWith('7', { name: '人事事项' }));
    expect(await screen.findByText('已添加分类“人事事项”。')).toBeTruthy();
    expect(await screen.findByText('人事事项')).toBeTruthy();

    await interaction.click(screen.getByRole('button', { name: '编辑分类：功能需求' }));
    dialog = screen.getByRole('dialog', { name: '编辑分类' });
    const nameInput = within(dialog).getByLabelText('分类名称');
    expect((nameInput as HTMLInputElement).value).toBe('功能需求');
    await interaction.clear(nameInput);
    await interaction.type(nameInput, '产品需求');
    await interaction.click(within(dialog).getByRole('button', { name: '保存分类' }));
    await waitFor(() => expect(updateCategory).toHaveBeenCalledWith('7', 'c1', { name: '产品需求' }));
    expect(await screen.findByText('分类已重命名为“产品需求”。')).toBeTruthy();
    expect(await screen.findByText('产品需求')).toBeTruthy();

    await interaction.click(screen.getByRole('button', { name: '删除分类：缺陷问题' }));
    dialog = screen.getByRole('dialog', { name: '删除分类' });
    expect(await within(dialog).findByText(/有 3 项任务正在使用该分类/)).toBeTruthy();
    expect(getCategoryDeleteImpact).toHaveBeenCalledWith('7', 'c2');
    await interaction.click(within(dialog).getByRole('button', { name: '确认删除' }));
    await waitFor(() => expect(deleteCategory).toHaveBeenCalledWith('7', 'c2'));
    expect(await screen.findByText('已删除分类“缺陷问题”，3 项任务已变为未分类。')).toBeTruthy();
    expect(changed).toHaveBeenCalled();
  });

  it('影响范围获取失败时不执行删除，并允许重试', async () => {
    const getCategoryDeleteImpact = vi.fn()
      .mockRejectedValueOnce(new Error('影响范围暂不可用'))
      .mockResolvedValueOnce({ category_id: 'c2', name: '缺陷问题', task_count: 0 });
    const deleteCategory = vi.fn(async () => undefined);
    const api = makeApi({ getCategoryDeleteImpact, deleteCategory });
    const interaction = userEvent.setup();
    render(<ProjectCategoriesPanel api={api} projectId="7" canManage archived={false} onSessionExpired={vi.fn()} />);
    await screen.findByText('缺陷问题');
    await interaction.click(screen.getByRole('button', { name: '删除分类：缺陷问题' }));
    const dialog = screen.getByRole('dialog', { name: '删除分类' });
    expect((await within(dialog).findByRole('alert')).textContent).toContain('影响范围暂不可用');
    expect(within(dialog).getByRole('button', { name: '确认删除' }).hasAttribute('disabled')).toBe(true);
    await interaction.click(within(dialog).getByRole('button', { name: '重试' }));
    expect(await within(dialog).findByText(/当前没有任务使用该分类/)).toBeTruthy();
    await interaction.click(within(dialog).getByRole('button', { name: '确认删除' }));
    await waitFor(() => expect(deleteCategory).toHaveBeenCalledWith('7', 'c2'));
  });

  it('普通成员和归档项目只读展示分类，不提供管理操作', async () => {
    const api = makeApi();
    render(<ProjectCategoriesPanel api={api} projectId="7" canManage={false} archived={false} onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('功能需求')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /添加分类|编辑分类|删除分类/ })).toBeNull();
    expect(screen.getByText('仅项目管理员可以新增、重命名或删除分类。')).toBeTruthy();
    cleanup();
    render(<ProjectCategoriesPanel api={api} projectId="7" canManage archived onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('缺陷问题')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /添加分类|编辑分类|删除分类/ })).toBeNull();
    expect(screen.getByText('项目已归档，分类仅供查看。')).toBeTruthy();
  });
});
