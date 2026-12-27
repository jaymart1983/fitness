-- migrate:up
-- Client onboarding checklist, health concerns & disclaimer acceptance, and My Gym details + media.
-- 5-Role least-privilege grants across schema fitness (zero grants on auth schema).

ALTER TABLE fitness.profiles
    ADD COLUMN IF NOT EXISTS health_concerns TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS health_disclaimer_accepted_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS gym_type TEXT NOT NULL DEFAULT ''
        CHECK (gym_type IN ('', 'commercial', 'home')),
    ADD COLUMN IF NOT EXISTS gym_notes TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS gym_media_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS onboarding_completed_at TIMESTAMPTZ;

COMMENT ON COLUMN fitness.profiles.health_concerns IS 'Private client-provided health concerns and medical considerations; strictly visible only to the client, their assigned trainer, and authorized administrators.';
COMMENT ON COLUMN fitness.profiles.health_disclaimer_accepted_at IS 'UTC timestamp when the client acknowledged the non-HIPAA privacy notice before submitting health concerns.';
COMMENT ON COLUMN fitness.profiles.gym_type IS 'Client gym environment classification: commercial, home, or empty if not yet selected.';
COMMENT ON COLUMN fitness.profiles.gym_notes IS 'Brief client notes describing their gym setup, access hours, or available space.';
COMMENT ON COLUMN fitness.profiles.gym_media_json IS 'JSON array of client-uploaded or recorded My Gym photos and walkthrough videos (GymMediaItem).';
COMMENT ON COLUMN fitness.profiles.onboarding_completed_at IS 'UTC timestamp when the client completed all 4 guided onboarding setup steps.';

-- 5-Role least-privilege grants (zero grants on auth schema)
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA fitness TO fitness_app, fitness_worker;
GRANT SELECT ON ALL TABLES IN SCHEMA fitness TO fitness_explorer, fitness_readonly;

-- migrate:down
ALTER TABLE fitness.profiles
    DROP COLUMN IF EXISTS onboarding_completed_at,
    DROP COLUMN IF EXISTS gym_media_json,
    DROP COLUMN IF EXISTS gym_notes,
    DROP COLUMN IF EXISTS gym_type,
    DROP COLUMN IF EXISTS health_disclaimer_accepted_at,
    DROP COLUMN IF EXISTS health_concerns;
