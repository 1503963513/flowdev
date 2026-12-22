import React, { useCallback, useEffect, useState } from 'react';
import { TaskLabel, TasksApi } from './api';
import { failureStatus, taskErrorText } from './taskPresentation';
import './project-labels.css';

const maxSelectedLabels = 20;

type Props = {
  api: TasksApi;
  projectId: string;
  value: string[];
  initialLabels?: TaskLabel[];
  disabled?: boolean;
  onChange: (next: string[]) => void;
  onSessionExpired: () => void;
};

export default function TaskLabelField({ api, projectId, value, initialLabels = [], disabled = false, onChange, onSessionExpired }: Props) {
  const [labels, setLabels] = useState<TaskLabel[]>([]);
  const [loading, setLoading] = useState(Boolean(api.listTaskLabels));
  const [error, setError] = useState('');
  const [retry, setRetry] = useState(0);
  const loadLabels = api.listTaskLabels;

  const load = useCallback(() => setRetry(count => count + 1), []);

  useEffect(() => {
    if (!loadLabels) { setLoading(false); return; }
    let active = true;
    setLoading(true);
    setError('');
    loadLabels(projectId).then(items => {
      if (active) setLabels(items);
    }).catch(failure => {
      if (!active) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setError(taskErrorText(failure, '暂时无法加载项目标签。'));
    }).finally(() => {
      if (active) setLoading(false);
    });
    return () => { active = false; };
  }, [loadLabels, projectId, retry, onSessionExpired]);

  const availableIds = new Set(labels.map(label => label.id));
  const selectedIds = value.filter(id => availableIds.has(id));
  const selectedCount = new Set(selectedIds).size;
  const fieldsetDisabled = disabled || loading || !loadLabels;

  function toggle(labelId: string, checked: boolean) {
    const current = value.filter(id => availableIds.has(id));
    const next = checked
      ? (current.includes(labelId) ? current : [...current, labelId])
      : current.filter(id => id !== labelId);
    onChange(next);
  }

  return <fieldset className="task-label-field" disabled={fieldsetDisabled}>
    <legend>标签（可选）</legend>
    {!loadLabels ? <p className="task-label-empty">{initialLabels.length > 0 ? `已选标签：${initialLabels.map(label => label.name).join('、')}。当前服务暂不支持修改标签。` : '当前服务暂不支持任务标签，任务将保持无标签。'}</p>
      : loading ? <p className="task-label-empty" role="status">正在加载项目标签…</p>
        : error ? <div className="hint task-label-hint task-label-error"><span>标签加载失败：{error} 你仍可保存原有标签设置。</span><button type="button" className="link-button" disabled={disabled} onClick={load}>重试</button></div>
          : labels.length === 0 ? <p className="task-label-empty">当前项目还没有可选标签。{initialLabels.length > 0 ? '已有标签设置会在保存时保持不变。' : '项目管理员可在项目资料中添加标签。'}</p>
            : <>
              <div className="task-label-options" role="group" aria-label="可选任务标签">
                {labels.map(label => {
                  const checked = selectedIds.includes(label.id);
                  const atLimit = selectedCount >= maxSelectedLabels;
                  const optionDisabled = disabled || (!checked && atLimit);
                  return <label key={label.id} className={`task-label-option${checked ? ' is-selected' : ''}${optionDisabled ? ' is-disabled' : ''}`} title={!checked && atLimit ? `最多选择 ${maxSelectedLabels} 个标签` : undefined}>
                    <input type="checkbox" checked={checked} disabled={optionDisabled} onChange={event => toggle(label.id, event.target.checked)} />
                    <span className="task-label-option-name">{label.name}</span>
                  </label>;
                })}
              </div>
              <p className="hint task-label-hint">{selectedCount >= maxSelectedLabels ? `已选满 ${maxSelectedLabels} 个标签；取消一个后可选择其他标签。` : `可多选，不选表示无标签；最多选择 ${maxSelectedLabels} 个标签${selectedCount > 0 ? `，当前已选 ${selectedCount} 个` : ''}。`}</p>
            </>}
  </fieldset>;
}
