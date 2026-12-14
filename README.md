# maccms_spider

`maccms_spider` 是一个 Go 实现的漫画/小说/短剧采集工具，当前采集源版本由 `api.cj_url` 配置，例如 `https://xjmh1.com/v221`。

项目支持：

- 初始化 MySQL 表结构
- 分页采集漫画和小说
- 采集单本漫画/小说
- 采集指定章节
- 通过 HTTP 接口触发外部采集
- 通过 OpenAPI 查询本地分类、作品、章节和已下载内容
- 采集短剧（PP短剧、xjmh VIP 免费视频、黄果短剧），经 `/api/provide/vod` 输出给 MacCMS 视频模块

## 环境要求

- Go 1.26+
- MySQL

## 快速开始

生成配置文件：

```bash
go run . create
```

编辑 `config.json`，配置 MySQL 连接信息和采集源信息。不要把真实密码提交到代码仓库。

初始化数据库表：

```bash
go run . init
```

启动采集调度：

```bash
go run . start
```

启动 HTTP 接口服务：

```bash
go run . serve
```

默认监听地址为 `:8080`。

启动对外开放查询接口服务：

```bash
go run . openapi
```

默认监听地址为 `:8081`。

## 命令说明

```text
go run . create              生成 config.json 配置文件
go run . init                根据 config.json 初始化 MySQL 表
go run . start               根据 config.json 启动采集调度
go run . serve               启动 HTTP 采集接口服务
go run . openapi             启动对外开放查询接口服务
go run . strip-cover-urls    将库中 cover_url 从「public_prefix + 路径」还原为仅存储路径（一次性迁移）
go run . migrate-drama       将旧版按漫画（comic）入库的 PP短剧 迁移为短剧（drama，默认预览，加 -apply 执行）
```

### strip-cover-urls（封面 URL 还原）

若历史数据中 `xjmh_book.cover_url` / `xjmh_chapter.cover_url` 存成了完整公网地址（`storage.local.public_prefix` + 存储路径），可用本命令写回为仅存储路径，与当前采集逻辑一致。

- 使用 `config.json` 里的 `storage.local.public_prefix`；也可用 `-public-prefix` 覆盖（例如旧域名已换）。
- 建议先 **`go run . strip-cover-urls -dry-run`** 预览将要修改的行，确认无误后再去掉 `-dry-run` 执行更新。
- 代码侧序列化函数：`storage.CoverURLToStorePath(publicPrefix, coverURL)`（内部等价于对公网前缀做 `StripPublicPrefix`）。

```bash
go run . strip-cover-urls -dry-run
go run . strip-cover-urls
go run . strip-cover-urls -config /path/to/config.json -public-prefix "https://旧域名"
```

## 配置说明

`go run . create` 会生成 `config.json`，主要配置项如下：

```json
{
  "mysql": {
    "host": "127.0.0.1",
    "port": 3306,
    "user": "root",
    "password": "",
    "database": "maccms_spider",
    "charset": "utf8mb4",
    "parse_time": true
  },
  "api": {
    "cj_url": "",
    "cj_user_name": "",
    "cj_pwd": "",
    "backup_urls": [],
    "timeout_secs": 30
  },
  "spider": {
    "chapter_page_size": 100,
    "fetch_chapters": true
  },
  "storage": {
    "type": "local",
    "async_workers": 2,
    "queue_size": 1000,
    "local": {
      "root": "data/uploads",
      "public_prefix": "",
      "max_bytes": 20971520
    },
    "cloud": {
      "provider": "",
      "bucket": "",
      "endpoint": ""
    }
  },
  "server": {
    "addr": ":8080"
  },
  "openapi": {
    "addr": ":8081",
    "page_size": 20,
    "max_page_size": 200
  }
}
```

字段说明：

