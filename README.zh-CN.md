# 书库 (bookhub)

[English](README.md) | 简体中文

自托管的电子书与漫画库，管理方式像 Emby 管视频：书库就是磁盘上的文件夹，服务端扫描、监听变化，读取元数据和封面，按作品（系列 → 卷 → 话）、作者、书单组织，各设备同步阅读进度；也能在线找书，从多个来源下载后自动入库。网页和 iPhone App 共用一个阅读器。

```
iPhone App (Expo) ─┐
网页 (React)  ─────┼─HTTPS─► 书库服务端（Go 单文件，SQLite + FTS5，内嵌网页与阅读器）
KOReader / OPDS ───┘              ├─ 书库文件夹（本地，或 OpenList 远程存储）
                                  ├─ 在线来源：Z-Library（账号池）、Anna's Archive、LibGen、OPDS、MangaDex、包子漫画、
                                  │            磁力（Prowlarr 搜索 → qBittorrent 下载 → 入库）
                                  ├─ 推荐榜单：豆瓣读书、微信读书、Open Library、Bangumi、AniList（条目页「找资源」）
                                  ├─ 元数据：豆瓣、Open Library、Google Books、Wikidata / 维基百科（作者）
                                  └─ AI 助手 ──► agentd（共享的 Claude 运行时，可选）
```

## 功能

- **书库**：文件夹即书库，扫描与实时监听；EPUB、MOBI、AZW3、FB2、PDF、CBZ/CBR、TXT；同一本书的多个格式合为一本；回收站。
- **作品组织**：系列是作品，下面是整本 / 单行本（卷）/ 话，章节按卷分组；续作、前作、外传等关联作品；作者页带生平和创作时间线；按标签归纳的类型。
- **阅读器**：网页与 App 同一个；主题、字体、仿真翻页等多种翻页方式；漫画单页 / 双页 / 条漫；书签、划线、笔记；按字节范围读取，大文件不用等下载完。
- **找书与下载**：多个来源并行搜索，选一个版本下载，自动校验、补元数据、入库；Z-Library 多账号按每日额度轮换；磁力下载只取书籍文件，入库后清理种子。
- **推荐**：豆瓣 Top250 / 新书、微信读书飙升 / 热搜、Open Library 热门、Bangumi 与 AniList 漫画排行；从榜单条目一键在所有下载源里找资源。
- **分享**：免登录分享链接（书、系列、书单），可设有效期、密码、是否允许下载，分享管理里随时撤销。
- **AI 助手**（可选）：按阅读记录推荐、模糊描述找书、查书库与笔记、在线找书并下载入库、记住偏好；回答带书的卡片。
- **同步与兼容**：多设备阅读进度；OPDS 目录；KOReader 进度同步。
- **App**：iPhone，JS 改动走 OTA 热更新；离线缓存；系统分享面板。

## 目录

| 路径 | 内容 |
|---|---|
| `server/` | Go 服务端：一个二进制，内嵌网页与阅读器；`server/deploy/` 是部署脚本与 systemd / nginx 模板 |
| `web/` | React 单页网页 |
| `reader/` | 阅读器（网页 iframe 与 App WebView 共用） |
| `app/` | Expo SDK 58 iPhone App |
| `shared/` | 三端共用的 TypeScript 类型、API 客户端、阅读器协议 |
| `scripts/` | `dev.sh`（本地开发）、`instance.sh`（实例配置）、`ota.sh`、`release.sh`、`publish.sh`、冒烟与端到端测试 |
| `docs/` | 设计、API、阅读器、来源、AI、本地开发、部署提示词、fork 维护 |
| `Dockerfile`、`docker/` | 服务端镜像与 Compose 示例（[`docs/DOCKER.md`](docs/DOCKER.md)） |
| `.github/workflows/ios.yml` | GitHub Actions 编译未签名 IPA |
| `.github/workflows/docker.yml` | GitHub Actions 构建服务端镜像（amd64、arm64），发版时推到 GHCR |

## 部署

服务端有两种运行方式，网页和阅读器都内置在里面。

### Docker（最快）

每次发版都会发布 amd64 和 arm64 的镜像：`ghcr.io/genguzzz/bookhub`。

```bash
mkdir bookhub && cd bookhub
curl -fsSLO https://raw.githubusercontent.com/genguzzz/bookhub/main/docker/compose.yml
curl -fsSLO https://raw.githubusercontent.com/genguzzz/bookhub/main/docker/bookhub.env
mkdir -p data library/books library/comics
# 编辑 bookhub.env：把 BOOKHUB_BASE_URL 设成大家访问的地址
docker compose up -d
```

打开 `http://<主机>:8090`，第一次访问时创建管理员账号。在 设置 → 书库 添加 `/library/books` 和 `/library/comics`
两个书库（放进这两个文件夹的文件会自动扫描和同步），在管理后台（`/admin`）生成邀请码，注册必须有邀请码。`data/` 里是数据库和缓存，
记得备份。更新：`docker compose pull && docker compose up -d`。卷、权限、HTTPS、固定版本与回滚见 [`docs/DOCKER.md`](docs/DOCKER.md)。

