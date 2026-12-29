# 垃圾清理插件

垃圾清理是官方插件 `local-cleanup` 1.0。界面在 `ui/index.html`，扫描规则、风险/默认选择、确认与清理编排都在插件内。

- 入口：增强工具页的「垃圾清理」插件卡，按钮「开始扫描」
- UI 通过 `litepan:tool` 调本插件 `cleanup` 工具：`action=scan` 生成报告，`action=cleanup` 按选中的 item 执行
- 权限：`local-resources.read`（本地资源事实）、`local-resources.delete`（受控删除）、`caches.invalidate`（缓存/FUSE 失效）、`databases.maintenance`（不透明数据库维护）
- 扫描覆盖：STRM 残留/空目录/系统杂项/失效刮削索引、上传/离线/备份恢复临时、历史日志、元数据/FUSE 缓存、数据库残留与 VACUUM
- 文件删除必须经宿主 `local-resources/grants` → commit 重验（根内路径、无 symlink、指纹、活跃占用）；数据库只接宿主不透明 key/固定动作
- 浏览器「视频海报草稿」项由当前浏览器 IndexedDB 读取和清除（与视频海报插件共用），共享 `data/tools` 不清理
- 宿主已删除 `spacecleanup` 与 `/cleanup/*`，清理不再需要主程序提供清理专用业务接口

## 构建

在仓库根执行：

```bash
bash scripts/build-local-cleanup-lpp.sh
```

脚本会先构建插件 UI，再生成 `dist/1.0/local-cleanup-1.0.lpp`，其中包含四个平台的可执行文件、manifest、logo、README 和 `ui/` 静态资源。
