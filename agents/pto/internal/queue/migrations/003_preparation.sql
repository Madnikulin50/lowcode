CREATE TABLE IF NOT EXISTS inzh.page_blobs (
 sha256 text PRIMARY KEY,
 content bytea NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS inzh.document_preparations (
 job_id text NOT NULL REFERENCES inzh.jobs(id) ON DELETE CASCADE,
 input_sha256 text NOT NULL,
 artifact_sha256 text NOT NULL,
 metadata_json jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(job_id,input_sha256)
);
CREATE TABLE IF NOT EXISTS inzh.preparation_pages (
 job_id text NOT NULL,
 input_sha256 text NOT NULL,
 page_id text NOT NULL,
 blob_sha256 text NOT NULL REFERENCES inzh.page_blobs(sha256),
 PRIMARY KEY(job_id,input_sha256,page_id),
 FOREIGN KEY(job_id,input_sha256) REFERENCES inzh.document_preparations(job_id,input_sha256) ON DELETE CASCADE
);
