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

## Highlights

| Capability | Summary |
| :--- | :--- |
| **Pure-Go Native GPU Desktop** | Zero Electron, Node.js, or WebView — fast startup and low memory on macOS & Windows. |
| **Multi-Bot Squads & Market** | Specialist Bots with per-Bot models, prompts, and skills; `@` mentions, parallel subagents, and built-in Bot Market. |
| **Cross-Project Delivery** | Dispatch `#T-N` task cards across repos with non-blocking Ask Cards, pre-review, and Git worktree isolation. |
| **Model Freedom (BYOK)** | Mainstream providers, private OpenAI/Anthropic endpoints, Bedrock, Vertex AI, per-role routing, and live Cache/TTFT/TPS metrics. |
| **Engineering Workbench** | Native Files, Git hunk staging, integrated terminal, bundled Python, and **PostgreSQL / MySQL / SQLite / SSH / SFTP** (credentials never enter prompts). |
| **Computer Mirror & Automation** | Right-sidebar live Computer Use mirror (zoom + click highlights), browser automation, Office/PDF/OCR, HTML preview, knowledge, memory, schedules, and voice. |
| **Encrypted P2P & Mobile** | Background `sailry-host` (macOS/Linux) with libp2p E2E encryption + relay fallback and iOS/Android QR pairing. |
| **QuickJS Native GUI Plugins** | Sandboxed plugins rendering native GUI controls (tools, skills, MCP, model protocols, themes, and mini-games). |
| **Local-First & Apache-2.0** | Data stays in `~/.sailry-code` with full backup/restore, built on open-source [Sailry Harness](https://github.com/sailry/sailry-harness). |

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
