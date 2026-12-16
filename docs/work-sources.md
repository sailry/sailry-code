# Work sources

Open **Task sources** using the plug beside **Workspace**. Choose **+** to add a source, connect an account in place and choose a responsible team or Bot. Leave the scope empty to decide on projects later. For a project-bound source, the first selected project owns its sync history. You can edit the other projects later. Pausing or deleting a source leaves existing tasks intact.

## Inbox and dispatch

**Awaiting triage** lists incoming feedback. Link it to existing work, ignore it or create a linked to-do for each selected project. **Needs my attention** includes dispatch decisions and reviews. **Processed** keeps the original feedback and links to the resulting tasks. The inbox badge counts unhandled feedback and open decisions, excluding briefs.

| Handling | What happens to new feedback |
| --- | --- |
| Collect only | Wait for manual triage. This is the default for new sources. |
| Smart triage | With one target, create a to-do and ask the owner to dispatch it. With several possible targets or none, leave project selection to the owner. |
| Auto-dispatch | Requires one target. Send its existing task to the responsible team or Bot when a matching standing approval is available. Otherwise keep the dispatch decision in the inbox. |

Desktop Bot dispatch uses the `bot` module and `project_tasks.start` operation. Scope standing approvals to the intended project. Dispatch requests use the existing task ID and revision. Queuing a request does not mark the task as running. **Keep as to-do** closes the decision without requesting execution. If the contact turn ends without starting the task, the decision returns to **Needs my attention**. Retry it there or keep the existing to-do.

Enabled polling sources sync every 30 minutes. Webhooks and plugin reports arrive when their senders submit them. No project report or project lead is required for sync.

## Reports and delivery checks

Open **Project reports** beside **Inbox**. Choose a template, a Bot, the project scope and a daily, weekly or interval schedule. The Bot sends the report in a private conversation. Follow a task link such as `#T-14` to open the original task. Pausing a report leaves source sync running.

Open **Delivery checks** from the project menu to configure local commands for trusted code. Saving commands leaves the task owner and dispatch policy unchanged.

## Local webhooks

Add a **Webhook** source, give the receiver a name and save. Copy its private URL from the source inspector. A local forwarder can POST JSON to this loopback endpoint. Treat the URL as a secret. Keep it out of logs and model prompts. Remote providers need a forwarder on the machine running the Node.

```json
{"event_id":"event-102","external_id":"order-42","title":"Receipt missing","body":"Payment succeeded but the receipt did not arrive.","revision":"2"}
```

`event_id`, `external_id` and `title` are required. `body`, `url` and `revision` are optional strings. Keep the body of the HTTP request within 64 KiB. Reuse the same event ID for a retry with identical content. Use a new event ID with the same external ID for an update. A successful response contains the `triage_id`.

## Plugin task sources

Install and enable a package declaring `work.sources`. Its package name appears in the source picker. Choose the package, then enter its target, such as a queue ID. A package may serve both chat and task ingestion. In a Node callback, inspect `purpose` on each binding. Use `task` for issue feeds and `channel` for group conversations. For a task feed, use `report` with stable upstream identifiers. The Node resolves the package, owner and allowed projects. A report cannot choose its own execution scope or start an owner turn. Pausing a source hides it from `bindings()` and prevents new reports.