- `mysql`: MySQL 连接配置。
- `api.cj_url`: 主采集源地址；需要配置到接口版本根路径，例如 `https://xjmh1.com/v221`。代码里的请求路径不再包含 `/v220` 或 `/v221`。
- `api.cj_user_name`: 采集源登录账号。
- `api.cj_pwd`: 采集源登录密码。
- `api.backup_urls`: 主采集源失败后的备用地址列表；需要和 `api.cj_url` 一样包含接口版本路径，例如 `https://example.com/v221`。
- `api.timeout_secs`: HTTP 请求超时时间。
- `spider.chapter_page_size`: 章节分页大小。
- `spider.fetch_chapters`: 是否采集章节。
- `storage.type`: 资源保存方式，当前支持 `local`；`cloud` 为预留配置，暂未实现。
- `storage.async_workers`: 异步封面下载 worker 数量。
- `storage.queue_size`: 异步封面下载队列长度，队列满时采集继续并打印错误。
- `storage.local.root`: 本地资源保存根目录。
- `storage.local.public_prefix`: 对外访问前缀（如 `http://127.0.0.1:8081`）。**不入库**：数据库中的 `cover_url`、`content` 等始终保存为基于 `storage.local.root` 的文件路径（如 `data/uploads/covers/book/...`）。OpenAPI（如 `manga_pic`、`art_pic`、漫画章节的 `manga_chapter_content` / `manga_play_url` 内嵌路径）在返回 JSON 时用该前缀拼成完整 URL。
  - 未配置 `public_prefix` 时，接口返回的路径段与库中一致（无前缀拼接）。
- OpenAPI 静态文件：`GET /files/data/uploads/...`；为兼容旧链接，也支持 `GET /data/uploads/...`（需与 `storage.local.root` 一致）。
- `storage.local.max_bytes`: 单个封面文件最大下载字节数。
- `server.addr`: HTTP 服务监听地址。
- `openapi.addr`: 对外开放查询接口监听地址。
- `openapi.page_size`: 作品查询默认分页大小。
- `openapi.max_page_size`: 章节查询最大分页大小。

## HTTP 接口

### 内部采集接口

启动服务：

```bash
go run . serve
```

### POST /collect

采集单本或指定章节。

请求体：

```json
{
  "type": "comic",
  "book_id": "book-id",
  "chapter_id": "chapter-id"
}
```

参数：

- `type`: 必填，支持 `comic` 和 `novel`。
- `book_id`: 必填，漫画或小说 ID。
- `chapter_id`: 可选。

行为：

- `chapter_id` 为空：重新采集整部漫画或小说，包括详情和全部章节。
- `chapter_id` 不为空：只采集指定章节。

示例：采集整部小说

```bash
curl -X POST http://127.0.0.1:8080/collect \
  -H 'Content-Type: application/json' \
  -d '{"type":"novel","book_id":"book-id"}'
```

示例：采集漫画指定章节

```bash
curl -X POST http://127.0.0.1:8080/collect \
  -H 'Content-Type: application/json' \
  -d '{"type":"comic","book_id":"book-id","chapter_id":"chapter-id"}'
```

成功响应：

```json
{"success":true}
```

失败响应：

```json
{"success":false,"message":"error message"}
```

### 对外开放查询接口

与 **MacCMS10** 入库/采集字段对齐：`code`/`msg` 包络；分类为 `class[].type_id`/`type_name`；作品列表为 `page`/`pagecount`/`limit`/`total`/`list`；`type=comic` 时 `list` 内为 `manga_*` 字段，`type=novel` 时为 `art_*` 字段；章节接口根级含 `manga_play_from`/`manga_play_url`（全本拼接），`list` 内为 `manga_chapter_*`。错误 JSON 为 `{"code":数字,"msg":"说明"}`。

启动服务：

```bash
go run . openapi
```

默认监听 `openapi.addr`，和 `serve` 的 `server.addr` 分开。

请求访问日志会输出到控制台，每个请求一行：

```text
[OpenAPI] method=GET path=/doc.html status=200 duration=1ms remote=127.0.0.1:12345
```

代码分层：

- `internal/openapi/controller`: HTTP 路由、参数校验、状态码和 JSON 输出。
- `internal/openapi/model`: 请求体、响应体和数据结构。
- `internal/openapi/repository`: 本地 MySQL 查询和本地文件路径解析。

