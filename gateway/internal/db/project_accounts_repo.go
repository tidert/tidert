package db

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ProjectAccountPrefix marks a published project's billing identity. Its
// prepaid balance lives in gateway_project_accounts, never on a plan row.
const ProjectAccountPrefix = "proj_"

var ErrNoProjectAccount = errors.New("project account does not exist")

func IsProjectAccount(userID string) bool { return strings.HasPrefix(userID, ProjectAccountPrefix) }

// Project modes: test bills the creator's own plan, live the project balance.
const (
	ProjectModeTest = "test"
	ProjectModeLive = "live"
)

type ProjectAccount struct {
	ID          string
	OwnerUserID string
	Name        string
	Mode        string
	BalanceUSD  float64
	GrantedUSD  float64
}

const projectAccountCols = `id, owner_user_id, name, mode, balance_usd::float8, granted_total_usd::float8`

func scanProjectAccount(row pgx.Row) (*ProjectAccount, error) {
	a := &ProjectAccount{}
	err := row.Scan(&a.ID, &a.OwnerUserID, &a.Name, &a.Mode, &a.BalanceUSD, &a.GrantedUSD)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoProjectAccount
	}
	if err != nil {
		return nil, err
	}
	return a, nil
}

// EnsureProjectAccount creates the account once; an existing one keeps its
// balance and owner (only the name follows).
func (p *Pool) EnsureProjectAccount(ctx context.Context, id, ownerUserID, name string) (*ProjectAccount, error) {
	if !IsProjectAccount(id) || ownerUserID == "" {
		return nil, errors.New("invalid project account")
	}
	return scanProjectAccount(p.QueryRow(ctx, `
		INSERT INTO gateway_project_accounts (id, owner_user_id, name)
		VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, updated_at = NOW()
		RETURNING `+projectAccountCols, id, ownerUserID, name))
}

func (p *Pool) GetProjectAccount(ctx context.Context, id string) (*ProjectAccount, error) {
	return scanProjectAccount(p.QueryRow(ctx, `SELECT `+projectAccountCols+` FROM gateway_project_accounts WHERE id = $1`, id))
}

func (p *Pool) SetProjectMode(ctx context.Context, id, mode string) (*ProjectAccount, error) {
	if mode != ProjectModeTest && mode != ProjectModeLive {
		return nil, errors.New("invalid project mode")
	}
	return scanProjectAccount(p.QueryRow(ctx, `
		UPDATE gateway_project_accounts SET mode = $2, updated_at = NOW()
		WHERE id = $1 RETURNING `+projectAccountCols, id, mode))
}

// LoadProjectAccounts returns every project's owner and mode, for the
// quota engine's RAM mirror.
func (p *Pool) LoadProjectAccounts(ctx context.Context) ([]ProjectAccount, error) {
	rows, err := p.Query(ctx, `SELECT `+projectAccountCols+` FROM gateway_project_accounts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectAccount
	for rows.Next() {
		a, err := scanProjectAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

const creditProjectSQL = `
	UPDATE gateway_project_accounts
	SET balance_usd = balance_usd + $2, granted_total_usd = granted_total_usd + $2, updated_at = NOW()
	WHERE id = $1
	RETURNING balance_usd::float8`

func (p *Pool) creditProject(ctx context.Context, id string, amountUSD float64) (float64, error) {
	var bal float64
	err := p.QueryRow(ctx, creditProjectSQL, id, amountUSD).Scan(&bal)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNoProjectAccount
	}
	return bal, err
}

func (p *Pool) setProject(ctx context.Context, id string, amountUSD float64) (float64, error) {
	var bal float64
	err := p.QueryRow(ctx, `
		UPDATE gateway_project_accounts SET balance_usd = GREATEST(0, $2), updated_at = NOW()
		WHERE id = $1 RETURNING balance_usd::float8
	`, id, amountUSD).Scan(&bal)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNoProjectAccount
	}
	return bal, err
}

func (p *Pool) debitProject(ctx context.Context, id string, costUSD float64) (float64, error) {
	var bal float64
	err := p.QueryRow(ctx, `
		UPDATE gateway_project_accounts SET balance_usd = GREATEST(0, balance_usd - $2), updated_at = NOW()
		WHERE id = $1 RETURNING balance_usd::float8
	`, id, costUSD).Scan(&bal)
	return bal, err
}

func (p *Pool) loadProjectBalances(ctx context.Context, out map[string]float64) error {
	rows, err := p.Query(ctx, `SELECT id, balance_usd::float8 FROM gateway_project_accounts WHERE balance_usd > 0`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var bal float64
		if err := rows.Scan(&id, &bal); err != nil {
			return err
		}
		out[id] = bal
	}
	return rows.Err()
}
