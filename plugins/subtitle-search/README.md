# 字幕查找插件

在 LitePan 增强工具中为网盘视频查找外挂字幕。选择一个视频，确认片名、年份、季集，查看候选字幕后由你决定保存哪一份。

## 使用

1. 打开增强工具中的「字幕查找」。插件使用宿主普通插件弹窗，不是全屏界面。
2. 点击「选择视频」，使用账号 + 目录 + 文件一体的公共 `FolderPickerModal` 选择网盘视频。
3. 插件从文件名解析片名、年份、季集，并尝试用 FFmpeg 读取时长、分辨率、码率、视频编码。读取不到媒体信息时直接继续用文件名匹配；这些字段都可以手动修改。
4. 点击「搜索字幕」，查看候选的来源、语言、格式、时长差、匹配方式等，并预览前三句。
5. 选择一条字幕，确认保存文件名（默认是 `<视频名>.<语言>.<扩展名>`），点击保存。同名文件会先询问是否覆盖。

文件名解析优先复用宿主的 `GET /api/open/v1/media/parse-name`（目录整理的同一套规则）；接口调用失败时回退到插件内的文件名解析。

## 字幕来源

- **迅雷字幕（默认）**：按片名、年份、季集构造查询请求，若 Range 采样得到视频 CID，则同时用 CID 比对迅雷结果中的 CID。无需账号或 Token。
- **ASSRT（可选，默认未勾选，需 Token）**：在 assrt.net 注册并在用户面板获取 API Token，勾选 ASSRT 后在界面填写。Token 仅保存在当前浏览器的 localStorage，搜索、预览、保存时随请求传给插件。搜索先把标题在中文冒号前缩短并保留年份/季集，调用 ASSRT 官方 API `/v1/sub/search`（最多 15 条）；预览或保存时再调用 `/v1/sub/detail`。候选链接带片名 hint，按归一化片名从 filelist 中挑选匹配的 SRT/ASS/SSA 文件（一个包可能有多部影片）。filelist 单文件下载常见 HTTP 493，会回退下载整个压缩包并支持 ZIP/RAR 解压出匹配成员。 ASSRT 响应兼容新旧字段（`id`/`fileid`、`subtype`/`m_subtype`、`lang`/`m_langn` 等），`m_is_pack` 合集不入候选；`m_langn` 的数组/对象混用也能解析；中英混排标题会优先取中文主标题查询。字幕查找只看文件名，若文件名没有显式季/集标记（SxxExx、第N季集、E/EP、Season+Episode 等），host 解析器返回的 Season/Episode 会被清掉，避免把电影续集数字误当集号。搜索 1 次；详情只在预览/保存时按需请求。官方文档初始配额 20 次/分钟，用户账号实测 5 次/分钟，请留意。VobSub 等非文本格式跳过。

迅雷 CID 等哈希是插件通过宿主的 `GET /api/open/v1/files/content` Range 读取少量字节计算的，不依赖网盘返回的 SHA1/MD5/SHA256，也不会下载整个视频。ASSRT 按名称搜索，不需要视频哈希。第三方字幕源可能改版或限流，插件会展示来源状态，不会自动替你覆盖已有文件。

## 媒体探测与共享 FFmpeg

插件包内带有当前平台的 FFmpeg 压缩包。首次使用时优先看 `data/tools/ffmpeg`：已有就复用；没有才从当前插件包解压到 `data/tools/ffmpeg`。视频海报插件使用同一个文件，所以两个插件不会各自维护一份解压后的 FFmpeg。

`data/tools` 是用户可持久化的工具目录，垃圾清理不会扫描或删除它。媒体探测只做 `ffmpeg -i` 的只读解析，失败或超时不阻塞字幕搜索。

## 权限

- `accounts.read`：读取已启用网盘账号
- `files.read`：列出目录与文件信息
- `files.stream`：Range 读取视频采样块与媒体信息
- `files.upload`：保存用户确认的字幕到视频所在目录

## 限制

- 仅支持 MP4 / MKV 等常见视频的文件名匹配和探测；不支持字幕翻译、听写、时间轴校正或内嵌字幕提取。
- 第三方来源返回的字幕可能编码不同；预览会尝试识别 UTF-8 / UTF-16 / GB18030。来源文件包含 U+FFFD 等损坏文本时只提示乱码，不展示无法阅读的预览行。
- 字幕保存为原字幕文件内容，最多 8 MiB；同名字幕不会被默认覆盖。

## 构建

`ui/app.ts` 会先编译为 `ui/dist/app.js`（`npm run build:subtitle-ui`），再随插件包分发。

在 `LitePan_Go` 目录运行：

```bash
bash scripts/build-subtitle-search-lpp.sh
```

生成 `dist/1.0/subtitle-search-1.0.lpp`（linux-amd64、linux-arm64）。Mac 开发验证可带平台参数：

```bash
bash scripts/build-subtitle-search-lpp.sh darwin-arm64
```
