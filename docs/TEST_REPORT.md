# YuMusic 3.0.0-alpha.3 构建与运行测试报告

本报告记录 `3.0.0-alpha.3` 在本机环境实际执行过的构建、自动化测试、升级兼容性、内嵌歌词、播放稳定性、Docker 权限与运行、界面冒烟及 WebDAV 性能对比。未实际执行的项目在「待验证 / 已知限制」中明确列出，不做已完成声明。

- 测试日期：2026-12-17（版本发布前最终回归）
- 代码版本：`3.0.0-alpha.3`（`internal/version/version.go`）
- 测试环境：Ubuntu 22.04 x86_64、Go 1.21.4、Docker 27.5.1 / Compose v2.33、FFmpeg（系统包）、Node 22.13、Chromium（Playwright 1.64 驱动）

## 1. 静态检查与自动化测试

| 检查项 | 命令 | 结果 |
| --- | --- | --- |
| 代码格式 | `gofmt -l .` | 无输出（通过） |
| 静态分析 | `go vet ./...` | 通过，无告警 |
| 自动化测试 | `go test -count=1 -timeout 10m ./...` | 6 个含测试包全部 `ok`（api / auth / backup / db / library / settings） |
| 后端构建 | `go build -trimpath ./cmd/yumusic` | 通过 |
| 前端语法 | `node --check web/assets/js/*.js` | 全部通过 |
| HTML 资源引用 | `node scripts/check-assets.mjs` | `OK: 2 HTML files, 26 local references verified.` |

自动化测试共 **41 个顶层用例**（alpha.2 为 31 个，本版新增 10 个，部分用例内含多个子测试）。本版新增用例：

- `TestExtractEmbeddedLyricsRealFiles`：FFmpeg 生成真实 MP3 / FLAC / M4A / OGG / OPUS 文件，验证内嵌歌词提取。
- `TestID3USLTAndSYLT`：ID3v2.2 / 2.3 / 2.4 `USLT`、`SYLT`（同步时间轴转 LRC）与 UTF-16 / UTF-8 解码。
- `TestParseAPEv2Lyrics`：APEv2 尾标签歌词回退解析。
- `TestEmbeddedLyricsOverHTTPRange`：远程 HTTP Range 分段读取内嵌歌词，不下载整首文件；覆盖 200 回退与无 Range 场景。
- `TestEmbeddedLyricsScanAndReextract`：扫描提取、单曲重新提取、批量提取，以及手动歌词与同名 `.lrc` 优先级不被覆盖。
- `TestWebDAVEmbeddedLyrics`：模拟 WebDAV 曲库的内嵌歌词扫描与提取。
- `TestWebDAVStreamBeyondHeadCacheAndRange`：WebDAV 跨 256 KB 头部缓存边界的 Range 206 续传完整性。
- `TestWebDAVUpstreamIgnoringRangeFallback`：上游忽略 Range 返回 200 时回退完整请求，不缓存截断片段。
- `TestRedirectStripsAuthorizationOnCrossHost`：跨主机重定向时剥离 `Authorization` / `Proxy-Authorization` / `Cookie`。
- `TestSlowWebDAVStreamCompletesWithoutFixedTimeout`：慢速上游连续流播放不因固定写超时中断。

`internal/library` 原有 `TestRedirectSafety` 同步扩展，覆盖私网、回环、链路本地、`.local` / `.internal`、纯数字主机、HTTPS→HTTP 降级与带账号密码跳转等场景。

## 2. 内嵌歌词专项验证

- **格式覆盖**：MP3（ID3v2.2/2.3/2.4 的 `USLT` 普通歌词、`SYLT` 同步歌词、`TXXX` 歌词标签）、FLAC / OGG / OPUS（Vorbis Comment `LYRICS` / `UNSYNCEDLYRICS` / `SYNCEDLYRICS`）、M4A / MP4（`©lyr`）、APEv2 尾标签；FFprobe 通用标签仅作为回退。
- **远程提取**：WebDAV 曲目通过 HTTP Range 读取标签区与歌词帧，不下载整首歌曲；上游返回 200 时做有界读取，避免大文件整首拉取。
- **接口与后台**：`POST /api/admin/tracks/{id}/lyrics/extract`（单曲）、`POST /api/admin/lyrics/extract`（支持 `{}` 全库、`trackIds`、`sourceId`）均通过测试；曲目详情返回 `embeddedLyrics`。
- **优先级**：手动编辑歌词 > 同名 `.lrc` > 内嵌歌词；重新提取不会覆盖手动歌词与 `.lrc`。
- **纯文本歌词展示**：无时间标签的歌词按行显示，不参与逐句高亮。无头 Chromium 实测导入纯文本 `.lrc` 后，全屏播放页显示「歌词 · 纯文本」及三行歌词原文，页面无 JS 报错。
- **后台按钮**：Chromium 冒烟确认音乐列表存在「批量提取歌词」、曲目详情抽屉存在「重新提取内嵌歌词」。

