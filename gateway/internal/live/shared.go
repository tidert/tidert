package live

import (
	"context"
	"encoding/json"

	"github.com/tidert/tidert/gateway/internal/db"
)

const watchRow = ""

type PGShared struct{ DB *db.Pool }

func (s PGShared) Watch(ctx context.Context) error {
	_, err := s.DB.Exec(ctx, `
		INSERT INTO gateway_live_parts (instance_id, updated_at, part) VALUES ($1, now(), NULL)
		ON CONFLICT (instance_id) DO UPDATE SET updated_at = now()
		WHERE gateway_live_parts.updated_at < now() - interval '1 second'
	`, watchRow)
	return err
}

func (s PGShared) Watched(ctx context.Context) (bool, error) {
	var on bool
	err := s.DB.QueryRow(ctx, `
		SELECT COALESCE(bool_or(updated_at > now() - interval '5 seconds'), false)
		FROM gateway_live_parts WHERE instance_id = $1
	`, watchRow).Scan(&on)
	return on, err
}

func (s PGShared) Publish(ctx context.Context, p Part) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `
		INSERT INTO gateway_live_parts (instance_id, updated_at, part) VALUES ($1, now(), $2::jsonb)
		ON CONFLICT (instance_id) DO UPDATE SET updated_at = now(), part = EXCLUDED.part
	`, p.Instance, string(b))
	return err
}

func (s PGShared) Others(ctx context.Context, self string) ([]Part, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT part::text FROM gateway_live_parts
		WHERE instance_id <> $1 AND instance_id <> $2 AND part IS NOT NULL
		  AND updated_at > now() - interval '3 seconds'
	`, watchRow, self)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Part
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		var p Part
		if json.Unmarshal([]byte(raw), &p) == nil {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}
