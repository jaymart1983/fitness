-- migrate:up
CREATE EXTENSION IF NOT EXISTS pgcrypto;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'fitness_owner') THEN
        CREATE ROLE fitness_owner NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'fitness_app') THEN
        CREATE ROLE fitness_app NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'fitness_worker') THEN
        CREATE ROLE fitness_worker NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'fitness_explorer') THEN
        CREATE ROLE fitness_explorer NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'fitness_readonly') THEN
        CREATE ROLE fitness_readonly NOLOGIN;
    END IF;
END
$$;

CREATE SCHEMA IF NOT EXISTS auth AUTHORIZATION fitness_owner;
CREATE SCHEMA IF NOT EXISTS platform AUTHORIZATION fitness_owner;
CREATE SCHEMA IF NOT EXISTS core AUTHORIZATION fitness_owner;

REVOKE ALL ON SCHEMA auth FROM PUBLIC, fitness_explorer, fitness_readonly;
GRANT USAGE ON SCHEMA auth TO fitness_app;

REVOKE ALL ON SCHEMA platform FROM PUBLIC;
GRANT USAGE ON SCHEMA platform TO fitness_app, fitness_worker;

REVOKE ALL ON SCHEMA core FROM PUBLIC;
GRANT USAGE ON SCHEMA core TO fitness_app, fitness_worker, fitness_explorer, fitness_readonly;

-- migrate:down
DROP SCHEMA IF EXISTS core;
DROP SCHEMA IF EXISTS platform;
DROP SCHEMA IF EXISTS auth;
