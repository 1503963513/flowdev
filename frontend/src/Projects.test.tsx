// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import Projects from './Projects';
import { ApiError, ManagedUser, Project, ProjectActivityPage, ProjectDetail, ProjectMember, ProjectsApi } from './api';

const project: Project = {
  id: '7', name: '项目甲', description: '原有项目描述', archived: false,
  is_project_admin: true, can_manage: true, member_count: 2, repository_count: 1, unfinished_task_count: 0,
  created_at: '2026-12-17T08:00:00Z', updated_at: '2026-12-17T09:00:00Z',
};
const adminMember: ProjectMember = {
  user_id: '1', username: 'admin', display_name: '王管理', account_active: true,
  is_system_admin: true, project_role: 'project_admin', active: true,
};
const alice: ProjectMember = {
  user_id: '8', username: 'alice', display_name: '李四', account_active: true,
  is_system_admin: false, project_role: 'member', active: true,
};
const david: ProjectMember = {
  user_id: '9', username: 'david', display_name: '老周', account_active: false,
  is_system_admin: false, project_role: 'member', active: false,
};
const candidate: ManagedUser = { id: '50', username: 'carol', display_name: '赵六', active: true, is_system_admin: false };
const emptyActivity: ProjectActivityPage = { items: [], total: 0, page: 1, page_size: 20 };
const page = (items: Project[]) => ({ items, total: items.length, page: 1, page_size: 12 });

function makeApi(overrides: Partial<ProjectsApi> = {}): ProjectsApi {
  return {
    listProjects: vi.fn(async () => page([])),
    createProject: vi.fn(),
    getProject: vi.fn(async () => ({ project, members: [adminMember, alice], repositories: [] })),
    updateProject: vi.fn(async () => project),
    archiveProject: vi.fn(async () => ({ ...project, archived: true })),
    restoreProject: vi.fn(async () => ({ ...project, archived: false })),
    listMembers: vi.fn(async () => [adminMember, alice]),
    addMember: vi.fn(async (): Promise<ProjectMember> => ({ user_id: candidate.id, username: candidate.username, display_name: candidate.display_name, account_active: true, is_system_admin: false, project_role: 'member', active: true })),
    updateMember: vi.fn(async (_projectId: string, _userId: string, role: 'member' | 'project_admin') => ({ ...alice, project_role: role })),
    removeMember: vi.fn(async () => undefined),
    addRepository: vi.fn(async (_projectId: string, input) => ({ id: 'r1', project_id: project.id, ...input })),
    updateRepository: vi.fn(async (_projectId: string, repositoryId: string, input) => ({ id: repositoryId, project_id: project.id, name: input.name ?? '', url: input.url ?? '' })),
    deleteRepository: vi.fn(async () => undefined),
    listCategories: vi.fn(async () => []),
    addCategory: vi.fn(async (_projectId: string, input: { name: string }) => ({ id: 'c-new', project_id: project.id, name: input.name, task_count: 0 })),
    updateCategory: vi.fn(async (_projectId: string, categoryId: string, input: { name: string }) => ({ id: categoryId, project_id: project.id, name: input.name, task_count: 0 })),
    getCategoryDeleteImpact: vi.fn(async (_projectId: string, categoryId: string) => ({ category_id: categoryId, name: '功能需求', task_count: 0 })),
    deleteCategory: vi.fn(async () => undefined),
    listLabels: vi.fn(async () => []),
    addLabel: vi.fn(async (_projectId: string, input: { name: string }) => ({ id: 'l-new', project_id: project.id, name: input.name, task_count: 0 })),
    updateLabel: vi.fn(async (_projectId: string, labelId: string, input: { name: string }) => ({ id: labelId, project_id: project.id, name: input.name, task_count: 0 })),
    getLabelDeleteImpact: vi.fn(async (_projectId: string, labelId: string) => ({ label_id: labelId, name: '紧急跟进', task_count: 0 })),
    deleteLabel: vi.fn(async () => undefined),
    listSystemChecklistTemplates: vi.fn(async () => []),
    createSystemChecklistTemplate: vi.fn(),
    updateSystemChecklistTemplate: vi.fn(),
    deleteSystemChecklistTemplate: vi.fn(async () => undefined),
    listProjectChecklistTemplates: vi.fn(async () => []),
    createProjectChecklistTemplate: vi.fn(),
    updateProjectChecklistTemplate: vi.fn(),
    deleteProjectChecklistTemplate: vi.fn(async () => undefined),
    copySystemChecklistTemplate: vi.fn(),
    listActivity: vi.fn(async () => emptyActivity),
    searchUsers: vi.fn(async () => [{ id: '10', username: 'admin', display_name: '王管理', active: true, is_system_admin: true }]),
    searchMemberCandidates: vi.fn(async () => [candidate]),
    ...overrides,
  };
}

