<a name="readme-top"></a>

<div align="center">

<img src="docs/pictures/banner.png" alt="LitePan" width="100%">

<br>

<a href="https://www.litepan.top"><img src="https://img.shields.io/badge/官网文档-www.litepan.top-6C63FF?style=for-the-badge&labelColor=1B1B2F" alt="官网文档"></a>
&nbsp;
<a href="https://space.bilibili.com/1501989416"><img src="https://img.shields.io/badge/Bilibili-交流与演示-00A1D6?style=for-the-badge&logo=bilibili&logoColor=white&labelColor=1B1B2F" alt="Bilibili"></a>
&nbsp;
<a href="https://hub.docker.com/r/ponphil/litepan"><img src="https://img.shields.io/badge/Docker-ponphil%2Flitepan-2496ED?style=for-the-badge&logo=docker&logoColor=white&labelColor=1B1B2F" alt="Docker"></a>


[![docker-pulls][docker-pulls-shield]][docker-url]
[![version][version-shield]][docker-url]
[![license][license-shield]][license-url]

</div>

<br>

LitePan 是一款适合在 NAS 上自部署的网盘聚合与影音管理工具，可将网盘资源接入本地媒体库。

## ▎ 功能简述

<table>
  <tr>
    <td width="50%" valign="top" align="center">
      <h3>多网盘聚合</h3>
      <p align="left">多账号统一管理，一个界面看完。</p>
      <img src="docs/pictures/feature-browser.png" alt="多网盘聚合" height="220">
    </td>
    <td width="50%" valign="top" align="center">
      <h3>跨盘秒传</h3>
      <p align="left">优先秒传，未命中时可选普传。兜底传输默认关闭。</p>
      <img src="docs/pictures/feature-crosstransfer.png" alt="跨盘秒传" height="220">
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top" align="center">
      <h3>STRM 直连播放</h3>
      <p align="left">生成 <code>.strm</code>，对接 Emby / Jellyfin。</p>
      <img src="docs/pictures/feature-strm.png" alt="STRM 直连播放" height="220">
    </td>
    <td width="50%" valign="top" align="center">
      <h3>STRM 刮削</h3>
      <p align="left">写 nfo / 海报，海报墙可追更。</p>
      <img src="docs/pictures/feature-strm-scrape.png" alt="STRM 刮削" height="220">
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top" align="center">
      <h3>目录整理</h3>
      <p align="left">TMDB 识别，预览后再归档。</p>
      <img src="docs/pictures/feature-organize.png" alt="目录整理" height="220">
    </td>
    <td width="50%" valign="top" align="center">
      <h3>自动联动</h3>
      <p align="left">整理、STRM、刮削、刷库串起来。</p>
      <img src="docs/pictures/feature-automation.png" alt="自动联动" height="220">
    </td>
  </tr>
</table>

## ▎ 挂载、播放与插件

- **网盘挂载**　支持 WebDAV、FUSE 本地挂载、302 直链、缓存保持、命名对齐和离线下载。
- **Emby 反代**　播放 STRM 时，支持直链的资源可让客户端直接从网盘取流，减少家庭宽带上传占用。
- **飞牛影视反代**　让接入飞牛影视的第三方播放器也能播放媒体库中的 STRM 资源。
- **插件扩展**　在「辅助工具 → 增强工具」按需安装消息推送、Aria2 推送下载、字幕查找等插件。详见[官方插件安装说明](plugins/README.md)。

---

## ▎ 快速开始

**Docker Compose 部署** · 本例使用 `latest` 镜像

示例包含 FUSE 本地挂载。使用前请确认宿主机支持 `/dev/fuse`。**不使用 FUSE 时**，可移除 `./mounts` 映射、整个 `devices` 段、`pid` 和 `privileged`，无需授予容器特权。

