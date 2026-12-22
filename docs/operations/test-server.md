# 测试服务器部署记录

- 主机：`24.233.0.241`；部署目录 `/opt/flowdev`，Compose 项目名 `flowdev`。
- 服务地址：`https://nodelink.135015.xyz/flowdev`；Nginx 将此前缀转发至 `127.0.0.1:18084`，原站点根路径保持原配置。
- PostgreSQL 数据目录 `/data/flowdev/postgres`；图片目录 `/data/flowdev/images`，由 Docker bind mount 持久化，数据库端口未向宿主机发布。
- 初始化凭据在创建后已从 `/opt/flowdev/.env` 移除；临时凭据单独保存在服务器 `/root/flowdev-initial-credentials`，权限为 `0600`。管理员首次登录须修改密码，完成后应删除该文件。
- 此次只部署基础 Compose 服务；每周备份及独立备份存储尚未启用，需按备份手册配置并验证。
- 服务器 `/data` 检查时可用约 65 GiB，低于规格初始预留 100 GB，需监测和扩容。
- 运维检查：`cd /opt/flowdev && docker compose -p flowdev ps`；`docker compose -p flowdev logs app`。Nginx 原配置备份为 `/etc/nginx/sites-available/nodelink.135015.xyz.conf.flowdev-predeploy`。
- 2026-12-18 验证：公网 HTTPS 健康检查、管理员临时密码登录和退出成功，首次登录要求改密；原域名根路径返回 HTTP 200。Nginx 检查存在与本部署无关的既有 `hk-api.token-hacker.com` 重复 server_name 警告。

- 2026-12-22 更新后端至 Git 提交 `7e24942`：保留原 Compose、Nginx、数据库及图片挂载；服务端新镜像为 `flowdev-app:7e24942`，旧镜像留存为 `flowdev-app:pre-7e24942`，旧源码留存于 `/opt/flowdev/backend.pre-7e24942`。本机和公网健康检查通过，新增协作表及 `tasks.parent_task_id` 已存在。
- 更新前停写生成数据库自定义格式备份及图片归档，存于服务器 `/data/flowdev/preupgrade-7e24942-final`，并复制到本地 `.scratch/preupgrade-7e24942-final`；两侧 SHA-256 校验通过，数据库备份目录和图片归档可读取。该快照含业务数据，应限制访问；这不是已验证的异地定期备份或恢复演练。
