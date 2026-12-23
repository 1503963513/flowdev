# FlowDev 部署说明

项目仍在持续验收中；生产启用前须完成独立存储和恢复演练，以及跨平台与规模验证。

## 服务部署

准备 Linux/amd64 服务器、Docker 和 Compose。公网部署还需要域名、HTTPS 证书和 Nginx。单机初始容量规划约 100 GB；数据库、图片和独立备份的实际容量需持续监控。镜像部署配置将应用绑定到宿主机 `127.0.0.1:8080`，数据库不对外开放。

创建部署目录并下载配置，无需源码：

```sh
mkdir -p flowdev && cd flowdev
curl -fsSLo compose.yaml https://raw.githubusercontent.com/1503963513/flowdev/master/compose.dockerhub.yaml
```

在部署目录创建 `.env`，限制其读取权限，设置 `POSTGRES_PASSWORD`、`INITIAL_ADMIN_USERNAME` 和 `INITIAL_ADMIN_PASSWORD`，密码均至少 12 个字符。可选设置 `FLOWDEV_IMAGE` 指定镜像标签；默认使用 `zhuoer1/flowdev:git-4097c0b`。初次启动：

```sh
docker compose pull
docker compose up -d
docker compose ps
docker compose logs app
```

确认健康后，通过 HTTPS 登录并立即修改初始管理员密码；初始化成功后从部署环境移除初始管理员凭据，重新创建应用容器。已有数据库不会因重新设置初始化变量而重置管理员。升级前验证独立备份，不要删除或重建数据卷；参见[备份恢复手册](backup-restore.md)。

镜像只包含服务端，桌面客户端需要另外安装。升级时，先验证数据库和图片备份，再在 `.env` 更新 `FLOWDEV_IMAGE`，执行 `docker compose pull app` 和 `docker compose up -d`，最后检查 `curl -fsS http://127.0.0.1:8080/health`。Compose 项目名、执行目录以及数据库和图片卷名称应与原部署保持一致；若原部署使用了 `-p flowdev`，命令也应继续使用该参数。不要删除数据卷。备份容器为独立镜像，默认不会启动；单独下载本配置的部署需要另行准备备份工具，参见[备份恢复手册](backup-restore.md)。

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

## 桌面客户端

在对应操作系统安装 Node.js、Rust 和 Tauri 所需的系统构建工具，在 `frontend` 目录执行 `npm ci` 和 `npm run tauri -- build`。Windows 需要 Visual Studio C++ 构建工具及 WebView2，安装程序输出到 `src-tauri/target/release/bundle/`。macOS 安装包须在 macOS 上构建并实机验证；签名和公证依赖公司证书与 Apple 开发者账号，未签名包的系统提示须在交付前确认。

如需在客户端显示更新提示，可在 `.env` 配置对应平台的版本和 HTTPS 下载地址；不使用的平台保持为空。版本与地址必须同时配置，说明可留空。版本格式是三段非负整数（每段最多九位且不带前导零），地址必须是无内嵌凭据的 HTTPS 地址。配置错误会阻止服务启动。

```dotenv
RELEASE_WINDOWS_VERSION=0.1.1
RELEASE_WINDOWS_URL=https://downloads.example.com/flowdev/FlowDev-0.1.1-setup.exe
RELEASE_WINDOWS_NOTES=修复问题并改善体验
RELEASE_MACOS_VERSION=0.1.1
RELEASE_MACOS_URL=https://downloads.example.com/flowdev/FlowDev-0.1.1.dmg
RELEASE_MACOS_NOTES=修复问题并改善体验
```

执行 `docker compose up -d --no-build --force-recreate app` 读取新配置。客户端收到提示后可打开下载地址并手动安装；系统不会自动下载安装。

## 运行与恢复

使用 `docker compose ps`、`docker compose logs app` 及 `/health` 检查服务；磁盘空间告警监测图片卷，独立备份位置需单独监控。备份服务和恢复演练见[备份恢复手册](backup-restore.md)。备份功能尚处验收阶段，生产启用须先完成隔离恢复及权限验证。系统采用单机部署和人工恢复，不提供高可用承诺。
