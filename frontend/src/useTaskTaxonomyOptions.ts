import { useCallback, useEffect, useState } from 'react';
import { ProjectsApi, Task, TasksApi } from './api';
import { failureStatus, taskErrorText } from './taskPresentation';
import type { TaskTaxonomyOption } from './taskTaxonomy';

export type TaskTaxonomyOptionsState = {
  categories: TaskTaxonomyOption[];
  labels: TaskTaxonomyOption[];
  loading: boolean;
  error: string;
  retry: () => void;
};

type ProjectOptionResult = { kind: 'categories' | 'labels'; items: { id: string; name: string }[]; error?: never } | { kind: 'categories' | 'labels'; error: unknown; items?: never };

function optionRequests(api: TasksApi, projectId: string, projectName?: string, includeLabels = true): Promise<ProjectOptionResult>[] {
  const requests: Promise<ProjectOptionResult>[] = [];
  if (api.listTaskCategories) {
    requests.push(api.listTaskCategories(projectId).then(items => ({
      kind: 'categories' as const,
      items: items.map(item => ({ id: item.id, name: item.name, ...(projectName ? { projectId, projectName } : {}) })),
    })).catch(error => ({ kind: 'categories' as const, error })));
  }
  if (includeLabels && api.listTaskLabels) {
    requests.push(api.listTaskLabels(projectId).then(items => ({
      kind: 'labels' as const,
      items: items.map(item => ({ id: item.id, name: item.name, ...(projectName ? { projectId, projectName } : {}) })),
    })).catch(error => ({ kind: 'labels' as const, error })));
  }
  return requests;
}

function failureMessage(failures: unknown[], fallback: string): string {
  const first = failures[0];
  return `${taskErrorText(first, fallback)}${failures.length > 1 ? `（另有 ${failures.length - 1} 项未加载）` : ''}`;
}

export function useProjectTaskTaxonomyOptions(api: TasksApi, projectId: string, refreshKey: number, onSessionExpired: () => void, loadLabels = false): TaskTaxonomyOptionsState {
  const [categories, setCategories] = useState<TaskTaxonomyOption[]>([]);
  const [labels, setLabels] = useState<TaskTaxonomyOption[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [retryKey, setRetryKey] = useState(0);
  const retry = useCallback(() => setRetryKey(value => value + 1), []);

  useEffect(() => {
    let active = true;
    setLoading(true);
    setError('');
    const requests = optionRequests(api, projectId, undefined, loadLabels);
    if (requests.length === 0) {
      setCategories([]); setLabels([]); setLoading(false);
      return;
    }
    Promise.all(requests).then(results => {
      if (!active) return;
      const failures = results.flatMap(result => result.error === undefined ? [] : [result.error]);
      if (failures.some(issue => failureStatus(issue) === 401)) { onSessionExpired(); return; }
      setCategories(results.flatMap(result => result.kind === 'categories' && result.items ? result.items : []));
      if (loadLabels) setLabels(results.flatMap(result => result.kind === 'labels' && result.items ? result.items : []));
      setError(failures.length > 0 ? failureMessage(failures, '分类或标签选项加载失败。') : '');
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [api, projectId, refreshKey, retryKey, onSessionExpired, loadLabels]);

  return { categories, labels, loading, error, retry };
}

export function useMyTaskTaxonomyOptions(api: TasksApi, projectsApi: ProjectsApi | undefined, refreshKey: number, onSessionExpired: () => void, loadLabels = false): TaskTaxonomyOptionsState {
  const [categories, setCategories] = useState<TaskTaxonomyOption[]>([]);
  const [labels, setLabels] = useState<TaskTaxonomyOption[]>([]);
  const [loading, setLoading] = useState(Boolean(api.listTaskFilterOptions || projectsApi));
  const [error, setError] = useState('');
  const [retryKey, setRetryKey] = useState(0);
  const retry = useCallback(() => setRetryKey(value => value + 1), []);

  useEffect(() => {
    if (!api.listTaskFilterOptions && !projectsApi) { setLoading(false); return; }
    let active = true;
    setLoading(true);
    setError('');
    async function load() {
      if (api.listTaskFilterOptions) {
        try {
          const result = await api.listTaskFilterOptions();
          if (!active) return;
          const convert = (items: typeof result.categories) => items.map(item => ({ id: item.id, name: item.name, projectId: item.project_id, projectName: item.project_name }));
          setCategories(convert(result.categories));
          setLabels(convert(result.labels));
        } catch (failure) {
          if (!active) return;
          if (failureStatus(failure) === 401) { onSessionExpired(); return; }
          setError(taskErrorText(failure, '分类或标签选项加载失败。'));
        }
        return;
      }
      const projects = new Map<string, string>();
      let listFailure: unknown = null;
      try {
        for (let page = 1; page <= 50; page += 1) {
          const result = await projectsApi!.listProjects({ page, pageSize: 100 });
          let added = 0;
          for (const project of result.items) {
            if (!project.id || projects.has(project.id)) continue;
            projects.set(project.id, project.name);
            added += 1;
          }
          if (added === 0 || result.items.length === 0 || projects.size >= result.total) break;
        }
      } catch (failure) { listFailure = failure; }
      if (!active) return;
      if (listFailure && failureStatus(listFailure) === 401) { onSessionExpired(); return; }
      const failures: unknown[] = listFailure ? [listFailure] : [];
      const projectEntries = [...projects.entries()];
      const batches = await Promise.all(projectEntries.map(async ([projectId, projectName]) => Promise.all(optionRequests(api, projectId, projectName, loadLabels))));
      if (!active) return;
      if (batches.some(batch => batch.some(result => result.error !== undefined && failureStatus(result.error) === 401))) { onSessionExpired(); return; }
      const nextCategories: TaskTaxonomyOption[] = [];
      const nextLabels: TaskTaxonomyOption[] = [];
      for (const batch of batches) {
        for (const result of batch) {
          if (result.error !== undefined) { failures.push(result.error); continue; }
          if (result.kind === 'categories') nextCategories.push(...(result.items ?? []));
          else nextLabels.push(...(result.items ?? []));
        }
      }
      setCategories(nextCategories);
      if (loadLabels) setLabels(nextLabels);
      setError(failures.length > 0 ? failureMessage(failures, '部分项目的分类或标签选项加载失败。') : '');
    }
    void load().finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [api, projectsApi, refreshKey, retryKey, onSessionExpired, loadLabels]);

  return { categories, labels, loading, error, retry };
}

export function discoveredTaxonomyOptions(tasks: Task[]): { categories: TaskTaxonomyOption[]; labels: TaskTaxonomyOption[] } {
  const categories: TaskTaxonomyOption[] = [];
  const labels: TaskTaxonomyOption[] = [];
  const categoryIds = new Set<string>();
  const labelIds = new Set<string>();
  for (const task of tasks) {
    if (task.category && !categoryIds.has(task.category.id)) {
      categoryIds.add(task.category.id);
      categories.push({ ...task.category, projectId: task.project_id, projectName: task.project_name });
    }
    for (const label of task.labels ?? []) {
      if (labelIds.has(label.id)) continue;
      labelIds.add(label.id);
      labels.push({ ...label, projectId: task.project_id, projectName: task.project_name });
    }
  }
  return { categories, labels };
}
