import type { AuditPage, ListAuditParams } from './AdminAudit';

export type UserRole = 'system_admin' | 'member';

export type User = {
  id: string;
  username: string;
  display_name: string;
  role?: UserRole;
  is_system_admin?: boolean;
};

export type Session = {
  token?: string;
  must_change_password: boolean;
  user: User;
};

export type ManagedUser = {
  id: string;
  username: string;
  display_name: string;
  active: boolean;
  role?: UserRole;
  is_system_admin?: boolean;
  must_change_password?: boolean;
  temporary_password_expires_at?: string | null;
  locked_until?: string | null;
  created_at?: string;
};

export type UserPage = {
  items: ManagedUser[];
  total: number;
  page: number;
  page_size: number;
};

export type ListUsersParams = {
  query?: string;
  active?: boolean;
  page?: number;
  pageSize?: number;
};

export type CreateUserInput = {
  username: string;
  display_name: string;
  is_system_admin: boolean;
};

export type OneTimePassword = {
  username: string;
  display_name: string;
  temporary_password: string;
};

export type ApiMethod = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';

export type ValidationField = { line?: number; field: string; message: string };

export class ApiError extends Error {
  constructor(
    message: string,
    public status?: number,
    public code?: string,
    public fields: ValidationField[] = [],
  ) {
    super(message);
  }
}

export function isSystemAdmin(user: User | ManagedUser | null | undefined): boolean {
  return Boolean(user && (user.role === 'system_admin' || user.is_system_admin));
}

export function userRole(user: User | ManagedUser): UserRole {
  return isSystemAdmin(user) ? 'system_admin' : 'member';
}

function errorMessage(status: number, code: string | undefined, serverMessage: string | undefined, fields: ValidationField[]): string {
  if (code === 'validation_failed' && fields.length > 0) {
    const first = fields[0];
    return fields.length > 1
      ? `${first.line ? `第 ${first.line} 行：` : ''}${first.message}（另有 ${fields.length - 1} 处需要修正）`
      : `${first.line ? `第 ${first.line} 行：` : ''}${first.message}`;
  }
  switch (code) {
    case 'last_system_admin':
    case 'last_admin':
      return '至少需要保留一名有效的系统管理员。';
    case 'last_project_admin':
      return '每个项目至少保留一名有效项目管理员，请先指定替代者。';
    case 'project_archived':
      return '项目已归档，当前只能查看，不能新增或修改内容。';
    case 'task_conflict':
      return '任务已被其他人修改，请刷新后重试。';
    case 'comment_conflict':
      return '评论已被其他人修改，请刷新后重试。';
    case 'comment_deleted':
      return '评论已删除，无法继续编辑。';
    case 'task_already_assigned':
      return '该任务已有负责人，请刷新后查看最新状态。';
    case 'task_not_assignable':
      return '任务当前状态不允许分派或认领，请刷新后重试。';
    case 'invalid_task_transition':
      return '当前任务状态不允许执行此操作，请刷新后重试。';
    case 'conflict':
      if (serverMessage && !serverMessage.includes('?') && serverMessage.length <= 300) return serverMessage;
      return '登录名已存在或账号状态已变化，请刷新后重试。';
    case 'not_found':
    case 'user_not_found':
      return '账号不存在或已被修改，请刷新列表后重试。';
    case 'invalid_password':
      return '密码至少需要 12 个字符。';
    case 'invalid account field':
      return '账号信息不符合要求，请检查登录名和显示名称。';
    case 'forbidden':
      return '你没有权限执行此操作，或权限已发生变化。';
    case 'temporarily_limited':
      return '尝试过于频繁，请稍后重试。';
    case 'request too large':
      return '提交内容过大。';
    case 'image_too_large':
      return '图片超过允许的大小上限，请压缩或选择更小的图片。';
    case 'image_in_use':
      return '图片已附加到任务或评论，不能作为未使用的草稿删除。';
  }
  if (status === 401) return '账号、密码或登录状态无效。';
  if (status === 403) return '你没有权限执行此操作。';
  if (status === 404) return '目标不存在或已被修改，请刷新后重试。';
  if (status === 409) return '数据状态已发生变化，请刷新后重试。';
  if (status === 422) return '提交的信息不符合要求，请检查后重试。';
  if (status === 429) return '尝试过于频繁，请稍后重试。';
  return '操作未完成，请检查输入并重试。';
}

async function failureFromResponse(response: Response): Promise<ApiError> {
  let code: string | undefined;
  let serverMessage: string | undefined;
  let fields: ValidationField[] = [];
  try {
    const payload = await response.json() as { error?: unknown; message?: unknown; fields?: unknown };
    if (typeof payload.error === 'string') code = payload.error;
    if (typeof payload.message === 'string') serverMessage = payload.message;
    if (Array.isArray(payload.fields)) {
      fields = payload.fields.filter((item): item is ValidationField =>
        Boolean(item && typeof item === 'object' && typeof (item as ValidationField).field === 'string' && typeof (item as ValidationField).message === 'string'));
    }
  } catch { /* non-JSON error response */ }
  return new ApiError(errorMessage(response.status, code, serverMessage, fields), response.status, code, fields);
}

export async function apiRequest<T>(
  base: string,
  path: string,
  options: { method?: ApiMethod; body?: object; token?: string } = {},
): Promise<T> {
  const method = options.method ?? (options.body === undefined ? 'GET' : 'POST');
  let response: Response;
  try {
    response = await fetch(`${base}/api/v1/${path}`, {
      method,
      headers: {
        ...(options.body === undefined ? {} : { 'Content-Type': 'application/json' }),
        ...(options.token ? { Authorization: `Bearer ${options.token}` } : {}),
      },
      ...(options.body === undefined ? {} : { body: JSON.stringify(options.body) }),
    });
  } catch {
    throw new ApiError('无法连接服务器，请检查地址和网络后重试。');
  }
  if (!response.ok) throw await failureFromResponse(response);
  if (response.status === 204) return undefined as T;
  return response.json() as Promise<T>;
}

export function normalizeUser(value: Record<string, unknown>): ManagedUser {
  const raw = (value.user && typeof value.user === 'object' ? value.user : value) as Record<string, unknown>;
  return {
    ...(raw as unknown as ManagedUser),
    id: String(raw.id ?? ''),
    username: String(raw.username ?? ''),
    display_name: String(raw.display_name ?? raw.username ?? ''),
    active: raw.active !== false,
    must_change_password: raw.must_change_password === true,
    temporary_password_expires_at: typeof raw.temporary_password_expires_at === 'string' ? raw.temporary_password_expires_at : null,
    locked_until: typeof raw.locked_until === 'string' ? raw.locked_until : null,
  };
}

export function parseUserPage(value: unknown, fallbackPage = 1, fallbackSize = 50): UserPage {
  if (!value || typeof value !== 'object') return { items: [], total: 0, page: fallbackPage, page_size: fallbackSize };
  const record = value as Record<string, unknown>;
  const rawItems = Array.isArray(record.items) ? record.items : (Array.isArray(record.users) ? record.users : []);
  const items = rawItems.map(item => normalizeUser(item as Record<string, unknown>));
  const total = typeof record.total === 'number' ? record.total : items.length;
  const page = typeof record.page === 'number' ? record.page : fallbackPage;
  const pageSize = typeof record.page_size === 'number' ? record.page_size : fallbackSize;
  return { items, total, page, page_size: pageSize };
}

