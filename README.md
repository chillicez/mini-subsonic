# mini-subsonic

[中文](#中文说明) | [English](#english)

---

<a id="中文说明"></a>

## 中文说明

轻量级个人 **Subsonic / OpenSubsonic** 兼容音乐后端服务，基于 **Go + SQLite (WAL) + FFmpeg** 构建，专为 NAS / WSL / 家庭服务器设计。

### 核心功能与特色

- **标准 Subsonic / OpenSubsonic 协议兼容**
  - 兼容 `Supersonic`、`Feishin`、`Subsonic Player`、`Symfonium`、`Amperfy` 等桌面与移动端客户端，默认 XML 并支持 `f=json` / `f=jsonp`，同时挂载 `/rest/<name>` 与 `/rest/<name>.view`。
  - 实现 `ping`、`getLicense`、`getOpenSubsonicExtensions`、`getMusicFolders`、`getIndexes`、`getArtists`、`getArtist`、`getAlbum`、`getAlbumList` / `getAlbumList2`、`getMusicDirectory`、`getGenres`、`getSongsByGenre`、`getRandomSongs`、`getSong`、`search3`、`getCoverArt`、`stream`、`startScan`、`getScanStatus`、`getUser`、`getPlaylists`、`getStarred` / `getStarred2`、`scrobble` 等接口。
  - 支持标准 Subsonic Token (`t+s`) / 明文密码校验，以及 LAN/VPN 免密模式（仅校验用户名 `u`）。
- **多格式音频与 CUE 整轨拆轨**
  - 支持 `.mp3`、`.m4a`（AAC / ALAC）、`.aac`、`.opus`、`.flac`、`.tak`（TAK 2.x）、`.wv`（WavPack）、`.ape`、`.tta`。
  - **内嵌 CUE（`CUESHEET`）**：通过 `MINI_SUBSONIC_EMBEDDED_CUE_FORMATS` 按需配置（默认 `tak,flac,wv`），按 `INDEX 01`（75fps）精确切分起止时间，跳过 `INDEX 00` pregap 避免串轨。
  - **外部 CUE 按需回退**：默认关闭（`MINI_SUBSONIC_READ_EXTERNAL_CUE=false`），绝不主动扫描 `.cue`；开启后仅在无损文件既无内嵌 CUE 又无标签时，按 `<去扩展名>.cue` → `<含扩展名>.cue` 顺序匹配并校验 `FILE` 一致性。
  - **超长有损 Mix 自动拆轨**：通过 `MINI_SUBSONIC_LOSSY_CUE_MIN_MINUTES`（默认 `30` 分钟）自动识别超长 MP3/有损 Mix 伴随的多曲目 CUE 并拆轨入库。
  - **自动编码识别转码**：外部 CUE 原生支持 UTF-8 / UTF-16（含无 BOM），若检测为乱码则自动识别 **Shift-JIS** / **GB18030（兼容 GB2312/GBK）** 并内存转码入库，绝不修改原始文件。
  - **防脏数据入库**：严格忽略 `.log`、`.m3u`、`.txt`、`.mht`；无标签且无可用 CUE 的无损整轨、缺失 `title` 的有损文件均自动跳过。
- **智能转码与本地网络白名单**
  - 支持 `lossless`（仅无损转码）、`all`（全部转码）、`none`（不转码）三种策略，首选 `opus`（`audio/ogg`），未知格式自动回退 `mp3`（`audio/mpeg`）。
  - **不转码白名单（`MINI_SUBSONIC_TRANSCODE_WHITELIST`）**：支持逗号分隔 IP 与 CIDR 网段，命中白名单的本地客户端直出原文件（`Range 206`），无损 CUE/TAK 按无损 `flac` 切片。
  - 客户端断开或切歌时通过 `exec.CommandContext` 立即回收 `ffmpeg` 子进程。
- **高性能扫描与持久化**
  - 空库自动全量扫描，非空库自动增量扫描（并发 `ffprobe` 工作池 + 按目录短事务提交 + 无变更零写入跳过）。
  - 优先匹配目录内 `cover.*` / `folder.*`（大小写不敏感），否则提取内嵌 `attached_pic`，按源文件指纹缓存并带 `singleflight` 并发去重。

### Docker 部署与环境变量

```bash
docker compose up -d --build
docker compose exec mini-subsonic mini-subsonic scan
```

| 变量名 | 默认值 | 说明 |
|---|---|---|
| `MINI_SUBSONIC_LISTEN` | `0.0.0.0:34533` | HTTP 监听地址 |
| `MINI_SUBSONIC_MEDIA_ROOT` | `/music` | 媒体库根目录（只读） |
| `MINI_SUBSONIC_SCAN_INTERVAL` | `6h` | 自动周期扫描间隔（`0` 关闭） |
| `MINI_SUBSONIC_EMBEDDED_CUE_FORMATS` | `tak,flac,wv` | 解析内嵌 `CUESHEET` 的无损格式（空值禁用） |
| `MINI_SUBSONIC_READ_EXTERNAL_CUE` | `false` | 无标签无损文件是否回退匹配外部 `.cue` |
| `MINI_SUBSONIC_LOSSY_CUE_MIN_MINUTES` | `30` | 时长大于 X 分钟的有损 Mix 自动按外部 `.cue` 拆轨（`0` 关闭） |
| `MINI_SUBSONIC_TRANSCODE_MODE` | `lossless` | `lossless` / `all` / `none` |
| `MINI_SUBSONIC_TRANSCODE_FORMAT` | `opus` | `opus` / `mp3` |
| `MINI_SUBSONIC_TRANSCODE_BITRATE` | `128` | 默认转码码率（kbps） |
| `MINI_SUBSONIC_TRANSCODE_WHITELIST` | `""` | 不转码 IP/CIDR 白名单（逗号分隔） |
| `MINI_SUBSONIC_LOG_DIR` | `/logs` | 持久化日志目录 |
| `MINI_SUBSONIC_USERNAME` / `PASSWORD` | `admin` / `""` | 用户名与密码（留空为 LAN/VPN 免密模式） |

---

<a id="english"></a>

## English

A lightweight personal **Subsonic / OpenSubsonic** compatible music backend built with **Go + SQLite (WAL) + FFmpeg**, designed for NAS, WSL, and home servers.

### Features & Highlights

- **Subsonic / OpenSubsonic API Compatibility**
  - Works with `Supersonic`, `Feishin`, `Subsonic Player`, `Symfonium`, `Amperfy`, etc. Supports XML (default) and `f=json` / `f=jsonp` on both `/rest/<name>` and `/rest/<name>.view`.
  - Implements `ping`, `getLicense`, `getOpenSubsonicExtensions`, `getMusicFolders`, `getIndexes`, `getArtists`, `getArtist`, `getAlbum`, `getAlbumList` / `getAlbumList2`, `getMusicDirectory`, `getGenres`, `getSongsByGenre`, `getRandomSongs`, `getSong`, `search3`, `getCoverArt`, `stream`, `startScan`, `getScanStatus`, `getUser`, `getPlaylists`, `getStarred` / `getStarred2`, and `scrobble`.
- **Multi-Format Audio & CUE Splitting**
  - Supports `.mp3`, `.m4a` (AAC / ALAC), `.aac`, `.opus`, `.flac`, `.tak` (TAK 2.x), `.wv` (WavPack), `.ape`, and `.tta`.
  - **Embedded `CUESHEET`**: Configurable via `MINI_SUBSONIC_EMBEDDED_CUE_FORMATS` (default `tak,flac,wv`), splitting tracks by `INDEX 01` (75fps) while skipping `INDEX 00` pregaps.
  - **On-Demand External CUE Fallback**: Disabled by default (`MINI_SUBSONIC_READ_EXTERNAL_CUE=false`); never scans `.cue` files proactively. When enabled, only untagged lossless files without embedded CUE look up `<stem>.cue` then `<filename>.cue` and verify `FILE` matches.
  - **Long Lossy Mix Splitting**: Lossy files longer than `MINI_SUBSONIC_LOSSY_CUE_MIN_MINUTES` (default `30` min) automatically check for a matching multi-track `.cue`.
  - **CUE Auto-Encoding Detection**: Supports UTF-8 / UTF-16 (with or without BOM) and auto-transcodes **Shift-JIS** / **GB18030 (GB2312/GBK)** in memory without modifying source files.
  - **Clean Library Guard**: Ignores `.log`, `.m3u`, `.txt`, `.mht`; skips untagged lossless files without CUE and lossy files missing a `title` tag.
- **Smart Transcoding & Local Network Whitelist**
  - Modes: `lossless`, `all`, `none`; preferred format `opus` (`audio/ogg`) with `mp3` (`audio/mpeg`) fallback.
  - **IP/CIDR Whitelist (`MINI_SUBSONIC_TRANSCODE_WHITELIST`)**: Whitelisted local clients receive direct play (`Range 206`) for normal tracks and lossless `flac` slices for lossless CUE/TAK.
  - `exec.CommandContext` terminates `ffmpeg` immediately on client disconnect or track skip.
- **Fast Incremental Scanner & Cover Cache**
  - Empty DB triggers full scan; non-empty DB runs incremental scan (bounded `ffprobe` worker pool, per-directory short SQLite transactions, zero-write skip for unchanged directories).
  - External `cover.*` / `folder.*` (case-insensitive) or embedded `attached_pic` cached with source-fingerprint keys and `singleflight` deduplication.

### Quick Start (Docker)

```bash
docker compose up -d --build
docker compose exec mini-subsonic mini-subsonic scan
```

See `docker-compose.yml` for all `MINI_SUBSONIC_*` environment variables.
