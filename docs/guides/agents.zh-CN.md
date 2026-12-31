# 个人 Agent

[English](agents.md) | **简体中文**

[文档导航](../README.zh-CN.md) · [项目指南（英文）](projects.md)

每个账号都有一个主 Agent，默认名为 JAgent。登录后直接在 **Chat** 中告诉它你的目标。需要长期分工时，JAgent 会自行创建或复用其他 Agent，并回到原对话汇报结果。你可以在 **Tasks** 和 **Projects** 查看进度，无需手动管理团队。

回复支持行内公式，如 `$x^2$` 或 `\(x^2\)`。要单独显示公式，可将 `$$\frac{1}{2}$$` 或 `\[\frac{1}{2}\]` 放在独立的一行。行内代码和代码块会保留公式源码。

在网页和桌面端打开 **Settings → Appearance**，在 iOS 上打开 **Chats → Appearance**。默认的 **System** 跟随系统外观，也可以选 **Light**（浅色）或 **Dark**（深色）。设置仅保存在当前客户端。

![JAgent 通过 Project 派发任务，Runner 在设备上执行工具并返回结果。](../../assets/architecture.zh-CN.svg)

## 1. 启动并认识 JAgent

[登录](access.md)后打开 **Chat** 即可对话。运行下面的示例需要[接入一台设备](../../QUICK_START.md#install-and-start)，确保设备上的 PATH 包含 Go，并在 **Settings → My Devices** 确认状态为 **Online**。

第一台设备会成为 JAgent 的默认设备。你也可以请 JAgent 在另一台在线设备上新建 Project，或把任务委托给其他 Agent。结果会回到原对话。

## 2. 发一条消息

在这个 Agent 的 **Chat** 中发送：

> 用 Go 做一个最简单的 TODO 程序：添加任务、列出任务、完成任务。任务保存在内存里，不需要界面和第三方依赖。写一个小测试验证这三个操作，运行测试，修复失败，最后告诉我文件在哪里、测试是否通过。

Agent 会自己安排工作。打开它的 **Projects**，可以看到创建的项目和工具执行过程；回到 Agent 的 **Chat** 查看结果。“已开始”只是进度消息，项目完成后还会继续回复结果。

默认情况下，Desktop Runner 为每个新项目分配独立目录。

```text
~/.jagent/workspaces/
├── user/project_…/                 用户自己的项目
└── agents/agent_…/project_…/        各 Agent 自己的项目
```

目录在第一次执行时创建。仍然可以显式选择已有项目目录。这里隔离的是项目列表和默认目录，不是操作系统权限。

## 3. 再提一个小需求

在同一个对话里发送：

> 再增加删除任务的功能，更新并运行测试。

Agent 可以继续使用原来的项目完成修改并检查结果。你也可以进入项目 Chat，查看它实际执行的命令和输出。

## 4. 观察它从计划推进到验证完成

发送：

> 给这个 TODO 程序增加文件保存、加载和关键词搜索。保持没有额外依赖，原来的功能不能退化。遇到非法文件要明确报错，不能破坏当前任务。交付代码和可重复运行的测试，发现失败就继续修复。

Agent 应先通过 Project 查看现有实现，再决定怎么改。可以观察：

1. **Tasks**：左侧按总目标和具体步骤展示，支持搜索和状态筛选。选中任务，在 **Overview** 查看计划、当前进展、依赖和验收标准。
2. **Projects**：会话实际调查、实现和验证程序。独立的只读调查可以同时运行；同一目录的写入顺序进行。
3. **任务详情**：**Evidence** 展示验收说明和项目会话链接；**Executions** 保存每次执行时的要求和返回结果。检查失败时，Agent 调整方案并再次执行。
4. **Chat**：重要进展和最终验证结果。项目返回结果会自动唤醒 Agent，不需要你一直发送“继续”。

任务由 Agent 自己维护，没有手动编辑入口。需要调整计划时，在 **Chat** 中说明即可。任务和会话的数量由模型决定，不要求固定的规划、执行或验证会话。示例不一定遇到失败；如果遇到，可以查看计划和验收依据如何变化。一次执行结束，不等于任务已经验收完成。

保持服务端、Runner 和 Agent 运行，浏览器可以关闭。如果服务端实例停止，其他运行中的实例或新启动的实例会自动检查中断的决策。Harness 将委托的工作标记为中断时，会解除任务占用并通知发起委托的 Agent。Agent 会先核对已有工作，再决定是否重试。如果工具结果缺失，Harness 会在下次请求模型时将其标记为结果未知。重试前，Agent 可能需要你协助确认操作是否已经生效。

也可以发送“两分钟后再检查一次这个项目的文件保存测试，只在有问题时告诉我”，体验定时跟进。选中任务，在 **Overview** 中查看 **Next check**；每次只触发一次，没有新情况时静默结束。长时间运行的外部作业需要记录作业标识和日志；定时检查本身不会让 Shell 命令一直运行。

需要周期性执行时，可以说“每个工作日按服务器时间 09:30 检查这个项目的文件保存测试，报告失败项”。在 **Tasks → Schedules** 中核对任务说明和 `30 9 * * MON-FRI`。每次执行会开启新会话，建议在说明中写明项目名称或目录。[定时任务行为](knowledge.md#scheduled-tasks)

其他 Agent 的回传和 Project 后台事件会在 Chat 中显示为可展开的过程消息，并注明来源。当前 Agent 整理后的总结仍作为主要回复展示。

## 交互式图表

在 **Chat** 中试试：

> 画一条正态分布曲线，提供两个滑块调节均值和标准差，并在图上标出这两个值。

JAgent 可以用内置的 `visualization` Skill 在回复中生成交互式图表。回复完成后，拖动滑块即可在本机实时更新。示例不需要 Runner，也不会再次调用模型。重新打开对话时，图表使用回复中的初始值。

在控制台点击 **Full screen** 可全屏查看。在 iOS 上，较高的图表可点 **Expand** 展开。**Export PNG** 会按当前参数导出第一个可见的 SVG 或画布，iOS 会打开分享面板。图表外的控件和文字不会出现在图片中。

图表在沙箱中运行生成的代码。请勿在图表控件中输入密码等敏感信息。控制台可通过 **View source** 查看源码。

## 添加文件和图片

在 JAgent 或项目对话中，点击 **Attach files**，也可以把文件拖入或粘贴到输入框。[iOS](../../mobile/README.zh-CN.md) 上点击 **+ → Choose Files**。每条消息最多可混合添加 4 个非空附件，单个不超过 10 MiB，合计不超过 20 MiB。可以只发附件。

JPEG、PNG、GIF 和 WebP 图片会显示预览，其他文件显示名称和大小。发送前可点击 **×** 移除附件，发送后点击文件即可下载。

试着同时上传日志和截图，问“哪条日志能解释这个错误？”JAgent 先看到文件信息，可按需搜索或分段读取文本。处理 PDF、压缩包等二进制文件需要已连接的 Runner 和相应工具。Harness 随对话保存附件。Runner 在执行命令时按需临时下载选中的文件。若想在工作区保留副本，请告诉 JAgent。

## 试一试：让 JAgent 把截图发回来并描述内容

选择支持看图的模型，并在 **Settings → Models** 确认 **Image input** 已开启。新模型默认开启此选项。如果供应商对含图片的请求返回 HTTP 400 或 422，对话中会先显示失败记录，随后 Harness 会[去掉图片数据自动重试一次](configuration.md#models-and-execution-environments)，并告知模型原因。原图仍可查看。重试成功后，后续消息只保留该图片的引用，不会重复发送原图。下一次运行中的新图片仍按已保存的设置处理。

将截图放在 Desktop Runner 的项目目录下，在 JAgent 的网页对话中发送：

> 打开 `<目录>` 对应的项目，根据 `screen.png` 的实际画面描述布局和颜色，把截图原图和描述一起发到当前对话。

最终回复中应该能看到可以点开的原图，刷新后仍能查看。若之前的 Project 只回复了描述，可以再说“把刚才那张截图原图附在这里”，不必重新截图或重新启动 Runner。JAgent 可以直接看收到的图片，也可以让原 Project、新的独立会话或其他 Agent 来看图。接收方拿到的是图片本身，不依赖截图所在机器或 OCR。没有可用视觉模型时仍可交付原图，但不能声称已经识别。

## 联系人

在同一台 Harness 上，双方打开 **Contacts** 并交换账号 ID。各自填写对方的 ID 和仅自己可见的备注名，点击 **Add contact**。点击 **Refresh** 查看是否已连接。

在 **Chat** 中告诉 JAgent “给小王发消息，告诉他构建完成了”。小王可以让自己的 JAgent 读取消息并回复。**Contacts → Messages** 显示最近 20 条消息，每条最多 2,000 个字符。收到消息不会自动执行任务，也不会授予对方访问项目、文件或设备的权限。

点击 **Remove** 后，双方都无法继续收发或查看消息。历史消息仍然保留，双方重新连接后可以查看。

## 管理 Agent

在 **Settings → Advanced → Agents** 中，点击 JAgent 或其他 Agent 旁的 **Open** 查看其配置。

只有 **Built-in Agents** 下的内置 Agent 提供开关，默认开启。**Review** 评估已完成的工作并提炼可复用的经验。**Dream** 与内置定时任务共用同一开关。**Context recovery** 控制上下文压缩后仍超限时是否发起修复对话。服务端可以统一禁用 Review 和 Dream。只有 `local` 账号能看到 [Evolution](evolution.md)，默认启用被动模式。

在 **Settings → Personalization** 中可以编辑当前 Agent，或点击 **Pause Agent** 暂停它。点击横幅中的 **Resume Agent** 即可恢复。给 JAgent 改名不会改变它的主 Agent 身份。你也可以让它修改自己的指令、暂停其他 Agent 或让其他 Agent 退役。退役后，Agent 暂停工作，不再出现在可用 Agent 列表中。通过 **Settings → Advanced → Agents** 仍可查看其历史记录，打开后点击 **Restore Agent** 即可恢复。

打开 **Settings → Advanced → Internal chats**，选择对话即可在当前页面阅读记录。内部对话按 Agent 分组，组内再按学习评审、Dream 和上下文恢复分类。评审记录归在被评审的 Agent 下。内部对话仅供查看，返回 **Chat** 即可继续原来的对话。

- 点击会话旁的 **…** 重命名或删除。Agent 正在执行时不能删除会话；删除会清理排队消息、解除后续检查，但保留项目、记忆和 Skills。下一条飞书消息会创建新会话。
- 打开 **Settings → Runtime Context** 查看当前模型、可用工具和可发现的 Skills。列出的 Skill 不代表模型已经读取过它。
- 打开 **Settings → Skills & MCP → Skill files** 查看内置和自定义 Skill。只有 JAgent 拥有内置的 `jagent-help` 和 `runner-setup`。浏览文件不会将它加载到会话中。
- **Settings → Tools** 选择 Agent 自己可用的服务端操作。在 **Settings → Personalization → Assigned device** 查看执行设备。项目的本地工具在项目自己的 **Configuration → Tools** 中选择。
- **Settings → Runtime Context → Runtime Preview** 展示当前配置生成的系统提示词，不是某一轮历史请求的快照。实时记忆和任务进度分别在 **Knowledge** 与 **Tasks** 查看，详见[配置指南（英文）](configuration.md)。

暂停 Agent 会阻止新决策，并停止该 Agent 各会话中正在执行的决策。已经提交的项目任务和外部进程需要到 Project 中检查或停止。同一会话的消息按入队顺序执行，同一个 Agent 的不同会话可以并行。等待上下文修复只会暂停原会话；Agent 派发到同一目录的写入任务顺序执行，但不会锁住手动在该派发流程之外启动的命令。

每个 Agent 的工作工具都可以配置，支持的操作见工具参数定义。

| 工具 | 用途 |
| --- | --- |
| `projects` | 查找或打开对应项目，检查、发送要求、调整和停止工作 |
| `agents` | 发现 Agent 和 Runner、委托工作和查看回复。JAgent 还可以创建 Agent |
| `tasks` | 追踪计划、依赖、验收依据和一次性检查 |
| `schedules` | 查看、创建、修改和暂停定时任务，也可以删除自定义任务 |
| `memory` | 检索和编辑账户共享的 Wiki，管理 Markdown 文件路径和关键词 |
| `skills` | 发现和维护自己的可复用方法 |
| `mcp` | 查看可派发的服务说明，按要求注册新的私有 MCP 服务 |
| `history` | 从过去的会话和项目工作中查找证据 |

JAgent 另外提供 `harness` 管理工具，可以按你的要求配置模型、修改 Agent、管理项目会话、选择 Runner 工具，以及安装 Instructions/Skill 文本文件。它按需查询操作参数，复用页面背后的业务服务，范围限于当前用户空间。普通 Agent 和 Project 没有这个工具；可将系统管理需求委托给 JAgent。你可以在 JAgent 的 **Settings → Tools** 中查看或关闭它。

例如，把下面的占位符替换成实际模型名后发送给 JAgent：

> 新增 `<供应商的模型名>`，显示名叫“图片助手”，复用 `<已有模型名>` 的供应商、地址和密钥，开启图片输入。保持默认模型不变，并测试连接。

已有密钥只在服务端复用，且要求供应商和地址完全相同；新的密钥仍通过 **Models** 页面填写，不要放进聊天。连接测试只验证文本请求，不能据此宣称图片能力已验证。为一次识图任务使用视觉模型不会更改默认配置。

当前开放的操作见 [配置指南](configuration.md#ask-jagent-to-configure-jagentharness)。MCP 凭据和已有服务配置、渠道授权、设备接入和 ZIP 上传仍使用对应的页面流程；工作执行和委托继续使用原有工具。

核心规划规则始终存在，不需要读取某个 Skill 才能启用这些工具。Agent 通过 Project 会话调查文件、执行修改并验证结果；选择 Runner 不等于给 Agent 聊天直接开放 Shell。

## 想继续体验时

- **记忆**：说“记住，我喜欢没有额外依赖的小示例”。在 **Knowledge → Wiki** 查看；同一账户里的其他 Agent 也能在后续对话中使用。
- **Skill**：任务成功后说“把这次已验证的实现和测试方法保存为可复用 Skill”。在 **Settings → Skills & MCP → Skill files** 查看。
- **飞书**：以后需要时，再从 Agent 的 **Settings → Channels** 页按[连接指引](feishu.md)配置。

评审与撤销见[记忆与学习](knowledge.md)（英文）。通过其他助手提交目标见[外部 Agent 接入](external-agents.zh-CN.md)。

如果没有开始执行，检查模型是否支持工具调用、Runner 是否在线。如果命令失败，打开项目 Chat 查看错误，让 Agent 继续处理即可。

## 切换项目与执行环境

在同一个聊天中询问另一个独立仓库的绝对路径，Agent 会根据目录查找或创建对应项目。切回之前的话题时，原项目和任务仍可继续使用。同一仓库中的另一项工作通常只需要新会话。

JAgent 可在新建 Project 时选择另一台在线设备，其他 Agent 使用各自指定的设备。已有 Project 保留原来的设备。其他机器上的 Runner 可以使用 `--name mac-dev --description "安装了 Xcode 的 Mac 开发环境，构建前需确认签名配置"` 描述用途。然后告诉 Agent：

> 查找 Mac Runner 上合适的 Agent，没有就创建一个。把这个仓库的 URL、分支和验收要求交给它，请它验证 iOS 构建。检查它返回的构建证据后告诉我结果。

请提供真实的仓库 URL 和分支。委托通过普通会话异步执行，对方回复后会自动唤醒原 Agent。同一账户的 Wiki 由各 Agent 共享；项目、任务、会话和私有 Skill 保持独立；文件不会自动跨机器同步。如需查看其他 Agent，在 **Settings → Advanced → Agents** 中点击 **Open**。页面顶部会显示当前 Agent，点击 **Back to JAgent** 即可返回。`agents` 工具提供查找、创建、发送和查看回复四种操作。

## 向 JAgent 询问 JAgentHarness 本身

> 解释当前版本是如何加载 Skill 的，为什么安装后可能没有在 Project 中出现。请查源码，并指出相关代码位置。

JAgent 会加载 `jagent-help`，读取登记的源码位置和版本，通过普通 Project 查询。后续复用该源码项目，不同问题可使用独立会话。源码由运行中的 Go 服务端 提供，包含该版本的 Console 源码。独立部署的页面可以通过其 `/version.json` 核对版本。改完源码不代表已经部署修复。

这两份内置 Skill 仅出现在 JAgent 的 **Settings → Skills & MCP** 中，改名后仍然可用。其他 Agent 可通过现有 `agents` 工具向 JAgent 求助。

## 让 JAgent 准备一台 SSH 机器

直接在 JAgent 的聊天中发送：

> 把 `deploy@build.example.com` 配置成当前 Harness 的 Linux 执行环境。如果已有合适的 Runner 就复用，否则部署一个并保持运行。为它创建 Build Agent，最后告诉我验证过的 设备 ID 和 Agent ID。当前 Runner 已经配置好 SSH 登录；目标机器能访问的 Harness 地址是 `https://harness.example.com`。

请换成实际的 SSH 目标地址和目标机器能访问的 Harness 地址。提前在控制端配置 SSH 凭据，避免把密码、密钥或令牌发到聊天中。

1. JAgent 阅读内置的 `runner-setup` Skill，查找可复用的设备和 Agent。
2. 如需安装，当前设备上的 Project 通过 SSH 在目标机器部署 [Desktop Runner](../../sdk/node/README.zh-CN.md)，配置启动方式和日志。
3. 首次接入设备时，[批准配对码](access.md#remote-harness-and-frontend-local-runner)，并在目标终端确认账号。
4. JAgent 确认设备在线后，在同一个 Harness 中创建或复用 Build Agent。可以在 **Settings → My Devices → Details** 核对设备 ID。

对于一次性环境，可以要求整个任务验收后停止专用 Runner，保留 Agent 和项目文件以便复用。`runner-setup` 会在控制端 Project 中记录停止、重启方式及隧道归属；已有共享 Runner 保持原有生命周期。恢复时通过另一台仍在线的终端 SSH 启动，或在目标机器本地启动；已停止的 Runner 不能靠聊天自我唤醒。

| 需求或现象 | JAgent 的处理方式 |
| --- | --- |
| 同一机器上需要另一个角色和私有 Skill | `agents create` 不传 `deviceId`，复用自己当前的 Runner |
| 新仓库或新任务 | 创建 Project 或会话，通常不需要额外 Runner |
| 不同机器、工具集或独立管理的进程 | 通过 Project 准备环境，确认 Runner 注册后再按其 ID 创建 Agent |
| Runner 状态目录被占用 | 复用已有进程；明确需要第二个 Runner 时使用独立、持久的 `--home` |
| 项目归属、并发写入或目录权限冲突 | 使用有权限的项目、等待、独立 checkout 或修正权限；不能靠换身份解决 |

自动创建的项目目录按 Agent 和 Project ID 分开。Runner 的 `--home` 隔离身份和执行记录，不隔离共享文件，也不改变操作系统权限。创建 Agent 本身不需要目录，也不会启动新进程。

## 配置模型

在 **Settings → Models** 配置默认模型、服务地址和密钥。发送按钮旁的模型选择只对下一轮生效。初始模型和新增模型默认开启 **Image input**。如果模型只支持文本，请关闭此选项。已保存的设置保持不变。详见[模型选择与图片处理](configuration.md#models-and-execution-environments)和[模型凭据插件](../../server/README.md#model-credential-plugin)。

## 工具输出与会话恢复

如果模型回复达到输出上限，或工具参数不是合法的 JSON 对象，聊天界面会显示自动重试进度，最多重试两次。Agent 会保留之前的执行结果，出错批次中的工具均不会执行。详见[会话恢复](projects.md#conversation-recovery)。

单次工具输出的默认上限是 128 KiB。更大的结果保存为快照。设备工具的快照保存在原设备上，读取时需保持该设备在线。Harness 工具的快照保存在数据库中。Agent 可用 `tool_output` 搜索关键词或按字节位置读取。可以请 JAgent 调整某个项目的上限，下一次运行生效。

如果压缩后仍超出模型的上下文窗口，Harness 会暂停当前运行，在 JAgent 下创建恢复会话。JAgent 可以精简重复的工具结果，保留原文引用，再从暂停的模型调用继续。其他对话可以正常进行。详见[大输出与会话恢复](projects.md#large-tool-results)。
