# 更新日志

本项目遵循语义化版本（`主版本.次版本.修订号`），预发布版本附加 `-alpha.N` / `-beta.N` 后缀。

## [3.0.0-alpha.3] - 2026-12-17

### 新增

- 内嵌歌词完整提取：不再仅依赖 FFprobe 通用歌词字段，直接解析 MP3 ID3v2 `USLT`（普通文本）与 `SYLT`（同步时间轴），兼容 ID3v2.2/2.3/2.4、UTF-16/UTF-8、`TXXX` 歌词标签与 APEv2 尾标签；兼容 FLAC / OGG / OPUS 的 Vorbis Comment（`LYRICS` / `UNSYNCEDLYRICS` / `SYNCEDLYRICS`）与 M4A / MP4 的 `©lyr` atom；FFprobe 标签仅作为回退。
- 内嵌歌词支持普通文本与 LRC 同步歌词展示（普通文本按行展示、不参与逐句高亮）。
- WebDAV 曲库内嵌歌词提取：通过 HTTP Range 分段读取远程文件标签，不下载整首歌曲。
- 已有歌曲支持单曲「重新提取内嵌歌词」与整库/按曲源「批量提取歌词」（后台音乐列表与曲目详情），不会覆盖手动编辑歌词与同名 `.lrc` 的优先级。
- 新增真实内嵌歌词文件专项测试（FFmpeg 生成 MP3 / FLAC / M4A / OGG / OPUS 文件 + 合成 ID3 USLT/SYLT/APEv2 + 模拟 WebDAV Range 提取）。
- 电脑首页「上次听到」卡片改为左侧歌曲信息、右侧完整正方形专辑封面，背景改为低饱和静态渐变，不再放大裁切封面作为横幅背景。
- 全屏播放器改用稳定的静态渐变背景（移除大半径模糊封面层与相关滤镜），并移除全屏层内 `backdrop-filter`，修复 iPhone Safari 全屏播放器异常彩色色块；为不支持 `backdrop-filter` 的浏览器提供纯色回退。
- 新增播放稳定性专项测试：WebDAV 跨 256 KB 头部缓存边界 Range 206、上游忽略 Range 回退、跨主机重定向凭据剥离、慢速上游连续流无固定超时。
- 新增播放器缓冲卡顿看门狗与网络恢复逻辑：播放中等待缓冲超时会从当前进度自动重连；网络恢复（`online`）时自动重试网络错误或重新建立缓冲连接。
- 保留 alpha.2 之后的 WebDAV 性能优化：共享 HTTP 连接池（Keep-Alive）、曲源凭据与 WebDAV 客户端内存缓存、歌词与目录列表缓存、封面解析缓存与并发合并、上游过期连接自动重试。
- 保留下一首轻量预加载（256 KB 头部缓存、最多 4 首、不下载整首、不启动转码、不创建第二个音频流）与播放诊断、Media Session 功能。

### 修复

- 恢复并加固 Docker 挂载目录权限配置：容器保持 `UID/GID 1000:1000` 非 root 运行、保留健康检查；镜像预创建 `/data/covers` 与 `/cache/transcode`；CI 冒烟测试启动前执行 `chown -R 1000:1000 data cache backups music` 并校验容器 uid/gid 与 `/data/covers` 可写；应用启动时主动检查数据/缓存/备份/封面目录可写性，避免再次出现 `/data/covers permission denied`。
- 修复头部缓存续传在 256 KB 边界可能截断 206 响应的问题：跨头部缓存范围的请求会先校验上游 206 与 `Content-Range`，失败则回退为完整上游 Range 请求；上游忽略 Range 返回 200 时不再缓存截断的头部片段。
- 修复跨主机重定向认证信息泄露：HTTP 客户端跨主机跳转时显式移除 `Authorization` / `Proxy-Authorization` / `Cookie`；FFprobe / FFmpeg 探测、封面提取与转码前先安全解析最终地址，跨主机时不转发认证头。
- 完善跨主机重定向安全校验：拒绝回环、私网、链路本地、未指定、组播、`.local` / `.internal` 与纯数字主机，拒绝 HTTPS→HTTP 降级与带账号密码的跳转 URL，同时保留 OpenList/AList 公网签名 URL 跳转兼容。
- 排查并消除长音频固定时间断流隐患：服务端不设置 `WriteTimeout`；Nginx 示例 `proxy_read_timeout` / `proxy_send_timeout` 从 600s 调整为 3600s 并增加 `send_timeout`；流媒体响应增加 `X-Accel-Buffering: no`。
- 修复预加载与当前播放互不干扰的边界：跨边界续传失败时回退，不会向当前播放写入错误字节；补充专项回归测试。
- 修复纯文本歌词无时间标签时无法显示的问题；同步歌词继续支持时间轴高亮、点击跳转与偏移。
- 修复设置接口在旧客户端未提交 `prefetchEnabled` 时会误关闭预加载的问题（保留 alpha.2 修复）。
- 修复断网时错误提示不准确的问题，并在网络恢复后自动重试（仅针对网络类错误）；新增缓冲卡顿自动恢复。
- 修复首页横幅以放大裁切封面作为背景的问题，以及 iPhone Safari 全屏播放器彩色色块问题。

