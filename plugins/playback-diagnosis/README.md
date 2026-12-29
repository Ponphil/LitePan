# 播放诊断插件

这是 LitePan 的第一方只读插件，演示 `.lpp` 安装、权限授予和 JSON Lines 子进程协议。

## 协议

宿主通过 stdin 发送一行：

```json
{"type":"invoke","request_id":"...","tool":"playback-diagnosis","input":{"account_id":1,"file_id":"...","user_agent":"..."}}
```

插件通过 stdout 返回一行：

```json
{"type":"result","request_id":"...","result":{"ok":true,"title":"播放诊断","summary":"探测通过 · 302 直链","items":[]}}
```

stderr 写日志。宿主注入 `LITEPAN_API_BASE_URL` 和 `LITEPAN_PLUGIN_TOKEN`，插件只通过
`/api/open/v1` 访问宿主数据。权限仅为 `playback.read`。

选文件后 UI 调 `playback/describe` 取得 `default_user_agent`（驱动要求的 UA，驱动未给则浏览器 UA）填入 UA 框；修改后诊断会带 `override_user_agent: true` 强制使用用户 UA，未修改时保留驱动 UA。诊断流程（HEAD→403/405/501 时用 `GET Range: bytes=0-0` 复核、判因和结果文案）在插件内，宿主只提供 `playback/describe` 和 `playback/request` 两个通用能力。manifest 的 `author` 为 `ponphil`。
文件输入声明 `file_filter: "media"`，宿主使用公共 FolderPickerModal 的文件模式：左侧账号栏、右侧目录与媒体文件列表，点击文件即可选择并回填账号和文件；非媒体文件隐藏，媒体扩展名取系统 STRM 默认扩展名。

## 界面

插件自带 `ui/index.html`（manifest `ui` 字段，`ui_size: "md"` 保持 620px 弹窗宽度）。界面通过宿主通用消息桥工作：

- `litepan:pick-file` 打开公共 `FolderPickerModal` 选择账号和媒体文件
- `litepan:tool` 调用本插件的 `playback-diagnosis` 工具
- `litepan:resize` 上报高度，界面样式和布局都在插件包内

## 构建 `.lpp`

在仓库根执行：

```bash
bash scripts/build-playback-diagnosis-lpp.sh
```

脚本先构建插件 UI，再生成 `dist/1.0/playback-diagnosis-1.0.lpp`，包含四个平台的可执行文件、manifest、logo、README 和 `ui/` 静态资源。

`logo.png` 是可选图标（PNG，≤256 KiB）；有则插件卡片和安装弹窗使用它，否则使用名称首字的渐变图标。
