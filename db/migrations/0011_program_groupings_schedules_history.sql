-- migrate:up
-- Spacious Program Builder domain tables:
--   1. fitness.program_workout_groups      — Named workout groupings inside a program with independent initial
--                                            sets/reps/weight and optional per-X-session auto-progression deltas.
--   2. fitness.program_recurring_schedules — Named recurring schedules linked to a workout group & subset of workouts
--                                            with multi-week cadence (1/2/3/4+ week intervals).
--   3. fitness.program_history_events      — Immutable chronological audit log preserving all plan, grouping,
--                                            progression, and recurring schedule changes (including deleted schedules).

CREATE TABLE IF NOT EXISTS fitness.program_workout_groups (
    id TEXT PRIMARY KEY,
    program_id TEXT NOT NULL REFERENCES fitness.programs(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    sort_order INTEGER NOT NULL DEFAULT 0,
    workouts_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_program_workout_groups_program
    ON fitness.program_workout_groups (program_id, sort_order ASC, created_at ASC);

COMMENT ON TABLE fitness.program_workout_groups IS 'Named workout groupings inside a training program (e.g., Higher Rep Lower Weight vs Lower Rep Higher Weight) allowing the same exercise in multiple groups with independent progression rules.';
COMMENT ON COLUMN fitness.program_workout_groups.id IS 'Unique workout group identifier (pgrp-*).';
COMMENT ON COLUMN fitness.program_workout_groups.program_id IS 'Parent training program ID.';
COMMENT ON COLUMN fitness.program_workout_groups.name IS 'Trainer-chosen grouping name.';
COMMENT ON COLUMN fitness.program_workout_groups.description IS 'Optional coaching notes describing the grouping objective.';
COMMENT ON COLUMN fitness.program_workout_groups.sort_order IS 'Display ordering of workout groups within a program.';
COMMENT ON COLUMN fitness.program_workout_groups.workouts_json IS 'JSON array of ProgramGroupWorkout entries containing initial sets/reps/weight and optional auto-increment deltas (+sets, +reps, +weight every N sessions).';
COMMENT ON COLUMN fitness.program_workout_groups.created_at IS 'UTC timestamp when the workout group was created.';
COMMENT ON COLUMN fitness.program_workout_groups.updated_at IS 'UTC timestamp when the workout group was last updated.';

CREATE TABLE IF NOT EXISTS fitness.program_recurring_schedules (
    id TEXT PRIMARY KEY,
    program_id TEXT NOT NULL REFERENCES fitness.programs(id) ON DELETE CASCADE,
    group_id TEXT NOT NULL,
    group_name TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL,
    workout_item_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    days_of_week JSONB NOT NULL DEFAULT '[]'::jsonb,
    start_time TEXT NOT NULL DEFAULT '09:00',
    duration_minutes INTEGER NOT NULL DEFAULT 60,
    interval_weeks INTEGER NOT NULL DEFAULT 1,
    start_week INTEGER NOT NULL DEFAULT 1,
    start_date DATE NOT NULL,
    end_date DATE,
    weeks INTEGER NOT NULL DEFAULT 12,
    active BOOLEAN NOT NULL DEFAULT TRUE,
    deleted_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_program_recurring_schedules_program
    ON fitness.program_recurring_schedules (program_id, active, created_at ASC);

COMMENT ON TABLE fitness.program_recurring_schedules IS 'Named recurring schedules linked to a program workout grouping, supporting weekday + multi-week interval cadence and non-destructive future-only session materialization.';
COMMENT ON COLUMN fitness.program_recurring_schedules.id IS 'Unique recurring schedule identifier (psch-*).';
COMMENT ON COLUMN fitness.program_recurring_schedules.program_id IS 'Parent training program ID.';
COMMENT ON COLUMN fitness.program_recurring_schedules.group_id IS 'Linked ProgramWorkoutGroup ID.';
COMMENT ON COLUMN fitness.program_recurring_schedules.group_name IS 'Snapshot of linked workout group name for display and history.';
COMMENT ON COLUMN fitness.program_recurring_schedules.name IS 'Trainer-chosen recurring schedule name.';
COMMENT ON COLUMN fitness.program_recurring_schedules.workout_item_ids IS 'Optional subset of group workout item IDs to include; empty means all workouts in the group.';
COMMENT ON COLUMN fitness.program_recurring_schedules.days_of_week IS 'JSON array of canonical weekday abbreviations (Mon..Sun).';
COMMENT ON COLUMN fitness.program_recurring_schedules.start_time IS 'Local start time in HH:MM 24-hour format.';
COMMENT ON COLUMN fitness.program_recurring_schedules.duration_minutes IS 'Scheduled session duration in minutes.';
COMMENT ON COLUMN fitness.program_recurring_schedules.interval_weeks IS 'Cadence interval in weeks (1 = every week, 2 = every 2 weeks, 3, 4+).';
COMMENT ON COLUMN fitness.program_recurring_schedules.start_week IS '1-indexed starting week offset within the program.';
COMMENT ON COLUMN fitness.program_recurring_schedules.start_date IS 'First calendar date eligible for materialized sessions.';
COMMENT ON COLUMN fitness.program_recurring_schedules.end_date IS 'Last calendar date eligible for materialized sessions.';
COMMENT ON COLUMN fitness.program_recurring_schedules.weeks IS 'Total span in weeks for this recurring schedule.';
COMMENT ON COLUMN fitness.program_recurring_schedules.active IS 'Whether this recurring schedule is currently active.';
COMMENT ON COLUMN fitness.program_recurring_schedules.deleted_at IS 'Soft-delete UTC timestamp if deleted; past sessions remain intact.';
COMMENT ON COLUMN fitness.program_recurring_schedules.created_at IS 'UTC timestamp when the recurring schedule was created.';
COMMENT ON COLUMN fitness.program_recurring_schedules.updated_at IS 'UTC timestamp when the recurring schedule was last updated.';

CREATE TABLE IF NOT EXISTS fitness.program_history_events (
    id TEXT PRIMARY KEY,
    program_id TEXT NOT NULL REFERENCES fitness.programs(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    actor_id TEXT NOT NULL,
    actor_name TEXT NOT NULL DEFAULT '',
    event_type TEXT NOT NULL,
    summary TEXT NOT NULL,
    details_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_program_history_events_program
    ON fitness.program_history_events (program_id, created_at DESC);

COMMENT ON TABLE fitness.program_history_events IS 'Append-only chronological audit log of every program update, workout grouping change, progression update, and recurring schedule creation/edit/deletion (preserving deleted schedule details).';
COMMENT ON COLUMN fitness.program_history_events.id IS 'Unique history event identifier (phist-*).';
COMMENT ON COLUMN fitness.program_history_events.program_id IS 'Parent training program ID.';
COMMENT ON COLUMN fitness.program_history_events.client_id IS 'Client user ID owning this program.';
COMMENT ON COLUMN fitness.program_history_events.actor_id IS 'User ID of the trainer/admin who made the change.';
COMMENT ON COLUMN fitness.program_history_events.actor_name IS 'Display name of the actor at the time of the change.';
COMMENT ON COLUMN fitness.program_history_events.event_type IS 'Machine event type (program_created, program_updated, group_created, group_updated, group_deleted, schedule_created, schedule_updated, schedule_deleted).';
COMMENT ON COLUMN fitness.program_history_events.summary IS 'Human-readable single-line summary of the program change.';
COMMENT ON COLUMN fitness.program_history_events.details_json IS 'Structured JSON snapshot of the change, preserving deleted recurring schedule cadence and progression details.';
COMMENT ON COLUMN fitness.program_history_events.created_at IS 'UTC timestamp when the history event occurred.';

ALTER TABLE fitness.scheduled_sessions
    ADD COLUMN IF NOT EXISTS recurring_schedule_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS workout_group_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_scheduled_sessions_recurring_schedule
    ON fitness.scheduled_sessions (recurring_schedule_id, scheduled_date ASC)
    WHERE recurring_schedule_id <> '';

COMMENT ON COLUMN fitness.scheduled_sessions.recurring_schedule_id IS 'Optional parent ProgramRecurringSchedule ID that materialized this session (empty for standalone sessions).';
COMMENT ON COLUMN fitness.scheduled_sessions.workout_group_id IS 'Optional parent ProgramWorkoutGroup ID associated with this materialized session.';

-- 5-Role least-privilege grants (zero grants on auth schema)
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA fitness TO fitness_app, fitness_worker;
GRANT SELECT ON ALL TABLES IN SCHEMA fitness TO fitness_explorer, fitness_readonly;

-- migrate:down
DROP INDEX IF EXISTS fitness.idx_scheduled_sessions_recurring_schedule;
ALTER TABLE fitness.scheduled_sessions
    DROP COLUMN IF EXISTS workout_group_id,
    DROP COLUMN IF EXISTS recurring_schedule_id;
DROP TABLE IF EXISTS fitness.program_history_events;
DROP TABLE IF EXISTS fitness.program_recurring_schedules;
DROP TABLE IF EXISTS fitness.program_workout_groups;
