package auth

import (
	"context"
	"database/sql"
)

func (s *Postgres) bulkLock(ctx context.Context, actorID, projectID, taskID string, version int64) (*sql.Tx, projectActor, Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, projectActor{}, Task{}, err
	}
	fail := func(err error) (*sql.Tx, projectActor, Task, error) {
		_ = tx.Rollback()
		return nil, projectActor{}, Task{}, err
	}
	if err = lockAccountAdminShared(ctx, tx); err != nil {
		return fail(err)
	}
	actor, err := requireProjectActorTx(ctx, tx, actorID)
	if err != nil {
		return fail(err)
	}
	task, _, project, err := lockTaskForMutationTx(ctx, tx, actor, taskID, false)
	if err != nil {
		return fail(err)
	}
	if task.ProjectID != projectID {
		return fail(ErrNotFound)
	}
	if project.Archived {
		return fail(ErrProjectArchived)
	}
	if version != task.Version {
		return fail(ErrTaskConflict)
	}
	return tx, actor, task, nil
}

func (s *Postgres) CheckBulkAssignee(ctx context.Context, actorID, projectID, taskID string, version int64) error {
	tx, _, task, err := s.bulkLock(ctx, actorID, projectID, taskID, version)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !task.CanTransfer {
		return ErrForbidden
	}
	return tx.Commit()
}

func (s *Postgres) ClearBulkAssignee(ctx context.Context, actorID, projectID, taskID string, version int64) error {
	tx, actor, task, err := s.bulkLock(ctx, actorID, projectID, taskID, version)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if task.Assignee == nil {
		if !task.CanAssign {
			return ErrForbidden
		}
		return tx.Commit()
	}
	if !task.CanTransfer {
		return ErrForbidden
	}
	if task.Status != taskStatusPending {
		return ErrInvalidTaskTransition
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET assignee_id=NULL,version=version+1,updated_at=now() WHERE id=$1::bigint`, taskID); err != nil {
		return err
	}
	_, err = s.finishTaskActionTx(ctx, tx, actor, taskID, "task.unassigned", map[string]any{"from": taskUserDetails(task.Assignee), "to": nil})
	return err
}

func (s *Postgres) ValidateBulkLabel(ctx context.Context, actorID, projectID, taskID string, version int64, labelID string) error {
	tx, _, task, err := s.bulkLock(ctx, actorID, projectID, taskID, version)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !task.CanEdit {
		return ErrForbidden
	}
	if _, err = resolveTaskLabelsTx(ctx, tx, projectID, []string{labelID}); err != nil {
		return err
	}
	return tx.Commit()
}
