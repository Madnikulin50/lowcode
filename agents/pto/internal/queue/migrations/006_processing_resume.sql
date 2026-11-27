ALTER TABLE inzh.jobs DROP CONSTRAINT IF EXISTS jobs_kit_id_key;
CREATE INDEX IF NOT EXISTS jobs_kit_created ON inzh.jobs(kit_id,created_at);
ALTER TABLE inzh.jobs DROP CONSTRAINT IF EXISTS jobs_state_check;
ALTER TABLE inzh.jobs ADD CONSTRAINT jobs_state_check CHECK (state IN ('pending','running','delivering','done','failed','cancelled'));
ALTER TABLE inzh.agent_calls ADD COLUMN IF NOT EXISTS reused_from_job_id text NOT NULL DEFAULT '';
