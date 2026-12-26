# Changelog

## 0.10.4 (2026-12-27)

### 中文
- **数据库与跨库身份查询性能优化**：
  - **消除陈旧 UID 全库回退**：重构 `resolveTrackUIDsToSongs` 与 `resolveAlbumUIDsToAlbums`，完全移除全库 `resolveLibraryTracks`/`resolveLibraryAlbums` 回退；新增 `idx_albums_name_nocase` 索引，未命中快速路径时改走索引化元数据查询，找不到即跳过已删除曲目/专辑。
  - **批量化用户偏好查询与空偏好短路**：`GetSongPrefsForIDs` 与 `GetAlbumPrefsForIDs` 改为分块 `IN` 批量解析（`batchLookupUserTracks` / `batchLookupUserAlbums`），消除大列表 N+1 点查，并对无收藏/评分/播放统计的用户增加单条 `EXISTS` 提前短路。
  - **补齐剩余全量加载路径**：`handleGetAlbum` 与 `handleGetArtist` 改用按需 `GetAlbumPrefsForIDs` / `GetArtistPrefsForIDs`；`ListStarredArtists` 改用索引化 `resolveArtistUIDsToArtists`；`ListPlaylistCooccurringSongs` 改用 `resolveTrackUIDsToSongs`；`LookupSongUserPrefsForSongs` 直接复用 `GetSongPrefsForIDs`。
- **身份匹配、播放与扫描正确性修复**：
  - 统一 `resolveTrackUIDsToSongs` 与 `matchSong`/`lookupUserTrackRow` 的级联优先级（`MBID → ContentFP → (source_path, cue_index) → 元数据`），保留首次命中语义，并在两端均为非空且冲突的 `MBID` 时阻止旧路径串绑。
  - `cueSheetToPendingSongs` 清空 CUE 分轨继承的整轨容器 `MBID`，同时在查询侧对 CUE 分轨跳过 `MBID` 匹配，彻底隔离同碟分轨的收藏、评分与播放统计。
  - 兼容 `0.10.2` 扫描指纹：关闭 `read_external_cue` 时比较指纹自动忽略旧版末尾 `|losslesscue=N`，避免升级首扫触发全库重 probe。
  - 无损源请求相同无损格式并携带 `maxBitRate`（如 FLAC 请求 `format=flac&maxBitRate=128`）时直接直出，不再走 ffmpeg 重编码；流复制日志 `bitrate_kbps` 同步使用归零后的 `cacheBR`。
  - `handleScrobble` 补齐 `GetSongsByIDs` 错误检查与日志输出，不再静默吞错。
- **CLI、仓库卫生与代码清理**：
  - `serve` 与 `scan` 子命令补齐 `-lossless-cue-min-minutes` 参数；修复传入 `-db` 时未同步更新 `UserDBPath` 导致仍打开默认 `user.db` 的问题。
  - 删除无调用死代码（`ParseExternalCueForFile`、`resolveTrackUIDWithIndex`、`resolveAlbumUIDWithIndex`、`resolveArtistUIDWithIndex`），脱敏测试 IP，`.gitignore` 增加本地配置文件忽略规则，更新 `README.md` 与 `ServerVersion` 为 `0.10.4`，补充 `0.10.4` 回归测试。

### English
- **Database & Cross-DB Query Performance**:
  - **Eliminated full-library fallback on stale UIDs**: Rewrote `resolveTrackUIDsToSongs` and `resolveAlbumUIDsToAlbums` to remove `resolveLibraryTracks`/`resolveLibraryAlbums` fallbacks, added `idx_albums_name_nocase`, and switched metadata fallback to indexed queries that cleanly skip deleted items.
  - **Batched preference lookups & empty-user short-circuit**: Replaced per-item N+1 lookups in `GetSongPrefsForIDs` and `GetAlbumPrefsForIDs` with chunked `IN` batch resolution (`batchLookupUserTracks` / `batchLookupUserAlbums`) and an `EXISTS` short-circuit for users without preferences.
  - **Removed remaining full-table paths**: Switched `handleGetAlbum`/`handleGetArtist` to scoped `Get*PrefsForIDs`, `ListStarredArtists` to indexed `resolveArtistUIDsToArtists`, `ListPlaylistCooccurringSongs` to `resolveTrackUIDsToSongs`, and `LookupSongUserPrefsForSongs` to `GetSongPrefsForIDs`.
- **Identity, Streaming & Scanner Fixes**:
  - Unified `resolveTrackUIDsToSongs` cascade order (`MBID -> ContentFP -> (source_path, cue_index) -> metadata`) with `matchSong`/`lookupUserTrackRow`, preserving first-hit semantics and preventing conflicting non-empty MBIDs from colliding on reused paths.
  - Cleared container `MBID` on CUE split tracks in `cueSheetToPendingSongs` and skipped MBID matching for CUE tracks so split tracks never share user preferences.
  - Added backward-compatible `scanFingerprint` matching for `0.10.2` (`|losslesscue=N`) when `read_external_cue=false` to avoid an unnecessary full re-probe on upgrade.
  - Allowed lossless sources targeting the same lossless format with `maxBitRate` (e.g. FLAC + `format=flac&maxBitRate=128`) to stream directly without ffmpeg re-encoding; aligned stream-copy log `bitrate_kbps` with normalized `cacheBR`.
  - Checked and logged `GetSongsByIDs` errors in `handleScrobble` instead of silently ignoring them.
- **CLI, Hygiene & Cleanup**:
  - Added `-lossless-cue-min-minutes` to `serve` and `scan`; fixed `-db` flag in `serve`/`scan` to also update `UserDBPath` alongside `DBPath`.
  - Removed unused dead code (`ParseExternalCueForFile`, `resolve*UIDWithIndex`), sanitized test IP, updated `.gitignore` for local configs, updated `README.md` and `ServerVersion` to `0.10.4`, and added `0.10.4` regression tests.

## 0.10.3 (2026-12-25)

### 中文
- **播放、转码与预缓存正确性修复**：
  - 修复 CUE 下一曲预取（`scheduleNextCueTrackPrefetch`）构建缓存时仍传原始 `maxBitRate` 而非归零后 `nextCacheBR` 导致的缓存键错位与重复转码问题（日志同步改打 `nextCacheBR`）。
  - 修复非白名单 + `mode=all` + 码率低于 `lossy_min_bitrate` 的有损 CUE 分轨在 `toChild` 中仍申报目标转码格式、与实际源格式流复制不一致的问题。
  - 修复客户端仅传 `maxBitRate`（不传 `format`）请求高码率有损源降码率时被忽略并直接流复制的问题：现在会按 `transcode.format` + `maxBitRate` 正常降码率转码。
  - 修复 `isDisallowedLossyTarget` 误拦截 `mpc_format="mpc"` 下显式 `format=mpc` 请求的回归：当无需兼容转码且目标与源后缀一致时允许直出/流复制；同时保留有损源误请求 `flac` 等不支持格式时按 `transcode.format/bitrate` 兜底转码的规则。
  - `download` `HEAD` 补充覆盖“已开启在线歌词且格式支持 remux”的场景，不再承诺原文件 `Content-Length`。
