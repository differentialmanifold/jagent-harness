# Node.js Desktop Runner

[English](README.md) · 简体中文

在有 Node.js 20（20.19 及以上）或 Node.js 22.12+ 的机器上运行 Project 工具。Runner 主动连接 Go Harness，注册 `read`、`ls`、`find`、`grep`、`write`、`edit`、`bash` 七个工具。Windows 上使用 `bash` 需要安装 Git for Windows。ripgrep 的自动安装方式见[搜索工具](#搜索工具)。

对于 [Agent 选中的 Skill](../../docs/guides/skills-and-mcp.zh-CN.md)，`AgentRunner` 会在本次运行期间校验并准备文件。本地工具通过 `context.skillsDirectory` 访问目录。Bash 可执行 `python3 "$JAGENT_SKILLS_DIR/reports/scripts/run.py"`。Node 脚本可通过 `ELECTRON_RUN_AS_NODE=1 "$JAGENT_NODE" "$JAGENT_SKILLS_DIR/reports/scripts/run.mjs"` 使用 Runner 的运行环境，打包后的桌面应用也适用。其他解释器和依赖需在设备上准备好。结果应写入工作区，Skill 临时目录会在运行结束后清理。

Project 需要读取用户上传的文件时，可在 `bash` 的 `fileIds` 中指定最多 4 个不同的文件 ID（单个文件不超过 10 MiB，合计不超过 20 MiB）。Runner 按需将文件下载到私有目录，并按请求顺序编号。例如，`wc -l "$JAGENT_ATTACHMENTS_DIR/1"` 可统计第一个文件的行数。命令结束后 Runner 会删除该目录，请将结果保存到工作区。

Desktop Runner 在身份目录下的 `sources/current` 中只保留一份 Harness 和配套 Console 源码。启动或重连时会检查版本摘要，等正在执行的任务结束后再替换源码。下载失败时保留上次的副本。同步成功后，Runner 会清理旧的哈希目录。原来使用这些目录的 Project 请通过 JAgent 获取的 `sourceWorkspace` 路径重新打开。

用于排查问题的源码快照保留了桌面端的 SVG 和 PNG 图标。打包时请使用完整仓库，其中包含桌面端的 `.icns`、`.ico` 文件和 iOS 应用图标集。

Runner 自身的 TypeScript 代码保存在 npm 安装包的 `src/` 目录中，JAgent 可以通过 `runnerSourceWorkspace` 找到它。

## 安装与启动

包发布到所配置的 npm 仓库后，在执行工具的机器上运行：

```sh
npm install --global jagent
jagent runner --server https://harness.example.com
```

首次启动时，在已登录的控制台中打开 **Settings → My Devices → Add device**，输入终端配对码并核对工具。确认后，在终端核对账号并输入 `yes`。设备使用本地生成的凭据重连。

升级命令行 Runner 时，等当前任务完成后停止 Runner，运行 `npm install --global jagent@latest`。用 `jagent version` 确认版本，再按原来的方式启动。桌面版内置的 Runner 随桌面应用一起升级。

在离线环境中，将 `<version>` 替换为实际版本号，使用 `npm install --global --offline /path/to/jagent-<version>.tgz` 安装同一个命令。发布包中包含运行时依赖。从源码构建 tarball 时，在 `sdk/node` 下运行 `npm ci` 和 `npm pack`。本地默认地址可直接运行 `jagent runner`。Runner 默认在终端运行。用 `npm uninstall --global jagent` 卸载命令。

## 搜索工具

npm 安装时会检查 ripgrep（`rg`）。命令行和桌面端在启动本地工具时也会检查，因此跳过 npm 安装脚本后仍可自动安装。若明确设置了 `JAGENT_RG_PATH`，Runner 会使用指定的绝对路径。否则先查找 `PATH`，再检查当前用户的 `~/.jagent-runner/bin` 缓存。

未找到时，Runner 会从 `registry.npmjs.org` 下载适配当前平台的固定版本 [VS Code ripgrep](https://github.com/microsoft/vscode-ripgrep) 软件包，先用 [ripgrep.json](src/coding/ripgrep.json) 中的 SHA-512 摘要校验压缩包，再用 `tar` 仅提取可执行文件，验证版本后写入缓存。程序不会修改应用目录或系统 `PATH`。下载或解压失败时会记录警告，继续使用 Node.js 搜索，下次启动时重试。

离线环境可在安装和运行时设置 `JAGENT_RG_DOWNLOAD=0`。npm 离线安装也会跳过下载。手动设置的 `JAGENT_RG_PATH` 必须指向可用的可执行文件。

聊天中每次 `grep` 和 `find` 的搜索结果会显示 **ripgrep (rg)** 或 **Node.js fallback**。在 **Settings → My Devices** 的设备详情中可查看启动时选用的引擎。ripgrep 遵循仓库的忽略规则，Node.js 实现跳过固定的目录。

## 通过 SSH 连接

如果 Harness 在 SSH 主机的默认回环地址上监听，在执行工具的机器上运行：

```sh
jagent runner --ssh deploy@harness.example.com
```

如果通过跳板机访问另一台内网机器，加上跳板机能访问的 Harness 地址，例如 `--server https://harness.internal`。Runner 调用系统的 OpenSSH 客户端，SSH 服务端需要允许到该地址的 TCP 转发。首次交互连接会校验主机指纹；无人值守时需预先信任主机密钥并配置好密钥或 SSH agent。使用 `--console` 指定浏览器可访问的控制台地址。

`--ssh` 支持 SSH 配置中的主机别名，可在别名下设置 `Port`、`IdentityFile` 和 `ProxyJump`。用 `--ssh-config <文件>` 指定其他配置文件。SDK 对应的选项为 `AgentRunner.create` 的 `ssh` 和 `sshConfig`。保持 SSH 别名、配置文件路径、Harness 地址和 home 一致即可复用 Runner 身份。配对后可直接运行 `jagent runner` 重连。

## 命令行

| 命令 | 用途 |
| --- | --- |
| `jagent version` | 显示本机安装的 Runner 版本，离线也可使用。 |
| `jagent runner` | 使用保存的连接启动 Runner |
| `jagent runner --enroll` | 重新配对设备 |
| `jagent recover --session <id>` | 停止运行中的 Runner 后，为中断的会话回传已有工具结果 |

Runner 将身份、任务接收记录和工具执行结果保存到 `~/.jagent-runner`，按服务地址和用户隔离。SQLite 或 PostgreSQL 由 Harness 管理。Runner 所在机器只需能访问本地工作目录并通过 HTTP(S) 连接 Harness。在不受信任的网络上使用 HTTPS。

`--home` 可为另一个 Runner 指定独立身份目录。`--name` 和 `--description` 用于控制台展示。前端和 Harness 地址不同时使用 `--console`。存在多份连接配置时，用 `--profile <id>` 选择注册时显示的 ID。注册后网络中断或电脑唤醒时，Runner 使用原身份重连，退避最长 60 秒。Runner 默认在空闲且连续断联 24 小时后退出，可用 `--idle-disconnect-timeout <秒>` 调整。环境变量见[配置参考](../../QUICK_START.md#configuration-reference)。

## 检查 Runner 与恢复结果

打开 **Settings → My Devices**，按名称、ID、平台或能力筛选。**Details** 显示构建版本、工作目录、工具和已上报的诊断信息。空闲且离线的 Runner 可用 **Remove from list** 隐藏，勾选 **Show removed and revoked** 后可以恢复。

Project 执行期间，Runner 仍会接收新任务，不设固定的并发上限。工具结果在回传前写入本地日志，按会话、轮次和工具调用 ID 保存。后续轮次即使复用同一调用 ID，也会重新读取最新数据。恢复旧版本 Runner 已接收的中断任务时，仍可读取原有日志中的结果。大文件保存在日志的 `outputs` 目录中。Harness 收到快照 ID，设备在线时可按关键词搜索或按字节范围读取。重启 Runner 时请保留日志。删除本地快照后，JAgent 将无法再读取它。如果命令输出包含无效的 UTF-8 字节，Runner 会显示替换字符，偏移量仍以原始快照的字节为准。

Runner 每次处理一个目录浏览、输出读取或知识传输请求，期间仍会检查取消指令。正常执行和恢复时，Runner 都会分批回传大批量的工具结果。如果单条结果仍超过请求上限，Runner 会回传执行状态和内容省略提示，原始结果保留在本地日志中。

遇到中断的任务，先检查历史和本地执行结果，再停止 Runner 并用 `jagent recover --session <id>` 恢复。[派发与恢复协议](../../protocol/README.md)

桌面版和命令行 Runner 都声明了 `knowledge-transfer` 能力。可以告诉 JAgent 通过设备上的 ZIP 文件或目录[导入或导出记忆和 Skill](../../docs/guides/knowledge.md#share-memory-and-skills)。Runner 使用本地用户的权限读写文件。自定义 Runner 仅在需要此文件访问权限时启用该能力。

## 接入自己的工具

`codingEnvironment()` 同步使用已安装的搜索工具。若需与命令行相同的 ripgrep 自动安装流程，可调用 `await prepareCodingEnvironment()`。

调用 `AgentRunner.create` 时传入 Harness 地址、已登录的用户 ID 和设备工具。首次连接用 `enroll()` 注册设备，再调用 `serve()` 接收任务。[SDK 示例](README.md#embed-your-own-tools)

在本目录运行 `npm test` 可验证工具执行与断线恢复。将 `JAGENT_TEST_SERVER_BINARY` 指向 Go Harness 可执行文件的绝对路径可运行端到端测试。测试会启动临时 Harness 和模拟模型。
