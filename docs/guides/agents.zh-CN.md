# 个人 Agent

[English](agents.md) | **简体中文**

[文档导航](../README.zh-CN.md) · [项目指南（英文）](projects.md)

交给 Agent 一个小开发任务，看看它如何自己创建项目、调用工具并验证结果。

## 1. 启动并认识 mainbot

按[快速启动](../../QUICK_START.md)运行程序，打开控制台，进入 **Agents → mainbot → Chat**。Harness 会为当前用户创建 mainbot 和第一个会话，第一个通过认证的 Runner 成为它的执行环境。Coding Runner 会自动准备对应版本的源码目录，方便 mainbot 回答 JAgentHarness 自身的问题。

控制台默认打开 mainbot。把目标告诉它，需要专门角色或指定机器时也一起说明。mainbot 可以通过自己的 Project 执行，也可以复用已有 Agent，或在目标 Runner 上创建 Agent。它会跟进任务，在原对话里汇报结果。你可以通过下拉框查看其他 Agent 的工作。

## 2. 发一条消息

在这个 Agent 的 **Chat** 中发送：

> 用 Go 做一个最简单的 TODO 程序：添加任务、列出任务、完成任务。任务保存在内存里，不需要界面和第三方依赖。写一个小测试验证这三个操作，运行测试，修复失败，最后告诉我文件在哪里、测试是否通过。

Runner 环境需要能运行 `go`，与 Quick start 的要求相同。

Agent 会自己安排工作。打开它的 **Projects**，可以看到创建的项目和工具执行过程；回到 Agent 的 **Chat** 查看结果。“已开始”只是进度消息，项目完成后还会继续回复结果。

每个新项目会在 Runner 上获得独立目录：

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

保持服务端、Runner 和 Agent 运行，浏览器可以关闭。服务端重启后，中断的决策会触发恢复检查，先核对已有工作，再决定是否重试。本地工具中断后可能无法确认是否已经产生效果，这时需要进一步检查或你的帮助。

也可以发送“两分钟后再检查一次这个项目的文件保存测试，只在有问题时告诉我”，体验定时跟进。选中任务，在 **Overview** 中查看 **Next check**；每次只触发一次，没有新情况时静默结束。长时间运行的外部作业需要记录作业标识和日志；定时检查本身不会让 Shell 命令一直运行。

