import React, { useMemo, useState } from 'react';
import { closestCenter, DndContext, DragOverlay, KeyboardSensor, PointerSensor, useDraggable, useDroppable, useSensor, useSensors, type DragEndEvent, type DragStartEvent } from '@dnd-kit/core';
import { ChevronDown, ChevronRight, GripVertical } from 'lucide-react';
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
  treeControls?: boolean;
  toolbarActions?: React.ReactNode;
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

type RowProps = Omit<Props, 'tasks' | 'emptyMessage' | 'treeControls' | 'toolbarActions'> & { task: Task; now: number; tree?: boolean; child?: boolean; childCount?: number; expanded?: boolean; onExpand?: () => void };

function TaskRow({ task, showProject = false, onOpen, onClaim, claimingId = '', now, selection, tree, child, childCount = 0, expanded, onExpand }: RowProps) {
  const { attributes, listeners, setNodeRef: setDragHandleRef, isDragging } = useDraggable({ id: task.id, disabled: tree });
  const { setNodeRef: setRowRef, isOver } = useDroppable({ id: `task-drop-${task.id}` });
  const deadlineState = taskDeadlineState(task, now);
  const overdue = deadlineState === 'overdue';
  const dueSoon = deadlineState === 'due_soon';
  const dueRelative = dueSoon ? deadlineRelative(task.due_at, now)?.text ?? '' : '';
  const statusText = taskStatusLabel(task);
  return <tr ref={setRowRef} className={`${isOver ? 'is-drag-over' : ''}${isDragging ? ' is-dragging' : ''}${child ? ' task-tree-child' : ''}`} data-task-id={task.id}>
    {selection && <td><input type="checkbox" aria-label={`选择任务 ${task.number}`} checked={selection.ids.includes(task.id)} disabled={selection.disabled} onChange={() => selection.onToggle(task.id)} /></td>}
    <td>
      <div className="task-cell">
        {!tree && <button
          type="button"
          className="drag-handle"
          aria-label={`拖动调整任务 ${task.number} 的顺序`}
          title="拖动调整当前列表的显示顺序（仅本机）"
          ref={setDragHandleRef}
          {...attributes}
          {...listeners}
        ><GripVertical size={14} aria-hidden="true" /></button>}
        {tree && !child && <span className="task-tree-toggle-slot">{childCount > 0 && <button type="button" className="task-tree-toggle" aria-label={`${expanded ? '收起' : '展开'}任务 ${task.number} 的本页子任务`} aria-expanded={expanded} onClick={onExpand}>{expanded ? <ChevronDown size={15} /> : <ChevronRight size={15} />}</button>}</span>}
        {tree && child && <span className="task-tree-branch" aria-hidden="true" />}
        <div className="task-cell-main">
          <div className="task-number-line"><span className="task-number">{task.number}</span>{task.parent && !child && <span className="task-parent-chip" title={`父任务：${task.parent.number} ${task.parent.title}`}>父任务 {task.parent.number}</span>}{tree && !task.parent && task.subtask_progress && task.subtask_progress.total > 0 && <span className="task-parent-chip">子任务 {task.subtask_progress.completed}/{task.subtask_progress.total}</span>}{showProject && <span className="task-project-chip">{task.project_name}</span>}{task.project_archived && <span className="badge badge-warning">项目已归档</span>}</div>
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

export default function TaskTable({ tasks, showProject = false, onOpen, onClaim, claimingId = '', emptyMessage, selection, treeControls = false, toolbarActions }: Props) {
  const now = useCurrentTime();
  const [tree, setTree] = useState(true);
  const [collapsedIds, setCollapsedIds] = useState<string[]>([]);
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
  const treeEnabled = treeControls && tree;
  const childrenByParent = new Map<string, Task[]>();
  const presentIds = new Set(orderedTasks.map(task => task.id));
  if (treeEnabled) for (const task of orderedTasks) {
    const parentId = task.parent?.id ?? task.parent_task_id;
    if (parentId && presentIds.has(parentId)) childrenByParent.set(parentId, [...(childrenByParent.get(parentId) ?? []), task]);
  }
  const hasCollapsed = collapsedIds.some(id => childrenByParent.has(id));
  const visibleTasks: { task: Task; child: boolean }[] = [];
  for (const task of orderedTasks) {
    const parentId = task.parent?.id ?? task.parent_task_id;
    if (treeEnabled && parentId && presentIds.has(parentId)) continue;
    visibleTasks.push({ task, child: false });
    if (treeEnabled && !collapsedIds.includes(task.id)) for (const childTask of childrenByParent.get(task.id) ?? []) visibleTasks.push({ task: childTask, child: true });
  }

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
    {treeControls && <div className="task-tree-toolbar">
      <div className="task-view-switch" role="group" aria-label="列表排列方式">
        <button type="button" aria-pressed={tree} onClick={() => setTree(true)}>树形视图</button>
        <button type="button" aria-pressed={!tree} onClick={() => setTree(false)}>平铺列表</button>
      </div>
      {tree && childrenByParent.size > 0 && <button type="button" className="secondary compact" title="仅展开或收起本页的子任务" onClick={() => setCollapsedIds(hasCollapsed ? [] : [...childrenByParent.keys()])}>
        {hasCollapsed ? <ChevronRight size={14} /> : <ChevronDown size={14} />}{hasCollapsed ? '全部展开' : '全部收起'}
      </button>}
      {toolbarActions}
    </div>}
    <div className="table-scroll"><table className={`accounts-table task-table${treeEnabled ? ' task-tree-table' : ''}`}>
      <thead><tr>
        {selection && <th><input type="checkbox" aria-label="全选本页任务" title="全选本页任务，包括折叠的子任务" checked={tasks.length > 0 && tasks.every(task => selection.ids.includes(task.id))} disabled={selection.disabled} onChange={selection.onToggleAll} /></th>}
        <th>任务</th><th>状态</th><th>优先级</th><th>负责人</th><th>截止时间</th><th>操作</th>
      </tr></thead>
      <tbody>
        {visibleTasks.map(({ task, child }) => <TaskRow key={task.id} task={task} showProject={showProject} onOpen={onOpen} onClaim={onClaim} claimingId={claimingId} now={now} selection={selection} tree={treeEnabled} child={child} childCount={childrenByParent.get(task.id)?.length ?? 0} expanded={!collapsedIds.includes(task.id)} onExpand={() => setCollapsedIds(current => current.includes(task.id) ? current.filter(id => id !== task.id) : [...current, task.id])} />)}
      </tbody>
    </table></div>
    <DragOverlay dropAnimation={null} style={{ width: 'auto', height: 'auto' }}>
      {activeTask ? <div className="task-drag-preview"><GripVertical size={14} aria-hidden="true" /><span>{activeTask.number}</span><strong>{activeTask.title}</strong></div> : null}
    </DragOverlay>
  </DndContext>;
}
