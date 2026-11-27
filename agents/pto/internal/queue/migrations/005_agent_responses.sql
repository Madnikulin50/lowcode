-- Preserve the provider output before parsing or semantic validation.
ALTER TABLE inzh.agent_calls ADD COLUMN IF NOT EXISTS raw_output_json jsonb;
