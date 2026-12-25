-- migrate:up
-- Keep canonical platform auth.users.role strictly in ('admin', 'member') across all homelab apps,
-- while fitness.profiles.role stores granular Fitness RBAC roles ('admin', 'trainer', 'client', 'support').
-- Any non-admin auth.users rows are normalized to 'member' before re-enforcing users_role_check.
-- (Zero privileges granted to fitness_readonly or fitness_explorer on auth schema.)

UPDATE auth.users
SET role = 'member',
    updated_at = now()
WHERE role NOT IN ('admin', 'member');

ALTER TABLE auth.users
    DROP CONSTRAINT IF EXISTS users_role_check;

ALTER TABLE auth.users
    ADD CONSTRAINT users_role_check
    CHECK (role IN ('admin', 'member'));

COMMENT ON COLUMN auth.users.role IS 'Canonical platform auth role (admin or member); granular Fitness RBAC roles (admin, trainer, client, support) live in fitness.profiles.role.';

-- migrate:down
ALTER TABLE auth.users
    DROP CONSTRAINT IF EXISTS users_role_check;

ALTER TABLE auth.users
    ADD CONSTRAINT users_role_check
    CHECK (role IN ('admin', 'trainer', 'client', 'support', 'member'));