export function parseOneTimePassword(value: unknown): OneTimePassword | null {
  if (!value || typeof value !== 'object') return null;
  const record = value as Record<string, unknown>;
  const password = record.temporary_password;
  if (typeof password !== 'string' || password === '') return null;
  const user = normalizeUser(record);
  return { username: user.username, display_name: user.display_name || user.username, temporary_password: password };
}

function requireOneTime(value: unknown): OneTimePassword {
  const parsed = parseOneTimePassword(value);
  if (!parsed) throw new ApiError('服务器未返回临时密码，请刷新列表后重试。');
  return parsed;
}

export type AccountsApi = {
  listUsers: (params?: ListUsersParams) => Promise<UserPage>;
  createUser: (input: CreateUserInput) => Promise<OneTimePassword>;
  importUsers: (csv: string) => Promise<OneTimePassword[]>;
  listAudit: (params?: ListAuditParams) => Promise<AuditPage>;
  getDisableImpact: (id: string) => Promise<DisableImpact>;
  setActive: (id: string, active: boolean, options?: DisableUserOptions) => Promise<void>;
  setAdmin: (id: string, admin: boolean) => Promise<void>;
  unlockUser: (id: string) => Promise<void>;
  resetPassword: (id: string) => Promise<OneTimePassword>;
};

export type DisableImpactCandidate = {
  id: string;
  username: string;
  display_name: string;
};

export type DisableImpactTask = {
  id: string;
  number: string;
  project_id: string;
  project_name: string;
  title: string;
  status: 'pending' | 'in_progress' | 'pending_acceptance';
  version: number;
  candidates: DisableImpactCandidate[];
};

export type DisableImpact = {
  tasks: DisableImpactTask[];
};

export type DisableTaskHandoff = {
  task_id: string;
  version: number;
  assignee_id: string | null;
};

export type DisableUserOptions = {
  task_policy?: 'auto' | 'manual';
  assignments?: DisableTaskHandoff[];
};

function invalidDisableImpact(): ApiError {
  return new ApiError('服务器返回的停用任务清单格式无效，请重新加载后重试。');
}

function rawIdentifier(value: unknown): string {
  return typeof value === 'string' || typeof value === 'number' ? String(value).trim() : '';
}

export function parseDisableImpact(value: unknown, disabledUserId: string): DisableImpact {
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw invalidDisableImpact();
  const record = value as Record<string, unknown>;
  const rawTasks = Array.isArray(record.tasks) ? record.tasks : Array.isArray(record.items) ? record.items : null;
  if (!rawTasks) throw invalidDisableImpact();
  const seenTasks = new Set<string>();
  const tasks = rawTasks.map((rawTask): DisableImpactTask => {
    if (!rawTask || typeof rawTask !== 'object' || Array.isArray(rawTask)) throw invalidDisableImpact();
    const raw = rawTask as Record<string, unknown>;
    const id = rawIdentifier(raw.id);
    const number = rawIdentifier(raw.number ?? raw.task_number);
    const projectId = rawIdentifier(raw.project_id);
    const projectName = rawIdentifier(raw.project_name);
    const title = rawIdentifier(raw.title);
    const status = raw.status;
    const version = raw.version;
    const rawCandidates = raw.candidates ?? raw.eligible_assignees;
    if (!id || seenTasks.has(id) || !number || !projectId || !projectName || !title
      || (status !== 'pending' && status !== 'in_progress' && status !== 'pending_acceptance')
      || typeof version !== 'number' || !Number.isSafeInteger(version) || version < 1
      || !Array.isArray(rawCandidates)) {
      throw invalidDisableImpact();
    }
    seenTasks.add(id);
    const seenCandidates = new Set<string>();
    const candidates = rawCandidates.map((rawCandidate): DisableImpactCandidate => {
      if (!rawCandidate || typeof rawCandidate !== 'object' || Array.isArray(rawCandidate)) throw invalidDisableImpact();
      const candidate = rawCandidate as Record<string, unknown>;
      const candidateId = rawIdentifier(candidate.id);
      const username = rawIdentifier(candidate.username);
      const displayName = rawIdentifier(candidate.display_name) || username;
      if (!candidateId || candidateId === disabledUserId || seenCandidates.has(candidateId) || !username || !displayName) {
        throw invalidDisableImpact();
      }
      seenCandidates.add(candidateId);
      return { id: candidateId, username, display_name: displayName };
    });
    return { id, number, project_id: projectId, project_name: projectName, title, status, version, candidates };
  });
  return { tasks };
}

export function createAccountsApi(base: string, token: string): AccountsApi {
  return {
    async listUsers(params = {}) {
      const search = new URLSearchParams();
      if (params.query?.trim()) search.set('q', params.query.trim());
      if (params.active !== undefined) search.set('active', String(params.active));
      search.set('page', String(params.page ?? 1));
      search.set('page_size', String(params.pageSize ?? 50));
      return parseUserPage(await apiRequest<unknown>(base, `admin/users?${search.toString()}`, { token }), params.page ?? 1, params.pageSize ?? 50);
    },
    async createUser(input) {
      return requireOneTime(await apiRequest<unknown>(base, 'admin/users', { body: input, token }));
    },
    async importUsers(csv) {
      const result = await apiRequest<{ credentials?: unknown }>(base, 'admin/users/import', { body: { csv }, token });
      if (!Array.isArray(result?.credentials) || result.credentials.length === 0) throw new ApiError('账号可能已创建，但服务器返回的凭据无效；请刷新列表并重置密码。');
      return result.credentials.map(requireOneTime);
    },
    async listAudit(params = {}) {
      const search = new URLSearchParams();
      if (params.action) search.set('action', params.action);
      search.set('page', String(params.page ?? 1));
      search.set('page_size', String(params.pageSize ?? 50));
      return apiRequest<AuditPage>(base, `admin/audit-logs?${search.toString()}`, { token });
    },
    async getDisableImpact(id) {
      const raw = await apiRequest<unknown>(base, `admin/users/${encodeURIComponent(id)}/disable-impact`, { token });
      return parseDisableImpact(raw, id);
    },
    async setActive(id, active, options) {
      await apiRequest<unknown>(base, `admin/users/${encodeURIComponent(id)}/${active ? 'enable' : 'disable'}`, { method: 'POST', body: active ? undefined : (options ?? {}), token });
    },
    async setAdmin(id, admin) {
      await apiRequest<unknown>(base, `admin/users/${encodeURIComponent(id)}/role`, { body: { is_system_admin: admin }, token });
    },
    async unlockUser(id) {
      await apiRequest<unknown>(base, `admin/users/${encodeURIComponent(id)}/unlock`, { method: 'POST', token });
    },
    async resetPassword(id) {
      return requireOneTime(await apiRequest<unknown>(base, `admin/users/${encodeURIComponent(id)}/reset-password`, { method: 'POST', token }));
    },
  };
}


export type Project = {
  id: string;
  name: string;
  description: string;
  archived: boolean;
  is_project_admin: boolean;
  can_manage: boolean;
  member_count: number;
  repository_count: number;
  unfinished_task_count: number;
  created_at: string;
  updated_at: string;
};

export type ProjectRepository = {
  id: string;
  project_id: string;
  name: string;
  url: string;
  created_at?: string;
  updated_at?: string;
};

