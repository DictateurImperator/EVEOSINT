CREATE SCHEMA IF NOT EXISTS devencour;
CREATE TABLE IF NOT EXISTS devencour.collector_tokens (
 owner bigint PRIMARY KEY, digest text UNIQUE NOT NULL, created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE IF NOT EXISTS devencour.death_summaries (
 owner bigint NOT NULL, summary_id text NOT NULL, character_id bigint NOT NULL,
 observer text NOT NULL, occurred_at timestamptz NOT NULL, payload jsonb NOT NULL,
 received_at timestamptz NOT NULL DEFAULT clock_timestamp(), PRIMARY KEY(owner,summary_id)
);
CREATE INDEX IF NOT EXISTS death_summaries_character_time ON devencour.death_summaries(character_id,occurred_at);
CREATE TABLE IF NOT EXISTS devencour.received_healing (
 owner bigint NOT NULL, summary_id text NOT NULL, healer_index integer NOT NULL, payload jsonb NOT NULL,
 PRIMARY KEY(owner,summary_id,healer_index),
 FOREIGN KEY(owner,summary_id) REFERENCES devencour.death_summaries(owner,summary_id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS devencour.summary_killmail_links (
 owner bigint NOT NULL, summary_id text NOT NULL, killmail_id bigint NOT NULL,
 linked_at timestamptz NOT NULL DEFAULT clock_timestamp(), PRIMARY KEY(owner,summary_id),
 FOREIGN KEY(owner,summary_id) REFERENCES devencour.death_summaries(owner,summary_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS summary_killmail_links_kill ON devencour.summary_killmail_links(killmail_id);
CREATE TABLE IF NOT EXISTS devencour.raw_events (
 owner bigint NOT NULL, event_id text NOT NULL, observer text NOT NULL, character_id bigint NOT NULL,
 occurred_at timestamptz NOT NULL, kind text NOT NULL, payload jsonb NOT NULL,
 received_at timestamptz NOT NULL DEFAULT clock_timestamp(), PRIMARY KEY(owner,event_id)
);
ALTER TABLE devencour.raw_events ADD COLUMN IF NOT EXISTS processed_at timestamptz;
-- NULL means not checked yet; {} means the original peer labels are already usable.
-- Preserve payload/raw verbatim so Companion retries remain idempotent.
ALTER TABLE devencour.raw_events ADD COLUMN IF NOT EXISTS support_peers jsonb;
CREATE INDEX IF NOT EXISTS raw_events_support_pending ON devencour.raw_events(owner,event_id)
 WHERE support_peers IS NULL AND kind IN ('shield_in','shield_out','armor_in','armor_out','hull_in','hull_out','capacitor_in','capacitor_out');
CREATE INDEX IF NOT EXISTS raw_events_support_target_time ON devencour.raw_events(
 lower(COALESCE(support_peers->'target',payload->'target')->>'name'),occurred_at)
 WHERE kind IN ('shield_out','armor_out','hull_out','capacitor_out');
CREATE INDEX IF NOT EXISTS raw_events_time ON devencour.raw_events(occurred_at DESC,event_id DESC,owner DESC);
CREATE INDEX IF NOT EXISTS raw_events_observer_time ON devencour.raw_events(observer,occurred_at DESC,event_id DESC,owner DESC);
CREATE INDEX IF NOT EXISTS raw_events_kind_time ON devencour.raw_events(kind,occurred_at DESC);
CREATE INDEX IF NOT EXISTS raw_events_character_time ON devencour.raw_events(character_id,occurred_at);
CREATE INDEX IF NOT EXISTS raw_events_target_time ON devencour.raw_events(lower(payload->'target'->>'name'),occurred_at)
 WHERE kind IN ('shield_out','armor_out','hull_out','capacitor_out');
-- Compact scores only: no permanent list of assisted recipients or transfers.
CREATE TABLE IF NOT EXISTS devencour.killmail_support (
 killmail_id bigint NOT NULL, side text NOT NULL CHECK(side IN ('defense','attack')),
 resource text NOT NULL CHECK(resource IN ('healing','capacitor')), supporter_key text NOT NULL,
 amount bigint NOT NULL CHECK(amount>0), source jsonb NOT NULL,
 calculated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(killmail_id,side,resource,supporter_key)
);
-- Profile killboards find compact support by explicit ID or the logged peer name.
CREATE INDEX IF NOT EXISTS killmail_support_character ON devencour.killmail_support((source->>'character_id'));
CREATE INDEX IF NOT EXISTS killmail_support_name ON devencour.killmail_support(lower(source->>'name'))
 WHERE NULLIF(source->>'character_id','') IS NULL;
-- Recovery for known losses without a client death signal. Separate from both
-- original KMs and transmitted summaries; retained after raw-event cleanup.
CREATE TABLE IF NOT EXISTS devencour.killmail_activity (
 killmail_id bigint PRIMARY KEY, character_id bigint NOT NULL,
 damage_hp bigint NOT NULL, healing_hp bigint NOT NULL, capacitor_gj bigint NOT NULL,
 calculated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE IF NOT EXISTS devencour.replay_requests (
 id bigserial PRIMARY KEY, owner bigint NOT NULL, character_id bigint,
 date_from timestamptz NOT NULL, date_to timestamptz NOT NULL CHECK(date_to>=date_from),
 active boolean NOT NULL DEFAULT true, created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
-- Debug killboard snapshots, populated only by the explicit recalculation action.
CREATE TABLE IF NOT EXISTS devencour.killboard_entries (
 owner bigint NOT NULL, observer text NOT NULL, character_id bigint NOT NULL, killmail_id bigint NOT NULL,
 occurred_at timestamptz NOT NULL, side text NOT NULL, ship_type_id bigint, ship_name text, is_pod boolean,
 PRIMARY KEY(owner,observer,killmail_id)
);
CREATE TABLE IF NOT EXISTS devencour.killboard_scans (
 owner bigint NOT NULL, observer text NOT NULL, events bigint NOT NULL, checked_at timestamptz NOT NULL,
 status text NOT NULL, PRIMARY KEY(owner,observer)
);
CREATE TABLE IF NOT EXISTS devencour.collector_streams (
 owner bigint NOT NULL, observer text NOT NULL, character_id bigint NOT NULL,
 events bigint NOT NULL DEFAULT 0, first_at timestamptz NOT NULL, last_at timestamptz NOT NULL,
 received_at timestamptz NOT NULL DEFAULT clock_timestamp(), PRIMARY KEY(owner,observer)
);
-- SSO Companion accounts are independent of privileged website users.
CREATE SEQUENCE IF NOT EXISTS devencour.collector_account_seq;
CREATE TABLE IF NOT EXISTS devencour.collector_accounts (
 owner bigint PRIMARY KEY DEFAULT(-nextval('devencour.collector_account_seq')) CHECK(owner<0),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE IF NOT EXISTS devencour.collector_identities (
 character_id bigint PRIMARY KEY, owner bigint NOT NULL REFERENCES devencour.collector_accounts(owner),
 owner_hash text NOT NULL, name text NOT NULL, verified_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS collector_identities_owner ON devencour.collector_identities(owner);
CREATE TABLE IF NOT EXISTS devencour.collector_sessions (
 digest text PRIMARY KEY, owner bigint NOT NULL REFERENCES devencour.collector_accounts(owner),
 kind text NOT NULL CHECK(kind='device'), expires_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE IF NOT EXISTS devencour.collector_oauth (
 digest text PRIMARY KEY, verifier text NOT NULL, proof_digest text,
 owner bigint REFERENCES devencour.collector_accounts(owner),
 kind text NOT NULL CHECK(kind='device'), status text NOT NULL DEFAULT 'pending',
 result_owner bigint REFERENCES devencour.collector_accounts(owner),
 expires_at timestamptz NOT NULL DEFAULT clock_timestamp()+interval '10 minutes'
);
