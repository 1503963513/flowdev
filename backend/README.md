# 后端开发与首次启动

当前实现覆盖账号与认证、项目/成员/Git 仓库、文字任务与待办、任务流转与历史、任务讨论（文字与评论图片）以及截图/图片上传与任务图片管理。

需要 Go 1.24 或更新版本、Docker Desktop（含 Compose）、Node.js 和 Rust。Windows 桌面构建还需要 Visual Studio C++ 构建工具和 WebView2 Runtime。部署只需要 Docker 与由管理员配置 HTTPS 的 Nginx。新打开的终端才能读取新安装工具的用户 PATH。

## 启动隔离的本地环境

在 PowerShell 中设置以下环境变量（示例值必须替换，数据库密码至少 12 个字符）：

```powershell
$env:POSTGRES_PASSWORD = '<数据库密码>'
$env:INITIAL_ADMIN_USERNAME = '<管理员登录名>'
$env:INITIAL_ADMIN_PASSWORD = '<初始管理员密码>'
docker compose up -d --build
```

服务绑定 `127.0.0.1:8080`，数据库使用 Docker 命名卷且不暴露到主机。首次启动时空数据库自动创建系统管理员；后续启动不会重设已有管理员。初始化成功后建议从部署环境中移除初始管理员凭据，并尽快用客户端修改初始密码。初始密码 7 天后失效；系统管理员可重置临时密码，临时密码有效期为 7 天，首次登录要求修改。开发客户端的服务器地址可以使用 `http://127.0.0.1:8080`，公开部署必须由现有 Nginx 通过 HTTPS 代理。

## 数据库连接池

应用默认最多保留并使用 40 个 PostgreSQL 连接，可通过 `DB_MAX_OPEN_CONNS`（1–1000）和 `DB_MAX_IDLE_CONNS`（0 到最大连接数，省略时等于最大连接数）调整。原先无上限的池在 200 并发登录/操作时会超过 PostgreSQL 默认的 100 个连接上限并导致 `too many clients`。限制后多余请求在应用内排队；若调整数据库的 `max_connections`，应为管理连接、备份和恢复保留余量。

## 认证与账号接口

以下接口除登录外均需要 `Authorization: Bearer <token>`。系统管理员接口仅接受当前有效的系统管理员会话；普通成员访问返回 `403`。错误响应为 JSON，`409` 用于最后一名有效管理员保护或登录名冲突，`422` 用于账号及 CSV 校验，校验详情位于 `fields`。

- `GET /health`：健康检查。
- `POST /api/v1/auth/login`：登录，请求体 `{username,password,remember}`。连续 5 次失败后暂时限制登录 15 分钟。
- `POST /api/v1/auth/change-password`：自行验证旧密码并设置新密码；旧会话全部失效，当前设备获得新令牌。
- `GET /api/v1/auth/me`：查询当前会话，`user.is_system_admin` 表示当前角色。
- `POST /api/v1/auth/profile`：修改自己的显示名称，请求体 `{display_name}`。
- `POST /api/v1/auth/logout`：撤销当前会话，返回 `204`。
- `GET /api/v1/admin/users?q=&active=&page=&page_size=`：分页查询账号；`page_size` 最大 200。结果含角色、状态、临时密码到期时间与本进程内限速截止时间。
- `POST /api/v1/admin/users`：创建单个账号，请求体 `{username,display_name,is_system_admin}`；返回 `{user,temporary_password}`，临时密码仅本次响应可见。
- `POST /api/v1/admin/users/import`：批量创建，请求体 `{csv}`，表头为 `username,display_name`。先校验全文件，再在单个事务中创建；有错误或已存在登录名时不创建任何账号。成功返回 `{credentials:[...]}`，临时密码仅本次响应可见，每个账号密码不同。
- `POST /api/v1/admin/users/{id}/reset-password`：生成新临时密码并撤销该账号全部会话；旧密码立即失效，返回 `{user,temporary_password}`。
- `POST /api/v1/admin/users/{id}/disable`、`POST /api/v1/admin/users/{id}/enable`：停用或启用账号；停用立即撤销全部会话。最后一名有效系统管理员不可停用或降权。
- `POST /api/v1/admin/users/{id}/role`：调整角色，请求体 `{is_system_admin:true|false}`；权限即时生效，同样保护最后一名有效系统管理员。
- `POST /api/v1/admin/users/{id}/unlock`：解除该账号的登录失败限速。
- `GET /api/v1/admin/audit-logs?action=&page=&page_size=`：分页查看账号管理操作记录，包含操作者、对象、动作、时间及摘要；不记录密码。