export type ProjectMember = {
  user_id: string;
  username: string;
  display_name: string;
  account_active: boolean;
  is_system_admin: boolean;
  project_role: 'member' | 'project_admin';
  active: boolean;
  joined_at?: string;
  updated_at?: string;
};

export type ProjectDetail = {
  project: Project;
  members: ProjectMember[];
  repositories: ProjectRepository[];
};

export type ProjectPage = {
  items: Project[];
  total: number;
  page: number;
  page_size: number;
};

export type ProjectActivity = {
  id: string;
  actor_id: string;
  actor_username: string;
  actor_name: string;
  action: string;
  details: Record<string, unknown>;
  created_at: string;
};

export type ProjectActivityPage = {
  items: ProjectActivity[];
  total: number;
  page: number;
  page_size: number;
};

export type ProjectRepositoryInput = { name: string; url: string };

export type CreateProjectInput = {
  name: string;
  description: string;
  admin_ids: string[];
  member_ids: string[];
  repositories?: ProjectRepositoryInput[];
};

export type AddProjectMemberInput = {
  user_id: string;
  project_role: 'member' | 'project_admin';
};

export type ProjectsApi = {
  listProjects: (params?: { query?: string; page?: number; pageSize?: number }) => Promise<ProjectPage>;
  createProject: (input: CreateProjectInput) => Promise<Project>;
  getProject: (id: string) => Promise<ProjectDetail>;
  updateProject: (id: string, input: { name?: string; description?: string }) => Promise<Project>;
  archiveProject: (id: string) => Promise<Project>;
  restoreProject: (id: string) => Promise<Project>;
  listMembers: (projectId: string) => Promise<ProjectMember[]>;
  addMember: (projectId: string, input: AddProjectMemberInput) => Promise<ProjectMember>;
  updateMember: (projectId: string, userId: string, role: 'member' | 'project_admin') => Promise<ProjectMember>;
  removeMember: (projectId: string, userId: string) => Promise<void>;
  addRepository: (projectId: string, input: ProjectRepositoryInput) => Promise<ProjectRepository>;
  updateRepository: (projectId: string, repositoryId: string, input: Partial<ProjectRepositoryInput>) => Promise<ProjectRepository>;
  deleteRepository: (projectId: string, repositoryId: string) => Promise<void>;
  listActivity: (projectId: string, params?: { page?: number; pageSize?: number }) => Promise<ProjectActivityPage>;
  searchUsers: (query: string) => Promise<ManagedUser[]>;
  searchMemberCandidates: (projectId: string, query: string) => Promise<ManagedUser[]>;
};

function projectPageFrom(value: unknown, fallbackPage: number, fallbackSize: number): ProjectPage {
  const record = value && typeof value === 'object' ? value as Record<string, unknown> : {};
  const items = Array.isArray(record.items) ? record.items as Project[] : [];
  return {
    items,
    total: typeof record.total === 'number' ? record.total : items.length,
    page: typeof record.page === 'number' ? record.page : fallbackPage,
    page_size: typeof record.page_size === 'number' ? record.page_size : fallbackSize,
  };
}

function activityPageFrom(value: unknown, fallbackPage: number, fallbackSize: number): ProjectActivityPage {
  const record = value && typeof value === 'object' ? value as Record<string, unknown> : {};
  const items = (Array.isArray(record.items) ? record.items : []).map(item => {
    const entry = item as Record<string, unknown>;
    let details: Record<string, unknown> = {};
    if (entry.details && typeof entry.details === 'object' && !Array.isArray(entry.details)) details = entry.details as Record<string, unknown>;
    else if (typeof entry.details === 'string') {
      try {
        const parsed = JSON.parse(entry.details) as unknown;
        if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) details = parsed as Record<string, unknown>;
      } catch { /* retain empty details */ }
    }
    return {
      id: String(entry.id ?? ''),
      actor_id: String(entry.actor_id ?? ''),
      actor_username: String(entry.actor_username ?? ''),
      actor_name: String(entry.actor_name ?? entry.actor_username ?? ''),
      action: String(entry.action ?? ''),
      details,
      created_at: String(entry.created_at ?? ''),
    };
  });
  return {
    items,
    total: typeof record.total === 'number' ? record.total : items.length,
    page: typeof record.page === 'number' ? record.page : fallbackPage,
    page_size: typeof record.page_size === 'number' ? record.page_size : fallbackSize,
  };
}

export function createProjectsApi(base: string, token: string): ProjectsApi {
  const projectPath = (id: string) => `projects/${encodeURIComponent(id)}`;
  return {
    async listProjects(params = {}) {
      const search = new URLSearchParams();
      if (params.query?.trim()) search.set('q', params.query.trim());
      search.set('page', String(params.page ?? 1));
      search.set('page_size', String(params.pageSize ?? 12));
      return projectPageFrom(await apiRequest<unknown>(base, `projects?${search.toString()}`, { token }), params.page ?? 1, params.pageSize ?? 12);
    },
    async createProject(input) {
      return apiRequest<Project>(base, 'projects', { body: input, token });
    },
    async getProject(id) {
      const result = await apiRequest<ProjectDetail>(base, projectPath(id), { token });
      return {
        project: result.project,
        members: Array.isArray(result.members) ? result.members : [],
        repositories: Array.isArray(result.repositories) ? result.repositories : [],
      };
    },
    async updateProject(id, input) {
      return apiRequest<Project>(base, projectPath(id), { method: 'PATCH', body: input, token });
    },
    async archiveProject(id) {
      return apiRequest<Project>(base, `${projectPath(id)}/archive`, { method: 'POST', token });
    },
    async restoreProject(id) {
      return apiRequest<Project>(base, `${projectPath(id)}/restore`, { method: 'POST', token });
    },
    async listMembers(projectId) {
      const result = await apiRequest<ProjectMember[] | { items: ProjectMember[] }>(base, `${projectPath(projectId)}/members`, { token });
      return Array.isArray(result) ? result : (Array.isArray(result.items) ? result.items : []);
    },
    async addMember(projectId, input) {
      return apiRequest<ProjectMember>(base, `${projectPath(projectId)}/members`, { body: input, token });
    },
    async updateMember(projectId, userId, role) {
      return apiRequest<ProjectMember>(base, `${projectPath(projectId)}/members/${encodeURIComponent(userId)}`, { method: 'PATCH', body: { project_role: role }, token });
    },
    async removeMember(projectId, userId) {
      await apiRequest<void>(base, `${projectPath(projectId)}/members/${encodeURIComponent(userId)}`, { method: 'DELETE', token });
    },
    async addRepository(projectId, input) {
      return apiRequest<ProjectRepository>(base, `${projectPath(projectId)}/repositories`, { body: input, token });
    },
    async updateRepository(projectId, repositoryId, input) {
      return apiRequest<ProjectRepository>(base, `${projectPath(projectId)}/repositories/${encodeURIComponent(repositoryId)}`, { method: 'PATCH', body: input, token });
    },
    async deleteRepository(projectId, repositoryId) {
      await apiRequest<void>(base, `${projectPath(projectId)}/repositories/${encodeURIComponent(repositoryId)}`, { method: 'DELETE', token });
    },
    async listActivity(projectId, params = {}) {
      const search = new URLSearchParams();
      search.set('page', String(params.page ?? 1));
      search.set('page_size', String(params.pageSize ?? 20));
      return activityPageFrom(await apiRequest<unknown>(base, `${projectPath(projectId)}/activity?${search.toString()}`, { token }), params.page ?? 1, params.pageSize ?? 20);
    },
    async searchUsers(query) {
      const search = new URLSearchParams({ q: query.trim(), active: 'true', page: '1', page_size: '20' });
      return parseUserPage(await apiRequest<unknown>(base, `admin/users?${search.toString()}`, { token }), 1, 20).items;
    },
    async searchMemberCandidates(projectId, query) {
      const search = new URLSearchParams({ q: query.trim(), page: '1', page_size: '20' });
      return parseUserPage(await apiRequest<unknown>(base, `${projectPath(projectId)}/member-candidates?${search.toString()}`, { token }), 1, 20).items;
    },
  };
}


