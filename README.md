# YuMusic 3.0.0-alpha.3 · 宇见音乐

私人音乐库：把本地目录与 WebDAV（OpenList / Alist / Nextcloud 等）里的音乐整理成统一曲库，在电脑和手机上浏览、播放、收藏、建歌单，并记录跨设备播放进度。单二进制（Go + 内嵌前端）+ SQLite，一条 `docker compose up` 即可部署。

> 当前版本 `3.0.0-alpha.3` 是预发布版本，核心功能可用，已通过自动化测试与 Docker 实际构建运行验证；真机兼容性等未覆盖项见 [已知问题与验证状态](#已知问题与验证状态)。

---

## 目录

- [项目介绍](#项目介绍)
- [功能介绍](#功能介绍)
- [技术架构](#技术架构)
- [Docker 安装教程](#docker-安装教程)
- [宝塔面板 Docker Compose 部署](#宝塔面板-docker-compose-部署)
- [Nginx 反向代理教程](#nginx-反向代理教程)
- [HTTPS 配置](#https-配置)
- [首次管理员账号初始化](#首次管理员账号初始化)
- [本地音乐目录配置](#本地音乐目录配置)
- [WebDAV 曲库配置](#webdav-曲库配置)
- [播放性能与预加载](#播放性能与预加载)
- [锁屏与系统媒体控制](#锁屏与系统媒体控制)
- [OpenList 曲库连接示例](#openlist-曲库连接示例)
- [数据备份及恢复](#数据备份及恢复)
- [Docker 镜像升级](#docker-镜像升级)
- [环境变量说明](#环境变量说明)
- [开发与测试](#开发与测试)
- [常见问题及排查](#常见问题及排查)
- [安全说明](#安全说明)
- [已知问题与验证状态](#已知问题与验证状态)

---

## 项目介绍

YuMusic 是一个自托管的私人音乐库系统：

- **一个进程**：Go 后端同时提供 REST API、音频流、转码与内嵌的前端页面（`/` 听歌端，`/admin.html` 管理后台）。
- **一个数据库**：SQLite（WAL 模式），保存用户、曲源、曲目、专辑、歌手、歌单、收藏、播放历史、跨设备进度、歌词、设置与日志。
- **两类曲源**：本地目录（只读挂载）与 WebDAV（按需代理读取，不把整个曲库下载到服务器）。
- **按需转码**：浏览器不支持的格式（APE / WMA 等）由 FFmpeg 转成 MP3 并缓存；MP3 / FLAC / WAV / M4A / AAC / OGG / OPUS / AIFF 直接播放。
- **播放性能优化**：全局 HTTP 连接池复用、曲源凭据/客户端/歌词/目录缓存、服务端 256 KB 头部预缓冲与下一首轻量预加载（不下载整首歌、不开启第二个音频流）、播放耗时诊断；修复头部缓存跨 256 KB 边界续传截断、上游忽略 Range 时的回退，以及跨主机重定向凭据泄露风险。
- **内嵌歌词完整支持**：直接解析 MP3 ID3v2 `USLT`（普通文本）与 `SYLT`（同步时间轴）、FLAC/OGG/OPUS Vorbis Comment、M4A/MP4 `©lyr`，并兼容 FFprobe 通用标签回退；支持普通文本与 LRC 同步歌词展示、WebDAV 远程曲库内嵌歌词提取、单曲与批量重新提取。
- **系统媒体控制**：Media Session 支持锁屏/控制中心上一首、下一首、播放暂停与进度拖动，同步歌曲信息、封面与播放状态。
- **完整管理后台**：概览、曲源、音乐、用户、播放诊断、存储缓存、备份恢复、系统设置、日志，全部接入真实 API。

## 功能介绍

### 听歌端（`/`）

| 模块 | 说明 |
| --- | --- |
| 现在听 | 继续播放横幅（记住上次歌曲与进度）、常听歌单、最近播放；播放中切换为正在播放 |
| 音乐库 | 歌曲 / 专辑 / 歌手 / 歌单 / 目录浏览，支持排序与筛选 |
| 搜索 | 歌名、歌手、专辑、歌单、目录，Ctrl + K 快捷聚焦 |
| 我喜欢 | 收藏歌曲，跨设备同步 |
| 最近播放 | 播放历史，可单条删除或清空 |
| 歌单 | 新建、重命名、描述、封面（专辑或自动拼图）、拖拽排序、添加/移除歌曲 |
| 播放器 | 队列、顺序/列表循环/单曲循环/随机、音量、上一首/下一首、进度拖动、失败重试；点击后立即发起音频请求，封面/歌词异步加载，下一首轻量预加载 |
| 系统媒体控制 | 锁屏 / 控制中心 / 蓝牙耳机 / 车载：上一首、下一首、播放暂停、进度拖动，自动同步歌名、歌手、专辑、封面与播放状态 |
| 歌词 | 手动编辑 / 同名 `.lrc` / 内嵌标签（MP3 USLT/SYLT、FLAC、M4A、OGG、OPUS）；支持纯文本与 LRC 同步滚动、±0.5s 偏移 |
| 跨设备 | 播放进度按设备保存，可在「我的 → 设备」接续其他设备的播放 |
| 偏好 | 主题（跟随系统/深色/浅色）、音质策略（自动/原始/兼容优先）、预取下一首、缓存上限 |
| PWA | `manifest.webmanifest`、主屏幕图标、`apple-touch-icon` |

### 管理后台（`/admin.html`，仅管理员）

| 页面 | 说明 |
| --- | --- |
| 概览 | 曲目/专辑/歌手/用户/曲源统计、数据库大小、缓存占用、最近扫描、待处理事项、最近错误、立即备份 |
| 曲源 | 本地目录 / WebDAV 的新建、编辑、启用停用、测试连接、目录浏览、扫描（实时进度与日志）、扫描记录、删除 |
| 音乐 | 搜索、仅看失效、分页、详情、编辑元数据（写入后锁定，扫描不覆盖）、重新读取文件元数据、歌词编辑/清除、重新提取内嵌歌词（单曲/批量）、删除曲目记录、批量清理失效记录 |
| 用户 | 新建、编辑显示名/角色/停用、重置密码（生成随机密码并可复制）、删除；不能停用或删除当前登录账号，始终保留至少一个管理员 |
| 播放诊断 | 累计播放、异常事件、热门曲目、缓存状态；WebDAV 连接耗时、上游响应耗时、TTFB、音频缓冲耗时、转码初始化耗时、点击到起播总耗时、连接复用率、头部缓存命中、下一首预加载状态、最近一次切歌失败原因 |
| 存储 | 转码缓存与封面缓存用量、上限与磁盘剩余、清理转码缓存 / 孤立封面 / 全部缓存 |
| 备份 | 手动备份、下载、恢复（恢复前自动备份当前数据）、删除；显示定时备份间隔与保留数量 |
| 设置 | 站点名称与描述、默认主题、默认音质、访客只读访问、定时扫描间隔、转码码率、转码并发、缓存上限、下一首预加载总开关、定时备份间隔与保留数量；修改当前管理员密码 |
| 日志 | 按级别（info/warn/error）与模块（auth/scan/stream/transcode/source/cache/backup/settings/user/library/system）筛选最近日志 |

## 技术架构

```text
yumusic/
├── cmd/yumusic/main.go          程序入口：配置、数据库、调度器、HTTP 服务
├── internal/
│   ├── api/                     HTTP 路由与接口（认证、曲库、用户数据、管理后台）
│   ├── auth/                    账号、会话、bcrypt、登录失败限流、AES-256-GCM 凭据加密
│   ├── backup/                  SQLite VACUUM INTO 快照、校验、恢复
│   ├── config/                  环境变量配置与数据目录
│   ├── db/                      SQLite 连接、迁移（schema v1 / v2）
│   ├── library/                 曲源、扫描、ffprobe 元数据、封面提取、歌词、流媒体、转码
│   ├── logx/                    SQLite 系统日志
│   ├── settings/                系统设置（内存缓存 + 持久化）
│   └── version/                 版本号
├── web/                         内嵌前端（index.html / admin.html / assets）
├── deploy/nginx.conf.example    Nginx 反向代理与 HTTPS 示例
├── scripts/check-assets.mjs     静态资源引用检查（CI 使用）
├── Dockerfile                   多阶段构建（amd64 / arm64，含 FFmpeg，非 root）
├── docker-compose.yml           Compose 部署
├── .env.example                 环境变量示例
└── .github/workflows/           CI 与多架构镜像发布
```

请求路径：浏览器 → Nginx（可选）→ `yumusic:8096`。
音频播放直接由后端流式响应：本地文件用 `http.ServeContent` 支持完整 Range；WebDAV 将 Range 头转发上游并按块刷新；需要转码时由 FFmpeg 生成缓存 MP3 后再走 Range 响应。

## Docker 安装教程

### 前置要求

- Docker 20.10+ 与 Docker Compose v2（`docker compose version` 可用）
- 至少 1 GB 内存；FFmpeg 已包含在镜像中，无需宿主机安装
- 建议为数据目录预留空间（数据库与封面很小，转码缓存按需增长）

### 1. 获取源码

```bash
git clone https://github.com/<你的用户名>/yumusic.git
cd yumusic
```

或解压发布包后进入 `yumusic/` 目录。

### 2. 准备目录与配置

```bash
mkdir -p data cache backups music
cp .env.example .env
# 编辑 .env，至少设置管理员密码（或留空让系统生成随机密码）
vi .env
```

容器以 **uid/gid 1000（yumusic）** 运行，请确保挂载目录可写：

```bash
sudo chown -R 1000:1000 data cache backups
```

把音乐文件放进 `./music`（或修改 `docker-compose.yml` 里 `./music:/music:ro` 的左侧路径）。

### 3. 启动

```bash
docker compose up -d --build
docker compose logs -f yumusic
```

首次启动日志会显示：

- 设置了 `YM_ADMIN_PASSWORD`：`initial admin account created username=admin`
- 未设置密码：打印随机初始密码（只显示一次，请立即保存）

### 4. 访问

- 听歌端：`http://<服务器IP>:8096/`
- 管理后台：`http://<服务器IP>:8096/admin.html`

登录管理员账号后，进入后台「曲源 → 新建曲源」，添加 `/music`（本地）或 WebDAV 地址并扫描即可。

### 5. 常用运维命令

```bash
docker compose ps                 # 查看状态（含 healthy）
docker compose logs -f yumusic    # 查看日志
docker compose restart yumusic    # 重启
docker compose down               # 停止并移除容器（数据在 ./data 等目录，不会丢失）
docker compose up -d --build      # 重新构建并启动
```

健康检查：`curl http://127.0.0.1:8096/api/health` 应返回 `{"ok":true,"version":"3.0.0-alpha.3"}`。

> **Docker 挂载目录权限（重要）**：容器固定以 `uid/gid 1000:1000`（非 root `yumusic` 用户）运行。宿主机上的 `data`、`cache`、`backups` 必须属于 1000:1000，否则启动或提取封面时会报 `/data/covers permission denied`。请始终执行：
>
> ```bash
> sudo chown -R 1000:1000 data cache backups
> ```
>
> 容器启动时会检查 `YM_DATA_DIR`、`YM_CACHE_DIR`、`YM_BACKUP_DIR` 与 `data/covers` 是否可写，并在不可写时给出明确的属主修复提示；Docker 健康检查保持不变。

## 宝塔面板 Docker Compose 部署

1. 在宝塔面板安装 **Docker** 与 **Docker Compose** 插件（「软件商店 → Docker」）。
2. 将项目上传到 `/www/wwwroot/yumusic`（宝塔「文件」上传 ZIP 后解压）。
3. 打开「终端」，进入目录准备持久化目录并授权：

   ```bash
   cd /www/wwwroot/yumusic
   mkdir -p data cache backups music
   cp .env.example .env
   chown -R 1000:1000 data cache backups
   ```

4. 编辑 `.env`：设置 `YM_PORT`（宿主机端口，默认 8096）与 `YM_ADMIN_PASSWORD`。
5. 打开宝塔「Docker → 编排 → 添加编排」，选择「路径」指向 `/www/wwwroot/yumusic/docker-compose.yml`，或直接在终端执行：

   ```bash
   docker compose up -d --build
   ```

6. 在「Docker → 容器」中确认 `yumusic` 状态为 `healthy`；在「安全」中放行 `8096` 端口（如直接暴露），或按下一节用 Nginx 反代到域名。
7. 浏览器访问 `http://服务器IP:8096/admin.html` 完成曲源配置。

> 宝塔的「网站」默认以 Nginx 运行；容器内固定监听 8096，宿主机端口由 `.env` 的 `YM_PORT` 决定。

## Nginx 反向代理教程

推荐让 Nginx 监听 80/443，把请求转发到 `127.0.0.1:8096`。完整示例见 [`deploy/nginx.conf.example`](deploy/nginx.conf.example)，核心配置：

```nginx
upstream yumusic_backend {
    server 127.0.0.1:8096;
    keepalive 16;
}

server {
    listen 80;
    server_name music.example.com;

    client_max_body_size 20m;

    location / {
        proxy_pass http://yumusic_backend;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Connection "";
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
        proxy_buffering off;
        proxy_request_buffering off;
    }
}
```

要点：

- `proxy_buffering off` 与 `proxy_request_buffering off` 保证音频流与 Range 请求及时透传，避免手机端起播等待。
- `proxy_read_timeout 3600s` / `proxy_send_timeout 3600s` / `send_timeout 3600s` 覆盖长音频与首次转码耗时；不要使用 600s 这类较短固定超时，否则长歌曲或播客会在固定时间被 Nginx 断开。
- 不要额外改写 `/api/` 路径；前端使用相对路径调用接口。
- 后端会识别来自本机/内网代理的 `X-Forwarded-For` 与 `X-Forwarded-Proto`，用于登录限流与 `Secure` Cookie。

在宝塔中：新建站点 → 绑定域名 → 「设置 → 反向代理 → 添加反向代理」，目标 URL 填 `http://127.0.0.1:8096`，并参考上面补充 `proxy_buffering off` 等参数（可直接把 `deploy/nginx.conf.example` 的 location 段粘贴到站点配置文件）。

## HTTPS 配置

### 方式 A：Let's Encrypt（certbot）

```bash
sudo apt-get install -y certbot python3-certbot-nginx
sudo certbot --nginx -d music.example.com
```

certbot 会自动写入证书路径并添加 80 → 443 跳转。随后确认 Nginx 配置中包含：

```nginx
proxy_set_header X-Forwarded-Proto https;
```

后端检测到 HTTPS 后会给会话 Cookie 加上 `Secure` 标记。

### 方式 B：宝塔面板

「网站 → 设置 → SSL → Let's Encrypt」，勾选域名申请证书，开启「强制 HTTPS」。

### 注意事项

- 使用 HTTPS 后请通过 `https://` 访问，不要混用 HTTP，否则登录态 Cookie 不会发送。
- 反向代理务必传递 `X-Forwarded-Proto`，否则后台日志里的访问协议与 Cookie 安全标记会不准确。
- PWA 与 iPhone「添加到主屏幕」在 HTTPS 下体验最佳。

## 首次管理员账号初始化

- 首次启动时，若数据库中没有管理员账号，系统会自动创建：
  - 用户名：`YM_ADMIN_USER`（默认 `admin`）
  - 密码：`YM_ADMIN_PASSWORD`；留空则随机生成 16 位密码，并在标准输出/容器日志中打印一次：

    ```text
    ================================================================
     YuMusic 首次启动：已创建管理员账号
     用户名：admin
     初始密码：xxxxxxxxxxxxxxxx
     请登录后立即在「设置 → 修改密码」中更换。
    ================================================================
    ```

- 通过 `docker compose logs yumusic | grep -A5 首次启动` 查看。
- 登录后可在管理后台「设置 → 修改我的密码」或听歌端「设置 → 修改密码」更换密码；修改后其他设备的会话会失效。
- 管理员可在「用户」中创建普通成员（可听歌、建歌单、收藏、同步进度）或访客账号。
- 如需重置管理员密码：在「用户」中对该账号点「重置密码」，系统会生成新随机密码；或删除 `data/yumusic.db` 重新初始化（会丢失全部数据，请先备份）。

## 本地音乐目录配置

1. 把音乐放在宿主机目录，例如 `/srv/music`。
2. 修改 `docker-compose.yml` 的只读挂载：

   ```yaml
   volumes:
     - /srv/music:/music:ro
   ```

   或保持默认的 `./music:/music:ro`，把文件放进项目下的 `music/`。
3. 确保容器用户（uid 1000）对目录有读权限：`sudo chmod -R a+rX /srv/music`。
4. 后台「曲源 → 新建曲源」：
   - 名称：任意，例如「本地音乐」
   - 类型：本地目录
   - 本地目录：填**容器内路径** `/music`（不是宿主机路径）
   - 选项：启用、允许缓存、允许转码按需勾选
   - 自动扫描间隔：0 表示仅手动扫描，>0 表示每 N 分钟增量扫描
5. 点击「测试连接」确认可读与文件数量，再点「保存」，在列表中点「扫描」查看进度与结果。

说明：

- 扫描只读取文件，不会修改或删除原始音乐；文件被移走后记录标记为「失效」，恢复文件后重新扫描会自动恢复。
- 支持扩展名：`mp3 / flac / wav / m4a / aac / alac / ogg / opus / aiff / aif / ape / wma`。
- 同名 `.lrc` 文件会被自动识别为歌词（优先级：手动编辑 > `.lrc` 文件 > 内嵌歌词标签）。
- 内嵌歌词提取不依赖 FFprobe 的通用 `lyrics` 字段：MP3 解析 ID3v2 `USLT`/`SYLT`/相关 `TXXX`（兼容 ID3v2.2/2.3/2.4 与 UTF-16/UTF-8），FLAC/OGG/OPUS 解析 Vorbis Comment 的 `LYRICS`/`UNSYNCEDLYRICS`/`SYNCEDLYRICS`，M4A/MP4 解析 `©lyr`，并支持 APEv2 尾标签；解析不到时再回退 FFprobe 标签。普通文本歌词与 LRC 时间轴歌词均可展示。
- 已有歌曲可在后台「音乐 → 详情 → 重新提取内嵌歌词」单曲重提，或在音乐列表工具栏「批量提取歌词」整库/按曲源重提；不会覆盖手动编辑歌词与同名 `.lrc` 的优先级。
- 内嵌封面会在扫描时用 FFmpeg 提取到 `data/covers/`；若该目录不可写（常见于 Docker 挂载目录属主错误），会报 `/data/covers permission denied`，请执行 `sudo chown -R 1000:1000 data`。

## WebDAV 曲库配置

1. 后台「曲源 → 新建曲源」，类型选择 **WebDAV**。
2. 填写：
   - **WebDAV 地址**：以 `http://` 或 `https://` 开头，不要包含账号密码、查询参数或锚点（例如 `https://openlist.example.com/dav`）
   - **用户名 / 密码**：密码使用 AES-256-GCM 加密后存入数据库，接口不会回传明文；编辑时留空表示保持原密码
   - **远程根目录**：曲库在 WebDAV 中的路径，默认 `/`，例如 `/音乐`
3. 点击「测试连接」确认可访问并统计音频数量，再保存并扫描。

说明：

- 播放时由服务器**代理读取**：转发浏览器 Range 请求，边收边播，不会把整个曲库下载到服务器。
- 元数据读取使用 FFprobe 访问远程 URL（带 Basic Auth 头），扫描时只读取必要片段；请求前会先安全解析重定向，跨主机跳转时不会把认证头转发给目标主机。
- 内嵌歌词通过 HTTP Range 分段读取远程文件头部/尾部标签（ID3v2、Vorbis Comment、MP4 `©lyr` 等），不会下载整首歌曲；WebDAV 曲库同样支持内嵌歌词提取与单曲/批量重提。
- 远程文件被移动/删除后，重新扫描会标记失效；不会自动删除记录。
- 若 WebDAV 返回 401/403，后台日志会记录「WebDAV 拒绝了访问，请检查账号权限」。
- 不支持自签证书的 HTTPS 站点（未信任证书会导致连接失败），请为 WebDAV 配置受信任证书或改用 HTTP 内网地址。
- 重定向策略：同主机允许；跨主机（OpenList/AList 签名 URL 等）仅允许 HTTP(S) 且目标不得为回环、私网、链路本地、未指定或组播地址，拒绝 HTTPS→HTTP 降级与带账号密码的跳转地址；跨主机重定向时自动移除 `Authorization` 等认证头，避免凭据泄露到未经授权的上游地址。

## OpenList 曲库连接示例

OpenList（Alist 分支）自带 WebDAV 服务，适合挂载网盘后给 YuMusic 使用。

1. 在 OpenList 后台确认已启用 WebDAV：
   - 默认地址形如 `http://<OpenList 地址>:5244/dav`
   - 在「设置 → 用户」中确认账号密码，或新建一个只读权限的用户给 YuMusic 使用
2. 确保 OpenList 中已挂载存储（如阿里云盘、115、OneDrive、本地存储），并记下要暴露的音乐目录，例如 `/音乐`。
3. YuMusic 后台新增 WebDAV 曲源：
   - 名称：`OpenList`
   - WebDAV 地址：`http://192.168.1.10:5244/dav`（Docker 内访问宿主机时可用宿主机内网 IP，不要填 `127.0.0.1`，除非使用 host 网络）
   - 用户名 / 密码：OpenList 的账号密码
   - 远程根目录：`/音乐`
4. 测试连接 → 保存 → 扫描。
5. 播放测试：在听歌端打开一首 MP3 与一首 FLAC，确认可以拖动进度条；若遇到 WMA/APE，首次播放会触发转码并缓存。

提示：

- OpenList 的 WebDAV 对 Range 支持良好，进度拖动可用；若个别网盘驱动不支持 Range，上游返回 200，此时浏览器只能从头播放，属于上游限制。
- 若 OpenList 开启了「签名 URL」或访客模式，请为 YuMusic 创建固定账号密码，不要使用临时令牌。
- Docker 部署时，YuMusic 容器需要能访问 OpenList 的地址与端口；同一台机器建议使用内网 IP 或把两者放入同一 Docker 网络。

## 播放性能与预加载

YuMusic 针对 WebDAV 曲库的切歌等待做了以下优化，所有改动都在后端流媒体与播放器内部，界面布局保持不变：

- **连接复用**：流媒体代理与所有 WebDAV 客户端共享同一个 `http.Transport` 连接池（Keep-Alive，最多 64 个空闲连接、每主机 16 个），不会在切歌或读取歌词时重新建立连接池。
- **曲源信息与客户端缓存**：曲源地址、账号与解密后的密码在内存中短时缓存（30 秒，修改/停用/删除曲源时立即失效）；每个 WebDAV 曲源复用同一个客户端对象，不再每次请求都新建。
- **减少非必要请求**：歌词解析结果缓存 10 分钟（未找到时缓存 3 分钟）；WebDAV 目录列表按曲源+目录缓存 10 分钟，同一目录下多首歌只执行一次 PROPFIND；封面解析结果（含“无封面”）缓存并合并并发请求，避免重复启动 FFmpeg。
- **头部预缓冲**：下一首曲目会调用 `/api/tracks/{id}/prewarm`，只向上游读取开头最多 256 KB（Range 请求）并缓存在内存中（最多 4 首，合计约 1 MB），下一次播放直接由内存返回开头数据，剩余部分继续用同一连接流式转发。不会下载整首歌，也不会启动转码。
- **预加载时机与边界**：当前歌曲稳定播放约 0.6 秒后才开始预加载；顺序播放、列表循环、随机播放都按真实队列预测下一首；手动切歌、暂停、缓冲不足、修改队列或播放模式时立即取消未完成的预加载；仅使用一个 `<audio>` 元素，不会同时播放两个音频流；弱网（`saveData` / 2G）自动跳过；需要转码且尚未缓存的歌曲直接跳过，避免后台启动 FFmpeg。
- **开关**：管理后台「设置 → 下一首预加载」控制全局开关；听歌端「设置 → 移动网络预取下一首」控制当前账号是否预加载。关闭后不会发出任何预加载请求。
- **快速起播**：点击歌曲后立即设置音频 `src` 并发起请求，不等待歌词、封面或播放计划接口；元数据直接来自启动时加载的曲库数据库；浏览器支持的格式直接流式播放，仅在格式不兼容时才请求 `/transcode`。
- **连接过期与重定向**：上游 Keep-Alive 连接被远端关闭时自动重试一次；OpenList / Alist 等返回 302 跳转到对象存储地址的下载请求会被跟随（最多 5 次），跨主机目标必须为公网 HTTP(S) 地址，拒绝回环/私网/链路本地/元数据地址、非 HTTP(S) 协议、HTTPS→HTTP 降级与带账号密码的 URL；跨主机重定向会移除 `Authorization`/`Cookie`，FFprobe/FFmpeg 探测与转码前也会先安全解析最终地址，避免认证信息泄露。
- **长连接与续传稳定性**：服务端不设置 `WriteTimeout`（避免长音频被固定时间切断）；头部缓存跨 256 KB 边界续传前会先校验上游 206 响应，失败则回退为完整的上游 Range 请求；上游忽略 Range 返回 200 时不会缓存截断的头部片段；Nginx 示例超时已从 600s 调整为 3600s。
- **播放耗时诊断**：管理后台「播放诊断」展示服务端到 WebDAV 的连接耗时、TLS 耗时、TTFB、总耗时、连接是否复用、头部缓存命中，以及播放器上报的点击到起播、元数据就绪、canplay、缓冲、转码初始化耗时和最近失败原因。未产生数据时显示「—」，不会用隐藏加载提示掩盖问题。

> 说明：预加载的 256 KB 头部缓存只保存在内存中，重启或修改曲源后自动清空；缓存的是音频开头片段，不会写入磁盘转码缓存，也不会产生额外的缓存文件。

## 锁屏与系统媒体控制

- 注册 Media Session 的 `play`、`pause`、`previoustrack`、`nexttrack`、`seekto`、`stop` 处理器，并显式清除 `seekbackward` / `seekforward`，避免 iPhone 锁屏界面显示「快进/快退 10 秒」而缺少上一首/下一首按钮。
- 切歌时立即更新 `MediaMetadata`（歌名、歌手、专辑、封面绝对地址）与 `playbackState`，并在播放、暂停、拖动、`durationchange` 及每秒同步 `setPositionState`。
- 顺序播放、列表循环、单曲循环、随机播放的上一首/下一首逻辑与页面按钮共用同一队列实现；后台切歌不依赖页面可见性，队列缺失曲目会自动跳过，避免整条队列失效。
- iOS Safari 普通网页与添加到主屏幕的 PWA 都使用同一套实现。受 iOS 系统限制：首次播放必须由用户手势触发；锁屏控制仅在音频会话存活期间可用；不同 iOS 版本对 `seekto` 与位置同步的展示略有差异；这些限制无法通过网页代码绕过。

## 数据备份及恢复

### 后台手动备份与恢复

- 「备份 → 立即备份」：使用 SQLite `VACUUM INTO` 生成一致性快照，保存在 `YM_BACKUP_DIR`（默认容器内 `/backups`，映射到宿主机 `./backups`）。
- 每个备份包含：
  - `yumusic-YYYYMMDD-HHMMSS.db`：数据库快照（用户、曲源、曲目、歌单、收藏、历史、进度、设置、日志）
  - 同名 `.json`：创建时间、大小、SHA-256
  - 同名 `.key`：当时的 `secret.key` 副本，用于在全新主机上仍能解密 WebDAV 密码
- 「下载」：直接下载 `.db` 文件到本地。
- 「恢复」：先校验 SHA-256、SQLite 文件头与 `PRAGMA integrity_check`，通过后自动生成一份 `pre-restore-*.db` 备份，再用快照覆盖当前数据库；恢复后当前登录可能失效，需要重新登录。
- 「删除」：删除对应 `.db`、`.json`、`.key`。

### 定时备份

后台「设置 → 备份」可设置：

- 定时备份间隔（小时，0 关闭）：调度器每分钟检查一次，到期自动创建 `scheduled` 备份
- 保留备份数量：超出后自动删除最旧的快照

### 整机迁移 / 灾难恢复

1. 停止容器：`docker compose down`
2. 拷贝整个 `data/`（含 `yumusic.db`、`covers/`、`secret.key`）与 `backups/` 到新主机。
3. 在新主机保持相同目录结构并 `chown -R 1000:1000 data cache backups`。
4. `docker compose up -d`，使用原管理员账号登录。

> 只拷贝 `yumusic.db` 而不拷贝 `secret.key` 时，WebDAV 密码将无法解密，需要在后台重新填写 WebDAV 密码。

## Docker 镜像升级

```bash
cd /path/to/yumusic
docker compose pull            # 若使用 GHCR 镜像
docker compose up -d --build   # 本地源码构建升级
docker compose logs -f yumusic
```

- 数据库迁移在启动时自动执行（`schema_migrations`），不会清空已有数据；升级前建议先在后台做一次手动备份。
- 数据位于 `./data`、`./cache`、`./backups`，重建或升级容器不会丢失。
- 回退版本：把 `docker-compose.yml` 的镜像标签改回旧版本，`docker compose up -d`；如数据库结构已升级，建议用升级前的备份恢复。

### 从 3.0.0-alpha.2 升级到 3.0.0-alpha.3

1. **备份数据**：后台「备份 → 立即备份」，或复制 `data/`（至少包含 `yumusic.db`、`secret.key`、`covers/`）与 `backups/`。
2. **停止旧容器**：`docker compose down`（不要删除 `data`、`cache`、`backups` 卷）。
3. **修正挂载目录属主**（避免 `/data/covers permission denied`）：

   ```bash
   sudo chown -R 1000:1000 data cache backups
   ```

4. **更新源码或镜像**：替换为 alpha.3 源码后执行 `docker compose up -d --build`；或使用 GHCR 精确预发布标签 `ghcr.io/<owner>/yumusic:3.0.0-alpha.3`（alpha 预发布不会更新 `latest`、`3`、`3.0` 等稳定标签）。
5. **启动检查**：`docker compose ps` 应为 `healthy`；`curl http://127.0.0.1:8096/api/health` 返回 `version` 为 `3.0.0-alpha.3`。
6. **升级后曲库**：数据库结构无需手动迁移，原有曲源、用户、歌单、收藏、进度、手动歌词、设置与加密 WebDAV 密码全部保留。已有歌曲的内嵌歌词可在后台「音乐 → 批量提取歌词」重新提取（不会覆盖手动歌词与同名 `.lrc`）；建议同时检查 Nginx `proxy_read_timeout` 已更新为 3600s。
7. **回退**：改回 alpha.2 镜像/源码启动即可；如使用了新备份恢复，按备份说明操作。

GHCR 镜像标签规则（由 `.github/workflows/docker.yml` 生成）：

| 触发 | 标签 |
| --- | --- |
| 推送 `v3.0.0-alpha.3`（预发布） | `ghcr.io/<owner>/yumusic:3.0.0-alpha.3`（不更新 `latest`） |
| 推送 `v3.0.0`（正式版） | `3.0.0`、`3.0`、`3`、`latest` |

## 环境变量说明

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `YM_PORT` | `8096` | 容器内监听端口（Compose 中宿主机端口由 `.env` 的 `YM_PORT` 映射） |
| `YM_DATA_DIR` | `/data` | 数据库、封面、`secret.key` |
| `YM_CACHE_DIR` | `/cache` | 转码缓存 |
| `YM_BACKUP_DIR` | `/backups` | 备份快照 |
| `YM_ADMIN_USER` | `admin` | 首次启动创建的管理员用户名 |
| `YM_ADMIN_PASSWORD` | 空 | 首次启动管理员密码；留空自动生成并打印 |
| `YM_SECRET_KEY` | 空 | 固定 WebDAV 加密密钥；留空自动生成 `data/secret.key` |
| `YM_TRANSCODE_BITRATE` | `192k` | 转码码率；设置该变量后优先于后台设置 |
| `YM_MAX_TRANSCODES` | `1` | 转码并发数；设置该变量后优先于后台设置 |
| `YM_CACHE_LIMIT_MB` | `4096` | 转码缓存上限（MB）；设置该变量后优先于后台设置 |
| `TZ` | `Asia/Shanghai` | 时区 |

## 开发与测试

```bash
# 依赖整理与静态检查
go mod tidy
go vet ./...

# 自动化测试（覆盖认证、权限、CSRF、曲库扫描、流媒体 Range、WebDAV、转码、备份恢复、安全校验等）
go test ./...

# 本地构建与运行
go build -o yumusic ./cmd/yumusic
YM_PORT=8096 YM_DATA_DIR=./data YM_CACHE_DIR=./cache YM_BACKUP_DIR=./backups \
YM_ADMIN_PASSWORD=admin12345 ./yumusic

# 前端语法检查
for f in web/assets/js/*.js; do node --check "$f"; done
node scripts/check-assets.mjs
```

本地直接运行需要系统安装 `ffmpeg` 与 `ffprobe`（用于元数据、封面与转码）；没有时曲库仍可启动，但扫描/转码会失败并在日志中提示。

前端为原生 JS（无构建步骤），修改 `web/` 后重新 `go build` 即可生效（通过 `//go:embed` 打包进二进制）。

## 常见问题及排查

### 1. 容器启动后立即退出 / 日志提示 permission denied（含 `/data/covers permission denied`）

宿主机挂载目录权限不属于 uid 1000（容器固定以 1000:1000 非 root 运行）：

```bash
sudo chown -R 1000:1000 data cache backups
```

`music` 目录只需可读：`sudo chmod -R a+rX music`。若 `data/covers` 是之前由 root 创建的子目录，也要一并 chown；应用启动时会主动检查目录可写性并提示修复命令。

### 2. 忘记管理员密码

- 若还能登录其他管理员账号：在「用户」中重置。
- 否则查看首次启动日志中的随机密码；仍无法找回时，备份后删除 `data/yumusic.db` 重新初始化（会丢失数据）。
- 设置了 `YM_ADMIN_PASSWORD` 只影响**首次**初始化，不会重置已有账号密码。

### 3. 扫描后曲目为 0 / 全部失败

- 检查「曲源 → 编辑」中的本地路径是否为**容器内路径**（如 `/music`），而不是宿主机路径。
- 检查日志（后台「日志 → scan」或 `docker compose logs`）中的 FFprobe 报错。
- 确认镜像内 FFmpeg 可用：`docker exec yumusic ffprobe -version`。
- WebDAV：先点「测试连接」；确认地址不带账号密码与查询参数，远程根目录正确，账号对目标目录有读权限。

### 4. 手机端起播慢或一直转圈

- 本地文件应直接流式播放；首次播放 WMA/APE 需要转码，会有几秒等待，之后命中缓存。
- WebDAV 曲源受上游网盘速度影响；确认 Nginx 已关闭 `proxy_buffering`。
- 检查设置中的音质策略：选择「兼容优先」会把所有非 MP3 转码，反而更慢；一般保持「自动」。
- iPhone Safari 需要用户手势触发播放；页面会在点击后同步设置音源并调用 `play()`，若仍被拦截，再点一次播放按钮。

### 5. 播放到一半失败 / 无法拖动进度 / 固定时间断流

- 本地文件由 `http.ServeContent` 提供完整 Range 支持；WebDAV 转发 Range 并返回 206。
- 若 WebDAV 忽略 Range 返回 200，播放器会回退为整段 200 流式播放（无法拖动属于上游限制）；预加载不会缓存截断片段。
- 若在固定时间（如 10 分钟）断流，检查 Nginx 的 `proxy_read_timeout` / `proxy_send_timeout`：示例已改为 3600s，旧配置的 600s 会切断长音频。
- 查看后台「播放诊断」与「日志 → stream / transcode」中的告警。

### 6. 转码失败

- 查看日志中的 FFmpeg 报错（文件损坏、编码不受支持、磁盘满等）。
- 确认曲源开启了「允许转码」，且缓存目录可写。
- 检查磁盘剩余空间：后台「存储」页有显示。

### 7. 反向代理后登录状态丢失 / 一直跳登录

- 确认 Nginx 传递了 `Host` 与 `X-Forwarded-Proto`。
- HTTPS 下确认浏览器地址是 `https://`，不要与 HTTP 混用。
- 若前面还有一层 CDN，请确保 Cookie 未被剥离。

### 8. 备份恢复后需要重新登录

恢复会用快照覆盖 `sessions` 表，备份之后创建的会话会失效；重新登录即可。

### 9. 后台某个页面空白

打开浏览器开发者工具 Console 查看错误；同时确认 `curl http://127.0.0.1:8096/assets/js/admin.js` 返回 200。若为旧缓存，强制刷新（Ctrl + Shift + R）。

### 10. 登录提示「登录失败次数过多」

同一账号或同一 IP 在 15 分钟内连续失败 8 次会被临时限制，等待 15 分钟后自动解除。

## 安全说明

- 密码使用 bcrypt 哈希；会话令牌只存 SHA-256 哈希，Cookie 为 `HttpOnly` + `SameSite=Lax`，HTTPS 下自动 `Secure`。
- 所有写操作要求自定义头 `X-YM-CSRF: 1`，配合 `SameSite=Lax` 防御 CSRF。
- 登录失败按账号与 IP 限流（15 分钟 8 次）。
- WebDAV 密码使用 AES-256-GCM 加密存储，密钥保存在 `data/secret.key`（权限 0600）或由 `YM_SECRET_KEY` 派生；接口永不返回明文密码。
- WebDAV 地址校验拒绝内嵌账号密码、查询参数、换行注入；重定向仅允许同主机或公网 HTTP(S) 跨主机目标，拒绝回环/私网/链路本地/元数据地址与降级，跨主机时移除认证头。
- 本地曲源读取统一经过路径收敛校验，拒绝 `..` 与越界路径；静态资源来自内嵌文件系统，不暴露磁盘路径。
- 响应头包含 CSP、`X-Content-Type-Options`、`X-Frame-Options: DENY`、`Referrer-Policy` 等。
- SQL 全部使用参数化查询；前端输出统一转义，避免 XSS。
- 转码并发受限（默认 1，可配置 1–4），避免打满 CPU。
- 容器以非 root 用户（uid 1000）运行。

## 已知问题与验证状态

> 完整的构建、自动化测试、浏览器交互与 Docker 运行记录见 [docs/TEST_REPORT.md](docs/TEST_REPORT.md)。

### 已验证（本版本实际执行）

- `go mod tidy`、`go vet ./...`、`go test ./...`、`go build ./cmd/yumusic` 全部通过。
- 管理后台 9 个页面在无头 Chromium 中逐页加载，无 JavaScript 报错、无 4xx/5xx 资源请求。
- 本地 MP3 / FLAC / WMA 播放、Range 206、转码与缓存、内嵌封面提取、LRC 歌词匹配、播放历史与进度保存。
- WebDAV（模拟服务）扫描、代理流播放、Range、转码、远程歌词、密码加密与重启后解密。
- 数据库备份创建 / 校验 / 下载 / 恢复 / 删除，非法文件名与路径遍历拦截。
- 权限隔离（管理员 / 普通用户 / 访客）、未登录 401、缺少 CSRF 头 403、登录限流 429。
- Docker 镜像实际构建（linux/amd64）、非 root 运行、健康检查、FFmpeg 可用、容器重启与重建后数据与加密密钥持久化。
- ARM64 交叉编译产物验证（`CGO_ENABLED=0 GOARCH=arm64` 构建成功）。
- 播放性能：无头 Chromium 连续切换 20 首本地曲目平均约 28 ms；连续切换 WebDAV MP3 / FLAC 平均约 25–30 ms；预加载命中的下一首约 25 ms；快速连续点击 10 首后最终歌曲正常播放，无 JS 报错与请求堆积。
- 预加载流量：单曲播放 4 秒期间，旧版预加载会下载下一首完整文件（测试文件 1.20 MB），新版仅请求 262 KB 头部数据（约减少 78%），且不再为每首歌重复 PROPFIND（12 首曲目从 12 次降为 1 次）。
- 媒体控制：Chromium 中确认 `previoustrack` / `nexttrack` 已注册、`seekbackward` / `seekforward` 已清除，模拟锁屏 `nexttrack` 后歌曲、封面与播放状态同步更新；断网报错后恢复网络可重试/自动恢复播放。

### 待验证 / 已知限制

- **iPhone Safari 真机播放与锁屏控制**：代码已按 iOS 手势限制与 Media Session 规范实现，并在 Chromium 中验证处理器注册与元数据同步，但**未在真实 iPhone 上测试**，锁屏/控制中心/AirPods/车载控制与 PWA 模式均标记为待真机验证。
- **ARM64 Docker 镜像运行**：多架构镜像由 GitHub Actions（QEMU）构建，本地环境无法运行 arm64 容器，arm64 镜像实际运行待 CI 验证。
- **不同 iOS 版本差异**：iOS 对锁屏进度条、`seekto`、后台切歌的限制随系统版本不同，需要在目标设备上确认。
- **网络波动恢复**：已通过浏览器离线/恢复模拟验证；真实弱网、上游 WebDAV 断线与重连仍需按实际环境观察。
- **性能目标为实测参考**：本机与模拟延迟环境下的数据不代表所有网络环境；公网 WebDAV 的实际起播时间取决于上游响应与带宽。
- **公网 HTTPS / 真实 OpenList / 网盘 WebDAV**：使用本地模拟 WebDAV 服务验证协议与代理逻辑，未连接真实第三方网盘测试。
- **大曲库性能**：列表接口一次加载全部曲目构建索引，数万首曲目时首屏可能变慢，尚未做分页虚拟化。
- 不支持自签 HTTPS 证书的 WebDAV 站点。
- 访客模式为全局只读开关，暂不支持访客账号单独管理。
- 后台暂无「取消正在进行的转码」按钮，转码任务会执行到完成或超时。
- 音频格式支持取决于浏览器：APE / WMA 依赖 FFmpeg 转码；「原始音质」策略下浏览器无法播放的格式会播放失败。

完整变更记录见 [CHANGELOG.md](CHANGELOG.md)。

## 许可

本项目为私人自托管工具；使用与分发请遵守所在地区法律法规及第三方依赖许可（Go、modernc.org/sqlite、gowebdav、FFmpeg 等）。
