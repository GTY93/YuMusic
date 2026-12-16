# YuMusic 3.0.0-alpha.2 构建与运行测试报告

本报告记录 `3.0.0-alpha.2` 在本机环境实际执行过的构建、自动化测试、接口验证、浏览器交互测试与 Docker 运行验证。未实际执行的项目在「待验证 / 已知限制」中明确列出，不做已完成声明。

- 测试日期：2026-12（版本发布前最终回归）
- 代码版本：`3.0.0-alpha.2`（`internal/version/version.go`）
- 测试环境：Ubuntu 22.04 x86_64、Go 1.21.4、Docker 27.5.1 / Compose v2.33、FFmpeg（系统包）、Node 22.13、Chromium（Playwright 1.64 驱动）

## 1. 静态检查与单元/集成测试

| 检查项 | 命令 | 结果 |
| --- | --- | --- |
| 代码格式 | `gofmt -l .` | 无输出（通过） |
| 依赖整理 | `go mod tidy` | 无差异（通过） |
| 静态分析 | `go vet ./...` | 通过，无告警 |
| 自动化测试 | `go test -count=1 ./...` | 6 个含测试包全部 `ok`（api / auth / backup / db / library / settings） |
| 后端构建 | `go build ./cmd/yumusic` | 通过 |
| 前端语法 | `node --check web/assets/js/*.js` | 全部通过 |
| HTML 资源引用 | `node scripts/check-assets.mjs` | `OK: 2 HTML files, 26 local references verified.` |
| 交叉编译 | `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build` | 通过，产物为 ELF aarch64 |

自动化测试共 26 个顶层用例（部分用例内含多个子测试），覆盖：

- `internal/db`：数据库打开与迁移 v2、重复迁移幂等、WAL 与外键、迁移保留数据。
- `internal/auth`：首次管理员初始化生成随机密码、登录/会话/登出、登录失败限流且不影响其他账号、用户生命周期、访客会话。
- `internal/settings`：默认值、保存与重载、参数归一化、公开设置不含管理字段。
- `internal/backup`：备份创建/列表/校验/删除、损坏检测、恢复（含恢复前自动快照）、按数量清理。
- `internal/library`：`safeJoin` 目录遍历防护、曲源校验（本地/WebDAV）、转码判定与音质标签、MIME、URL 拼接、封面文件名确定性。
- `internal/api`（httptest + 临时目录 + 真实 WAV 夹具 + 模拟 WebDAV 服务）：
  - 健康检查、静态资源、安全响应头、SPA 回退、路径遍历拦截；
  - 未登录 401、缺少 CSRF 头 403、权限隔离、访客只读；
  - 本地曲源测试/浏览/扫描、元数据编辑锁定、Range 206、歌词、封面回退、删除文件后失效与清理；
  - 按需转码（FFmpeg 生成真实 MP3 伪装为 `.wma` 触发转码）、Range、缓存统计与清理；
  - WebDAV 模拟服务：非法 URL 拒绝、错误密码、更新、测试、浏览、扫描、Range 代理、远程歌词、停用；
  - 用户数据持久化：喜欢、歌单增删改与排序、跨用户 404、历史、进度与跨设备续播、偏好归一化；
  - 管理后台接口：概览、用户、设置运行时生效、缓存清理、备份创建/列表/下载/恢复/删除、日志过滤、播放诊断；
  - 扫描任务状态、HTTP 层登录限流 429。

## 2. 本地运行接口验证

使用临时数据目录启动真实二进制（端口 18096），以 curl 逐项验证：

- 首次启动自动创建管理员，`/api/health` 返回 `{"ok":true,"version":"3.0.0-alpha.2"}`。
- 无 CSRF 头登录返回 403，带 `X-YM-CSRF: 1` 登录成功并下发会话 Cookie；`/api/auth/me` 正常。
- 管理后台：创建本地曲源、测试连接、扫描 3 首、`/api/admin/tracks` 返回正确元数据，WMA 标记 `needsTranscode=true`。
- 播放：MP3/FLAC 完整响应 200、Range 请求返回 206；WMA 经 FFmpeg 转码返回 200，转码后 Range 同样为 206。
- 歌词：同目录 `.lrc` 匹配成功（`source=file`）。
- 封面：内嵌 JPEG 封面提取成功（`/api/covers/track/1`，2390 字节）。
- 静态与安全：`/admin.html`、`/assets/js/admin.js`、`/assets/css/admin.css` 均 200；`/assets/../go.mod` 返回 404；`/..%2f..%2fetc/passwd` 仅返回 SPA 首页，未泄露文件。
- 用户与权限：创建普通用户 alice，alice 登录后访问 `/api/admin/overview` 返回 403；喜欢、歌单、进度、偏好读写正常；访客默认被拒绝。
- 备份恢复：创建备份 → 删除曲目记录（3→2）→ 恢复后回到 3；非法备份名 `../yumusic.db` 被拒绝；备份下载 200。
- WebDAV（本地模拟 DAV 服务，端口 18097，Basic 认证）：创建曲源、测试、扫描 3 首、MP3 Range 206、FLAC 200、WMA 转码 200、远程 `.lrc` 匹配、封面懒提取成功。

## 3. 浏览器交互测试（无头 Chromium）

