# mini-subsonic

轻量级个人 **Subsonic / OpenSubsonic** 兼容音乐后端服务，基于 **Go + SQLite (WAL) + FFmpeg** 构建，专为 NAS / WSL / 家庭服务器设计。

## 核心功能与特色

- **标准 Subsonic / OpenSubsonic 协议兼容**
  - 支持 `Supersonic`、`Feishin`、`Symfonium`、`Amperfy` 等主流客户端，默认 XML 并支持 `f=json` / `f=jsonp`，同时兼容 `/rest/<name>` 与 `/rest/<name>.view`。
  - 实现 `ping`、`getLicense`、`getOpenSubsonicExtensions`、`getMusicFolders`、`getIndexes`、`getArtists`、`getArtist`、`getAlbum`、`getAlbumList2`、`getSong`、`search3`、`getCoverArt`、`stream`、`startScan`、`getScanStatus`。
  - 支持标准 Subsonic Token (`t+s`) / 明文密码校验，以及 LAN/VPN 免密模式（仅校验用户名 `u`）。

- **多格式音频与无损 CUE 整轨拆轨**
  - 原生支持 `.mp3`、`.m4a`（AAC / ALAC）、`.aac`、`.opus`、`.flac`、`.tak`（TAK 2.x）、`.wv`（WavPack）、`.ape`、`.tta`。
  - **内嵌 CUE（`CUESHEET`）解析**：通过 `MINI_SUBSONIC_EMBEDDED_CUE_FORMATS` 按需配置（默认 `tak,flac,wv`），按 `INDEX 01`（75fps）精确切分起止时间，跳过 `INDEX 00` pregap 避免串轨。
  - **外部 CUE 按需回退**：默认关闭（`MINI_SUBSONIC_READ_EXTERNAL_CUE=false`），从不主动扫描 `.cue`；开启后仅在无损文件既无内嵌 CUE 又无标签时，按 `<去扩展名>.cue` → `<含扩展名>.cue` 顺序匹配并校验 `FILE` 一致性。
  - **防脏数据入库**：严格忽略 `.log`、`.m3u`、`.txt`、`.mht` 等非音频文件；无标签且无可用 CUE 的无损整轨、缺失 `title` 标签的有损文件均自动跳过。

- **智能转码与本地网络白名单**
  - 支持 `lossless`（仅无损转码）、`all`（全部转码）、`none`（不转码）三种策略，首选 `opus`（`audio/ogg`），未知格式自动回退 `mp3`（`audio/mpeg`），可自定义默认码率（如 `128` / `160` kbps）。
  - **不转码白名单（`MINI_SUBSONIC_TRANSCODE_WHITELIST`）**：支持逗号分隔的 IP 与 CIDR 网段，命中白名单的本地客户端普通格式直接原文件直出（支持 `Range 206`），整轨 CUE/TAK 按无损 `flac` 切片传输。
  - 客户端断开或切歌时通过 `exec.CommandContext` 立即回收 `ffmpeg` 子进程，避免残留。

- **高性能媒体库扫描与持久化**
  - **全量 / 增量自动切换**：空库首次启动自动全量扫描；非空库自动增量扫描（按目录对比 `mtime`、`size` 与封面变化，无变更目录零写入直接跳过）；并发 `ffprobe` 工作池 + 按目录短事务提交，扫描期间不阻塞客户端查询。
  - **封面索引与缓存**：优先匹配目录内大小写不敏感的 `cover.*` / `folder.*`，无外部封面时自动提取音频内嵌 `attached_pic`，按源文件指纹缓存至 `/cache/covers/`（含 `singleflight` 并发去重）。
  - **结构化日志**：基于 `log/slog` 同时输出至 `stdout` 与按天滚动的日志文件（`mini-subsonic-YYYY-MM-DD.log`）。

---

## 目录结构

