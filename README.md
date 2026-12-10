<p align="center">
  <img src="assets/branding/sailry-windows.png" width="88" height="88" alt="Sailry Code logo">
</p>

<h1 align="center">Sailry Code</h1>

<p align="center">An open-source, pure-Go native AI coding workstation and multi-Bot team desk for your own machines.</p>

<p align="center">
  <a href="#highlights">Highlights</a> ·
  <a href="#install">Install</a> ·
  <a href="docs/workspace.md">Workspace guide</a> ·
  <a href="https://sailry.dev/docs/hosts/">Remote hosts</a> ·
  <a href="https://linux.do">LINUX DO</a> ·
  <a href="README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue?style=flat-square" alt="Apache-2.0 License"></a>
  <a href="https://discord.gg/MCDktmDey"><img src="https://img.shields.io/badge/chat-Discord-5865F2?style=flat-square&amp;logo=discord&amp;logoColor=white" alt="Discord"></a>
  <a href="https://linux.do"><img src="https://img.shields.io/badge/community-LINUX%20DO-1f2937?style=flat-square" alt="LINUX DO Community"></a>
</p>

<p align="center">
  <img src="assets/readme/hero.svg" width="100%" alt="Sailry Code connects your desktop and phone to your own machines over end-to-end encrypted peer-to-peer links.">
</p>

Run dedicated coding Bots and multi-Bot squads right where your code lives—on your laptop, office machine, or remote Linux/GPU server. Built in pure Go with native GPU rendering (**no Electron, no Node.js, no WebView**), full model freedom (BYOK), and mobile remote control—with no Sailry cloud account required.

## Highlights