export type NotificationItem = {
  id: string;
  kind: string;
  title: string;
  body: string;
  project_id: string | null;
  task_id: string | null;
  read_at: string | null;
  read: boolean;
  accessible: boolean;
  created_at: string;
};

export type NotificationPage = {
  items: NotificationItem[];
  total: number;
  unread_count: number;
  page: number;
  page_size: number;
};

export type NotificationReadResult = {
  notification: NotificationItem | null;
  unread_count: number | null;
};

export type NotificationReadAllResult = {
  updated: number;
  unread_count: number;
};

export type NotificationDevice = {
  device_id: string;
  platform: string;
  desktop_enabled: boolean;
  updated_at: string;
};

export type NotificationStreamEvent =
  | { type: 'notification'; notification: NotificationItem }
  | { type: 'read'; id: string; read_at: string | null; unread_count: number }
  | { type: 'read_all'; unread_count: number };

export type NotificationsApi = {
  listNotifications: (params?: { page?: number; pageSize?: number; unreadOnly?: boolean }) => Promise<NotificationPage>;
  markNotificationRead: (notificationId: string) => Promise<NotificationReadResult>;
  markAllNotificationsRead: () => Promise<NotificationReadAllResult>;
  listNotificationDevices: () => Promise<NotificationDevice[]>;
  updateNotificationDevice: (deviceId: string, input: { platform?: string; desktop_enabled: boolean }) => Promise<NotificationDevice>;
  streamNotifications: (options: { signal: AbortSignal; onEvent: (event: NotificationStreamEvent) => void; onOpen?: () => void }) => Promise<void>;
};

function notificationFrom(value: unknown): NotificationItem | null {
  if (!value || typeof value !== 'object') return null;
  const raw = value as Record<string, unknown>;
  const idValue = raw.id ?? raw.notification_id ?? raw.message_id;
  if (typeof idValue !== 'string' && typeof idValue !== 'number') return null;
  const id = String(idValue);
  if (!id) return null;
  const accessible = raw.accessible !== false;
  const readAt = typeof raw.read_at === 'string' ? raw.read_at : null;
  const nullableId = (input: unknown) => input === null || input === undefined || input === '' ? null : String(input);
  return {
    id,
    kind: String(raw.kind ?? raw.type ?? raw.event ?? 'notification'),
    title: String(raw.title ?? (accessible ? '任务通知' : '通知内容不可访问')),
    body: String(raw.body ?? raw.content ?? raw.message ?? ''),
    project_id: nullableId(raw.project_id),
    task_id: nullableId(raw.task_id),
    read_at: readAt,
    read: raw.read === true || raw.is_read === true || Boolean(readAt),
    accessible,
    created_at: String(raw.created_at ?? raw.sent_at ?? ''),
  };
}

function notificationPageFrom(value: unknown, fallbackPage: number, fallbackSize: number): NotificationPage {
  const record = value && typeof value === 'object' ? value as Record<string, unknown> : {};
  const rawItems = Array.isArray(record.items) ? record.items : [];
  const items = rawItems.flatMap(item => { const parsed = notificationFrom(item); return parsed ? [parsed] : []; });
  const total = typeof record.total === 'number' ? record.total : items.length;
  const unread = typeof record.unread_count === 'number' ? record.unread_count : items.filter(item => !item.read).length;
  return {
    items,
    total,
    unread_count: Math.max(0, unread),
    page: typeof record.page === 'number' ? record.page : fallbackPage,
    page_size: typeof record.page_size === 'number' ? record.page_size : fallbackSize,
  };
}

function notificationDeviceFrom(value: unknown): NotificationDevice | null {
  if (!value || typeof value !== 'object') return null;
  const raw = value as Record<string, unknown>;
  if (typeof raw.device_id !== 'string' || !raw.device_id) return null;
  return {
    device_id: raw.device_id,
    platform: String(raw.platform ?? 'web'),
    desktop_enabled: raw.desktop_enabled !== false,
    updated_at: String(raw.updated_at ?? ''),
  };
}

function dispatchNotificationEvent(block: string, onEvent: (event: NotificationStreamEvent) => void): void {
  let eventName = 'message';
  const dataLines: string[] = [];
  for (const line of block.split('\n')) {
    if (!line || line.startsWith(':')) continue;
    const colon = line.indexOf(':');
    const field = colon < 0 ? line : line.slice(0, colon);
    let value = colon < 0 ? '' : line.slice(colon + 1);
    if (value.startsWith(' ')) value = value.slice(1);
    if (field === 'event') eventName = value;
    else if (field === 'data') dataLines.push(value);
  }
  if (dataLines.length === 0) return;
  let payload: unknown;
  try { payload = JSON.parse(dataLines.join('\n')); } catch { return; }
  if (!payload || typeof payload !== 'object') return;
  const record = payload as Record<string, unknown>;
  if (eventName === 'notification') {
    const notification = notificationFrom(payload);
    if (notification) onEvent({ type: 'notification', notification });
  } else if (eventName === 'read' && (typeof record.id === 'string' || typeof record.id === 'number')) {
    onEvent({
      type: 'read',
      id: String(record.id),
      read_at: typeof record.read_at === 'string' ? record.read_at : null,
      unread_count: typeof record.unread_count === 'number' ? Math.max(0, record.unread_count) : 0,
    });
  } else if (eventName === 'read_all') {
    onEvent({ type: 'read_all', unread_count: typeof record.unread_count === 'number' ? Math.max(0, record.unread_count) : 0 });
  }
}

