-- migrate:up
-- Enable full Postgres persistence for Fitness domain data and bidirectional auth.users <-> fitness.profiles role sync.
--   1. Expand auth.users.role check constraint to include Fitness RBAC roles (admin, trainer, client, support, member)
--      so Admin role updates in /admin persist to both fitness.profiles and auth.users without violating check constraints.
--      (Zero privileges granted to fitness_readonly or fitness_explorer on auth schema.)
--   2. Add catalog_id column to fitness.client_equipment so client equipment links to fitness.equipment_catalog survive restarts.
--   3. Re-assert 5-role least-privilege grants across all fitness schema tables.

ALTER TABLE auth.users
    DROP CONSTRAINT IF EXISTS users_role_check;

ALTER TABLE auth.users
    ADD CONSTRAINT users_role_check
    CHECK (role IN ('admin', 'trainer', 'client', 'support', 'member'));

COMMENT ON COLUMN auth.users.role IS 'User RBAC role synced with fitness.profiles (admin, trainer, client, support, or legacy member).';

ALTER TABLE fitness.client_equipment
    ADD COLUMN IF NOT EXISTS catalog_id TEXT NOT NULL DEFAULT '';

COMMENT ON COLUMN fitness.client_equipment.catalog_id IS 'Optional parent fitness.equipment_catalog ID linked to this client equipment item.';

-- 5-Role least-privilege grants (zero grants on auth schema)
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA fitness TO fitness_app, fitness_worker;
GRANT SELECT ON ALL TABLES IN SCHEMA fitness TO fitness_explorer, fitness_readonly;

-- migrate:down
ALTER TABLE fitness.client_equipment
    DROP COLUMN IF EXISTS catalog_id;

ALTER TABLE auth.users
    DROP CONSTRAINT IF EXISTS users_role_check;

ALTER TABLE auth.users
    ADD CONSTRAINT users_role_check
    CHECK (role IN ('admin', 'member'));