```yaml
services:
  litepan:
    image: ponphil/litepan:latest
    container_name: litepan
    restart: unless-stopped
    ports:
      - "5211:5211"
      # 内置 Magnet 的 TCP/uTP/DHT 监听端口；若在后台修改，需同步调整映射
      - "42069:42069/tcp"
      - "42069:42069/udp"
    environment:
      - TZ=Asia/Shanghai
    volumes:
      - ./data:/app/data
      - ./strm:/app/strm
      - ./mounts:/app/mounts:shared

      # 可选：将 FUSE 读缓存单独映射，建议放到更快的磁盘
      # - ./fuse_read_cache:/app/data/fuse_read_cache
    devices:
      - /dev/fuse:/dev/fuse
    pid: "host"
    privileged: true
    # 可选，也可在「目录整理 → 整理设置」填写 TMDB 反代主域名
    # extra_hosts:
    #   - "api.themoviedb.org:这里填写对应的 IP"
    #   - "image.tmdb.org:这里填写对应的 IP"
```

运行 `docker compose up -d` 后，打开 `http://你的IP:5211`。默认用户名和密码均为 `admin`，首次登录后请修改密码。

> [!NOTE]
> 若你需要旧版 Python 程序与 Compose 脚本，请前往归档仓库：[LitePan-old](https://github.com/Ponphil/LitePan-old)。

## ▎ 从源码构建

使用 Go 1.27.4 和 Node.js 24。在仓库根目录执行 `make build` 生成带 FUSE 支持的 `./litepan`。不需要 FUSE 时改用 `make build-nofuse`。

两种构建命令、`make test` 和 `make lint` 都会先执行 `make web`，首次自动安装依赖。依赖变更后运行 `make web-install`。前端产物 `internal/api/web/` 不入库，直接运行 Go 命令前请先执行 `make web`。

也可以手动构建前端并运行主程序。SheetJS 从项目指定的地址安装，npm 12 需要 `--allow-remote=root`。

```bash
cd web
npm ci --allow-remote=root
npm run build
cd ..
go run ./cmd/litepan
```

本地 Docker 开发可用 `make docker-up` 构建并启动 `litepan-go:dev`。直接运行 `docker compose up -d` 默认使用 `ponphil/litepan:latest`。两者共用仓库的 Compose 配置和数据目录。

## ▎ 支持

<table>
  <tr>
    <td width="50%" valign="top">
      <h3>支持 LitePan</h3>
      <p>如果这个项目对你有帮助，欢迎点右上角 <strong>Star</strong>，也欢迎自愿赞赏。</p>
      <img src="docs/pictures/wechat-tip.png" alt="微信赞赏" width="260">
    </td>
    <td width="50%" valign="top">
      <h3>赞助致谢</h3>
      <p>感谢每一位支持 LitePan 的朋友。</p>
      <p>完整致谢名单见官方网站：</p>
      <p>
        <a href="https://www.litepan.top/sponsor.html">https://www.litepan.top/sponsor.html</a>
      </p>
    </td>
  </tr>
</table>

## ▎ 反馈

交流请到 <a href="https://space.bilibili.com/1501989416">B 站主页</a>。  
暂不接受公开 PR；有维护意愿请私信。
外部贡献与设计参考见 [ACKNOWLEDGEMENTS.md](./ACKNOWLEDGEMENTS.md)。

---

## ▎ 许可

[PolyForm Noncommercial 1.0.0](./LICENSE) — 个人学习与非商业使用，**禁止商用**。  
第三方依赖见 [THIRD_PARTY_NOTICES.md](./THIRD_PARTY_NOTICES.md)。请遵守各网盘服务条款与当地法规。

[docker-pulls-shield]: https://img.shields.io/docker/pulls/ponphil/litepan?logo=docker&logoColor=white&style=flat-square
[version-shield]: https://img.shields.io/badge/Version-v1.1.1-6C63FF?style=flat-square
[license-shield]: https://img.shields.io/badge/License-PolyForm%20NC-red?style=flat-square
[docker-url]: https://hub.docker.com/r/ponphil/litepan
[license-url]: ./LICENSE