需要周期性执行时，可以说“每个工作日按服务器时间 09:30 检查这个项目的文件保存测试，报告失败项”。在 **Schedules** 中核对任务说明和 `30 9 * * MON-FRI`。每次执行会开启新会话，建议在说明中写明项目名称或目录。[定时任务行为](knowledge.md#scheduled-tasks)

其他 Agent 的回传和 Project 后台事件会在 Chat 中显示为可展开的过程消息，并注明来源。当前 Agent 整理后的总结仍作为主要回复展示。

## 试一试：让 mainbot 把截图发回来并描述内容

在 **System Settings → Models** 为一个确实支持看图的模型开启 **Image input**。将截图放在 Coding Runner 的项目目录下，在 mainbot 的网页对话中发送：

> 打开 `<目录>` 对应的项目，根据 `screen.png` 的实际画面描述布局和颜色，把截图原图和描述一起发到当前对话。

最终回复中应该能看到可以点开的原图，刷新后仍能查看。若之前的 Project 只回复了描述，可以再说“把刚才那张截图原图附在这里”，不必重新截图或重新启动 Runner。mainbot 可以直接看收到的图片，也可以让原 Project、新的独立会话或其他 Agent 来看图。接收方拿到的是图片本身，不依赖截图所在机器或 OCR。没有可用视觉模型时仍可交付原图，但不能声称已经识别。

## 管理 Agent

- 点击会话旁的 **…** 重命名或删除。Agent 正在执行时不能删除会话；删除会清理排队消息、解除后续检查，但保留项目、记忆和 Skills。下一条飞书消息会创建新会话。
- 打开 **Configuration → Runtime Context** 查看当前模型、可用工具和可发现的 Skills。列出的 Skill 不代表模型已经读取过它。
- 打开 **Configuration → Skills & MCP** 查看内置、共享和私有 Skill，只读文件支持预览和查看原文。只有 mainbot 拥有内置的 `jagent-help` 和 `runner-setup`，它们不属于共享的 Agent defaults。浏览 Skill 不会将它加载到会话中。
- **Configuration → Tools** 选择 Agent 自己可用的服务端操作。创建时选定的 **Bound device** 决定项目在哪里执行，不代表 Agent 聊天直接拥有 Runner 的全部工具；项目工具仍在项目的 **Configuration → Tools** 中选择。
- **Configuration → Runtime Context → Runtime Preview** 展示当前配置生成的系统提示词，不是某一轮历史请求的快照。实时记忆和任务进度分别在 **Knowledge** 与 **Tasks** 查看，详见[配置指南（英文）](configuration.md)。

**Pause Agent** 阻止新决策并停止该 Agent 各会话中正在执行的决策。已经提交的项目任务和外部进程需要到 Project 中检查或停止。同一会话的消息按入队顺序执行，同一个 Agent 的不同会话可以并行。等待上下文修复只会暂停原会话；Agent 派发到同一目录的写入任务顺序执行，但不会锁住手动在该派发流程之外启动的命令。

每个 Agent 有七个可配置的工作工具，支持的操作见工具参数定义。

| 工具 | 用途 |
| --- | --- |
| `projects` | 查找或打开对应项目，检查、发送要求、调整和停止工作 |
| `agents` | 发现 Agent 和 Runner、委托工作和查看回复。mainbot 还可以创建 Agent |
| `tasks` | 追踪计划、依赖、验收依据和一次性检查 |
| `schedules` | 查看、创建、修改和暂停定时任务，也可以删除自定义任务 |
| `memory` | 检索和编辑账户共享的 Wiki，管理 Markdown 文件路径和关键词 |
| `skills` | 发现和维护自己的可复用方法 |
| `mcp` | 查看可派发的服务说明，按要求注册新的私有 MCP 服务 |
| `history` | 从过去的会话和项目工作中查找证据 |

mainbot 另外提供 `harness` 管理工具，可以按你的要求配置模型、修改 Agent、管理项目会话、选择 Runner 工具，以及安装 Instructions/Skill 文本文件。它按需查询操作参数，复用页面背后的业务服务，范围限于当前用户空间。普通 Agent 和 Project 没有这个工具；可将系统管理需求委托给 mainbot。你可以在 mainbot 的 **Configuration → Tools** 中查看或关闭它。

例如，把下面的占位符替换成实际模型名后发送给 mainbot：

> 新增 `<供应商的模型名>`，显示名叫“图片助手”，复用 `<已有模型名>` 的供应商、地址和密钥，开启图片输入。保持默认模型不变，并测试连接。

已有密钥只在服务端复用，且要求供应商和地址完全相同；新的密钥仍通过 **Models** 页面填写，不要放进聊天。连接测试只验证文本请求，不能据此宣称图片能力已验证。为一次识图任务使用视觉模型不会更改默认配置。

当前开放的操作见 [配置指南](configuration.md#ask-mainbot-to-configure-jagentharness)。MCP 凭据和已有服务配置、渠道授权、设备接入和 ZIP 上传仍使用对应的页面流程；工作执行和委托继续使用原有工具。

核心规划规则始终存在，不需要读取某个 Skill 才能启用这些工具。Agent 通过 Project 会话调查文件、执行修改并验证结果；选择 Runner 不等于给 Agent 聊天直接开放 Shell。

## 想继续体验时

- **记忆**：说“记住，我喜欢没有额外依赖的小示例”。在 **Knowledge → Wiki** 查看；同一账户里的其他 Agent 也能在后续对话中使用。
- **Skill**：任务成功后说“把这次已验证的实现和测试方法保存为可复用 Skill”。在 **Knowledge → Skills & learning** 查看。
- **飞书**：以后需要时，再从 Agent 的 **Configuration → Channels** 页按[连接指引](feishu.md)配置。

评审与撤销见[记忆与学习](knowledge.md)；通过其他助手提交目标见[外部 Agent 接入](external-agents.md)（均为英文）。

如果没有开始执行，检查模型是否支持工具调用、Runner 是否在线。如果命令失败，打开项目 Chat 查看错误，让 Agent 继续处理即可。

## 切换项目与执行环境

在同一个聊天中询问另一个独立仓库的绝对路径，Agent 会根据目录查找或创建对应项目。切回之前的话题时，原项目和任务仍可继续使用。同一仓库中的另一项工作通常只需要新会话。

Agent 在创建时绑定一个 Runner，创建项目时自动使用它。其他机器上的 Runner 可以使用 `--name mac-dev --description "安装了 Xcode 的 Mac 开发环境，构建前需确认签名配置"` 描述用途。然后告诉 Agent：

> 查找 Mac Runner 上合适的 Agent，没有就创建一个。把这个仓库的 URL、分支和验收要求交给它，请它验证 iOS 构建。检查它返回的构建证据后告诉我结果。

请提供真实的仓库 URL 和分支。委托通过普通会话异步执行，对方回复后会自动唤醒原 Agent。同一账户的 Wiki 由各 Agent 共享；项目、任务、会话和私有 Skill 保持独立；文件不会自动跨机器同步。可以切换到对应 Agent 查看其会话和项目。`agents` 工具提供查找、创建、发送和查看回复四种操作。

## 向 mainbot 询问 JAgentHarness 本身

> 解释当前版本是如何加载 Skill 的，为什么安装后可能没有在 Project 中出现。请查源码，并指出相关代码位置。

mainbot 会加载 `jagent-help`，读取登记的源码位置和版本，通过普通 Project 查询。后续复用该源码项目，不同问题可使用独立会话。源码由运行中的 Go 服务端 提供，包含该版本的 Console 源码。独立部署的页面可以通过其 `/version.json` 核对版本。改完源码不代表已经部署修复。

这两份内置 Skill 仅出现在 mainbot 的 **Configuration → Skills & MCP** 中，改名后仍然可用。其他 Agent 可通过现有 `agents` 工具向 mainbot 求助，手机 Runner 无需获取源码。

## 让 JAgent 准备一台 SSH 机器

直接在 JAgent 的聊天中发送：

> 把 `deploy@build.example.com` 配置成当前 Harness 的 Linux 执行环境。如果已有合适的 Runner 就复用，否则部署一个并保持运行。为它创建 Build Agent，最后告诉我验证过的 Runner ID 和 Agent ID。当前 Runner 已经配置好 SSH 登录；目标机器能访问的 Harness 地址是 `https://harness.example.com`。

在 mainbot 对话中要求准备执行环境时，它会通过 `skills read` 查阅内置的 `runner-setup` Skill。普通聊天只看到简短的目录说明，系统提示词不会常驻完整部署步骤，也不需要手动安装 Skill。Skill 会引导它安装经确认的 npm 包，并从目标机器验证到 Harness 的连接。[Runner 安装](../../sdk/node/README.zh-CN.md)

替换成实际地址。SSH 地址是要操作的机器，Harness 地址是现有的控制服务。Agent 仍然创建在当前 Harness 中，远程机器运行 Runner 来执行工具。不要把密码、私钥或 API Token 放进聊天，使用执行环境中已配置的凭据；缺少登录权限、必要软件或目标到 Harness 的网络连接时，需要先解决对应条件。

JAgent 先发现已有的 Runner 和 Agent，再通过自己当前 Runner 上的 Project 检查远程机器，按需部署 Coding Runner、按使用周期配置启动方式和日志。随后通过自己的 `agents` 工具检查注册与在线状态，用 Project 返回的部署证据核对 Runner ID，再创建或复用绑定该 Runner 的 Agent。这是 JAgent 自身的工作流程，不依赖外部助手的 Skill。启动方式见 [Coding Runner 指南](../../sdk/node/README.zh-CN.md)。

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

打开 **System Settings → Models**，常用配置只有 **Model、Base URL、API key**，与环境变量启动方式一致。首次直接展示 `JAGENT_MODEL`, `JAGENT_OPENAI_BASE_URL` 和 `JAGENT_OPENAI_API_KEY` 的配置，和新增模型一样支持修改；保存到数据库后优先使用，不会修改环境变量。密钥不会明文返回，同一供应商和地址下留空保留原密钥。保存后可测试连接。**Image input** 直接展示在主要配置中，能力说明和其他参数收在 **More options** 中；连接测试只验证文本连接。也可以让 mainbot 按要求管理模型配置。

需要自定义取 key 时，可以把插件以 `jagent-model-auth` 的名称安装到 Harness 服务进程的 `PATH` 中（Windows 用 `jagent-model-auth.exe`）。启动时，若未设置 `JAGENT_MODEL_AUTH_EXEC` 且环境中没有静态 API key，Harness 会按顺序在 `PATH` 的绝对目录中找到第一个可执行插件。也可以把 `JAGENT_MODEL_AUTH_EXEC` 设为插件的绝对路径，优先使用指定文件。显式设为空值可关闭自动查找。

每次向匹配的模型地址发送请求前，Harness 都会执行一次 `插件 get`，包括自动重试和会话恢复后的新请求。插件从标准输入收到 `{"version":1}`，在标准输出返回 `{"version":1,"bearerToken":"..."}`。显式返回空字符串可访问免鉴权服务。可以用任意语言编写插件，凭证的来源、缓存和刷新都由插件决定。[配置与协议](../../server/README.md#model-credential-plugin)

Agent 不固定绑定模型。发送按钮左侧直接显示默认模型名，点击可为下一轮选择其他模型。Agent 和 Project 都没有独立的 `models` 工具。你明确要求某个模型执行工作时，Agent 可以在 `projects send` 或 `agents send` 中传入该模型的完整名称或 ID；服务端仅匹配唯一名称，重名或不存在时要求澄清。未指定时普通任务使用系统默认模型；读图任务优先使用支持图片的默认模型，否则选择列表中第一个已启用且支持图片的模型。用户明确指定的模型不能读图时，会提示错误，不会擅自替换。

图片原件保留在历史中，当前模型无法接收时获得附件提示，选择支持该输入的模型后再读取原件。协议目前支持文本和图片。

## 工具输出与会话恢复

Agent 和 Project 默认将单次不超过 128 KiB（131,072 字节）的文本工具输出完整交给模型。超限时保存快照，会话保留输出 ID、大小和读取说明。模型可用 `tool_output` 搜索关键词，或按字节位置读取。可以直接告诉 mainbot「把这个项目的工具输出阈值调到 256 KiB」，它通过 `projects.outputLimit` 修改项目配置，从下一次运行起生效。

自动压缩和发送前检查使用同一份输入估算，包含推理内容、图片和工具定义。若仍需 mainbot 修复，恢复请求会列出检查点后体积最大的可见工具结果及其消息 ID。对于本地检测到的超限，每次保存修复后都会更新剩余缺口。缺口补足后，原会话立即重建请求并重试。

常规压缩后仍预计超出模型窗口、压缩无法生成有效摘要，或服务商明确返回上下文超限时，Harness 会暂停当前运行，在同一用户的 mainbot 下创建可查看的恢复会话。mainbot 检查历史，优先缩短重复的工具输出。它可以原地精简选中的消息正文，保留用户要求、关键结论和原文引用。完成后，原会话从暂停的模型调用继续，已执行的工具无需重跑。可以在 mainbot 的会话列表里查看修复过程。

**System Settings → My Devices** 展示终端的用途、平台、能力、工具和在线状态。离线任务等待 Runner 重连；浏览目录需要 Runner 在线。
