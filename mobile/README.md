# JAgent for iOS

[简体中文](README.zh-CN.md) · [Documentation](../docs/README.md) · [Account access](../docs/guides/access.md)

Chat with the same JAgent you use on the web and Desktop. Your iPhone sign-in appears in **Login Sessions**. The app has no Runner, so the phone stays out of **My Devices**. JAgent can delegate work to computers connected to your account.

## Connect and sign in

### Scan a QR code

1. In a signed-in web or Desktop Console, open **Settings → Login Sessions → Sign in on iPhone**.
2. On your iPhone, open JAgent, tap **Scan QR code** and allow camera access. Scan the code within 60 seconds.
3. Check the server and account, then tap **Continue**. JAgent remembers the address for future launches.

Keep the QR private. Anyone who scans it can sign in once. Closing the dialog cancels the unused code. Use the updated Harness and Console from this checkout at an HTTPS address reachable from your phone. A single-server build accepts only its configured address.

### Sign in manually

If you don’t have a signed-in computer, tap **Enter server address**. Enter the final HTTPS origin, such as `https://jagent.example.com`, and tap **Continue**. Omit the path, including `/api/v1`. The app rejects redirects. For self-hosting, see the [Quick start](../QUICK_START.md#use-a-remote-harness).

- Sign in with your username and password, or tap **Create account** if registration is enabled.
- For passwordless access, choose **Sign in with pairing**. Enter the code within five minutes in **Settings → Login Sessions → Pair another client** on a signed-in web or Desktop Console. Approve **JAgent iOS**, check the account on your phone and tap **Continue**.

The app saves the session in Keychain for that server. To switch accounts, open **Chats → Sign out**.

## Use chat

- Choose **Chats → Appearance** to follow the system or select **Light** or **Dark**.
- Adjust [interactive charts](../docs/guides/agents.md#interactive-charts) in a reply. Tap **Export PNG** to save or share the current plot.
- Completed replies display [inline and standalone math formulas](../docs/guides/agents.md) on the device.

- Tap **New chat** or open **Chats** to search by title and continue a conversation. Tap **Earlier messages** for more history.
- Tap **+ → Choose Files** to attach source code, documents, archives or other files. You can also use **Photo Library** or **Take Photo**. Mix up to four attachments per message, up to 10 MiB each and 20 MiB total. You can send them without typing a message.
- Tap a photo thumbnail to enlarge it. Files selected as PNG, JPEG, GIF or WebP also have previews. Other files show their name and size. Tap **×** to remove an attachment before sending, or tap a sent file to save or share it.
- Sending uploads attachments to the Harness. Images and file content used by JAgent may reach the model provider.
- Follow replies as they arrive. Once the Harness accepts a message, you can close the app. Open the conversation again to see the results.
- While JAgent is replying, leave the message field empty and tap the square to stop the current reply. Work already delegated to a computer can continue.

### Share from another app

1. Open JAgent once and sign in. In Safari, Photos, Files or another app, select text, a link, images or files and tap **Share → JAgent**. Look under **More** if needed.
2. Review the items and destination account. Keep **New chat** or pick an existing conversation under **Chat**. You can add a request such as “Summarize this.”
3. Tap **Send**. The sheet closes when the Harness accepts the message. Open **Chats** in JAgent to read the reply.

The extension uses your JAgent sign-in and the same attachment limits as chat. Sharing a link sends its URL. **Cancel** discards the draft without sending it.

### Dictate a message

Tap the **Dictate message** microphone, even if you’ve already typed text or attached files. Allow **Microphone** and **Speech Recognition** when prompted. Words appear as you speak.

Tap **Done** to append the transcription to your draft or **Cancel** to discard just this dictation. Review or edit the message, then tap **Send**. Replies appear on screen.

The Harness receives only the text and attachments you send. iOS [may send audio to Apple for recognition](https://developer.apple.com/documentation/speech/asking-permission-to-use-speech-recognition).

## TestFlight

If invited, install Apple’s **TestFlight** on your iPhone, open the invitation on that phone and tap **Accept → Install**. Launch JAgent and scan a sign-in QR code from your Console. A development build with a different bundle ID keeps its own login.

## Build from source

From the repository root, use Node.js 22.18+ to bundle the offline chart renderer before the first Xcode build and after changes to its source or dependencies. Building the Console also generates `console/public/visualization.html`.

```sh
npm ci --prefix console
npm run visualization --prefix console
```

Open [ios/JAgent.xcodeproj](ios/JAgent.xcodeproj) in Xcode on macOS. The SwiftUI app targets iOS 17 or later. Select the **JAgent** scheme, choose a simulator or iPhone and click **Run**. The app includes the **JAgentShare** extension.

For a physical iPhone, select the same team for **JAgent** and **JAgentShare** under **Signing & Capabilities**. The official bundle ID is `io.github.differentialmanifold.jagent`. When signing with another team, set your own `JAGENT_BUNDLE_ID` in the project’s **Build Settings**. The extension bundle ID and shared Keychain group follow that setting.

- **Simulator** — For a Harness running on the same Mac with the default port, enter `http://127.0.0.1:18181`. HTTP is allowed only on loopback. On a phone, use a reachable HTTPS address.
- **Single-server build** — Set `JAGENT_SERVER_URL` under the JAgent target’s **Build Settings** to the HTTPS origin. This hides the address field and server switcher. Leave it empty for self-hosted users who choose their own server.

Use **Product → Test** for the iOS unit tests. The optional chat test creates an account and sends messages. To run it with a disposable local Harness and a test model, set `TEST_RUNNER_JAGENT_IOS_TEST_SERVER=http://127.0.0.1:18181` when running `xcodebuild test` and leave `JAGENT_SERVER_URL` empty.

An Android client is planned.
