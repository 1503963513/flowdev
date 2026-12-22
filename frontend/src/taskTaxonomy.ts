import type { TaskListParams } from './api';

export const unclassifiedFilter = '__uncategorized__';

export type TaskTaxonomySelection = {
  category: string;
  labelIds: string[];
  unlabeled: boolean;
};

export type TaskTaxonomyOption = {
  id: string;
  name: string;
  projectId?: string;
  projectName?: string;
};

export const emptyTaskTaxonomySelection: TaskTaxonomySelection = { category: '', labelIds: [], unlabeled: false };

export function hasTaskTaxonomyFilter(selection: TaskTaxonomySelection): boolean {
  return selection.category !== '' || selection.unlabeled || selection.labelIds.length > 0;
}

export function taskTaxonomyQuery(selection: TaskTaxonomySelection): Pick<TaskListParams, 'category_id' | 'uncategorized' | 'label_ids' | 'unlabeled'> {
  const params: Pick<TaskListParams, 'category_id' | 'uncategorized' | 'label_ids' | 'unlabeled'> = {};
  if (selection.category === unclassifiedFilter) params.uncategorized = true;
  else if (selection.category) params.category_id = selection.category;
  if (selection.unlabeled) params.unlabeled = true;
  else {
    const labelIds = [...new Set(selection.labelIds.filter(Boolean))];
    if (labelIds.length > 0) params.label_ids = labelIds;
  }
  return params;
}

export function taxonomyOptionLabel(option: TaskTaxonomyOption): string {
  return option.projectName ? `${option.projectName} / ${option.name}` : option.name;
}

export function mergeTaxonomyOptions(primary: TaskTaxonomyOption[], discovered: TaskTaxonomyOption[]): TaskTaxonomyOption[] {
  const seen = new Set<string>();
  const merged: TaskTaxonomyOption[] = [];
  for (const option of [...primary, ...discovered]) {
    if (!option.id || seen.has(option.id)) continue;
    seen.add(option.id);
    merged.push(option);
  }
  return merged;
}