- **数据库查询与跨库身份解析性能优化**：
  - **请求路径按需查询用户偏好**：新增 `GetSongPrefsForIDs` / `GetAlbumPrefsForIDs` / `GetArtistPrefsForIDs` 与批量 `GetSongsByIDs` / `GetAlbumsByIDs` / `GetArtistsByIDs`，`enrich*`、`handleScrobble` 与 `ListTopSongsByArtist` 不再反复全表加载 `songs` 与 `user_tracks`。
  - **索引化 UID 解析与批量自愈**：`ResolveOrCreateTrackUID`、`resolveAlbumUID`、`resolveArtistUID` 改为基于 SQLite 索引的逐级查询（命中 `idx_user_tracks_mbid`/`fp`/`path`/`norm` 与新增 `idx_user_albums_cover`/`norm`），消除 `user_tracks` 全表加载；读路径不再写入 `user.db`，改为扫库后通过 `HealUserIdentities()` 批量事务自愈（track/album/artist 统一批量化）。
  - **跨库列表与歌单去全表化**：新增 `resolveTrackUIDsToSongs` 与 `resolveAlbumUIDsToAlbums`，优化 `ListPlaylists`（消除 N+1）、`GetPlaylist`、`ReplacePlaylistSongs` / `UpdatePlaylist`、`GetPlayQueue`、`ListBookmarks`、`ListStarred*`、`ListFrequentAlbums`、`ListRecentAlbums`、`ListHighestRatedAlbums`。
  - **SQL 索引与随机曲目优化**：新增 `songs` 的 `title`/`artist`/`album_artist`（`COLLATE NOCASE`）、`content_fp`、`mbid` 索引；`FindSongByArtistTitle` 改用 `COLLATE NOCASE` 命中索引；`ListRandomSongs` 改为索引扫描 `id` + 局部 Fisher-Yates 洗牌 + 主键批量拉取，消除 `ORDER BY RANDOM()` 全表排序。
- **扫描器、配置、CLI 与代码清理**：
  - 外置 CUE 匹配重构为单次读取解析每个候选 `.cue`；`<stem>.wav` 回退仅对无损源生效，且同目录已存在真实 `<stem>.wav` 时跳过 `.flac`/`.ape` 等的 `.wav` 回退，避免重复拆轨。
  - `scanFingerprint` 仅在 `read_external_cue=true` 时纳入 `losslesscue=<N>`，避免关闭外置 CUE 时修改阈值触发全库重扫；补齐 `dir_sidecar_sigs` 落盘失败的告警日志。
  - `Reload` 补充 `media.lossless_cue_min_minutes` 需重启告警，启动日志补充该字段。
  - `isUnknownArtist` 改为同时检查 `Artist` 与 `AlbumArtist`（两者均未知时才忽略 scrobble），避免误忽略合辑曲目统计。
  - `probeCache` singleflight 等待者支持监听 `ctx.Done()`，leader 补齐 panic `recover()`，返回克隆的 `Tags` 防止外部修改污染缓存。
  - `OpenUserDBOnly` 补齐旧表迁移；`user passwd` 拒绝同时传入 `-password` 与 `-clear`。
  - 清理 `loadLocalAndCachedLyrics`、`similar.go` 冗余分支、`rowsRows` 等死代码，执行 `gofmt`，新增 `0.10.3` 回归测试，统一 `ServerVersion` 为 `0.10.3`。

### English
- **Streaming, Transcoding & Prefetch Fixes**:
  - Fixed CUE next-track prefetch (`scheduleNextCueTrackPrefetch`) passing raw `maxBitRate` instead of normalized `nextCacheBR` when building cache files, eliminating cache key mismatches and duplicate ffmpeg runs.
  - Fixed `toChild` vs `handleStream` mismatch for low-bitrate lossy CUE tracks under `mode=all` (now advertises source format stream-copy when below `lossy_min_bitrate`).
  - Fixed lossy downscale requests specifying only `maxBitRate` (without `format`) being silently stream-copied; they now transcode using `transcode.format` at `maxBitRate`.
  - Fixed `isDisallowedLossyTarget` rejecting `format=mpc` when `mpc_format="mpc"` by allowing same-suffix targets when compatibility transcoding is not forced.
  - Updated `download` `HEAD` to omit original `Content-Length` on remuxable formats when online lyrics lookup is enabled.
- **Database & Cross-DB Identity Performance**:
  - Added scoped `GetSongPrefsForIDs`, `GetAlbumPrefsForIDs`, `GetArtistPrefsForIDs`, and batched `Get*ByIDs` queries so request-path enrichment no longer performs repeated full-library resolves.
  - Switched `ResolveOrCreateTrackUID` / `resolveAlbumUID` / `resolveArtistUID` to indexed SQLite lookups; moved identity self-healing out of read paths into post-scan batched `HealUserIdentities()`.
  - Added indexed `resolveTrackUIDsToSongs` / `resolveAlbumUIDsToAlbums` for playlists (eliminating `ListPlaylists` N+1), play queue, bookmarks, starred lists, and frequent/recent/highest-rated albums.
  - Added `COLLATE NOCASE`, `content_fp`, and `mbid` indexes on `songs` and `cover_hash`/`norm` indexes on `user_albums`; switched `FindSongByArtistTitle` to `COLLATE NOCASE` and `ListRandomSongs` to index-only ID sampling + Fisher-Yates shuffle.
- **Scanner, Config, CLI & Cleanup**:
  - Single-pass external `.cue` parsing; restricted `<stem>.wav` fallback to lossless sources only and skipped fallback when `<stem>.wav` coexists in the directory.
  - Included `losslesscue=<N>` in `scanFingerprint` only when `read_external_cue=true`; logged `dir_sidecar_sigs` persistence errors.
  - Added `media.lossless_cue_min_minutes` to `Reload` restart-required warnings and startup logs.
  - Updated unknown-artist scrobble filter to require both `Artist` and `AlbumArtist` to be unknown.
  - Hardened `probeCache` singleflight with `ctx.Done()` cancellation, panic recovery, and cloned `Tags`.
  - Added legacy table migration in `OpenUserDBOnly` and mutual-exclusion check for `user passwd -password` + `-clear`.
  - Removed dead code (`loadLocalAndCachedLyrics`, duplicate `similar.go` branch, unused `rowsRows`), ran `gofmt`, added `0.10.3` regression tests, and bumped `ServerVersion` to `0.10.3`.

## 0.10.2 (2026-12-24)

### 中文
- **无损整轨外置 CUE 时长阈值与增强匹配规则**：
  - 新增 `media.lossless_cue_min_minutes`（环境变量 `MINI_SUBSONIC_LOSSLESS_CUE_MIN_MINUTES`，默认 `12` 分钟，`0` 关闭）：开启 `read_external_cue=true` 后，即使无损整轨文件本身带有非空/乱码垃圾 `title` 标签，只要时长 ≥ 阈值也会自动匹配多曲目外置 `.cue` 拆轨。
  - 外置 `.cue` 匹配优先级调整为：先 `<filename>.cue`（如 `CDImage.ape.cue`）再 `<stem>.cue`（如 `CDImage.cue`）；`FILE` 目标先精确匹配 `<filename>`，均未命中时再允许匹配原始 `<stem>.wav`（如 `CDImage.wav`，大小写不敏感）。若两者均不匹配则放弃。
  - `scanFingerprint` 纳入 `losslesscue=<N>`，升级后下次扫描自动重扫修复相关整轨（如带垃圾路径标签的 `CDImage.ape`）。
- **忽略未知艺术家曲目的播放统计**：
  - 艺术家标签为空或为 `Unknown Artist` / `Unkown Artist` / `Unknown`（不区分大小写）的歌曲与 CUE 分轨仍正常入库与播放，但 `/rest/scrobble` 上报的播放统计将被忽略（仍返回 `ok`）。
- **增量扫描修复与 I/O 优化**：
  - 合并每目录外部封面检测与 `.cue` 签名为单次 `os.ReadDir`（消除 `0.10.1` 的双倍 `ReadDir` 回归）。
  - 即使本次扫描无脏目录（`needsPrune=false`），只要 `dir_sidecar_sigs` 签名基线变化也立即写回 `library.db`，确保同名替换 `cover.jpg` 和修改外置 `.cue` 检测始终生效。
- **播放与转码一致性修复**：
  - 统一 `toChild` 与 `handleStream` / `policyTranscodeTarget` 决策：有损 CUE 分轨在无需重编码时统一按源格式流复制（不再硬编码转 `mp3`），`mode=none` 下无损 CUE 与 `.tak`/`.ape`/`.tta` 统一返回 `flac`。
  - 强化 `isDisallowedLossyTarget`：对有损源拦截除 `""` / `raw` / `mp3` / `opus` / `aac` / `m4a` 外的一切目标格式（含 `ogg` / `wma` / `mpc`，覆盖 `timeOffset > 0` 场景），彻底杜绝落入 FLAC。
  - 流复制（`-c:a copy`）与无损输出统一将缓存键与 `ETag` 中的码率归零（同步对齐 CUE 预缓存），消除重复缓存文件。