### systemd 与 iPhone App

服务端是一个 Go 二进制，只需要 systemd（和一个反代）。iPhone App 的 bundle id 与服务器地址**编译时嵌进 IPA**，所以要用 App 的话：

1. **fork 本仓库**（保持公开，GitHub 的 macOS 编译对公开仓库免费），clone 自己的 fork；
2. 在仓库之外的实例目录 `~/.config/bookhub/` 配置自己的值，写入 fork 的 GitHub Secrets；
3. 用 fork 的 GitHub Actions 编译 IPA，自己签名安装或放进自己的软件源；
4. 以后从上游拉更新，部署服务端、推 OTA 或发新 IPA。

每个人的机器、网络、已有服务都不一样，所以部署引导是一份**给 AI 代理的提示词**：[`docs/DEPLOY_PROMPT.md`](docs/DEPLOY_PROMPT.md)。在你 fork 的仓库根目录启动 Claude Code（或其他能在你机器上执行命令的 AI 代理），把提示词整段贴给它：它先探测环境、给出方案等你确认，再部署服务端、配置来源（可选 Prowlarr + qBittorrent、FlareSolverr、agentd）、编译并分发 App。

只要服务端和网页的话，最短路径：

```bash
./scripts/instance.sh init              # 实例目录、提交前泄漏检查、upstream 远程
# 在 ~/.config/bookhub/instance.env 填 DEPLOY_HOST（ssh 目标）等
./server/deploy/deploy.sh --init        # 服务器上建目录、生成 .env、装 systemd（可选 nginx）
# 编辑服务器上的 .env：BOOKHUB_BASE_URL、书库路径、要用的来源
./server/deploy/deploy.sh               # 构建并部署，之后每次更新都跑它（--dry-run 看差异，--rollback 回滚）
```

打开网页，第一次访问时创建管理员账号，在 设置 → 书库 添加文件夹。

| 文档 | 内容 |
|---|---|
| [`docs/DOCKER.md`](docs/DOCKER.md) | 用 Docker 运行：卷、配置、HTTPS、更新与回滚 |
| [`docs/DEPLOY_PROMPT.md`](docs/DEPLOY_PROMPT.md) | 首次部署的提示词模板（按你的环境调整） |
| [`docs/UPSTREAM.md`](docs/UPSTREAM.md) | fork 维护：什么放配置、怎么从上游更新、怎么发自己的版本 |
| [`docs/DEV.md`](docs/DEV.md) | 本地开发：一条命令起全套、测试数据、端到端测试 |
| [`docs/DESIGN.md`](docs/DESIGN.md) · [`docs/API.md`](docs/API.md) · [`docs/READER.md`](docs/READER.md) · [`docs/SOURCES.md`](docs/SOURCES.md) · [`docs/AI.md`](docs/AI.md) | 架构与配置项、HTTP 接口、阅读器、各来源、AI 助手 |

## 实例配置、发布与更新

仓库里只有占位值（`books.example.com`、`com.example.bookhub` 等），**不需要也不应该改它们**。每套部署的个人值放在仓库之外：

| 位置 | 内容 |
|---|---|
| `~/.config/bookhub/instance.env` | bundle id、服务器地址、编译用的 fork、部署主机、软件源发布方式（模板 `instance.env.example`） |
| `~/.config/bookhub/secrets.env` | IPA 加密口令、管理员 API 令牌（推 OTA 用），chmod 600 |
| `~/.config/bookhub/private-patterns.txt` | 你的域名、主机名、IP 等，提交前自动检查文件、提交说明和提交身份 |
| `~/.config/bookhub/deploy/` | 可选：覆盖 `server/deploy/` 的 systemd 单元与 nginx 站点 |
| 服务器上的 `.env` | 服务端配置与各来源的账号、令牌（模板 `server/.env.example`，说明见 `docs/DESIGN.md` §2） |

```bash
./scripts/instance.sh check       # 查看配置与缺项
./scripts/instance.sh ci          # 写入 fork 的 GitHub Secrets / Variables
./server/deploy/deploy.sh         # 部署服务端
./scripts/ota.sh "说明"            # 只改 JS 时的热更新
./scripts/release.sh 0.2.0 "说明"  # 打 tag → fork 的 Actions 编译 IPA
./scripts/publish.sh 0.2.0 --out ~/Downloads   # 解密下载 IPA，或发布到你的软件源
```

## 注意

- 仓库不含作者的域名、地址和凭据；账号、令牌只放实例目录和服务器 `.env`，不要提交。
- 在线来源（Z-Library、Anna's Archive、LibGen、磁力等）是否可用、能否使用，取决于你所在地的法律和各站点条款，请自行判断并遵守；本项目不提供任何内容。
- 磁力下载会在运行 qBittorrent 的机器上做种，机房服务器请留意服务商的条款。
- AI 助手需要自己部署 [agentd](https://github.com/genguzzz/agentd) 并提供 Claude 凭据，模型请求的出口由你决定。
- 个人项目，按现状提供，不保证适配其他环境。

## 许可

MIT，见 [LICENSE](LICENSE)。
