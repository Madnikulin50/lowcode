-- История запусков: у комплекта может быть несколько заданий (перезапуски).
ALTER TABLE inzh.jobs DROP CONSTRAINT IF EXISTS jobs_kit_id_key;