#### GET /doc.html

查看 OpenAPI HTML 接口文档。

示例：

```text
http://127.0.0.1:8081/doc.html
```

#### GET /api/provide/manga

按你要求新增的路径格式（漫画）：

- `ac`: 可选，`list` 或 `detail`，默认 `list`
- `pg`: 可选，页码，默认 `1`
- `t`: 可选，分类 ID
- `wd`: 可选，关键字，按标题模糊过滤
- `h`: 可选，最近 N 小时更新（正整数）
- `ids`: 可选，逗号分隔作品 ID

示例：

```bash
curl 'http://127.0.0.1:8081/api/provide/manga/?ac=list&pg=1'
curl 'http://127.0.0.1:8081/api/provide/manga/?ac=detail&pg=1'
```

#### GET /api/provide/art

按你要求新增的路径格式（小说/文章）：

- `ac`: 可选，`list` 或 `detail`，默认 `list`
- `pg`: 可选，页码，默认 `1`
- `t`: 可选，分类 ID
- `wd`: 可选，关键字，按标题模糊过滤
- `h`: 可选，最近 N 小时更新（正整数）
- `ids`: 可选，逗号分隔作品 ID

示例：

```bash
curl 'http://127.0.0.1:8081/api/provide/art/?ac=list&pg=1'
curl 'http://127.0.0.1:8081/api/provide/art/?ac=detail&pg=1'
```

## 当前采集流程

漫画和小说列表走 `base_url` 配置的接口版本，代码中的请求路径不包含版本号：

```text
/index/searchCategory  列表分页
/user/chapter_list_page  章节分页
/user/chapter            章节详情
```

类型分发：

- `comic` 和 `novel` 都入库到 `xjmh_book`，通过 `type` 区分。
- 每个作品采集后按 `book_id` 分页采章节，入库到 `xjmh_chapter`。

`go run . start` 启动后会立即执行一次增量采集，然后常驻运行。后续每天凌晨 `1:00` 继续执行增量采集；如果上一轮采集仍在运行，本次定时任务会跳过。

启动采集执行顺序：

```text
1. 写入采集启动日志
2. 尝试获取分类配置并保存分类
3. 分页增量采集漫画，本地不存在或章节数变化时补采缺失章节
4. 分页增量采集小说，本地不存在或章节数变化时补采缺失章节
5. 写入采集完成日志
```

后续增量采集规则：

```text
1. 本地已完结作品不再采集，xjmh_book.source_status：0未完结，1已完结
2. 本地不存在的作品会保存作品并采集章节
3. 本地未完结且源站本次返回已完结时，更新作品状态并补采本地缺失章节
4. 本地存在且源站 chapterCount 增大时，更新作品并补采本地缺失章节
5. 本地存在且 chapterCount 未变化时，更新作品基础信息并跳过章节
6. 增量采集不再按连续无变化数量提前停止翻页
```

## PP短剧采集源（api.source=ppdrama）

除默认的 xjmh 漫画/小说源外，支持采集 PP短剧（如 `https://www.cfdstu.cc:7788`）。通过 `api.source` 切换，未配置时默认为 `xjmh`，原有采集行为不变。

**与 xjmh 同时采集**：保持 `api` 下的 xjmh 配置不变，在 `api.ppdrama` 中填写 `cj_url` 即可。`start` 会同时运行两个源（任一源出错只记录日志，不影响另一个）；`serve` 中 xjmh 监听 `server.addr`，PP短剧监听 `api.ppdrama.server_addr`（默认 `:8082`）。`recollect-*` 仅作用于 xjmh。

```json
"api": {
  "cj_url": "https://xjmh.example.com/v221",
  "cj_user_name": "...",
  "cj_pwd": "...",
  "backup_urls": ["..."],
  "timeout_secs": 30,
  "ppdrama": {
    "cj_url": "https://www.cfdstu.cc:7788",
    "backup_urls": [],
    "server_addr": ":8082",
    "channel_id": "102"
  }
}
```