export function createNotificationsApi(base: string, token: string): NotificationsApi {
  return {
    async listNotifications(params = {}) {
      const page = params.page ?? 1;
      const pageSize = params.pageSize ?? 30;
      const search = new URLSearchParams({ page: String(page), page_size: String(pageSize) });
      if (params.unreadOnly) search.set('status', 'unread');
      const raw = await apiRequest<unknown>(base, `notifications?${search.toString()}`, { token });
      return notificationPageFrom(raw, page, pageSize);
    },
    async markNotificationRead(notificationId) {
      const raw = await apiRequest<unknown>(base, `notifications/${encodeURIComponent(notificationId)}/read`, { method: 'POST', token });
      const record = raw && typeof raw === 'object' ? raw as Record<string, unknown> : {};
      return {
        notification: notificationFrom(record.notification ?? raw),
        unread_count: typeof record.unread_count === 'number' ? Math.max(0, record.unread_count) : null,
      };
    },
    async markAllNotificationsRead() {
      const raw = await apiRequest<unknown>(base, 'notifications/read-all', { method: 'POST', token });
      const record = raw && typeof raw === 'object' ? raw as Record<string, unknown> : {};
      return {
        updated: typeof record.updated === 'number' ? record.updated : 0,
        unread_count: typeof record.unread_count === 'number' ? Math.max(0, record.unread_count) : 0,
      };
    },
    async listNotificationDevices() {
      const raw = await apiRequest<unknown>(base, 'notifications/devices', { token });
      const record = raw && typeof raw === 'object' ? raw as Record<string, unknown> : {};
      const items = Array.isArray(record.items) ? record.items : [];
      return items.flatMap(item => { const parsed = notificationDeviceFrom(item); return parsed ? [parsed] : []; });
    },
    async updateNotificationDevice(deviceId, input) {
      const raw = await apiRequest<unknown>(base, `notifications/devices/${encodeURIComponent(deviceId)}`, { method: 'PUT', body: input, token });
      const device = notificationDeviceFrom(raw);
      if (!device) throw new ApiError('服务器返回的设备通知设置无效，请重试。');
      return device;
    },
    async streamNotifications({ signal, onEvent, onOpen }) {
      let response: Response;
      try {
        response = await fetch(`${base}/api/v1/notifications/stream`, {
          method: 'GET',
          headers: { Authorization: `Bearer ${token}`, Accept: 'text/event-stream' },
          signal,
        });
      } catch (failure) {
        if (signal.aborted) throw failure;
        throw new ApiError('无法连接实时消息服务，请检查网络后重试。');
      }
      if (!response.ok) throw await failureFromResponse(response);
      if (!response.body) throw new ApiError('服务器未提供实时消息流。');
      onOpen?.();
      const reader = response.body.getReader();
      const decoder = new TextDecoder();
      let buffer = '';
      try {
        while (true) {
          const { done, value } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });
          buffer = buffer.replace(/\r\n/g, '\n');
          let boundary = buffer.indexOf('\n\n');
          while (boundary >= 0) {
            const block = buffer.slice(0, boundary);
            buffer = buffer.slice(boundary + 2);
            dispatchNotificationEvent(block, onEvent);
            boundary = buffer.indexOf('\n\n');
          }
        }
        buffer += decoder.decode();
        if (buffer.trim()) dispatchNotificationEvent(buffer.replace(/\r\n/g, '\n'), onEvent);
      } finally {
        reader.releaseLock();
      }
    },
  };
}

export type TaskStatus = 'pending' | 'in_progress' | 'pending_acceptance' | 'completed' | 'cancelled';
export type TaskPriority = 'low' | 'normal' | 'high' | 'urgent';
export type MyTaskScope = 'todo' | 'created' | 'review';
export type TaskSort = 'default' | 'updated_desc' | 'created_desc' | 'due_asc' | 'priority_desc' | 'todo_due';

export type TaskUser = {
  id: string;
  username: string;
  display_name: string;
  active: boolean;
};

export type TaskImage = {
  id: string;
  project_id: string;
  task_id: string | null;
  original_name: string;
  mime_type: string;
  size: number;
  url?: string;
  download_url?: string;
  created_at?: string;
};

export type ImagePolicy = {
  max_bytes: number;
  max_per_upload: number;
  max_per_task: number;
  max_per_comment: number;
  allowed_types: string[];
};

export type TaskComment = {
  id: string;
  task_id: string;
  author: TaskUser;
  content: string;
  images: TaskImage[];
  deleted: boolean;
  deleted_by: TaskUser | null;
  deleted_at: string | null;
  edited_at: string | null;
  version?: number;
  can_edit: boolean;
  can_delete: boolean;
  created_at: string;
  updated_at: string;
};

export type TaskCommentPage = {
  items: TaskComment[];
  total: number;
  page: number;
  page_size: number;
};

export type CreateCommentInput = {
  content: string;
  image_ids?: string[];
};

export type UpdateCommentInput = {
  content?: string;
  image_ids?: string[];
  version?: number;
};

export type DashboardOverview = {
  project_count: number;
  unfinished: number;
  my_todo: number;
  my_review: number;
  unassigned: number;
  overdue: number;
  due_soon: number;
  by_status: {
    pending: number;
    in_progress: number;
    pending_acceptance: number;
    completed: number;
    cancelled: number;
  };
};

export type DashboardTask = Pick<Task, 'id' | 'number' | 'title' | 'project_id' | 'project_name' | 'status' | 'priority' | 'due_at' | 'assignee' | 'overdue'>;

export type DashboardActivity = {
  id: string;
  task_id: string;
  task_number: string;
  task_title: string;
  project_id: string;
  project_name: string;
  actor_id: string;
  actor_username: string;
  actor_name: string;
  action: string;
  details: Record<string, unknown>;
  created_at: string;
};

export type DashboardData = {
  generated_at: string;
  due_soon_until: string;
  overview: DashboardOverview;
  due_soon: DashboardTask[];
  overdue: DashboardTask[];
  activities: DashboardActivity[];
};

export type DashboardApi = {
  getDashboard: () => Promise<DashboardData>;
};

export type Task = {
  id: string;
  number: string;
  project_id: string;
  project_name: string;
  project_archived: boolean;
  title: string;
  description: string;
  priority: TaskPriority;
  status: TaskStatus;
  due_at: string | null;
  creator: TaskUser;
  assignee: TaskUser | null;
  version: number;
  overdue: boolean;
  can_edit: boolean;
  can_assign: boolean;
  can_claim: boolean;
  can_start: boolean;
  can_submit: boolean;
  can_transfer: boolean;
  can_accept: boolean;
  can_reject: boolean;
  can_cancel: boolean;
  can_reopen: boolean;
  images: TaskImage[];
  created_at: string;
  updated_at: string;
};

export type TaskPage = {
  items: Task[];
  total: number;
  page: number;
  page_size: number;
};

export type TaskListParams = {
  query?: string;
  status?: '' | 'all' | TaskStatus;
  priority?: '' | TaskPriority;
  assignee_id?: string;
  unassigned?: boolean;
  sort?: TaskSort;
  page?: number;
  pageSize?: number;
};

export type MyTaskListParams = {
  scope?: MyTaskScope;
  projectId?: string;
  query?: string;
  status?: '' | 'all' | TaskStatus;
  priority?: '' | TaskPriority;
  sort?: TaskSort;
  page?: number;
  pageSize?: number;
};

export type CreateTaskInput = {
  title: string;
  description: string;
  priority?: TaskPriority;
  assignee_id?: string;
  due_at?: string;
  image_ids?: string[];
};

export type UpdateTaskInput = {
  version: number;
  title?: string;
  description?: string;
  priority?: TaskPriority;
  due_at?: string | null;
  image_ids?: string[];
};

export type AssignTaskInput = {
  assignee_id: string;
  version?: number;
};

export type ClaimTaskInput = {
  version?: number;
};

export type TaskVersionInput = {
  version?: number;
};

export type TransferTaskInput = {
  assignee_id: string;
  note?: string;
  version?: number;
};

export type TaskAcceptInput = {
  note?: string;
  version?: number;
};

export type TaskRejectInput = {
  reason: string;
  version?: number;
};

export type TaskCancelInput = {
  note?: string;
  version?: number;
};

export type TaskReopenInput = {
  due_at?: string | null;
  note?: string;
  version?: number;
};

export type TaskHistoryEntry = {
  id: string;
  task_id: string;
  actor_id: string;
  actor_username: string;
  actor_name: string;
  action: string;
  details: Record<string, unknown>;
  created_at: string;
};

