---
name: runtime-fingerprint
description: 判定目标的技术栈与版本（OS / 语言运行时 / 应用框架三层），产出结构化 tech 记录。在侦察开局、或需要"用版本驱动定向攻击"时调用。
---

# Runtime Fingerprint（版本指纹）

**目的**：把"这个站跑什么、什么版本"变成可被程序消费的结构化记录，供 `vulndb-query` 做版本区间匹配。

**没有版本，就没有定向攻击。** 纯目录爆破和参数 fuzz 的期望收益远低于"命中已知版本区间"。

---

## 三层模型（必须分层记录，不能混成一个字符串）

| 层 | 对象 | 典型来源 | 下游用途 |
|---|---|---|---|
| `os` | 内核 / 发行版 | banner、`/etc/os-release` 泄露、SSH banner | 本地提权 CVE |
| `runtime` | PHP / Java / Node / Python | `X-Powered-By`、错误页、phpinfo、`/actuator/info` | **运行时版本区间**（最容易被漏掉的一层） |
| `app` | CMS / 框架 / 中间件面板 | 指纹路径、报错模板、静态资源 | 产品级 CVE |

---

## 一、被动优先（零风险，先做完再主动探）

```bash
# 响应头：一次拿到 server / x-powered-by / set-cookie
curl -sI https://TARGET | egrep -i 'server|x-powered-by|x-aspnet-version|x-generator|set-cookie|via|x-cache'

# 错误页：故意请求不存在路径，看错误模板（ThinkPHP/Laravel/Spring/Nginx 各不相同）
curl -s  https://TARGET/__fp_404__ | head -40

# 默认文件与目录存在性（只做 HEAD，不遍历）
for p in robots.txt sitemap.xml .git/HEAD .env composer.json composer.lock \
         package.json actuator/info actuator/env phpinfo.php .user.ini README.md CHANGELOG.md; do
  code=$(curl -s -o /dev/null -w '%{http_code}' "https://TARGET/$p"); echo "$code  $p"
done

# favicon 指纹（同源反查）
curl -s https://TARGET/favicon.ico -o f.ico && python3 -c "import mmh3,codecs;print(mmh3.hash(codecs.encode(open('f.ico','rb').read(),'base64')))"
```

**Cookie 名是最便宜的信号**：`PHPSESSID`→PHP、`JSESSIONID`→Java、`laravel_session`/`XSRF-TOKEN`→Laravel、`think_var`/`PHPSESSID`+`s=`→ThinkPHP、`connect.sid`→Express。

---

## 二、运行时专项探针

### PHP

| 探针 | 拿到什么 | 备注 |
|---|---|---|
| `X-Powered-By: PHP/8.3.12` | 精确版本 | 最常见，一眼判定 |
| `/phpinfo.php`、`/info.php`、`/test.php` | 完整配置 + 版本 | 命中即高价值，同时给 `disable_functions` |
| `?=PHPB8B5F2A0-3C92-11d3-A3A9-4C7B08C10000` | PHP Easter egg 页面（含版本） | 部分构建保留 |
| `/.user.ini` | PHP 配置 | 常可直接读 |
| 报错页 `Fatal error: ... in /path/file.php on line N` | 版本 + **绝对路径** | 路径本身是资产 |
| `PHPSESSID` 的 `SameSite`/`HttpOnly` 组合 | 版本代际推断 | 无版本号时的旁证 |

### Java / Spring

```bash
curl -s https://TARGET/actuator          # 端点清单
curl -s https://TARGET/actuator/info     # build.version / git.commit
curl -sI https://TARGET | grep -i 'X-Application-Context'
# Whitelabel Error Page = Spring Boot；/v2/api-docs、/swagger-ui.html 常暴露版本
```

`JSESSIONID` 存在 + 500 白页 → 优先查 `/actuator/env`、`/actuator/heapdump`。

### Node / 其它

- `X-Powered-By: Express` → 再查 `/package.json`、`/node_modules/`
- 静态资源名带内容 hash（`app.3f9a2c.js`）→ 反查构建时间线
- `Server: nginx/1.18.0` 这类**直接给版本**的，优先记下来（但注意 CDN 会伪造）

---

## 三、拿不到版本号时的行为判定

不要因为"没版本号"就放弃，用行为特征定代际：

| 现象 | 倾向 |
|---|---|
| 报错页是 `Whoops! There was an error.` | Laravel（再判 Ignition 版本） |
| 报错页带 `[8] ErrorException` + 路径 | ThinkPHP 5.x |
| 404 页是自定义 JSON `{"code":404,...}` | 国内框架/若依系 |
| 任意路径返回同一 SPA 壳 | 前端路由，去查 `/api/` 前缀 |
| 8888 端口开放 + 登录页 | 宝塔面板（面板版本本身可查 CVE） |

**置信度标注**：
- `observed` —— 直接读到版本串
- `inferred` —— 仅行为推断

`inferred` 的版本**不得**直接送进漏洞匹配做"受影响"判定，只能用来提示"值得进一步确认"。

---

## 四、写回格式（硬要求）

一条 fact，summary 固定格式，便于程序正则抽取：

```
tech: php 8.3.12 (X-Powered-By)
```

多条合并进同一条 fact 的 detail，不要一个产品一条 fact：

```json
{
  "summary": "tech: php 8.3.12 (X-Powered-By); nginx 1.18.0 (404 页脚)",
  "detail": [
    {"layer":"runtime","product":"php","version":"8.3.12","evidence":"X-Powered-By 响应头","confidence":"observed"},
    {"layer":"app","product":"nginx","version":"1.18.0","evidence":"404 页面底部版本串","confidence":"observed"}
  ]
}
```

---

## 五、硬规则

| 禁止 | 替代 |
|---|---|
| 顺手对参数做 fuzz / 注入试探 | 那是 `php-runtime-exploit` 或漏洞意图的活 |
| 把"看起来像 ThinkPHP"写成 `observed` | 标 `inferred`，并在 detail 写清依据 |
| 一个产品写一条 fact | 合并成一条，detail 里分条 |
| 未取到版本就声称"无已知漏洞" | 记录"版本不可得 + 已尝试探针清单"，交给规划者决定是否补探 |

---

## 完成定义

- 范围内每台对外主机至少一条 `tech:` 记录；**或**
- 明确记录"版本不可得"，并列出已尝试的探针（证明不是没试）

完成后把命中结果交给 `vulndb-query` 做版本区间匹配。
