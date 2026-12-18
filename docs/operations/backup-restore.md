# FlowDev 备份、恢复与图片清理操作手册

> 当前功能仍在开发和验收中，尚未完成生产环境恢复演练，请勿用于生产恢复。

FlowDev 使用独立的 `backup` 容器生成完整的 PostgreSQL 逻辑备份和受数据库跟踪的图片归档。归档在离开进程前使用 AES-256-GCM 分帧认证加密，密钥不保存在仓库、容器镜像或备份目录中。

默认每周日 02:00（`Asia/Shanghai`）执行一次，保留最近 4 份成功的 `.fdb` 归档。支持手动备份、完整性校验、人工清理图片，以及由管理员显式发起的独立环境恢复。系统不会自动恢复或覆盖生产数据库。

## 1. 部署前准备

需要准备两个彼此独立的位置：

- `BACKUP_REMOTE_HOST_DIR`：备份存放目录。生产环境应使用独立磁盘、NAS 或其他独立主机挂载到此路径；它不能与 PostgreSQL 或图片使用同一份会同时丢失的存储。
- `BACKUP_KEY_HOST_FILE`：只有 32 个原始随机字节的密钥文件。至少把它保存在与备份目录不同的位置，并通过另外的受控流程保管副本。该文件内含二进制字节，不是文本口令。

备份镜像使用与应用容器相同的固定服务账号 UID `100`、GID `101`，以便读取和清理共享图片卷中的 `0600` 文件。备份服务对图片卷具有写权限，仅受信任的管理员应执行清理命令。Linux 主机需要让备份账号能够写入备份目录并读取密钥：

```sh
sudo install -d -o 100 -g 101 -m 0700 /srv/flowdev-backup-offsite
sudo install -d -o 100 -g 101 -m 0700 /srv/flowdev-secrets
sudo sh -c 'head -c 32 /dev/urandom > /srv/flowdev-secrets/backup.key'
sudo chown 100:101 /srv/flowdev-secrets/backup.key
sudo chmod 0400 /srv/flowdev-secrets/backup.key
```

不要把密钥放在 `BACKUP_REMOTE_HOST_DIR` 内。密钥丢失后现有归档无法解密；恢复时需要使用加密该归档的原始密钥文件。

在部署目录的 `.env` 中配置必要的值和可选调度参数：

```dotenv
POSTGRES_PASSWORD=替换为部署口令
BACKUP_REMOTE_HOST_DIR=/srv/flowdev-backup-offsite
BACKUP_KEY_HOST_FILE=/srv/flowdev-secrets/backup.key

# 以下均有默认值，可按需覆盖
BACKUP_TIMEZONE=Asia/Shanghai
BACKUP_WEEKDAY=0
BACKUP_TIME=02:00
BACKUP_RETENTION_COUNT=4
```

`BACKUP_WEEKDAY` 使用 `0` 到 `6` 表示周日至周六；`BACKUP_TIME` 为 24 小时制的 `HH:MM`。时区使用 IANA 名称并内置于二进制。若当地夏令时导致配置的墙上时间不存在，该周跳过，不提前或延后到另一个时刻。

首次启动或升级：

```sh
docker compose -f compose.yaml -f compose.backup.yaml up -d --build
docker compose -f compose.yaml -f compose.backup.yaml ps
docker compose -f compose.yaml -f compose.backup.yaml logs backup
```

日志出现 `backup worker ready` 和 `backup schedule: next run ...` 表示调度进程已启动。备份不会在应用写入时停服；`pg_dump` 使用只读可重复读快照，备份进程在数据库会话上持有维护锁，直到快照结束且所需图片读取完毕。普通业务写入可继续。

## 2. 手动备份、查看和校验

立即创建一份加密备份（仍遵守保留数量）：

```sh
docker compose -f compose.yaml -f compose.backup.yaml exec backup flowdev-backup backup
```

成功时标准输出为 JSON，含 `archive`、`created_at`、`size_bytes`、`images`、`pruned`。归档先写入备份目录中的私有临时文件，同步后原子改名发布；失败不会发布半成品或删除旧备份。

查看成功归档，新的在前：

```sh
docker compose -f compose.yaml -f compose.backup.yaml exec backup flowdev-backup list
```

解密验证归档头部、每帧认证标签、清单、文件哈希和截断情况，不向磁盘写明文：

```sh
docker compose -f compose.yaml -f compose.backup.yaml exec backup flowdev-backup verify \
  --archive /backup/remote/flowdev-backup-YYYYMMDDTHHMMSS.nnnnnnnnnZ-xxxxxxxx.fdb
```

