# Configuration and Skills

[Documentation](../README.md) · [Projects](projects.md) · [Personal Agents](agents.md)

Open **Settings** for your account and the current Agent. JAgent is selected by default. To inspect a colleague, go to **Settings → Advanced → Agents**, choose **Open**, then return to **Settings**. Each Project has its own **Configuration** tab.

## Choose a scope

| Scope | What belongs here | Console entry |
| --- | --- | --- |
| This client | System, Light or Dark theme | Settings → Appearance |
| Project defaults | Shared Project instructions | Settings → Advanced → Project defaults |
| One Project | Its instructions, MCP servers and enabled tools | Project → Configuration |
| Agent availability | [Profiles and built-in Agent switches](agents.md#manage-the-agent) and local-only [Evolution modes](evolution.md) | Settings → Advanced → Agents |
| Agent defaults | Shared Agent instructions | Settings → Advanced → Agent defaults |
| One Agent | Its instructions, tool operations, assigned device and channels | Settings |
| One Agent | Manage Skill files, MCP servers and availability | Settings → Skills & MCP |
| Agent knowledge | The account wiki, learning history and search | Knowledge |

The Agent selects Skills and MCP tools when sending work to a Project. Each Project chat has its own selection.

## Models and execution environments

In **Settings → Models**, configure **Model**, **Base URL** and **API key**, matching the environment setup in Quick start. The initial model displays the values from `JAGENT_MODEL`, `JAGENT_OPENAI_BASE_URL` and `JAGENT_OPENAI_API_KEY` and is editable like any other entry. Saving stores the configuration in the database; saved settings take priority on restart without rewriting environment variables. Keys are masked; leave the key blank to retain it. Save, then use **Test connection** to check connectivity.

**Image input** is on by default for the initial model and newly added models. Turn it off for text-only models so the Harness sends attachment references without image data. Existing saved settings stay unchanged. **Test connection** checks text only.

If the provider returns HTTP 400 or 422 for a request containing images, Chat shows the failed turn and marks the unanswered input **Not included in future context**. The Harness automatically retries once in a new turn. You may see your question twice. The original keeps its images for viewing. The retry sends the text and attachment references and tells the model why the images were omitted.

After a successful retry, the rest of that run uses text only. Later messages do not resend the rejected images. New images in a new run use your saved **Image input** setting. [Other files](agents.md#attach-files-and-images) remain available by ID throughout the retry. If the retry fails, the Harness reports the original error.

**More options** contains provider settings, context size, an idle timeout and an optional capability description. The timeout fails a call when the connection cannot be opened or no further bytes arrive for that many seconds. A streamed answer may continue past it while the provider keeps sending data.

Under **More options**, leave **Output token limit** blank to use the provider’s default. If the provider accepts `max_completion_tokens`, set a positive limit below **Context window (tokens)** to reserve that much space for each response. A larger reserve leaves less room for input. Save the change before starting a new run. See [conversation recovery](projects.md#conversation-recovery) if responses keep getting cut off.

When a provider reports token counts, hover over or focus the ring beside the model selector in Chat to see **Last reported usage**. It shows the total for that call against the model’s configured context window, with input and output counts when available. The next request can include new tool results or a compacted history. For streamed replies, enable **Include token usage** if your provider supports it.

The model beside **Send** applies to the next run. Agents and Projects do not have a permanent model. For delegated work, an explicit configured name or ID takes priority; unknown or ambiguous names are rejected. Otherwise ordinary work uses the default. For visual inspection, the Harness uses the default if it supports images, or the first enabled image-capable model in the list. An explicit text-only selection or an empty vision catalog produces an error instead of silently substituting a model. Runs keep their selected configuration across Runner exchanges.

A text-only model receives attachment references, not pixels. It can return an image or pass it to a Project session or another Agent for inspection. Original images selected for a final web reply remain in that conversation after the Runner disconnects.

### Which device runs my tools?

**Settings → My Devices** marks the first device as **JAgent default**. **This device** identifies the computer associated with the current Desktop login. These can be different computers. Availability refreshes automatically while you view this list. Select **Refresh** to check immediately.

JAgent can choose another online device for a new Project. Other Agents use their assigned device. Existing Projects keep their assignment. For pairing, removal and revocation, see [device management](access.md#remote-harness-and-frontend-local-runner).

## Ask JAgent to configure JAgentHarness

You can ask JAgent to make supported Console changes directly. For example:

> Add model `<provider-model-name>` as “Image reader”, using the same provider, endpoint and stored key as `<existing-model-name>`. Enable image input, keep my current default, and test the connection.

Use actual model names and declare image support only for a model that supports it. JAgent can also update an Agent's instructions, rename a conversation, change a project's selected Runner tools, or save a Skill for an Agent.

JAgent's `harness` tool discovers operation schemas on demand and calls the same business services as Console. Available resources are:

| Resource | Supported management |
| --- | --- |
| Models | List, add, edit, remove, set default, test text connectivity |
| Agents | Profiles, lifecycle, tools, task viewing, conversations, private knowledge and undo |
| Contacts | [List mutual contacts, read recent messages and send text](agents.md#contacts) |
| Projects | List/inspect sessions, create/rename/delete sessions, select Runner tools |
| Devices | Discover terminals, inspect one machine, browse directories, remove or restore an unused Runner |
| Knowledge | Read, write or remove shared and Project-specific instructions |

Only explicit contact messages cross accounts. Contact approval stays in the Console. Other Agents and project conversations do not receive `harness`; they can delegate support requests to JAgent. It is listed under JAgent's **Settings → Tools** and can be disabled there.

Model edits preserve unrelated entries and use the same revision checks as the page. Existing keys can be reused server-side for the same provider and endpoint; they are never returned to the model. New keys should be entered in **Models**, not pasted into chat. A text connection test does not prove image support. Visual work never changes the default model.

The supported operations are explicit, not a general HTTP proxy. Existing MCP connections, credentials, channel authorization, device access and ZIP upload still use their documented Console workflows. Execution and delegation continue through the existing `projects` and `agents` tools. Browser-only preferences are separate from server configuration.

## Instructions and virtual files

Use **Instructions** to edit a Project's or defaults scope's `AGENTS.md`. Project instructions follow the shared Project rules. **Settings → Personalization** adds guidance for a specific Agent.

The Harness stores these instructions in its database. Editing them leaves your repository files unchanged.

## Understand tools and Skills

- **Tools** perform actions. The Harness runs server tools. The selected device runs local tools. Configure local tools in **Projects → Configuration → Tools**.
- **Skills** describe methods and can include scripts. Manage them under **Settings → Skills & MCP → Skill files**. See [ZIP import and script execution](skills-and-mcp.md#run-a-bundled-script).
- **MCP servers** provide remote tools. Configure the Agent’s catalog in **Skills & MCP**. See [link a Skill to MCP](skills-and-mcp.md#link-a-skill-to-mcp) for a complete example.

To let another assistant call JAgent, install the [external Agent Skill](external-agents.md) in that assistant.

## Check what the model can use

Open **Settings → Runtime Context** for an Agent or **Projects → Configuration → Runtime Context** for a Project.

- **Runtime Preview** shows the system prompt generated by current configuration, not a past request snapshot.
- **Context** lists available context resources and Skills. Discovery does not prove a Skill has been read.
- **Tools** shows the effective tool information for the selected context. The MCP configuration catalog and a session's activated tools are different views.

The Agent system prompt includes its instructions, assigned device ID, shared Dream insights and configured Skill and MCP catalog. Each incoming message or background event carries a snapshot of the conversation ID, time, originating device when known, device status and active tasks. [Wiki matches](knowledge.md#retrieval-and-dreaming) accompany the user message that triggered the search. These snapshots stay out of Runtime Preview.

JAgent can check live status with `tasks list` and `agents discover`. It gets the current revision when reading memory or Skill files. Inspect current values in **Tasks**, **Settings → My Devices** and **Knowledge**.

## Repeated tool failures

There is no fixed limit on conversation turns. Within recent tool history, if three consecutive completed tool batches all fail with identical tools, arguments and errors, the Harness asks the model to change approach. If the next batch repeats that failure, the run ends with `NO_PROGRESS` and saves the error in the conversation. Fix the blocker or send new instructions in the same conversation to continue.

This check covers both server tools and Runner results across requests. Successful calls, changed arguments or results, and new user instructions reset the streak. It does not stop successful polling or detect every possible cycle. SQL storage retains the full history while loading recent messages for this check and messages after the compaction cursor for model context.
