-- Состояния отмены задания (control() воркера останавливает обработку).
ALTER TABLE inzh.jobs DROP CONSTRAINT IF EXISTS jobs_state_check;
ALTER TABLE inzh.jobs ADD CONSTRAINT jobs_state_check
 CHECK (state IN ('pending','running','delivering','done','failed','cancel_requested','cancelled'));
