package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/zapprobr/zapgate/internal/model"
)

// SaveCall insere ou atualiza uma ligação.
func (s *Store) SaveCall(ctx context.Context, c model.CallInfo) error {
	var transcript []byte
	if c.Transcript != nil {
		var err error
		if transcript, err = json.Marshal(c.Transcript); err != nil {
			return err
		}
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO calls (instance, call_id, peer, direction, state, started_at, answered_at, ended_at, end_reason, transcript_status, transcript)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (instance, call_id) DO UPDATE SET
			state=EXCLUDED.state, answered_at=EXCLUDED.answered_at, ended_at=EXCLUDED.ended_at,
			end_reason=EXCLUDED.end_reason, transcript_status=EXCLUDED.transcript_status,
			transcript=EXCLUDED.transcript`,
		c.Instance, c.ID, c.Peer, c.Direction, c.State, c.StartedAt, c.AnsweredAt, c.EndedAt,
		c.EndReason, c.TranscriptStatus, transcript)
	return err
}

func (s *Store) GetCall(ctx context.Context, instance, id string) (model.CallInfo, error) {
	c := model.CallInfo{Instance: instance, ID: id}
	var transcript []byte
	err := s.pool.QueryRow(ctx, `
		SELECT peer, direction, state, started_at, answered_at, ended_at, end_reason, transcript_status, transcript
		FROM calls WHERE instance=$1 AND call_id=$2`, instance, id).
		Scan(&c.Peer, &c.Direction, &c.State, &c.StartedAt, &c.AnsweredAt, &c.EndedAt, &c.EndReason,
			&c.TranscriptStatus, &transcript)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, model.ErrNotFound
	}
	if err == nil && transcript != nil {
		err = json.Unmarshal(transcript, &c.Transcript)
	}
	return c, err
}
