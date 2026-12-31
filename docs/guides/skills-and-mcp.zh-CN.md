# 按任务为 Project 选择 Skill 和 MCP 工具

[English](skills-and-mcp.md) | **简体中文**

[文档导航](../README.zh-CN.md) · [配置与 Skills](configuration.md)

修复测试时，Agent 可以只使用 Project 已有的 Runner 工具。下一次需要上网核实资料时，Agent 可以为这个会话选择 `browser-research`，系统会同时提供它依赖的 `playwright-cli`。同一 Project 的其他会话各自保留自己的选择。

## 配置 Agent

进入 **Settings → Skills & MCP**。

- **Availability** 列出内置资源和当前 Agent 的资源。关闭开关后，该 Agent 的目录会隐藏对应资源，后续派发和已有授权下的新调用都会受限。依赖缺失、被关闭或存在循环时，上层 Skill 也不可用。两个浏览器 Skill 默认可选，需要在 Project 中启用 **bash**。JAgent 的管理手册仅供其自身查阅。
- JAgent 可直接使用内置的[交互式图表 Skill](agents.zh-CN.md#交互式图表)。Project 也可使用它，无需启用 **bash**。如果 Skill 在文件头声明了 `requires_bash: true`，或者依赖声明了该选项的 Skill，则需在 Project 中启用 **bash**。
- **Skill files** 提供文件树，可创建和编辑 `skills/<name>/SKILL.md` 及配套文件，导入 ZIP，或导出该 Agent 的自定义文件。内置 Skill 只读。也可以让 Agent 通过 `skills save` 保存已验证的方法。
- **MCP servers** 可添加私有服务、填写简短的 `description`、测试连接并限制可用工具。用户也可以要求 Agent 通过 `mcp add` 注册新地址。凭据和已有服务的变更请在控制台管理，避免把密钥发到聊天中。

要分享包含脚本和参考文件的自定义 Skill，可以直接告诉 JAgent：“只把你的 Skill 导出到 `~/Documents/shared-methods.zip`。” 将 ZIP 文件复制到另一台设备后，告诉 JAgent：“从 `~/Documents/shared-methods.zip` 导入 Skill。” 也可以导入含 `SKILL.md` 的单个 Skill 目录，或包含多个 Skill 子目录的文件夹。已有同名 Skill 会整组跳过。详见[分享记忆和 Skill](knowledge.md#share-memory-and-skills)。

Agent 根据配置中的名称、说明和依赖做选择。可用 `mcp list` 查看已缓存且允许直接调用的 eager 工具说明。这些临时信息不会写入系统提示词。规划和列出工具时都不会连接 MCP 服务或加载 Skill 正文。Agent 可用 `skills read` 查阅和维护文件，只有 Project 能激活关联工具。

## 派发任务

Agent 打开 Project 会话后，可以在调用 `projects` 时按需填写资源字段。

```json
{
  "action": "send",
  "sessionId": "<project-session-id>",
  "text": "查询订单 123 的配送进度。",
  "skills": ["order-status"]
}
```

| 字段 | Project 获得的资源 |
| --- | --- |
| `skills` | 指定的 Skill、依赖的其他 Skill 和配套文件。关联工具在对应 Skill 加载后生效。 |
| `mcpTools` | 指定的 eager 工具，例如 `["inventory/get_stock"]`。 |
| `mcpServers` | 指定的 eager 服务下所有获准的工具。能单独选择时优先使用 `mcpTools`。 |

每次发送都会替换该会话的选择。后续任务仍需要的资源应再次列出，省略全部三个字段会清空 Agent 的授权。选择变化后需要重新加载 Skill。配置变更会影响后续请求和调用，无法抹除历史记录或中止已经开始的操作。

Project 保留自己的指令、工具选择和可选的 MCP 配置。同名 MCP 服务优先采用项目配置。Agent 按会话选择 Skill。系统设置中的 Agent 和 Project 默认项只保留共享指令。

## 操作桌面应用

JAgent 优先使用现有工具、命令行、脚本和 API，网页交互使用 Playwright。只有这些方式都无法完成某个步骤时，才应使用 Computer Use 操作桌面。例如，即使后续步骤需要桌面应用，从网页下载报表这一步仍可在浏览器中完成。

要体验桌面操作，可以在主显示器上打开一个空白文本编辑器，让 JAgent 操作屏幕上已打开的文档。

> 在我的笔记本电脑上，把“Hello JAgent”输入空白文档，确认文字已经出现，先不要保存。

在 **Settings → Skills & MCP → Availability** 确认内置的 `computer-use` Skill 可用。与浏览器操作一样，JAgent 判断任务是否需要这个 Skill，并在派发时为目标设备上的 Project 对话选择它。Project 用现有的 **bash** 工具调用 Cua，用 **read** 查看截图。需要查看画面时，请启用这两个工具并选择[支持看图的模型](configuration.md#models-and-execution-environments)。

Runner 需要运行在已解锁的 x64 或 ARM64 桌面上，支持 macOS、Windows 和使用 glibc 的 Linux。Linux 建议使用 X11，Wayland 支持情况取决于桌面环境和应用。在 macOS 上，截图需要屏幕录制权限，输入需要辅助功能权限。

首次使用时，Skill 脚本在设备上 从 `registry.npmjs.org` 下载固定版本的 [Cua Driver SDK](https://github.com/trycua/cua/blob/main/libs/cua-driver/typescript/README.md) 及其依赖，校验完整性后用 `tar` 解压。Runner 自带 Node 运行环境，无需另行安装 npm、Python 或 Cua。后续运行复用 `~/.jagent-runner/environments/computer-use` 中的缓存。若已设置 `JAGENT_RUNNER_HOME`，则使用该目录下的 `environments/computer-use`。

Project 通过 `get_guide` 读取内嵌 SDK 的官方指南，用 `describe` 查询原生工具和参数。Skill 在本次运行的多次 Bash 调用间复用 Cua 会话。操作结束时用 `close` 关闭会话。Runner 清理临时目录或会话闲置五分钟后，脚本也会自动退出。

**JAgent 截图前不会在设备上弹窗请求批准。** 请先关闭包含隐私信息的窗口。截图暂存在本次运行的 Skill 目录中。工具返回的文字和通过 **read** 打开的截图会发送给 Harness，可能发送给模型供应商并保留在对话历史中。如需中断，请在对话中点击 **Stop**。

## 运行随 Skill 提供的脚本

选择 **Skill files → Import zip**。ZIP 支持 `skills/<name>/SKILL.md`、`<name>/SKILL.md` 或根目录下的 `SKILL.md`。清单位于根目录时，导入工具使用 YAML 中的 `name` 或压缩包名。配套文件应放在清单所在目录或其子目录中。

建议在 `SKILL.md` 中简要列出相对路径、所需工具和运行命令。例如，Skill 中有 `skills/reports/scripts/run.py` 和 `skills/reports/data/template.txt` 时，在 Project 启用 Bash，并在清单中写明以下命令。

```sh
python3 "$JAGENT_SKILLS_DIR/reports/scripts/run.py"
```

Harness 保存原始文件。执行本地工具前，Runner 下载选中的 Skill 及其依赖，校验压缩包，并将目录结构完整保留在本次运行的私有临时目录中。脚本应根据自身位置查找数据，将结果写入项目工作区。运行结束后 Runner 清理临时目录。下载文件不会自动执行脚本或安装依赖，设备上需要有对应的解释器。

- 单个文件支持最多 32 MiB 的 UTF-8 文本。导入的 ZIP 最多包含 2,048 项，解压后总计不超过 32 MiB，同时受服务器请求大小限制。请排除二进制文件、虚拟环境和依赖缓存。
- Project 可通过 `skill` 阅读文档。16 KiB 以内且未超出项目输出预算的文档直接返回。大文档、`scripts/` 内的文件和代码文件会返回输出引用。需要时用 `tool_output` 按关键词或字节偏移量读取指定片段。默认每页最多 4 KiB，原文件保持完整。
- 旧的全局和项目 Skill、全局 MCP 配置不再生效。可将原始 ZIP 导入目标 Agent。

## 关联 Skill 和 MCP

请使用支持 [MCP 2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/changelog) 的 Streamable HTTP 端点。Harness 的每次 `tools/list` 和 `tools/call` 请求都携带协议版本和客户端信息，不支持要求初始化握手或会话 ID 的服务器。每个 Harness 实例将工具列表缓存一分钟，过期后在下次使用时刷新。

在 **MCP servers** 中将服务设为 **Load with skill**。替换示例 URL。只有内置账号 `local` 可以在请求头中使用 `${MERCHANT_MCP_TOKEN}` 等 Harness 环境变量。其他账号请在控制台直接填写令牌。无需认证时可以省略 `headers`。

```json
{
  "mcpServers": {
    "merchant": {
      "description": "查询订单及配送进度。",
      "transport": "streamable-http",
      "url": "https://merchant.example.com/mcp",
      "exposure": "on_skill",
      "enabledTools": ["get_order"],
      "headers": { "Authorization": "Bearer ${MERCHANT_MCP_TOKEN}" }
    }
  }
}
```

在 **Skill files** 创建 `skills/order-status/SKILL.md`。

```markdown
---
name: order-status
description: 查询客户订单的配送进度。
tool_dependencies:
  - server: merchant
    tools: [get_order]
---

用用户提供的订单号查询订单，说明承运商和最近的配送记录。
```

Project 使用 `skill` 读取主文件时，Harness 会核对所有声明的工具。全部通过后，下一次模型请求中会出现 `merchant__get_order`。只读参考文件不会激活工具。工具名必须与远端完全一致。依赖其他 Skill 时可在文件头添加顶层字段 `skill_dependencies: [order-lookup]`。

- **找不到 Skill**。检查 Availability、Project 启用的工具和依赖名称。选择无效时，任务不会进入队列。
- **工具提前出现**。默认的 `eager` 允许直接授权。如需限定由 Skill 激活，请使用 `on_skill`。省略 `enabledTools` 表示允许全部工具，设为 `[]` 表示全部禁用。设为 `enabled: false` 可禁用整个服务。
- **缺少工具**。检查 URL、凭据和允许列表。修复失败的依赖后，让 Project 重新读取主文件。修改主文件也会使原来的激活记录失效。在 **Project → Configuration → Runtime Context** 查看该会话实际可用的工具。MCP 配置页展示服务的工具清单。
