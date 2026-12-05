-- Состояние частей обработки: фиксация результата/попыток каждой части.
-- Часть после исчерпания попыток помечается failed, задание продолжается
-- с частичным покрытием вместо полной остановки.
CREATE TABLE IF NOT EXISTS inzh.job_parts (
 job_id text NOT NULL REFERENCES inzh.jobs(id) ON DELETE CASCADE,
 kind text NOT NULL,
 part_id text NOT NULL,
 state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','running','done','failed')),
 attempts integer NOT NULL DEFAULT 0,
 error_code text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(job_id,kind,part_id)
);
