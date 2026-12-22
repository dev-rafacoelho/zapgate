package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

const schema = `
CREATE TABLE IF NOT EXISTS instances (
	name        TEXT PRIMARY KEY,
	webhook_url TEXT NOT NULL,
	device_jid  TEXT NOT NULL DEFAULT '',
	created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS media_keys (
	instance        TEXT NOT NULL,
	message_id      TEXT NOT NULL,
	direct_path     TEXT NOT NULL,
	media_key       BYTEA NOT NULL,
	file_enc_sha256 BYTEA NOT NULL,
	file_sha256     BYTEA NOT NULL,
	file_length     BIGINT NOT NULL,
	media_type      TEXT NOT NULL,
	mime_type       TEXT NOT NULL,
	file_name       TEXT NOT NULL DEFAULT '',
	created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
	PRIMARY KEY (instance, message_id)
);
CREATE INDEX IF NOT EXISTS idx_media_keys_created ON media_keys (created_at);
-- Instante em que o aparelho foi deslogado (pelo celular ou pela API). No
-- pareamento seguinte, o history sync reemite as mensagens a partir daqui
-- (ver wa/history.go). NULL = nunca deslogou / instancia nova.
ALTER TABLE instances ADD COLUMN IF NOT EXISTS logged_out_at TIMESTAMPTZ;
CREATE TABLE IF NOT EXISTS calls (
	instance          TEXT NOT NULL,
	call_id           TEXT NOT NULL,
	peer              TEXT NOT NULL,
	direction         TEXT NOT NULL,
	state             TEXT NOT NULL,
	started_at        TIMESTAMPTZ NOT NULL,
	answered_at       TIMESTAMPTZ,
	ended_at          TIMESTAMPTZ,
	end_reason        TEXT NOT NULL DEFAULT '',
	transcript_status TEXT NOT NULL,
	transcript        JSONB,
	PRIMARY KEY (instance, call_id)
);
`

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, schema)
	return err
}
