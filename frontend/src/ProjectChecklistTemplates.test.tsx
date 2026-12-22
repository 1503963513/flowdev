// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import ProjectChecklistTemplates, { SystemChecklistTemplates } from './ProjectChecklistTemplates';
import { ApiError, ChecklistTemplate, ChecklistTemplateInput, ProjectsApi } from './api';

const system: ChecklistTemplate = {
  id: '9', scope: 'system', project_id: null, title: '开发团队', version: 3,
  items: ['明确需求', '完成开发', '自测通过', '代码审查', '更新相关文档'].map((title, position) => ({ id: `s${position}`, title, position })),
  updated_at: '2026-12-21T08:00:00Z',
};
const project: ChecklistTemplate = {
  id: '19', scope: 'project', project_id: '7', title: '发布前检查', version: 2,
  items: [{ id: 'p0', title: '确认版本号', position: 0 }, { id: 'p1', title: '通知值班人员', position: 1 }],
};

function templateFromInput(id: string, input: ChecklistTemplateInput, version = 1, scope: 'system' | 'project' = 'project'): ChecklistTemplate {
  return { id, scope, project_id: scope === 'project' ? '7' : null, title: input.title, version, items: input.items.map((title, position) => ({ id: `${id}-${position}-${version}`, title, position })), updated_at: '2026-12-21T10:00:00Z' };
}

