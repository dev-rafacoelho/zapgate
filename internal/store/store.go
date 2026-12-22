package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zapprobr/zapgate/internal/model"
)

type Store struct{ pool *pgxpool.Pool }

type InstanceRow struct {
	Name        string
	WebhookURL  string
	DeviceJID   string
	LoggedOutAt *time.Time // nil = nunca deslogou
}

func Open(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) CreateInstance(ctx context.Context, name, webhookURL string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO instances (name, webhook_url) VALUES ($1,$2)`, name, webhookURL)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return model.ErrAlreadyExists
	}
	return err
}

func (s *Store) ListInstances(ctx context.Context) ([]InstanceRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, webhook_url, device_jid, logged_out_at FROM instances ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InstanceRow
	for rows.Next() {
		var r InstanceRow
		if err := rows.Scan(&r.Name, &r.WebhookURL, &r.DeviceJID, &r.LoggedOutAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetInstance(ctx context.Context, name string) (InstanceRow, error) {
	var r InstanceRow
	err := s.pool.QueryRow(ctx, `SELECT name, webhook_url, device_jid, logged_out_at FROM instances WHERE name=$1`, name).
		Scan(&r.Name, &r.WebhookURL, &r.DeviceJID, &r.LoggedOutAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, model.ErrNotFound
	}
	return r, err
}

func (s *Store) SetWebhook(ctx context.Context, name, url string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE instances SET webhook_url=$2 WHERE name=$1`, name, url)
	if err == nil && tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return err
}

func (s *Store) SetDeviceJID(ctx context.Context, name, jid string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE instances SET device_jid=$2 WHERE name=$1`, name, jid)
	if err == nil && tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return err
}

// SetLoggedOutAt grava o instante do logout (ver logged_out_at no schema).
func (s *Store) SetLoggedOutAt(ctx context.Context, name string, at time.Time) error {
	tag, err := s.pool.Exec(ctx, `UPDATE instances SET logged_out_at=$2 WHERE name=$1`, name, at)
	if err == nil && tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return err
}

func (s *Store) DeleteInstance(ctx context.Context, name string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op once Commit succeeds

	if _, err := tx.Exec(ctx, `DELETE FROM media_keys WHERE instance=$1`, name); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM calls WHERE instance=$1`, name); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM instances WHERE name=$1`, name); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) SaveMediaKeys(ctx context.Context, mk model.MediaKeys) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO media_keys (instance, message_id, direct_path, media_key, file_enc_sha256, file_sha256, file_length, media_type, mime_type, file_name)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (instance, message_id) DO UPDATE SET
			direct_path=EXCLUDED.direct_path, media_key=EXCLUDED.media_key,
			file_enc_sha256=EXCLUDED.file_enc_sha256, file_sha256=EXCLUDED.file_sha256,
			file_length=EXCLUDED.file_length, media_type=EXCLUDED.media_type,
			mime_type=EXCLUDED.mime_type, file_name=EXCLUDED.file_name`,
		mk.Instance, mk.MessageID, mk.DirectPath, mk.MediaKey, mk.FileEncSHA256, mk.FileSHA256,
		mk.FileLength, mk.MediaType, mk.MimeType, mk.FileName)
	return err
}

func (s *Store) GetMediaKeys(ctx context.Context, instance, messageID string) (model.MediaKeys, error) {
	mk := model.MediaKeys{Instance: instance, MessageID: messageID}
	err := s.pool.QueryRow(ctx, `
		SELECT direct_path, media_key, file_enc_sha256, file_sha256, file_length, media_type, mime_type, file_name
		FROM media_keys WHERE instance=$1 AND message_id=$2`, instance, messageID).
		Scan(&mk.DirectPath, &mk.MediaKey, &mk.FileEncSHA256, &mk.FileSHA256, &mk.FileLength, &mk.MediaType, &mk.MimeType, &mk.FileName)
	if errors.Is(err, pgx.ErrNoRows) {
		return mk, model.ErrNotFound
	}
	return mk, err
}

func (s *Store) PurgeOldMediaKeys(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM media_keys WHERE created_at < now() - interval '30 days'`)
	return tag.RowsAffected(), err
}


// Diag grava um passo de diagnóstico em zapgate_diag — diário legível direto
// no banco quando os logs do container não estão ao alcance. Best-effort:
// nunca falha a operação principal.
func (s *Store) Diag(ctx context.Context, what, msg string) {
	_, _ = s.pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS zapgate_diag (
		ts timestamptz NOT NULL DEFAULT now(), what text NOT NULL, msg text NOT NULL)`)
	_, _ = s.pool.Exec(ctx, `INSERT INTO zapgate_diag (what, msg) VALUES ($1, $2)`, what, msg)
}
