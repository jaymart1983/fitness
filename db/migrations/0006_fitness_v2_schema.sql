-- migrate:up
-- Fitness v2 schema covering Issues #1-#7:
-- #1 Enhanced profiles (address, preferred gym, opt-outs, chat mirroring, unlinked/auto-assign), manual & gym groups, login history
-- #3 Omnichannel message threads, messages, scheduled messages with deduplication
-- #4 Reverse-chronological program entries (client goals & trainer plans) + recurrence rules
-- #5 Scheduled sessions (primary/optional workouts, focus brief media, GPS gym check-in, self-scheduled/AI) + session workout logs
-- #6 Global/private workouts, default reps/weights, media, and ALL/client/group visibility assignments
-- #7 Global generic equipment catalog, trainer private overrides, additive comments/brand photos, and client AI intake review queue

-- 1. Enhanced Profiles (Issue #1)
ALTER TABLE fitness.profiles
    ADD COLUMN IF NOT EXISTS address TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS avatar_asset_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS preferred_gym_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS preferred_gym_address TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS preferred_gym_lat DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS preferred_gym_lng DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS opt_out_email BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS opt_out_sms BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS opt_out_chat BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS chat_mirror_email BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS chat_mirror_sms BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS unlinked BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS invited_by_trainer_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS payment_summary TEXT NOT NULL DEFAULT '';

-- 2. Manual & Automatic Gym Groups (Issue #1)
CREATE TABLE IF NOT EXISTS fitness.client_groups (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    trainer_id TEXT NOT NULL,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL DEFAULT 'manual' CHECK (kind IN ('manual', 'gym')),
    gym_name TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.client_groups OWNER TO fitness_owner;
COMMENT ON TABLE fitness.client_groups IS 'Trainer-created manual client groups and automatic gym-based client groups.';

CREATE TABLE IF NOT EXISTS fitness.client_group_members (
    group_id UUID NOT NULL REFERENCES fitness.client_groups(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    added_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, client_id)
);
ALTER TABLE fitness.client_group_members OWNER TO fitness_owner;

-- 3. Past Login History (Issue #1)
CREATE TABLE IF NOT EXISTS fitness.login_history (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id TEXT NOT NULL,
    provider TEXT NOT NULL DEFAULT 'google',
    ip_address TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT '',
    location TEXT NOT NULL DEFAULT '',
    logged_in_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.login_history OWNER TO fitness_owner;
CREATE INDEX IF NOT EXISTS idx_login_history_user_time ON fitness.login_history (user_id, logged_in_at DESC);

-- 4. Thread-Based Omnichannel Messaging & Scheduled Messages (Issue #3)
CREATE TABLE IF NOT EXISTS fitness.message_threads (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    trainer_id TEXT NOT NULL,
    client_id TEXT NOT NULL,
    channel TEXT NOT NULL CHECK (channel IN ('email', 'sms', 'chat')),
    subject TEXT NOT NULL DEFAULT '',
    priority TEXT NOT NULL DEFAULT 'normal' CHECK (priority IN ('normal', 'high', 'in_workout')),
    session_id TEXT NOT NULL DEFAULT '',
    replied_via_chat BOOLEAN NOT NULL DEFAULT FALSE,
    last_message_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.message_threads OWNER TO fitness_owner;
CREATE INDEX IF NOT EXISTS idx_message_threads_client ON fitness.message_threads (client_id, last_message_at DESC);

CREATE TABLE IF NOT EXISTS fitness.messages (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    thread_id UUID NOT NULL REFERENCES fitness.message_threads(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    trainer_id TEXT NOT NULL,
    sender_id TEXT NOT NULL,
    sender_name TEXT NOT NULL DEFAULT '',
    sender_role TEXT NOT NULL CHECK (sender_role IN ('trainer', 'client', 'system')),
    channel TEXT NOT NULL CHECK (channel IN ('email', 'sms', 'chat')),
    body TEXT NOT NULL,
    reply_context TEXT NOT NULL DEFAULT '',
    in_workout_session_id TEXT NOT NULL DEFAULT '',
    priority TEXT NOT NULL DEFAULT 'normal' CHECK (priority IN ('normal', 'high', 'in_workout')),
    mirrored_channels TEXT[] NOT NULL DEFAULT '{}',
    external_message_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.messages OWNER TO fitness_owner;
CREATE INDEX IF NOT EXISTS idx_messages_thread ON fitness.messages (thread_id, created_at ASC);

CREATE TABLE IF NOT EXISTS fitness.scheduled_messages (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    trainer_id TEXT NOT NULL,
    target_scope TEXT NOT NULL DEFAULT 'clients' CHECK (target_scope IN ('all', 'group', 'clients')),
    target_group_id TEXT NOT NULL DEFAULT '',
    target_client_ids TEXT[] NOT NULL DEFAULT '{}',
    channels TEXT[] NOT NULL DEFAULT '{chat}',
    subject TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL,
    trigger_kind TEXT NOT NULL DEFAULT 'fixed' CHECK (trigger_kind IN ('fixed', 'before_workout')),
    send_at TIMESTAMPTZ,
    relative_offset_minutes INTEGER NOT NULL DEFAULT 0,
    active BOOLEAN NOT NULL DEFAULT TRUE,
    last_dispatched_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.scheduled_messages OWNER TO fitness_owner;

-- 5. Reverse-Chronological Program Entries & Recurrence Rules (Issue #4)
ALTER TABLE fitness.programs
    ADD COLUMN IF NOT EXISTS statement TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS recurrence_rule JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS needs_plan_update BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();

CREATE TABLE IF NOT EXISTS fitness.program_entries (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    program_id UUID REFERENCES fitness.programs(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    trainer_id TEXT NOT NULL,
    entry_type TEXT NOT NULL CHECK (entry_type IN ('trainer_plan', 'client_goal')),
    author_id TEXT NOT NULL,
    author_name TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL,
    recurrence_rule JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.program_entries OWNER TO fitness_owner;
CREATE INDEX IF NOT EXISTS idx_program_entries_client ON fitness.program_entries (client_id, created_at DESC);

-- 6. Enhanced Scheduled Sessions & Per-Workout Logs (Issue #5)
ALTER TABLE fitness.scheduled_sessions
    ADD COLUMN IF NOT EXISTS start_time TEXT NOT NULL DEFAULT '09:00',
    ADD COLUMN IF NOT EXISTS duration_minutes INTEGER NOT NULL DEFAULT 60,
    ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'scheduled' CHECK (status IN ('scheduled', 'in_progress', 'completed', 'canceled', 'rescheduled')),
    ADD COLUMN IF NOT EXISTS is_self_scheduled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS ai_generated BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS focus_text TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS focus_video_asset_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS focus_audio_asset_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS primary_workouts JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS optional_workouts JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS checked_in_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS checkin_lat DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS checkin_lng DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS checkin_distance_m DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS checkin_verified BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS canceled_reason TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();

CREATE TABLE IF NOT EXISTS fitness.session_workout_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id UUID REFERENCES fitness.scheduled_sessions(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    workout_id TEXT NOT NULL,
    workout_title TEXT NOT NULL DEFAULT '',
    is_optional BOOLEAN NOT NULL DEFAULT FALSE,
    target_sets INTEGER NOT NULL DEFAULT 3,
    target_reps INTEGER NOT NULL DEFAULT 10,
    target_weight DOUBLE PRECISION NOT NULL DEFAULT 0,
    recorded_sets INTEGER NOT NULL DEFAULT 0,
    recorded_reps INTEGER NOT NULL DEFAULT 0,
    recorded_weight DOUBLE PRECISION NOT NULL DEFAULT 0,
    unit TEXT NOT NULL DEFAULT 'lb',
    used_prior_numbers BOOLEAN NOT NULL DEFAULT FALSE,
    completed BOOLEAN NOT NULL DEFAULT FALSE,
    notes TEXT NOT NULL DEFAULT '',
    recorded_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.session_workout_logs OWNER TO fitness_owner;
CREATE INDEX IF NOT EXISTS idx_session_workout_logs_client_wkt ON fitness.session_workout_logs (client_id, workout_id, recorded_at DESC);

-- 7. Global/Private Workouts & Visibility Assignments (Issue #6)
ALTER TABLE fitness.workouts
    ADD COLUMN IF NOT EXISTS visibility TEXT NOT NULL DEFAULT 'private' CHECK (visibility IN ('global', 'private')),
    ADD COLUMN IF NOT EXISTS default_sets INTEGER NOT NULL DEFAULT 3,
    ADD COLUMN IF NOT EXISTS default_reps INTEGER NOT NULL DEFAULT 10,
    ADD COLUMN IF NOT EXISTS default_weight DOUBLE PRECISION NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS weight_unit TEXT NOT NULL DEFAULT 'lb',
    ADD COLUMN IF NOT EXISTS photo_asset_ids TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS audio_asset_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS assign_all_clients BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN IF NOT EXISTS assigned_client_ids TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS assigned_group_ids TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS archived BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS fitness.workout_assignments (
    workout_id UUID NOT NULL REFERENCES fitness.workouts(id) ON DELETE CASCADE,
    target_kind TEXT NOT NULL CHECK (target_kind IN ('all', 'client', 'group')),
    target_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (workout_id, target_kind, target_id)
);
ALTER TABLE fitness.workout_assignments OWNER TO fitness_owner;

-- 8. Global Generic Equipment Catalog, Overrides, Additive Edits & Client AI Intake Queue (Issue #7)
CREATE TABLE IF NOT EXISTS fitness.equipment_catalog (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    scope TEXT NOT NULL DEFAULT 'global' CHECK (scope IN ('global', 'private', 'override')),
    parent_global_id UUID REFERENCES fitness.equipment_catalog(id) ON DELETE SET NULL,
    trainer_id TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL,
    category TEXT NOT NULL DEFAULT 'general',
    description TEXT NOT NULL DEFAULT '',
    brand_variations JSONB NOT NULL DEFAULT '[]'::jsonb,
    photo_asset_ids TEXT[] NOT NULL DEFAULT '{}',
    trainer_comments JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.equipment_catalog OWNER TO fitness_owner;
COMMENT ON TABLE fitness.equipment_catalog IS 'Global generic equipment catalog, trainer-private overrides, and additive brand photos/comments.';

CREATE TABLE IF NOT EXISTS fitness.equipment_intake_queue (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    client_id TEXT NOT NULL,
    trainer_id TEXT NOT NULL,
    media_asset_ids TEXT[] NOT NULL DEFAULT '{}',
    client_notes TEXT NOT NULL DEFAULT '',
    ai_suggested_name TEXT NOT NULL DEFAULT '',
    ai_suggested_category TEXT NOT NULL DEFAULT 'general',
    ai_suggested_details TEXT NOT NULL DEFAULT '',
    matched_equipment_id UUID REFERENCES fitness.equipment_catalog(id) ON DELETE SET NULL,
    confidence DOUBLE PRECISION NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'merged', 'rejected')),
    reviewer_notes TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    reviewed_at TIMESTAMPTZ
);
ALTER TABLE fitness.equipment_intake_queue OWNER TO fitness_owner;
CREATE INDEX IF NOT EXISTS idx_equipment_intake_trainer_status ON fitness.equipment_intake_queue (trainer_id, status, created_at DESC);

-- 5-Role least-privilege grants (zero grants on auth schema)
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA fitness TO fitness_app, fitness_worker;
GRANT SELECT ON ALL TABLES IN SCHEMA fitness TO fitness_explorer, fitness_readonly;

-- migrate:down
DROP TABLE IF EXISTS fitness.equipment_intake_queue;
DROP TABLE IF EXISTS fitness.equipment_catalog;
DROP TABLE IF EXISTS fitness.workout_assignments;
ALTER TABLE fitness.workouts
    DROP COLUMN IF EXISTS archived,
    DROP COLUMN IF EXISTS assigned_group_ids,
    DROP COLUMN IF EXISTS assigned_client_ids,
    DROP COLUMN IF EXISTS assign_all_clients,
    DROP COLUMN IF EXISTS audio_asset_id,
    DROP COLUMN IF EXISTS photo_asset_ids,
    DROP COLUMN IF EXISTS weight_unit,
    DROP COLUMN IF EXISTS default_weight,
    DROP COLUMN IF EXISTS default_reps,
    DROP COLUMN IF EXISTS default_sets,
    DROP COLUMN IF EXISTS visibility;

DROP TABLE IF EXISTS fitness.session_workout_logs;
ALTER TABLE fitness.scheduled_sessions
    DROP COLUMN IF EXISTS updated_at,
    DROP COLUMN IF EXISTS canceled_reason,
    DROP COLUMN IF EXISTS checkin_verified,
    DROP COLUMN IF EXISTS checkin_distance_m,
    DROP COLUMN IF EXISTS checkin_lng,
    DROP COLUMN IF EXISTS checkin_lat,
    DROP COLUMN IF EXISTS checked_in_at,
    DROP COLUMN IF EXISTS optional_workouts,
    DROP COLUMN IF EXISTS primary_workouts,
    DROP COLUMN IF EXISTS focus_audio_asset_id,
    DROP COLUMN IF EXISTS focus_video_asset_id,
    DROP COLUMN IF EXISTS focus_text,
    DROP COLUMN IF EXISTS ai_generated,
    DROP COLUMN IF EXISTS is_self_scheduled,
    DROP COLUMN IF EXISTS status,
    DROP COLUMN IF EXISTS duration_minutes,
    DROP COLUMN IF EXISTS start_time;

DROP TABLE IF EXISTS fitness.program_entries;
ALTER TABLE fitness.programs
    DROP COLUMN IF EXISTS updated_at,
    DROP COLUMN IF EXISTS needs_plan_update,
    DROP COLUMN IF EXISTS recurrence_rule,
    DROP COLUMN IF EXISTS statement;

DROP TABLE IF EXISTS fitness.scheduled_messages;
DROP TABLE IF EXISTS fitness.messages;
DROP TABLE IF EXISTS fitness.message_threads;
DROP TABLE IF EXISTS fitness.login_history;
DROP TABLE IF EXISTS fitness.client_group_members;
DROP TABLE IF EXISTS fitness.client_groups;

ALTER TABLE fitness.profiles
    DROP COLUMN IF EXISTS payment_summary,
    DROP COLUMN IF EXISTS invited_by_trainer_id,
    DROP COLUMN IF EXISTS unlinked,
    DROP COLUMN IF EXISTS chat_mirror_sms,
    DROP COLUMN IF EXISTS chat_mirror_email,
    DROP COLUMN IF EXISTS opt_out_chat,
    DROP COLUMN IF EXISTS opt_out_sms,
    DROP COLUMN IF EXISTS opt_out_email,
    DROP COLUMN IF EXISTS preferred_gym_lng,
    DROP COLUMN IF EXISTS preferred_gym_lat,
    DROP COLUMN IF EXISTS preferred_gym_address,
    DROP COLUMN IF EXISTS preferred_gym_name,
    DROP COLUMN IF EXISTS avatar_asset_id,
    DROP COLUMN IF EXISTS address;
