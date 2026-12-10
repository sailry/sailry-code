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

## 核心特点

- **纯 Go 原生 GPU 桌面（零 Electron / 零 Node.js）：** 告别浏览器套壳的内存负担，启动快、滚动跟手、跨 macOS 与 Windows 一致原生体验。
- **多 Bot 协同工作台 + 内置 Bot 市场：** 按岗位打造专属 Bot（后端、前端、代码审查、架构师、QA），各自绑定独立模型、系统指令与私有技能，也可在内置 **Bot 市场** 一键安装现成专家；把多个 Bot 拉进 **群组对话**，支持 `@` 提及、群主统筹、并行子代理协作与独立同伴评审。
- **跨项目任务闭环与非阻塞交付：** 在同一个群里跨多个代码仓库并行派发与追踪 `#T-N` 任务卡片；遇到需要人类拍板的取舍时弹出 **非阻塞追问卡**，不卡住其他并行任务；内置自动预审、按需 Git worktree 隔离与自动合并，完成后交付精炼的证据包摘要。
- **模型自由（BYOK）与分角色路由：** 自由接入主流服务商、私有 OpenAI/Anthropic 兼容端点、Amazon Bedrock、Google Vertex AI 或插件扩展协议；支持按 Bot、按群组成员独立覆盖模型，一键切换思考强度，并实时展示 Prompt Cache 命中率、首字延迟（TTFT）、吞吐（TPS）与上下文窗口占用。
- **免公网 IP 加密 P2P 远程 Host + 手机遥控：** 在 macOS/Linux 上运行后台 `sailry-host`，关闭桌面后任务照常推进；基于 libp2p 端到端加密点对点直连与[中继自动兜底](https://sailry.dev/zh/docs/relays/)，无需公网 IP、端口映射或 VPN；iOS/Android 扫码配对后可随时跟进会话、审批操作、查看 Git 差异与实时终端输出、排队下发后续指令。
- **纯 Go 原生工程工具箱：** 在标准（`code`）、计划（`plan`）与协作（`flagship`）模式间切换；支持独立 Git worktree、差异审阅、按块暂存/丢弃，配备集成终端与内置 Python；原生内置 **PostgreSQL / MySQL / SQLite** 与 **SSH / SFTP**，支持侧栏多选批量分组与移除——数据库密码与 SSH 私钥严格留在本地，绝不进入模型提示词。
- **内置自动化与长周期生产力工具：** 支持浏览器与桌面自动化、Office/PDF 读取与本地 OCR、交互式 HTML 预览、网络搜索、媒体生成、本地知识库、长期记忆、目标、定时任务、提醒与本地语音听写。
- **QuickJS 隔离原生 GUI 插件生态：** 插件运行在轻量 QuickJS 沙箱中并直接渲染**原生 GUI 控件**（零 WebView），按需扩展工具、技能、MCP 服务、模型协议、主题——写代码累了，还能装插件直接拉大模型陪你打一局原生小游戏。
- **本地优先 & Apache-2.0 全面开源：** 数据默认保存在本地 `~/.sailry-code`（支持含模块数据库在内的完整备份与恢复），基于开源框架 [Sailry Harness](https://github.com/sailry/sailry-harness) 构建，无需注册云账号。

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