## 3. 播放稳定性与重定向安全专项验证

- 头部缓存增加 `complete` 标记：预加载校验上游总长度，忽略被截断的 200 响应，避免缓存错误前缀。
- 跨头部缓存边界的 Range 请求先校验上游 206 与 `Content-Range`，校验失败则回退为完整上游 Range 请求，不再向当前播放写入错误字节。
- 流媒体响应增加 `X-Accel-Buffering: no`；服务端不设置 `WriteTimeout`；Nginx 示例 `proxy_read_timeout` / `proxy_send_timeout` 调整为 3600s，并增加 `send_timeout 3600s`。
- 重定向安全：跨主机跳转仅允许 HTTP(S)，拒绝回环、私网、链路本地、未指定、组播、`.local` / `.internal` 与纯数字主机，拒绝 HTTPS→HTTP 降级与带账号密码的跳转 URL；FFprobe / FFmpeg 在探测、封面提取与转码前先解析最终地址，跨主机时不转发认证头。
- 播放器增加缓冲卡顿看门狗（15 秒无进展自动从当前进度重连，最多 2 次）与网络恢复（`online`）重试/重连逻辑，断网时保留当前进度。前端逻辑已通过 `node --check` 语法检查，真机与真实弱网环境表现列入待验证。

## 4. alpha.2 → alpha.3 无损升级验证

在同一数据目录上先启动 `3.0.0-alpha.2` 完成初始化、扫描、收藏、歌单、手动歌词与备份，再停止并启动 `3.0.0-alpha.3`：

- 健康检查版本由 `3.0.0-alpha.2` 变为 `3.0.0-alpha.3`，数据库迁移自动执行，无需手动操作。
- 升级后保留：曲目 2 首、歌单 1 个、收藏 1 条、手动歌词 1 条、用户 1 个、曲源 1 个、备份 1 份；`data/secret.key` 未变更（修改时间早于升级启动，WebDAV 加密密码仍可解密）。
- 升级后执行「批量重新提取内嵌歌词」：共 2 首，成功 2，失败 0。
- 备份文件（`.db` / `.json` / `.key`）完整保留，可用于回退。

## 5. Docker 构建与权限验证

在项目目录构建 `yumusic:3.0.0-alpha.3`（多阶段：`golang:1.23-alpine` 构建 → `alpine:3.20` 运行，安装 FFmpeg / ca-certificates / tzdata）：

- 镜像构建成功；容器进程为 `uid=1000(yumusic)` / `gid=1000`，非 root 运行，保留 `HEALTHCHECK`。
- 镜像预创建 `/data/covers` 与 `/cache/transcode`，权限 `0750`；容器内 `/data`、`/data/covers`、`/cache`、`/backups` 均可写。
- `/api/health` 返回 `{"ok":true,"version":"3.0.0-alpha.3"}`，Docker 健康状态 `healthy`；静态资源查询参数为 `?v=3.0.0-alpha.3`。
- 使用错误属主的挂载目录启动时，应用主动检查并输出明确的 `chown` 修复提示后退出，不再出现隐晦的 `/data/covers permission denied`。
- `.github/workflows/ci.yml` 冒烟测试启动前执行 `sudo chown -R 1000:1000 data cache backups music`，并断言容器 uid/gid 为 1000、关键目录可写及健康检查版本为 `3.0.0-alpha.3`。
- `docker-compose.yml` 明确 `user: "1000:1000"`，升级文档与 README 已补充目录授权步骤。
- **ARM64**：通过 buildx + QEMU 单独构建 arm64 镜像成功（镜像归档约 54 MB）。本机同时构建 amd64/arm64 合并清单时因 Docker overlay 空间不足失败（`no space left on device`，环境限制而非代码问题）；arm64 容器实际运行与多架构合并发布待 GitHub Actions 验证。

## 6. 浏览器界面冒烟测试（无头 Chromium）

- **首页横幅**：不存在旧版 `.banner-bg` / `.banner-shade`；右侧 `.banner-cover` 为完整正方形封面（实测 208×208），`backdrop-filter` 计算值为 `none`。
- **全屏播放页**：`backdrop-filter` 计算值为 `none`，旧版 `.np-bg` 模糊背景层不再渲染；背景为静态低饱和渐变。
- **歌词**：纯文本歌词正常展示（见第 2 节）。
- **管理后台**：音乐列表「批量提取歌词」与曲目详情「重新提取内嵌歌词」按钮均存在且可定位。
- 全程 `PAGE_ERRORS: []`，除登录前预期 401 外 `BAD_RESPONSES: []`。
- iPhone Safari 全屏播放器彩色色块修复已通过移除 `backdrop-filter` / 大半径模糊背景层并改用静态渐变实现，在 Chromium 中计算样式验证通过；**真实 iPhone Safari 显示效果待真机验证**。

