package controller

const docHTML = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>maccms_spider OpenAPI 接口文档</title>
  <style>
    :root {
      color-scheme: light;
      --bg: #f7f8fa;
      --panel: #ffffff;
      --text: #1f2933;
      --muted: #65758b;
      --border: #d7dde5;
      --accent: #176b87;
      --code: #0f1720;
    }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      background: var(--bg);
      color: var(--text);
      font: 15px/1.6 -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif;
    }
    main {
      max-width: 1100px;
      margin: 0 auto;
      padding: 32px 20px 56px;
    }
    h1, h2, h3, h4 { line-height: 1.25; margin: 0; }
    h1 { font-size: 30px; }
    h2 { font-size: 22px; margin-top: 36px; }
    h3 { font-size: 17px; margin-top: 22px; }
    h4 { font-size: 15px; margin-top: 16px; color: var(--text); }
    p { margin: 10px 0 0; color: var(--muted); }
    ul { margin: 8px 0 0; padding-left: 22px; color: var(--muted); }
    li { margin: 4px 0; }
    section {
      background: var(--panel);
      border: 1px solid var(--border);
      border-radius: 8px;
      margin-top: 18px;
      padding: 20px;
    }
    table {
      width: 100%;
      border-collapse: collapse;
      margin-top: 12px;
      font-size: 14px;
    }
    th, td {
      border-bottom: 1px solid var(--border);
      padding: 9px 8px;
      text-align: left;
      vertical-align: top;
    }
    th { color: var(--muted); font-weight: 600; }
    code, pre {
      font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      font-size: 13px;
    }
    code {
      background: #eef3f7;
      border-radius: 4px;
      padding: 2px 5px;
    }
    pre {
      background: var(--code);
      color: #eef6ff;
      border-radius: 6px;
      overflow: auto;
      padding: 14px;
      margin: 12px 0 0;
    }
    .method {
      display: inline-block;
      min-width: 46px;
      color: #fff;
      background: var(--accent);
      border-radius: 4px;
      padding: 1px 7px;
      text-align: center;
      font-weight: 700;
      font-size: 12px;
    }
    .path { font-weight: 700; }
    .note { font-size: 13px; border-left: 3px solid var(--accent); padding-left: 12px; margin-top: 12px; color: var(--muted); }
  </style>