- **下载、PID、CLI 与缓存健壮性**：
  - `download` `HEAD` 同时检查外置 `.lrc` 与 `/cache/lyrics` 缓存歌词，命中可 remux 格式时不再承诺原文件 `Content-Length`。
  - `serve` 改为先 `net.Listen` 绑定端口成功后再写 PID 文件，退出时仅当文件内容仍等于自身 PID 才清理。
  - `user` 子命令改用 `db.OpenUserDBOnly`，不再创建或触碰 `library.db`；`user passwd` 强制要求 `-password` 或 `-clear` 二选一，防止静默清空密码。
  - `probeCache` 增加未命中 singleflight 去重（配合 `context.WithoutCancel`）并将容量提升至 `1024`。
  - `healUserAlbumIfNeeded` 与 `resolveArtistUIDWithIndex` 补齐失败日志，不再静默吞错。
  - 修正 `config/config.example.toml` Docker `/music:ro` 挂载注释，统一 `ServerVersion` 为 `0.10.2`。
- **回归测试**：
  - 新增 `TestLossyUnsupportedTargetsAndCueConsistency` 回归用例，并同步更新 `TestCueNextTrackPrefetchDebounceAndCancel` 预期缓存文件名。

### English
- **Lossless External CUE Threshold & Enhanced Matching**:
  - Added `media.lossless_cue_min_minutes` (env `MINI_SUBSONIC_LOSSLESS_CUE_MIN_MINUTES`, default `12` minutes; `0` disables): when `read_external_cue=true`, tagged lossless images meeting the duration threshold (including images with junk/garbled `title` tags) also match multi-track external `.cue` files.
  - Updated external `.cue` lookup order: `<filename>.cue` (e.g. `CDImage.ape.cue`) then `<stem>.cue` (e.g. `CDImage.cue`), matching `FILE` against `<filename>` first and falling back to `<stem>.wav` (e.g. `CDImage.wav`, case-insensitive). Rejects if neither matches.
  - Included `losslesscue=<N>` in `scanFingerprint` so existing libraries automatically re-probe on the next scan.
- **Ignore Play Stats for Unknown Artists**:
  - Tracks and CUE splits with empty or placeholder artist tags (`Unknown Artist` / `Unkown Artist` / `Unknown`, case-insensitive) remain indexed and playable, while `/rest/scrobble` submissions for them are ignored (returning `ok`).
- **Incremental Scanner Fixes & I/O Reduction**:
  - Merged per-directory external cover discovery and `.cue` sidecar checks into a single `os.ReadDir` call.
  - Persisted `dir_sidecar_sigs` baseline even on clean incremental scans (`needsPrune=false`) so future in-place `cover.jpg` or external `.cue` edits are always detected.
- **Stream & `toChild` Consistency**:
  - Unified `toChild` and `handleStream` / `policyTranscodeTarget` decisions: lossy CUE tracks stream-copy their source format instead of forcing `mp3`, and `mode=none` advertises/streams `flac` for lossless CUE and `.tak`/`.ape`/`.tta`.
  - Tightened `isDisallowedLossyTarget` to reject all non-lossy/unsupported targets on lossy sources (including `ogg`, `wma`, `mpc`, even with `timeOffset > 0`).
  - Normalized cache key and `ETag` bitrate to `0` for stream-copy and lossless outputs (including CUE next-track prefetch) to eliminate duplicate cache files.
- **Download, PID, CLI & Cache Hardening**:
  - `download` `HEAD` now checks both external `.lrc` and `/cache/lyrics` before advertising original `Content-Length`.
  - Bound `net.Listen` before writing the PID file and only remove the PID file on exit if it still matches the current PID.
  - Switched `user` CLI commands to `db.OpenUserDBOnly` (never touches `library.db`) and required `-password` or `-clear` on `user passwd`.
  - Added singleflight deduplication (`context.WithoutCancel`) to `probeCache` and bumped capacity to `1024`.
  - Added error logging to `healUserAlbumIfNeeded` and `resolveArtistUIDWithIndex`.
  - Aligned `config/config.example.toml` Docker `/music:ro` comment and bumped `ServerVersion` to `0.10.2`.
- **Tests**:
  - Added `TestLossyUnsupportedTargetsAndCueConsistency` and updated `TestCueNextTrackPrefetchDebounceAndCancel` for normalized copy cache keys.

---

## 0.10.1 (2026-12-23)

### 中文
- **播放与配置正确性修复**：
  - `reload` / `SIGHUP` 重新加载配置后保留启动时的 CLI 覆盖参数（`-listen`、`-transcode-*`、`-scan-interval` 等）。
  - 修复 sticky 会话覆盖客户端显式 `format`/`maxBitRate` 的问题，且 `direct` 粘滞仅在 `Range > 0` 续传时生效，避免非 Range 新请求绕过策略。
  - 修复有损源在 `timeOffset > 0`、`format=raw`/`wav`/`alac`/`mpc` 等请求下误落入 FLAC 转码的问题；实时管道输出 `mp4` 时自动改用 `frag_keyframe+empty_moov` 替代 `+faststart`。
  - 统一 `toChild` 对有损 CUE 分轨上报的 `transcodedSuffix`/`transcodedContentType` 与实际流复制/转码行为。
  - 修复直出 `download` 在存在外置 `.lrc` 时 `HEAD` 错误承诺原文件 `Content-Length` 的问题。
- **并发健壮性、缓存与日志运维**：
  - 在线歌词 singleflight 改用 `context.WithoutCancel(ctx)` 隔离首个调用方取消信号（避免切歌连累并发等待者与缓存写入），并为歌词/转码/封面去重组补齐 `defer` panic 保护。
  - `playbackLogWriter` 补齐 `Unwrap()`、`Flush()` 与 `ReadFrom()`，恢复直出大文件零拷贝 `sendfile`。
  - 转码缓存 LRU 淘汰保护刚构建的新文件（避免单文件超过 `cache_max_mb` 时反复抖动），并按曲目时长动态放宽 `ffmpeg` 构建超时（120s～10m）。
  - 新增按 `(path, mtime, size)` 索引的 `ffprobe` 进程内 LRU 缓存（上限 256），消除重复 `getLyricsBySongId`/`download` 的进程 spawn 开销。
  - 日志按天滚动时自动清理超过 **7 天**的历史日志文件。
  - 统一 `ServerVersion` 与在线歌词 `User-Agent` 版本常量为 `0.10.1`。
- **增量扫描与数据库性能**：
  - 增量扫描记录每目录外部封面与 `.cue` 的 `mtime+size` 签名，支持同名替换 `cover.jpg` 与修改外置 `.cue` 自动触发增量重扫。
  - `resolveLibraryTracks` 自愈写入改为收集后单事务批量 `UPDATE` 并记录失败日志（不再静默吞掉 `SQLITE_BUSY`）。
  - `handleGetArtists` 将 `enrichIndexArtistsID3` 移出字母桶循环（消除 26+ 次重复查询）；`LOWER(genre) = LOWER(?)` 改为 `genre = ? COLLATE NOCASE` 以命中索引；新增 `idx_artists_name_nocase`、`idx_songs_year`、`idx_user_tracks_mbid` 索引。

### English
- **Playback & Config Correctness**:
  - Preserved startup CLI flag overrides across `SIGHUP` / `reload`.
  - Fixed sticky sessions so they never override explicit client `format`/`maxBitRate`, and restricted `direct` stickiness to `Range > 0` continuations.
  - Prevented lossy sources from falling through to FLAC on `timeOffset > 0`, `format=raw`/`wav`/`alac`/`mpc`, etc.; switched piped `mp4` muxing from `+faststart` to `frag_keyframe+empty_moov`.
  - Aligned `toChild` advertised `transcodedSuffix`/`transcodedContentType` for lossy CUE tracks with actual stream behavior.
  - Stopped `downloadDirectFile` `HEAD` from promising un-remuxed `Content-Length` when an external `.lrc` will be embedded on `GET`.