describe('项目空间', () => {
  afterEach(() => { cleanup(); vi.clearAllMocks(); });

  it('系统管理员创建项目前必须指定至少一名管理员，并进入新项目详情', async () => {
    const created: Project = { ...project, id: '20', name: '支付平台', description: '结算服务', is_project_admin: false, can_manage: true, member_count: 1, repository_count: 0 };
    let exists = false;
    const createProject = vi.fn(async () => { exists = true; return created; });
    const api = makeApi({
      listProjects: vi.fn(async () => page([])),
      searchUsers: vi.fn(async () => [{ id: '10', username: 'admin', display_name: '王管理', active: true, is_system_admin: true }]),
      createProject,
      getProject: vi.fn(async () => ({ project: created, members: exists ? [adminMember] : [], repositories: [] })),
    });
    const interaction = userEvent.setup();
    render(<Projects api={api} currentUserId="1" isSystemAdmin onSessionExpired={vi.fn()} />);
    await screen.findByText(/还没有项目/);
    await interaction.click(screen.getByRole('button', { name: '创建项目' }));
    const dialog = screen.getByRole('dialog');
    await interaction.type(within(dialog).getByLabelText('项目名称'), '支付平台');
    await interaction.type(within(dialog).getByLabelText('项目描述（可选）'), '结算服务');
    await interaction.click(within(dialog).getByRole('button', { name: '创建项目' }));
    expect(within(dialog).getByRole('alert').textContent).toContain('至少指定一名项目管理员');
    expect(createProject).not.toHaveBeenCalled();
    const choices = await within(dialog).findAllByRole('button', { name: /王管理/ });
    await interaction.click(choices[0]);
    await interaction.click(within(dialog).getByRole('button', { name: '创建项目' }));
    await waitFor(() => expect(createProject).toHaveBeenCalledWith({ name: '支付平台', description: '结算服务', admin_ids: ['10'], member_ids: [] }));
    expect(await screen.findByRole('heading', { name: '支付平台' })).toBeTruthy();
  });

  it('项目概览突出任务与成员，管理员按需打开仓库和成员管理', async () => {
    const repository = { id: 'r1', project_id: '7', name: '主仓库', url: 'https://git.example.com/team/main' };
    const updateMember = vi.fn(async (_projectId: string, userId: string, role: 'member' | 'project_admin') => {
      if (userId === '1' && role === 'member') throw new ApiError('每个项目至少保留一名有效项目管理员，请先指定替代者。', 409, 'last_project_admin');
      return { ...alice, project_role: role };
    });
    const api = makeApi({
      listProjects: vi.fn(async () => page([project])),
      getProject: vi.fn(async () => ({ project, members: [adminMember, alice, david], repositories: [repository] })),
      updateMember,
      searchMemberCandidates: vi.fn(async () => [candidate]),
      listActivity: vi.fn(async () => ({ items: [{ id: 'a1', actor_id: '1', actor_username: 'admin', actor_name: '王管理', action: 'project.member_added', details: { display_name: '老周', project_role: 'member' }, created_at: '2026-12-17T09:00:00Z' }], total: 1, page: 1, page_size: 20 })),
    });
    const interaction = userEvent.setup();
    render(<Projects api={api} currentUserId="1" isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    await screen.findByText('项目甲');
    expect(screen.queryByRole('button', { name: '创建项目' })).toBeNull();
    await interaction.click(screen.getByRole('button', { name: '查看项目：项目甲' }));
    expect(await screen.findByRole('heading', { name: '项目甲' })).toBeTruthy();
    const more = screen.getByRole('button', { name: '更多项目资料' });
    expect(screen.queryByText('原有项目描述')).toBeNull();
    await interaction.click(more);
    expect(screen.getByText('原有项目描述')).toBeTruthy();
    await interaction.keyboard('{Escape}');
    expect(document.activeElement).toBe(more);
    expect(screen.queryByText('原有项目描述')).toBeNull();
    expect(screen.getByLabelText('项目成员 3 人').textContent).toBe('王李老');
    expect(screen.getByText('3 位成员')).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByText('@admin')).toBeNull();
    expect(screen.queryByRole('link', { name: '打开仓库 ↗' })).toBeNull();
    expect(screen.getByText('查看变更记录').closest('details')?.open).toBe(false);

    await interaction.click(screen.getByRole('button', { name: '编辑项目资料' }));
    const nameInput = screen.getByLabelText('项目名称');
    await interaction.clear(nameInput);
    await interaction.type(nameInput, '项目甲改');
    const descriptionInput = screen.getByLabelText('项目描述');
    await interaction.clear(descriptionInput);
    await interaction.type(descriptionInput, '更新后的描述');
    await interaction.click(screen.getByRole('button', { name: '保存项目资料' }));
    await waitFor(() => expect(api.updateProject).toHaveBeenCalledWith('7', { name: '项目甲改', description: '更新后的描述' }));
    expect(await screen.findByText('项目资料已更新。')).toBeTruthy();

    const repositoryTrigger = screen.getByRole('button', { name: /^Git 仓库 1$/ });
    await interaction.click(repositoryTrigger);
    let drawer = screen.getByRole('dialog', { name: 'Git 仓库管理' });
    expect(document.activeElement).toBe(within(drawer).getByRole('button', { name: '关闭管理面板' }));
    expect(within(drawer).getByRole('link', { name: '打开仓库 ↗' }).getAttribute('href')).toBe('https://git.example.com/team/main');
    await interaction.click(within(drawer).getByRole('button', { name: '添加仓库' }));
    let dialog = screen.getByRole('dialog');
    await interaction.type(within(dialog).getByLabelText('仓库名称'), '新仓库');
    await interaction.type(within(dialog).getByLabelText('仓库链接'), 'ftp://git.example.com/repo');
    await interaction.click(within(dialog).getByRole('button', { name: '添加仓库' }));
    expect(within(dialog).getByRole('alert').textContent).toContain('HTTP 或 HTTPS');
    await interaction.clear(within(dialog).getByLabelText('仓库链接'));
    await interaction.type(within(dialog).getByLabelText('仓库链接'), 'https://git.example.com/team/new');
    await interaction.click(within(dialog).getByRole('button', { name: '添加仓库' }));
    await waitFor(() => expect(api.addRepository).toHaveBeenCalledWith('7', { name: '新仓库', url: 'https://git.example.com/team/new' }));
    expect(await screen.findByText('仓库已添加。')).toBeTruthy();

    await interaction.click(within(drawer).getByRole('button', { name: '关闭管理面板' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(repositoryTrigger);
    await interaction.click(screen.getByRole('button', { name: /^团队成员管理 3$/ }));
    drawer = screen.getByRole('dialog', { name: '团队成员管理' });
    expect(within(drawer).getByText(/@admin/)).toBeTruthy();
    expect(within(drawer).getByText('已停用')).toBeTruthy();
    expect(within(drawer).queryByRole('link', { name: '打开仓库 ↗' })).toBeNull();
    await interaction.click(within(drawer).getByRole('button', { name: '添加成员' }));
    dialog = screen.getByRole('dialog');
    const found = await within(dialog).findByRole('button', { name: /赵六/ });
    await interaction.click(found);
    await interaction.selectOptions(within(dialog).getByLabelText('项目角色'), 'project_admin');
    await interaction.click(within(dialog).getByRole('button', { name: '添加成员' }));
    await waitFor(() => expect(api.addMember).toHaveBeenCalledWith('7', { user_id: '50', project_role: 'project_admin' }));
    await waitFor(() => expect(api.searchMemberCandidates).toHaveBeenCalledWith('7', ''));

    await interaction.click(within(drawer).getByRole('button', { name: '设为项目管理员：李四' }));
    await waitFor(() => expect(updateMember).toHaveBeenCalledWith('7', '8', 'project_admin'));
    await interaction.click(within(drawer).getByRole('button', { name: '降为普通成员：王管理' }));
    dialog = screen.getByRole('dialog');
    await interaction.click(within(dialog).getByRole('button', { name: '确认降为成员' }));
    expect((await within(dialog).findByRole('alert')).textContent).toContain('至少保留一名有效项目管理员');
    expect(api.removeMember).not.toHaveBeenCalled();
    await interaction.click(within(dialog).getByRole('button', { name: '取消' }));

    await interaction.click(within(drawer).getByRole('button', { name: '关闭管理面板' }));
    await interaction.click(repositoryTrigger);
    drawer = screen.getByRole('dialog', { name: 'Git 仓库管理' });
    await interaction.click(within(drawer).getByRole('button', { name: '删除仓库：主仓库' }));
    dialog = screen.getByRole('dialog');
    await interaction.click(within(dialog).getByRole('button', { name: '确认删除' }));
    await waitFor(() => expect(api.deleteRepository).toHaveBeenCalledWith('7', 'r1'));
    expect(await screen.findByText('已删除仓库 主仓库。')).toBeTruthy();
    expect(api.searchUsers).not.toHaveBeenCalled();
  });

  it('普通成员只读查看仓库、成员和变更记录', async () => {
    const readOnly = { ...project, is_project_admin: false, can_manage: false };
    const api = makeApi({
      listProjects: vi.fn(async () => page([readOnly])),
      getProject: vi.fn(async () => ({
        project: readOnly, members: [adminMember, alice, david],
        repositories: [{ id: 'r1', project_id: '7', name: '主仓库', url: 'https://git.example.com/team/main' }, { id: 'r2', project_id: '7', name: '危险链接', url: 'javascript:alert(1)' }],
      })),
      listActivity: vi.fn(async () => ({ items: [{ id: 'a1', actor_id: '1', actor_username: 'admin', actor_name: '王管理', action: 'project.created', details: {}, created_at: '2026-12-17T09:00:00Z' }], total: 1, page: 1, page_size: 20 })),
    });
    const interaction = userEvent.setup();
    render(<Projects api={api} currentUserId="8" isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    await interaction.click(await screen.findByRole('button', { name: '查看项目：项目甲' }));
    expect(await screen.findByRole('heading', { name: '项目甲' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '创建项目' })).toBeNull();
    expect(screen.queryByRole('button', { name: '编辑项目资料' })).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('link', { name: '打开仓库 ↗' })).toBeNull();
    expect(screen.queryByText('仅查看')).toBeNull();
    await interaction.click(screen.getByRole('button', { name: /^Git 仓库 2$/ }));
    let drawer = screen.getByRole('dialog', { name: 'Git 仓库管理' });
    const link = within(drawer).getByRole('link', { name: '打开仓库 ↗' });
    expect(link.getAttribute('href')).toBe('https://git.example.com/team/main');
    expect(link.getAttribute('target')).toBe('_blank');
    expect(link.getAttribute('rel')).toContain('noopener');
    expect(within(drawer).getAllByRole('link', { name: '打开仓库 ↗' })).toHaveLength(1);
    expect(within(drawer).getByText('链接无效')).toBeTruthy();
    expect(within(drawer).queryByRole('button', { name: /添加仓库|编辑仓库|删除仓库/ })).toBeNull();
    await interaction.click(within(drawer).getByRole('button', { name: '关闭管理面板' }));
    await interaction.click(screen.getByRole('button', { name: /^团队成员管理 3$/ }));
    drawer = screen.getByRole('dialog', { name: '团队成员管理' });
    expect(within(drawer).getAllByText('仅查看')).toHaveLength(3);
    expect(within(drawer).queryByRole('button', { name: /添加成员|移除成员|降为普通成员|设为项目管理员/ })).toBeNull();
    await interaction.click(within(drawer).getByRole('button', { name: '关闭管理面板' }));
    const disclosure = screen.getByText('查看变更记录').closest('details');
    expect(disclosure?.open).toBe(false);
    expect(screen.getByText('查看变更记录').parentElement?.tagName).toBe('SUMMARY');
    await interaction.click(screen.getByText('查看变更记录'));
    expect(disclosure?.open).toBe(true);
    expect(screen.getByText('创建了项目')).toBeTruthy();
  });

  it('移除成员前说明未完成任务处理规则，并在成功后反馈任务已处理', async () => {
    const api = makeApi({
      listProjects: vi.fn(async () => page([project])),
      getProject: vi.fn(async () => ({ project, members: [adminMember, alice], repositories: [] })),
    });
    const interaction = userEvent.setup();
    render(<Projects api={api} currentUserId="1" isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    await interaction.click(await screen.findByRole('button', { name: '查看项目：项目甲' }));
    await interaction.click(await screen.findByRole('button', { name: '团队成员管理 2' }));
    await interaction.click(await screen.findByRole('button', { name: '移除成员：李四' }));
    const dialog = screen.getByRole('dialog');
    expect(dialog.textContent).toContain('立即无法访问项目、任务、图片和消息中的项目内容');
    expect(dialog.textContent).toContain('待处理和处理中的任务会设为未分派并回到待处理');
    expect(dialog.textContent).toContain('待验收任务会直接交给其他有效项目成员并保持待验收');
    expect(dialog.textContent).toContain('服务器会拒绝移除');
    expect(api.removeMember).not.toHaveBeenCalled();
    await interaction.click(within(dialog).getByRole('button', { name: '确认移除' }));
    await waitFor(() => expect(api.removeMember).toHaveBeenCalledWith('7', '8'));
    expect(await screen.findByText('已从项目中移除 李四，其未完成任务已按规则处理。')).toBeTruthy();
  });

  it('归档前确认只读与提醒暂停，恢复后提示权限和提醒重新生效', async () => {
    let archived = false;
    const api = makeApi({
      listProjects: vi.fn(async () => page([project])),
      getProject: vi.fn(async () => ({ project: { ...project, archived }, members: [adminMember, alice], repositories: [] })),
      archiveProject: vi.fn(async () => { archived = true; return { ...project, archived: true }; }),
      restoreProject: vi.fn(async () => { archived = false; return { ...project, archived: false }; }),
      listActivity: vi.fn(async () => ({
        items: [
          { id: 'a2', actor_id: '1', actor_username: 'admin', actor_name: '王管理', action: 'project.restored', details: {}, created_at: '2026-12-17T10:02:00Z' },
          { id: 'a1', actor_id: '1', actor_username: 'admin', actor_name: '王管理', action: 'project.archived', details: {}, created_at: '2026-12-17T10:01:00Z' },
        ], total: 2, page: 1, page_size: 20,
      })),
    });
    const interaction = userEvent.setup();
    render(<Projects api={api} currentUserId="1" isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    await interaction.click(await screen.findByRole('button', { name: '查看项目：项目甲' }));
    expect(await screen.findByText('查看变更记录')).toBeTruthy();
    expect(screen.getByText('归档了项目').closest('details')?.open).toBe(false);
    await interaction.click(screen.getByText('查看变更记录'));
    expect(screen.getByText('归档了项目')).toBeTruthy();
    expect(screen.getByText('恢复了项目')).toBeTruthy();
    await interaction.click(screen.getByRole('button', { name: '归档项目' }));
    let dialog = screen.getByRole('dialog');
    expect(dialog.textContent).toContain('归档后项目资料、仓库、任务和讨论全部变为只读');
    expect(dialog.textContent).toContain('截止提醒会暂停');
    expect(dialog.textContent).toContain('仍可管理成员和管理员');
    expect(dialog.textContent).toContain('需要撤销访问时，可继续移除成员或停用账号');
    expect(api.archiveProject).not.toHaveBeenCalled();
    await interaction.click(within(dialog).getByRole('button', { name: '确认归档' }));
    await waitFor(() => expect(api.archiveProject).toHaveBeenCalledWith('7'));
    expect(await screen.findByText('项目已归档，任务、资料、仓库和讨论均为只读，截止提醒已暂停；仍可管理成员和管理员。')).toBeTruthy();
    expect(screen.getByRole('status').textContent).toContain('项目已归档，内容已设为只读，截止提醒已暂停。');
    expect(screen.queryByRole('button', { name: '编辑项目资料' })).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('button', { name: '添加仓库' })).toBeNull();
    await interaction.click(screen.getByRole('button', { name: 'Git 仓库 0' }));
    let drawer = screen.getByRole('dialog', { name: 'Git 仓库管理' });
    expect(within(drawer).queryByRole('button', { name: '添加仓库' })).toBeNull();
    await interaction.click(within(drawer).getByRole('button', { name: '关闭管理面板' }));
    await interaction.click(screen.getByRole('button', { name: '团队成员管理 2' }));
    drawer = screen.getByRole('dialog', { name: '团队成员管理' });
    expect(within(drawer).getByRole('button', { name: '添加成员' })).toBeTruthy();
    expect(within(drawer).getByRole('button', { name: '移除成员：李四' })).toBeTruthy();
    await interaction.click(within(drawer).getByRole('button', { name: '关闭管理面板' }));
    await interaction.click(screen.getByRole('button', { name: '恢复项目' }));
    await waitFor(() => expect(api.restoreProject).toHaveBeenCalledWith('7'));
    expect(await screen.findByText('项目已恢复，成员权限和截止提醒已按当前设置生效。')).toBeTruthy();
    expect(screen.queryByText('项目已归档，任务、资料、仓库和讨论均为只读，截止提醒已暂停；仍可管理成员和管理员。')).toBeNull();
    expect(await screen.findByRole('button', { name: '编辑项目资料' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '归档项目' })).toBeTruthy();
  });

  it('成员头像叠放限制展示数量，管理面板支持 Escape 关闭并归还焦点', async () => {
    const names = ['林岚', '周川', '高远', '许宁', '沈青', '顾言', '叶舟', '江禾'];
    const members = [adminMember, ...names.map((display_name, index) => ({ ...alice, user_id: String(20 + index), username: `member${index}`, display_name }))];
    const api = makeApi({
      listProjects: vi.fn(async () => page([project])),
      getProject: vi.fn(async () => ({ project, members, repositories: [] })),
    });
    const interaction = userEvent.setup();
    render(<Projects api={api} currentUserId="1" isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    await interaction.click(await screen.findByRole('button', { name: '查看项目：项目甲' }));
    expect(screen.getByLabelText('项目成员 9 人').textContent).toBe('王林周高许沈+3');
    const trigger = screen.getByRole('button', { name: '团队成员管理 9' });
    await interaction.click(trigger);
    expect(screen.getByRole('dialog', { name: '团队成员管理' })).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: '关闭管理面板' }));
    await interaction.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });
  it('在项目资料抽屉切换任务分类，并随项目归档状态隐藏写操作', async () => {
    let archived = false;
    const categories = [
      { id: 'c1', project_id: '7', name: '功能需求', task_count: 1 },
      { id: 'c2', project_id: '7', name: '缺陷问题', task_count: 0 },
    ];
    const api = makeApi({
      listProjects: vi.fn(async () => page([project])),
      getProject: vi.fn(async () => ({ project: { ...project, archived }, members: [adminMember, alice], repositories: [] })),
      listCategories: vi.fn(async () => categories),
    });
    const interaction = userEvent.setup();
    render(<Projects api={api} currentUserId="1" isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    await interaction.click(await screen.findByRole('button', { name: '查看项目：项目甲' }));
    await interaction.click(screen.getByRole('button', { name: /^团队成员管理 2$/ }));
    const drawer = screen.getByRole('dialog', { name: '团队成员管理' });
    expect(within(drawer).getByRole('tab', { name: 'Git 仓库' })).toBeTruthy();
    await interaction.click(within(drawer).getByRole('tab', { name: '任务分类' }));
    expect(within(drawer).getByRole('heading', { name: /任务分类/ })).toBeTruthy();
    expect(await within(drawer).findByText('功能需求')).toBeTruthy();
    expect(within(drawer).getByText('1 项任务正在使用')).toBeTruthy();
    expect(within(drawer).getByRole('button', { name: '添加分类' })).toBeTruthy();
    expect(within(drawer).getByRole('button', { name: '编辑分类：功能需求' })).toBeTruthy();
    await interaction.click(within(drawer).getByRole('button', { name: '关闭管理面板' }));

    archived = true;
    await interaction.click(screen.getByRole('button', { name: '归档项目' }));
    await interaction.click(screen.getByRole('button', { name: '确认归档' }));
    await screen.findByText(/项目已归档，内容已设为只读/);
    await interaction.click(screen.getByRole('button', { name: /^团队成员管理 2$/ }));
    const archivedDrawer = screen.getByRole('dialog', { name: '团队成员管理' });
    await interaction.click(within(archivedDrawer).getByRole('tab', { name: '任务分类' }));
    expect(await within(archivedDrawer).findByText('功能需求')).toBeTruthy();
    expect(within(archivedDrawer).queryByRole('button', { name: /添加分类|编辑分类|删除分类/ })).toBeNull();
    expect(within(archivedDrawer).getByText('项目已归档，分类仅供查看。')).toBeTruthy();
  });

  it('在项目资料抽屉切换任务标签，并在项目动态中显示标签变更', async () => {
    const labels = [
      { id: 'l1', project_id: '7', name: '紧急跟进', task_count: 2 },
      { id: 'l2', project_id: '7', name: '需回归', task_count: 0 },
    ];
    const listActivity = vi.fn(async () => ({
      items: [
        { id: 'a1', actor_id: '1', actor_username: 'admin', actor_name: '王管理', action: 'project.label_added', details: { label_id: 'l1', name: '紧急跟进' }, created_at: '2026-12-21T09:00:00Z' },
        { id: 'a2', actor_id: '1', actor_username: 'admin', actor_name: '王管理', action: 'project.label_updated', details: { label_id: 'l1', changes: { name: { from: '紧急跟进', to: '优先处理' } } }, created_at: '2026-12-21T09:05:00Z' },
        { id: 'a3', actor_id: '1', actor_username: 'admin', actor_name: '王管理', action: 'project.label_removed', details: { label_id: 'l2', name: '需回归', task_count: 1 }, created_at: '2026-12-21T09:10:00Z' },
      ], total: 3, page: 1, page_size: 20,
    }));
    const api = makeApi({
      listProjects: vi.fn(async () => page([project])),
      getProject: vi.fn(async () => ({ project, members: [adminMember, alice], repositories: [] })),
      listLabels: vi.fn(async () => labels),
      listActivity,
    });
    const interaction = userEvent.setup();
    render(<Projects api={api} currentUserId="1" isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    await interaction.click(await screen.findByRole('button', { name: '查看项目：项目甲' }));
    await interaction.click(screen.getByRole('button', { name: /^团队成员管理 2$/ }));
    const drawer = screen.getByRole('dialog', { name: '团队成员管理' });
    await interaction.click(within(drawer).getByRole('tab', { name: '任务标签' }));
    expect(within(drawer).getByRole('heading', { name: /项目标签/ })).toBeTruthy();
    expect(await within(drawer).findByText('紧急跟进')).toBeTruthy();
    expect(within(drawer).getByText('2 项任务正在使用')).toBeTruthy();
    expect(within(drawer).getByRole('button', { name: '添加标签' })).toBeTruthy();
    expect(within(drawer).getByRole('button', { name: '编辑标签：紧急跟进' })).toBeTruthy();
    await interaction.click(screen.getByText('查看变更记录'));
    expect(await screen.findByText('添加了标签 紧急跟进')).toBeTruthy();
    expect(screen.getByText('将标签 紧急跟进 重命名为 优先处理')).toBeTruthy();
    expect(screen.getByText('删除了标签 需回归')).toBeTruthy();
  });

  it('在项目资料抽屉打开清单模板管理并加载可用模板', async () => {
    const listedSystem = vi.fn(async () => [{ id: '9', scope: 'system' as const, project_id: null, title: '开发团队', version: 1, items: [{ id: '91', title: '明确需求', position: 0 }] }]);
    const listedProject = vi.fn(async () => [{ id: '19', scope: 'project' as const, project_id: '7', title: '发布检查', version: 1, items: [{ id: '191', title: '通知值班人员', position: 0 }] }]);
    const api = makeApi({ listProjects: vi.fn(async () => page([project])), listSystemChecklistTemplates: listedSystem, listProjectChecklistTemplates: listedProject });
    const interaction = userEvent.setup();
    render(<Projects api={api} currentUserId="1" isSystemAdmin={false} onSessionExpired={vi.fn()} />);
    await interaction.click(await screen.findByRole('button', { name: '查看项目：项目甲' }));
    await interaction.click(screen.getByRole('button', { name: /^团队成员管理 2$/ }));
    const drawer = screen.getByRole('dialog', { name: '团队成员管理' });
    await interaction.click(within(drawer).getByRole('tab', { name: '清单模板' }));
    expect(screen.getByRole('dialog', { name: '检查清单模板管理' })).toBeTruthy();
    expect(await screen.findByText('开发团队')).toBeTruthy();
    expect(screen.getByText('发布检查')).toBeTruthy();
    expect(listedSystem).toHaveBeenCalledTimes(1);
    expect(listedProject).toHaveBeenCalledWith('7');
    expect(screen.getByRole('button', { name: '新建项目模板' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '复制到项目：开发团队' })).toBeTruthy();
  });
  it('项目列表遇到失效会话时通知应用退出登录状态', async () => {
    const expired = vi.fn();
    const api = makeApi({ listProjects: vi.fn(async () => { throw new ApiError('账号、密码或登录状态无效。', 401, 'unauthorized'); }) });
    render(<Projects api={api} currentUserId="1" isSystemAdmin onSessionExpired={expired} />);
    await waitFor(() => expect(expired).toHaveBeenCalledTimes(1));
  });
});