账号不永久删除。显示名称可修改；登录名不区分大小写唯一。CSV 支持 UTF-8 BOM、逗号分隔、引号转义以及 `username,display_name` 或 `登录名,显示名称` 表头，单次最多 5000 个账号。敏感响应均带 `Cache-Control: no-store`。

## 项目、成员与仓库接口

以下接口需要有效的已完成改密会话。系统管理员可查看和管理全部项目，但不会自动成为项目管理员；普通用户只能查看自己有效加入的项目。无权访问的项目详情、成员和活动统一返回 `404`，不泄露项目是否存在。项目管理员或系统管理员可维护所属项目；普通成员只读。

- `GET /api/v1/projects?q=&page=&page_size=`：返回当前用户可访问的项目分页列表，包含有效成员数、仓库数、`unfinished_task_count`（任务模块接入前为 `0`）、`is_project_admin`（是否为实际项目管理员）与 `can_manage`。
- `POST /api/v1/projects`：仅系统管理员创建项目。请求体 `{name,description,admin_ids,member_ids,repositories?}`；名称全局不区分大小写唯一，`admin_ids` 至少包含一名有效账号。创建项目与初始成员、仓库在同一事务内完成。
- `GET /api/v1/projects/{id}`：返回 `{project,members,repositories}`。成员项包含显示名称、登录名、账号有效状态、系统管理员标记、项目角色和加入时间；停用账号的成员关系保留并标记为非有效。
- `PATCH /api/v1/projects/{id}`：修改 `{name?}` 或 `{description?}`。
- `POST /api/v1/projects/{id}/archive` 与 `POST /api/v1/projects/{id}/restore`：项目管理员或系统管理员归档/恢复项目。归档后项目资料与仓库只读，成员管理仍可用。
- `GET /api/v1/projects/{id}/members`：返回 `{items:[...]}`。`GET /api/v1/projects/{id}/member-candidates?q=&page=&page_size=` 供项目管理员或系统管理员搜索可添加的有效账号，已加入项目的账号不会重复返回。
- `POST /api/v1/projects/{id}/members`：请求体 `{user_id,project_role}`，角色为 `member` 或 `project_admin`。
- `PATCH /api/v1/projects/{id}/members/{userId}`：请求体 `{project_role}`，调整项目角色；`DELETE` 同路径移出成员。最后一名有效项目管理员不能被移出、降为普通成员，也不能通过账号停用流程停用。
- `POST /api/v1/projects/{id}/repositories`：请求体 `{name,url}`，链接仅接受无内嵌账号信息的 HTTP/HTTPS 地址，名称在项目内不区分大小写唯一。`PUT` 或 `PATCH /api/v1/projects/{id}/repositories/{repoId}` 可修改名称或链接，`DELETE` 删除仓库。
- `GET /api/v1/projects/{id}/activity?page=&page_size=`：分页返回项目和仓库变更、成员添加/移除及角色变化记录，包含操作者与时间。记录不保存密码或敏感凭据。

账号被停用后所有会话立即失效、项目访问立即失效，但项目成员记录保留；重新启用后恢复原项目角色。项目成员被移出后立即无法访问项目，其登录会话仍可用于其他项目。接口的并发角色修改与停用通过事务内权限复核和数据库锁串行化。

## 文字任务与待办接口

以下接口同样需要有效的已完成改密会话。项目任务只对有效项目成员和系统管理员可见；非成员访问返回 `404`。停用账号、移出项目或归档后立即按任务权限规则生效。已归档项目允许读取任务和历史，但创建、编辑、分派、认领及所有流转操作返回 `409 project_archived`。