- **Concurrency, Cache & Ops**:
  - Detached online lyrics singleflight from the first caller's cancellation using `context.WithoutCancel(ctx)`, and added `defer` panic safety across lyrics/transcode/cover dedup groups.
  - Added `Unwrap()`, `Flush()`, and `ReadFrom()` on `playbackLogWriter` to restore zero-copy `sendfile`.
  - Protected newly built transcode cache files from immediate eviction during LRU prune and scaled `ffmpeg` build timeout dynamically (120s–10m).
  - Added bounded in-memory `(path, mtime, size)` LRU cache (256 entries) for `ffprobe` in lyrics/download paths.
  - Added automatic **7-day retention** cleanup for daily rotating log files.
  - Unified `ServerVersion` and online lyrics `User-Agent` to `0.10.1`.
- **Scanner & Database Performance**:
  - Tracked per-directory external cover and `.cue` `mtime+size` signatures so in-place replacements trigger incremental rescans.
  - Batched `user_tracks` self-healing updates in a single transaction with error logging instead of silent per-row auto-commits.
  - Hoisted artist enrichment out of the index bucket loop in `handleGetArtists`, changed `LOWER(genre) = LOWER(?)` to `genre = ? COLLATE NOCASE`, and added `idx_artists_name_nocase`, `idx_songs_year`, and `idx_user_tracks_mbid` indexes.

---

## 0.10.0 (2026-12-22)

### 中文
- **多用户独立管理（从 `config.toml` 完全移除 `[auth]`）**：
  - `user.db` 新增 `users` 表（`username`、`password`、`created_at`、`updated_at`），并对 `user.db` 设置 `0600` 权限；所有用户数据（收藏、评分、书签、播放统计、歌单、播放队列）按用户名隔离。
  - 移除 `config.toml` 中的 `[auth]` 以及 `MINI_SUBSONIC_USERNAME` / `MINI_SUBSONIC_PASSWORD` / `-username` / `-password`。
  - 新增 CLI 子命令 `mini-subsonic user add/list/remove/passwd`（支持无密码用户、`remove` 默认保留历史数据且提供 `-purge` 彻底清理）；依托 SQLite WAL 并发读写，增删改密**立即生效、无需 reload 或重启**。
  - 支持无用户启动（仅允许扫描生成 `library.db`，所有 Subsonic API 请求统一返回错误码 `40`，添加用户后立即可用）。
  - *升级提示*：从旧版本升级至 `0.10.0` 后，请执行一次 `mini-subsonic user add <原用户名> [-password <密码>]`（Docker 内加 `-docker`），原有 `user.db` 中的全部用户数据会自动无损接上。
- **配置收敛到 `/config/config.toml` 与极简 Docker 部署**：
  - 统一固定目录约定：`<config_dir>/config.toml`、`<data_dir>/{library.db,user.db}`、`<cache_dir>/{covers,transcode,lyrics}`，不再逐项配置文件或子目录路径。
  - 新增 `-docker` 模式（Dockerfile 默认 `CMD ["serve", "-docker"]`）：严格忽略 `config.toml` 中的 `[storage]`、`server.listen` 与时区字段；移除镜像内占位 `/music` 目录，启动与扫描前强校验 `/music` 已挂载，否则直接报错拒绝启动。
  - 同一份 `config.toml` 可直接跨 Docker 与裸机（Raw）环境共用；`docker-compose.yml` 的 `environment` 精简至仅保留 `TZ`。
- **运行时热重载（`mini-subsonic reload`）**：
  - `serve` 写入 PID 文件并监听 `SIGHUP`；`mini-subsonic reload` 先本地预校验配置，再原子热更新极低风险项（`transcode.*`、`lyrics.*`、`logging.level`），对 `server.listen`、`[storage].*`、`media.*` 变化仅打印 `WARN` 并保留原值。
- **修复 Lyrica 浮点时间戳解析失败**：
  - `lyricaTimedLine.StartTime` / `EndTime` 由 `int64` 改为 `float64`，解决 Lyrica 返回 `266.0` 等浮点毫秒值导致 JSON 反序列化失败的问题。
- **文档全面重写**：
  - 更新 `README.md` 与 `config/config.example.toml`，补齐 Docker / Raw 全部命令行操作、精简部署方式、`config.toml` 全量参数与热重载对照表。

### English
- **Multi-User Management in `user.db` (`[auth]` Removed from Config)**:
  - Added `users` table (`username`, `password`, `created_at`, `updated_at`) to `user.db` with `0600` file permissions; all user state remains isolated per username.
  - Removed `[auth]` from `config.toml` along with `MINI_SUBSONIC_USERNAME` / `MINI_SUBSONIC_PASSWORD` / `-username` / `-password`.
  - Added `mini-subsonic user add/list/remove/passwd` CLI commands (supports passwordless users; `remove` preserves user history unless `-purge` is passed). Changes take effect **immediately via SQLite WAL without reload or restart**.
  - Supports zero-user startup (scan-only mode: `library.db` scanning works normally while Subsonic REST requests return error code `40` until a user is added).
  - *Upgrade Note*: After upgrading to `0.10.0`, run `mini-subsonic user add <existing_username> [-password <pwd>]` once (add `-docker` inside Docker) to re-enable login with all existing `user.db` history intact.
- **Unified `/config/config.toml` & Minimal Docker Compose**:
  - Standardized directory layout: `<config_dir>/config.toml`, `<data_dir>/{library.db,user.db}`, and `<cache_dir>/{covers,transcode,lyrics}`.
  - Added `-docker` mode (`Dockerfile` default `CMD ["serve", "-docker"]`): strictly ignores `[storage]`, `server.listen`, and timezone fields from `config.toml`, drops the placeholder `/music` directory from the image, and fails fast if `/music` is not mounted.
  - Same `config.toml` can be shared cleanly between Docker and bare-metal deployments; `docker-compose.yml` `environment` now only needs `TZ`.
- **Runtime Hot Reload (`mini-subsonic reload`)**:
  - `serve` writes a PID file and listens for `SIGHUP`; `mini-subsonic reload` validates config locally first and atomically swaps low-risk settings (`transcode.*`, `lyrics.*`, `logging.level`) using `atomic.Pointer`, logging `WARN` and ignoring restart-only fields (`server.listen`, `[storage].*`, `media.*`).
- **Fix Lyrica Float Timestamp Parsing**:
  - Changed `lyricaTimedLine.StartTime` / `EndTime` from `int64` to `float64` so values like `266.0` unmarshal cleanly.
- **Documentation**:
  - Rewrote `README.md` and `config/config.example.toml` with full Docker/bare-metal CLI commands, minimal compose deployment, and complete parameter/reload reference tables.

---

## 0.9.4 (2026-12-20)

### 中文
- **修复 ID3v2 假 ISO-8859-1（Latin-1）编码的 CJK 标签乱码**：
  - 新增 `applyLatin1CJKFallback`，检测 `title` / `artist` / `album` / `album_artist` / `albumartist` / `comment` / `genre` 中全部字符 `<= 0xFF` 且含 `U+0080..U+009F`（C1 控制字符）的标签，按 Latin-1 还原原始字节后复用 `decodeCueText` 自动识别 Shift-JIS / GB18030 转 UTF-8（不影响不含 C1 控制字符的真实西欧文字）。
  - 升级 `scanSchemaVersion` 至 `9`，下次扫描自动重扫修复历史乱码记录（绝不修改媒体库源文件）。
- **增强直出播放（`mode=direct`）诊断日志**：
  - `user playback` 日志补充 `range` 字段（与 `transcode-cache` 对齐）。
  - 新增 `playbackLogWriter`，在 `http.ServeContent` 返回后记录 `user playback done`（含 `status`、`bytes`、`duration_ms`、`range`、`canceled`），便于区分服务端/磁盘读取卡顿与客户端主动断开重连。

