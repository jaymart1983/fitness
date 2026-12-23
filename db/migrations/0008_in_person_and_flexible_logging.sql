-- migrate:up
-- In-person training session tracking, exercise origin tracking (trainer vs client),
-- and skipped exercise reason persistence.

ALTER TABLE fitness.scheduled_sessions
    ADD COLUMN IF NOT EXISTS training_mode TEXT NOT NULL DEFAULT 'independent'
        CHECK (training_mode IN ('independent', 'in_person')),
    ADD COLUMN IF NOT EXISTS in_person BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS conducted_by_trainer_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS conducted_by_trainer_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS in_person_started_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_scheduled_sessions_in_person
    ON fitness.scheduled_sessions (client_id, in_person, scheduled_date DESC);

COMMENT ON COLUMN fitness.scheduled_sessions.training_mode IS 'Session execution mode: independent (client self-led) or in_person (trainer-conducted live session).';
COMMENT ON COLUMN fitness.scheduled_sessions.in_person IS 'True when a trainer ran/conducted this scheduled session in person with the client.';
COMMENT ON COLUMN fitness.scheduled_sessions.conducted_by_trainer_id IS 'Trainer user_id who conducted the in-person training session.';
COMMENT ON COLUMN fitness.scheduled_sessions.conducted_by_trainer_name IS 'Display name of the trainer who conducted the in-person session.';
COMMENT ON COLUMN fitness.scheduled_sessions.in_person_started_at IS 'UTC timestamp when trainer started In-Person Training mode for this session.';

ALTER TABLE fitness.session_workout_logs
    ADD COLUMN IF NOT EXISTS skipped BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS skip_reason TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS logged_by_user_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS logged_by_role TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS added_by_role TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS added_by_user_id TEXT NOT NULL DEFAULT '';

COMMENT ON COLUMN fitness.session_workout_logs.skipped IS 'True if the client skipped this exercise during the session.';
COMMENT ON COLUMN fitness.session_workout_logs.skip_reason IS 'Client-provided explanation for skipping the exercise (e.g., busy equipment, discomfort).';
COMMENT ON COLUMN fitness.session_workout_logs.logged_by_user_id IS 'User ID who recorded the log (client or trainer during in-person mode).';
COMMENT ON COLUMN fitness.session_workout_logs.logged_by_role IS 'Role of the user who recorded the log (trainer or client).';
COMMENT ON COLUMN fitness.session_workout_logs.added_by_role IS 'Origin role that added this exercise to the session (trainer or client).';
COMMENT ON COLUMN fitness.session_workout_logs.added_by_user_id IS 'User ID that added this exercise to the session.';

-- 5-Role least-privilege grants (zero grants on auth schema)
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA fitness TO fitness_app, fitness_worker;
GRANT SELECT ON ALL TABLES IN SCHEMA fitness TO fitness_explorer, fitness_readonly;

-- migrate:down
DROP INDEX IF EXISTS fitness.idx_scheduled_sessions_in_person;
ALTER TABLE fitness.session_workout_logs
    DROP COLUMN IF EXISTS added_by_user_id,
    DROP COLUMN IF EXISTS added_by_role,
    DROP COLUMN IF EXISTS logged_by_role,
    DROP COLUMN IF EXISTS logged_by_user_id,
    DROP COLUMN IF EXISTS skip_reason,
    DROP COLUMN IF EXISTS skipped;
ALTER TABLE fitness.scheduled_sessions
    DROP COLUMN IF EXISTS in_person_started_at,
    DROP COLUMN IF EXISTS conducted_by_trainer_name,
    DROP COLUMN IF EXISTS conducted_by_trainer_id,
    DROP COLUMN IF EXISTS in_person,
    DROP COLUMN IF EXISTS training_mode;