function makeApi(overrides: Partial<ProjectsApi> = {}): ProjectsApi {
  return {
    listSystemChecklistTemplates: vi.fn(async () => [system]),
    listProjectChecklistTemplates: vi.fn(async () => [project]),
    createSystemChecklistTemplate: vi.fn(), updateSystemChecklistTemplate: vi.fn(), deleteSystemChecklistTemplate: vi.fn(async () => undefined),
    createProjectChecklistTemplate: vi.fn(), updateProjectChecklistTemplate: vi.fn(), deleteProjectChecklistTemplate: vi.fn(async () => undefined), copySystemChecklistTemplate: vi.fn(),
    ...overrides,
  } as unknown as ProjectsApi;
}

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe('项目检查清单模板管理', () => {
  it('成员可加载和预览系统与项目模板，但没有管理及复制入口', async () => {
    const user = userEvent.setup();
    const api = makeApi();
    render(<ProjectChecklistTemplates api={api} projectId="7" canManage={false} archived={false} isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('开发团队')).toBeTruthy();
    expect(screen.getByText('发布前检查')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /编辑模板/ })).toBeNull();
    expect(screen.queryByRole('button', { name: /删除模板/ })).toBeNull();
    expect(screen.queryByRole('button', { name: /复制到项目/ })).toBeNull();
    expect(screen.queryByRole('button', { name: '新建项目模板' })).toBeNull();
    await user.click(screen.getByRole('button', { name: '预览模板：开发团队' }));
    const dialog = screen.getByRole('dialog', { name: '开发团队' });
    const items = within(dialog).getAllByRole('listitem').map(item => item.querySelector('p')?.textContent);
    expect(items).toEqual(['明确需求', '完成开发', '自测通过', '代码审查', '更新相关文档']);
    await user.click(within(dialog).getByRole('button', { name: '关闭模板预览' }));
    expect(screen.queryByRole('dialog', { name: '开发团队' })).toBeNull();
  });

  it('项目管理员可复制系统模板，新建、重排、改名并确认删除项目模板', async () => {
    const user = userEvent.setup();
    let projectItems = [project];
    const listProjectChecklistTemplates = vi.fn(async () => projectItems.map(item => structuredClone(item)));
    const copySystemChecklistTemplate = vi.fn(async (_projectId: string, sourceId: string, version: number) => {
      expect([sourceId, version]).toEqual(['9', 3]);
      const copied = structuredClone(system); copied.id = '29'; copied.scope = 'project'; copied.project_id = '7'; copied.version = 1; copied.title = '开发团队（项目副本）';
      projectItems = [...projectItems, copied]; return structuredClone(copied);
    });
    const createProjectChecklistTemplate = vi.fn(async (_projectId: string, input: ChecklistTemplateInput) => { const created = templateFromInput('30', input); projectItems = [...projectItems, created]; return structuredClone(created); });
    const updateProjectChecklistTemplate = vi.fn(async (_projectId: string, id: string, input: ChecklistTemplateInput) => { const updated = templateFromInput(id, input, (input.version ?? 0) + 1); projectItems = projectItems.map(item => item.id === id ? updated : item); return structuredClone(updated); });
    const deleteProjectChecklistTemplate = vi.fn(async (_projectId: string, id: string, version: number) => { expect(version).toBe(2); projectItems = projectItems.filter(item => item.id !== id); });
    const api = makeApi({ listProjectChecklistTemplates, copySystemChecklistTemplate, createProjectChecklistTemplate, updateProjectChecklistTemplate, deleteProjectChecklistTemplate });
    render(<ProjectChecklistTemplates api={api} projectId="7" canManage archived={false} isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    await screen.findByText('发布前检查');

    await user.click(screen.getByRole('button', { name: '复制到项目：开发团队' }));
    await waitFor(() => expect(copySystemChecklistTemplate).toHaveBeenCalledWith('7', '9', 3));
    expect(await screen.findByText('开发团队（项目副本）')).toBeTruthy();
    expect(screen.getByRole('status').textContent).toContain('复制为项目模板');

    await user.click(screen.getByRole('button', { name: '新建项目模板' }));
    let dialog = screen.getByRole('dialog', { name: '新建项目模板' });
    await user.type(within(dialog).getByLabelText('模板名称'), '版本发布检查');
    await user.type(within(dialog).getByLabelText('模板检查项 1'), '打包');
    await user.click(within(dialog).getByRole('button', { name: '添加检查项' }));
    await user.type(within(dialog).getByLabelText('模板检查项 2'), '发布');
    await user.click(within(dialog).getByRole('button', { name: '上移模板检查项 2' }));
    await user.click(within(dialog).getByRole('button', { name: '创建模板' }));
    await waitFor(() => expect(createProjectChecklistTemplate).toHaveBeenCalledWith('7', { title: '版本发布检查', items: ['发布', '打包'] }));
    expect(await screen.findByText('版本发布检查')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '编辑模板：版本发布检查' }));
    dialog = screen.getByRole('dialog', { name: '编辑项目模板' });
    expect((within(dialog).getByLabelText('模板检查项 1') as HTMLInputElement).value).toBe('发布');
    const titleInput = within(dialog).getByLabelText('模板名称');
    await user.clear(titleInput); await user.type(titleInput, '上线检查');
    await user.click(within(dialog).getByRole('button', { name: '保存模板' }));
    await waitFor(() => expect(updateProjectChecklistTemplate).toHaveBeenCalledWith('7', '30', { title: '上线检查', items: ['发布', '打包'], version: 1 }));
    expect(await screen.findByText('上线检查')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '删除模板：上线检查' }));
    dialog = screen.getByRole('dialog', { name: '删除模板' });
    expect(within(dialog).getByText(/不会影响/)).toBeTruthy();
    expect(deleteProjectChecklistTemplate).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole('button', { name: '取消' }));
    expect(screen.queryByRole('dialog', { name: '删除模板' })).toBeNull();
    await user.click(screen.getByRole('button', { name: '删除模板：上线检查' }));
    dialog = screen.getByRole('dialog', { name: '删除模板' });
    await user.click(within(dialog).getByRole('button', { name: '确认删除模板' }));
    await waitFor(() => expect(deleteProjectChecklistTemplate).toHaveBeenCalledWith('7', '30', 2));
    await waitFor(() => expect(screen.queryByText('上线检查')).toBeNull());
    expect(screen.getByRole('status').textContent).toContain('已生成的检查清单不受影响');
  });

  it('系统管理员可维护全局模板；归档项目禁用项目模板写操作和复制', async () => {
    const user = userEvent.setup();
    const updateSystemChecklistTemplate = vi.fn(async (_id: string, input: ChecklistTemplateInput) => templateFromInput('9', input, 4, 'system'));
    const deleteSystemChecklistTemplate = vi.fn(async () => undefined);
    const api = makeApi({ updateSystemChecklistTemplate, deleteSystemChecklistTemplate });
    render(<ProjectChecklistTemplates api={api} projectId="7" canManage archived isSystemAdmin onSessionExpired={vi.fn()} />);
    await screen.findByText('开发团队');
    expect(screen.queryByRole('button', { name: '新建项目模板' })).toBeNull();
    expect(screen.queryByRole('button', { name: /复制到项目/ })).toBeNull();
    expect(screen.getByText(/项目已归档，不能新建、修改、删除或复制项目模板/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: '编辑模板：发布前检查' })).toBeNull();
    await user.click(screen.getByRole('button', { name: '编辑模板：开发团队' }));
    let dialog = screen.getByRole('dialog', { name: '编辑系统模板' });
    await user.click(within(dialog).getByRole('button', { name: '添加检查项' }));
    await user.type(within(dialog).getByLabelText('模板检查项 6'), '观察发布');
    await user.click(within(dialog).getByRole('button', { name: '保存模板' }));
    await waitFor(() => expect(updateSystemChecklistTemplate).toHaveBeenCalledWith('9', expect.objectContaining({ title: '开发团队', version: 3, items: expect.arrayContaining(['观察发布']) })));
    await screen.findByText('开发团队');
    await user.click(screen.getByRole('button', { name: '删除模板：开发团队' }));
    dialog = screen.getByRole('dialog', { name: '删除模板' });
    await user.click(within(dialog).getByRole('button', { name: '确认删除模板' }));
    await waitFor(() => expect(deleteSystemChecklistTemplate).toHaveBeenCalledWith('9', 3));
  });

  it('部分列表加载失败时保留可用模板，并可重试项目列表', async () => {
    const user = userEvent.setup();
    const listProjectChecklistTemplates = vi.fn().mockRejectedValueOnce(new Error('项目模板暂时不可用')).mockResolvedValueOnce([project]);
    render(<ProjectChecklistTemplates api={makeApi({ listProjectChecklistTemplates })} projectId="7" canManage archived={false} isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('开发团队')).toBeTruthy();
    expect((await screen.findByRole('alert')).textContent).toContain('项目模板暂时不可用');
    await user.click(screen.getByRole('button', { name: '重新加载' }));
    expect(await screen.findByText('发布前检查')).toBeTruthy();
    expect(listProjectChecklistTemplates).toHaveBeenCalledTimes(2);
  });
});

