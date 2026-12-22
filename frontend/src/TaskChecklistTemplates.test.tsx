// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import TaskChecklists from './TaskChecklists';
import { ChecklistTemplate, Task, TaskChecklist, TasksApi } from './api';

const operator = { id: '1', username: 'admin', display_name: '管理员', active: true };
const templates: ChecklistTemplate[] = [
  { id: '9', scope: 'system', project_id: null, title: '设计团队', version: 3, items: ['明确需求', '完成设计', '内部评审', '交付设计资源'].map((title, position) => ({ id: `s${position}`, title, position })) },
  { id: '19', scope: 'project', project_id: '7', title: '上线步骤', version: 2, items: [{ id: 'p0', title: '确认发布窗口', position: 0 }, { id: 'p1', title: '执行发布', position: 1 }] },
];

function checklistFromTemplate(template: ChecklistTemplate, suffix: string, position = 0): TaskChecklist {
  return { id: `c-${suffix}`, task_id: '101', title: template.title, position, version: 1, created_at: '2026-12-21T10:00:00Z', updated_at: '2026-12-21T10:00:00Z', items: template.items.map((item, index) => ({ id: `i-${suffix}-${index}`, checklist_id: `c-${suffix}`, title: item.title, position: index, completed: false, version: 1, operated_by: operator, operated_at: '2026-12-21T10:00:00Z' })) };
}

const task: Task = {
  id: '101', number: 'FD-000101', project_id: '7', project_name: '支付平台', project_archived: false, title: '上线结算服务', description: '', priority: 'normal', status: 'in_progress', due_at: null,
  creator: operator, assignee: operator, version: 4, overdue: false, can_edit: true, can_assign: false, can_claim: false, can_start: false, can_submit: true, can_transfer: false, can_accept: false, can_reject: false, can_cancel: true, can_reopen: false, images: [], created_at: '2026-12-21T08:00:00Z', updated_at: '2026-12-21T09:00:00Z',
};

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe('任务应用检查清单模板', () => {
  it('先预览再应用，同一模板可重复应用并各自出现在清单中', async () => {
    const user = userEvent.setup();
    const onChanged = vi.fn();
    let applications = 0;
    const listTaskChecklists = vi.fn(async () => [] as TaskChecklist[]);
    const listTaskChecklistTemplates = vi.fn(async () => structuredClone(templates));
    const applyTaskChecklistTemplate = vi.fn(async (_taskId: string, input: { template_id: string; template_scope: string; version: number }) => {
      const template = templates.find(item => item.id === input.template_id)!;
      applications += 1; return checklistFromTemplate(template, String(applications), applications - 1);
    });
    const api = { listTaskChecklists, listTaskChecklistTemplates, applyTaskChecklistTemplate } as unknown as TasksApi;
    render(<TaskChecklists api={api} task={task} currentUserId="1" refreshToken="1" onSessionExpired={vi.fn()} onChanged={onChanged} />);
    await screen.findByText(/当前任务还没有检查清单/);

    await user.click(screen.getByRole('button', { name: '从模板应用' }));
    let dialog = await screen.findByRole('dialog', { name: '从模板应用检查清单' });
    const choices = await within(dialog).findAllByRole('option');
    expect(choices.map(choice => choice.textContent)).toEqual([expect.stringContaining('上线步骤'), expect.stringContaining('设计团队')]);
    expect(choices[0].getAttribute('aria-selected')).toBe('true');
    expect(within(dialog).getByText('确认发布窗口')).toBeTruthy();

    await user.click(within(dialog).getByRole('option', { name: /设计团队/ }));
    const preview = within(dialog).getByLabelText('模板预览：设计团队');
    expect(within(preview).getAllByRole('listitem').map(item => item.querySelector('p')?.textContent)).toEqual(['明确需求', '完成设计', '内部评审', '交付设计资源']);
    await user.click(within(dialog).getByRole('button', { name: '应用到任务' }));
    await waitFor(() => expect(applyTaskChecklistTemplate).toHaveBeenCalledWith('101', { template_id: '9', template_scope: 'system', version: 3 }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '从模板应用检查清单' })).toBeNull());
    expect(screen.getByRole('region', { name: '检查清单：设计团队' })).toBeTruthy();
    expect(screen.getByRole('status').textContent).toContain('已将模板“设计团队”应用到任务');
    expect(onChanged).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: '从模板应用' }));
    dialog = await screen.findByRole('dialog', { name: '从模板应用检查清单' });
    await within(dialog).findAllByRole('option');
    await user.click(within(dialog).getByRole('option', { name: /上线步骤/ }));
    await user.click(within(dialog).getByRole('button', { name: '应用到任务' }));
    await waitFor(() => expect(applyTaskChecklistTemplate).toHaveBeenLastCalledWith('101', { template_id: '19', template_scope: 'project', version: 2 }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '从模板应用检查清单' })).toBeNull());
    expect(screen.getByRole('region', { name: '检查清单：上线步骤' })).toBeTruthy();
    expect(screen.getAllByRole('region').filter(region => region.getAttribute('aria-label')?.startsWith('检查清单：'))).toHaveLength(2);

    // Applying the first template again creates another distinct checklist instead of replacing the earlier copy.
    await user.click(screen.getByRole('button', { name: '从模板应用' }));
    dialog = await screen.findByRole('dialog', { name: '从模板应用检查清单' });
    await within(dialog).findAllByRole('option');
    await user.click(within(dialog).getByRole('option', { name: /设计团队/ }));
    await user.click(within(dialog).getByRole('button', { name: '应用到任务' }));
    await waitFor(() => expect(applyTaskChecklistTemplate).toHaveBeenCalledTimes(3));
    await waitFor(() => expect(screen.getAllByRole('region', { name: '检查清单：设计团队' })).toHaveLength(2));
    expect(onChanged).toHaveBeenCalledTimes(3);
  });

  it('模板加载失败时展示错误并允许重试，普通成员不能从模板新增清单', async () => {
    const user = userEvent.setup();
    const listTaskChecklistTemplates = vi.fn().mockRejectedValueOnce(new Error('模板服务暂时不可用')).mockResolvedValueOnce(structuredClone(templates));
    const api = { listTaskChecklists: vi.fn(async () => []), listTaskChecklistTemplates, applyTaskChecklistTemplate: vi.fn() } as unknown as TasksApi;
    const view = render(<TaskChecklists api={api} task={task} currentUserId="1" refreshToken="1" onSessionExpired={vi.fn()} />);
    await screen.findByText(/当前任务还没有检查清单/);
    await user.click(screen.getByRole('button', { name: '从模板应用' }));
    const dialog = await screen.findByRole('dialog', { name: '从模板应用检查清单' });
    expect((await within(dialog).findByRole('alert')).textContent).toContain('模板服务暂时不可用');
    expect(within(dialog).queryByRole('option')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: '重新加载模板' }));
    expect(await within(dialog).findByRole('option', { name: /上线步骤/ })).toBeTruthy();
    expect(listTaskChecklistTemplates).toHaveBeenCalledTimes(2);
    await user.click(within(dialog).getByRole('button', { name: '取消' }));
    view.unmount();

    render(<TaskChecklists api={api} task={{ ...task, can_edit: false }} currentUserId="1" refreshToken="2" onSessionExpired={vi.fn()} />);
    await screen.findByText(/当前任务还没有检查清单/);
    expect(screen.queryByRole('button', { name: '从模板应用' })).toBeNull();
  });
});