import React, { useMemo, useState } from 'react';
import { closestCenter, DndContext, DragOverlay, KeyboardSensor, PointerSensor, useDraggable, useDroppable, useSensor, useSensors, type DragEndEvent, type DragStartEvent } from '@dnd-kit/core';
import { GripVertical } from 'lucide-react';
import { Task } from './api';
import { deadlineRelative, formatDateTime, formatTaskDue, taskDeadlineState, taskPriorityClass, taskPriorityLabel, taskStatusClass, taskStatusLabel } from './taskPresentation';
import { useCurrentTime } from './useCurrentTime';

type Props = {
  tasks: Task[];
  showProject?: boolean;
  onOpen: (task: Task) => void;
  onClaim?: (task: Task) => void;
  claimingId?: string;
  emptyMessage: string;
  selection?: { ids: string[]; onToggle: (id: string) => void; onToggleAll: () => void; disabled?: boolean };
};

export function reorderTaskIds(ids: string[], activeId: string, overId: string): string[] {
  const from = ids.indexOf(activeId);
  const to = ids.indexOf(overId);
  if (from < 0 || to < 0 || from === to) return ids;
  const next = [...ids];
  const [moved] = next.splice(from, 1);
  next.splice(to, 0, moved);
  return next;
}

type RowProps = Omit<Props, 'tasks' | 'emptyMessage'> & { task: Task; now: number };

function TaskRow({ task, showProject = false, onOpen, onClaim, claimingId = '', now, selection }: RowProps) {
  const { attributes, listeners, setNodeRef: setDragHandleRef, isDragging } = useDraggable({ id: task.id });
  const { setNodeRef: setRowRef, isOver } = useDroppable({ id: `task-drop-${task.id}` });
  const deadlineState = taskDeadlineState(task, now);
  const overdue = deadlineState === 'overdue';
  const dueSoon = deadlineState === 'due_soon';
  const dueRelative = dueSoon ? deadlineRelative(task.due_at, now)?.text ?? '' : '';
  const statusText = taskStatusLabel(task);
  return <tr ref={setRowRef} className={`${isOver ? 'is-drag-over' : ''}${isDragging ? ' is-dragging' : ''}`} data-task-id={task.id}>
    {selection && <td><input type="checkbox" aria-label={`选择任务 ${task.number}`} checked={selection.ids.includes(task.id)} disabled={selection.disabled} onChange={() => selection.onToggle(task.id)} /></td>}
    <td>
      <div className="task-cell">
        <button
          type="button"
          className="drag-handle"
          aria-label={`拖动调整任务 ${task.number} 的顺序`}
          title="拖动调整当前列表的显示顺序（仅本机）"
          ref={setDragHandleRef}
          {...attributes}
          {...listeners}
        ><GripVertical size={14} aria-hidden="true" /></button>
        <div className="task-cell-main">
          <div className="task-number-line"><span className="task-number">{task.number}</span>{task.parent && <span className="task-parent-chip" title={`父任务：${task.parent.number} ${task.parent.title}`}>父任务 {task.parent.number}</span>}{showProject && <span className="task-project-chip">{task.project_name}</span>}{task.project_archived && <span className="badge badge-warning">项目已归档</span>}</div>
          {task.category && <div className="task-category-row"><span className="task-category-chip">{task.category.name}</span></div>}
          {task.labels && task.labels.length > 0 && <div className="task-label-row" aria-label="任务标签">{task.labels.map(label => <span className="task-label-chip" key={label.id}>{label.name}</span>)}</div>}
          <button type="button" className="link-button task-title-button" aria-label={`查看任务 ${task.number}：${task.title}`} onClick={() => onOpen(task)}>{task.title}</button>
          <small className="task-meta-line">创建人 {task.creator.display_name} · 更新于 {formatDateTime(task.updated_at)}</small>
        </div>
      </div>
    </td>
    <td><span className={`task-status ${taskStatusClass(task)}`}>{statusText}</span></td>
    <td><span className={`task-priority ${taskPriorityClass(task.priority)}`}>{taskPriorityLabel(task.priority)}</span></td>
    <td>{task.assignee ? <div className="task-assignee"><span className="avatar avatar-small">{task.assignee.display_name.slice(0, 1).toUpperCase() || '?'}</span><div><strong>{task.assignee.display_name}</strong><small>@{task.assignee.username}{!task.assignee.active ? ' · 账号已停用' : ''}</small></div></div> : <span className="unassigned-label">未分派</span>}</td>
    <td><div className={`task-due${overdue ? ' overdue' : dueSoon ? ' due-soon' : ''}`}><time dateTime={task.due_at ?? undefined}>{formatTaskDue(task)}</time>{overdue && <small>已超期</small>}{dueSoon && <small>即将截止 · {dueRelative}</small>}</div></td>
    <td><div className="row-actions task-row-actions">
      <button type="button" className="link-button" aria-label={`查看任务 ${task.number}`} onClick={() => onOpen(task)}>查看</button>
      {onClaim && task.can_claim && <button type="button" className="link-button" aria-label={`认领任务 ${task.number}`} disabled={claimingId === task.id} onClick={() => onClaim(task)}>{claimingId === task.id ? '认领中…' : '认领'}</button>}
    </div></td>
  </tr>;
}

