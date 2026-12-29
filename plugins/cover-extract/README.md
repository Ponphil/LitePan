# 视频海报生成插件

把原有的视频海报生成工具迁入 `.lpp`。界面由插件包里的 `ui/` 提供，宿主负责
iframe 弹窗与权限桥；取帧用的 FFmpeg 也随插件包分发，不再运行时在线安装。

- 权限：`accounts.read`、`files.read`、`files.stream`（Range 读取视频）、`files.upload`（上传 `poster.jpg`）
- 界面：`ui/index.html`，由 `ui_bare` 使用原界面自己的顶栏与圆角
- 逻辑：插件可执行文件通过宿主 `files/content` 读取视频、用 FFmpeg 取帧；合成海报经 `files/upload` 写回网盘
- 共享 FFmpeg：优先使用 `data/tools/ffmpeg`，没有时才从当前插件包解压到该位置；字幕查找插件也复用它，不再各自解压一份。`data/tools` 可持久化，垃圾清理不会扫描或删除它
- 文件首页右键的「生成视频海报」入口已取消，改为在插件界面内选择账号和视频
- 待处理影片、候选帧、片名和逐文件样式草稿保存在浏览器 IndexedDB 中；关闭弹窗或刷新页面后恢复，点「清空」时清除，草稿不会写回网盘

## 发布包

正式版一个 `.lpp` 就够用：

```text
dist/1.0/cover-extract-1.0.lpp
```

这个文件同时包含 Linux amd64 和 Linux arm64 的可执行文件与各自的 FFmpeg 压缩包；LitePan 宿主和插件按当前运行架构自动选择，不需要用户区分版本或 Docker 架构。整个包约 58 MB，低于 64 MiB 上传上限。官方 LitePan 只发布 Docker/Linux 版，所以不再发布 macOS 包。

## 构建

在仓库根执行：

```bash
bash scripts/build-cover-extract-lpp.sh
```

默认构建上述 Linux 通用包（同时支持 linux-amd64、linux-arm64）。

Mac 开发机如果要在本地原生运行验证，可以生成不进发布目录的测试包：

```bash
bash scripts/build-cover-extract-lpp.sh darwin-arm64
```

输出 `dist/1.0/dev/cover-extract-1.0-darwin-arm64.lpp`；英特尔 Mac 可把参数换成 `darwin-amd64`。`dist/1.0/dev/` 仅用于开发验证，不是发布物。