## 7. WebDAV 切歌性能对比（alpha.2 vs alpha.3）

测试条件：本机模拟 WebDAV 服务，PROPFIND 与 GET 均增加 30 ms 延迟，音频按 32 KB 分块、每块 4 ms 发送；曲库 8 首 12 秒 192 kbps MP3（约 288 KB/首）。两个版本使用相同夹具、相同端口顺序独立启动，各执行一次完整流程：

| 指标 | alpha.2 | alpha.3 |
| --- | --- | --- |
| 扫描 8 首耗时 | 0.41 s | 1.02 s |
| 冷启动首段 Range（`bytes=0-65535`）平均 | 37.3 ms | 37.1 ms |
| 预加载下一首（256 KB 头部）平均 | 67.4 ms | 67.4 ms |
| 预加载后切歌 Range 平均 | 1.3 ms | 1.2 ms |
| 预加载后切歌最小 / 最大 | 0.8 / 2.4 ms | 0.8 / 3.5 ms |
| 跨头部缓存 Range（`bytes=270000-`）平均 | 32.9 ms | 32.0 ms |

说明：

- 预加载后的切歌由 256 KB 头部缓存直接返回，均在 1–4 ms；冷启动与跨头部缓存续传仍走上游，两版本差异在测量误差范围内，播放链路无性能回退。
- alpha.3 扫描耗时增加约 0.6 秒，是因为扫描阶段需要额外通过 HTTP Range 读取每首歌的内嵌歌词标签（8 首约多 8 次 Range 请求，在 30 ms 模拟延迟下约 +75 ms/首）。这是内嵌歌词完整提取的预期代价；已有曲库可在后台按需「批量提取歌词」，不影响播放与预加载性能。
- 以上为本机模拟网络条件下的实测值，不代表所有公网环境；真实 WebDAV/OpenList 的耗时取决于上游响应与带宽。

## 8. 待验证 / 已知限制

以下项目**未在本环境实际验证**，交付时如实标记为待验证：

- **iPhone 真机锁屏与连续播放**：锁屏/控制中心按钮布局、AirPods / 蓝牙 / 车载控制、后台切歌、PWA 模式、锁屏歌词与长时间连续播放稳定性**未在真实 iPhone 上测试**，浏览器模拟与代码检查不能视为真机验收通过。
- **iPhone Safari 全屏播放器彩色色块修复**：仅在 Chromium 中验证计算样式与静态代码，真实 iPhone Safari 显示效果待真机确认。
- **弱网缓冲卡顿自动恢复**：看门狗与 `online` 重试逻辑已实现并通过语法检查，真实移动网络下的切换与恢复表现待真机/弱网验证。
- **ARM64 镜像运行**：arm64 镜像已成功构建，但未在 ARM64 设备上实际启动运行；多架构合并构建与发布待 GitHub Actions（`docker.yml`）验证。
- **真实第三方 WebDAV / OpenList 与公网 HTTPS**：仅使用本地模拟 WebDAV 服务验证协议、Range 与重定向逻辑；自签证书 WebDAV 不支持。
- **宝塔面板与 Nginx 反向代理实机部署**：提供配置示例与文档说明，未在宝塔面板实机操作验证。
- **大曲库性能**：曲库索引一次性加载，数万首曲目时首屏可能变慢；扫描阶段远程内嵌歌词提取会增加每首一次 Range 请求，超大曲库建议分批提取，未做性能压测与虚拟滚动。
- **GitHub Actions 实际运行**：工作流文件已编写并通过本地等价命令检查，但未在 GitHub 上实际触发运行。
- 访客模式为全局只读开关，不支持独立访客账号管理。
- 后台暂无取消进行中转码任务的按钮。
- 浏览器无法直接解码的格式（如 APE / 部分 WMA）依赖 FFmpeg 转码；选择「原始音质」时此类文件可能无法播放。

## 9. 结论

`3.0.0-alpha.3` 的后端构建、41 个自动化测试用例、真实内嵌歌词文件提取、WebDAV Range 歌词提取、播放稳定性与重定向安全专项测试、alpha.2 → alpha.3 无损升级、Docker 非 root 权限与健康检查、界面冒烟及 WebDAV 切歌性能对比均已实际执行并通过。iPhone 真机锁屏/连续播放、真实 Safari 显示、真实第三方 WebDAV/OpenList、ARM64 容器实际运行与 GitHub Actions 多架构发布属于待验证项，已在 README 与 CHANGELOG 中同步说明，未标记为真机验收通过。