### English
- **Fix ID3v2 CJK Mojibake Mis-Tagged as ISO-8859-1 (Latin-1)**:
  - Added `applyLatin1CJKFallback` to detect `title` / `artist` / `album` / `album_artist` / `albumartist` / `comment` / `genre` tags containing only `<= 0xFF` runes with at least one C1 control character (`U+0080..U+009F`), restoring raw bytes and decoding Shift-JIS / GB18030 via `decodeCueText` without affecting genuine Western European text.
  - Bumped `scanSchemaVersion` to `9` so existing libraries automatically re-probe and repair previously indexed garbled rows (source files untouched).
- **Direct Playback Diagnostic Logging (`mode=direct`)**:
  - Added `range` to the `user playback` log line (matching `transcode-cache`).
  - Wrapped `http.ServeContent` with `playbackLogWriter` to emit `user playback done` (`status`, `bytes`, `duration_ms`, `range`, `canceled`), making it easy to distinguish disk stalls from client-side disconnects/retries.

---

## v0.9.3 (2026-12-19)

### 中文
- **支持 Musepack (`.mpc`) 入库与可配置兼容转码**：
  - 扫描器支持 `.mpc` 音频入库（`audio/x-musepack`）。
  - 新增 `MINI_SUBSONIC_TRANSCODE_MPC_FORMAT`（TOML: `transcode.mpc_format`，支持 `opus` / `mp3` / `mpc`，默认 `opus`）与 `MINI_SUBSONIC_TRANSCODE_MPC_BITRATE`（TOML: `transcode.mpc_bitrate`，默认 `192` kbps）。
  - 当 `mpc_format` 为 `opus` 或 `mp3` 时，白名单及 `mode=lossless/none` 下按 `mpc_format`/`mpc_bitrate` 转码（豁免 `lossy_min_bitrate`），非白名单 `mode=all` 下按全局 `format`/`bitrate` 转码；设为 `mpc` 时按普通有损文件直出（适配 mpv 等高兼容性客户端）。
- **新增流媒体 `override` 取下界模式（仅 `/rest/stream`）**：
  - 新增 `MINI_SUBSONIC_TRANSCODE_OVERRIDE`（TOML: `transcode.override`，默认 `false`），不影响 `/rest/download`。
  - 开启后在非白名单且命中转码策略时，按服务端策略与客户端参数**取下界**执行（客户端请求 `raw`/无损或更高码率会被压回服务端策略；双方均为有损时码率取较小值，格式优先尊重客户端以兼容 iOS 等客户端），并同步支持 smooth sticky 会话。
- **新增有损二次转码码率阈值**：
  - 新增 `MINI_SUBSONIC_TRANSCODE_LOSSY_MIN_BITRATE`（TOML: `transcode.lossy_min_bitrate`，默认 `256` kbps，`0` 为关闭）。
  - 仅在 `transcode.mode=all` 或客户端主动触发有损二次转码时生效；低于阈值的非 `.mpc` 有损单轨直接返回原文件（保留同格式有损 CUE 流复制切片缓存键不变）。
- **拦截有损源 `format=flac` 请求并修正无损日志码率**：
  - 当客户端对有损源文件请求 `format=flac` 时，自动拦截并改按 `.mpc` 兼容参数或全局 `MINI_SUBSONIC_TRANSCODE_FORMAT` + `MINI_SUBSONIC_TRANSCODE_BITRATE` 推流（即使 `transcode.mode=none` 亦然，随后仍受 `lossy_min_bitrate` 保护），避免 3～4 倍流量与缓存膨胀。
  - 无损 `flac` 转码日志中的 `bitrate_kbps` 修正为 `0`（不再误打印客户端 `maxBitRate`）。
- **文档完善**：
  - `README.md` 与 `config/config.example.toml` 补充新增环境变量说明与转码参数优先级对照表。

### English
- **Musepack (`.mpc`) Library Support & Configurable Compat Transcoding**:
  - Added `.mpc` support in the scanner (`audio/x-musepack`).
  - Added `MINI_SUBSONIC_TRANSCODE_MPC_FORMAT` (TOML: `transcode.mpc_format`: `opus` / `mp3` / `mpc`, default `opus`) and `MINI_SUBSONIC_TRANSCODE_MPC_BITRATE` (TOML: `transcode.mpc_bitrate`, default `192` kbps).
  - When `mpc_format` is `opus` or `mp3`, LAN and `mode=lossless/none` use `mpc_format`/`mpc_bitrate` (exempt from `lossy_min_bitrate`), while non-whitelisted `mode=all` uses global `format`/`bitrate`; setting `mpc` streams raw `.mpc` directly for high-compatibility clients such as mpv.
