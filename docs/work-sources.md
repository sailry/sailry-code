# Work sources

In the conversation sidebar, right-click a project, open **Project settings** and select **Sources**. Each source belongs to one project on its execution Node. Enable the incoming feeds and the individual write-back actions you want. External requests appear in **Activity** for triage. Promoting a request creates a linked card.

## GitHub and Sentry

Choose a connected account in the source editor. The Node uses that account's credentials and allowed HTTPS origins. GitHub sources can collect repository issues, pull requests and failed Actions runs. Delivery or acceptance can add an issue comment. Acceptance can close a linked issue. The account needs read access to the selected feeds and issue write access for write-back. [GitHub issue comments](https://docs.github.com/en/rest/issues/comments#create-an-issue-comment) and [issue updates](https://docs.github.com/en/rest/issues/issues#update-an-issue).

For Sentry, enter the organization and project slugs and an issue search query. Comments on delivery and acceptance use the issue's organization-scoped comments endpoint after checking its actual project. Use a token authorized to create notes as a user or service account. Sentry labels this endpoint private in its implementation, so support depends on the installed Sentry version. The resolution option asks Sentry to resolve the selected issue in the next release after the linked Work card is accepted. [Sentry issue notes](https://github.com/getsentry/sentry/blob/master/src/sentry/issues/endpoints/group_notes.py) and [bulk issue updates](https://docs.sentry.io/api/events/bulk-mutate-a-list-of-issues/).

The Node records a write intent before each remote request. Rate-limited requests can be retried. An interrupted request or ambiguous server response leaves the effect reserved. On redelivery, the Node reads the original issue or searches its comments for the recorded marker. An unverified outcome stays visible in the source's error detail and never creates a second comment or close request.

## Feishu