也可以设置 `api.source=ppdrama` 仅采集 PP短剧（此时使用 `api.cj_url` / `api.backup_urls`）：

```json
"api": {
  "source": "ppdrama",
  "cj_url": "https://www.cfdstu.cc:7788",
  "backup_urls": [],
  "timeout_secs": 30,
  "ppdrama": {
    "sign_key": "L09oo_9oR#^pakik",
    "bundle_id": "com.drama.h5.dj77",
    "channel_id": "102",
    "device_id": "",
    "page_size": 30
  }
}
```

- 无需 `cj_user_name` / `cj_pwd`：以游客设备登录（`/s-d/users/deviceLogin`），会话失效时自动重新登录。
- `ppdrama.*` 取自站点前端 JS，站点更新密钥时在此调整；缺省字段使用内置默认值。`device_id` 为空时每次启动随机生成（需以 `H5-` 开头、至少 6 位）。
- 接口请求体为 AES-128-CBC（ZeroPadding）加密 JSON + MD5 签名，响应 `data` 同样加密；封面图片为字节翻转混淆，下载时自动还原。

接口：

```text
/s-d/users/appConfig           题材列表
/s-d/content/filterVideo       短剧分页（pageNo 从 0 开始）
/s-d/content/queryDramaDetail  短剧详情与剧集列表
```

入库映射（与漫画/小说共用同一套表，按 `type=drama` 入库，经 OpenAPI `/api/provide/vod` 输出；旧版本按 `type=comic` 入库的数据用 `migrate-drama` 迁移，见下文「短剧」）：

- `xjmh_category`：题材，`id` 与 `category_name` 均为题材名。
- `xjmh_book`：短剧，`id=vod_id`、`title=vod_name`、`chapter_count=totalEpisodes`、`read_count=vod_hits`、`vip_free`=无需金币（会员可看）、`source_status`=完结 1 / 连载 0、`category_id`=题材名、`source_cover_url=vod_pic`。
- `xjmh_chapter`：剧集，`id=episodeId`、`sequence` 为剧集顺序、`chapter_name` 为「预告」/「第N集」、`need_gold` 1 免费 / 2 付费 / 3 会员免费、`source_content` 为源站下发的播放地址 JSON（`[{"playUrl":"...m3u8","rztName":"1080P"}]`），`content` 为首选播放地址（m3u8），OpenAPI 的 `vod_play_url` 据此拼成 `预告$https://...m3u8#第1集$...`。
- 源站只对免费剧集（通常为预告或第 1 集）下发播放地址，付费剧集 `source_content` / `content` 为空；不下载视频文件。

`start`（首轮增量 + 每天 1:00 增量）、`serve`（`POST /collect`，`type` 传 `drama`，旧值 `comic` 仍兼容）的用法与 xjmh 源一致；增量规则同上（本地已完结短剧跳过，新增短剧或集数增加时补采缺失剧集）。`recollect-comics` / `recollect-novels` 仅适用于 xjmh 源。

```bash
curl -X POST http://127.0.0.1:8080/collect \
  -H 'Content-Type: application/json' \
  -d '{"type":"drama","book_id":"232"}'
```

## 短剧（type=drama）

短剧与漫画（`comic`）、小说（`novel`）共用 `xjmh_book` / `xjmh_chapter` / `xjmh_category`，`type=drama`；简介、标签、演员、时长存于 `xjmh_drama_meta`（升级后执行一次 `go run . init` 建表，已有表不受影响）。三个来源的 ID 互不冲突：PP短剧 为纯数字、xjmh 为 24 位十六进制 ObjectId、黄果短剧带 `hg2_` 前缀（已下线的旧站为 `hg_`）、黄果短剧官网标签页带 `hgt_` 前缀、星夜资源站带 `xye_` 前缀。

