# mini-subsonic

[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-red.svg)](https://github.com/the-shop/mitnc/blob/main/LICENSE)

[中文](#中文说明) | [English](#english)

---

<a id="中文说明"></a>

## 中文说明

轻量级个人 **Subsonic / OpenSubsonic** 兼容音乐后端服务，基于 **Go + SQLite (WAL) + FFmpeg** 构建，专为 NAS / WSL / 家庭服务器设计。

### 核心功能与特色

- **标准 Subsonic / OpenSubsonic 协议兼容**
  - 兼容 `Supersonic`、`Feishin`、`Subsonic Player`、`Symfonium`、`Amperfy` 等桌面与移动端客户端，支持 XML / JSON / JSONP 与 `/rest/<name>(.view)` 路由（见文末[已实现接口列表](#已实现接口列表)）。
- **只读挂载与零破坏设计**
  - 媒体库强制 `:ro` 只读挂载；CUE 拆轨、编码自动识别、封面/歌词缓存与下载标签写入均在内存、缓存目录与临时文件中完成，**绝不修改任何原始音频文件**。
- **多格式音频、CUE 拆轨与乱码自动修复**
  - 支持 `.mp3`、`.m4a`（AAC / ALAC）、`.aac`、`.opus`、`.flac`、`.tak`（TAK 2.x）、`.wv`（WavPack）、`.ape`、`.tta`、`.mpc`（Musepack）。
  - 支持内嵌 `CUESHEET`、外部 `.cue` 回退与超长有损 Mix 自动拆轨；兼容 UTF-8 / UTF-16 / Shift-JIS / GB18030，并自动修复 ID3v1 与 ID3v2 假 ISO-8859-1 CJK 乱码标签。
  - 支持目录内 `.nomedia` 文件递归排除。
- **智能转码、下界覆盖与可拖动缓存**
  - 支持 `lossless` / `all` / `none` 转码策略（`opus` / `mp3`）、IP/CIDR 白名单、Wi-Fi ↔ 4G 平滑切换（`smooth`）、`override` 取下界模式、`lossy_min_bitrate` 有损二次转码阈值、`.mpc` 兼容转码（`opus` / `mp3` / `mpc` 直出）与有损源误请求 `format=flac` 自动降级拦截。
  - `/cache/transcode` 落地缓存与自动 LRU 淘汰，提供完整 `Range 206` 拖动能力与 CUE 曲尾智能预缓存。
- **独立用户库、多用户 CLI 管理与零用户运行**
  - `library.db`（媒体索引）与 `user.db`（用户账号、收藏、评分、书签、播放统计、歌单、播放队列）彻底解耦，基于内容指纹与四级自愈匹配，移动文件或重建媒体库不丢用户数据。
  - 所有用户通过 CLI 管理（支持无密码用户与密码用户），依托 SQLite WAL **实时生效、无需 reload 或重启**。
  - 支持无用户启动（仅扫描生成 `library.db`，添加用户后自动开放 Subsonic 服务）。
- **统一 `config.toml`、Docker 严格隔离与运行时热重载**
  - 同一份 `config.toml` 可直接跨 Docker 与裸机（Raw）环境共用。
  - Docker 模式（`-docker`）自动忽略 `config.toml` 中的 `[storage]`、`server.listen` 与时区字段，强制使用容器挂载目录与 `TZ`。
  - 支持 `mini-subsonic reload`（校验配置 + `SIGHUP`）无锁原子热更新低风险配置。

### 固定目录约定

| 目录 | 固定内容 |
|---|---|
| `<config_dir>`（Docker: `/config`） | `config.toml` |
| `<data_dir>`（Docker: `/data`） | `library.db`、`user.db`、`mini-subsonic.pid` |
| `<cache_dir>`（Docker: `/cache`） | `covers/`、`transcode/`、`lyrics/` |
| `<log_dir>`（Docker: `/logs`） | `mini-subsonic-YYYY-MM-DD.log` |
| `root`（Docker: `/music:ro`） | 只读媒体库（Docker 模式未挂载 `/music` 将直接报错拒绝启动） |

### 快速开始

#### Docker 部署（推荐）

1. 将 [config/config.example.toml](config/config.example.toml) 复制到 `./config/config.toml` 并按需修改；
2. 修改 `docker-compose.yml` 中的宿主机媒体库挂载路径；
3. 启动并添加首个用户：

```bash
docker compose up -d --build
docker exec mini-subsonic mini-subsonic user add alice -docker                 # 无密码用户（LAN/VPN）
docker exec mini-subsonic mini-subsonic user add bob -password "secret" -docker # 密码用户
```

#### 裸机（Raw）部署

```bash
go build -o mini-subsonic ./cmd/mini-subsonic
./mini-subsonic serve -config /path/to/config.toml
```

> **从 `0.9.x` 升级到 `0.10.0` 提示**：`0.10.0` 已将 `[auth]` 从 `config.toml` 完全移除。升级后请执行一次 `mini-subsonic user add <原用户名> [-password <密码>]`（Docker 内加 `-docker`），原有 `user.db` 中的收藏、评分、歌单、书签与播放统计会自动无损接上。

### 命令行功能参考（Docker 与 Raw）

| 功能 | Docker 命令 | Raw 裸机命令 | 说明 |
|---|---|---|---|
| 启动服务 | 容器默认 `serve -docker` | `mini-subsonic serve -config /path/to/config.toml` | 启动 HTTP 服务、定时扫描与 PID/SIGHUP 监听 |
| 增量扫描 | `docker exec mini-subsonic mini-subsonic scan -docker` | `mini-subsonic scan -config /path/to/config.toml` | 执行一次增量扫描 |
| 全量重扫 | `docker exec mini-subsonic mini-subsonic scan -docker -full` | `mini-subsonic scan -config /path/to/config.toml -full` | 强制重新探测全部音频文件 |
| 热重载配置 | `docker exec mini-subsonic mini-subsonic reload -docker` | `mini-subsonic reload -config /path/to/config.toml` | 预校验配置并发送 `SIGHUP` 热更新低风险项 |
| 添加用户（无密） | `docker exec mini-subsonic mini-subsonic user add <name> -docker` | `mini-subsonic user add <name> -config /path/to/config.toml` | 立即生效，无需 reload/重启 |
| 添加用户（带密） | `docker exec mini-subsonic mini-subsonic user add <name> -password <pwd> -docker` | `mini-subsonic user add <name> -password <pwd> -config /path/to/config.toml` | 启用标准 Subsonic `t+s` / `p` 校验 |
| 查看用户列表 | `docker exec mini-subsonic mini-subsonic user list -docker` | `mini-subsonic user list -config /path/to/config.toml` | 列出所有用户及认证模式 |
| 修改/清空密码 | `docker exec mini-subsonic mini-subsonic user passwd <name> -password <pwd> -docker` | `mini-subsonic user passwd <name> -password <pwd> -config /path/to/config.toml` | 传空 `-password ""` 改为无密码 |
| 删除用户（留数据） | `docker exec mini-subsonic mini-subsonic user remove <name> -docker` | `mini-subsonic user remove <name> -config /path/to/config.toml` | 保留历史记录，重加同名账号可恢复 |
| 删除用户（清数据） | `docker exec mini-subsonic mini-subsonic user remove <name> -purge -docker` | `mini-subsonic user remove <name> -purge -config /path/to/config.toml` | 彻底删除该用户在 `user.db` 的全部数据 |

> `user` 命令同样支持 `-db /path/to/library.db` 直接定位同目录 `user.db`。

### `config.toml` 参数与热重载说明

> **Docker 部署**：`docker-compose.yml` 的 `environment` 通常只需设置 `TZ`（如 `Asia/Shanghai`）；`[storage]`、`server.listen` 与时区字段在 `-docker` 模式下会被严格忽略。

| 配置项 | 默认值 | 热重载 | Docker 忽略 | 说明 |
|---|---|---|---|---|
| `server.listen` | `0.0.0.0:34533` | 需重启 | 是 | HTTP 监听地址与端口。 |
| `logging.level` | `info` | **支持** | 否 | 日志级别：`debug` / `info` / `warn` / `error`。 |
| `storage.root` | `/srv/music` | 需重启 | 是 | 媒体库根目录（Docker 强制挂载 `/music:ro`）。 |
| `storage.read_only` | `true` | 需重启 | 是 | 媒体库只读声明。 |
| `storage.config_dir` | `~/mini-subsonic/config` | 需重启 | 是 | 配置目录（固定读取 `config.toml`）。 |
| `storage.data_dir` | `~/mini-subsonic/data` | 需重启 | 是 | 数据目录（固定存放 `library.db`、`user.db`）。 |
| `storage.cache_dir` | `~/mini-subsonic/cache` | 需重启 | 是 | 缓存目录（固定存放 `covers/`、`transcode/`、`lyrics/`）。 |
| `storage.log_dir` | `~/mini-subsonic/logs` | 需重启 | 是 | 按天滚动日志目录。 |
| `media.scan_interval` | `6h` | 需重启 | 否 | 后台自动扫描间隔（`0` 关闭）。 |
| `media.embedded_cue_formats` | `tak,flac,wv` | 需重启 | 否 | 启用内嵌 `CUESHEET` 的格式（支持 `tak`/`flac`/`wv`/`ape`/`tta`，`""` 禁用）。 |
| `media.read_external_cue` | `false` | 需重启 | 否 | 是否允许为无内嵌 CUE 的无损文件按需匹配外部 `.cue`（含无标签无损及达到 `lossless_cue_min_minutes` 阈值的已标签长无损）。 |
| `media.lossy_cue_min_minutes` | `30` | 需重启 | 否 | 超长有损 Mix 自动匹配多曲目 `.cue` 拆轨阈值（分钟，`0` 关闭）。 |
| `media.lossless_cue_min_minutes` | `12` | 需重启 | 否 | 已带标签无损整轨自动匹配外置 `.cue` 的时长阈值（分钟，`0` 关闭；优先 `<filename>.cue` → `<stem>.cue`，目标先 `<filename>` 后 `<stem>.wav`）。 |
| `lyrics.online_enabled` | `false` | **支持** | 否 | 是否开启在线歌词检索（本地标签/外置 `.lrc`/缓存均缺失时触发）。 |
| `lyrics.provider` | `lrclib` | **支持** | 否 | 在线歌词源：`lrclib`（默认）或 `lyrica`。 |
| `lyrics.lrclib_base_url` | `https://lrclib.net` | **支持** | 否 | 自定义 LRCLIB 服务地址。 |
| `lyrics.lyrica_base_url` | `""` | **支持** | 否 | 选择 `lyrica` 时必填，否则自动禁用在线歌词。 |
| `transcode.mode` | `lossless` | **支持** | 否 | 转码策略：`lossless` / `all` / `none`。 |
| `transcode.format` | `opus` | **支持** | 否 | 默认有损转码目标格式：`opus` 或 `mp3`。 |
| `transcode.bitrate` | `128` | **支持** | 否 | 默认有损转码目标码率（kbps）。 |
| `transcode.whitelist` | `""` | **支持** | 否 | 直出白名单（逗号分隔 IP/CIDR，自动去除空白）。 |
| `transcode.override` | `false` | **支持** | 否 | 仅 `/rest/stream`：非白名单策略命中时与客户端参数取下界。 |
| `transcode.lossy_min_bitrate` | `256` | **支持** | 否 | 允许有损二次转码的源码率阈值（kbps，`0` 关闭；`.mpc` 兼容模式豁免）。 |
| `transcode.mpc_format` | `opus` | **支持** | 否 | `.mpc` 兼容转码格式：`opus` / `mp3` / `mpc`（直出）。 |
| `transcode.mpc_bitrate` | `192` | **支持** | 否 | `.mpc` 兼容转码码率（kbps）。 |
| `transcode.cache_max_mb` | `1024` | **支持** | 否 | 转码缓存上限（MB，自动 LRU 淘汰，`0` 关闭）。 |

#### 转码参数优先级说明

- **`override`（仅 `/rest/stream`，不影响 `/rest/download`）**：
  - `false`（默认）：客户端显式传 `format` / `maxBitRate` 时以客户端为准（仍受 `lossy_min_bitrate` 与有损 `format=flac` 拦截保护）。
  - `true`：非白名单命中策略时取**服务端策略与客户端参数下界**（双方均为有损时码率取较小值，格式优先尊重客户端请求以兼容 iOS 等客户端）。
- **`.mpc` 的 `mpc_format` / `mpc_bitrate` 与全局 `format` / `bitrate` 分工**：

| 场景 | 生效格式 | 生效码率 |
|---|---|---|
| `mpc_format=mpc` + 白名单 / `lossless` / `none` | 直出 `.mpc` | 原码率 |
| `mpc_format=opus/mp3` + 白名单 / `lossless` / `none` | `mpc_format` | **`mpc_bitrate`**（默认 `192k`） |
| 非白名单 + `mode=all` | `format` | **`bitrate`**（默认 `128k`） |

- **有损源误请求 `format=flac` 拦截提醒**：
  - 即使配置 `transcode.mode=none`，若客户端对有损源文件请求 `format=flac`，服务端也会拦截并改按 **`transcode.format` + `transcode.bitrate`**（或 `.mpc` 兼容模式下对应的 `mpc_format` + `mpc_bitrate`）推流，避免 3～4 倍流量与缓存膨胀（随后仍受 `lossy_min_bitrate` 保护）。

---

<a id="english"></a>

## English

A lightweight personal **Subsonic / OpenSubsonic** compatible music backend built with **Go + SQLite (WAL) + FFmpeg**, designed for NAS, WSL, and home servers.

### Features & Highlights

- **Subsonic / OpenSubsonic Compatibility**: Works with `Supersonic`, `Feishin`, `Subsonic Player`, `Symfonium`, `Amperfy`, etc. (XML / JSON / JSONP; see [Implemented API Endpoints](#已实现接口列表)).
- **Read-Only & Non-Destructive**: Mount media as `:ro`; all CUE splitting, charset recovery, artwork/lyrics caching, and download tagging run in memory, cache dirs, and temp files without touching source media.
- **Multi-Format & CUE Support**: `.mp3`, `.m4a` (AAC/ALAC), `.aac`, `.opus`, `.flac`, `.tak` (2.x), `.wv`, `.ape`, `.tta`, `.mpc` (Musepack); embedded/external CUE, long lossy mix splitting, `.nomedia` exclusion, and ID3v1 + ID3v2 Latin-1 CJK mojibake recovery.
- **Smart Transcoding & Seekable Cache**: `lossless` / `all` / `none` (`opus` / `mp3`), IP/CIDR whitelist, smooth network switching, lower-bound `override`, `lossy_min_bitrate`, `.mpc` compat modes (`opus` / `mp3` / `mpc`), lossy-to-FLAC interception, file-backed `Range 206` cache with LRU eviction, and debounced CUE next-track prefetch.
- **Separate `user.db`, Multi-User CLI & Zero-User Mode**: User accounts and history live in `user.db` (per-username isolation, `0600` perms, live WAL updates without reload/restart). Supports zero-user startup in scan-only mode until a user is added.
- **Unified `config.toml`, Strict Docker Isolation & Hot Reload**: Share one `config.toml` between Docker and bare-metal; `-docker` strictly ignores `[storage]`, `server.listen`, and timezone fields and fails fast if `/music` is not mounted.

### Fixed Directory Layout

| Directory | Fixed Contents |
|---|---|
| `<config_dir>` (Docker: `/config`) | `config.toml` |
| `<data_dir>` (Docker: `/data`) | `library.db`, `user.db`, `mini-subsonic.pid` |
| `<cache_dir>` (Docker: `/cache`) | `covers/`, `transcode/`, `lyrics/` |
| `<log_dir>` (Docker: `/logs`) | `mini-subsonic-YYYY-MM-DD.log` |
| `root` (Docker: `/music:ro`) | Read-only media root (Docker refuses to start if `/music` is missing) |

### Quick Start

#### Docker (Recommended)

```bash
cp config/config.example.toml config/config.toml
# Edit host music mount path in docker-compose.yml, then start:
docker compose up -d --build
docker exec mini-subsonic mini-subsonic user add alice -docker
docker exec mini-subsonic mini-subsonic user add bob -password "secret" -docker
```

#### Bare-Metal (Raw)

```bash
go build -o mini-subsonic ./cmd/mini-subsonic
./mini-subsonic serve -config /path/to/config.toml
```

> **Upgrading from `0.9.x` to `0.10.0`**: `[auth]` has been removed from `config.toml`. Run `mini-subsonic user add <existing_username> [-password <pwd>]` once (add `-docker` in Docker) and all existing `user.db` history reconnects automatically.

### CLI Reference (Docker & Raw)

| Action | Docker Command | Raw Command | Notes |
|---|---|---|---|
| Serve | default `serve -docker` | `mini-subsonic serve -config /path/to/config.toml` | Starts HTTP server, periodic scan, PID/SIGHUP listener |
| Incremental scan | `docker exec mini-subsonic mini-subsonic scan -docker` | `mini-subsonic scan -config /path/to/config.toml` | Runs one incremental scan |
| Full rescan | `docker exec mini-subsonic mini-subsonic scan -docker -full` | `mini-subsonic scan -config /path/to/config.toml -full` | Forces full re-probe |
| Hot reload | `docker exec mini-subsonic mini-subsonic reload -docker` | `mini-subsonic reload -config /path/to/config.toml` | Validates config & sends `SIGHUP` for low-risk keys |
| Add user (passwordless) | `docker exec mini-subsonic mini-subsonic user add <name> -docker` | `mini-subsonic user add <name> -config /path/to/config.toml` | Immediate effect via WAL |
| Add user (password) | `docker exec mini-subsonic mini-subsonic user add <name> -password <pwd> -docker` | `mini-subsonic user add <name> -password <pwd> -config /path/to/config.toml` | Enforces Subsonic `t+s` / `p` auth |
| List users | `docker exec mini-subsonic mini-subsonic user list -docker` | `mini-subsonic user list -config /path/to/config.toml` | Shows username & auth mode |
| Set/clear password | `docker exec mini-subsonic mini-subsonic user passwd <name> -password <pwd> -docker` | `mini-subsonic user passwd <name> -password <pwd> -config /path/to/config.toml` | Empty `-password ""` switches to passwordless |
| Remove user (keep data) | `docker exec mini-subsonic mini-subsonic user remove <name> -docker` | `mini-subsonic user remove <name> -config /path/to/config.toml` | Re-add same name to restore history |
| Remove user (purge) | `docker exec mini-subsonic mini-subsonic user remove <name> -purge -docker` | `mini-subsonic user remove <name> -purge -config /path/to/config.toml` | Deletes all user data in `user.db` |

### `config.toml` Reference

> **Docker**: `docker-compose.yml` only needs `TZ` under `environment`; `[storage]`, `server.listen`, and timezone fields in `config.toml` are ignored in `-docker` mode.

| Key | Default | Reloadable | Docker Ignored | Description |
|---|---|---|---|---|
| `server.listen` | `0.0.0.0:34533` | Restart | Yes | HTTP listen address and port. |
| `logging.level` | `info` | **Yes** | No | `debug` / `info` / `warn` / `error`. |
| `storage.root` | `/srv/music` | Restart | Yes | Media library root (`/music:ro` in Docker). |
| `storage.read_only` | `true` | Restart | Yes | Read-only media declaration. |
| `storage.config_dir` | `~/mini-subsonic/config` | Restart | Yes | Directory containing `config.toml`. |
| `storage.data_dir` | `~/mini-subsonic/data` | Restart | Yes | Directory storing `library.db` and `user.db`. |
| `storage.cache_dir` | `~/mini-subsonic/cache` | Restart | Yes | Directory storing `covers/`, `transcode/`, `lyrics/`. |
| `storage.log_dir` | `~/mini-subsonic/logs` | Restart | Yes | Daily rotating log directory. |
| `media.scan_interval` | `6h` | Restart | No | Periodic scan interval (`0` disables). |
| `media.embedded_cue_formats` | `tak,flac,wv` | Restart | No | Embedded `CUESHEET` formats (`tak`/`flac`/`wv`/`ape`/`tta`; `""` disables). |
| `media.read_external_cue` | `false` | Restart | No | Enable external `.cue` matching for lossless files without embedded CUE (untagged lossless and tagged lossless images meeting `lossless_cue_min_minutes`). |
| `media.lossy_cue_min_minutes` | `30` | Restart | No | Duration threshold (min) for long lossy mix splitting (`0` disables). |
| `media.lossless_cue_min_minutes` | `12` | Restart | No | Duration threshold (min) for matching external `.cue` on tagged lossless images (`0` disables; `<filename>.cue` → `<stem>.cue`, target `<filename>` → `<stem>.wav`). |
| `lyrics.online_enabled` | `false` | **Yes** | No | Enable online lyrics lookup on local miss. |
| `lyrics.provider` | `lrclib` | **Yes** | No | `lrclib` (default) or `lyrica`. |
| `lyrics.lrclib_base_url` | `https://lrclib.net` | **Yes** | No | Optional custom LRCLIB base URL. |
| `lyrics.lyrica_base_url` | `""` | **Yes** | No | Required when provider is `lyrica`. |
| `transcode.mode` | `lossless` | **Yes** | No | `lossless` / `all` / `none`. |
| `transcode.format` | `opus` | **Yes** | No | Target lossy format: `opus` or `mp3`. |
| `transcode.bitrate` | `128` | **Yes** | No | Default target bitrate (kbps). |
| `transcode.whitelist` | `""` | **Yes** | No | Direct-play IPs/CIDRs (comma-separated, whitespace trimmed). |
| `transcode.override` | `false` | **Yes** | No | `/rest/stream` only: lower bound of server policy & client params. |
| `transcode.lossy_min_bitrate` | `256` | **Yes** | No | Min source bitrate (kbps) for lossy re-encoding (`0` disables; `.mpc` compat exempt). |
| `transcode.mpc_format` | `opus` | **Yes** | No | `.mpc` compat format: `opus` / `mp3` / `mpc` (direct). |
| `transcode.mpc_bitrate` | `192` | **Yes** | No | `.mpc` compat target bitrate (kbps). |
| `transcode.cache_max_mb` | `1024` | **Yes** | No | Max transcode cache size in MB with LRU eviction (`0` disables). |

#### Transcode Rule Precedence

- **`override` (`/rest/stream` only; `/rest/download` is unaffected)**: `false` trusts explicit client `format`/`maxBitRate` (while keeping `lossy_min_bitrate` and lossy-to-FLAC interception); `true` enforces the lower bound on non-whitelisted policy matches (keeping the client's lossy format when both sides request lossy).
- **`.mpc` (`mpc_format`/`mpc_bitrate`) vs global (`format`/`bitrate`)**: `mpc_format=mpc` streams raw `.mpc` on LAN/`lossless`/`none`; `mpc_format=opus|mp3` uses `mpc_format` + `mpc_bitrate` on LAN/`lossless`/`none`, and global `format` + `bitrate` on non-whitelisted `mode=all`.
- **Lossy-to-FLAC interception note**: Even when `transcode.mode=none`, requesting `format=flac` on a lossy source is intercepted and redirected to `transcode.format` + `transcode.bitrate` (or `mpc_format` + `mpc_bitrate` for `.mpc` compat) to prevent 3–4x bloat (still respecting `lossy_min_bitrate`).

---

<a id="已实现接口列表"></a>

## 已实现接口列表 / Implemented API Endpoints

所有接口均同时注册在 `/rest/<name>` 与 `/rest/<name>.view`（支持 XML、JSON、JSONP）。

| 分类 / Category | 接口 / Endpoint | 实现版本 / Since | 说明 / Description |
|---|---|---|---|
| **系统与认证 / System** | `ping` | `v0.1` | 连通性检测 / Connectivity check |
| | `getLicense` | `v0.1` | 许可证状态 / License status |
| | `getOpenSubsonicExtensions` | `v0.1` | OpenSubsonic 扩展声明（`songLyrics`） / OpenSubsonic extensions |
| | `getUser` | `v0.2` | 当前用户信息与权限 / Current user info & roles |
| **浏览与查询 / Browsing** | `getMusicFolders` | `v0.1` | 媒体库根目录列表 / Music folder list |
| | `getIndexes` | `v0.1` | 按字母分组的目录索引 / Alphabetical directory index |
| | `getArtists` | `v0.1` | 艺术家列表（ID3） / Artist index (ID3) |
| | `getArtist` | `v0.1` | 艺术家详情与专辑列表 / Artist details & albums |
| | `getAlbum` | `v0.1` | 专辑详情与曲目列表 / Album details & tracks |
| | `getAlbumList` | `v0.2` (`v0.8` 统计) | 专辑列表（支持 `starred`/`frequent`/`recent`/`highest`） / Album list |
| | `getAlbumList2` | `v0.1` (`v0.8` 统计) | 专辑列表（ID3，支持 `starred`/`frequent`/`recent`/`highest`） / Album list (ID3) |
| | `getMusicDirectory` | `v0.2` | 目录内容浏览 / Browse music directory |
| | `getSong` | `v0.1` | 单曲元数据详情 / Track metadata |
| | `getGenres` | `v0.2` | 流派统计列表 / Genre list with counts |
| | `getSongsByGenre` | `v0.2` | 按流派筛选曲目 / Tracks filtered by genre |
| | `getRandomSongs` | `v0.2` | 随机曲目列表 / Random tracks |
| | `search3` | `v0.1` | 艺术家/专辑/曲目综合搜索 / Search artists, albums, and songs |
| | `getArtistInfo2` / `getAlbumInfo2` | `v0.2` | 艺术家/专辑扩展信息占位兼容 / Extended artist/album info |
| | `getTopSongs` | `v0.2` (`v0.8` 实装) | 按用户播放次数返回艺术家热门曲目 / Artist top songs by play count |
| | `getSimilarSongs` / `getSimilarSongs2` | `v0.9.2` 实装 | 本地多信号相似曲目与歌手电台推荐 / Local multi-signal similar songs & artist radio |
| **播放与媒体 / Streaming** | `stream` | `v0.1` (`v0.9.3` 增强) | 音频流播放、Range 206、CUE 切片/尾段预取、下界覆盖与有损 `flac` 拦截 / Audio streaming & seekable cache |
| | `download` | `v0.8` (`v0.9` 在线歌词) | 歌曲下载（单轨直出，CUE 切 FLAC/流复制，自动写入 `LYRICS` 标签） / Download track with `LYRICS` |
| | `getCoverArt` | `v0.1` (`v0.7` 指纹) | 专辑/曲目封面提取与指纹缓存 / Cover art extraction & fingerprint cache |
| | `scrobble` | `v0.2` (`v0.8` 统计) | 播放记录上报与统计 / Playback scrobble & stats |
| | `getNowPlaying` | `v0.2` | 当前正在播放占位兼容 / Now playing compatibility |
| **歌词 / Lyrics** | `getLyrics` | `v0.6` (`0.10.0` 修复) | 传统歌词接口（本地 + `LRCLIB` / `Lyrica` 缓存） / Legacy lyrics endpoint |
| | `getLyricsBySongId` | `v0.6` (`0.10.0` 修复) | OpenSubsonic `songLyrics` v1 同步/非同步歌词 / Structured synced & unsynced lyrics |
| **书签与队列 / Bookmarks & Queue** | `getPlayQueue` / `savePlayQueue` | `v0.5` (`v0.8` 持久化) | 跨设备播放队列持久化 / Persistent cross-device play queue |
| | `getBookmarks` | `v0.2` (`v0.7` 持久化) | 获取断点续播书签 / List playback bookmarks |
| | `createBookmark` / `deleteBookmark` | `v0.7` | 创建与删除持久化书签 / Create & delete persistent bookmarks |
| **歌单与收藏 / Lists** | `getPlaylists` / `getPlaylist` | `v0.2` (`v0.8` 实装) | 获取歌单列表与歌单曲目详情 / List playlists & playlist details |
| | `createPlaylist` / `updatePlaylist` / `deletePlaylist` | `v0.8` | 创建、更新与删除歌单 / Create, update & delete playlists |
| | `star` / `unstar` / `setRating` | `v0.8` | 收藏、取消收藏与 0~5 星评分 / Star, unstar & rate items |
| | `getStarred` / `getStarred2` | `v0.2` (`v0.8` 实装) | 返回当前用户收藏的艺术家、专辑与曲目 / Return user's starred items |
| | `getInternetRadioStations` | `v0.2` | 网络电台占位兼容 / Internet radio compatibility |
| **媒体库扫描 / Scanning** | `startScan` | `v0.1` | 客户端触发后台增量/全量扫描 / Trigger background library scan |
| | `getScanStatus` | `v0.1` | 查询扫描状态与曲目计数 / Query scan progress & count |

---

## 许可证 / License

本项目采用 **MIT + NO CLAUDE License (MITNC-1.0)**（SPDX: `LicenseRef-MITNC-1.0`）发布，详见 [LICENSE](LICENSE)。该协议为源码可用（source-available）的 MIT 衍生协议，排除 Anthropic, PBC 及其关联方使用。

This project is licensed under the **MIT + NO CLAUDE License (MITNC-1.0)** (`LicenseRef-MITNC-1.0`); see [LICENSE](LICENSE) for full terms. It is a source-available MIT-derived license that excludes Anthropic, PBC and its affiliates.
