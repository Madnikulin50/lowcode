CREATE SCHEMA IF NOT EXISTS inzh;
CREATE TABLE IF NOT EXISTS inzh.jobs (
 id text PRIMARY KEY,
 kit_id text NOT NULL UNIQUE,
 manifest_json text NOT NULL,
 manifest_hash text NOT NULL,
 state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','running','delivering','done','failed')),
 attempts integer NOT NULL DEFAULT 0,
 available_at timestamptz NOT NULL DEFAULT now(),
 lease_until timestamptz,
 lease_owner text,
 result_json jsonb,
 error_code text NOT NULL DEFAULT '',
 failure_reported boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS jobs_available ON inzh.jobs(state,available_at);
CREATE TABLE IF NOT EXISTS inzh.files (
 job_id text NOT NULL REFERENCES inzh.jobs(id),
 file_id text NOT NULL,
 path text NOT NULL,
 size bigint NOT NULL,
 sha256 text NOT NULL,
 checked_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(job_id,file_id)
);
