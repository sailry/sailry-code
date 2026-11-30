# Work sources

Open a group conversation and bind a project under **Responsible projects**. Open the project's menu to edit its charter, automation or engineering sources. A project has one lead group. Unbinding returns it to Sailry. The group can receive channel messages without a project and can still mention other accessible projects.

## Engineering sources

Each engineering source polls into its project's pending triage. The group inspector shows pending feedback for its responsible projects. Promoting a request creates a linked card. Write-back requires selecting the corresponding actions and granting the connector account the necessary permissions.

| Source | Configuration | Incoming feedback |
| --- | --- | --- |
| GitHub | Repository owner and name | Issues, pull requests and failed Actions runs |
| GitLab | Full project path, including subgroups | Issues, merge requests and failed pipelines |
| Gitee | Owner and repository | Issues and pull requests |
| Gitea / Forgejo | Instance, owner and repository | Issues and pull requests |
| Bitbucket Cloud | Workspace and repository | Pull requests and failed pipelines |
| Sentry | Organization, project and issue query | Error groups |
| Linear | Team key and optional states | Team issues |
| Jira | Project key and optional JQL filter | Project issues |
| RSS / Atom | Feed URL and optional matching HTTPS connector | Feed entries, read-only |

Bitbucket Cloud removed its native issue tracker on August 20, 2026. Configure a Jira source for issues managed in Jira. [Bitbucket Cloud changelog](https://developer.atlassian.com/cloud/bitbucket/changelog/).

Choose a connected account in the source editor. The Node uses that account's credentials and allowed HTTPS origins. GitHub sources can collect repository issues, pull requests and failed Actions runs. Delivery or acceptance can add an issue comment. Acceptance can close a linked issue. The account needs read access to the selected feeds and issue write access for write-back. [GitHub issue comments](https://docs.github.com/en/rest/issues/comments#create-an-issue-comment) and [issue updates](https://docs.github.com/en/rest/issues/issues#update-an-issue).

For Sentry, enter the organization and project slugs and an issue search query. Comments on delivery and acceptance use the issue's organization-scoped comments endpoint after checking its actual project. Use a token authorized to create notes as a user or service account. Sentry labels this endpoint private in its implementation, so support depends on the installed Sentry version. The resolution option asks Sentry to resolve the selected issue in the next release after the linked Work card is accepted. [Sentry issue notes](https://github.com/getsentry/sentry/blob/master/src/sentry/issues/endpoints/group_notes.py) and [bulk issue updates](https://docs.sentry.io/api/events/bulk-mutate-a-list-of-issues/).

The Node records a write intent before each remote request. Rate-limited requests can be retried. An interrupted request or ambiguous server response leaves the effect reserved. On redelivery, the Node reads the original issue or searches its comments for the recorded marker. An unverified outcome stays visible in the source's error detail and never creates a second comment or close request.

## Group channels and project plugins

Use **External channels** in the group inspector to select an installed IM plugin, configure its external target and optionally choose a project. Existing native Feishu bindings can still be listed and removed. New Feishu bindings use an installed channel plugin. Project settings also support plugin-provided engineering feeds.

The Node derives the installed package identity and callback scope. Each exchange requires an enabled binding owned by that package. An unscoped Node callback can enumerate the package's enabled bindings across groups. A project-scoped callback can access only its own project.

| Method | Input | Result |
| --- | --- | --- |
| `bindings()` | No input | `{bindings: [{source_id, target, project?, target_recipient?, allow_owner_commands?, owner_external_id?, external_members?, config?}]}` for enabled bindings |
| `report(input)` | `{source_id, event_id, external_id, title, body?, url?, revision?}` | `{triage_id, inbox_id}` |
| `reportOwnerMessage(input)` | `{source_id, event_id, external_id, sender_id, text, sender_name?, sender_avatar?, channel_name?, thread_id?, reply_to?, mentioned_bot?, direct?}` | `{session, target_recipient, turn?, triage_id?, inbox_id?}` |
| `claim(input)` | `{source_id, claim_id}` | `{delivery, can_send}` |
| `ack(input)` | `{source_id, claim_id, delivery_id, outcome, receipt?}` | `{id, outcome}` |

Supply the upstream event identity as `event_id` and its issue or request identity as `external_id`. Each may contain up to 128 bytes. An exact replay returns the original Work receipt. Reusing an event ID with changed content produces a revision conflict. Subsequent upstream updates use their own event IDs and the same external ID. Titles and bodies hold up to 256 and 2,048 bytes respectively. Submitted text is external data. Each newly reported request is available for human or authorized project triage.

When a linked card delivers work or is accepted — or when a turn created via `reportOwnerMessage` finishes — Work records the requested write-back with that board or turn change and emits `work.delivery.queued` on the Node's Domain Event Bus to wake the plugin's managed delivery/WebSocket callback. Claim with a stable ID saved by the plugin before calling. A delivery includes `id`, `external_id`, `event` (`delivered`, `accepted`, or `turn_reply`), `title`, `state` and optional `summary`, `detail` and `receipt`. An empty queue returns `delivery: null`.

### External members and replies

The plugin must authenticate the upstream sender before submitting the platform user ID. The Node checks that ID against the binding. The sender name, HTTPS avatar and channel label are display fields.

- An **owner** can start a turn when the binding enables owner commands, the plugin holds `work.sources.owner_command`, and the message directly addresses or mentions the bot. The legacy owner ID remains valid.
- A **member** can post to the group transcript. Requests also appear in the inbox for confirmation. A project binding adds a project triage item.
- An **observer** can post to the transcript. Member and observer posts are stored as display-only messages and consume no model turn.
- Unknown senders cannot submit channel messages. A plugin can route ordinary feedback through `report` for triage.

Turn replies retain the incoming `thread_id` and `reply_to`. When a reply target is omitted the turn reply uses the original external message ID. A task created from a channel report retains its source binding. Enable delivery or acceptance notifications in that channel to send the corresponding task event to the original report thread. Ordinary local chat messages and unrelated project tasks stay local.

- **Generic outbound WebSocket supervisor (`network.websocket`)**: Plugins that declare `websocket` (`allowed_origins`, `handlers`: `connect`, `on_frame`, optional `on_tick`, and optional `tick_seconds`) and request `network.websocket` do not need to manage raw sockets. Harness maintains one outbound RFC 6455 TLS connection per plugin connection key, shared across its enabled bindings with SSRF IP filtering, origin pinning, automatic exponential backoff, Ping/Pong keepalive, and live status reporting (`channel.ws.status` on the Domain Event Bus).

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