export type TaskHistoryPage = {
  items: TaskHistoryEntry[];
  total: number;
  page: number;
  page_size: number;
};

export type TasksApi = {
  listProjectTasks: (projectId: string, params?: TaskListParams) => Promise<TaskPage>;
  listMyTasks: (params?: MyTaskListParams) => Promise<TaskPage>;
  createTask: (projectId: string, input: CreateTaskInput) => Promise<Task>;
  getTask: (taskId: string) => Promise<Task>;
  updateTask: (taskId: string, input: UpdateTaskInput) => Promise<Task>;
  assignTask: (taskId: string, input: AssignTaskInput) => Promise<Task>;
  claimTask: (taskId: string, input?: ClaimTaskInput) => Promise<Task>;
  startTask: (taskId: string, input?: TaskVersionInput) => Promise<Task>;
  submitTask: (taskId: string, input?: TaskVersionInput) => Promise<Task>;
  transferTask: (taskId: string, input: TransferTaskInput) => Promise<Task>;
  acceptTask: (taskId: string, input?: TaskAcceptInput) => Promise<Task>;
  rejectTask: (taskId: string, input: TaskRejectInput) => Promise<Task>;
  cancelTask: (taskId: string, input?: TaskCancelInput) => Promise<Task>;
  reopenTask: (taskId: string, input?: TaskReopenInput) => Promise<Task>;
  listTaskHistory: (taskId: string, params?: { page?: number; pageSize?: number }) => Promise<TaskHistoryPage>;
  listTaskComments: (taskId: string, params?: { page?: number; pageSize?: number }) => Promise<TaskCommentPage>;
  createTaskComment: (taskId: string, input: CreateCommentInput) => Promise<TaskComment>;
  updateTaskComment: (taskId: string, commentId: string, input: UpdateCommentInput) => Promise<TaskComment>;
  deleteTaskComment: (taskId: string, commentId: string) => Promise<TaskComment>;
  listAssignableMembers: (projectId: string) => Promise<TaskUser[]>;
  getImagePolicy: () => Promise<ImagePolicy>;
  uploadTaskImage: (projectId: string, file: File) => Promise<TaskImage>;
  getTaskImageBlob: (imageId: string, download?: boolean) => Promise<Blob>;
  deleteTaskImage: (imageId: string) => Promise<void>;
};

function taskPageFrom(value: unknown, fallbackPage: number, fallbackSize: number): TaskPage {
  const record = value && typeof value === 'object' ? value as Record<string, unknown> : {};
  const items = Array.isArray(record.items) ? record.items as Task[] : [];
  return {
    items,
    total: typeof record.total === 'number' ? record.total : items.length,
    page: typeof record.page === 'number' ? record.page : fallbackPage,
    page_size: typeof record.page_size === 'number' ? record.page_size : fallbackSize,
  };
}

function taskHistoryPageFrom(value: unknown, fallbackPage: number, fallbackSize: number): TaskHistoryPage {
  const record = value && typeof value === 'object' ? value as Record<string, unknown> : {};
  const rawItems = Array.isArray(record.items) ? record.items : [];
  const items: TaskHistoryEntry[] = rawItems.flatMap(item => {
    if (!item || typeof item !== 'object') return [];
    const entry = item as Record<string, unknown>;
    let details: Record<string, unknown> = {};
    if (entry.details && typeof entry.details === 'object' && !Array.isArray(entry.details)) {
      details = entry.details as Record<string, unknown>;
    } else if (typeof entry.details === 'string') {
      try {
        const parsed = JSON.parse(entry.details) as unknown;
        if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) details = parsed as Record<string, unknown>;
      } catch { /* retain empty details */ }
    }
    return [{
      id: String(entry.id ?? ''),
      task_id: String(entry.task_id ?? ''),
      actor_id: String(entry.actor_id ?? ''),
      actor_username: String(entry.actor_username ?? ''),
      actor_name: String(entry.actor_name ?? entry.actor_username ?? ''),
      action: String(entry.action ?? ''),
      details,
      created_at: String(entry.created_at ?? ''),
    }];
  });
  return {
    items,
    total: typeof record.total === 'number' ? record.total : items.length,
    page: typeof record.page === 'number' ? record.page : fallbackPage,
    page_size: typeof record.page_size === 'number' ? record.page_size : fallbackSize,
  };
}

function taskUserFrom(value: unknown): TaskUser | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
  const raw = value as Record<string, unknown>;
  const id = String(raw.id ?? raw.user_id ?? '');
  if (!id) return null;
  return {
    id,
    username: String(raw.username ?? ''),
    display_name: String(raw.display_name ?? raw.name ?? raw.username ?? '原成员'),
    active: raw.active !== false && raw.account_active !== false,
  };
}

function taskCommentFrom(value: unknown): TaskComment | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
  const raw = value as Record<string, unknown>;
  const id = String(raw.id ?? raw.comment_id ?? '');
  if (!id) return null;
  const author = taskUserFrom(raw.author ?? raw.creator ?? raw.user) ?? {
    id: String(raw.author_id ?? raw.creator_id ?? raw.user_id ?? ''),
    username: String(raw.author_username ?? raw.creator_username ?? ''),
    display_name: String(raw.author_name ?? raw.author_display_name ?? raw.creator_name ?? raw.author_username ?? '成员'),
    active: raw.author_active !== false,
  };
  const deletedBy = taskUserFrom(raw.deleted_by) ?? (raw.deleted_by_name || raw.deleted_by_username ? {
    id: String(raw.deleted_by_id ?? ''), username: String(raw.deleted_by_username ?? ''),
    display_name: String(raw.deleted_by_name ?? raw.deleted_by_username ?? '管理员'), active: true,
  } : null);
  const deleted = raw.deleted === true || raw.is_deleted === true || Boolean(raw.deleted_at);
  const images = Array.isArray(raw.images) ? raw.images.flatMap(item => {
    if (!item || typeof item !== 'object' || Array.isArray(item)) return [];
    const image = item as Record<string, unknown>;
    const imageId = String(image.id ?? '');
    if (!imageId) return [];
    return [{
      id: imageId,
      project_id: String(image.project_id ?? ''),
      task_id: image.task_id === null || image.task_id === undefined ? null : String(image.task_id),
      original_name: String(image.original_name ?? 'image'),
      mime_type: String(image.mime_type ?? 'application/octet-stream'),
      size: Number(image.size ?? 0),
      ...(typeof image.url === 'string' ? { url: image.url } : {}),
      ...(typeof image.download_url === 'string' ? { download_url: image.download_url } : {}),
      ...(typeof image.created_at === 'string' ? { created_at: image.created_at } : {}),
    } satisfies TaskImage];
  }) : [];
  return {
    id,
    task_id: String(raw.task_id ?? ''),
    author,
    content: deleted ? '' : String(raw.content ?? ''),
    images: deleted ? [] : images,
    deleted,
    deleted_by: deletedBy,
    deleted_at: typeof raw.deleted_at === 'string' ? raw.deleted_at : null,
    edited_at: typeof raw.edited_at === 'string' ? raw.edited_at : null,
    can_edit: raw.can_edit === true,
    can_delete: raw.can_delete === true,
    ...(typeof raw.version === 'number' ? { version: raw.version } : {}),
    created_at: String(raw.created_at ?? ''),
    updated_at: String(raw.updated_at ?? raw.created_at ?? ''),
  };
}