任务对象字段：`id,number,project_id,project_name,project_archived,title,description,priority,status,due_at,creator,assignee,version,overdue,can_edit,can_assign,can_claim,can_start,can_submit,can_transfer,can_accept,can_reject,can_cancel,can_reopen,created_at,updated_at`。短编号形如 `FD-000001`，全局唯一。优先级为 `low|normal|high|urgent`（默认 `normal`），状态为 `pending|in_progress|pending_acceptance|completed|cancelled`，本任务阶段新建任务均为 `pending`。`creator` 和 `assignee` 包含 `id,username,display_name,active`，未分派时 `assignee` 为 `null`。各 `can_*` 字段是服务端按当前操作者与任务状态计算的权限提示。

- `GET /api/v1/projects/{id}/tasks`：项目任务分页列表。默认只返回未完成（排除 `completed`、`cancelled`）并按最近更新倒序；查询参数 `q`（标题或编号）、`status`（具体状态或 `all`）、`assignee_id`、`unassigned=true`、`priority`、`sort`（`updated_desc|created_desc|due_asc|priority_desc`）、`page`、`page_size`。
- `POST /api/v1/projects/{id}/tasks`：所有有效项目成员或系统管理员创建任务。请求体 `{title,description?,priority?,assignee_id?,due_at?,image_ids?}`；`image_ids` 为本人已上传且尚未绑定任务的草稿图片 ID；`title` 必填，`assignee_id` 可为空或必须是本项目有效成员。允许过去或未来的 RFC3339 `due_at`。
- `GET /api/v1/tasks/{id}`：任务详情，返回 `Task` 及服务端权限提示；无权访问统一返回 `404`。
- `PATCH /api/v1/tasks/{id}`：创建人、当前负责人、有效项目管理员或系统管理员编辑。请求体必须包含当前 `version`，并可包含 `title`、`description`、`priority`、`due_at`、`image_ids`；`due_at: null` 清空截止时间，省略则保留；`image_ids` 省略表示不修改图片，空数组表示清空，非空数组表示替换附件。版本过期返回 `409 task_conflict`。普通成员对他人任务修改返回 `403`。
- `POST /api/v1/tasks/{id}/assign`：有效项目管理员或系统管理员分派未分派任务，请求体 `{assignee_id,version?}`。`assignee_id` 必须是本项目有效成员；仅未分派且状态为 `pending` 的任务可分派，冲突返回 `409 task_already_assigned` 或 `409 task_not_assignable`。
- `POST /api/v1/tasks/{id}/claim`：有效项目成员认领未分派任务，请求体可选 `{version?}` 或空对象。并发认领首个成功，其余返回 `409 task_already_assigned`。
- `GET /api/v1/tasks`：个人入口分页列表，`scope=todo`（默认，当前负责人未完成任务，按截止近到远、无截止排后）、`created`（本人创建，默认最近更新倒序）、`review`（本人创建或项目管理范围内的待验收任务）；支持 `project_id,q,status,priority,sort,page,page_size`。个人入口仍受项目访问权限约束。

### 任务流转与历史

所有流转接口均可选传当前 `version`，传入过期版本时返回 `409 task_conflict`；所有成功流转都会递增任务版本并在同一事务写入 `task_history`。无效状态返回 `409 invalid_task_transition`，无操作权限返回 `403`，无权对象返回 `404`。

