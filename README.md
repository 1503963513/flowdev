# FlowDev

FlowDev 是面向团队内部的开源项目与任务管理系统。项目经理和团队成员可以围绕项目分派、跟踪和验收任务，通过截图、讨论和通知协作。服务端自行部署，桌面客户端支持 Windows 和 macOS。

> 本项目仍在持续开发与验收中。部署前请结合实际环境验证功能、备份恢复和客户端安装流程。

## 功能

- **项目与成员**：维护项目资料、Git 仓库、项目成员和管理员；支持项目归档与恢复。
- **任务协作**：创建、分派、认领和转派任务，跟踪状态、截止时间、讨论及历史；提供列表、看板、工作台和个人待办。
- **组织工作**：项目分类与多标签、检查清单及模板、批量操作、任务关联与阻塞提示；子任务可独立分派和验收。
- **图片与截图**：粘贴、拖拽或选择图片，支持桌面截图、图片标注和下载。
- **消息提醒**：消息中心、已读同步、桌面通知与截止提醒。
- **账号管理**：系统管理员管理账号、角色和审计记录，用户可修改个人资料和密码。

## 技术栈与目录

- 桌面客户端：Tauri 2、React、TypeScript、Vite
- 服务端：Go、PostgreSQL、Docker Compose
- `frontend/`：桌面客户端与前端代码
- `backend/`：服务端、数据库迁移和运维命令
- `docs/operations/`：部署、备份恢复与验收文档
- `SPEC.md`：项目规格文档

## 部署服务

在 Linux/amd64 服务器上安装 Docker 和 Docker Compose，然后创建部署目录并下载 Compose 配置，无需克隆源码：

```sh
mkdir -p flowdev && cd flowdev
curl -fsSLo compose.yaml https://raw.githubusercontent.com/1503963513/flowdev/master/compose.dockerhub.yaml
```

在部署目录创建 `.env`，设置以下变量：

```dotenv
POSTGRES_PASSWORD=替换为至少12个字符的数据库密码
INITIAL_ADMIN_USERNAME=替换为管理员登录名
INITIAL_ADMIN_PASSWORD=替换为初始管理员密码
```

妥善保管这些凭据，不要将 `.env` 提交到仓库。配置默认使用 `zhuoer1/flowdev:git-4097c0b` 镜像；需要切换版本时，可在 `.env` 中设置 `FLOWDEV_IMAGE=zhuoer1/flowdev:版本标签`。然后运行：

```sh
docker compose pull
docker compose up -d
docker compose ps
docker compose logs app
```

检查 `http://127.0.0.1:8080/health`。默认配置只将服务绑定到服务器本机的 `127.0.0.1:8080`，数据库不对外暴露；数据库和图片分别保存在 Docker 命名卷中。首次启动空数据库时会创建初始管理员，已有数据库不会重新创建或重设管理员。首次登录后修改初始密码，初始化完成后从部署环境移除初始管理员凭据并重新创建应用容器。

公网或团队部署需要自行配置域名、HTTPS 证书与 Nginx 反向代理。消息实时连接使用 SSE，Nginx 需要关闭该接口的代理缓冲并设置合适的读取超时；图片上传上限也需与代理配置匹配。完整配置见[部署说明](docs/operations/deployment-release.md)。

镜像仅包含服务端；桌面客户端需另外安装。服务升级和数据持久化说明见[部署说明](docs/operations/deployment-release.md)。开发者也可以克隆源码后，使用仓库内的 `compose.yaml` 从源码构建服务端。

## 开始使用

1. 启动桌面客户端，在登录页填写服务地址；本机部署可填写 `http://127.0.0.1:8080`，远程部署使用配置好的 HTTPS 地址。
2. 使用初始管理员账号登录并修改密码，然后在「账号管理」中为团队成员创建账号。
3. 创建项目、添加项目成员和 Git 仓库，再在项目中创建任务并分派负责人。
4. 成员可在「我的待办」中处理任务、补充截图和评论、提交验收；消息中心和桌面通知用于跟踪变化。

桌面客户端可使用已有安装包，或按照下方步骤从源码构建。

## 本地开发与打包

安装 Node.js、Rust、Go 1.24 或更新版本、Docker Compose，以及目标平台的 Tauri 构建依赖。Windows 桌面开发需要 Visual Studio C++ 构建工具和 WebView2；macOS 客户端需在 macOS 上构建。

启动上述服务后，在 `frontend/` 目录运行：

```sh
npm ci
npm run tauri -- dev
```

客户端登录页面的本地服务器地址填写 `http://127.0.0.1:8080`。仅运行前端网页开发服务器可使用 `npm run dev`；桌面截图和系统通知等原生能力需要在 Tauri 客户端中验证。

在目标平台构建桌面客户端：

```sh
cd frontend
npm ci
npm run tauri -- build
```

默认构建产物位于 `frontend/src-tauri/target/release/bundle/`。macOS 上首次使用截图和通知等功能时，需要按系统提示授权。

## 测试

```sh
# 前端测试和生产构建
cd frontend
npm ci
npm test
npm run build
```

```sh
# 后端测试
cd backend
go test ./...
```

部分后端集成测试需要独立的 PostgreSQL 测试数据库和额外环境变量；配置与接口说明见[后端 README](backend/README.md)。不要在生产数据库上运行测试或规模验证。

## 数据与备份

图片保存在服务端持久化目录，按上传日期分目录存储。默认 Compose 不启动备份容器。项目提供独立的数据库与图片备份工具，默认计划为每周一次、保留最近四份；启用方法和恢复步骤见[备份与恢复手册](docs/operations/backup-restore.md)。该功能仍在验收中，生产使用前应在隔离环境完成恢复演练，并将备份和密钥独立保管。

## 参与贡献

欢迎通过 GitHub Issue 反馈问题和提出建议，也欢迎提交 Pull Request。提交前请描述变更及验证方式，并避免提交密码、私钥、个人数据或生产备份。

## 开源协议

本项目采用 [MIT License](LICENSE)。第三方依赖和资源分别遵循各自的许可条款。
