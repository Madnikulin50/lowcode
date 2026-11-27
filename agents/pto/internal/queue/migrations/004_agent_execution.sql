CREATE TABLE IF NOT EXISTS inzh.agent_calls (
 job_id text NOT NULL REFERENCES inzh.jobs(id) ON DELETE CASCADE,
 phase text NOT NULL,
 request_sha256 text NOT NULL,
 model text NOT NULL,
 stage_name text NOT NULL,
 state text NOT NULL DEFAULT 'requested',
 artifact_json jsonb,
 response_json jsonb,
 duration_ms integer NOT NULL DEFAULT 0,
 error_code text NOT NULL DEFAULT '',
 usage_sent boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now(),
 finished_at timestamptz,
 PRIMARY KEY(job_id,phase)
);
CREATE TABLE IF NOT EXISTS inzh.execution_outcomes (
 job_id text PRIMARY KEY REFERENCES inzh.jobs(id) ON DELETE CASCADE,
 outcome_json jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