| 来源 | 采集范围 | 播放地址 |
|------|----------|----------|
| PP短剧（`api.ppdrama`） | 全部有可播放剧集的短剧（付费剧集源站不下发地址，不入库） | 固定地址，直接输出 |
| xjmh（`api.drama.xjmh`） | `video` / `cartoon` 类型中 **VIP 免费** 的视频，每个视频为单集短剧；付费视频账号无法播放，不采集 | 带签名约 1 小时过期，经 OpenAPI 代理 |
| 黄果短剧（`api.drama.huangguo`） | 栏目 成人短剧（`/duanju/`）、成人漫剧（`/manju/`），列表页 + 详情页，抓取遵守 robots.txt 与每站点 2 秒间隔 | 带签名会过期，经 OpenAPI 代理 |
| 黄果短剧官网（`api.drama.huangguo_tags`） | 配置的标签页（如 `https://huangguo.com/tags/guoguonvshen`）中的作品，只保存官网开放（免费）的剧集；数据取自页面内嵌的 Next.js 数据，抓取遵守 robots.txt 与每站点 2 秒间隔 | 不带签名，经 OpenAPI 代理（按 `media_url` 拼接），**只在 `/api/provide/huangguo/vod` 输出** |
| 星夜资源站（`api.drama.xyezy`） | MacCMS 资源站采集接口 `/api.php/provide/vod/?ac=detail` 中的全部分类（屏蔽分类除外），遵守 robots.txt 与站点要求的每次请求 5 秒间隔 | 固定 m3u8 地址，直接输出，**只在 `/api/provide/xyezy/vod` 输出** |

黄果站点的 AI换脸（`/ai-huanlian/`）、AI魔改（`/ai-mogai/`）栏目为真实人物的深度伪造色情内容，不支持采集，配置这两个栏目会直接报错；标题、简介或标签涉及真实明星（换脸、明星、女星及具体人名）的短剧也始终跳过，不受 `exclude_keywords` 影响。

配置：

```json
"api": {
  "drama": {
    "exclude_keywords": ["萝莉", "未成年", "高中", "JK"],
    "xjmh": { "enabled": true, "types": ["video", "cartoon"] },
    "huangguo": { "url": "https://4f3f.mxzbixqd.cc", "sections": ["/duanju/", "/manju/"], "max_pages": 0 },
    "huangguo_tags": { "urls": ["https://huangguo.com/tags/guoguonvshen"], "max_pages": 0 },
    "xyezy": { "url": "https://xyezy.com", "max_pages": 0 }
  }
},
"openapi": { "vod_play_from": "dplayer" }
```

- `exclude_keywords`：标题、标签或简介命中任一关键词（不区分大小写）的短剧不入库，对三个来源都生效。省略时使用内置默认列表（过滤疑似涉及未成年人的内容）；显式写 `[]` 表示不过滤。
- `xjmh.enabled`：缺省启用（主源为 xjmh 时随 `start` 一起采集）；`types` 缺省 `video`、`cartoon`。
- `huangguo.url`：为空时不采集；可填会跳转到当前域名的入口地址。`sections` 缺省为上表两个栏目；`max_pages` 为每栏目每轮最多翻页数，0 为不限。黄果短剧与其他来源并发采集，`serve` 的 `/collect` 不支持黄果短剧单部采集。
- `huangguo_tags.urls`：黄果短剧官网标签页完整地址，为空时不采集；每个标签为一个分类（ID 为 `hgt_{标签}`，名称取页面标题），同一作品出现在多个标签时归入第一个。`max_pages` 为每标签每轮最多翻页数，0 为不限。`media_url`（播放 m3u8 的接口域名，缺省 `https://dqsibjrdsxx5r.cloudfront.net`）与 `image_url`（封面域名，缺省 `https://zzzznnn.lkkwip.cn`）取自站点前端，站点换线路时在配置中覆盖。封面经异或混淆，下载时自动还原。演员署名与真实明星同名（如 倪妮）的作品始终跳过。
- `openapi.vod_hidden_id_prefixes`：暂停输出的短剧来源（作品/分类 ID 前缀），例如 `["hg2_"]`。命中的短剧和分类不再出现在 `/api/provide/vod`、`/api/provide/huangguo/vod` 与 `/api/provide/xyezy/vod`，数据和采集不受影响；删除该项并重启 openapi 即恢复。用于源站播放不可用时，避免 MacCMS 继续导入无法播放的短剧（MacCMS 已导入的需在 MacCMS 侧另行隐藏）。
- `xyezy.url`：星夜资源站地址，为空时不采集；按该站点的 `/api.php/provide/vod/` 接口采集，每个源站分类为一个分类（ID 为 `xye_{type_id}`）。进程启动后首轮翻阅全部接口页，之后每轮只取上一轮以来更新的作品（接口 `h=` 参数）。`max_pages` 为每轮最多翻页数（每页 30 部），0 为不限。萝莉少女（疑似未成年人）、换脸明星（真实人物深度伪造）、偷拍偷窥、网曝吃瓜（未经同意传播）分类始终不采集，标题、标签或简介命中这些关键词的作品也始终跳过，不受 `exclude_keywords` 影响。站点播放来源为 `xyem3u8`，地址为普通 m3u8，`openapi.vod_play_from` 保持 `dplayer` 即可播放。
- `openapi.vod_play_from`：`vod_play_from` 输出值，需与 MacCMS 后台「播放器」编码一致，缺省 `dplayer`（MacCMS 自带，支持 m3u8）。

