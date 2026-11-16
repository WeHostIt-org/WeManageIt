package alerts

// notifySchema (version 7) prepares the alerts tables for the Notifications
// workspace (package notify). Every change is additive or widens a
// constraint, so existing Alerters, deliveries and inboxes behave exactly as
// before:
//
//   - alerters gain a description, an owning workspace, a paused state and
//     trash (shown as Channels in the workspace);
//   - alert_deliveries can belong to a notification event and route run, and
//     go to a subscriber's contact method instead of an Alerter, so
//     alerter_id becomes optional (exactly one target is set) and the states
//     cancelled (superseded) and suppressed (held by preferences or quiet
//     hours) are added; rendered keeps the message sent, cleared after
//     rendered_until;
//   - user_notifications can hold any notification event, not only alerts,
//     with its own title, body, link and severity, and can be archived or
//     snoozed.
//
// event_id and run_id refer to notify_events and notify_runs, which package
// notify creates after this module, so they carry no foreign key.
const notifySchema = `ALTER TABLE alerters ADD COLUMN description text NOT NULL DEFAULT '',ADD COLUMN workspace_id uuid,
 ADD COLUMN paused boolean NOT NULL DEFAULT false,ADD COLUMN deleted_at timestamptz;
ALTER TABLE alert_deliveries ADD COLUMN event_id bigint,ADD COLUMN run_id bigint,ADD COLUMN step_id text NOT NULL DEFAULT '',
 ADD COLUMN subscriber_id uuid,ADD COLUMN contact_method_id uuid,ADD COLUMN provider_message_id text NOT NULL DEFAULT '',
 ADD COLUMN rendered jsonb,ADD COLUMN rendered_until timestamptz;
ALTER TABLE alert_deliveries ALTER COLUMN alerter_id DROP NOT NULL,ALTER COLUMN alert_id DROP NOT NULL;
ALTER TABLE alert_deliveries ADD CONSTRAINT alert_deliveries_target CHECK(alerter_id IS NOT NULL OR contact_method_id IS NOT NULL);
ALTER TABLE alert_deliveries ADD CONSTRAINT alert_deliveries_subject CHECK(alert_id IS NOT NULL OR event_id IS NOT NULL);
ALTER TABLE alert_deliveries DROP CONSTRAINT IF EXISTS alert_deliveries_state_check;
ALTER TABLE alert_deliveries ADD CONSTRAINT alert_deliveries_state_check CHECK(state IN ('pending','failed','exhausted','sent','cancelled','suppressed'));
CREATE INDEX alert_deliveries_event ON alert_deliveries(event_id) WHERE event_id IS NOT NULL;
ALTER TABLE user_notifications ADD COLUMN event_id bigint,ADD COLUMN title text NOT NULL DEFAULT '',ADD COLUMN body text NOT NULL DEFAULT '',
 ADD COLUMN link text NOT NULL DEFAULT '',ADD COLUMN severity text NOT NULL DEFAULT '',ADD COLUMN archived_at timestamptz,ADD COLUMN snoozed_until timestamptz;
ALTER TABLE user_notifications ALTER COLUMN alert_id DROP NOT NULL;
ALTER TABLE user_notifications ADD CONSTRAINT user_notifications_subject CHECK(alert_id IS NOT NULL OR event_id IS NOT NULL);
ALTER TABLE user_notifications DROP CONSTRAINT IF EXISTS user_notifications_event_check;
ALTER TABLE user_notifications ADD CONSTRAINT user_notifications_event_check CHECK(event IN ('open','resolve','event'));
INSERT INTO module_migrations VALUES('alerts',7);`

// inboxContextSchema (version 9) says where an inbox item came from (the
// source and route, or the server), and indexes the items not archived.
const inboxContextSchema = `ALTER TABLE user_notifications ADD COLUMN context text NOT NULL DEFAULT '';
CREATE INDEX user_notifications_active ON user_notifications(user_id,created_at DESC) WHERE archived_at IS NULL;
INSERT INTO module_migrations VALUES('alerts',9);`

// contactTargetSchema (version 8) names what a delivery to a subscriber's
// contact method went to, since such a delivery has no Alerter to name it:
// the subscriber and the method's label and kind, for the event's trace.
const contactTargetSchema = `ALTER TABLE alert_deliveries ADD COLUMN target_name text NOT NULL DEFAULT '',ADD COLUMN target_kind text NOT NULL DEFAULT '';
CREATE INDEX alert_deliveries_subscriber ON alert_deliveries(subscriber_id,created_at DESC) WHERE subscriber_id IS NOT NULL;
INSERT INTO module_migrations VALUES('alerts',8);`