- `POST /api/v1/tasks/{id}/start`：仅当前有效负责人可开始待处理任务，请求体可选 `{version?}`，状态变为 `in_progress`。
- `POST /api/v1/tasks/{id}/submit`：仅当前有效负责人可提交处理中任务，请求体可选 `{version?}`，状态变为 `pending_acceptance`。
- `POST /api/v1/tasks/{id}/transfer`：当前负责人、有效项目管理员或系统管理员可转派已有负责人的待处理/处理中任务，请求体 `{assignee_id,note?,version?}`；保留原状态并立即生效，目标必须是其他有效项目成员。待验收任务须先退回处理中再转派。
- `POST /api/v1/tasks/{id}/accept`：创建人、有效项目管理员或系统管理员验收待验收任务，请求体可选 `{note?,version?}`；状态变为 `completed`。
- `POST /api/v1/tasks/{id}/reject`：同一验收权限，请求体 `{reason,version?}`，`reason` 必填；状态回到 `in_progress`。
- `POST /api/v1/tasks/{id}/cancel`：创建人、有效项目管理员或系统管理员取消未完成任务，请求体可选 `{note?,version?}`；状态变为 `cancelled`。
- `POST /api/v1/tasks/{id}/reopen`：创建人、有效项目管理员或系统管理员重新打开 `completed` 或 `cancelled` 任务，请求体可选 `{due_at?,note?,version?}`。任务回到 `pending`，原负责人仍是有效项目成员则保留，否则清为未分派；省略 `due_at` 保留原截止时间，`due_at: null` 清空，返回结果计算 `overdue`。
- `GET /api/v1/tasks/{id}/history?page=&page_size=`：所有可访问该任务的项目成员和系统管理员可分页查看历史，按时间倒序返回 `{items:[{id,task_id,actor_id,actor_username,actor_name,action,details,created_at}],total,page,page_size}`。记录创建、初始分派、认领、转派、字段修改、开始、提交、验收通过/退回、取消和重开，`details` 保存变更前后值、说明或退回原因。

项目 `unfinished_task_count` 已接入真实任务统计（不包含 `completed`、`cancelled`）。并发任务更新采用 `version` 乐观锁；服务端所有变更在事务内复核账号角色、项目成员身份与任务权限。

## 任务讨论接口

所有有效项目成员与系统管理员均可查看讨论和发布文字、图片；评论作者可编辑或删除自己的评论，项目管理员和系统管理员可删除任意评论但不能代改他人评论。非成员或已移除成员访问返回 `404`，无权修改返回 `403`，归档项目允许读取但新增、编辑和删除返回 `409 project_archived`。

评论对象字段为 `id,task_id,author,content,images,version,edited_at,deleted,deleted_at,deleted_by,can_edit,can_delete,created_at,updated_at`。`author`、`deleted_by` 使用任务人员结构 `{id,username,display_name,active}`，显示当前资料；`images` 与任务图片元数据结构相同并带 `comment_id`。评论正文去除首尾空白后最多 10000 个字符，正文与图片不可同时为空；纯图片评论允许空正文。`images` 仅返回当前仍关联且未删除的图片。

- `GET /api/v1/tasks/{id}/comments?page=&page_size=`：按 `created_at DESC,id DESC` 分页返回 `{items,total,page,page_size}`。已删除评论保留在列表中，返回 `deleted:true`、空 `content`、空 `images`、删除操作者 `deleted_by` 与 `deleted_at`，不返回原文或图片；`can_edit`、`can_delete` 由服务端按当前权限与归档状态计算。
- `POST /api/v1/tasks/{id}/comments`：请求体 `{content,image_ids?}`，返回 `201` 与评论对象。图片必须由当前用户上传、属于同一项目且尚未被任务或评论引用；单条评论最多图片数由 `IMAGE_MAX_PER_COMMENT` 配置，默认 10。创建在同一事务内绑定图片并写入 `comment.created` 历史。
- `PATCH /api/v1/tasks/{id}/comments/{commentId}`：仅作者可编辑，请求体 `{content?,image_ids?,version?}`，至少提供正文或图片字段。`image_ids` 是评论最终保留的完整图片列表；`version` 可选，提供时必须等于当前版本，过期返回 `409 comment_conflict`。成功递增 `version` 并设置 `edited_at`；从评论移除的图片立即不可下载或复用，等待管理员清理。删除后的评论返回 `409 comment_deleted`。修改与 `comment.updated` 历史同事务写入。
- `DELETE /api/v1/tasks/{id}/comments/{commentId}`：作者、有效项目管理员或系统管理员可删除；返回 `200` 与删除后的评论墓碑。首次删除清空正文、解绑并禁用图片下载、记录 `deleted_by/deleted_at` 与历史 `comment.deleted`；重复删除幂等并保留首位删除操作者和时间。

`GET /api/v1/tasks/{id}/history` 同时记录评论创建、修改、删除。历史 `details` 只保存评论 ID、修改了正文的标志及图片增减数量，不保存评论原文、图片文件名或已删图片。评论修改任务数据时不递增任务 `version`。

## 截图与图片接口