### GET /api/provide/vod

MacCMS 视频采集接口（`vod_*` 字段），参数与 `/api/provide/manga` 相同：`ac`（`list` / `detail`，兼容 `videolist`）、`pg`、`t`、`wd`、`h`、`ids`。`ac=detail` 输出 `vod_play_url`、`vod_content`、`vod_tag`、`vod_actor`、`vod_duration`。

```bash
curl 'http://127.0.0.1:8081/api/provide/vod/?ac=list&pg=1'
curl 'http://127.0.0.1:8081/api/provide/vod/?ac=detail&ids=283,hg2_2913'
```

在 MacCMS 后台「采集 → 自定义资源」中添加该地址，资源类型选「视频」、接口类型选 JSON。

该接口不包含黄果短剧官网（`hgt_` 前缀）与星夜资源站（`xye_` 前缀）的内容，这两个来源见下方单独接口。

### GET /api/provide/huangguo/vod

黄果短剧官网（`api.drama.huangguo_tags`）内容的单独采集接口，参数与返回格式与 `/api/provide/vod` 完全相同，只返回 `hgt_` 前缀的作品与分类。在 MacCMS 中作为另一个自定义资源添加即可。

```bash
curl 'http://127.0.0.1:8081/api/provide/huangguo/vod/?ac=list&pg=1'
curl 'http://127.0.0.1:8081/api/provide/huangguo/vod/?ac=detail&ids=hgt_6acb5db1bc28aa7e48532b8d'
```

### GET /api/provide/xyezy/vod

星夜资源站（`api.drama.xyezy`）内容的单独采集接口，参数与返回格式与 `/api/provide/vod` 完全相同，只返回 `xye_` 前缀的作品与分类。在 MacCMS 中作为另一个自定义资源添加即可。

```bash
curl 'http://127.0.0.1:8081/api/provide/xyezy/vod/?ac=list&pg=1'
curl 'http://127.0.0.1:8081/api/provide/xyezy/vod/?ac=detail&ids=xye_38609'
```

### GET /play/drama/{chapter_id}.m3u8

播放地址会过期的剧集（xjmh、黄果短剧）在 `vod_play_url` 中输出为 `{storage.local.public_prefix}/play/drama/{chapter_id}.m3u8`。播放时 OpenAPI 向源站换取新签名地址并 302 跳转（源站 m3u8 允许跨域，播放器直接从源站拉流，不经过本服务转发视频）：