See the [handler example](#project-handler-example) for the manifest and JavaScript. The SDK also supports optional write-back through `claim` and `ack`. The install grant for task reporting is separate from `work.sources.owner_command`.

## Engineering sources

Engineering sources poll into the workspace inbox. The group inspector shows pending feedback for its sources. Promoting a request creates a linked card. Write-back requires selecting the corresponding actions and granting the connector account the necessary permissions.

| Source | Configuration | Incoming feedback |
| --- | --- | --- |
| Feishu Bitable | Base link with a table ID or `app_token/table_id` | Table rows and optional result write-back |
| Tencent Docs Smart Sheet | `fileID/sheetID` | Table rows and optional result write-back |
| DingTalk AI Table | `baseId/sheetId` | Table rows and optional result write-back |
| WeCom Smart Sheet | `docid/sheet_id` | Table rows and optional result write-back |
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

### Table accounts

Grant the account read access to the table. Enable editing only if you want to write results back. Enter the document and sheet IDs in the source editor using the format above. Keep credentials in the connector account.

- **Feishu** uses the app ID and secret. Grant the app access to the base.
- **Tencent Docs** uses the client ID, open ID and access token from the same [authorization](https://docs.qq.com/open/document/app/oauth2/access_token.html). Replace the token when it expires. Use the [file ID converter](https://docs.qq.com/open/document/app/openapi/v2/file/util/converter.html) to obtain the API file ID from a share link. Grant access to [query records](https://docs.qq.com/open/document/app/openapi/v2/smartsheet/record/get_records.html) and optionally [update records](https://docs.qq.com/open/document/app/openapi/v2/smartsheet/record/update_records.html).
- **DingTalk** uses a corporate app key, app secret and the operator's Union ID. The operator needs access to the selected base and sheet.
- **WeCom** uses the corporate ID and app secret. Grant the app access to the document and permission to [query records](https://developer.work.weixin.qq.com/document/path/99915) and optionally [update records](https://developer.work.weixin.qq.com/document/path/99909).

The importer looks for a title, subject or name column and falls back to the first nonempty field in sorted key order. To write back on delivery or acceptance, choose an editable text column under **More settings**. The importer excludes that column from feedback. For split tasks, write-back waits for all linked tasks to reach the milestone.

### Issue accounts

Choose a connected account in the source editor or use **+** beside the account field to connect one in place. The Node uses that account's credentials and allowed HTTPS origins. GitHub sources can collect repository issues, pull requests and failed Actions runs. Delivery or acceptance can add an issue comment. Acceptance can close a linked issue. The account needs read access to the selected feeds and issue write access for write-back. [GitHub issue comments](https://docs.github.com/en/rest/issues/comments#create-an-issue-comment) and [issue updates](https://docs.github.com/en/rest/issues/issues#update-an-issue).

For Sentry, enter the organization and project slugs and an issue search query. Comments on delivery and acceptance use the issue's organization-scoped comments endpoint after checking its actual project. Use a token authorized to create notes as a user or service account. Sentry labels this endpoint private in its implementation, so support depends on the installed Sentry version. The resolution option asks Sentry to resolve the selected issue in the next release after the linked Work card is accepted. [Sentry issue notes](https://github.com/getsentry/sentry/blob/master/src/sentry/issues/endpoints/group_notes.py) and [bulk issue updates](https://docs.sentry.io/api/events/bulk-mutate-a-list-of-issues/).

The Node records a write intent before each remote request. Rate-limited requests can be retried. An interrupted request or ambiguous server response leaves the effect reserved. On redelivery, the Node reads the original issue or searches its comments for the recorded marker. An unverified outcome stays visible in the source's error detail and never creates a second comment or close request.

## Group channels and project plugins

Open **Group → External channels → Add** and select a driver. Code includes seven bot drivers. Enter the external target and the credentials for the bot, add the permitted sender IDs and choose whether an owner can issue commands. A default project is optional. One bot connection can serve several distinct targets. Existing project-based Feishu bindings remain available. Installed packages can add more channel drivers through the same group binding, sender checks and delivery queue.

| Driver | Bot credentials | External target |
| --- | --- | --- |
| Feishu | App ID and app secret for an application bot with message events over a long connection | Chat ID (`oc_…`) |
| WeCom | Bot ID and secret for an intelligent bot using WebSocket mode | Chat ID for a group or the sender's user ID for a direct conversation |
| WeChat (ClawBot) | QR sign-in | Paired chat |
| DingTalk | Client ID and client secret for an enterprise robot using Stream mode | Open conversation ID for a group or `dm:<staffId>` for an employee |
| Slack | Socket Mode app token and bot token | Channel or direct conversation ID |
| Discord | Bot token with access to the channel and Gateway message events | Channel or thread ID |
| Telegram | Bot token with Bot API long polling enabled and no active webhook | Numeric chat ID, including the minus sign for a group |

Mention the platform bot in a bound group or address it directly in a bound direct conversation. An authorized owner can start a turn in the selected Sailry group. The group reply returns through the bot. Drivers use the original message or thread where the platform supports it. DingTalk posts to the originating conversation. Work submitted through a channel can generate delivery and acceptance messages when those notifications are enabled for the linked task.

The Node derives the installed package identity and callback scope. Each exchange requires an enabled binding owned by that package. An unscoped Node callback can enumerate the package's enabled bindings across groups. A project-scoped callback can access only its own project.

| Method | Input | Result |
| --- | --- | --- |
| `bindings()` | No input | `{bindings: [{source_id, target, purpose, project?, target_recipient?, allow_owner_commands?, owner_external_id?, external_members?, config?}]}` for enabled bindings |
| `report(input)` | `{source_id, event_id, external_id, title, body?, url?, revision?, thread_id?, reply_to?}` | `{triage_id, inbox_id}` |
| `reportOwnerMessage(input)` | `{source_id, event_id, external_id, sender_id, text, sender_name?, sender_avatar?, channel_name?, thread_id?, reply_to?, mentioned_bot?, direct?}` | `{session, target_recipient, turn?, triage_id?, inbox_id?}` |
| `claim(input)` | `{source_id, claim_id}` | `{delivery, can_send}` |
| `ack(input)` | `{source_id, claim_id, delivery_id, outcome, receipt?}` | `{id, outcome}` |

Supply the upstream event identity as `event_id` and its issue or request identity as `external_id`. Each may contain up to 128 bytes. An exact replay returns the original Work receipt. Reusing an event ID with changed content produces a revision conflict. Subsequent upstream updates use their own event IDs and the same external ID. Titles and bodies hold up to 256 and 8,192 bytes respectively. Submitted text is external data. Each newly reported request is available for human or authorized project triage.

When a linked card delivers work or is accepted — or when a turn created via `reportOwnerMessage` finishes — Work records the requested write-back with that board or turn change and emits `work.delivery.queued` on the Node's Domain Event Bus to wake the plugin's managed delivery/WebSocket callback. Claim with a stable ID saved by the plugin before calling. A delivery includes `id`, `external_id`, `event` (`delivered`, `accepted`, or `turn_reply`), `title`, `state` and optional `summary`, `detail` and `receipt`. An empty queue returns `delivery: null`.

### External members and replies

The plugin must authenticate the upstream sender before submitting the platform user ID. The Node checks that ID against the binding. The sender name, HTTPS avatar and channel label are display fields.

- An **owner** can start a turn when the binding enables owner commands, the plugin holds `work.sources.owner_command`, and the message directly addresses or mentions the bot. The legacy owner ID remains valid.
- A **member** can post to the group transcript. Requests also appear in the inbox for confirmation. A project binding adds a project triage item.
- An **observer** can post to the transcript. Member and observer posts are stored as display-only messages and consume no model turn.
- Unknown senders cannot submit channel messages. A plugin can route ordinary feedback through `report` for triage.

Turn replies retain the incoming `thread_id` and `reply_to`. When a reply target is omitted the turn reply uses the original external message ID. A task created from a channel report retains its source binding. Enable delivery or acceptance notifications in that channel to send the corresponding task event to the original report thread. Ordinary local chat messages and unrelated project tasks stay local.

- **Generic outbound WebSocket supervisor (`network.websocket`)**: Plugins that declare `websocket` (`origins` and handlers for `connect`, `on_frame` and optional `on_tick`) and request `network.websocket` do not need to manage raw sockets. Harness maintains one outbound RFC 6455 TLS connection per plugin connection key, shared across its enabled bindings with SSRF IP filtering, origin pinning, automatic exponential backoff, Ping/Pong keepalive, and live status reporting (`channel.ws.status` on the Domain Event Bus).

#### Third-party channel manifest example

```json
{
  "$schema": "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json",
  "name": "example-channel",
  "version": "1.0.0",
  "extensions": {
    "dev.sailry.platform": {
      "api_version": "v1",
      "actions": ["work.sources", "work.sources.owner_command", "network.websocket"],
      "work_source": {
        "id": "example-channel",
        "scope": "contact",
        "capabilities": ["owner_command", "turn_reply", "writeback"],
        "delivery_handler": "deliver",
        "label": { "label": "Example Chat" },
        "fields": [
          { "key": "corp_id", "label": { "label": "Corp ID" }, "required": true }
        ]
      },
      "websocket": {
        "origins": ["wss://chat.example.com"],
        "handlers": { "connect": "wsConnect", "on_frame": "wsOnFrame", "on_tick": "wsTick" }
      },
      "host": {
        "entry": "dev.sailry.platform/host/main.js",
        "resources": ["dev.sailry.platform/host/main.js"],
        "handlers": ["wsConnect", "wsOnFrame", "wsTick", "deliver"]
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
  const matches = bindings.filter(entry => entry.purpose === 'task' && entry.target === queue)
  if (matches.length > 1) throw new Error('Ambiguous queue binding')
  const [source] = matches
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
