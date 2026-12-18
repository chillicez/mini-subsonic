# mini-subsonic

[中文](#中文说明) | [English](#english)

---

<a id="中文说明"></a>

## 中文说明

轻量级个人 **Subsonic / OpenSubsonic** 兼容音乐后端服务，基于 **Go + SQLite (WAL) + FFmpeg** 构建，专为 NAS / WSL / 家庭服务器设计。

### 核心功能与特色

- **标准 Subsonic / OpenSubsonic 协议兼容**
  - 兼容 `Supersonic`、`Feishin`、`Subsonic Player`、`Symfonium`、`Amperfy` 等桌面与移动端客户端，支持 XML / JSON / JSONP 与 `/rest/<name>(.view)` 路由（完整接口列表见文末[已实现接口列表](#已实现接口列表)）。
  - 支持标准 Subsonic Token (`t+s`) / 密码认证，以及 LAN/VPN 免密模式。
- **只读挂载与零破坏设计**
  - 完全支持媒体库以 `:ro` 只读方式挂载，支持将多个宿主机目录挂载为 `/music` 下的不同子目录。
  - CUE 整轨拆轨、字符集自动识别转码、封面与歌词缓存等全部在内存、缓存目录与 SQLite 中完成，**绝不修改媒体库任何原始文件**。
- **多格式音频与 CUE 整轨拆轨**
  - 支持 `.mp3`、`.m4a`（AAC / ALAC）、`.aac`、`.opus`、`.flac`、`.tak`（TAK 2.x）、`.wv`（WavPack）、`.ape`、`.tta`。
  - 支持内嵌 `CUESHEET`、按需外部 `.cue` 回退与超长有损 Mix 自动拆轨；原生兼容 UTF-8 / UTF-16 / Shift-JIS / GB18030 及老式 MP3 的 ID3v1 编码自动修复。
  - 支持目录内 `.nomedia` 文件递归排除。
- **智能转码、白名单与可拖动缓存**
  - 支持 `lossless` / `all` / `none` 转码策略（`opus` / `mp3`），支持 IP/CIDR 不转码白名单与移动网络平滑切换（`smooth`）；`.tak` / `.ape` / `.tta` 自动无损解码为 FLAC。
  - 内置 `/cache/transcode` 落地缓存与自动 LRU 淘汰，支持 `Range 206` 进度条任意拖动与 CUE 曲尾智能预缓存（Gapless 兜底）。
- **完整歌词与下载支持**
  - 支持内嵌标签、CUE 分轨歌词、外置 `.lrc` 与可选在线歌词检索（`LRCLIB` / `Lyrica` 聚合源 + 指纹缓存），兼容同步/非同步歌词与 `[offset]` 自动换算。
  - 支持 `/rest/download` 歌曲下载（单轨直出原文件，CUE 切片导出无损 FLAC 或有损流复制，并自动写入 `LYRICS` 标签）。
- **独立用户库、本地相似推荐与高性能增量扫描**
  - `library.db`（媒体索引）与 `user.db`（收藏、评分、书签、播放统计、歌单、播放队列）彻底解耦，基于内容指纹与多级自愈匹配，移动文件或重建媒体库不丢用户数据。
  - 内置纯本地多信号相似电台（`getSimilarSongs` / `getSimilarSongs2`），融合歌单共现、歌手/目录邻域、流派、年代与用户偏好，零外部依赖、低开销。
  - 并发 `ffprobe` 增量扫描，封面按稳定指纹缓存，重扫不发生客户端封面错位。

### Docker 部署与配置参数说明

```bash
docker compose up -d --build
docker compose exec mini-subsonic mini-subsonic scan
```

| 环境变量 | 容器默认值 | 说明 |
|---|---|---|
| `TZ` | `Asia/Shanghai` | 容器时区。 |
| `MINI_SUBSONIC_LISTEN` | `0.0.0.0:34533` | HTTP 服务监听地址与端口。 |
| `MINI_SUBSONIC_MEDIA_ROOT` | `/music` | 媒体库根目录（建议 `:ro` 只读挂载）。 |
| `MINI_SUBSONIC_SCAN_INTERVAL` | `6h` | 后台自动周期扫描间隔（`0` 为关闭）。 |
| `MINI_SUBSONIC_EMBEDDED_CUE_FORMATS` | `tak,flac,wv` | 启用内嵌 `CUESHEET` 解析的无损格式（逗号分隔，`""` 禁用；支持 `tak`/`flac`/`wv`/`ape`/`tta`）。 |
| `MINI_SUBSONIC_READ_EXTERNAL_CUE` | `false` | 是否对无内嵌 CUE 且无标签的无损文件按需匹配外部 `.cue`。 |
| `MINI_SUBSONIC_LOSSY_CUE_MIN_MINUTES` | `30` | 超长有损 Mix 自动匹配多曲目 `.cue` 的时长阈值（分钟，`0` 为关闭）。 |
| `MINI_SUBSONIC_DB_PATH` | `/data/library.db` | 媒体库索引 SQLite 路径（WAL 模式）。 |
| `MINI_SUBSONIC_USER_DB_PATH` | `/data/user.db` | 独立用户数据库路径（留空默认同目录 `user.db`）。 |
| `MINI_SUBSONIC_COVER_CACHE_DIR` | `/cache/covers` | 封面缓存目录。 |
| `MINI_SUBSONIC_TRANSCODE_CACHE_DIR` | `/cache/transcode` | 转码与 CUE 切片缓存目录。 |
| `MINI_SUBSONIC_TRANSCODE_CACHE_MAX_MB` | `1024` | 转码缓存容量上限（MB，自动 LRU 淘汰，`0` 为关闭缓存）。 |
| `MINI_SUBSONIC_LYRICS_CACHE_DIR` | `/cache/lyrics` | 在线歌词指纹缓存目录。 |
| `MINI_SUBSONIC_ONLINE_LYRICS_ENABLED` | `false` | 是否开启在线歌词检索。 |
| `MINI_SUBSONIC_ONLINE_LYRICS_PROVIDER` | `lrclib` | 在线歌词源：`lrclib`（默认）或 `lyrica`。 |
| `MINI_SUBSONIC_LRCLIB_BASE_URL` | `https://lrclib.net` | LRCLIB 服务地址（可选，用于自定义镜像或反代）。 |
| `MINI_SUBSONIC_LYRICA_BASE_URL` | `""` | Lyrica 服务地址（选择 `lyrica` 时必填，否则禁用在线歌词）。 |
| `MINI_SUBSONIC_LOG_DIR` | `/logs` | 按天滚动日志持久化目录。 |
| `MINI_SUBSONIC_LOG_LEVEL` | `info` | 日志级别：`debug` / `info` / `warn` / `error`。 |
| `MINI_SUBSONIC_USERNAME` | `admin` | Subsonic 认证用户名。 |
| `MINI_SUBSONIC_PASSWORD` | `""` | Subsonic 认证密码（留空为 LAN/VPN 免密模式）。 |
| `MINI_SUBSONIC_TRANSCODE_MODE` | `lossless` | 转码策略：`lossless` / `all` / `none`。 |
| `MINI_SUBSONIC_TRANSCODE_FORMAT` | `opus` | 转码目标格式：`opus`（默认）或 `mp3`。 |
| `MINI_SUBSONIC_TRANSCODE_BITRATE` | `128` | 默认转码目标码率（kbps）。 |
| `MINI_SUBSONIC_TRANSCODE_WHITELIST` | `""` | 不转码白名单（逗号分隔 IP 或 CIDR 网段）。 |

---

<a id="english"></a>

## English

A lightweight personal **Subsonic / OpenSubsonic** compatible music backend built with **Go + SQLite (WAL) + FFmpeg**, designed for NAS, WSL, and home servers.

### Features & Highlights

- **Subsonic / OpenSubsonic API Compatibility**
  - Works with `Supersonic`, `Feishin`, `Subsonic Player`, `Symfonium`, `Amperfy`, etc., supporting XML / JSON / JSONP on `/rest/<name>(.view)` (see [Implemented API Endpoints](#已实现接口列表) below).
  - Supports standard Subsonic token (`t+s`) / password auth as well as LAN/VPN open mode.
- **Read-Only & Non-Destructive Media Library**
  - Fully supports `:ro` read-only mounts, including mounting multiple host folders under `/music`.
  - All CUE splitting, charset conversion, and artwork/lyrics caching run in memory, cache dirs, and SQLite — **never modifying source files**.
- **Multi-Format Audio & CUE Sheet Splitting**
  - Supports `.mp3`, `.m4a` (AAC / ALAC), `.aac`, `.opus`, `.flac`, `.tak` (TAK 2.x), `.wv` (WavPack), `.ape`, and `.tta`.
  - Embedded `CUESHEET`, on-demand external `.cue` fallback, and long lossy mix splitting; automatic UTF-8 / UTF-16 / Shift-JIS / GB18030 detection plus legacy MP3 ID3v1 charset recovery.
  - Recursive `.nomedia` directory exclusion.
- **Smart Transcoding, Whitelist & Seekable Cache**
  - `lossless` / `all` / `none` transcoding (`opus` / `mp3`), IP/CIDR direct-play whitelist, smooth network switching (`smooth`), and automatic lossless FLAC decoding for `.tak` / `.ape` / `.tta`.
  - File-backed `/cache/transcode` with automatic LRU eviction gives full `Range 206` seekbar support and debounced CUE next-track prefetch for gapless playback.
- **Full Lyrics & Download Support**
  - Embedded tags, CUE per-track lyrics, external `.lrc`, and optional online lyrics lookup (`LRCLIB` / `Lyrica` + fingerprint cache) with synced/unsynced output and `[offset]` normalization.
  - `/rest/download` serves original single tracks or lossless FLAC / stream-copied CUE slices with embedded `LYRICS` tags.
- **Separate User DB, Local Similar Radio & Fast Incremental Scanner**
  - Decouples `library.db` from `user.db` (stars, ratings, bookmarks, play stats, playlists, play queues) using content fingerprints and self-healing UIDs so user state survives file moves and DB rebuilds.
  - Built-in local multi-signal similar radio (`getSimilarSongs` / `getSimilarSongs2`) combining playlist co-occurrence, artist/folder neighborhood, genre, era, and user preferences with zero external API calls.
  - Concurrent `ffprobe` incremental scanning and deterministic cover art fingerprint caching.

### Quick Start (Docker) & Configuration Reference

```bash
docker compose up -d --build
docker compose exec mini-subsonic mini-subsonic scan
```

| Environment Variable | Container Default | Description |
|---|---|---|
| `TZ` | `Asia/Shanghai` | Container timezone. |
| `MINI_SUBSONIC_LISTEN` | `0.0.0.0:34533` | HTTP listen address and port. |
| `MINI_SUBSONIC_MEDIA_ROOT` | `/music` | Media library root directory (recommended `:ro`). |
| `MINI_SUBSONIC_SCAN_INTERVAL` | `6h` | Periodic background scan interval (`0` disables). |
| `MINI_SUBSONIC_EMBEDDED_CUE_FORMATS` | `tak,flac,wv` | Lossless formats checked for embedded `CUESHEET` (`""` disables; `tak`/`flac`/`wv`/`ape`/`tta`). |
| `MINI_SUBSONIC_READ_EXTERNAL_CUE` | `false` | On-demand external `.cue` fallback for untagged lossless files without embedded CUE. |
| `MINI_SUBSONIC_LOSSY_CUE_MIN_MINUTES` | `30` | Duration threshold (minutes) for splitting long lossy mixes via matching `.cue` (`0` disables). |
| `MINI_SUBSONIC_DB_PATH` | `/data/library.db` | Media library SQLite path (WAL mode). |
| `MINI_SUBSONIC_USER_DB_PATH` | `/data/user.db` | Separate user SQLite path (defaults to `user.db` next to `library.db`). |
| `MINI_SUBSONIC_COVER_CACHE_DIR` | `/cache/covers` | Cover art cache directory. |
| `MINI_SUBSONIC_TRANSCODE_CACHE_DIR` | `/cache/transcode` | Transcode and CUE slice cache directory. |
| `MINI_SUBSONIC_TRANSCODE_CACHE_MAX_MB` | `1024` | Max transcode cache size in MB with LRU eviction (`0` disables caching). |
| `MINI_SUBSONIC_LYRICS_CACHE_DIR` | `/cache/lyrics` | Fingerprint-keyed online lyrics cache directory. |
| `MINI_SUBSONIC_ONLINE_LYRICS_ENABLED` | `false` | Enable online lyrics lookup when local lyrics are missing. |
| `MINI_SUBSONIC_ONLINE_LYRICS_PROVIDER` | `lrclib` | Online lyrics provider: `lrclib` (default) or `lyrica`. |
| `MINI_SUBSONIC_LRCLIB_BASE_URL` | `https://lrclib.net` | Optional custom LRCLIB base URL. |
| `MINI_SUBSONIC_LYRICA_BASE_URL` | `""` | Required Lyrica base URL when provider is `lyrica`. |
| `MINI_SUBSONIC_LOG_DIR` | `/logs` | Daily rotating log directory. |
| `MINI_SUBSONIC_LOG_LEVEL` | `info` | Log level: `debug` / `info` / `warn` / `error`. |
| `MINI_SUBSONIC_USERNAME` | `admin` | Subsonic authentication username. |
| `MINI_SUBSONIC_PASSWORD` | `""` | Subsonic password (empty = LAN/VPN open mode). |
| `MINI_SUBSONIC_TRANSCODE_MODE` | `lossless` | Transcoding policy: `lossless` / `all` / `none`. |
| `MINI_SUBSONIC_TRANSCODE_FORMAT` | `opus` | Target format: `opus` (default) or `mp3`. |
| `MINI_SUBSONIC_TRANSCODE_BITRATE` | `128` | Default target transcode bitrate (kbps). |
| `MINI_SUBSONIC_TRANSCODE_WHITELIST` | `""` | Comma-separated direct-play IPs or CIDR ranges. |

---

<a id="已实现接口列表"></a>

## 已实现接口列表 / Implemented API Endpoints

所有接口均同时注册在 `/rest/<name>` 与 `/rest/<name>.view`（支持 XML、JSON、JSONP）。

| 分类 / Category | 接口 / Endpoint | 实现版本 / Since | 说明 / Description |
|---|---|---|---|
| **系统与认证 / System** | `ping` | `v0.1` | 连通性检测 / Connectivity check |
| | `getLicense` | `v0.1` | 许可证状态 / License status |
| | `getOpenSubsonicExtensions` | `v0.1` | OpenSubsonic 扩展声明（`v0.6` 新增 `songLyrics`） / OpenSubsonic extensions |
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
| **播放与媒体 / Streaming** | `stream` | `v0.1` (`v0.9.2` 预取) | 音频流播放、Range 206、CUE 切片/尾段预取与按策略转码 / Audio streaming, CUE slicing/prefetch & seekable cache |
| | `download` | `v0.8` (`v0.9` 在线歌词) | 歌曲下载（单轨直出，CUE 切 FLAC/流复制，自动写入 `LYRICS` 标签） / Download track with `LYRICS` |
| | `getCoverArt` | `v0.1` (`v0.7` 指纹) | 专辑/曲目封面提取与指纹缓存 / Cover art extraction & fingerprint cache |
| | `scrobble` | `v0.2` (`v0.8` 统计) | 播放记录上报与统计 / Playback scrobble & stats |
| | `getNowPlaying` | `v0.2` | 当前正在播放占位兼容 / Now playing compatibility |
| **歌词 / Lyrics** | `getLyrics` | `v0.6` (`v0.9.2` Lyrica) | 传统歌词接口（本地 + `LRCLIB` / `Lyrica` 缓存） / Legacy lyrics endpoint |
| | `getLyricsBySongId` | `v0.6` (`v0.9.2` Lyrica) | OpenSubsonic `songLyrics` v1 同步/非同步歌词（本地 + 在线缓存与定期复检） / Structured synced & unsynced lyrics |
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