export default function TaskTable({ tasks, showProject = false, onOpen, onClaim, claimingId = '', emptyMessage, selection }: Props) {
  const now = useCurrentTime();
  const [orderedIds, setOrderedIds] = useState<string[]>([]);
  const [activeId, setActiveId] = useState<string | null>(null);
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 6 } }),
    useSensor(KeyboardSensor),
  );
  const orderedTasks = useMemo(() => {
    const byId = new Map(tasks.map(task => [task.id, task]));
    const seen = new Set<string>();
    const ordered: Task[] = [];
    for (const id of orderedIds) {
      const task = byId.get(id);
      if (task && !seen.has(id)) { ordered.push(task); seen.add(id); }
    }
    for (const task of tasks) {
      if (!seen.has(task.id)) { ordered.push(task); seen.add(task.id); }
    }
    return ordered;
  }, [orderedIds, tasks]);
  const activeTask = activeId ? tasks.find(task => task.id === activeId) : undefined;

  if (tasks.length === 0) return <div className="empty compact-empty task-empty">{emptyMessage}</div>;

  function handleDragStart(event: DragStartEvent) {
    setActiveId(String(event.active.id));
  }

  function handleDragEnd(event: DragEndEvent) {
    setActiveId(null);
    const active = String(event.active.id);
    const over = event.over ? String(event.over.id).replace(/^task-drop-/, '') : '';
    if (!over) return;
    const currentIds = orderedTasks.map(task => task.id);
    const next = reorderTaskIds(currentIds, active, over);
    if (next !== currentIds) setOrderedIds(next);
  }

  return <DndContext sensors={sensors} collisionDetection={closestCenter} onDragStart={handleDragStart} onDragEnd={handleDragEnd} onDragCancel={() => setActiveId(null)}>
    <div className="table-scroll"><table className="accounts-table task-table">
      <thead><tr>
        {selection && <th><input type="checkbox" aria-label="全选本页任务" checked={tasks.length > 0 && tasks.every(task => selection.ids.includes(task.id))} disabled={selection.disabled} onChange={selection.onToggleAll} /></th>}
        <th>任务</th><th>状态</th><th>优先级</th><th>负责人</th><th>截止时间</th><th>操作</th>
      </tr></thead>
      <tbody>
        {orderedTasks.map(task => <TaskRow key={task.id} task={task} showProject={showProject} onOpen={onOpen} onClaim={onClaim} claimingId={claimingId} now={now} selection={selection} />)}
      </tbody>
    </table></div>
    <DragOverlay dropAnimation={null} style={{ width: 'auto', height: 'auto' }}>
      {activeTask ? <div className="task-drag-preview"><GripVertical size={14} aria-hidden="true" /><span>{activeTask.number}</span><strong>{activeTask.title}</strong></div> : null}
    </DragOverlay>
  </DndContext>;
}
