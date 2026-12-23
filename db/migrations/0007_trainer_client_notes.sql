-- migrate:up
-- Strictly trainer-only private client notes (plans, family details, pet names, personal reminders).
-- Stored in a dedicated table separate from fitness.profiles so client-accessible profile/account
-- serializers can never accidentally leak private trainer notes.

CREATE TABLE IF NOT EXISTS fitness.trainer_client_notes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    client_id TEXT NOT NULL,
    trainer_id TEXT NOT NULL,
    author_name TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL,
    pinned BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE fitness.trainer_client_notes OWNER TO fitness_owner;

CREATE INDEX IF NOT EXISTS idx_trainer_client_notes_client
    ON fitness.trainer_client_notes (client_id, pinned DESC, updated_at DESC);

COMMENT ON TABLE fitness.trainer_client_notes IS 'Strictly trainer-only private notes about a client (plans, family, pets, personal reminders). Never exposed to clients, AI auto-replies, or client-accessible MCP tools.';
COMMENT ON COLUMN fitness.trainer_client_notes.id IS 'Unique identifier for the trainer client note.';
COMMENT ON COLUMN fitness.trainer_client_notes.client_id IS 'Target client user_id the private note belongs to.';
COMMENT ON COLUMN fitness.trainer_client_notes.trainer_id IS 'Author trainer user_id who created the note.';
COMMENT ON COLUMN fitness.trainer_client_notes.author_name IS 'Display name of the authoring trainer.';
COMMENT ON COLUMN fitness.trainer_client_notes.body IS 'Private trainer-only note text (never shown to clients).';
COMMENT ON COLUMN fitness.trainer_client_notes.pinned IS 'Whether the note is pinned to the top of the client profile notes card.';
COMMENT ON COLUMN fitness.trainer_client_notes.created_at IS 'UTC timestamp when the note was created.';
COMMENT ON COLUMN fitness.trainer_client_notes.updated_at IS 'UTC timestamp when the note was last updated.';

-- 5-Role least-privilege grants (zero grants on auth schema)
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE fitness.trainer_client_notes TO fitness_app, fitness_worker;
GRANT SELECT ON TABLE fitness.trainer_client_notes TO fitness_explorer, fitness_readonly;

-- migrate:down
DROP TABLE IF EXISTS fitness.trainer_client_notes;
