// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import ProjectLabelsPanel from './ProjectLabels';
import { ApiError, ProjectLabel, ProjectsApi } from './api';

const initialLabels: ProjectLabel[] = [
  { id: 'l1', project_id: '7', name: '紧急跟进', task_count: 2 },
  { id: 'l2', project_id: '7', name: '需回归', task_count: 0 },
];

function makeApi(overrides: Partial<ProjectsApi> = {}): ProjectsApi {
  return {
    listLabels: vi.fn(async () => initialLabels),
    addLabel: vi.fn(async (_projectId: string, input: { name: string }) => ({ id: 'l3', project_id: '7', name: input.name, task_count: 0 })),
    updateLabel: vi.fn(async (_projectId: string, labelId: string, input: { name: string }) => ({ id: labelId, project_id: '7', name: input.name, task_count: 2 })),
    getLabelDeleteImpact: vi.fn(async (_projectId: string, labelId: string) => ({ label_id: labelId, name: '需回归', task_count: 3 })),
    deleteLabel: vi.fn(async () => undefined),
    ...overrides,
  } as unknown as ProjectsApi;
}

describe('项目标签管理', () => {
  afterEach(() => { cleanup(); vi.clearAllMocks(); });

  it('展示标签与使用数量，加载失败后可重试', async () => {
    const listLabels = vi.fn()
      .mockRejectedValueOnce(new Error('网络暂时不可用'))
      .mockResolvedValueOnce(initialLabels);
    const api = makeApi({ listLabels });
    const interaction = userEvent.setup();
    render(<ProjectLabelsPanel api={api} projectId="7" canManage archived={false} onSessionExpired={vi.fn()} />);

    expect((await screen.findByRole('alert')).textContent).toContain('网络暂时不可用');
    await interaction.click(screen.getByRole('button', { name: '重新加载' }));
    expect(await screen.findByText('紧急跟进')).toBeTruthy();
    expect(screen.getByText('2 项任务正在使用')).toBeTruthy();
    expect(screen.getByText('尚未用于任务')).toBeTruthy();
    expect(screen.getByRole('button', { name: '编辑标签：紧急跟进' })).toBeTruthy();
  });

  it('没有预置标签时提示管理员创建，普通成员不显示管理入口', async () => {
    const listLabels = vi.fn(async () => []);
    const api = makeApi({ listLabels });
    const view = render(<ProjectLabelsPanel api={api} projectId="7" canManage archived={false} onSessionExpired={vi.fn()} />);
    expect(await screen.findByText(/项目还没有标签。添加标签后/)).toBeTruthy();
    expect(screen.getByRole('button', { name: '添加标签' })).toBeTruthy();
    view.unmount();
    render(<ProjectLabelsPanel api={api} projectId="7" canManage={false} archived={false} onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('项目还没有标签。')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /添加标签|编辑标签|删除标签/ })).toBeNull();
  });

  it('管理员可添加、重命名标签，并在删除前看到受影响任务数量', async () => {
    let items = [...initialLabels];
    const listLabels = vi.fn(async () => items.map(item => ({ ...item })));
    const addLabel = vi.fn(async (_projectId: string, input: { name: string }) => {
      const next = { id: 'l3', project_id: '7', name: input.name, task_count: 0 };
      items = [...items, next];
      return next;
    });
    const updateLabel = vi.fn(async (_projectId: string, labelId: string, input: { name: string }) => {
      items = items.map(item => item.id === labelId ? { ...item, name: input.name } : item);
      return items.find(item => item.id === labelId)!;
    });
    const getLabelDeleteImpact = vi.fn(async () => ({ label_id: 'l2', name: '需回归', task_count: 3 }));
    const deleteLabel = vi.fn(async (_projectId: string, labelId: string) => {
      items = items.filter(item => item.id !== labelId);
    });
    const changed = vi.fn();
    const api = makeApi({ listLabels, addLabel, updateLabel, getLabelDeleteImpact, deleteLabel });
    const interaction = userEvent.setup();
    render(<ProjectLabelsPanel api={api} projectId="7" canManage archived={false} onChanged={changed} onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('紧急跟进')).toBeTruthy();

    await interaction.click(screen.getByRole('button', { name: '添加标签' }));
    let dialog = screen.getByRole('dialog', { name: '添加标签' });
    await interaction.type(within(dialog).getByLabelText('标签名称'), ' 客户反馈 ');
    await interaction.click(within(dialog).getByRole('button', { name: '添加标签' }));
    await waitFor(() => expect(addLabel).toHaveBeenCalledWith('7', { name: '客户反馈' }));
    expect(await screen.findByText('已添加标签“客户反馈”。')).toBeTruthy();
    expect(await screen.findByText('客户反馈')).toBeTruthy();

    await interaction.click(screen.getByRole('button', { name: '编辑标签：紧急跟进' }));
    dialog = screen.getByRole('dialog', { name: '编辑标签' });
    const nameInput = within(dialog).getByLabelText('标签名称');
    expect((nameInput as HTMLInputElement).value).toBe('紧急跟进');
    await interaction.clear(nameInput);
    await interaction.type(nameInput, '优先处理');
    await interaction.click(within(dialog).getByRole('button', { name: '保存标签' }));
    await waitFor(() => expect(updateLabel).toHaveBeenCalledWith('7', 'l1', { name: '优先处理' }));
    expect(await screen.findByText('标签已重命名为“优先处理”。')).toBeTruthy();
    expect(await screen.findByText('优先处理')).toBeTruthy();

    await interaction.click(screen.getByRole('button', { name: '删除标签：需回归' }));
    dialog = screen.getByRole('dialog', { name: '删除标签' });
    expect(await within(dialog).findByText(/有 3 项任务正在使用该标签/)).toBeTruthy();
    expect(within(dialog).getByText(/其他标签不受影响/)).toBeTruthy();
    expect(getLabelDeleteImpact).toHaveBeenCalledWith('7', 'l2');
    await interaction.click(within(dialog).getByRole('button', { name: '确认删除' }));
    await waitFor(() => expect(deleteLabel).toHaveBeenCalledWith('7', 'l2'));
    expect(await screen.findByText('已删除标签“需回归”，3 项任务已移除该标签。')).toBeTruthy();
    expect(changed).toHaveBeenCalled();
  });

  it('重名冲突保留编辑内容并提示错误', async () => {
    const addLabel = vi.fn(async () => { throw new ApiError('同一项目中已存在同名标签。', 409, 'duplicate'); });
    const api = makeApi({ addLabel });
    const interaction = userEvent.setup();
    render(<ProjectLabelsPanel api={api} projectId="7" canManage archived={false} onSessionExpired={vi.fn()} />);
    await screen.findByText('紧急跟进');
    await interaction.click(screen.getByRole('button', { name: '添加标签' }));
    const dialog = screen.getByRole('dialog', { name: '添加标签' });
    await interaction.type(within(dialog).getByLabelText('标签名称'), '紧急跟进');
    await interaction.click(within(dialog).getByRole('button', { name: '添加标签' }));
    expect((await within(dialog).findByRole('alert')).textContent).toContain('同名标签');
    expect((within(dialog).getByLabelText('标签名称') as HTMLInputElement).value).toBe('紧急跟进');
  });

  it('影响范围获取失败时不执行删除，并允许重试', async () => {
    const getLabelDeleteImpact = vi.fn()
      .mockRejectedValueOnce(new Error('影响范围暂不可用'))
      .mockResolvedValueOnce({ label_id: 'l2', name: '需回归', task_count: 0 });
    const deleteLabel = vi.fn(async () => undefined);
    const api = makeApi({ getLabelDeleteImpact, deleteLabel });
    const interaction = userEvent.setup();
    render(<ProjectLabelsPanel api={api} projectId="7" canManage archived={false} onSessionExpired={vi.fn()} />);
    await screen.findByText('需回归');
    await interaction.click(screen.getByRole('button', { name: '删除标签：需回归' }));
    const dialog = screen.getByRole('dialog', { name: '删除标签' });
    expect((await within(dialog).findByRole('alert')).textContent).toContain('影响范围暂不可用');
    expect(within(dialog).getByRole('button', { name: '确认删除' }).hasAttribute('disabled')).toBe(true);
    await interaction.click(within(dialog).getByRole('button', { name: '重试' }));
    expect(await within(dialog).findByText(/当前没有任务使用该标签/)).toBeTruthy();
    await interaction.click(within(dialog).getByRole('button', { name: '确认删除' }));
    await waitFor(() => expect(deleteLabel).toHaveBeenCalledWith('7', 'l2'));
  });

  it('普通成员和归档项目只读展示标签，不提供管理操作', async () => {
    const api = makeApi();
    render(<ProjectLabelsPanel api={api} projectId="7" canManage={false} archived={false} onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('紧急跟进')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /添加标签|编辑标签|删除标签/ })).toBeNull();
    expect(screen.getByText('仅项目管理员可以新增、重命名或删除标签。')).toBeTruthy();
    cleanup();
    render(<ProjectLabelsPanel api={api} projectId="7" canManage archived onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('需回归')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /添加标签|编辑标签|删除标签/ })).toBeNull();
    expect(screen.getByText('项目已归档，标签仅供查看。')).toBeTruthy();
  });
});
