-- migrate:up
-- Fitness domain schema: profiles, workout library, programs, schedule, client equipment, form checks, and reminders.

CREATE SCHEMA IF NOT EXISTS fitness;
ALTER SCHEMA fitness OWNER TO fitness_owner;
GRANT USAGE ON SCHEMA fitness TO fitness_app, fitness_worker, fitness_explorer, fitness_readonly;

CREATE TABLE fitness.profiles (
    user_id TEXT PRIMARY KEY,
    email TEXT NOT NULL DEFAULT '',
    display_name TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL DEFAULT 'client' CHECK (role IN ('trainer', 'client', 'admin')),
    phone_number TEXT NOT NULL DEFAULT '',
    trainer_id TEXT NOT NULL DEFAULT '',
    available_for_calls BOOLEAN NOT NULL DEFAULT TRUE,
    ai_auto_reply BOOLEAN NOT NULL DEFAULT FALSE,
    preferred_channels TEXT[] NOT NULL DEFAULT '{app,email}',
    goals TEXT NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.profiles OWNER TO fitness_owner;
COMMENT ON TABLE fitness.profiles IS 'Trainer and client coaching profiles, availability, and per-client AI auto-reply preferences.';

CREATE TABLE fitness.workouts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    trainer_id TEXT NOT NULL,
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    category TEXT NOT NULL DEFAULT 'strength',
    difficulty TEXT NOT NULL DEFAULT 'intermediate',
    coaching_cues TEXT[] NOT NULL DEFAULT '{}',
    required_equipment TEXT[] NOT NULL DEFAULT '{}',
    video_asset_id TEXT NOT NULL DEFAULT '',
    thumbnail_asset_id TEXT NOT NULL DEFAULT '',
    edit_project_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.workouts OWNER TO fitness_owner;
COMMENT ON TABLE fitness.workouts IS 'Reusable workout library created by trainers with recorded/edited videos, thumbnails, and coaching cues.';

CREATE TABLE fitness.programs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    trainer_id TEXT NOT NULL,
    client_id TEXT NOT NULL,
    name TEXT NOT NULL,
    goal TEXT NOT NULL DEFAULT '',
    weeks INTEGER NOT NULL DEFAULT 4,
    active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.programs OWNER TO fitness_owner;

CREATE TABLE fitness.scheduled_sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    program_id UUID REFERENCES fitness.programs(id) ON DELETE SET NULL,
    client_id TEXT NOT NULL,
    trainer_id TEXT NOT NULL,
    workout_id UUID REFERENCES fitness.workouts(id) ON DELETE SET NULL,
    workout_title TEXT NOT NULL DEFAULT '',
    scheduled_date DATE NOT NULL,
    sets_reps TEXT NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    completed BOOLEAN NOT NULL DEFAULT FALSE,
    completed_at TIMESTAMPTZ,
    form_check_media_ids TEXT[] NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.scheduled_sessions OWNER TO fitness_owner;

CREATE TABLE fitness.client_equipment (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    client_id TEXT NOT NULL,
    name TEXT NOT NULL,
    category TEXT NOT NULL DEFAULT 'general',
    details TEXT NOT NULL DEFAULT '',
    photo_asset_id TEXT NOT NULL DEFAULT '',
    detected_by_ai BOOLEAN NOT NULL DEFAULT FALSE,
    confirmed BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.client_equipment OWNER TO fitness_owner;
COMMENT ON TABLE fitness.client_equipment IS 'Available gym or home equipment per client, auto-parsed from facility photos/videos by AI.';

CREATE TABLE fitness.form_checks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    client_id TEXT NOT NULL,
    trainer_id TEXT NOT NULL,
    workout_id TEXT NOT NULL DEFAULT '',
    workout_title TEXT NOT NULL DEFAULT '',
    session_id TEXT NOT NULL DEFAULT '',
    media_asset_id TEXT NOT NULL,
    client_notes TEXT NOT NULL DEFAULT '',
    ai_evaluation TEXT NOT NULL DEFAULT '',
    trainer_feedback TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'reviewed')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    reviewed_at TIMESTAMPTZ
);
ALTER TABLE fitness.form_checks OWNER TO fitness_owner;

CREATE TABLE fitness.reminders (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    trainer_id TEXT NOT NULL,
    client_id TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT 'session' CHECK (kind IN ('session', 'hydration', 'nutrition', 'checkin')),
    title TEXT NOT NULL,
    message TEXT NOT NULL,
    schedule_time TEXT NOT NULL DEFAULT '08:00',
    days_of_week TEXT[] NOT NULL DEFAULT '{Mon,Wed,Fri}',
    channels TEXT[] NOT NULL DEFAULT '{sms,email}',
    active BOOLEAN NOT NULL DEFAULT TRUE,
    last_sent_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.reminders OWNER TO fitness_owner;

GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA fitness TO fitness_app, fitness_worker;
GRANT SELECT ON ALL TABLES IN SCHEMA fitness TO fitness_explorer, fitness_readonly;

-- migrate:down
DROP TABLE IF EXISTS fitness.reminders;
DROP TABLE IF EXISTS fitness.form_checks;
DROP TABLE IF EXISTS fitness.client_equipment;
DROP TABLE IF EXISTS fitness.scheduled_sessions;
DROP TABLE IF EXISTS fitness.programs;
DROP TABLE IF EXISTS fitness.workouts;
DROP TABLE IF EXISTS fitness.profiles;
DROP SCHEMA IF EXISTS fitness;
