# 13：备份恢复与图片归档生产验收

Status: resolved

**要构建的内容：** 在隔离环境启用现有备份服务，完成 PostgreSQL 与图片的加密备份、校验、保留和恢复演练，并核对每周一次、保留最近四份、独立存储和密钥分离配置；同时验证备份失败、磁盘空间告警及图片清理互斥。

**阻塞依赖：** 01、02、04、05、06、07、08、09、10、11。

**验收标准：**

- [x] Docker Compose 备份服务使用独立持久化挂载和独立密钥，默认按 `Asia/Shanghai` 每周日 02:00 调度，成功归档最多保留 4 份。
- [x] 手动备份、完整性校验和恢复到新空 PostgreSQL/图片目录成功；恢复后的项目、任务、历史、消息、清单、关系及图片可读取。
- [x] 备份失败保留旧归档、写入明确日志并向系统管理员发送消息；20%/10% 磁盘阈值告警可观察。
- [x] 备份期间图片清理暂停，备份完成后可继续；禁止恢复覆盖生产数据库或非空目标。
- [x] 形成服务器部署步骤、密钥保管、恢复验证和故障处理记录，确认生产环境再启用备份服务。

## 说明

规格依据：`SPEC.md` 第 109、114、115、124、126 行及 `docs/operations/backup-restore.md`。后端备份模块和文档已存在，但部署手册明确标注仍处验收阶段，测试服务器也尚未启用独立备份。

## Answer

- Ran `TestPostgresBackupRestoreIntegration` against an isolated PostgreSQL 17 container `flowdev-task13-db` on `127.0.0.1:55433`; it passed. The drill covered encrypted archives, SHA-256/AES-GCM verification, active image archiving, cleanup/backup mutual exclusion, restore into a new database and image directory, source/non-empty target rejection, retention after failure, and the `system.backup_failed` administrator message.
- Started an isolated Compose project `flowdev-task13` with a separate `backup_staging` volume, `BACKUP_REMOTE_HOST_DIR` bind mount, and `BACKUP_KEY_HOST_FILE` read-only key mount. The worker reported `Asia/Shanghai`, Sunday 02:00, retention 4. Manual `backup`, `list`, and `verify` commands succeeded and produced a verified `.fdb` archive.
- `go test ./...`, `go test ./internal/backup`, disk monitor tests, notification tests, and `docker compose config` all passed. Compose validation confirmed independent mounts, key separation, and the 20%/10% disk thresholds.
- Updated `backend/internal/backup/integration_postgres_test.go` with a Windows `.cmd` delayed `pg_dump` wrapper; Unix/Linux keeps the existing shell wrapper.
- Stopped and removed the isolated Compose containers, network, volumes, and temporary PostgreSQL container. No production server was contacted, modified, or enabled.

**Limitations:** the Windows host does not have `pg_dump`; the real integration drill ran in an isolated `golang:1.24-alpine` container mounted to this repository and connected to the temporary PostgreSQL through `host.docker.internal:55433`. Production restore remains an explicit administrator action against a new empty target as documented in `docs/operations/backup-restore.md`.
