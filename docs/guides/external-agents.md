# Connect Codex or another assistant to JAgent

[Documentation](../README.md) · [中文](external-agents.zh-CN.md) · [Personal Agents](agents.md)

The [JAgent Skill](../../skills/jagent/SKILL.md) teaches an external assistant how to choose a chat, send a goal and verify the result. Its Node.js client talks directly to the Harness over HTTP. You can follow the same conversation in **Chat**. No MCP configuration is required.

## Install the Skill

1. In the web or desktop app, open **Settings → Advanced → External agents → Download JAgent Skill**. The ZIP contains instructions, an HTTP client and its API reference. It contains no credentials or personal knowledge.
2. Extract the `jagent` folder into the **external assistant’s** Skills directory. Keep `SKILL.md`, `scripts/` and `references/` together. For [Codex](https://developers.openai.com/codex/skills/), use `~/.agents/skills/jagent/` for your account or `.agents/skills/jagent/` in a single repository.
3. Make Node.js 22.18+ available in the assistant's environment. No npm install is required.

You can also use the release asset `jagent-skill-<version>.zip` or copy [`skills/jagent/`](../../skills/jagent) from this repository.

## Pair an assistant

1. Give the assistant your Harness base URL and ask it to connect. For example, “Use the JAgent Skill to pair with https://jagent.example.com as Codex on laptop.” Use HTTPS for remote servers. The client reads `JAGENT_SERVER_URL` without `/api/v1` and defaults to `http://127.0.0.1:18181`.
2. Sign in to your account and open **Settings → Advanced → External agents → Pair assistant**. Enter the assistant’s five-minute code. Check the name, code, account and permissions. Reject any request you did not initiate.
3. Approve and tell the assistant to finish pairing. Stay signed in until **Awaiting assistant** changes to **Access granted**. The assistant saves its token locally and verifies the account with `whoami`. You can revoke access even before it finishes.

The Skill keeps one token per Harness address under `~/.jagent/external/`. Use a separate private `JAGENT_SKILL_HOME` for each assistant sharing the same computer account. Keep this directory out of version control.

Pair each trusted assistant separately. It can read your JAgent chats and tasks, list models and send goals that may run tools on your devices. Never share passwords, tokens or device secrets. Leave the local launcher’s `data/go-user.env` on the Harness host.

## Revoke access

Under **Assistant access**, select **Revoke** beside the assistant’s name and confirm **Revoke access**. This cancels a pending approval or blocks future requests immediately. Already accepted work can continue. To reconnect, pair again.

Access has no fixed expiry and survives sign-out. Setting, changing or resetting the [account password](access.md) or disabling the account revokes access for all assistants.

## Verify access and delegate a task

Ask the assistant to check the connection without creating work.

> Use the JAgent Skill to check which account I’m connected to and list my ordinary chats. Show their titles and running status without sending a message.

To check the client directly, run this from the extracted `jagent` folder in the same environment used for pairing.

```sh
node scripts/jagent.mts whoami
node scripts/jagent.mts conversations
```

Check the account returned by `whoami` before proceeding. The CLI lists only ordinary chats. A `401` means the token is missing, invalid or revoked. Check the server address and pair again if needed. An existing `JAGENT_USER_TOKEN` overrides saved access and must be unset before pairing.

Then describe the outcome, execution device and acceptance criteria. Connect a [Runner](../../QUICK_START.md#install-and-start) first for device work.

> Use JAgent to build a small Go todo CLI on my Desktop Runner. Test that saved items survive a restart. Follow the task and report the results with evidence.

JAgent handles delegation. Keep the returned `sessionId` and `messageId`. A `DONE` decision can leave Projects or scheduled checks running. Check tasks and history before reporting completion. If delivery is uncertain, check the original message ID before retrying with that same ID.

See the [HTTP and SDK reference](../../skills/jagent/references/api.md) for commands, examples and history cursors.