1. Create and publish a tenant app with a bot. Subscribe to `im.message.receive_v1` using a long connection and add the bot to the group. Grant permission to receive all group messages, `im:message.group_msg`, for requests from group members. [Feishu message events](https://open.feishu.cn/document/server-docs/im-v1/message/events/receive) and [group permissions](https://open.feishu.cn/document/develop-robots/add-bot-to-external-group).
2. On the execution Node, set `SAILRY_FEISHU_APP_SECRET_FILE_<UPPERCASE_APP_ID>` to the path of an app-secret file mounted by the service manager. The file must be readable by the Node and private to its account (for example mode 0400 on Unix). For App ID `cli_a1b2`, the variable is `SAILRY_FEISHU_APP_SECRET_FILE_CLI_A1B2`. Restart the Node after changing its environment. The project settings store the app ID, group chat ID and the local owner's app-scoped Feishu open ID.
3. Select **Feishu** in Sources. Enter the `cli_…` app ID, `oc_…` chat ID and your `ou_…` open ID for this application. Save and enable the source. A group has one project binding per application.

The Node authenticates to Feishu, obtains the bot's open ID and connects to the TLS WebSocket endpoint Feishu provides. The platform event's application and group must match the binding. A text message enters the continuous Sailry conversation with a project reference when its authenticated sender is the configured user and its structured mentions contain the bot. Other messages in that group enter the project's inbox. Each message ID has a durable receipt across reconnects. [Feishu WebSocket protocol and acknowledgments](https://github.com/larksuite/oapi-sdk-go/tree/v3_main/ws).

## Plugin source contract

Install and enable the plugin. In Sources, choose **Plugin**, select an enabled package that declares the `work.sources` action, enter its external target, and enable the desired delivery and acceptance updates. A new binding is required to change its package or external target. The package owns its external connection.

The host SDK exposes `workSources` to authorized project-scoped Node plugin callbacks. The runtime supplies the installed package identity and project. The owner chooses bindings in project settings. All four operations reject access to another package's binding or project.

| Method | Input | Result |
| --- | --- | --- |
| `bindings()` | No input | `{bindings: [{source_id, target, project?, target_recipient?, allow_owner_commands?, owner_external_id?, config?}]}` for enabled bindings |
| `report(input)` | `{source_id, event_id, external_id, title, body?, url?, revision?}` | `{triage_id, inbox_id}` |
| `reportOwnerMessage(input)` | `{source_id, event_id, external_id, sender_id, text, mentioned_bot?, direct?}` | `{turn, session, target_recipient}` |
| `claim(input)` | `{source_id, claim_id}` | `{delivery, can_send}` |
| `ack(input)` | `{source_id, claim_id, delivery_id, outcome, receipt?}` | `{id, outcome}` |

Supply the upstream event identity as `event_id` and its issue or request identity as `external_id`. Each may contain up to 128 bytes. An exact replay returns the original Work receipt. Reusing an event ID with changed content produces a revision conflict. Subsequent upstream updates use their own event IDs and the same external ID. Titles and bodies hold up to 256 and 2,048 bytes respectively. Submitted text is external data. Each newly reported request is available for human or authorized project triage.

When a linked card delivers work or is accepted — or when a turn created via `reportOwnerMessage` finishes — Work records the requested write-back with that board or turn change and emits `work.delivery.queued` on the Node's Domain Event Bus to wake the plugin's managed delivery/WebSocket callback. Claim with a stable ID saved by the plugin before calling. A delivery includes `id`, `external_id`, `event` (`delivered`, `accepted`, or `turn_reply`), `title`, `state` and optional `summary`, `detail` and `receipt`. An empty queue returns `delivery: null`.

### Bot / Group channel binding, owner commands, and generic WebSocket runtime

External IM plugins (such as WeCom, DingTalk, Slack, or plugin-hosted Feishu) can bind directly to a **Bot (`role:<id>`)** or **Group (`team:<id>`)** — optionally without pinning a single project — instead of routing exclusively to Sailry:

- **Declarative `work_source` metadata**: Declare `work_source` in `extensions["dev.sailry.platform"]` with a localized `label` and optional `fields` (`key`, `label`, `placeholder`, `required`). Desktop Settings renders these fields automatically and shows bound channels in the Bot/Group inspector.
- **Owner command routing (`work.sources.owner_command`)**: Plugins that also request the `work.sources.owner_command` action can call `workSources.reportOwnerMessage(...)` when the user enables **Allow owner commands (`@Bot`)** and sets their **Owner external ID**. The Node verifies that `sender_id` matches `owner_external_id` and that `mentioned_bot` or `direct` is true, then routes the message into the bound Bot (`bot_desk`), Group (`squad_desk`), or Sailry conversation. When that turn completes, Sailry Code's `OnTurnCompleted` observer queues a `turn_reply` delivery back to the plugin.
- **Generic outbound WebSocket supervisor (`network.websocket`)**: Plugins that declare `websocket` (`allowed_origins`, `handlers`: `connect`, `on_frame`, optional `on_tick`, and optional `tick_seconds`) and request `network.websocket` do not need to manage raw sockets. Harness maintains one outbound RFC 6455 TLS connection per enabled binding with SSRF IP filtering, origin pinning, automatic exponential backoff, Ping/Pong keepalive, and live status reporting (`channel.ws.status` on the Domain Event Bus).

#### Declarative IM channel plugin example (WeCom / Feishu)

```json
{
  "$schema": "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json",
  "name": "wecom-channel",
  "version": "1.0.0",
  "extensions": {
    "dev.sailry.platform": {
      "api_version": "v1",
      "actions": ["work.sources", "work.sources.owner_command", "network.websocket"],
      "work_source": {
        "label": { "default": "WeCom", "localized": { "zh-CN": "企业微信" } },
        "fields": [
          { "key": "corp_id", "label": { "default": "Corp ID", "localized": { "zh-CN": "企业 ID" } }, "required": true }
        ]
      },
      "websocket": {
        "allowed_origins": ["wss://openws.work.weixin.qq.com"],
        "handlers": { "connect": "wsConnect", "on_frame": "wsOnFrame", "on_tick": "wsTick" },
        "tick_seconds": 30
      },
      "host": {
        "entry": "dev.sailry.platform/host/main.js",
        "resources": ["dev.sailry.platform/host/main.js"],
        "handlers": ["wsConnect", "wsOnFrame", "wsTick"]
      }
    }
  }
}
```

Only the first successful claim returns `can_send: true`. Send the remote operation once and use the delivery ID as the provider's idempotency key where supported. Replaying a claim with an assigned delivery returns that same delivery with `can_send: false`. Inspect the original provider operation when a response is lost. Acknowledge `succeeded`, `failed` or `unknown` with the original claim and delivery IDs. A later inspection can settle an unknown result. A confirmed final receipt is immutable.

### Project handler example

In `plugin.json`, declare `work.sources` in `extensions["dev.sailry.platform"].actions` and register the Node handler. This example is a minimal manifest for a package named `example-helpdesk`.

```json
{
  "$schema": "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json",
  "name": "example-helpdesk",
  "version": "1.0.0",
  "extensions": {
    "dev.sailry.platform": {
      "api_version": "v1",
      "actions": ["work.sources"],
      "host": {
        "entry": "dev.sailry.platform/host/main.js",
        "resources": ["dev.sailry.platform/host/main.js"],
        "handlers": ["reportTicket"]
      }
    }
  }
}
```

Place this handler in `dev.sailry.platform/host/main.js`. Invoke it within the configured project using an event from your upstream connector. For a ticket update, keep the ticket ID and send the upstream update's own event ID.

```js
import {workSources} from 'sailry/sdk'

export async function reportTicket({queue, eventId, ticketId, title, body, url}) {
  const {bindings} = await workSources.bindings()
  const source = bindings.find(entry => entry.target === queue)
  if (!source) throw new Error('No enabled project binding for this queue')
  return workSources.report({
    source_id: source.source_id,
    event_id: eventId,
    external_id: ticketId,
    title,
    body,
    url
  })
}
```

The installed-package integration test exercises reporting, claiming delivery, reconciling replay and acknowledging the result. [Work source plugin integration example](../internal/assembly/codehost/assistant_package_source_contract_test.go).