- **Stream-Only Lower-Bound `override` Mode (`/rest/stream` only)**:
  - Added `MINI_SUBSONIC_TRANSCODE_OVERRIDE` (TOML: `transcode.override`, default `false`); `/rest/download` is unaffected.
  - When enabled on non-whitelisted policy-matching requests, enforces the lower bound between server policy and client format/bitrate (clamping `raw`/lossless or higher bitrates down, keeping client's lossy format when both sides want lossy, and participating in smooth sticky sessions).
- **Lossy-to-Lossy Re-Encode Bitrate Threshold**:
  - Added `MINI_SUBSONIC_TRANSCODE_LOSSY_MIN_BITRATE` (TOML: `transcode.lossy_min_bitrate`, default `256` kbps; `0` disables).
  - Applies under `transcode.mode=all` or explicit client lossy transcode requests; non-`.mpc` lossy single tracks below the threshold stream directly while preserving same-format lossy CUE stream-copy cache keys.
- **Lossy-to-FLAC Request Interception & Accurate FLAC Log Bitrate**:
  - Intercepts `format=flac` requests on lossy sources and redirects them to `.mpc` compat settings or global `MINI_SUBSONIC_TRANSCODE_FORMAT` + `MINI_SUBSONIC_TRANSCODE_BITRATE` (even when `transcode.mode=none`, still respecting `lossy_min_bitrate`), preventing 3–4x bandwidth and cache bloat.
  - Logs `bitrate_kbps=0` for `flac` outputs instead of echoing client `maxBitRate`.
- **Documentation**:
  - Updated `README.md` and `config/config.example.toml` with the new options and a transcode rule precedence reference.

---

## v0.9.2 (2026-12-19)

### 中文
- **本地多信号相似电台（`/rest/getSimilarSongs` 与 `/rest/getSimilarSongs2`）**：
  - 实装 `/rest/getSimilarSongs`（单曲电台）与 `/rest/getSimilarSongs2`（ID3 歌手电台），均采用索引随机游标召回（新增 `idx_songs_genre_id`，零全表扫描、零外部 API 依赖），在 6 万+ 曲目库下毫秒级响应。
  - 融合歌单共现、歌手/协作关系、目录邻域、流派、年代、时长与用户红心/评分/播放偏好多维打分，自动剔除自身同曲异版、低分曲（1～2 星）、过短过场及人声电台中的伴奏/Off Vocal 曲目，并通过歌手/专辑软配额与相邻打散混排避免同歌手扎堆。
- **在线歌词新增 Lyrica 聚合源支持**：
  - 新增 `MINI_SUBSONIC_ONLINE_LYRICS_PROVIDER=lyrica` 与必填项 `MINI_SUBSONIC_LYRICA_BASE_URL`（TOML: `lyrics.lyrica_base_url`）；选择 `lyrica` 但未配置有效 `lyrica_base_url` 时自动禁用在线歌词查询并记录告警。
  - 对接 Lyrica `/lyrics/?artist=...&song=...&timestamps=true&fast=true`，默认单次请求超时 12 秒、总超时 20 秒，支持全名精确匹配失败后自动剥离版本后缀与 `feat.` 回退。
  - 自动将 `timed_lyrics` 毫秒级数组转换为标准 `[mm:ss.xx]` 同步 LRC 写入 `/cache/lyrics`（兼容网易云/LRCLIB 等多源返回）。
- **在线歌词缓存定期升级与质量比对**：
  - 若 `/cache/lyrics` 中缓存的是**非同步纯文本歌词**且缓存时间超过 **7 天**，开启在线歌词时不会删除原缓存，而是自动重新检索；仅当新结果是同步 LRC 且与原纯文本歌词的字符级二元相似度（Dice 系数）≥ 70% 时才替换升级，否则保留原歌词并刷新缓存时间进入下一个 7 天周期。
  - 缓存的**同步 LRC 歌词**设置 **90 天**复检周期：到期且开启在线歌词时自动重新检索，仅当新结果为同曲同步 LRC（相似度 ≥ 70%）且综合质量分（时长合法性、曲目覆盖度、时间戳行数与毫秒精度）显著高于旧缓存时才替换升级，否则保留原缓存并刷新 90 天周期。
- **APE / TTA 单轨自动无损解码为 FLAC**：
  - 将 `.ape`（Monkey's Audio）与 `.tta`（True Audio）纳入与 `.tak` 相同的播放规则：白名单直出或 `transcode_mode=none` 时自动经 `/cache/transcode` 无损解码为 `.flac` 输出（`.wv` WavPack 与 `.wav` PCM 保持原样直出灌流）。
- **修复有损 CUE 分轨（如 DJ Mix MP3）被误转码为超大 FLAC 的问题**：
  - 当客户端在请求有损 CUE 分轨时传入 `format=raw`（或白名单/同格式不降码率播放）时，改为按源文件格式使用 `ffmpeg -c:a copy` 无损流复制切片，不再错误膨胀转码为无损 FLAC（避免体积膨胀 10 倍与多余 CPU 开销）。
- **CUE 整轨曲尾智能预缓存下一轨（Gapless 兜底）**：
  - 当客户端直接拖动/请求某首 CUE 分轨最后 8 秒内的数据、且该曲非整轨最后一轨时，启动 **3 秒单客户端防抖观察窗口**：若期间客户端未请求其他歌曲（兼容歌单/随机模式）也未拖回前段，且下一轨尚未缓存，则通过**全局容量 1 非阻塞信号量** + `transcodeFlightGroup` 合并在后台提前切片缓存下一轨（已启动或已落盘的缓存不因后续切歌被取消或删除）。
- **Docker Compose 默认非 root 运行**：
  - `docker-compose.yml` 示例默认以 `user: "1000:100"` 非 root 身份运行容器。

### English
- **Local Multi-Signal Similar Radio (`/rest/getSimilarSongs` & `/rest/getSimilarSongs2`)**:
  - Implemented `/rest/getSimilarSongs` (song radio) and `/rest/getSimilarSongs2` (ID3 artist radio) using bounded indexed ID-pivot recall (added `idx_songs_genre_id`; zero full-table scans and zero external API calls).
  - Combines playlist co-occurrence, artist/collaborator affinity, directory neighborhood, genre, era, duration pacing, and user stars/ratings/play stats; filters out same-song variants, 1–2 star tracks, short skits, and off-vocal/karaoke tracks in vocal radios; applies soft artist/album quotas and interleaving to prevent clumping.
- **Lyrica Aggregator Support for Online Lyrics**:
  - Added `MINI_SUBSONIC_ONLINE_LYRICS_PROVIDER=lyrica` with required `MINI_SUBSONIC_LYRICA_BASE_URL` (TOML: `lyrics.lyrica_base_url`); when `lyrica` is selected without a valid base URL, online lyrics lookup is disabled with a warning log.
  - Queries Lyrica's `/lyrics/?artist=...&song=...&timestamps=true&fast=true` with 12s per-request / 20s total timeout and 2-stage version/`feat.` stripped fallback.
  - Converts `timed_lyrics` millisecond entries into standard `[mm:ss.xx]` synced LRC for `/cache/lyrics` caching.
- **Automatic Lyrics Cache Refresh & Quality Comparison**:
  - Cached **unsynced plain-text** `.lrc` files older than **7 days** are kept intact and trigger an online re-check when enabled; the cache is upgraded only when the new result is synced LRC with ≥ 70% character bigram Dice similarity against the cached plain lyrics (otherwise the existing plain lyrics are kept and mtime is refreshed for another 7 days).
  - Cached **synced LRC** files older than **90 days** also trigger an online re-check when enabled; the cache is replaced only when the new result is a matching synced LRC (similarity ≥ 70%) with a meaningfully higher structural quality score (duration validity, song coverage, timed line density, and sub-second precision), otherwise the existing synced LRC is kept for another 90 days.
- **Auto Lossless FLAC Decoding for `.ape` and `.tta`**:
  - `.ape` (Monkey's Audio) and `.tta` (True Audio) now follow the same rule as `.tak`, automatically decoding losslessly to `.flac` via `/cache/transcode` on whitelisted LAN / `transcode_mode=none`, while `.wv` (WavPack) and `.wav` (PCM) continue to stream directly.
- **Fix Lossy CUE Tracks Expanding to Oversized FLAC**:
  - When clients request lossy CUE-split tracks (e.g. MP3 DJ mixes) with `format=raw` (or whitelisted/same-format playback without downscaling), `stream` now slices via `ffmpeg -c:a copy` instead of re-encoding into FLAC, avoiding 10x cache bloat and unnecessary CPU usage.
- **Debounced Next-Track Prefetch for CUE Tail Seeks (Gapless Guard)**:
  - When a client seeks into the final 8 seconds of a non-final CUE track, starts a **3s per-client debounce window**: if the client neither requests another track (preserving playlist/shuffle behavior) nor seeks back, and the next CUE track is not yet cached, prefetches it asynchronously via a **global capacity-1 non-blocking semaphore** and `transcodeFlightGroup` deduplication (in-progress or completed prefetches are never canceled or deleted if the client switches tracks).
- **Non-Root Default in Docker Compose**:
  - Updated `docker-compose.yml` example to run as non-root `user: "1000:100"`.

---

## v0.9.1 (2026-12-18)

### 中文
- **修复 CUE 分轨在 Symfonium 中的缓存串轨问题**：
  - `toChild` 为每首 CUE 分轨（包括整轨无损 TAK/FLAC 与超长 DJ Mix MP3）生成唯一的虚拟相对路径（如 `... [Track 01].mp3`），并按单曲码率与时长估算 `size`（不再上报整轨容器总大小），彻底解决按 `path` 做本地缓存键的客户端（如 Symfonium）同整轨多曲目互相覆盖/串轨的问题。

### English
- **Fix CUE Track Cache Collision in Symfonium**:
  - `toChild` now assigns each CUE-split track (lossless TAK/FLAC and long lossy DJ mixes) a unique virtual relative `path` (e.g. `... [Track 01].mp3`) and an estimated per-track `size`, preventing clients that key local playback/offline caches by `Child.Path` (such as Symfonium) from overwriting or mixing up tracks from the same disc.

---

## v0.9 (2026-12-18)

### 中文
- **转码与 CUE 切片文件落地缓存（`/cache/transcode`）**：
  - 播放 CUE 切片与转码曲目时自动原子输出至 `/cache/transcode/<fp>_<format>_<bitrate>.<ext>` 并通过 `http.ServeContent` 发送，提供精确 `Content-Length`、`Accept-Ranges: bytes (206)` 与完整可跳转头部，彻底解决 Android 端（Symfonium / SubsonicPlayer）拖动进度条回弹问题。
  - 新增 `MINI_SUBSONIC_TRANSCODE_CACHE_MAX_MB`（默认 `1024` MB，设为 `0` 关闭），支持并发构建去重与自动 LRU 容量淘汰。
- **在线歌词检索（LRCLIB）与指纹缓存（`/cache/lyrics`）**：
  - 新增 `MINI_SUBSONIC_ONLINE_LYRICS_ENABLED`（默认 `false`）、`MINI_SUBSONIC_ONLINE_LYRICS_PROVIDER`（默认 `lrclib`）、`MINI_SUBSONIC_LYRICS_CACHE_DIR`（默认 `/cache/lyrics`）及 `MINI_SUBSONIC_LRCLIB_BASE_URL`。
  - 仅在音频内嵌标签、外置 `.lrc` 与本地指纹缓存均缺失时请求 LRCLIB，支持并发去重、7 天负缓存（`.miss`）、超时控制与礼貌 `User-Agent`，且与音频流完全分离不增加播放延迟。
  - 支持智能版本后缀（如 `(Live Edit)`、`-Album Mix-`）与 `feat.` / `ft.` / `featuring` 剥离（先全名精确查，未命中再回退），自动跳过纯音乐/伴奏，多候选按时长差优选同步歌词（≤ 5 秒）或降级纯文本歌词。
- **`/rest/download` 在线歌词联动**：
  - 开启在线歌词时，下载缺失本地歌词的单轨文件与 CUE 切片会自动尝试远程拉取、写入服务端 `/cache/lyrics` 缓存并将歌词嵌入导出文件的 `LYRICS` 标签（绝不修改原文件）。

### English
- **File-Backed Transcode & CUE Slice Cache (`/cache/transcode`)**:
  - CUE slices and transcoded streams now build atomically into `/cache/transcode/<fp>_<format>_<bitrate>.<ext>` and serve via `http.ServeContent` with exact `Content-Length` and `Accept-Ranges: bytes (206)`, enabling full seekbar support on Android ExoPlayer clients (Symfonium / SubsonicPlayer).
  - Added `MINI_SUBSONIC_TRANSCODE_CACHE_MAX_MB` (default `1024` MB; `0` disables caching) with concurrent build deduplication and automatic LRU eviction.
- **Online Lyrics Lookup (LRCLIB) & Fingerprint Cache (`/cache/lyrics`)**:
  - Added `MINI_SUBSONIC_ONLINE_LYRICS_ENABLED` (default `false`), `MINI_SUBSONIC_ONLINE_LYRICS_PROVIDER` (default `lrclib`), `MINI_SUBSONIC_LYRICS_CACHE_DIR` (default `/cache/lyrics`), and `MINI_SUBSONIC_LRCLIB_BASE_URL`.
  - Queries LRCLIB only when embedded tags, external `.lrc`, and local fingerprint cache all miss; includes concurrent deduplication, 7-day negative caching (`.miss`), bounded timeouts, and polite `User-Agent`, fully decoupled from audio streaming.
  - Smart fallback strips whitelisted version suffixes and `feat.` / `ft.` / `featuring` from titles/artists only after exact lookup misses, skips instrumentals, and ranks multiple candidates by closest duration (synced LRC within 5s, otherwise closest plain lyrics).
- **Online Lyrics Integration in `/rest/download`**:
  - When online lyrics are enabled, downloading single tracks or CUE slices without local lyrics automatically fetches from LRCLIB, caches on the server, and embeds the `LYRICS` tag in the downloaded file without modifying source media.

---

## v0.8.1 (2026-12-17)

### 中文
- **`user.db` 代理主键与四级自愈匹配**：
  - `user.db` 升级为内部不可变代理主键（`track_uid` / `album_uid` / `artist_uid`）加实体注册表（`user_tracks` / `user_albums` / `user_artists`），`library.db` 仅保存客观抽样内容指纹 `content_fp`（每文件 192KB 抽样哈希，CUE 分轨结合 `cue_index` 与起止时长派生）与可选 `mbid`。
  - 匹配按 `mbid` → `content_fp` → `(rel_path, cue_index)` → Unicode NFKC 规范化元数据 + 时长（±2s，仅唯一匹配时绑定）四级级联执行，并在路径移动或标签修改后自动自愈刷新信号，彻底消除同名曲/多碟/版本撞键与改标签断链问题。
- **`/rest/download` 自动嵌入歌词（`LYRICS` 标签）**：
  - 单轨文件下载时若同目录存在匹配的外置 `.lrc`，自动通过 `ffmpeg -c copy` 在临时文件中无损写入 `LYRICS` 标签后发送（不修改原文件）。
  - CUE 整轨切片导出（无损 FLAC / 有损流复制）时，自动将容器内匹配的 `*track%02d*lyrics*`（如 `Cue_track01_lyrics`）或外置 `.lrc` 写入 `LYRICS` 标签，并自动换算 `[offset:±ms]`。
- **网络切换平滑转码衔接（Smooth Switch）**：
  - 当移动设备在白名单 IP（如家庭 Wi-Fi）与非白名单 IP（如 4G/5G）间切换时，采用平滑方式切换：对 `Range > 0` 断点续传保持直出、为直出与转码分别输出独立强 `ETag` 防止缓存混写，并按 `(user, client, song_id)` 维护 5 分钟短时粘滞（兼容 Symfonium 多轨预缓存），确保已开始/预缓存曲目不断播、不错轨，后续新曲目自动切换为目标转码策略。

### English
- **Surrogate UID Registry & 4-Level Self-Healing in `user.db`**:
  - Upgraded `user.db` to immutable internal UIDs (`track_uid` / `album_uid` / `artist_uid`) backed by `user_tracks` / `user_albums` / `user_artists`; `library.db` stores only objective 192KB sampled content fingerprints (`content_fp`, plus CUE slice signatures) and optional `mbid`.
  - Matches tracks via `mbid` → `content_fp` → `(rel_path, cue_index)` → unique Unicode NFKC normalized metadata + duration (±2s) with automatic self-healing on path moves or tag edits, preventing key collisions and broken links.
- **Automatic `LYRICS` Embedding in `/rest/download`**:
  - Single-track downloads with a matching external `.lrc` are losslessly remuxed (`ffmpeg -c copy`) with the normalized `LYRICS` tag in a temporary copy (source files untouched).
  - CUE-split downloads embed matching container `*track%02d*lyrics*` tags (e.g. `Cue_track01_lyrics`) or external `.lrc` as `LYRICS` with `[offset:±ms]` normalized.
- **Smooth IP-Switch Handling**:
  - When mobile clients switch between whitelisted (Wi-Fi) and non-whitelisted (cellular) IPs, in-progress and pre-cached tracks finish smoothly via `Range > 0` direct continuation, distinct strong `ETag` isolation (`"raw-..."` vs `"tx-..."`), and a 5-minute per-`(user, client, song_id)` sticky session, while newly requested tracks switch cleanly to the new IP's transcoding policy.

---

## v0.8 (2026-12-17)

### 中文
- **独立 `user.db` 用户数据库（路径无关持久化）**：
  - 新增 `MINI_SUBSONIC_USER_DB_PATH`（默认与 `library.db` 同目录，即 `/data/user.db`），将用户数据与媒体库索引彻底解耦。
  - 所有用户数据（书签、收藏、评分、播放统计、歌单、播放队列）均以元数据四元组 `(title, album, artist, year)` 关联，移动文件路径、重命名文件或删除重建 `library.db` 后用户数据依然完整保留。
  - 启动时自动迁移旧版 `library.db` 中的历史书签数据。
- **完整用户交互与统计接口**：
  - **收藏与评分**：实现 `/rest/star(.view)`、`/rest/unstar(.view)`、`/rest/setRating(.view)`，升级 `getStarred` / `getStarred2` 真实返回收藏内容，并在各查询接口自动回填 `starred` 与 `userRating`。
  - **播放统计**：升级 `/rest/scrobble(.view)` 记录 `play_count`、`first_played_at`、`last_played_at`；响应自动回填 `playCount` 与 `played`；激活 `getAlbumList(2)` 的 `frequent` / `recent` / `highest` 排行及 `getTopSongs`。
  - **歌单管理**：实现 `getPlaylists`、`getPlaylist`、`createPlaylist`（含 `playlistId` 覆盖模式）、`updatePlaylist`、`deletePlaylist`。
  - **跨设备播放队列**：实现 `savePlayQueue` 与 `getPlayQueue`。
- **歌曲下载接口 (`/rest/download(.view)`)**：
  - 单轨文件直接返回原始音频（带 `Content-Disposition: attachment`）；无损整轨 CUE 分轨按起止时间切片导出为带单曲标签的 `.flac`；有损整轨 CUE 分轨通过 `ffmpeg -c:a copy` 无损流复制切片返回。
- **扫描器增强**：
  - **ID3v1 编码兼容**：针对仅含 ID3v1 且写入 GBK/GB18030 或 Shift-JIS 的老 MP3（`ffprobe` 输出含 `\uFFFD`），自动读取末尾 128 字节原始 `TAG` 并按 CJK 编码自动解码恢复。
  - **`.nomedia` 目录排除**：任意目录或其子目录下存在 `.nomedia` 文件时，扫描器自动跳过该目录及全部子目录。

### English
- **Separate `user.db` for Path-Independent User Data**:
  - Added `MINI_SUBSONIC_USER_DB_PATH` (defaults to `user.db` alongside `library.db`, i.e. `/data/user.db`), decoupling user state from the media library index.
  - Bookmarks, starred items, ratings, play statistics, playlists, and play queues are keyed by `(title, album, artist, year)`, surviving file moves, renames, and full `library.db` rebuilds.
  - Automatically migrates legacy bookmarks from older `library.db` files on startup.
- **Full User Interaction & Statistics APIs**:
  - **Starring & Ratings**: Implemented `/rest/star(.view)`, `/rest/unstar(.view)`, `/rest/setRating(.view)`, real `getStarred` / `getStarred2` responses, and `starred` / `userRating` enrichment across browse/search endpoints.
  - **Play Statistics**: `/rest/scrobble(.view)` records `play_count`, `first_played_at`, and `last_played_at`; enriches `playCount` / `played` on tracks and powers `getAlbumList(2)` (`frequent`, `recent`, `highest`) and `getTopSongs`.
  - **Playlists**: Implemented `getPlaylists`, `getPlaylist`, `createPlaylist` (including `playlistId` overwrite), `updatePlaylist`, and `deletePlaylist`.
  - **Cross-Device Play Queue**: Implemented `savePlayQueue` and `getPlayQueue`.
- **Download Endpoint (`/rest/download(.view)`)**:
  - Single-track files stream the original file as an attachment; lossless CUE tracks slice to tagged `.flac`; lossy CUE tracks slice via `ffmpeg -c:a copy`.
- **Scanner Enhancements**:
  - **ID3v1 Charset Fallback**: Automatically decodes garbled GBK/GB18030 or Shift-JIS ID3v1 tags from the trailing 128-byte `TAG` block on legacy MP3s.
  - **`.nomedia` Exclusion**: Directories containing a `.nomedia` file and all their subdirectories are skipped during scans.

---

## v0.7 (2026-12-17)

### 中文
- **封面指纹持久化（解决重扫封面错位）**：
  - `albums` 表新增 `cover_hash` 字段并基于封面路径生成稳定指纹 ID（`cv-<hash>`），同时用于 Subsonic `coverArt` ID 与 `cache/covers/` 缓存文件名（`cv_<hash>_<size>.jpg`）。
  - 媒体库重扫或重建 `library.db` 后，只要专辑封面文件路径未变，客户端缓存的封面 ID 与服务端完全一致，不再出现封面错位。
- **书签持久化与断点续播**：
  - 新增 SQLite `bookmarks` 表并实现 `/rest/createBookmark(.view)`、`/rest/deleteBookmark(.view)`、`/rest/getBookmarks(.view)` 接口。
  - 支持 Symfonium 等客户端保存和恢复播放进度，重启服务器后书签不丢失，并消除未处理接口的 `WARN` 日志。
- **内嵌 CUE 容器标签优先级与 `discNumber` 规范化**：
  - 对于多轨内嵌 CUE 的无损文件（`.tak` / `.flac` / `.wv` 等），容器标签（`disc`/`discnumber`、`album_artist`/`albumartist`/`album artist`、`album`、`date`/`year`/`tyer`/`tdrc`、`genre` 以及分轨 `cue_trackXX_title`/`cue_trackXX_artist`）优先级高于内嵌 CUE 解析出的同名元数据。
  - `discNumber` 遇到 `1/2`、`2/2` 等分数格式时仅提取并传输分子（`1`、`2`），不传输分母；同时支持解析 CUE 中的 `REM DISCNUMBER` 作为回退。
  - 升级 `scanSchemaVersion` 至 `6`，下次扫描自动重扫更新多碟专辑的 `discNumber` 与标签信息。

### English
- **Stable Cover Art Fingerprints**:
  - Added `cover_hash` column to `albums` and deterministic fingerprint IDs (`cv-<hash>`) used for both Subsonic `coverArt` IDs and `cache/covers/` filenames (`cv_<hash>_<size>.jpg`).
  - Rebuilding or rescanning `library.db` preserves identical cover IDs as long as cover file paths are unchanged, preventing client-side cover art mismatches.
- **SQLite-Persisted Bookmarks**:
  - Added `bookmarks` table and implemented `/rest/createBookmark(.view)`, `/rest/deleteBookmark(.view)`, and `/rest/getBookmarks(.view)`.
  - Enables cross-restart playback resume in clients such as Symfonium and removes unhandled-endpoint `WARN` logs.
- **Embedded CUE Container Tag Priority & `discNumber` Normalization**:
  - For embedded-CUE lossless files (`.tak`, `.flac`, `.wv`, etc.), container tags (`disc`/`discnumber`, `album_artist`/`albumartist`/`album artist`, `album`, `date`/`year`/`tyer`/`tdrc`, `genre`, and per-track `cue_trackXX_title`/`cue_trackXX_artist`) now take priority over metadata parsed from the embedded CUE sheet.
  - Parses fractional `discNumber` values like `1/2` or `2/2` as numerator-only (`1`, `2`), and supports `REM DISCNUMBER` in CUE sheets as fallback.
  - Bumped `scanSchemaVersion` to `6` so existing libraries automatically re-probe multi-disc metadata on the next scan.

---

## v0.6 (2026-12-16)

### 中文
- **完整歌词支持（内嵌 + 外部 `.lrc`）**：
  - 新增 `/rest/getLyrics(.view)` 与 OpenSubsonic `songLyrics` v1（`/rest/getLyricsBySongId(.view)`），支持同步时间轴与纯文本歌词。
  - 普通单曲优先读取音频内嵌 `LYRICS` 标签，未命中时回退查找同目录 `<title>.lrc` / `<音频文件名>.lrc`。
  - 内嵌 CUE 分轨曲目优先读取容器内精确匹配 `*track%02d*lyrics*` 的分轨歌词标签（如 `Cue_track01_lyrics`），未命中时回退查找同目录 `<title>.lrc`。
  - 自动根据 LRC 中的 `[offset:±ms]` 将所有时间戳换算为标准时间并移除 `[offset]` 标签，确保不支持 `offset` 的客户端也能精准同步；外部 `.lrc` 同样支持 UTF-8 / UTF-16 / Shift-JIS / GB18030 自动解码。

### English
- **Full Lyrics Support (Embedded + External `.lrc`)**:
  - Added `/rest/getLyrics(.view)` and OpenSubsonic `songLyrics` v1 (`/rest/getLyricsBySongId(.view)`) with synced and unsynced lyrics support.
  - Normal tracks check embedded `LYRICS` tags first, then fall back to `<title>.lrc` / `<audio_stem>.lrc`.
  - CUE-split tracks check container per-track `*track%02d*lyrics*` tags (e.g. `Cue_track01_lyrics`) first, then fall back to `<title>.lrc`.
  - Automatically normalizes LRC `[offset:±ms]` timestamps so clients without `[offset]` support stay in sync; external `.lrc` files support UTF-8 / UTF-16 / Shift-JIS / GB18030 auto-decoding.

---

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
