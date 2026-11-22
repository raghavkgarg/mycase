package cache

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// ManualIntervention represents a user-facing manual check or operational follow-up
// stored in DuckDB until an operator resolves it.
type ManualIntervention struct {
	ID         string     `json:"id"`
	Scope      string     `json:"scope"`
	Severity   string     `json:"severity"`
	Summary    string     `json:"summary"`
	ActionHint string     `json:"action_hint,omitempty"`
	Status     string     `json:"status"`
	Resolution string     `json:"resolution,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
}

func normalizeManualScope(scope string) string {
	s := strings.TrimSpace(scope)
	if s == "" {
		return "ALL"
	}
	upper := strings.ToUpper(s)
	switch upper {
	case "ALL", "NSE", "US", "INDIA":
		if upper == "INDIA" {
			return "NSE"
		}
		return upper
	default:
		return strings.ToLower(s)
	}
}

func normalizeManualSeverity(severity string) string {
	switch strings.ToUpper(strings.TrimSpace(severity)) {
	case "CRITICAL", "CRIT":
		return "CRITICAL"
	case "INFO":
		return "INFO"
	default:
		return "WARN"
	}
}

func generateManualInterventionID(summary string) string {
	h := sha1.Sum([]byte(fmt.Sprintf("%s|%d", summary, time.Now().UnixNano())))
	return fmt.Sprintf("chk-%s-%s", time.Now().Format("20060102"), hex.EncodeToString(h[:3]))
}

// AddManualIntervention inserts or reopens a persistent manual check item in manual_interventions.
func (c *Cache) AddManualIntervention(ctx context.Context, item ManualIntervention) (ManualIntervention, error) {
	item.Summary = strings.TrimSpace(item.Summary)
	if item.Summary == "" {
		return item, fmt.Errorf("manual intervention summary is required")
	}
	item.ID = strings.TrimSpace(item.ID)
	if item.ID == "" {
		item.ID = generateManualInterventionID(item.Summary)
	}
	item.Scope = normalizeManualScope(item.Scope)
	item.Severity = normalizeManualSeverity(item.Severity)
	item.Status = "OPEN"

	_, err := c.db.ExecContext(ctx, `
		INSERT INTO manual_interventions (id, scope, severity, summary, action_hint, status, resolution, resolved_at)
		VALUES (?, ?, ?, ?, ?, 'OPEN', NULL, NULL)
		ON CONFLICT (id) DO UPDATE SET
			scope       = EXCLUDED.scope,
			severity    = EXCLUDED.severity,
			summary     = EXCLUDED.summary,
			action_hint = EXCLUDED.action_hint,
			status      = 'OPEN',
			resolution  = NULL,
			resolved_at = NULL
	`, item.ID, item.Scope, item.Severity, item.Summary, strings.TrimSpace(item.ActionHint))
	if err != nil {
		return item, fmt.Errorf("add manual intervention %q: %w", item.ID, err)
	}
	return item, nil
}

// ResolveManualIntervention marks a manual check RESOLVED with an optional resolution note.
func (c *Cache) ResolveManualIntervention(ctx context.Context, id, resolution string) (int64, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return 0, fmt.Errorf("manual intervention id is required")
	}
	res, err := c.db.ExecContext(ctx, `
		UPDATE manual_interventions
		SET status = 'RESOLVED',
		    resolution = NULLIF(?, ''),
		    resolved_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, strings.TrimSpace(resolution), id)
	if err != nil {
		return 0, fmt.Errorf("resolve manual intervention %q: %w", id, err)
	}
	affected, _ := res.RowsAffected()
	return affected, nil
}

// ReopenManualIntervention restores a previously resolved manual check to OPEN status.
func (c *Cache) ReopenManualIntervention(ctx context.Context, id string) (int64, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return 0, fmt.Errorf("manual intervention id is required")
	}
	res, err := c.db.ExecContext(ctx, `
		UPDATE manual_interventions
		SET status = 'OPEN',
		    resolution = NULL,
		    resolved_at = NULL
		WHERE id = ?
	`, id)
	if err != nil {
		return 0, fmt.Errorf("reopen manual intervention %q: %w", id, err)
	}
	affected, _ := res.RowsAffected()
	return affected, nil
}

// ListManualInterventions returns open (or all, when includeResolved is true) manual checks.
func (c *Cache) ListManualInterventions(ctx context.Context, includeResolved bool) ([]ManualIntervention, error) {
	return listManualInterventions(ctx, c.db, includeResolved, nil)
}

// ListOpenManualInterventionsForScope queries open manual checks matching any of the supplied scopes
// (typically "ALL", normalized index name, and market such as "NSE" or "US").
func ListOpenManualInterventionsForScope(ctx context.Context, db *sql.DB, scopes ...string) ([]ManualIntervention, error) {
	var clean []string
	seen := make(map[string]bool)
	for _, s := range scopes {
		norm := normalizeManualScope(s)
		if norm != "" && !seen[norm] {
			seen[norm] = true
			clean = append(clean, norm)
		}
	}
	if !seen["ALL"] {
		clean = append(clean, "ALL")
	}
	return listManualInterventions(ctx, db, false, clean)
}

func listManualInterventions(ctx context.Context, db *sql.DB, includeResolved bool, scopes []string) ([]ManualIntervention, error) {
	var conds []string
	var args []any

	if !includeResolved {
		conds = append(conds, "status = 'OPEN'")
	}
	if len(scopes) > 0 {
		placeholders := make([]string, len(scopes))
		for i, s := range scopes {
			placeholders[i] = "?"
			args = append(args, s)
		}
		conds = append(conds, fmt.Sprintf("scope IN (%s)", strings.Join(placeholders, ", ")))
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = "WHERE " + strings.Join(conds, " AND ")
	}

	query := fmt.Sprintf(`
		SELECT
			id,
			scope,
			severity,
			summary,
			COALESCE(action_hint, ''),
			status,
			COALESCE(resolution, ''),
			created_at,
			resolved_at
		FROM manual_interventions
		%s
		ORDER BY
			CASE status WHEN 'OPEN' THEN 0 ELSE 1 END ASC,
			CASE severity WHEN 'CRITICAL' THEN 0 WHEN 'WARN' THEN 1 ELSE 2 END ASC,
			created_at DESC,
			id ASC
	`, whereClause)

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list manual interventions: %w", err)
	}
	defer rows.Close()

	var out []ManualIntervention
	for rows.Next() {
		var m ManualIntervention
		var resolvedAt sql.NullTime
		if err := rows.Scan(
			&m.ID, &m.Scope, &m.Severity, &m.Summary, &m.ActionHint,
			&m.Status, &m.Resolution, &m.CreatedAt, &resolvedAt,
		); err != nil {
			return nil, fmt.Errorf("scan manual intervention: %w", err)
		}
		if resolvedAt.Valid {
			t := resolvedAt.Time
			m.ResolvedAt = &t
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

