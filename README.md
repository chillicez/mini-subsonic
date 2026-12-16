# mini-subsonic

[中文](#中文说明) | [English](#english)

---

<a id="中文说明"></a>

## 中文说明

轻量级个人 **Subsonic / OpenSubsonic** 兼容音乐后端服务，基于 **Go + SQLite (WAL) + FFmpeg** 构建，专为 NAS / WSL / 家庭服务器设计。

### 核心功能与特色

- **标准 Subsonic / OpenSubsonic 协议兼容**
  - 兼容 `Supersonic`、`Feishin`、`Subsonic Player`、`Symfonium`、`Amperfy` 等桌面与移动端客户端，默认 XML 并支持 `f=json` / `f=jsonp`，同时挂载 `/rest/<name>` 与 `/rest/<name>.view`。
  - 实现 `ping`、`getLicense`、`getOpenSubsonicExtensions`、`getMusicFolders`、`getIndexes`、`getArtists`、`getArtist`、`getAlbum`、`getAlbumList` / `getAlbumList2`、`getMusicDirectory`、`getGenres`、`getSongsByGenre`、`getRandomSongs`、`getSong`、`search3`、`getCoverArt`、`stream`、`startScan`、`getScanStatus`、`getUser`、`getPlaylists`、`getStarred` / `getStarred2`、`getPlayQueue` / `savePlayQueue`、`getLyrics` / `getLyricsBySongId`、`scrobble` 等接口。
  - **歌词支持（内嵌 + 外部 `.lrc`）**：支持普通单曲内嵌 `LYRICS` 标签、内嵌 CUE 整轨的分轨歌词标签（`*track%02d*lyrics*`，如 `Cue_track01_lyrics`）以及同目录 `<title>.lrc` 外部歌词（自动识别 UTF-8 / UTF-16 / Shift-JIS / GB18030）；自动换算 LRC `[offset:±ms]` 为标准时间轴，同时兼容传统 `getLyrics` 与 OpenSubsonic `songLyrics`（同步/非同步结构化歌词）。
  - 支持标准 Subsonic Token (`t+s`) / 明文密码校验，以及 LAN/VPN 免密模式（仅校验用户名 `u`）。
- **多格式音频与 CUE 整轨拆轨**
  - 支持 `.mp3`、`.m4a`（AAC / ALAC）、`.aac`、`.opus`、`.flac`、`.tak`（仅 TAK 2.x；TAK 1.x 旧编码因 FFmpeg 不支持解码，扫描时自动跳过并记 `WARN` 日志）、`.wv`（WavPack）、`.ape`、`.tta`。
  - **内嵌 CUE（`CUESHEET`）**：通过 `MINI_SUBSONIC_EMBEDDED_CUE_FORMATS` 按需配置（默认 `tak,flac,wv`），按 `INDEX 01`（75fps）精确切分起止时间，跳过 `INDEX 00` pregap 避免串轨。
  - **外部 CUE 按需回退**：默认关闭（`MINI_SUBSONIC_READ_EXTERNAL_CUE=false`），绝不主动扫描 `.cue`；开启后仅在无损文件既无内嵌 CUE 又无标签时，按 `<去扩展名>.cue` → `<含扩展名>.cue` 顺序匹配并校验 `FILE` 一致性。
  - **超长有损 Mix 自动拆轨**：通过 `MINI_SUBSONIC_LOSSY_CUE_MIN_MINUTES`（默认 `30` 分钟）自动识别超长 MP3/有损 Mix 伴随的多曲目 CUE 并拆轨入库。
  - **自动编码识别转码**：外部 CUE 原生支持 UTF-8 / UTF-16（含无 BOM），若检测为乱码则自动识别 **Shift-JIS** / **GB18030（兼容 GB2312/GBK）** 并内存转码入库，绝不修改原始文件。
  - **防脏数据入库**：严格忽略 `.log`、`.m3u`、`.txt`、`.mht`；无标签且无可用 CUE 的无损整轨、缺失 `title` 的有损文件以及 TAK 1.x 文件均自动跳过。
- **智能转码与本地网络白名单**
  - 支持 `lossless`（仅无损转码）、`all`（全部转码）、`none`（不转码）三种策略，首选 `opus`（`audio/ogg`），未知格式自动回退 `mp3`（`audio/mpeg`）。
  - **不转码白名单（`MINI_SUBSONIC_TRANSCODE_WHITELIST`）**：支持逗号分隔 IP 与 CIDR 网段，命中白名单的本地客户端直出原文件（`Range 206`），无损 CUE/TAK 按无损 `flac` 切片。
  - 客户端断开或切歌时通过 `exec.CommandContext` 立即回收 `ffmpeg` 子进程。
- **高性能扫描与持久化**
  - 空库自动全量扫描，非空库自动增量扫描（并发 `ffprobe` 工作池 + 按目录短事务提交 + 无变更零写入跳过）。
  - 优先匹配目录内 `cover.*` / `folder.*`（大小写不敏感），否则提取内嵌 `attached_pic`，按源文件指纹缓存并带 `singleflight` 并发去重。

### Docker 部署与配置参数说明

```bash
docker compose up -d --build
docker compose exec mini-subsonic mini-subsonic scan
```

| 环境变量 | 容器默认值 | 详细说明 |
|---|---|---|
| `TZ` | `Asia/Shanghai` | 容器时区，影响日志时间戳与按天滚动日志的文件名日期。 |
| `MINI_SUBSONIC_LISTEN` | `0.0.0.0:34533` | HTTP 服务监听地址与端口。 |
| `MINI_SUBSONIC_MEDIA_ROOT` | `/music` | 媒体库根目录（容器内建议以 `:ro` 只读挂载）。 |
| `MINI_SUBSONIC_SCAN_INTERVAL` | `6h` | 后台自动周期扫描间隔（Go duration 格式，如 `30m`、`6h`、`24h`）；设为 `0` 关闭定时扫描（仍可通过客户端 `startScan` 或 CLI 触发）。 |
| `MINI_SUBSONIC_EMBEDDED_CUE_FORMATS` | `tak,flac,wv` | 允许解析内嵌 `CUESHEET` 的无损格式（逗号分隔，无点号；设为空字符串 `""` 禁用）。FFmpeg 兼容性较好的格式：`tak`（TAK 2.x）、`flac`、`wv`（WavPack）、`ape`、`tta`。 |
| `MINI_SUBSONIC_READ_EXTERNAL_CUE` | `false` | 外部 CUE 回退开关。设为 `true` 时，仅对**既无内嵌 CUE 又无核心标签**的无损文件按 `<去扩展名>.cue` → `<含扩展名>.cue` 顺序匹配单 `FILE` 外部 CUE；从不主动扫描 `.cue` 文件。 |
| `MINI_SUBSONIC_LOSSY_CUE_MIN_MINUTES` | `30` | 超长有损 Mix 拆轨阈值（分钟）。时长严格大于该值的有损文件（如整轨 DJ Mix）会自动查找同目录匹配的单 `FILE` 多曲目 `.cue` 并拆轨入库；设为 `0` 关闭。 |
| `MINI_SUBSONIC_DB_PATH` | `/data/library.db` | SQLite 数据库文件路径（启用 WAL 模式，建议放在本地高速存储或持久化卷）。 |
| `MINI_SUBSONIC_COVER_CACHE_DIR` | `/cache/covers` | 封面缓存目录（存放外部封面副本、内嵌封面提取图及缩放缩略图）。 |
| `MINI_SUBSONIC_TRANSCODE_CACHE_DIR` | `/cache/transcode` | 转码缓存目录预留路径。 |
| `MINI_SUBSONIC_LOG_DIR` | `/logs` | 持久化日志目录（同时输出到 `stdout` 与按天滚动的 `mini-subsonic-YYYY-MM-DD.log`）。 |
| `MINI_SUBSONIC_LOG_LEVEL` | `info` | 日志输出级别：`debug`（含每条 HTTP 请求）、`info`（扫描、登录、播放）、`warn`（跳过文件、TAK 1.x、未实现接口）、`error`（播放/转码/CUE 错误）。 |
| `MINI_SUBSONIC_USERNAME` | `admin` | Subsonic 认证用户名。 |
| `MINI_SUBSONIC_PASSWORD` | `""` | Subsonic 认证密码。留空为 LAN/VPN 免密模式（仅校验 `u` 非空）；设置非空密码后启用标准 Subsonic `t+s` MD5 令牌及 `p` / `enc:` 校验。 |
| `MINI_SUBSONIC_TRANSCODE_MODE` | `lossless` | 默认转码策略：`lossless`（仅无损格式转码）、`all`（所有格式转码）、`none`（不转码；注：整轨 CUE/TAK 仍会按需切片解码）。 |
| `MINI_SUBSONIC_TRANSCODE_FORMAT` | `opus` | 命中转码策略时的首选目标格式：`opus`（`audio/ogg`）或 `mp3`（`audio/mpeg`）；其他未知值自动回退为 `mp3`。 |
| `MINI_SUBSONIC_TRANSCODE_BITRATE` | `128` | 默认转码目标码率（kbps，正整数，如 `128`、`160`、`192`、`320`）。 |
| `MINI_SUBSONIC_TRANSCODE_WHITELIST` | `""` | 不转码白名单（逗号分隔的单个 IP 或 CIDR 网段，如 `127.0.0.1, 192.168.1.0/24`）。命中白名单的客户端普通格式直接原文件直出，无损 CUE/TAK 按无损 `flac` 切片。 |

---

<a id="english"></a>

## English

A lightweight personal **Subsonic / OpenSubsonic** compatible music backend built with **Go + SQLite (WAL) + FFmpeg**, designed for NAS, WSL, and home servers.

### Features & Highlights

- **Subsonic / OpenSubsonic API Compatibility**
  - Works with `Supersonic`, `Feishin`, `Subsonic Player`, `Symfonium`, `Amperfy`, etc. Supports XML (default) and `f=json` / `f=jsonp` on both `/rest/<name>` and `/rest/<name>.view`.
  - Implements `ping`, `getLicense`, `getOpenSubsonicExtensions`, `getMusicFolders`, `getIndexes`, `getArtists`, `getArtist`, `getAlbum`, `getAlbumList` / `getAlbumList2`, `getMusicDirectory`, `getGenres`, `getSongsByGenre`, `getRandomSongs`, `getSong`, `search3`, `getCoverArt`, `stream`, `startScan`, `getScanStatus`, `getUser`, `getPlaylists`, `getStarred` / `getStarred2`, `getPlayQueue` / `savePlayQueue`, `getLyrics` / `getLyricsBySongId`, and `scrobble`.
  - **Lyrics Support (Embedded + External `.lrc`)**: Reads embedded `LYRICS` tags for normal tracks, per-track embedded CUE lyrics tags (`*track%02d*lyrics*`, e.g. `Cue_track01_lyrics`) for CUE-split tracks, and fallback `<title>.lrc` files (with UTF-8 / UTF-16 / Shift-JIS / GB18030 auto-detection). Automatically normalizes LRC `[offset:±ms]` timestamps and supports both `getLyrics` and OpenSubsonic `songLyrics` (`getLyricsBySongId`).
- **Multi-Format Audio & CUE Splitting**
  - Supports `.mp3`, `.m4a` (AAC / ALAC), `.aac`, `.opus`, `.flac`, `.tak` (TAK 2.x only; legacy TAK 1.x files are skipped with a `WARN` log because FFmpeg cannot decode them), `.wv` (WavPack), `.ape`, and `.tta`.
  - **Embedded `CUESHEET`**: Configurable via `MINI_SUBSONIC_EMBEDDED_CUE_FORMATS` (default `tak,flac,wv`), splitting tracks by `INDEX 01` (75fps) while skipping `INDEX 00` pregaps.
  - **On-Demand External CUE Fallback**: Disabled by default (`MINI_SUBSONIC_READ_EXTERNAL_CUE=false`); never scans `.cue` files proactively. When enabled, only untagged lossless files without embedded CUE look up `<stem>.cue` then `<filename>.cue` and verify `FILE` matches.
  - **Long Lossy Mix Splitting**: Lossy files longer than `MINI_SUBSONIC_LOSSY_CUE_MIN_MINUTES` (default `30` min) automatically check for a matching multi-track `.cue`.
  - **CUE Auto-Encoding Detection**: Supports UTF-8 / UTF-16 (with or without BOM) and auto-transcodes **Shift-JIS** / **GB18030 (GB2312/GBK)** in memory without modifying source files.
  - **Clean Library Guard**: Ignores `.log`, `.m3u`, `.txt`, `.mht`; skips TAK 1.x files, untagged lossless files without CUE, and lossy files missing a `title` tag.
- **Smart Transcoding & Local Network Whitelist**
  - Modes: `lossless`, `all`, `none`; preferred format `opus` (`audio/ogg`) with `mp3` (`audio/mpeg`) fallback.
  - **IP/CIDR Whitelist (`MINI_SUBSONIC_TRANSCODE_WHITELIST`)**: Whitelisted local clients receive direct play (`Range 206`) for normal tracks and lossless `flac` slices for lossless CUE/TAK.
  - `exec.CommandContext` terminates `ffmpeg` immediately on client disconnect or track skip.
- **Fast Incremental Scanner & Cover Cache**
  - Empty DB triggers full scan; non-empty DB runs incremental scan (bounded `ffprobe` worker pool, per-directory short SQLite transactions, zero-write skip for unchanged directories).
  - External `cover.*` / `folder.*` (case-insensitive) or embedded `attached_pic` cached with source-fingerprint keys and `singleflight` deduplication.

### Quick Start (Docker) & Configuration Reference

```bash
docker compose up -d --build
docker compose exec mini-subsonic mini-subsonic scan
```

| Environment Variable | Container Default | Description |
|---|---|---|
| `TZ` | `Asia/Shanghai` | Container timezone for log timestamps and daily log file rotation. |
| `MINI_SUBSONIC_LISTEN` | `0.0.0.0:34533` | HTTP server listen address and port. |
| `MINI_SUBSONIC_MEDIA_ROOT` | `/music` | Root directory of the media library (recommended `:ro` read-only mount). |
| `MINI_SUBSONIC_SCAN_INTERVAL` | `6h` | Periodic background scan interval (Go duration, e.g. `30m`, `6h`, `24h`). Set to `0` to disable periodic scans (`startScan` and CLI scans still work). |
| `MINI_SUBSONIC_EMBEDDED_CUE_FORMATS` | `tak,flac,wv` | Comma-separated lossless formats (without dots) to inspect for embedded `CUESHEET` (`""` disables). FFmpeg-compatible formats: `tak` (TAK 2.x), `flac`, `wv` (WavPack), `ape`, `tta`. |
| `MINI_SUBSONIC_READ_EXTERNAL_CUE` | `false` | External CUE fallback switch. When `true`, only untagged lossless files without embedded CUE look up `<stem>.cue` then `<filename>.cue` and verify `FILE` matches; `.cue` files are never scanned proactively. |
| `MINI_SUBSONIC_LOSSY_CUE_MIN_MINUTES` | `30` | Minimum duration (minutes) for splitting long lossy mixes (e.g. DJ sets) via a matching single-`FILE` multi-track `.cue`. Set to `0` to disable. |
| `MINI_SUBSONIC_DB_PATH` | `/data/library.db` | SQLite database file path (WAL mode; store on local/persistent storage). |
| `MINI_SUBSONIC_COVER_CACHE_DIR` | `/cache/covers` | Directory for cached external covers, extracted embedded artwork, and resized thumbnails. |
| `MINI_SUBSONIC_TRANSCODE_CACHE_DIR` | `/cache/transcode` | Reserved directory for transcode cache. |
| `MINI_SUBSONIC_LOG_DIR` | `/logs` | Persistent log directory (writes daily `mini-subsonic-YYYY-MM-DD.log` alongside `stdout`). |
| `MINI_SUBSONIC_LOG_LEVEL` | `info` | Log level: `debug` (includes HTTP requests), `info` (scans, logins, playback), `warn` (skipped files, TAK 1.x, unhandled endpoints), `error` (playback/transcode/CUE errors). |
| `MINI_SUBSONIC_USERNAME` | `admin` | Subsonic authentication username. |
| `MINI_SUBSONIC_PASSWORD` | `""` | Subsonic password. Empty = LAN/VPN open mode (requires non-empty `u` only); non-empty = standard Subsonic `t+s` MD5 token and `p` / `enc:` verification. |
| `MINI_SUBSONIC_TRANSCODE_MODE` | `lossless` | Transcoding policy: `lossless` (lossless sources only), `all` (all tracks), `none` (direct stream; CUE/TAK tracks still slice/decode as needed). |
| `MINI_SUBSONIC_TRANSCODE_FORMAT` | `opus` | Preferred target format when transcoding applies: `opus` (`audio/ogg`) or `mp3` (`audio/mpeg`); unknown values fall back to `mp3`. |
| `MINI_SUBSONIC_TRANSCODE_BITRATE` | `128` | Default target transcode bitrate in kbps (positive integer, e.g. `128`, `160`, `192`, `320`). |
| `MINI_SUBSONIC_TRANSCODE_WHITELIST` | `""` | Comma-separated IPs or CIDR ranges (e.g. `127.0.0.1, 192.168.1.0/24`) treated as local network: direct play for normal files and lossless `flac` slices for lossless CUE/TAK. |