验证失败返回非零退出码。校验成功只证明归档完整且与清单一致；灾难恢复演练仍需在独立环境执行下一节的数据库恢复和登录检查。

## 3. 备份内容与保留

- PostgreSQL 使用 `pg_dump --format=custom` 从一致快照导出，恢复使用 `pg_restore --single-transaction`。
- 归档包括所有未删除且未解除关联的图片记录对应文件，包括仍在使用的任务/评论附件和尚未提交的草稿。数据库中已被标记删除、移除或解除关联的图片不进入新归档。
- 数据库备份可能仍含已删除内容的记录或历史；需求未承诺备份中物理抹除已删数据。恢复后可以运行图片清理删除逻辑墓碑。
- 每个归档拥有随机盐值和文件独立子密钥，采用 AES-256-GCM。密钥、认证标签或密文被修改、帧被重排、归档被截断或追加数据都会导致验证失败。
- 只有符合 `flowdev-backup-时间戳-随机值.fdb` 的成功归档参与保留计数，其他文件和临时文件不会被保留任务删除。手动备份同样会推进保留窗口。
- 默认保留最近 4 份。由于默认每周一次，故障时最多可能损失接近一周的变更；这是已确认的恢复点取舍。需要更小窗口时可另外提高手动备份频率，保留份数仍由 `BACKUP_RETENTION_COUNT` 控制。

## 4. 恢复演练与故障恢复

恢复命令只为管理员显式调用。它拒绝把已配置的源数据库作为目标，也拒绝非空的目标数据库和非空的图片目录。始终使用新的独立数据库和新图片目录，不要指向生产数据。

1. 准备可访问的新 PostgreSQL 实例或新空数据库，以及独立目录。将所选归档复制到恢复环境并保留原加密状态。
2. 把原始密钥文件通过独立受控渠道放到恢复环境。不要将密钥与归档放入同一共享目录。
3. 在新的宿主机准备一个归 UID `100`、GID `101` 所有的私有恢复父目录，例如 `sudo install -d -o 100 -g 101 -m 0700 /srv/restore-target`。命令会在该父目录暂存校验后的文件，再安装 `images` 子目录。将归档和原始密钥分别放在独立挂载点，并让运行账号可读取。
4. 在能访问新数据库的备份镜像中执行恢复。以下示例中的占位符必须替换为目标和挂载路径：

```sh
docker run --rm \
  --mount type=bind,src=/secure/restore-archive,dst=/restore/archive,readonly \
  --mount type=bind,src=/secure/restore-key,dst=/run/secrets/flowdev_backup_key,readonly \
  --mount type=bind,src=/srv/restore-target,dst=/restore \
  -e 'DATABASE_URL=postgres://flowdev@source-placeholder:5432/flowdev?sslmode=disable' \
  -e 'BACKUP_ENCRYPTION_KEY_FILE=/run/secrets/flowdev_backup_key' \
  -e PGPASSWORD='新目标数据库口令' \
  flowdev-backup:deployed restore \
  --archive /restore/archive/flowdev-backup-YYYYMMDDTHHMMSS.nnnnnnnnnZ-xxxxxxxx.fdb \
  --target-database-url 'postgres://flowdev@new-postgres-host:5432/flowdev?sslmode=disable' \
  --target-image-dir /restore/images
```

`DATABASE_URL` 只用于识别并拒绝源目标及读取配置；恢复命令不会连接源库。`--target-database-url` 是实际接收数据的空库，口令建议通过 `PGPASSWORD` 提供而不要写入 URL 或命令历史。镜像名称按实际部署标签替换；若目标在 Compose 网络内，让一次性容器加入该网络。源/目标主机名、端口和数据库名相同即拒绝，即使大小写或用户不同；新集群需提供其真实的独立连接地址。目标目录必须不存在或为空，并且对 UID `100` 可写或父目录可写。

归档还记录源 PostgreSQL 集群标识和数据库 OID；恢复会读取目标身份，拒绝使用不同主机别名指向同一源库。缺少身份信息的旧归档会被拒绝自动恢复。备份源账号和恢复目标账号均须有权限执行 `pg_control_system()`。

恢复顺序与失败边界：

- 命令先认证解密到目标图片目录父级下的私有临时目录，并校验数据库转储和每个图片的 SHA-256，再开始写数据库。
- 目标库必须没有任何用户表、视图、序列等对象。`pg_restore` 在单个事务中恢复完整数据库结构、数据、序列和账号信息；任何 SQL 错误回滚数据库事务。
- 数据库恢复成功后才将校验过的图片目录改名到目标位置。如果此时图片安装失败，数据库可能已恢复但图片不完整；不要覆盖任何生产目标，另建空目标重做整个恢复即可。
- 归档若使用旧密钥，必须选择加密当时的原始密钥；系统不把密钥或明文数据库写进 `.fdb`。

