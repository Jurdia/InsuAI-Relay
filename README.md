# InsuAI-Relay

KernelSU 模块源码 + 上游源码镜像仓库。模块名仍是 **ZakoAI Proxy**，模块 ID 仍是 `zakoai_proxy`。

## 目录

```text
module/                     KernelSU 模块源码（脚本、WebUI、module.prop）
tools/zako-ctl/             Go 看护/自动更新工具源码
patches/0001-android-dns.patch
upstream/                   上游 mizaawa/ZakoProxyCLI 源码快照
UPSTREAM_VERSION            当前镜像的上游版本
UPSTREAM_COMMIT             当前镜像的上游提交
UPSTREAM_SYNCED_AT          最近同步时间
scripts/build-binary-from-mirror.sh
scripts/package.sh
.github/workflows/sync-upstream.yml
.github/workflows/release-module.yml
```

## 12 小时同步

`sync-upstream.yml` 每 12 小时（UTC 00:00 / 12:00）执行：

1. clone 上游 `mizaawa/ZakoProxyCLI` 最新源码；
2. 复制到 `upstream/`；
3. 更新 `UPSTREAM_VERSION` / `UPSTREAM_COMMIT` / `UPSTREAM_SYNCED_AT`；
4. 有变化就提交并推送；
5. 从 `upstream/` 镜像构建 `zakoai-proxy` + `console`；
6. 发布到固定 Release `module-latest` 的 `binary.json` 和二进制 zip。

上游不可用时，workflow 会保留现有 `upstream/` 镜像并继续用镜像构建，不会清空备份。

## 第一次使用

1. 新建公开仓库 `InsuAI-Relay`。
2. 把本目录推到仓库。
3. Settings → Actions → General → Workflow permissions 选 **Read and write permissions**。
4. Actions → **sync-upstream** → Run workflow。
5. Releases → `module-latest` 应包含：
   - `zakoai-proxy-binary-*.zip`
   - `binary.json`

## 模块安装/更新

模块 v1.0.5 已内置默认更新源：

```text
https://github.com/Jurdia/InsuAI-Relay/releases/download/module-latest/binary.json
```

安装 v1.0.5 后，自动更新默认开启。上游镜像更新后：

- 模块只替换 `bin/zakoai-proxy` 和 `console/`；
- `zako-ctl`、模块脚本、`module.prop`、WebUI 不重打；
- 失败自动回滚。

## 本地构建

需要 Rust 1.99、Node 22、Go 1.22、patch、zip、musl 工具链。

```bash
./scripts/build-binary-from-mirror.sh
# 再按 release-module.yml 的步骤构建 ctl + module zip
```

## 上游删库

`upstream/` 是已提交的源码镜像。上游删库后：

- 手机仍可从本仓库 `module-latest` 下载最后一次发布的二进制；
- workflow 的 clone 失败时会使用现有 `upstream/` 镜像继续构建；
- 不会再有新的上游提交，除非你自己更新 `upstream/`。

## 版本

当前模块 **v1.0.5**。手动修改模块时递增 v1.0.6、v1.0.7……
