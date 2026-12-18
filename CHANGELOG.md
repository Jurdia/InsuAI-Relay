# 更新说明

本项目是基于上游 [mizaawa/ZakoProxyCLI](https://github.com/mizaawa/ZakoProxyCLI)
的二次开发：把上游 Rust 中转服务封装为 Android / KernelSU 模块。
每次采纳上游更新或发布新模块版本时，在这里记录上游版本、变更内容、
模块侧适配和备份点。

## v1.0.5 — 2026-12-18

- 上游版本：0.16.3（提交 `1186a5b`），源码镜像在 `upstream/`。
- 发布模块安装包 `zakoai-proxy-ksu-v1.0.5.zip`，修复此前 Release
  缺少 README 指向的安装包的问题。
- 新增维护文档 `docs/MAINTENANCE.md`，说明同步与发布流程。
- 备份点：分支 `backup/hosting-start-2026-12-18`（提交 `69a8041`）。