### 变更

- 版本号统一升级为 `3.0.0-alpha.3`：Go 后端 `internal/version/version.go`、前端与管理后台版本信息、HTML 静态资源缓存查询参数（`?v=3.0.0-alpha.3`）、Docker Release 工作流、Docker Compose 示例、README、CHANGELOG 与测试报告。
- Alpha 预发布镜像仅推送精确标签 `ghcr.io/<owner>/yumusic:3.0.0-alpha.3`，不覆盖 `latest`、`3`、`3.0` 等稳定标签。
- `docker-compose.yml` 明确 `user: "1000:1000"`，并更新挂载目录授权说明。
- 管理后台曲目详情增加「重新提取内嵌歌词」，音乐列表增加「批量提取歌词」。
- 静态资源引用增加版本查询参数，配合原有 `Cache-Control` 降低升级后旧脚本缓存问题。

## [3.0.0-alpha.2] - 2026-12-16

### 新增

- 补全管理后台 `web/assets/js/admin.js`：概览、曲源、音乐、用户、播放诊断、存储、备份、设置、日志 9 个页面全部接入真实后端 API。
- 曲源管理支持本地目录与 WebDAV 的新建、编辑、启用/停用、测试连接、目录浏览、扫描实时进度与日志、扫描记录、删除。
- 音乐管理支持搜索、失效筛选、分页、元数据编辑与锁定、重新读取文件元数据、歌词编辑/清除、删除曲目记录、清理失效记录。
- 用户管理支持新建、编辑角色与显示名、停用、重置密码（可复制）、删除。
- 存储页支持转码/封面缓存统计与按范围清理；备份页支持创建、下载、校验后恢复（自动生成恢复前备份）、删除。
- 设置页支持站点信息、默认主题与音质、访客只读访问、定时扫描、转码码率/并发、缓存上限、定时备份与保留数量，以及修改当前管理员密码。
- 新增 Docker 部署文件：`Dockerfile`（多阶段构建、含 FFmpeg、非 root、健康检查、支持 amd64/arm64）、`docker-compose.yml`、`.dockerignore`、`.env.example`。
- 新增 GitHub Actions：`ci.yml`（Go 测试、JS 语法与静态资源检查、Docker 构建冒烟测试）、`docker.yml`（验证后发布多架构 GHCR 镜像与 GitHub Release，预发布不覆盖 `latest`）。
- 新增 `deploy/nginx.conf.example`（Nginx 反向代理与 HTTPS 示例）、`scripts/check-assets.mjs`、`docs/TEST_REPORT.md`（构建与运行测试报告）。
- 新增自动化测试：`internal/auth`、`internal/api`（集成测试含 WebDAV 模拟服务、转码、备份恢复、权限与安全）、`internal/backup`、`internal/db`、`internal/library`、`internal/settings`。
- 新增数据库迁移 v2：日志模块索引、播放次数索引、曲源可用性索引。
- 后台接口新增曲源扫描状态字段 `scanning`。

### 修复

- 修复管理后台缺失 `admin.js` 导致后台空白、无法操作的问题；删除旧版前端原型 README 中的演示数据说明，项目中不再包含模拟数据。
- 修复偏好保存后接口返回未归一化值的问题（非法主题/音质现在会归一化后返回）。
- 修复 WebDAV 同名 `.lrc` 歌词未拼接远程根目录导致无法读取的问题。
- 修复设置中的转码并发数在运行时未生效的问题（现在保存后立即调整并发信号量）。
- 修复本地曲源读取未做严格路径收敛校验的问题：流媒体、转码、歌词、重新解析元数据统一经过 `safeJoin`，拒绝 `..` 越界路径。
- 修复 WebDAV 代理请求会跟随任意主机重定向的问题，限制为同主机且最多 3 次。
- 修复反向代理头信任问题：仅当请求来自本机/内网代理时才采信 `X-Forwarded-For` 与 `X-Forwarded-Proto`，避免公网客户端伪造 IP 绕过登录限流。
- 修复 WebDAV 地址允许内嵌账号密码、查询参数的问题，新增地址与远程路径安全校验。
- 修复备份模块在独立使用时未注册 SQLite 驱动的问题。
- 修复 `adminOverview` 使用字符串拼接数据库路径的问题，统一使用 `filepath.Join`。

### 变更

- 版本号统一升级为 `3.0.0-alpha.2`。
- 重写中文 README：项目介绍、功能、Docker/宝塔部署、Nginx 反代、HTTPS、管理员初始化、本地与 WebDAV 曲源、OpenList 示例、备份恢复、镜像升级、常见问题、安全说明与验证状态。
- 后台页面副标题与静态资源引用改为动态/统一版本信息；补充 `info`、`archive`、`music` 图标。
- 管理后台样式补充少量工具类（工具栏、搜索框、分页、键值列表、代码块、缩略图等），保持原有视觉风格与设计变量。

## [3.0.0-alpha.1]

- 初始 3.0 后端与前端：Go 服务、SQLite 数据库、本地/WebDAV 曲源扫描、流媒体 Range、FFmpeg 按需转码、封面与歌词、歌单/收藏/历史/跨设备进度、登录与权限、系统设置、日志、备份恢复；管理后台前端脚本缺失。
