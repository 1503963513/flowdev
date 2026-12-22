import React, { useCallback, useEffect, useState } from 'react';
import { TaskCategory, TasksApi } from './api';
import { failureStatus, taskErrorText } from './taskPresentation';

type Props = {
  api: TasksApi;
  projectId: string;
  value: string;
  initialCategory?: TaskCategory | null;
  disabled?: boolean;
  onChange: (next: string) => void;
  onSessionExpired: () => void;
};

export default function TaskCategoryField({ api, projectId, value, initialCategory, disabled = false, onChange, onSessionExpired }: Props) {
  const [categories, setCategories] = useState<TaskCategory[]>([]);
  const [loading, setLoading] = useState(Boolean(api.listTaskCategories));
  const [error, setError] = useState('');
  const [retry, setRetry] = useState(0);
  const loadCategories = api.listTaskCategories;

  const load = useCallback(() => setRetry(count => count + 1), []);

  useEffect(() => {
    if (!loadCategories) { setLoading(false); return; }
    let active = true;
    setLoading(true);
    setError('');
    loadCategories(projectId).then(items => {
      if (active) setCategories(items);
    }).catch(failure => {
      if (!active) return;
      if (failureStatus(failure) === 401) { onSessionExpired(); return; }
      setError(taskErrorText(failure, '暂时无法加载项目分类。'));
    }).finally(() => {
      if (active) setLoading(false);
    });
    return () => { active = false; };
  }, [loadCategories, projectId, retry, onSessionExpired]);

  const selectedMissing = Boolean(value) && !categories.some(category => category.id === value);
  const fallbackName = initialCategory?.id === value ? initialCategory.name : '当前分类';

  return <div className="task-category-field">
    <label>分类（可选）<select aria-label="分类（可选）" value={value} disabled={disabled || loading} onChange={event => onChange(event.target.value)}>
      <option value="">{loading ? '正在加载分类…' : '未分类'}</option>
      {selectedMissing && <option value={value}>{fallbackName}</option>}
      {!loading && categories.map(category => <option key={category.id} value={category.id}>{category.name}</option>)}
    </select></label>
    {!loadCategories && <p className="hint task-category-hint">当前服务暂不支持分类选择，任务将保持未分类。</p>}
    {error && <div className="hint task-category-hint task-category-error"><span>分类加载失败：{error} 你仍可保存未分类任务。</span><button type="button" className="link-button" disabled={disabled} onClick={load}>重试</button></div>}
  </div>;
}