describe('全局系统模板管理与编辑限制', () => {
  it('系统管理员无需进入项目即可创建、修改和确认删除系统模板', async () => {
    const user = userEvent.setup();
    let items = [structuredClone(system)];
    const listSystemChecklistTemplates = vi.fn(async () => items.map(item => structuredClone(item)));
    const createSystemChecklistTemplate = vi.fn(async (input: ChecklistTemplateInput) => {
      const created = templateFromInput('42', input, 1, 'system');
      items = [...items, created];
      return structuredClone(created);
    });
    const updateSystemChecklistTemplate = vi.fn(async (id: string, input: ChecklistTemplateInput) => {
      const updated = templateFromInput(id, input, (input.version ?? 0) + 1, 'system');
      items = items.map(item => item.id === id ? updated : item);
      return structuredClone(updated);
    });
    const deleteSystemChecklistTemplate = vi.fn(async (id: string, version: number) => {
      expect(version).toBe(2);
      items = items.filter(item => item.id !== id);
    });
    const api = makeApi({
      listSystemChecklistTemplates, createSystemChecklistTemplate,
      updateSystemChecklistTemplate, deleteSystemChecklistTemplate,
    });
    render(<SystemChecklistTemplates api={api} onSessionExpired={vi.fn()} />);
    expect(await screen.findByText('开发团队')).toBeTruthy();
    expect(screen.queryByText('发布前检查')).toBeNull();
    expect(listSystemChecklistTemplates).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: '新建系统模板' }));
    let dialog = screen.getByRole('dialog', { name: '新建系统模板' });
    await user.type(within(dialog).getByLabelText('模板名称'), '版本发布检查');
    await user.type(within(dialog).getByLabelText('模板检查项 1'), '打包并通知');
    await user.click(within(dialog).getByRole('button', { name: '添加检查项' }));
    await user.type(within(dialog).getByLabelText('模板检查项 2'), '观察发布');
    await user.click(within(dialog).getByRole('button', { name: '创建模板' }));
    await waitFor(() => expect(createSystemChecklistTemplate).toHaveBeenCalledWith({ title: '版本发布检查', items: ['打包并通知', '观察发布'] }));
    expect(await screen.findByText('版本发布检查')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '编辑模板：版本发布检查' }));
    dialog = screen.getByRole('dialog', { name: '编辑系统模板' });
    const titleInput = within(dialog).getByLabelText('模板名称');
    await user.clear(titleInput);
    await user.type(titleInput, '发布前检查');
    await user.click(within(dialog).getByRole('button', { name: '保存模板' }));
    await waitFor(() => expect(updateSystemChecklistTemplate).toHaveBeenCalledWith('42', { title: '发布前检查', items: ['打包并通知', '观察发布'], version: 1 }));
    expect(await screen.findByText('发布前检查')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '删除模板：发布前检查' }));
    dialog = screen.getByRole('dialog', { name: '删除模板' });
    expect(within(dialog).getByText(/不会影响/)).toBeTruthy();
    expect(deleteSystemChecklistTemplate).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole('button', { name: '确认删除模板' }));
    await waitFor(() => expect(deleteSystemChecklistTemplate).toHaveBeenCalledWith('42', 2));
    await waitFor(() => expect(screen.queryByText('发布前检查')).toBeNull());
  });

  it('模板名称最多 200 字符，检查项可保存至 500 字符', async () => {
    const user = userEvent.setup();
    const longItem = '检查项'.repeat(67);
    expect([...longItem]).toHaveLength(201);
    const createProjectChecklistTemplate = vi.fn(async (_projectId: string, input: ChecklistTemplateInput) => templateFromInput('50', input, 1, 'project'));
    render(<ProjectChecklistTemplates api={makeApi({ createProjectChecklistTemplate })} projectId="7" canManage archived={false} isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    await screen.findByText('发布前检查');
    await user.click(screen.getByRole('button', { name: '新建项目模板' }));
    const dialog = screen.getByRole('dialog', { name: '新建项目模板' });
    const titleInput = within(dialog).getByLabelText('模板名称');
    const itemInput = within(dialog).getByLabelText('模板检查项 1');
    expect(titleInput.getAttribute('maxlength')).toBe('200');
    expect(itemInput.getAttribute('maxlength')).toBe('500');
    await user.type(titleInput, '长检查项模板');
    fireEvent.change(itemInput, { target: { value: longItem } });
    await user.click(within(dialog).getByRole('button', { name: '创建模板' }));
    await waitFor(() => expect(createProjectChecklistTemplate).toHaveBeenCalledWith('7', { title: '长检查项模板', items: [longItem] }));
  });

  it('项目模板编辑遇到版本冲突后刷新列表，重新打开时提交最新版本', async () => {
    const user = userEvent.setup();
    let current = structuredClone(project);
    const listProjectChecklistTemplates = vi.fn(async () => [structuredClone(current)]);
    const updateProjectChecklistTemplate = vi.fn(async (_projectId: string, id: string, input: ChecklistTemplateInput) => {
      if (input.version === 2) {
        current = templateFromInput(id, { title: '发布前检查（新版）', items: ['确认版本号', '通知值班人员'] }, 3, 'project');
        throw new ApiError('检查清单模板已被其他人更新，请刷新后重试。', 409, 'checklist_template_conflict');
      }
      current = templateFromInput(id, input, (input.version ?? 0) + 1, 'project');
      return structuredClone(current);
    });
    const api = makeApi({ listProjectChecklistTemplates, updateProjectChecklistTemplate });
    render(<ProjectChecklistTemplates api={api} projectId="7" canManage archived={false} isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    await screen.findByText('发布前检查');
    expect(listProjectChecklistTemplates).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: '编辑模板：发布前检查' }));
    let dialog = screen.getByRole('dialog', { name: '编辑项目模板' });
    const titleInput = within(dialog).getByLabelText('模板名称');
    await user.clear(titleInput);
    await user.type(titleInput, '本地修改');
    await user.click(within(dialog).getByRole('button', { name: '保存模板' }));
    await waitFor(() => expect(updateProjectChecklistTemplate).toHaveBeenCalledWith('7', '19', { title: '本地修改', items: ['确认版本号', '通知值班人员'], version: 2 }));
    expect(within(dialog).getByRole('alert').textContent).toContain('列表正在重新加载');
    await waitFor(() => expect(listProjectChecklistTemplates).toHaveBeenCalledTimes(2));
    expect(await screen.findByText('发布前检查（新版）')).toBeTruthy();

    await user.click(within(dialog).getByRole('button', { name: '取消' }));
    await user.click(screen.getByRole('button', { name: '编辑模板：发布前检查（新版）' }));
    dialog = screen.getByRole('dialog', { name: '编辑项目模板' });
    const refreshedTitleInput = within(dialog).getByLabelText('模板名称');
    expect((refreshedTitleInput as HTMLInputElement).value).toBe('发布前检查（新版）');
    await user.clear(refreshedTitleInput);
    await user.type(refreshedTitleInput, '最终版本');
    await user.click(within(dialog).getByRole('button', { name: '保存模板' }));
    await waitFor(() => expect(updateProjectChecklistTemplate).toHaveBeenLastCalledWith('7', '19', { title: '最终版本', items: ['确认版本号', '通知值班人员'], version: 3 }));
    expect(await screen.findByText('最终版本')).toBeTruthy();
  });

  it('项目模板删除遇到版本冲突会刷新列表并允许按最新版本重新确认', async () => {
    const user = userEvent.setup();
    let current: ChecklistTemplate | null = structuredClone(project);
    let staleOnce = true;
    const listProjectChecklistTemplates = vi.fn(async () => current ? [structuredClone(current)] : []);
    const deleteProjectChecklistTemplate = vi.fn(async (_projectId: string, id: string, version: number) => {
      if (staleOnce) {
        staleOnce = false;
        current = templateFromInput(id, { title: '发布前检查（新版）', items: ['确认版本号', '通知值班人员'] }, 3, 'project');
        throw new ApiError('检查清单模板已被其他人更新，请刷新后重试。', 409, 'checklist_template_conflict');
      }
      expect(version).toBe(3);
      current = null;
    });
    const api = makeApi({ listProjectChecklistTemplates, deleteProjectChecklistTemplate });
    render(<ProjectChecklistTemplates api={api} projectId="7" canManage archived={false} isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    await screen.findByText('发布前检查');

    await user.click(screen.getByRole('button', { name: '删除模板：发布前检查' }));
    let dialog = screen.getByRole('dialog', { name: '删除模板' });
    await user.click(within(dialog).getByRole('button', { name: '确认删除模板' }));
    await waitFor(() => expect(deleteProjectChecklistTemplate).toHaveBeenCalledWith('7', '19', 2));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '删除模板' })).toBeNull());
    expect((await screen.findByRole('alert')).textContent).toContain('列表正在重新加载');
    await waitFor(() => expect(listProjectChecklistTemplates).toHaveBeenCalledTimes(2));
    expect(await screen.findByText('发布前检查（新版）')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '删除模板：发布前检查（新版）' }));
    dialog = screen.getByRole('dialog', { name: '删除模板' });
    await user.click(within(dialog).getByRole('button', { name: '确认删除模板' }));
    await waitFor(() => expect(deleteProjectChecklistTemplate).toHaveBeenLastCalledWith('7', '19', 3));
    await waitFor(() => expect(screen.queryByText('发布前检查（新版）')).toBeNull());
    expect(screen.getByRole('status').textContent).toContain('已生成的检查清单不受影响');
  });

  it('全局系统模板删除遇到已被删除的响应时关闭确认框、刷新列表并提示', async () => {
    const user = userEvent.setup();
    let current: ChecklistTemplate | null = structuredClone(system);
    const listSystemChecklistTemplates = vi.fn(async () => current ? [structuredClone(current)] : []);
    const deleteSystemChecklistTemplate = vi.fn(async (id: string, version: number) => {
      expect([id, version]).toEqual(['9', 3]);
      current = null;
      throw new ApiError('模板不存在或已被删除。', 404);
    });
    const api = makeApi({ listSystemChecklistTemplates, deleteSystemChecklistTemplate });
    render(<SystemChecklistTemplates api={api} onSessionExpired={vi.fn()} />);
    await screen.findByText('开发团队');

    await user.click(screen.getByRole('button', { name: '删除模板：开发团队' }));
    let dialog = screen.getByRole('dialog', { name: '删除模板' });
    await user.click(within(dialog).getByRole('button', { name: '确认删除模板' }));
    await waitFor(() => expect(deleteSystemChecklistTemplate).toHaveBeenCalledWith('9', 3));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '删除模板' })).toBeNull());
    expect((await screen.findByRole('alert')).textContent).toContain('列表正在重新加载');
    await waitFor(() => expect(listSystemChecklistTemplates).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.queryByText('开发团队')).toBeNull());
    expect(screen.getByText('暂无系统模板。')).toBeTruthy();
  });
});
