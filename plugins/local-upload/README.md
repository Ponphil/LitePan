# 从服务器上传插件

“从服务器上传”是文件首页上传功能的一个来源：启用插件后，文件首页「上传」会出现「从服务器上传」页签。路径映射、文件浏览和上传任务仍由宿主 `internal/upload` / 本地上传接口负责；插件只管理目录映射，启停使用增强工具卡片上的插件开关。

- 权限：`local-upload.read`、`local-upload.write`
- 界面：`ui/index.html`，在宿主弹窗的 iframe 中通过 Open API 读写配置；账本式无头尾列表，新增/编辑/删除都在列表行内完成
- 配置：`local_upload_mappings`（标签名 + 容器内路径）
- 停用或卸载插件后，文件首页不再显示从服务器上传入口；已经创建的上传任务继续由宿主队列执行

## 构建

```bash
bash scripts/build-local-upload-lpp.sh
```

产物：`dist/1.0/local-upload-1.0.lpp`。插件只包含一段配置界面和四个平台的占位可执行文件，不包含上传逻辑。
