-- migrate:up
-- Multi-trainer client ownership, status notes, and explicit trainer-to-trainer client sharing.

ALTER TABLE fitness.profiles
    ADD COLUMN IF NOT EXISTS status_badge TEXT NOT NULL DEFAULT 'On Track',
    ADD COLUMN IF NOT EXISTS status_note TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS shared_with_trainer_ids TEXT[] NOT NULL DEFAULT '{}';

COMMENT ON COLUMN fitness.profiles.shared_with_trainer_ids IS 'Trainer user IDs explicitly granted access to this client by the managing trainer.';

-- migrate:down
ALTER TABLE fitness.profiles
    DROP COLUMN IF EXISTS shared_with_trainer_ids,
    DROP COLUMN IF EXISTS status_note,
    DROP COLUMN IF EXISTS status_badge;
