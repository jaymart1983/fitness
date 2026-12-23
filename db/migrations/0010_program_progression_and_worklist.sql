-- migrate:up
-- Program workout rotation + auto-progression templates, periodic program review cadence (90-day default),
-- and pre-workout trainer review tracking for the Trainer Work List.

ALTER TABLE fitness.programs
    ADD COLUMN IF NOT EXISTS last_reviewed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS review_interval_days INTEGER NOT NULL DEFAULT 90,
    ADD COLUMN IF NOT EXISTS schedule_workouts JSONB NOT NULL DEFAULT '[]'::jsonb;

COMMENT ON COLUMN fitness.programs.last_reviewed_at IS 'UTC timestamp when a trainer last reviewed this program.';
COMMENT ON COLUMN fitness.programs.review_interval_days IS 'Periodic review cadence in days (default 90 days / 3 months) used to surface due program reviews in the Trainer Work List.';
COMMENT ON COLUMN fitness.programs.schedule_workouts IS 'Prepopulated workout rotation & auto-progression rules (default sets/reps/weight, repeat_every_weeks, increase_every_n, increase_amount).';

ALTER TABLE fitness.scheduled_sessions
    ADD COLUMN IF NOT EXISTS trainer_reviewed BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS trainer_reviewed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS trainer_reviewed_by_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS trainer_reviewed_by_name TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_scheduled_sessions_review_queue
    ON fitness.scheduled_sessions (trainer_reviewed, scheduled_date ASC)
    WHERE completed = FALSE;

COMMENT ON COLUMN fitness.scheduled_sessions.trainer_reviewed IS 'True once a trainer has reviewed this upcoming scheduled workout prior to client completion.';
COMMENT ON COLUMN fitness.scheduled_sessions.trainer_reviewed_at IS 'UTC timestamp when the trainer marked the upcoming workout reviewed.';
COMMENT ON COLUMN fitness.scheduled_sessions.trainer_reviewed_by_id IS 'User ID of the trainer/admin who reviewed the upcoming workout.';
COMMENT ON COLUMN fitness.scheduled_sessions.trainer_reviewed_by_name IS 'Display name of the trainer/admin who reviewed the upcoming workout (visible to the client).';

-- 5-Role least-privilege grants (zero grants on auth schema)
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA fitness TO fitness_app, fitness_worker;
GRANT SELECT ON ALL TABLES IN SCHEMA fitness TO fitness_explorer, fitness_readonly;

-- migrate:down
DROP INDEX IF EXISTS fitness.idx_scheduled_sessions_review_queue;
ALTER TABLE fitness.scheduled_sessions
    DROP COLUMN IF EXISTS trainer_reviewed_by_name,
    DROP COLUMN IF EXISTS trainer_reviewed_by_id,
    DROP COLUMN IF EXISTS trainer_reviewed_at,
    DROP COLUMN IF EXISTS trainer_reviewed;
ALTER TABLE fitness.programs
    DROP COLUMN IF EXISTS schedule_workouts,
    DROP COLUMN IF EXISTS review_interval_days,
    DROP COLUMN IF EXISTS last_reviewed_at;
