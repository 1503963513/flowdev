# FlowDev 部署与客户端发布

发布与规模验收仍在进行中；生产启用前须完成独立存储和恢复演练，以及跨平台与规模验收。

## 服务部署

准备 Docker、Compose、公司域名、HTTPS 证书及公司维护的 Nginx。单机初始容量规划约 100 GB；数据库、图片和独立备份的实际容量需持续监控。`compose.yaml` 将应用绑定到宿主机 `127.0.0.1:8080`，数据库不对外开放。

在部署目录创建不纳入版本控制的 `.env`，限制其读取权限，设置 `POSTGRES_PASSWORD`、`INITIAL_ADMIN_USERNAME` 和 `INITIAL_ADMIN_PASSWORD`。初次启动：

```sh
docker compose up -d --build
docker compose ps
docker compose logs app
```

确认健康后，通过 HTTPS 登录并立即修改初始管理员密码；初始化成功后从部署环境移除初始管理员凭据，重新创建应用容器。已有数据库不会因重新设置初始化变量而重置管理员。升级前验证独立备份，不要删除或重建数据卷；参见[备份恢复手册](backup-restore.md)。

## Docker Hub 镜像发布与部署

应用镜像仓库为 `zhuoer1/flowdev`，下面的构建面向 Linux/amd64。镜像只包含 Go 服务端，桌面客户端需要另外构建和分发。`compose.yaml` 的 `FLOWDEV_IMAGE` 未设置时使用本地构建标签 `flowdev-app:local`；服务器应显式填写已发布的版本标签，不依赖浮动的 `latest`。

在构建机器的仓库根目录，使用对应源码提交号或版本号作为标签：

```sh
docker login
docker buildx build --platform linux/amd64 --load -t zhuoer1/flowdev:<版本标签> ./backend
docker image inspect zhuoer1/flowdev:<版本标签> --format '{{.Os}}/{{.Architecture}}'
docker push zhuoer1/flowdev:<版本标签>
```

将 `<版本标签>` 替换为实际标签；同一发布版本应使用独立标签并记录对应源码提交。推送需要有该 Docker Hub 仓库写入权限的账号。

在服务器上准备本仓库的 `compose.yaml` 和不纳入版本控制的 `.env`。除首次初始化所需的数据库密码和管理员凭据外，在 `.env` 中设置：

```dotenv
FLOWDEV_IMAGE=zhuoer1/flowdev:<已发布的版本标签>
```

在该目录执行：

```sh
docker compose pull app
docker compose up -d --no-build
docker compose ps
curl -fsS http://127.0.0.1:8080/health
```

Compose 项目名、执行目录以及数据库和图片卷名称应与原部署保持一致；`--no-build` 确保使用拉取的镜像，服务器无需构建服务端源码。若原部署使用了 `-p flowdev`，上述命令也应继续使用该参数。升级时先验证数据库和图片备份，再更新 `FLOWDEV_IMAGE` 并重复拉取和启动步骤；不要删除数据卷。备份容器为独立镜像，默认不会启动，使用前请阅读[备份恢复手册](backup-restore.md)。

## Nginx 参考配置

域名、证书与 Nginx 由管理员配置。以下为 HTTPS 服务配置示例，替换域名及证书路径并合并到现有配置，执行 `nginx -t` 后重载。HTTP 入口应重定向至 HTTPS；不要将 8080 或数据库端口公开。上传上限应大于服务端单图限制及 multipart 开销，调整图片限制时同步调整。

```nginx
server {
    listen 443 ssl;
    server_name flowdev.example.com;
    ssl_certificate /path/to/fullchain.pem;
    ssl_certificate_key /path/to/privkey.pem;
    client_max_body_size 25m;

    location = /api/v1/notifications/stream {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 1h;
    }
    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_read_timeout 60s;
    }
}
```

检查 `https://公司域名/health`，再验证登录、图片上传和消息实时连接。请结合公司现有网关策略配置访问控制、日志与证书续期。

## 桌面构建与发布

在对应操作系统安装 Node.js、Rust 和 Tauri 所需的系统构建工具，在 `frontend` 目录执行 `npm ci` 和 `npm run tauri -- build`。Windows 需要 Visual Studio C++ 构建工具及 WebView2，安装程序输出到 `src-tauri/target/release/bundle/`。macOS 安装包须在 macOS 上构建并实机验证；签名和公证依赖公司证书与 Apple 开发者账号，未签名包的系统提示须在交付前确认。

维护者将经过测试的安装包上传到公司控制的 HTTPS 下载站点，在 `.env` 配置对应平台版本和下载地址；未发布的平台三个变量均留空。版本和地址必须同时配置，说明可留空。版本格式是三段非负整数（每段最多九位且不带前导零），地址必须是无内嵌凭据的 HTTPS 地址。配置错误会阻止服务启动。

```dotenv
RELEASE_WINDOWS_VERSION=0.1.1
RELEASE_WINDOWS_URL=https://downloads.example.com/flowdev/FlowDev-0.1.1-setup.exe
RELEASE_WINDOWS_NOTES=修复问题并改善体验
RELEASE_MACOS_VERSION=0.1.1
RELEASE_MACOS_URL=https://downloads.example.com/flowdev/FlowDev-0.1.1.dmg
RELEASE_MACOS_NOTES=修复问题并改善体验
```

执行 `docker compose up -d --force-recreate app` 读取新配置。首次发布及升级前核对 `frontend/package.json`、`frontend/src-tauri/tauri.conf.json`、Rust 包版本和最终安装包版本；新版本应大于已安装版本。员工登录后收到提示，可自行打开下载地址并手动安装；系统不自动下载安装。

发布前校验安装包来源、安装升级、登录、消息与截图，Windows 还需验证 `flowdev://` 协议，macOS 需验证协议与系统权限。记录安装包版本、平台、摘要、构建来源及验证结果；公司自行确定签名策略和下载站点访问策略。

## 运行与恢复

使用 `docker compose ps`、`docker compose logs app` 及 `/health` 检查服务；磁盘空间告警监测图片卷，独立备份位置需单独监控。备份服务和恢复演练见[备份恢复手册](backup-restore.md)。备份功能尚处验收阶段，生产启用须先完成隔离恢复及权限验证。系统采用单机部署和人工恢复，不提供高可用承诺。
