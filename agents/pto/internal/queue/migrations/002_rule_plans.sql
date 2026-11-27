CREATE TABLE IF NOT EXISTS inzh.rule_plans (
 job_id text PRIMARY KEY REFERENCES inzh.jobs(id),
 rule_version text NOT NULL,
 bundle_sha256 text NOT NULL,
 plan_json jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS inzh.stage_artifacts (
 job_id text NOT NULL REFERENCES inzh.jobs(id),
 stage text NOT NULL,
 artifact_sha256 text NOT NULL,
 artifact_json jsonb NOT NULL,
 validation_json jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(job_id,stage,artifact_sha256)
);
