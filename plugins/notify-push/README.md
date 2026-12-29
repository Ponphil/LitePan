# 多渠道消息推送（notify-push）

LitePan 官方多渠道消息推送插件，通过宿主 `NotificationSink` 扩展点异步接收通知，不常驻后台进程。

## 配置方式

配置和发送记录保存在 `data/plugins/notify-push/data/state.json`，升级和普通卸载保留。彻底移除密钥时请勾选「同时删除插件配置及数据」。

- 每个推送平台只保留一份配置，可直接修改参数和推送范围并启用或停用

## 支持渠道

- **Bark**：填写推送地址（如 `https://api.day.app/你的Key`）
- **Telegram**：填写 Bot Token 与 Chat ID，可选自定义反代域名
- **企业微信**：填写群机器人 Webhook URL
- **飞书**：填写机器人 Webhook URL，可选签名校验 Secret
- **Webhook**：填写任意 HTTP POST 地址，可选自定义鉴权 Header

## 推送范围

- **异常与账号失效告警**（默认开启）：自动过滤常规 `info`，仅推送需要关注的故障、告警和账号恢复
- **自动化规则主动通知**（默认开启）：配合自动联动「发送通知」动作使用
- **媒体整理与离线下载完成**（默认关闭）：按需开启