使用 Playwright 驱动 Chromium 对真实服务执行两轮脚本化测试：

- **后台页面加载**：登录后依次访问 9 个路由（概览、曲源、音乐、用户、播放诊断、存储、备份、设置、日志），页面均有内容，无 JS 报错、无失败网络请求；页面错误 `[]`，控制台仅有登录前的预期 401。
- **后台交互**：
  - 曲源新建 → 扫描（抽屉实时进度 3/3 → 完成，关闭后列表刷新）→ 删除；
  - 曲目详情抽屉打开 → 修改标题保存（抽屉保持打开、输入框保留新值）；
  - 用户新建 → 重置密码（生成 16 位新密码）→ 删除；
  - 设置保存站点描述；备份创建（3→4）；存储清理转码缓存；日志按 `error` 筛选（1 条）；播放诊断加载。
  - 最终结果：`PAGE ERRORS: []`、`BAD RESPONSES: []`，控制台仅登录前 401。
- **听歌端**：登录后播放 MP3（playing，进度推进）、FLAC（playing）、WMA（按需转码后完成播放，时长 2.97s）、歌词面板加载；无页面错误与失败请求。

测试过程中发现并修复的界面问题：

1. 启动扫描后立即重渲染导致扫描进度抽屉被关闭 → 改为扫描期间保留抽屉，关闭时再刷新列表。
2. 保存曲目元数据后详情抽屉被关闭 → 渲染支持 `keepDrawer`，保存后保持抽屉与表单状态。

## 4. Docker 构建与运行验证

在项目目录执行 `docker build -t yumusic:3.0.0-alpha.2 .`（多阶段：`golang:1.23-alpine` 构建 → `alpine:3.20` 运行，安装 FFmpeg / ca-certificates / tzdata）：

- 镜像构建成功，最终重新构建并冒烟验证：
  - 容器进程用户 `uid=1000(yumusic)`，非 root；
  - 容器内 `/usr/bin/ffmpeg`、`/usr/bin/ffprobe` 可用；
  - `/api/health` 返回 `{"ok":true,"version":"3.0.0-alpha.2"}`，`/`、`/admin.html`、`/assets/js/admin.js` 均 200，内置 `admin.js` 为最新版本；
  - Docker `HEALTHCHECK` 最终状态 `healthy`。
- 功能验证（端口 18098，挂载 `data`、`cache`、`backups`、`music:ro`）：
  - 登录、创建本地曲源 `/music`、测试 2 首、扫描、MP3 Range 206、创建备份均成功；
  - `docker restart` 后会话失效可重新登录，曲目数据保留；
  - `docker rm -f` 后用相同卷重建容器：登录成功，曲目 2 首、备份 1 个，`data/secret.key` 与 `data/covers/` 仍在；
  - 容器内创建 WebDAV 曲源（指向宿主机模拟 DAV 服务），重建容器后测试连接 3 首均成功，证明 `secret.key` 持久化且加密密码可解密；扫描新增 3 首、失败 0；WebDAV MP3 Range 206、WMA 转码 200，转码缓存位于 `/cache/transcode/` 且属主为 `yumusic`。
- `docker-compose.yml` 已按相同参数编写，但未在本机单独执行 `docker compose up` 端到端验证（等价参数已通过 `docker run` 验证）。

## 5. 待验证 / 已知限制

以下项目**未在本环境实际验证**，交付时如实标记为待验证：

- **iPhone Safari 真机播放**：已按 iOS 手势解锁与音频元素限制实现，但未在真实 iPhone 上测试，待真机验证。
- **ARM64 Docker 镜像运行**：本地环境缺少 QEMU/binfmt，无法运行 arm64 容器；已通过 `GOARCH=arm64` 交叉编译验证代码可构建，多架构镜像实际运行待 GitHub Actions（`docker.yml`）验证。
- **Media Session API 真机表现**：Chromium 中注册无报错，锁屏/通知栏控制未在真机验证。
- **公网 HTTPS / 真实 OpenList / 第三方网盘 WebDAV**：仅使用本地模拟 WebDAV 服务验证协议与代理逻辑，未连接真实网盘；自签证书 WebDAV 不支持。
- **宝塔面板与 Nginx 反向代理实机部署**：提供配置示例与文档说明，未在宝塔面板实机操作验证。
- **大曲库性能**：曲库索引一次性加载，数万首曲目时首屏可能变慢，未做性能压测与虚拟滚动。
- **GitHub Actions 实际运行**：工作流文件已编写并通过本地等价命令检查，但未在 GitHub 上实际触发运行。
- 访客模式为全局只读开关，不支持独立访客账号管理。
- 后台暂无取消进行中转码任务的按钮。
- 浏览器无法直接解码的格式（如 APE / 部分 WMA）依赖 FFmpeg 转码；选择「原始音质」时此类文件可能无法播放。

## 6. 结论

`3.0.0-alpha.2` 的后端构建、26 个自动化测试用例、管理后台 9 个页面及主要交互、听歌端本地与 WebDAV 播放链路、Docker 镜像构建与容器重启/重建持久化均已实际执行并通过。真机兼容性、ARM64 镜像运行与真实第三方 WebDAV 服务属于待验证项，已在 README 与 CHANGELOG 中同步说明。
