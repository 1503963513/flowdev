package auth

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
)

type taskFilterOption struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ProjectID   string `json:"project_id"`
	ProjectName string `json:"project_name"`
}

type taskFilterOptions struct {
	Categories []taskFilterOption `json:"categories"`
	Labels     []taskFilterOption `json:"labels"`
}

type taskFilterOptionsStore interface {
	ListTaskFilterOptions(context.Context, string) (taskFilterOptions, error)
}

func (h *handler) listTaskFilterOptions(w http.ResponseWriter, r *http.Request) {
	session, _, ok := h.requireTaskSession(w, r)
	if !ok {
		return
	}
	store, ok := h.store.(taskFilterOptionsStore)
	if !ok {
		h.fail(w, errors.New("task filter options are not configured"))
		return
	}
	options, err := store.ListTaskFilterOptions(r.Context(), session.User.ID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, options)
}

func (s *Postgres) ListTaskFilterOptions(ctx context.Context, actorID string) (taskFilterOptions, error) {
	result := taskFilterOptions{Categories: []taskFilterOption{}, Labels: []taskFilterOption{}}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return result, err
	}
	if err = lockProjectRead(ctx, tx); err != nil {
		return result, err
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, `WITH visible AS (
		SELECT p.id,p.name FROM projects p WHERE $2::boolean OR EXISTS (
			SELECT 1 FROM project_members pm JOIN users u ON u.id=pm.user_id AND u.active
			WHERE pm.project_id=p.id AND pm.user_id=$1::bigint)
	)
	SELECT 'category',c.id::text,c.name,p.id::text,p.name FROM project_categories c JOIN visible p ON p.id=c.project_id
	UNION ALL
	SELECT 'label',l.id::text,l.name,p.id::text,p.name FROM project_labels l JOIN visible p ON p.id=l.project_id
	ORDER BY 5,3,2`, actor.ID, actor.SystemAdmin)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var option taskFilterOption
		if err = rows.Scan(&kind, &option.ID, &option.Name, &option.ProjectID, &option.ProjectName); err != nil {
			return result, err
		}
		if kind == "category" {
			result.Categories = append(result.Categories, option)
		} else {
			result.Labels = append(result.Labels, option)
		}
	}
	if err = rows.Err(); err != nil {
		return result, err
	}
	if err = rows.Close(); err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}
