# iOS 版 JAgent

[English](README.md) · [文档导航](../docs/README.zh-CN.md) · [账号接入](../docs/guides/access.md)

在 iPhone 上，你可以继续与网页和桌面应用中的同一个 JAgent 对话。登录会话会显示在 **Login Sessions** 中。手机不运行 Runner，也不会出现在 **My Devices** 中。JAgent 仍可将任务交给账号下已连接的电脑执行。

## 连接与登录

### 扫码登录

1. 在已登录的网页或桌面控制台中打开 **Settings → Login Sessions → Sign in on iPhone**。
2. 在 iPhone 上打开 JAgent，点 **Scan QR code** 并允许使用相机。请在 60 秒内扫描二维码。
3. 核对服务器地址和账号，点 **Continue**。应用会记住服务器地址。

请勿分享二维码，任何扫码者都可用它登录一次。关闭对话框会取消尚未使用的二维码。请使用当前源码版本的 Harness 和控制台，确保手机可以通过 HTTPS 访问。固定服务器版本只接受该服务器的二维码。

### 手动登录

如果身边没有已登录的电脑，点 **Enter server address**，输入无需重定向的 HTTPS 地址，例如 `https://jagent.example.com`，然后点 **Continue**。不要加 `/api/v1` 等路径。自行部署时请参阅[快速启动](../QUICK_START.md#use-a-remote-harness)。

- 输入用户名和密码登录。如果服务端开放注册，也可以点 **Create account** 创建账号。
- 如需免密登录，选择 **Sign in with pairing**。在已登录的网页或桌面控制台中打开 **Settings → Login Sessions → Pair another client**，在五分钟内输入手机上的配对码。批准 **JAgent iOS** 的请求后，在手机上核对账号并点 **Continue**。

应用会将该服务器的登录会话保存在系统钥匙串中。切换账号前，请打开 **Chats → Sign out** 退出登录。

## 使用聊天

- 在 **Chats → Appearance** 中选择跟随系统、浅色或深色。
- 可直接调节回复中的[交互式图表](../docs/guides/agents.zh-CN.md#交互式图表)，点 **Export PNG** 保存或分享当前图片。
- 回复完成后，应用在本机显示[行内和独立的数学公式](../docs/guides/agents.zh-CN.md)。

- 点 **New chat** 开始新对话，或打开 **Chats** 按标题搜索并继续之前的对话。点 **Earlier messages** 加载更早的消息。
- 点 **+ → Choose Files** 添加源代码、文档、压缩包或其他文件，也可以用 **Photo Library** 选图或 **Take Photo** 拍照。每条消息可混合添加最多四个附件，单个不超过 10 MiB，合计不超过 20 MiB。可以只发附件。
- 点照片缩略图可查看大图。通过 **Choose Files** 选取的 PNG、JPEG、GIF 和 WebP 图片也支持预览，其他文件显示名称和大小。发送前点 **×** 可移除附件，发送后点文件可保存或分享。
- 发送时附件会上传到 Harness。图片和 JAgent 使用的文件内容也可能发送给模型供应商。
- 回复会陆续显示。Harness 接收消息后，你可以关闭应用，稍后重新打开对话查看结果。
- JAgent 回复时，清空输入框并点按方形按钮可停止当前回复。已委派给电脑的任务可能会继续执行。

### 从其他应用分享

1. 先打开 JAgent 并登录。在 Safari、照片、文件或其他应用中选中文字、链接、图片或文件，点 **分享 → JAgent**。如果没看到 JAgent，可在 **更多** 中查找。
2. 确认分享内容和接收账号。默认使用 **New chat** 新建对话，也可点 **Chat** 选择已有对话。需要时可补充要求，例如“帮我总结一下”。
3. 点 **Send**。Harness 接收消息后，分享面板会关闭。打开 JAgent 的 **Chats** 查看回复。

分享扩展沿用 JAgent 的登录状态和聊天附件限制。分享链接时发送的是网址。点 **Cancel** 即可放弃草稿，内容不会发送。

### 语音输入

点 **Dictate message** 麦克风按钮，按提示允许使用麦克风和语音识别。即使已经输入文字或添加附件，也可以继续语音输入。说话时，识别出的文字会实时显示。

点 **Done** 将识别出的文字追加到草稿末尾，或点 **Cancel** 仅放弃本次语音输入。检查或修改消息后，点 **Send** 发送。回复会显示在屏幕上。

Harness 只接收你发送的文字和附件。iOS [可能会将音频发送给 Apple 进行语音识别](https://developer.apple.com/documentation/speech/asking-permission-to-use-speech-recognition)。

## TestFlight 测试

收到邀请后，在 iPhone 上安装 Apple 的 **TestFlight**，用这台手机打开邀请，点 **接受 → 安装**。启动 JAgent，扫描控制台中的登录二维码。如果之前使用的开发版 Bundle ID 不同，两个版本的登录状态相互独立。

## 从源码构建

首次用 Xcode 构建前，或在图表源码及依赖更新后，请在仓库根目录使用 Node.js 22.18 或更高版本打包离线图表组件。构建控制台也会生成 `console/public/visualization.html`。

```sh
npm ci --prefix console
npm run visualization --prefix console
```

在 macOS 上用 Xcode 打开 [ios/JAgent.xcodeproj](ios/JAgent.xcodeproj)。应用使用 SwiftUI，支持 iOS 17 及以上版本。选择 **JAgent** 方案和模拟器或 iPhone，点击 **Run**。应用内含 **JAgentShare** 分享扩展。

在真机上运行前，请在 **Signing & Capabilities** 中为 **JAgent** 和 **JAgentShare** 选择同一个开发团队。官方 Bundle ID 为 `io.github.differentialmanifold.jagent`。若使用其他开发团队签名，请在项目的 **Build Settings** 中设置自己的 `JAGENT_BUNDLE_ID`，扩展的 Bundle ID 和共享钥匙串访问组会随之更新。

- **模拟器** — 如果 Harness 在同一台 Mac 上使用默认端口运行，可输入 `http://127.0.0.1:18181`。应用只允许回环地址使用 HTTP。真机请使用手机可访问的 HTTPS 地址。
- **固定服务器** — 在 JAgent 目标的 **Build Settings** 中将 `JAGENT_SERVER_URL` 设为服务器的 HTTPS 地址，应用会隐藏地址输入框和切换入口。留空时，用户可以自行指定服务器。

在 Xcode 中选择 **Product → Test** 运行 iOS 单元测试。可选的聊天测试会注册账号并发送消息。请使用临时的本地 Harness 和测试模型，保持 `JAGENT_SERVER_URL` 为空，并在执行 `xcodebuild test` 时设置 `TEST_RUNNER_JAGENT_IOS_TEST_SERVER=http://127.0.0.1:18181`。

Android 客户端仍在规划中。