- 解析结果缓存（xjmh 10 分钟、黄果 3 分钟），首次解析约需数秒。
- xjmh 使用 `api.cj_user_name` / `api.cj_pwd` 登录，账号需为 VIP；黄果使用 `api.drama.huangguo.url`。未配置对应来源时返回 503，源站失败返回 502。
- `storage.local.public_prefix` 必须是 MacCMS 访客浏览器能访问的 OpenAPI 地址，否则代理地址无法播放。

### migrate-drama（PP短剧 迁移）

旧版本把 PP短剧 按 `type=comic` 入库并经 `/api/provide/manga` 输出。升级后 PP短剧 按 `type=drama` 入库，历史数据需迁移一次（分类、短剧、剧集中纯数字 ID 的 comic 行改为 drama；本地封面路径与 type 无关）：

```bash
go run . migrate-drama          # 预览
go run . migrate-drama -apply   # 执行（先停止采集服务）
```

迁移后这些短剧只在 `/api/provide/vod` 输出，MacCMS 中已从漫画接口导入的条目不再更新，可在 MacCMS 中删除后从视频接口重新采集。

## 目录结构

```text
main.go                    程序入口
sql/init.sql               数据库表结构
internal/cmd               命令行入口
internal/config            配置加载和默认配置
internal/db                数据库连接和 SQL 初始化
internal/http              对外 HTTP 接口
internal/spider            采集核心逻辑
internal/spider/xjmh_source.go  xjmh1.com 采集源流程
internal/spider/comic.go        漫画入库和漫画章节逻辑
internal/spider/novel.go        小说入库和小说章节逻辑
internal/spider/drama.go        短剧入库公共逻辑（过滤、作品/剧集/扩展信息）
internal/spider/xjmh_drama.go   xjmh VIP 免费视频采集
internal/spider/huangguo_drama.go  黄果短剧采集
internal/spider/huangguo_tags_drama.go  黄果短剧官网标签页采集（含封面还原、播放地址拼接）
internal/spider/xyezy_drama.go  星夜资源站（MacCMS 资源站接口）采集
internal/spider/drama_resolver.go  过期播放地址解析（xjmh、黄果短剧）
internal/dramaplay             播放引用与解析缓存
```

## 测试

运行全部测试：

```bash
go test ./... -count=1
```

如果当前环境不允许写默认 Go build cache，可以指定缓存目录：

```bash
GOCACHE=/private/tmp/maccms_spider_go_cache go test ./... -count=1
```

## 封面存储

`storage.cover_storage` 控制封面写入方式（默认 `local`）：

| 值 | 行为 |
|----|------|
| `local` | 异步下载封面到 `storage.local.root`；`cover_url` 始终为本地文件路径（不含 `public_prefix`） |
| `remote` | 不下载封面；`cover_url` 直接写入源站完整 URL（相对路径会按 `api.cj_url` / 备用域名解析） |

两种模式都会把源站原始值写入 `source_cover_url`。

### 本地下载（`cover_storage: "local"`）

采集作品和漫画章节时会异步下载封面，下载任务不阻塞采集主流程：

- `xjmh_book.source_cover_url` 保存源站封面地址，下载成功后 `xjmh_book.cover_url` 写入带 `storage.local.root` 的本地路径。
- `xjmh_chapter.source_cover_url` 保存源站章节封面地址；只有漫画章节会下载封面，下载成功后写入带 `storage.local.root` 的本地路径到 `xjmh_chapter.cover_url`。
- 小说章节当前不下载封面。
- 漫画内容图片和小说正文下载后，`xjmh_chapter.content` 同样写入基于 `root` 的路径；对外 URL 由 OpenAPI 使用 `public_prefix` 生成。
- 本地默认保存并写库为 `data/uploads/covers/book/...` 和 `data/uploads/covers/chapter/...`。
- 配置为 `cloud` 时会返回明确的未实现错误，不会静默假装上传成功。

## 注意事项

- 当前只下载作品封面和漫画章节封面，章节内容保存的是源站返回的文本或图片 URL JSON。
- `config.json` 可能包含数据库密码，不应提交真实生产配置。
- HTTP 接口没有鉴权；如果部署到公网，应在反向代理或上层服务增加访问控制。
