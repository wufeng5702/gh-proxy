# gh-proxy

面向 GitHub Release 产物的轻量下载代理，Go + [chi](https://github.com/go-chi/chi)，无前端页面。

## 功能

- 按 GitHub owner 过滤：`ALLOW_LIST` / `BLOCK_LIST`，精确、大小写不敏感匹配
  - `BLOCK_LIST` 命中一律拒绝（403），优先级最高
  - `ALLOW_LIST` 非空时为只允许模式；为空时仅受 `BLOCK_LIST` 约束
- 代理 GitHub Release 资产下载，流式转发，透传 `Range` 等请求头，支持断点续传与多线程下载
- 支持资产文件名中的 `@latest` 占位符，自动匹配最新正式 release 的实际资产名
- 无前端页面、无配置文件，全部通过环境变量配置

## 使用

代理地址 = 代理域名 + 原 GitHub Release 链接：

```
https://<代理域名>/https://github.com/wufeng5702/demonicmahjong-mod/releases/download/v0.7.3/DemonicMahjongMod.zip
```

仅支持以下路径（暂不支持仓库级过滤）：

- `/https://github.com/{owner}/{repo}/releases/download/{tag}/{asset}`
- `/https://github.com/{owner}/{repo}/releases/latest/download/{asset}`

省略 `https://`（如 `/github.com/...`）也可以。代理只通过 HTTPS 访问上游：`http://` 或省略协议的链接都会统一按 `https://` 处理。

### `@latest` 占位符

在 `/releases/latest/download/` 路径下，资产名中的 `@latest` 代表任意一段非空的实际资产名：

```
https://<代理域名>/https://github.com/wufeng5702/demonicmahjong-mod/releases/latest/download/DemonicMahjongMod-@latest.zip
```

若最新 release 的资产是 `DemonicMahjongMod-v0.7.3.zip`，上面的地址会解析并下载该资产（`@latest` 匹配到 `v0.7.3`，实际文件名是 `0.7.3` 也能匹配）。也支持 URL 编码写法 `%40latest`。

- 只有唯一匹配时才返回资产；无匹配返回 `404`，匹配多个返回 `409` 并列出候选文件名
- 查询结果按仓库缓存 10 分钟；未认证 GitHub API 限额为每小时 60 次，设置 `GITHUB_TOKEN` 可提高到 5000 次
- 资产名不含 `@latest` 的 `latest/download` 链接不调用 API，直接透传给 GitHub
- 模板需要保留足够的固定前后缀，例如 `app-@latest` 可能同时匹配 `app-1.0.zip` 和 `app-1.0.zip.sha256` 而返回 409，写成 `app-@latest.zip` 即可

## 配置

| 环境变量 | 默认值 | 说明 |
| --- | --- | --- |
| `LISTEN_ADDR` | `:8080` | 监听地址 |
| `ALLOW_LIST` | 空 | 逗号分隔的 GitHub owner；非空时仅允许这些 owner |
| `BLOCK_LIST` | 空 | 逗号分隔的 GitHub owner；命中即拒绝，优先于 `ALLOW_LIST` |
| `GITHUB_TOKEN` | 空 | GitHub API token，可选，用于提高 API 限额 |
| `SIZE_LIMIT` | `10737418240` | 上游 `Content-Length` 上限（字节），超出返回 `413` |

```bash
ALLOW_LIST=wufeng5702 GITHUB_TOKEN=ghp_xxx go run .
```

## 响应状态

| 状态码 | 含义 |
| --- | --- |
| `200` / `206` | 正常返回 / Range 部分内容 |
| `400` | 路径不是受支持的 GitHub Release 地址 |
| `403` | owner 不被允许 |
| `404` | `@latest` 模板在最新 release 中没有匹配资产 |
| `409` | `@latest` 模板匹配到多个资产，响应中列出候选 |
| `413` | 资产超过 `SIZE_LIMIT` |
| `502` | 请求 GitHub API 或上游下载失败 |

`/healthz` 返回 `ok`。

## 构建

```bash
go test ./...
go build -o gh-proxy .
docker build -t gh-proxy .
```

Docker Compose 示例见 [compose.yml](compose.yml)，按需修改环境变量后：

```bash
docker compose up -d
```

## 许可证

[MIT](LICENSE)

URL 形态参考了 [hunshcn/gh-proxy](https://github.com/hunshcn/gh-proxy) 与 [moeyy01/gh-proxy-go](https://github.com/moeyy01/gh-proxy-go)，代码为独立实现。
