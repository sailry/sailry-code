<p align="center">
  <img src="assets/branding/sailry-windows.png" width="88" height="88" alt="Sailry Code 标志">
</p>

<h1 align="center">Sailry Code</h1>

<p align="center">纯 Go 原生渲染的开源 AI 研发工作站与多 Bot 协同工作台。</p>

<p align="center">
  <a href="#核心特点">核心特点</a> ·
  <a href="#安装">安装</a> ·
  <a href="docs/workspace.md">工作区指南</a> ·
  <a href="https://sailry.dev/zh/docs/hosts/">远程主机</a> ·
  <a href="https://linux.do">LINUX DO 社区</a> ·
  <a href="README.md">English</a>
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue?style=flat-square" alt="Apache-2.0 许可证"></a>
  <a href="https://discord.gg/MCDktmDey"><img src="https://img.shields.io/badge/chat-Discord-5865F2?style=flat-square&amp;logo=discord&amp;logoColor=white" alt="Discord"></a>
  <a href="https://linux.do"><img src="https://img.shields.io/badge/社区-LINUX%20DO-1f2937?style=flat-square" alt="LINUX DO 社区"></a>
</p>

<p align="center">
  <img src="assets/readme/hero.zh-CN.svg" width="100%" alt="Sailry Code 通过端到端加密的点对点链路，让桌面和手机连接到自己的主机。">
</p>

让专职编码 Bot 与多 Bot 研发小队直接在代码所在的机器上干活——无论是笔记本、办公主机还是远程 Linux/GPU 服务器。桌面端基于纯 Go 原生 GPU 渲染（**无 Electron、无 Node.js、拒绝网页套壳**），模型完全自由（BYOK），支持手机扫码遥控，无需 Sailry 云账号。

## 安装

桌面端与 Host 安装包可在 [Sailry Code Releases](https://github.com/sailry/sailry-code/releases) 下载。

- **桌面端：** macOS 13+（Apple 芯片或 Intel）、Windows 10+（x64）。
- **Host：** macOS 13+、Linux（glibc 2.34+）。见[安装与配对指南](https://sailry.dev/zh/docs/hosts/#install-and-pair)。
- **移动端：** Android 7.0+（[从发布页下载 `Sailry-android-arm64.apk`](https://github.com/sailry/sailry-code/releases)）、iOS 15+（TestFlight）。

[从源码构建](CONTRIBUTING.md) · [数据目录、更新与隐私](docs/profiles.md)

> [!NOTE]
> Sailry Code 仍处于早期预览阶段。让智能体修改重要文件前，请先备份。

## 桌面预览

<p align="center">
  <img src="assets/readme/desktop-home.webp" width="100%" alt="macOS 壁纸衬托下的 Sailry 桌面首页，左侧是项目栏，中央是快捷操作。">
</p>

<p align="center"><em>Sailry 桌面工作台预览。</em></p>

## 工作方式

- **在代码所在的机器上执行。** 可以直接用桌面端，也可以在 macOS 或 Linux 上运行后台 `sailry-host` 服务。桌面断开后，已经接收的任务会继续执行。
- **安全连接各台主机。** 桌面端与手机使用端到端加密的点对点链路。直连不可用时自动走[中继](https://sailry.dev/zh/docs/relays/)，无需端口转发或 VPN。
- **用手机接续任务。** 扫描桌面上的二维码连接后，可以跟进会话、审批工具操作、查看 Git 差异与文件、实时查看终端输出，或排队发送后续指令。

## 核心特点

| 能力 | 说明 |
| :--- | :--- |
| **纯 Go 原生 GPU 桌面** | 零 Electron、零 Node.js、零 WebView，启动快、低占用，跨 macOS 与 Windows 一致原生体验。 |
| **多 Bot 协同与市场** | 按角色绑定独立模型、指令与私有技能，支持群聊 `@` 提及、并行子代理协作及内置 Bot 市场。 |
| **跨项目非阻塞交付** | 跨仓库并行派发 `#T-N` 任务卡，配合非阻塞追问卡、自动预审与按需 Git worktree 隔离合并。 |
| **模型自由（BYOK）** | 接入主流服务商、私有端点、Bedrock、Vertex AI 与本地模型，分角色路由，实时展示 Cache / TTFT / TPS。 |
| **原生工程工具箱** | 内置文件管理、Git 按块暂存、终端、Python 以及 **PostgreSQL / MySQL / SQLite / SSH / SFTP**（凭证绝不进提示词）。 |
| **电脑镜像与自动化** | 右侧栏 Computer Use 实时投屏（缩放与点击高亮）、浏览器自动化、Office/PDF/OCR、HTML 预览、知识库、记忆与定时任务。 |
| **加密 P2P 与手机遥控** | 后台 `sailry-host`（macOS/Linux）基于 libp2p 端到端加密直连与中继兜底，iOS/Android 扫码审批与控终端。 |
| **QuickJS 原生 GUI 插件** | 轻量沙箱直接渲染原生控件（扩展工具、技能、MCP、模型协议、主题与原生小游戏）。 |
| **本地优先 & Apache-2.0** | 数据留在 `~/.sailry-code` 支持完整备份恢复，基于开源底座 [Sailry Harness](https://github.com/sailry/sailry-harness) 构建。 |

## 指南与扩展

- [文件与 Git 工作台](docs/workspace.md)
- [数据库与 SSH 连接指南](docs/connections.md)
- [插件](https://github.com/sailry/sailry-plugins) · [主题](https://github.com/sailry/sailry-themes)（新配置不预装插件和主题）

## 开始使用

1. 在**设置 › 模型**中[添加模型服务商](https://sailry.dev/zh/docs/models/#add-a-provider)。
2. 在 **Bot 工作台**直接与 Bot 对话、从 **Bot 市场**一键安装专家角色，或组建多 Bot **群组**。
3. [添加项目](https://sailry.dev/zh/docs/projects/)（选择本地文件夹或克隆仓库），在 Bot/群组对话或项目会话中直接派发任务。
4. 按需[添加远程 Host 或配对手机](https://sailry.dev/zh/docs/hosts/#install-and-pair)。

## 隐私

Code 默认使用 `~/.sailry-code` 存储本地数据。首次启动时可以迁移已停止的 `~/.sailry` 配置，也可用 `--data-dir` 指定其他目录。

默认开启匿名错误报告和功能计数，不包含会话、文件、凭据、路径或自定义名称。可在**设置 › 通用 › 诊断与隐私**中关闭，也可设置 `SAILRY_TELEMETRY=off` 或 `DO_NOT_TRACK=1`。详见[数据目录、更新与隐私](docs/profiles.md)。

## 基于 Sailry Harness 与参与贡献

[Sailry Harness](https://github.com/sailry/sailry-harness) 提供智能体运行时、模型层、P2P 网络、UI 框架与 Go/Flutter/QuickJS SDK；Sailry Code 在其上装配研发工作台并发布产品。

[构建与贡献](CONTRIBUTING.md) · [架构文档](ARCHITECTURE.md) · [工程规范](AGENTS.md)

## 社区与许可证

[Discord](https://discord.gg/MCDktmDey) · [LINUX DO 社区](https://linux.do) · [GitHub Issues](https://github.com/sailry/sailry-code/issues)

本项目基于 [Apache-2.0](LICENSE) 开源。第三方材料保留原有许可，见 [NOTICE](NOTICE)。
