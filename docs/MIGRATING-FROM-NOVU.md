# Migrating from Novu

There is no importer. WeManageIt's [Notifications](NOTIFICATIONS.md) workspace covers events, routes, templates, subscribers and an inbox for the people who use WeManageIt. It is made for operations and not as the notification backend of your own product, so read [what is different](#what-is-different) first.

## What becomes what

| Novu | WeManageIt |
|---|---|
| Trigger event | An event sent to a [source](NOTIFICATIONS.md#sources) |
| Workflow | [Route](NOTIFICATIONS.md#routes) with its steps |
| Digest and delay steps | [Digest](NOTIFICATIONS.md#digest) and other route steps |
| Step content | [Template](NOTIFICATIONS.md#templates) |
| Integration (email, SMS, chat, push provider) | Channel, which is an [Alerter](ALERTS.md#alerters) |
| Subscriber | [Subscriber](NOTIFICATIONS.md#subscribers-and-audiences): a person with an account, or an external one |
| Topic | Audience |
| Subscriber preferences | [Preferences](NOTIFICATIONS.md#preferences) |
| Inbox component | [Inbox](NOTIFICATIONS.md#the-inbox-and-my-notifications), inside WeManageIt only |

## Steps

1. Add a Channel for each integration you use and send a test.
2. Make a source for each application that triggers events, and choose how it proves itself.
3. Map the event's fields, then make a route per workflow. **Simulate** shows what a route would do with an event.
4. Add external subscribers and their contact methods. Each email address and phone number is verified once.
5. Point one application at the new source, compare, then move the rest.

## What you gain

The same routes carry your applications' events and WeManageIt's own: alerts, backups, incidents and deployments, with on-call schedules as an audience.

## What is different

- **No inbox for your own app.** Novu's inbox component can be put into your product. WeManageIt's inbox is part of WeManageIt.
- **No SDK compatibility.** Applications send events to a source over HTTP; Novu's client libraries do not work against it.
- **External subscribers are managed by hand** or through the [API](API-INTEGRATION.md), and never sign in.

If your product's customers read notifications inside your product, keep Novu for that.