备份及恢复的暂存目录包含明文；异常退出后可能遗留暂存文件。恢复结束时，如果暂存清理失败，命令会报告暂存目录和错误；数据库或图片可能已经恢复，重试前应先检查目标状态。确认所有相关恢复进程已经结束后，管理员应检查目标图片目录父级下的 `.flowdev-restore-*` 目录，核实其确属本次恢复的遗留文件后再手动删除；程序不会依据名称自动删除未知目录。备份进程下次取得维护锁时会清理遗留备份暂存文件。

恢复后验收：

```sh
docker compose -f compose.yaml -f compose.backup.yaml exec backup flowdev-backup verify --archive /backup/remote/归档文件名.fdb
```

还需在隔离环境连接恢复后的新服务，检查管理员和普通成员登录、项目/成员/任务数量与内容、任务附件及评论图片预览下载、历史与消息列表。将恢复服务配置为连接新库和恢复图片目录；演练通过前不要切换生产流量。切换由管理员人工决定，程序不会自动覆盖生产数据。

## 5. 图片清理与备份互斥

管理员手动清理不再被任务或评论引用的图片：

```sh
docker compose -f compose.yaml -f compose.backup.yaml exec backup flowdev-backup cleanup-images
```

只处理明确的逻辑墓碑：草稿被删除、评论删除或编辑移除附件、任务编辑解除图片关联。仍在使用的附件以及从未解除关联的草稿不会清理。先删除物理文件，再删除数据库墓碑，因此中途失败可以安全重试；文件已经丢失的墓碑也会被移除。

如需额外清理长期未关联的草稿，管理员可显式指定 UTC 截止日期，例如 `flowdev-backup cleanup-images --drafts-before 2026-01-01`。系统仅选择该日期之前创建且仍未关联任务或评论的草稿，日期至少须早于当前时间 24 小时。用户可能仍在其他设备编辑旧草稿，运行前应先核实；默认清理不会删除这些草稿。

清理旧草稿时先提交删除标记，再删除文件；中断后可重试。

清理和备份使用同一把 PostgreSQL 会话级咨询锁：

- 清理尝试非阻塞获取锁。如果备份正在持有锁，输出 `{"status":"paused_for_backup",...}` 且不删除任何文件或数据库记录，退出码为 0。稍后在备份完成后再次运行即可。
- 备份会等待正在进行的清理释放锁，然后持有锁完成快照导出和图片读取；期间新的清理暂停。备份失败或进程退出时数据库连接关闭，锁随之释放。
- 应用上传、任务/评论关联解除与删除草稿不再直接删除持久化文件；它们写入图片状态，由清理流程协调物理删除。因此备份快照引用的文件不会在归档期间被清理删掉。

当前清理由管理员手动触发，不提供自动定期物理删除，也不扫描来历不明的孤立文件。

## 6. 失败告警与排查

备份任何阶段失败都会写明确日志 `backup state: FAILED error=...`，手动命令返回非零退出码，并向每个当前有效的系统管理员写入持久消息（`kind=system.backup_failed`，消息列表可见），同时保留旧归档。若数据库本身不可用，持久消息无法写入；此时应结合容器日志和外部告警检查。

常见检查项：

- `open backup encryption key`、`backup encryption key must contain exactly 32 raw bytes`：检查密钥挂载路径、文件权限和原始字节长度。守护进程会记录 `backup state: FAILED`、尝试写入管理员告警并显示 `waiting in FAILED state`，不会进入频繁重启循环；修复挂载后重启服务，或在下次计划任务时重试。
- `pg_dump failed` / `pg_restore failed`：检查数据库连通性、版本、目标是否为空及口径一致的 `PGPASSWORD`；错误摘要不包含配置的数据库 URL。
- `referenced image ... unavailable` 或 `size does not match database metadata`：数据库有活动图片记录但文件缺失或大小异常，备份会安全失败并告警，不能生成不自洽归档。
- `permission denied`：确认备份目录、密钥和服务账号 UID/GID；不要把备份回退为世界可读权限。
- 手动 `restore` 返回非零：检查目标是否为同一源、是否已有对象或图片、密钥是否与该归档匹配。

磁盘空间 20%/10% 阈值告警由应用内磁盘监测模块负责，和备份失败告警分开配置与验证。
