# Changelog

## v0.5 (2026-12-16)

### 中文
- **补齐播放队列接口**：新增 `/rest/getPlayQueue(.view)` 与 `/rest/savePlayQueue(.view)`，消除 `Subsonic Player` 等客户端轮询播放队列产生的 `WARN` 日志。
- **强制全量重扫参数**：`mini-subsonic scan` 新增 `-full` 参数（如 `docker exec mini-subsonic mini-subsonic scan -full`），无需停容器或删库即可随时触发全量重扫。

### English
- **Play Queue Endpoints**: Added `/rest/getPlayQueue(.view)` and `/rest/savePlayQueue(.view)` to stop `WARN` log spam from clients such as `Subsonic Player`.
- **Force Full Rescan Flag**: Added `-full` flag to `mini-subsonic scan` (e.g. `docker exec mini-subsonic mini-subsonic scan -full`) to trigger a full re-probe without stopping the container or deleting `library.db`.

---

## v0.4 (2026-12-16)

### 中文
- **TAK 1.x 旧编码跳过入库**：扫描器检测到 TAK 1.x（`codec == 0`，FFmpeg 无法解码）时，仅在扫描日志中输出 `WARN`，不再写入数据库；升级 `scanSchemaVersion` 为 `4`，下次扫描自动清理历史已入库的 TAK 1.x 记录。
- **双语文档完善**：`README.md` 补充更详细的中英文配置参数表格说明。

### English
- **Skip Legacy TAK 1.x Files**: Scanner now skips TAK 1.x (`codec == 0`, unsupported by FFmpeg) without indexing into `library.db`, logging a `WARN` entry instead; bumped `scanSchemaVersion` to `4` to prune any previously indexed TAK 1.x rows automatically.
- **Bilingual Configuration Docs**: Expanded `README.md` with detailed Chinese and English environment-variable reference tables.

---

## v0.3 (2026-12-16)

### 中文
- **CUE 编码自动识别与内存转码**：外部 `.cue` 原生支持 UTF-8 / UTF-16（含无 BOM），若非合法 UTF-8 则自动识别 **Shift-JIS** 与 **GB18030（兼容 GB2312/GBK）** 并在内存中转码入库，不修改原始文件。
- **超长有损 Mix 自动 CUE 拆轨**：新增 `MINI_SUBSONIC_LOSSY_CUE_MIN_MINUTES`（默认 `30` 分钟），时长超过阈值的有损文件自动匹配单 `FILE` 多曲目 `.cue` 拆轨入库，并按 `mp3` 切片流式播放。
- **空标签过滤**：无标签且无可用 CUE 的无损文件、缺失 `title` 标签的有损文件均跳过不入库。

### English
- **CUE Auto-Encoding Detection**: Supports UTF-8 and UTF-16 (with/without BOM); automatically detects and transcodes **Shift-JIS** and **GB18030 (GB2312/GBK)** CUE files in memory without modifying source files.
- **Long Lossy Mix CUE Splitting**: Added `MINI_SUBSONIC_LOSSY_CUE_MIN_MINUTES` (default `30`); lossy files exceeding the threshold automatically split via matching multi-track `.cue` and stream as `mp3` slices.
- **Metadata Quality Filter**: Skips untagged lossless files without CUE and lossy files missing a `title` tag.

---

## v0.2 (2026-12-16)

### 中文
- **Android 客户端全面兼容**（适配 `Subsonic Player` 与 `Symfonium`）：新增 `getUser`、`getGenres`、`getSongsByGenre`、`getRandomSongs`、`getAlbumList`、`getMusicDirectory`、`getPlaylists`、`getStarred` / `getStarred2`、`scrobble`、`getInternetRadioStations`、`getBookmarks`、`getNowPlaying`、`getArtistInfo2`、`getAlbumInfo2`、`getSimilarSongs2`、`getTopSongs`，补齐 `created` 字段与 `unhandled rest endpoint` 诊断日志。

### English
- **Android Client Compatibility** (`Subsonic Player` & `Symfonium`): Added `getUser`, `getGenres`, `getSongsByGenre`, `getRandomSongs`, `getAlbumList`, `getMusicDirectory`, `getPlaylists`, `getStarred` / `getStarred2`, `scrobble`, `getInternetRadioStations`, `getBookmarks`, `getNowPlaying`, `getArtistInfo2`, `getAlbumInfo2`, `getSimilarSongs2`, `getTopSongs`, `created` timestamps, and `unhandled rest endpoint` warning logs.

---

## v0.1 (2026-12-16)

### 中文
- 初始版本：Subsonic / OpenSubsonic REST 服务端、多格式与 TAK/FLAC/WV 内嵌 CUE 拆轨、按需转码与 IP/CIDR 白名单、并发增量扫描与 6 小时定时扫描、SQLite WAL 并发读、结构化日志与 Docker 多阶段封装。

### English
- Initial release: Subsonic / OpenSubsonic REST server, multi-format & embedded CUE splitting (`tak`, `flac`, `wv`), transcoding policy with IP/CIDR whitelist, concurrent incremental & 6h periodic scanner, SQLite WAL concurrent reads, structured `slog` logging, and multi-stage Docker packaging.