</head>
<body>
<main>
  <h1>maccms_spider OpenAPI 接口文档</h1>
  <p>使用 <code>go run . openapi</code> 启动本服务；默认监听地址见 <code>config.json</code> 中 <code>openapi.addr</code>（一般为 <code>:8081</code>）。接口为<strong>只读</strong>：查询本地 MySQL，并通过配置的存储根目录提供静态文件。</p>
  <p>返回体字段命名与分页结构与 <strong>MacCMS10</strong> 远程采集 / 站外入库约定一致：外层 <code>code</code> / <code>msg</code>；列表为 <code>page</code>、<code>pagecount</code>、<code>limit</code>、<code>total</code>、<code>list</code>；分类为 <code>class</code>。漫画列表项为 <code>manga_*</code> 字段。</p>

  <section>
    <h2>通用约定</h2>
    <ul>
      <li><strong>成功</strong>：HTTP 200，且 JSON 中 <code>"code": 1</code>（适用接口）。</li>
      <li><strong>ID 类型</strong>：列表里的 <code>manga_id</code>、<code>type_id</code> 均为<strong>字符串</strong>（源站 / 爬虫侧 ID）。MacCMS 的 <code>Collect::manga_data</code> 需将 <code>type_id</code> 映射为本站整数分类；入库时会丢弃远程 <code>manga_id</code>。</li>
      <li><strong>列表与详情</strong>：通过 <code>ac=list</code> / <code>ac=detail</code> 切换；<code>detail</code> 会补充更完整字段（如漫画播放串）。</li>
    </ul>
  </section>

  <section>
    <h2>错误返回</h2>
    <p>错误时返回 JSON：<code>{"code": 数字, "msg": "说明"}</code>。HTTP 状态码表示协议层结果。</p>
    <table>
      <thead><tr><th>HTTP</th><th><code>code</code></th><th>常见原因</th></tr></thead>
      <tbody>
        <tr><td>400</td><td>1001</td><td>JSON 无效、缺少 <code>type</code> / <code>book_id</code>、筛选参数非法、书籍类型推断冲突等。</td></tr>
        <tr><td>404</td><td>1002</td><td>章节查询时未找到对应书籍。</td></tr>
        <tr><td>405</td><td>1003</td><td>HTTP 方法不允许。</td></tr>
        <tr><td>500</td><td>1999</td><td>数据库或其它内部错误。</td></tr>
      </tbody>
    </table>
  </section>

  <section>
    <h2><span class="method">GET</span> <span class="path">/api/provide/manga</span></h2>
    <p>兼容你提供的路径格式：<code>/api/provide/manga/?ac=list</code> 与 <code>ac=detail</code>。返回结构为 <code>code/msg/page/pagecount/limit/total/list/class</code>，其中 <code>list[]</code> 为 <code>manga_*</code> 字段。</p>
    <h3>请求参数</h3>
    <table>
      <thead><tr><th>参数</th><th>必填</th><th>说明</th></tr></thead>
      <tbody>
        <tr><td><code>ac</code></td><td>否</td><td><code>list</code> 或 <code>detail</code>，默认 <code>list</code>。</td></tr>
        <tr><td><code>pg</code></td><td>否</td><td>页码，默认 <code>1</code>。</td></tr>
        <tr><td><code>t</code></td><td>否</td><td>分类 ID。</td></tr>
        <tr><td><code>wd</code></td><td>否</td><td>关键字，按标题模糊过滤。</td></tr>
        <tr><td><code>h</code></td><td>否</td><td>最近 N 小时更新，按 <code>update_time</code> 过滤（正整数）。</td></tr>
        <tr><td><code>ids</code></td><td>否</td><td>逗号分隔作品 ID。</td></tr>
      </tbody>
    </table>
    <h3>说明</h3>
    <p><code>ac=detail</code> 时会补充 <code>manga_play_from</code> / <code>manga_play_url</code>（全本章节拼接）。</p>
    <pre>curl 'http://127.0.0.1:8081/api/provide/manga/?ac=list&pg=1'</pre>
    <pre>curl 'http://127.0.0.1:8081/api/provide/manga/?ac=detail&pg=1'</pre>
  </section>

  <section>
    <h2><span class="method">GET</span> <span class="path">/api/provide/art</span></h2>
    <p>小说（<code>type=novel</code>）MacCMS10 文章采集接口。返回 <code>art_*</code> 字段；<code>ac=detail</code> 时 <code>art_title</code> / <code>art_note</code> / <code>art_content</code> 以 <code>$$$</code> 拼接各章节。</p>
    <h3>请求参数</h3>
    <p>与 <code>/api/provide/manga</code> 相同：<code>ac</code>、<code>pg</code>、<code>t</code>、<code>wd</code>、<code>h</code>、<code>ids</code>。</p>
    <h3>list 项字段</h3>
    <p><code>art_id</code>、<code>art_name</code>、<code>type_id</code>、<code>type_name</code>、<code>art_en</code>、<code>art_time</code>、<code>art_remarks</code>、<code>art_pic</code>、<code>art_from</code>、<code>art_score</code> 等。</p>
    <pre>curl 'http://127.0.0.1:8081/api/provide/art/?ac=list&pg=1'</pre>
    <pre>curl 'http://127.0.0.1:8081/api/provide/art/?ac=detail&pg=1'</pre>
    <p class="note">可在 <code>config.json</code> 的 <code>openapi.expose_provide_art</code> 设为 <code>false</code> 关闭本接口。</p>
  </section>
</main>
</body>
</html>`