function taskCommentPageFrom(value: unknown, fallbackPage: number, fallbackSize: number): TaskCommentPage {
  const record = value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : {};
  const rawItems = Array.isArray(record.items) ? record.items : Array.isArray(record.comments) ? record.comments : Array.isArray(value) ? value : [];
  const items = rawItems.flatMap(item => { const comment = taskCommentFrom(item); return comment ? [comment] : []; });
  return {
    items,
    total: typeof record.total === 'number' ? record.total : items.length,
    page: typeof record.page === 'number' ? record.page : fallbackPage,
    page_size: typeof record.page_size === 'number' ? record.page_size : fallbackSize,
  };
}

function taskListSearch(params: TaskListParams): URLSearchParams {
  const search = new URLSearchParams();
  if (params.query?.trim()) search.set('q', params.query.trim());
  if (params.status) search.set('status', params.status);
  if (params.priority) search.set('priority', params.priority);
  if (params.unassigned) search.set('unassigned', 'true');
  else if (params.assignee_id) search.set('assignee_id', params.assignee_id);
  if (params.sort && params.sort !== 'default') search.set('sort', params.sort);
  search.set('page', String(params.page ?? 1));
  search.set('page_size', String(params.pageSize ?? 20));
  return search;
}

function dashboardCount(record: Record<string, unknown>, key: string): number {
  const value = record[key];
  return typeof value === 'number' && Number.isFinite(value) ? Math.max(0, Math.trunc(value)) : 0;
}

function dashboardTaskFrom(value: unknown): DashboardTask | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
  const raw = value as Record<string, unknown>;
  const id = typeof raw.id === 'string' || typeof raw.id === 'number' ? String(raw.id) : '';
  if (!id) return null;
  const status: TaskStatus = ['pending', 'in_progress', 'pending_acceptance', 'completed', 'cancelled'].includes(String(raw.status)) ? raw.status as TaskStatus : 'pending';
  const priority: TaskPriority = ['low', 'normal', 'high', 'urgent'].includes(String(raw.priority)) ? raw.priority as TaskPriority : 'normal';
  const assigneeRaw = raw.assignee && typeof raw.assignee === 'object' && !Array.isArray(raw.assignee) ? raw.assignee as Record<string, unknown> : null;
  const hasAssignee = Boolean(assigneeRaw && (assigneeRaw.id !== null && assigneeRaw.id !== undefined || assigneeRaw.display_name || assigneeRaw.username));
  const assignee: TaskUser | null = hasAssignee && assigneeRaw ? {
    id: String(assigneeRaw.id ?? ''),
    username: String(assigneeRaw.username ?? ''),
    display_name: String(assigneeRaw.display_name ?? assigneeRaw.username ?? ''),
    active: assigneeRaw.active !== false,
  } : null;
  const dueAt = typeof raw.due_at === 'string' && raw.due_at ? raw.due_at : null;
  return {
    id,
    number: String(raw.number ?? ''),
    title: String(raw.title ?? '未命名任务'),
    project_id: String(raw.project_id ?? ''),
    project_name: String(raw.project_name ?? ''),
    status,
    priority,
    due_at: dueAt,
    assignee,
    overdue: raw.overdue === true,
  };
}

function dashboardActivityFrom(value: unknown): DashboardActivity | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
  const raw = value as Record<string, unknown>;
  const id = typeof raw.id === 'string' || typeof raw.id === 'number' ? String(raw.id) : '';
  const taskId = typeof raw.task_id === 'string' || typeof raw.task_id === 'number' ? String(raw.task_id) : '';
  const action = String(raw.action ?? '');
  if (!id || !taskId || !action) return null;
  const details = raw.details && typeof raw.details === 'object' && !Array.isArray(raw.details) ? raw.details as Record<string, unknown> : {};
  return {
    id,
    task_id: taskId,
    task_number: String(raw.task_number ?? ''),
    task_title: String(raw.task_title ?? '未命名任务'),
    project_id: String(raw.project_id ?? ''),
    project_name: String(raw.project_name ?? ''),
    actor_id: String(raw.actor_id ?? ''),
    actor_username: String(raw.actor_username ?? ''),
    actor_name: String(raw.actor_name ?? raw.actor_username ?? '系统'),
    action,
    details,
    created_at: String(raw.created_at ?? ''),
  };
}

export function dashboardFrom(value: unknown): DashboardData {
  const root = value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : {};
  const overviewRaw = root.overview && typeof root.overview === 'object' && !Array.isArray(root.overview) ? root.overview as Record<string, unknown> : {};
  const statusRaw = overviewRaw.by_status && typeof overviewRaw.by_status === 'object' && !Array.isArray(overviewRaw.by_status) ? overviewRaw.by_status as Record<string, unknown> : {};
  const tasks = (key: string) => Array.isArray(root[key]) ? (root[key] as unknown[]).flatMap(item => { const task = dashboardTaskFrom(item); return task ? [task] : []; }) : [];
  const activity = Array.isArray(root.activity) ? root.activity.flatMap(item => { const entry = dashboardActivityFrom(item); return entry ? [entry] : []; }) : [];
  const generatedAt = String(root.generated_at ?? '');
  const generatedMs = Date.parse(generatedAt);
  const dueSoonUntil = String(root.due_soon_until ?? '');
  return {
    generated_at: generatedAt || new Date().toISOString(),
    due_soon_until: dueSoonUntil || new Date((Number.isNaN(generatedMs) ? Date.now() : generatedMs) + 24 * 60 * 60 * 1000).toISOString(),
    overview: {
      project_count: dashboardCount(overviewRaw, 'project_count'),
      unfinished: dashboardCount(overviewRaw, 'unfinished'),
      my_todo: dashboardCount(overviewRaw, 'my_todo'),
      my_review: dashboardCount(overviewRaw, 'my_review'),
      unassigned: dashboardCount(overviewRaw, 'unassigned'),
      overdue: dashboardCount(overviewRaw, 'overdue'),
      due_soon: dashboardCount(overviewRaw, 'due_soon'),
      by_status: {
        pending: dashboardCount(statusRaw, 'pending'),
        in_progress: dashboardCount(statusRaw, 'in_progress'),
        pending_acceptance: dashboardCount(statusRaw, 'pending_acceptance'),
        completed: dashboardCount(statusRaw, 'completed'),
        cancelled: dashboardCount(statusRaw, 'cancelled'),
      },
    },
    due_soon: tasks('due_soon'),
    overdue: tasks('overdue'),
    activities: activity,
  };
}

export function createDashboardApi(base: string, token: string): DashboardApi {
  return {
    async getDashboard() {
      return dashboardFrom(await apiRequest<unknown>(base, 'dashboard', { token }));
    },
  };
}