- `cmd/mini-subsonic/` — CLI 入口（`serve` / `scan`）
- `internal/config/` — 配置加载、环境变量与 IP/CIDR 白名单解析
- `internal/db/` — SQLite (WAL) 建表、索引与仓储查询
- `internal/logger/` — 按天滚动的结构化日志器
- `internal/scanner/` — 并发扫描器、内嵌/外部 CUE 解析与封面探测
- `internal/subsonic/` — Subsonic / OpenSubsonic REST 接口、封面缓存与流式转码
- `config/config.example.toml` — TOML 配置示例
- `Dockerfile` / `docker-compose.yml` — 多阶段静态构建与容器编排

---

## Docker 部署

### 1. 准备目录与挂载
修改 `docker-compose.yml` 中的媒体库只读挂载路径（`:/music:ro`）与持久化目录：

```yaml
volumes:
  - /path/to/your/music:/music:ro
  - ./data:/data
  - ./cache:/cache
  - ./logs:/logs
```

### 2. 构建并启动

```bash
docker compose up -d --build
```

查看实时日志：

```bash
docker compose logs -f mini-subsonic
```

### 3. 手动触发扫描
全新空库启动时会自动在后台触发首次全量扫描；如需手动触发扫描：

```bash
docker compose exec mini-subsonic mini-subsonic scan
```

或直接在客户端（如 Supersonic）中点击“扫描媒体库”（调用 `startScan` 接口）。如需从零强制全量重扫，可执行 `docker compose down` 后删除 `data/library.db*` 再 `docker compose up -d`。

---

## 环境变量说明

| 变量名 | 容器默认值 | 说明 |
|---|---|---|
| `TZ` | `Asia/Shanghai` | 容器时区 |
| `MINI_SUBSONIC_LISTEN` | `0.0.0.0:34533` | HTTP 监听地址 |
| `MINI_SUBSONIC_MEDIA_ROOT` | `/music` | 媒体库根目录（只读） |
| `MINI_SUBSONIC_SCAN_INTERVAL` | `6h` | 自动周期扫描间隔（如 `6h`、`30m`，设为 `0` 关闭） |
| `MINI_SUBSONIC_EMBEDDED_CUE_FORMATS` | `tak,flac,wv` | 检查内嵌 `CUESHEET` 的无损格式（逗号分隔，空值禁用；FFmpeg 兼容良好：`tak`、`flac`、`wv`、`ape`、`tta`） |
| `MINI_SUBSONIC_READ_EXTERNAL_CUE` | `false` | 设为 `true` 时，对既无内嵌 CUE 又无标签的无损文件按 `<去扩展名>.cue` → `<含扩展名>.cue` 匹配外部 CUE |
| `MINI_SUBSONIC_DB_PATH` | `/data/library.db` | SQLite 数据库路径（WAL 模式） |
| `MINI_SUBSONIC_COVER_CACHE_DIR` | `/cache/covers` | 封面缓存目录 |
| `MINI_SUBSONIC_TRANSCODE_CACHE_DIR` | `/cache/transcode` | 转码缓存目录 |
| `MINI_SUBSONIC_LOG_DIR` | `/logs` | 持久化日志目录 |
| `MINI_SUBSONIC_LOG_LEVEL` | `info` | 日志级别：`debug`、`info`、`warn`、`error` |
| `MINI_SUBSONIC_USERNAME` | `admin` | Subsonic 用户名 |
| `MINI_SUBSONIC_PASSWORD` | `""` | Subsonic 密码（留空为 LAN/VPN 免密模式，仅校验 `u`） |
| `MINI_SUBSONIC_TRANSCODE_MODE` | `lossless` | 转码策略：`lossless`（仅无损）、`all`（全部）、`none`（不转码） |
| `MINI_SUBSONIC_TRANSCODE_FORMAT` | `opus` | 首选目标格式：`opus`（`audio/ogg`）或 `mp3`（`audio/mpeg`） |
| `MINI_SUBSONIC_TRANSCODE_BITRATE` | `128` | 默认转码码率（kbps） |
| `MINI_SUBSONIC_TRANSCODE_WHITELIST` | `""` | 不转码 IP/CIDR 白名单（逗号分隔，命中后直出或无损 `flac` 切片） |

---

## 本地编译运行

```bash
CGO_ENABLED=0 go build -o bin/mini-subsonic ./cmd/mini-subsonic
./bin/mini-subsonic scan
./bin/mini-subsonic serve
```