图片二进制保存在服务端独立持久化目录，按服务器 UTC 上传日期 `YYYY/MM/DD` 分目录并使用随机文件名；原始文件名仅作为元数据保存。默认单张最大 20 MB，单次选择最多 10 张，单任务最多 50 张，单条评论最多 10 张，可通过环境变量 `IMAGE_STORAGE_DIR`、`IMAGE_MAX_BYTES`、`IMAGE_MAX_PER_UPLOAD`、`IMAGE_MAX_PER_TASK`、`IMAGE_MAX_PER_COMMENT` 配置。Docker Compose 将 `image_data` 卷挂载到 `/data/images`。

- `GET /api/v1/images/policy`：返回 `{max_bytes,max_per_upload,max_per_task,max_per_comment,allowed_types}`，供客户端调整上传限制与提示。
- `POST /api/v1/projects/{id}/images`：有效项目成员或系统管理员上传单张草稿图片；推荐 `multipart/form-data` 的 `file` 字段，也兼容请求体为图片二进制并通过 `?filename=` 提供原文件名。服务端按文件内容识别 PNG、JPEG、GIF、WebP，不信任扩展名或声明类型；返回 `TaskImage{id,project_id,task_id,comment_id?,original_name,mime_type,size,url,download_url,created_at}`。非成员返回 `404`，归档项目返回 `409 project_archived`，超过大小返回 `413 image_too_large`，伪造或损坏图片返回 `422 validation_failed`。
- `GET /api/v1/images/{id}`：有效项目成员或系统管理员下载已关联任务或未删除评论的图片；草稿图片仅仍具有项目访问权限的上传者本人可读取。已删除评论或从评论移除的图片立即不可读取。`?download=1` 返回附件下载响应，否则以内联方式预览；响应带 `X-Content-Type-Options: nosniff` 与 `Cache-Control: private, no-store`，不公开物理目录。
- `DELETE /api/v1/images/{id}`：仅上传者可删除尚未绑定任务或评论的普通草稿图片；已关联内容返回 `409 image_in_use`，应先通过任务或评论编辑移除附件。从评论移除或随评论删除的图片会被标记为不可访问并保留供管理员手动清理，同时不能再次绑定或由上传者下载。
- 任务与评论创建、编辑在服务端事务内校验并绑定本人上传的同项目草稿图片；提交任一步失败会回滚正文、评论与附件变更，任务版本冲突不会覆盖已有图片。`Task` 的 `images` 字段只返回当前任务图片元数据，评论图片通过评论对象返回。
## 消息与桌面通知接口

消息与任务、历史分开持久化，默认保留 180 天，可通过 `NOTIFICATION_RETENTION_DAYS` 配置；到期只清理消息，不删除任务、评论或历史。后台工作线程每 5 秒扫描截止提醒并执行保留期清理。

- `GET /api/v1/notifications?status=all|unread|read&page=&page_size=`：返回 `{items,total,unread_count,page,page_size}`。消息字段为 `{id,kind,title,body,project_id?,task_id?,read_at,created_at,accessible}`。失去任务或项目访问权后，旧消息仍保留但返回 `accessible:false`、`kind:"restricted"`、通用标题正文且不返回项目/任务编号；恢复成员资格后重新返回原内容。
- `GET /api/v1/notifications/{id}`：查看当前用户自己的单条消息；其他用户的消息统一返回 `404`。
- `POST /api/v1/notifications/{id}/read`：仅标记该条消息，返回 `{notification,unread_count}`，重复调用幂等；`POST /api/v1/notifications/read-all` 返回 `{updated,unread_count}`。已读状态保存在服务端并按用户跨设备同步。
- `GET /api/v1/notifications/stream?after_id=N`：SSE 实时流。`event: notification` 的 `data` 为消息对象；`event: read` 为 `{id,read_at,unread_count}`；`event: read_all` 为 `{unread_count}`；每 15 秒发送注释心跳。服务端支持按 `after_id` 回放期间消息；省略 `after_id` 从当前最新开始，显式传 `0` 回放保留期内全部消息。客户端断线期间通过轮询同步消息，Nginx 代理该路径需关闭缓冲并延长读取超时。
- `GET /api/v1/notifications/devices`：返回 `{items:[{device_id,platform,desktop_enabled,updated_at}]}`。`PUT /api/v1/notifications/devices/{deviceId}` 请求体 `{platform?:"windows"|"macos"|"web",desktop_enabled:boolean}` 按“用户 + 设备”保存桌面弹窗开关，不同设备互不影响。桌面系统弹窗由客户端按此开关决定，服务端仍持久化全部消息。