export function createTasksApi(base: string, token: string): TasksApi {
  return {
    async listProjectTasks(projectId, params = {}) {
      const search = taskListSearch(params);
      return taskPageFrom(await apiRequest<unknown>(base, `projects/${encodeURIComponent(projectId)}/tasks?${search.toString()}`, { token }), params.page ?? 1, params.pageSize ?? 20);
    },
    async listMyTasks(params = {}) {
      const search = taskListSearch(params);
      const scope = params.scope ?? 'todo';
      search.set('scope', scope);
      if (params.projectId) search.set('project_id', params.projectId);
      return taskPageFrom(await apiRequest<unknown>(base, `tasks?${search.toString()}`, { token }), params.page ?? 1, params.pageSize ?? 20);
    },
    async createTask(projectId, input) {
      return apiRequest<Task>(base, `projects/${encodeURIComponent(projectId)}/tasks`, { body: input, token });
    },
    async getTask(taskId) {
      return apiRequest<Task>(base, `tasks/${encodeURIComponent(taskId)}`, { token });
    },
    async updateTask(taskId, input) {
      return apiRequest<Task>(base, `tasks/${encodeURIComponent(taskId)}`, { method: 'PATCH', body: input, token });
    },
    async assignTask(taskId, input) {
      return apiRequest<Task>(base, `tasks/${encodeURIComponent(taskId)}/assign`, { body: input, token });
    },
    async claimTask(taskId, input = {}) {
      return apiRequest<Task>(base, `tasks/${encodeURIComponent(taskId)}/claim`, { body: input, token });
    },
    async startTask(taskId, input = {}) {
      return apiRequest<Task>(base, `tasks/${encodeURIComponent(taskId)}/start`, { method: 'POST', body: input, token });
    },
    async submitTask(taskId, input = {}) {
      return apiRequest<Task>(base, `tasks/${encodeURIComponent(taskId)}/submit`, { method: 'POST', body: input, token });
    },
    async transferTask(taskId, input) {
      return apiRequest<Task>(base, `tasks/${encodeURIComponent(taskId)}/transfer`, { method: 'POST', body: input, token });
    },
    async acceptTask(taskId, input = {}) {
      return apiRequest<Task>(base, `tasks/${encodeURIComponent(taskId)}/accept`, { method: 'POST', body: input, token });
    },
    async rejectTask(taskId, input) {
      return apiRequest<Task>(base, `tasks/${encodeURIComponent(taskId)}/reject`, { method: 'POST', body: input, token });
    },
    async cancelTask(taskId, input = {}) {
      return apiRequest<Task>(base, `tasks/${encodeURIComponent(taskId)}/cancel`, { method: 'POST', body: input, token });
    },
    async reopenTask(taskId, input = {}) {
      return apiRequest<Task>(base, `tasks/${encodeURIComponent(taskId)}/reopen`, { method: 'POST', body: input, token });
    },
    async listTaskHistory(taskId, params = {}) {
      const page = params.page ?? 1;
      const pageSize = params.pageSize ?? 20;
      const search = new URLSearchParams({ page: String(page), page_size: String(pageSize) });
      return taskHistoryPageFrom(await apiRequest<unknown>(base, `tasks/${encodeURIComponent(taskId)}/history?${search.toString()}`, { token }), page, pageSize);
    },
    async listTaskComments(taskId, params = {}) {
      const page = params.page ?? 1;
      const pageSize = params.pageSize ?? 20;
      const search = new URLSearchParams({ page: String(page), page_size: String(pageSize) });
      return taskCommentPageFrom(await apiRequest<unknown>(base, `tasks/${encodeURIComponent(taskId)}/comments?${search.toString()}`, { token }), page, pageSize);
    },
    async createTaskComment(taskId, input) {
      const raw = await apiRequest<unknown>(base, `tasks/${encodeURIComponent(taskId)}/comments`, { method: 'POST', body: input, token });
      const comment = taskCommentFrom(raw && typeof raw === 'object' && 'comment' in raw ? (raw as { comment?: unknown }).comment : raw);
      if (!comment) throw new ApiError('服务器返回的评论数据无效，请刷新后重试。');
      return comment;
    },
    async updateTaskComment(taskId, commentId, input) {
      const raw = await apiRequest<unknown>(base, `tasks/${encodeURIComponent(taskId)}/comments/${encodeURIComponent(commentId)}`, { method: 'PATCH', body: input, token });
      const comment = taskCommentFrom(raw && typeof raw === 'object' && 'comment' in raw ? (raw as { comment?: unknown }).comment : raw);
      if (!comment) throw new ApiError('服务器返回的评论数据无效，请刷新后重试。');
      return comment;
    },
    async deleteTaskComment(taskId, commentId) {
      const raw = await apiRequest<unknown>(base, `tasks/${encodeURIComponent(taskId)}/comments/${encodeURIComponent(commentId)}`, { method: 'DELETE', token });
      const comment = taskCommentFrom(raw);
      if (!comment) throw new ApiError('服务器返回的评论数据无效，请刷新后重试。');
      return comment;
    },
    async getImagePolicy() {
      const raw = await apiRequest<Partial<ImagePolicy>>(base, 'images/policy', { token });
      const allowed = Array.isArray(raw.allowed_types) && raw.allowed_types.length > 0
        ? raw.allowed_types.filter((value): value is string => typeof value === 'string')
        : ['image/png', 'image/jpeg', 'image/gif', 'image/webp'];
      return {
        max_bytes: typeof raw.max_bytes === 'number' && raw.max_bytes > 0 ? raw.max_bytes : 20 * 1024 * 1024,
        max_per_upload: typeof raw.max_per_upload === 'number' && raw.max_per_upload > 0 ? raw.max_per_upload : 10,
        max_per_task: typeof raw.max_per_task === 'number' && raw.max_per_task > 0 ? raw.max_per_task : 50,
        max_per_comment: typeof raw.max_per_comment === 'number' && raw.max_per_comment > 0 ? raw.max_per_comment : 10,
        allowed_types: allowed,
      };
    },
    async uploadTaskImage(projectId, file) {
      const body = new FormData();
      body.append('file', file, file.name || 'screenshot.png');
      let response: Response;
      try {
        response = await fetch(`${base}/api/v1/projects/${encodeURIComponent(projectId)}/images`, {
          method: 'POST',
          headers: { Authorization: `Bearer ${token}` },
          body,
        });
      } catch {
        throw new ApiError('无法连接服务器，请检查地址和网络后重试。');
      }
      if (!response.ok) throw await failureFromResponse(response);
      return response.json() as Promise<TaskImage>;
    },
    async getTaskImageBlob(imageId, download = false) {
      let response: Response;
      try {
        response = await fetch(`${base}/api/v1/images/${encodeURIComponent(imageId)}${download ? '?download=1' : ''}`, {
          method: 'GET',
          headers: { Authorization: `Bearer ${token}` },
        });
      } catch {
        throw new ApiError('无法连接服务器，请检查地址和网络后重试。');
      }
      if (!response.ok) throw await failureFromResponse(response);
      return response.blob();
    },
    async deleteTaskImage(imageId) {
      await apiRequest<void>(base, `images/${encodeURIComponent(imageId)}`, { method: 'DELETE', token });
    },
    async listAssignableMembers(projectId) {
      const response = await apiRequest<unknown>(base, `projects/${encodeURIComponent(projectId)}/members`, { token });
      const record = response && typeof response === 'object' ? response as { items?: unknown } : {};
      const rawItems = Array.isArray(record.items) ? record.items : Array.isArray(response) ? response : [];
      return rawItems.flatMap(item => {
        if (!item || typeof item !== 'object') return [];
        const entry = item as Record<string, unknown>;
        if (entry.active === false || entry.account_active === false) return [];
        const id = String(entry.user_id ?? entry.id ?? '');
        if (!id) return [];
        return [{ id, username: String(entry.username ?? ''), display_name: String(entry.display_name ?? entry.username ?? ''), active: true }];
      });
    },
  };
}
