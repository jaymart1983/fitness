-- migrate:up
-- Expand fitness.profiles.role constraint to support capability-based RBAC roles:
--   - admin:   Full platform administration + all trainer coaching capabilities
--   - trainer: Full coaching tools for assigned/shared clients + workout/equipment libraries
--   - client:  Own profile, schedule, workouts, equipment, and messaging only
--   - support: Future support role — global workout & equipment library access ONLY (zero client PII/data)

ALTER TABLE fitness.profiles
    DROP CONSTRAINT IF EXISTS profiles_role_check;

ALTER TABLE fitness.profiles
    ADD CONSTRAINT profiles_role_check
    CHECK (role IN ('admin', 'trainer', 'client', 'support'));

COMMENT ON COLUMN fitness.profiles.role IS 'RBAC role: admin (full admin + trainer), trainer (coaching), client (own training), support (workout/equipment library only, zero client data).';

-- 5-Role least-privilege grants (zero grants on auth schema)
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA fitness TO fitness_app, fitness_worker;
GRANT SELECT ON ALL TABLES IN SCHEMA fitness TO fitness_explorer, fitness_readonly;

-- migrate:down
ALTER TABLE fitness.profiles
    DROP CONSTRAINT IF EXISTS profiles_role_check;

ALTER TABLE fitness.profiles
    ADD CONSTRAINT profiles_role_check
    CHECK (role IN ('trainer', 'client', 'admin'));
