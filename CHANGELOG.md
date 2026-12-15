# Changelog

## v0.2 (2026-12-16)

### Features
- **Android 客户端全面兼容**（适配 `Subsonic Player` 与 `Symfonium`）：
  - 新增 `getUser`、`getGenres`、`getSongsByGenre`、`getRandomSongs`、`getAlbumList`（v1）、`getMusicDirectory`（支持 `ar-<id>` / `al-<id>`）。
  - 新增 `getPlaylists`、`getStarred`、`getStarred2`、`scrobble`、`getInternetRadioStations`、`getBookmarks`、`getNowPlaying`、`getArtistInfo2`、`getAlbumInfo2`、`getSimilarSongs2`、`getTopSongs`。
  - 专辑与曲目响应补齐 `created` 时间戳字段；`getAlbumList(2)` 支持 `type=starred`。
  - 新增未覆盖 `/rest/*` 接口的 `WARN` 级别诊断日志（`unhandled rest endpoint`）与 19 个端点的 XML/JSON 集成测试。

## v0.1 (2026-12-16)

### Features
- **Subsonic / OpenSubsonic REST 服务端**：实现 `ping`、`getLicense`、`getOpenSubsonicExtensions`、`getMusicFolders`、`getIndexes`、`getArtists`、`getArtist`、`getAlbum`、`getAlbumList2`、`getSong`、`search3`、`getCoverArt`、`stream`、`startScan`、`getScanStatus`，支持 XML（默认）与 `f=json` / `f=jsonp`。
- **多格式与 CUE 整轨拆轨**：
  - 支持 `.mp3`、`.m4a`（AAC / ALAC）、`.aac`、`.opus`、`.flac`、`.tak`（TAK 2.x）、`.wv`、`.ape`、`.tta`。
  - 支持按 `MINI_SUBSONIC_EMBEDDED_CUE_FORMATS`（默认 `tak,flac,wv`）解析内嵌 `CUESHEET`，按 `INDEX 01`（75fps）精确切轨。
  - 支持 `MINI_SUBSONIC_READ_EXTERNAL_CUE`（默认 `false`）在无损文件既无内嵌 CUE 又无标签时按 `<去扩展名>.cue` → `<含扩展名>.cue` 顺序回退匹配并校验 `FILE`。
  - 自动跳过无标签且无可用 CUE 的无损文件，以及缺失 `title` 标签的有损文件。
- **按需转码与本地网络白名单**：
  - 支持 `lossless` / `all` / `none` 转码策略、首选格式（`opus` / `mp3`）与默认码率配置。
  - 支持 `MINI_SUBSONIC_TRANSCODE_WHITELIST`（逗号分隔 IP / CIDR），命中白名单的客户端直出原文件（`Range 206`）或无损 `flac` 切片。
  - 通过 `exec.CommandContext` 绑定请求生命周期，客户端断开或切歌时自动终止 `ffmpeg`。
- **高性能扫描与持久化**：
  - 空库启动自动全量扫描，非空库自动增量扫描，支持 `MINI_SUBSONIC_SCAN_INTERVAL`（默认 `6h`）定时扫描与 `startScan` 客户端触发。
  - 并发 `ffprobe` 工作池 + 按目录短事务提交 + SQLite WAL 并发读 + 复合索引。
  - 封面缓存采用源文件指纹防冲突命名与 `singleflight` 并发去重。
- **结构化日志与 Docker 封装**：
  - 基于 `log/slog` 同时输出到 `stdout` 与按天滚动的日志文件（`MINI_SUBSONIC_LOG_DIR`）。
  - 提供多阶段静态构建 `Dockerfile` 与开箱即用的 `docker-compose.yml`。