- **Pure Go + Native GPU Desktop (Zero Electron / Zero Node.js):** Fast startup, low memory footprint, and smooth native rendering across macOS and Windows without browser-shell overhead.
- **Multi-Bot & Group Workbench + Bot Market:** Create specialist Bots (backend, frontend, code reviewer, QA, architect) with dedicated models, instructions, and private skills—or install ready-made roles from the built-in **Bot Market**. Coordinate multiple Bots in a single **Group Chat** via `@` mentions, parallel subagents, and peer review.
- **Cross-Project Task Cards & Human-in-the-Loop Delivery:** Dispatch work across multiple repositories from one group conversation with linked `#T-N` task cards. **Non-blocking Ask Cards** let you make key choices without stalling parallel tasks, while automated pre-review, on-demand Git worktree isolation/auto-merge, and concise Evidence-Pack briefings keep you in the driver's seat.
- **Model Freedom (BYOK) & Per-Role Model Routing:** Connect mainstream providers, OpenAI/Anthropic-compatible private endpoints, Amazon Bedrock, Google Vertex AI, or plugin protocols. Assign different models per Bot or per Group member, switch reasoning effort in one click, and track live Prompt Cache hit rate, TTFT, TPS, and context-window usage.
- **Encrypted P2P Remote Hosts & Mobile Companion:** Run `sailry-host` in the background on macOS or Linux so accepted tasks keep running after Desktop closes. Connect over libp2p end-to-end encrypted peer-to-peer links with automatic [relay fallback](https://sailry.dev/docs/relays/) (no public IP, port forwarding, or VPN), and scan a QR code on iOS/Android to follow sessions, approve tool calls, inspect Git/files, watch live terminal output, or queue instructions.
- **Pure Go Engineering Workbench:** Switch between Standard (`code`), Plan, and Collaborate (`flagship`) modes. Review diffs, stage or discard Git hunks, run integrated terminals and a bundled Python runtime, and manage **PostgreSQL, MySQL, SQLite, SSH, and SFTP** with multi-select batch actions—database credentials and SSH private keys never enter model prompts.
- **Built-in Automation & Long-Running Tools:** Browser and desktop automation, Office and PDF reading with local OCR, interactive HTML previews, web search, media generation, local knowledge collections, memory, goals, scheduled tasks, reminders, and local voice dictation.
- **QuickJS-Isolated Native GUI Plugins:** Lightweight QuickJS sandbox plugins render native GUI controls with zero WebView—extending tools, skills, MCP servers, model protocols, themes, and even native mini-games you can play with LLMs during breaks.
- **Local-First & Apache-2.0 Open Source:** Your data stays on your machines under `~/.sailry-code` with full profile backup (including module databases), built on the open-source [Sailry Harness](https://github.com/sailry/sailry-harness) SDK.

## Install

Find Desktop and Host installers on [Sailry Code Releases](https://github.com/sailry/sailry-code/releases).

- **Desktop:** macOS 13+ (Apple silicon or Intel) and Windows 10+ (x64).
- **Host:** macOS 13+ and Linux (glibc 2.34+). See [Install and pair a Host](https://sailry.dev/docs/hosts/#install-and-pair).
- **Mobile:** Android 7.0+ ([download `Sailry-android-arm64.apk` from Releases](https://github.com/sailry/sailry-code/releases)) and iOS 15+ (TestFlight).

[Build from source](CONTRIBUTING.md) · [Profiles, updates & privacy](docs/profiles.md)

> [!NOTE]
> Sailry Code is in early preview. Back up important work before letting an agent edit it.

## Desktop preview

<p align="center">
  <img src="assets/readme/desktop-home.webp" width="100%" alt="Sailry desktop home screen with a project sidebar and quick actions, framed by a macOS wallpaper.">
</p>

<p align="center"><em>Sailry desktop workspace preview.</em></p>

## How it works

- **Run next to your code.** Work directly in Desktop or run `sailry-host` as a background service on macOS or Linux. Accepted tasks keep running when Desktop disconnects.
- **Connect privately.** Desktop and mobile connect to Hosts over end-to-end encrypted peer-to-peer links, with [relay fallback](https://sailry.dev/docs/relays/) when a direct connection is unavailable. No port forwarding or VPN is required.
- **Continue on your phone.** Scan the QR code on your desktop to follow sessions, approve tool calls, inspect Git diffs and files, watch live terminals, or queue a message.

## Guides & Extensions

- [Files and Git workbench](docs/workspace.md)
- [Databases and SSH connections](docs/connections.md)
- [Plugins](https://github.com/sailry/sailry-plugins) · [Themes](https://github.com/sailry/sailry-themes) (new profiles ship with zero preinstalled plugins or themes)

## Get started

1. [Add a model provider](https://sailry.dev/docs/models/#add-a-provider) in **Settings → Models**.
2. Open the **Bots** home to chat with a Bot, install roles from the **Bot Market**, or create a multi-Bot **Group**.
3. [Add a project](https://sailry.dev/docs/projects/) (local folder or cloned repository) and dispatch tasks directly from a Bot/Group chat or a project session.
4. Optionally, [add a remote Host or pair your phone](https://sailry.dev/docs/hosts/#install-and-pair).

## Privacy

Code stores local data under `~/.sailry-code` and can migrate a stopped `~/.sailry` profile on first launch. Customize the location with `--data-dir`.

Anonymous error reports and feature counts are on by default. They do not include conversations, files, credentials, paths, or custom names. Disable either in **Settings → General → Diagnostics and privacy**, or set `SAILRY_TELEMETRY=off` or `DO_NOT_TRACK=1`. See [data directories, updates, and privacy](docs/profiles.md).

## Built on Sailry Harness & Contributing

[Sailry Harness](https://github.com/sailry/sailry-harness) provides the agent runtime, model layer, P2P networking, UI framework, and Go/Flutter/QuickJS SDKs. Sailry Code assembles the developer workbench and ships the product.

[Build and contribute](CONTRIBUTING.md) · [Architecture](ARCHITECTURE.md) · [Engineering rules](AGENTS.md)

## Community & License

[Discord](https://discord.gg/MCDktmDey) · [LINUX DO](https://linux.do) · [GitHub Issues](https://github.com/sailry/sailry-code/issues)

Licensed under [Apache-2.0](LICENSE). Third-party materials retain their licenses; see [NOTICE](NOTICE).