通知由业务事务在同一提交中写入：新分派/转派、认领、提交验收、验收/退回、取消/重开、截止时间修改、评论创建、项目归档/恢复均排除操作者并校验接收人当前访问权。截止提醒按任务与最终截止时间记录已发送阶段：临近 24 小时、到期、创建/修改时已超期分别去重；新分派合并临近提醒，转派不补发已触发阶段；服务恢复时若临近与到期均错过只补发到期提醒。项目归档期间扫描暂停，恢复后未来截止任务继续未触发提醒，已超期任务向当前负责人（未分派时为有效项目管理员）发送一次恢复汇总。`NotifySystemAdmins` 为备份、磁盘告警提供系统管理员消息写入入口。

服务启动后监测图片目录所在文件系统的可用空间：默认低于 20% 和 10% 分别产生管理员消息并写日志，恢复后再次跌破可重新告警。可使用 `DISK_MONITOR_PATH`、`DISK_WARNING_PERCENT`、`DISK_CRITICAL_PERCENT` 和 `DISK_MONITOR_INTERVAL_SECONDS` 配置路径、阈值和检查周期；默认每 60 秒检查。状态保存在进程内，重启后若仍处于低空间状态会再提醒。路径必须位于需要监测的持久化文件系统；备份目录若在其他文件系统，需另行监控。

## 备份、恢复与告警命令

独立命令 `flowdev-backup` 见 `cmd/flowdev-backup`，镜像定义见 `Dockerfile.backup`。备份功能仍在验收中，默认 Compose 不启动它，请勿在生产数据上运行备份、恢复或图片清理；隔离验证步骤见 `docs/operations/backup-restore.md`。计划默认每周日 02:00（`Asia/Shanghai`）加密备份并保留最近四份。

- `flowdev-backup daemon`：常驻每周调度。
- `flowdev-backup backup`：立即创建 `.fdb` 加密归档；成功输出 JSON，失败写 `backup state: FAILED` 日志并向有效系统管理员写入 `system.backup_failed` 消息。
- `flowdev-backup list`：按新到旧列出成功归档。
- `flowdev-backup verify --archive PATH`：校验加密认证、清单和所有文件摘要。
- `flowdev-backup restore --archive PATH --target-database-url URL --target-image-dir DIR`：仅管理员手动恢复到新空库及新图片目录，拒绝源数据库或非空目标。
- `flowdev-backup cleanup-images`：清理删除、评论移除或任务解除关联的图片；备份持锁时返回 `paused_for_backup` 而不删除。草稿直接删除现在保留逻辑墓碑，统一由受锁保护的清理物理删除，避免备份快照后文件被并发删除。

归档包含 `pg_dump --format=custom` 的一致快照和活动图片，使用每归档独立盐值与 AES-256-GCM 认证分帧。密钥文件必须为独立保存的 32 原始字节，不放入 `BACKUP_DIR`。备份/恢复真实 PostgreSQL 集成测试默认跳过，设置 `FLOWDEV_BACKUP_INTEGRATION_ADMIN_URL` 后运行 `go test ./internal/backup -run TestPostgresBackupRestoreIntegration -v`；环境需包含 `pg_dump`/`pg_restore`。

## 测试

在后端目录运行 `go test ./...`。真实数据库集成测试默认跳过；在隔离的 PostgreSQL 测试数据库设置 `TEST_DATABASE_URL` 后再次运行，测试会创建并清除自己的临时 schema。不要将凭据提交到仓库。

规模容量验收使用独立命令 `flowdev-scale`，仅在新建的一次性隔离环境中运行。默认面向 1,000 账号、200 同时在线连接执行 60 秒混合读写并核对实时消息送达；它创建的数据不会自动清理。已验证的环境、命令、实测延迟、资源配额和适用边界见 `docs/operations/scale-validation.md`。
