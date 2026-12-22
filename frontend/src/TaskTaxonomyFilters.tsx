import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Check, ChevronDown, Search, Tags } from 'lucide-react';
import {
  emptyTaskTaxonomySelection, taxonomyOptionLabel, unclassifiedFilter,
  type TaskTaxonomyOption, type TaskTaxonomySelection,
} from './taskTaxonomy';

const maxFilterLabels = 100;

type Props = {
  categories: TaskTaxonomyOption[];
  labels: TaskTaxonomyOption[];
  selection: TaskTaxonomySelection;
  loading?: boolean;
  disabled?: boolean;
  onOpenOptions?: () => void;
  onChange: (next: TaskTaxonomySelection) => void;
};

export default function TaskTaxonomyFilters({ categories, labels, selection, loading = false, disabled = false, onOpenOptions, onChange }: Props) {
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState('');
  const [alignRight, setAlignRight] = useState(false);
  const pickerRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!open) return;
    const closeOutside = (event: PointerEvent) => {
      if (event.target instanceof Node && !pickerRef.current?.contains(event.target)) setOpen(false);
    };
    const closeOnKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      setOpen(false);
      triggerRef.current?.focus();
    };
    window.addEventListener('pointerdown', closeOutside);
    window.addEventListener('keydown', closeOnKey);
    return () => {
      window.removeEventListener('pointerdown', closeOutside);
      window.removeEventListener('keydown', closeOnKey);
    };
  }, [open]);

  const selectedLabels = selection.labelIds.flatMap(id => {
    const option = labels.find(item => item.id === id);
    return option ? [option] : [];
  });
  const labelSummary = selection.unlabeled
    ? '无标签'
    : selectedLabels.length === 1 ? taxonomyOptionLabel(selectedLabels[0])
      : selection.labelIds.length === 0 ? '全部标签'
        : selection.labelIds.length === selectedLabels.length ? `${selectedLabels.length} 个已选标签` : `已选 ${selection.labelIds.length} 个标签`;
  const normalizedSearch = search.trim().toLocaleLowerCase();
  const visibleLabels = useMemo(() => normalizedSearch
    ? labels.filter(label => taxonomyOptionLabel(label).toLocaleLowerCase().includes(normalizedSearch))
    : labels, [labels, normalizedSearch]);
  const labelFilterActive = selection.unlabeled || selection.labelIds.length > 0;
  const atLabelLimit = selection.labelIds.length >= maxFilterLabels;

  function openPicker() {
    const rect = triggerRef.current?.getBoundingClientRect();
    setAlignRight(Boolean(rect && rect.left + 336 > window.innerWidth));
    setSearch('');
    onOpenOptions?.();
    setOpen(true);
  }

  function toggleLabel(labelId: string, checked: boolean) {
    const current = selection.labelIds.filter(id => id !== labelId);
    onChange({ ...selection, unlabeled: false, labelIds: checked ? [...current, labelId] : current });
  }

  function resetLabels() {
    onChange({ ...selection, unlabeled: false, labelIds: [] });
  }

  return <>
    <label className="filter-label taxonomy-category-filter">
      <span className="visually-hidden">按分类筛选</span>
      <select aria-label="按分类筛选" value={selection.category} disabled={disabled || loading} onChange={event => onChange({ ...selection, category: event.target.value })}>
        <option value="">全部分类</option>
        <option value={unclassifiedFilter}>未分类</option>
        {categories.map(category => <option key={category.id} value={category.id}>{taxonomyOptionLabel(category)}</option>)}
      </select>
    </label>
    <div className={`taxonomy-label-picker${labelFilterActive ? ' is-active' : ''}`} ref={pickerRef}>
      <button
        ref={triggerRef}
        type="button"
        className="taxonomy-label-trigger"
        aria-label={`按标签筛选，当前：${labelSummary}`}
        aria-haspopup="dialog"
        aria-expanded={open}
        disabled={disabled || loading}
        title={labelSummary}
        onClick={() => { if (open) setOpen(false); else openPicker(); }}
      >
        <Tags size={13} aria-hidden="true" />
        <span>{labelSummary}</span>
        <ChevronDown size={13} aria-hidden="true" className="taxonomy-chevron" />
      </button>
      {open && <div className={`taxonomy-label-popover${alignRight ? ' align-right' : ''}`} role="dialog" aria-label="选择标签筛选">
        <div className="taxonomy-popover-heading">
          <span><strong>按标签筛选</strong><small>多选时，任务需同时包含所选标签</small></span>
          {labelFilterActive && <button type="button" className="link-button" onClick={resetLabels}>不限标签</button>}
        </div>
        {labels.length > 6 && <label className="taxonomy-label-search">
          <Search size={13} aria-hidden="true" />
          <span className="visually-hidden">搜索可筛选的标签</span>
          <input type="search" aria-label="搜索可筛选的标签" value={search} placeholder="搜索标签或所属项目" onChange={event => setSearch(event.target.value)} />
        </label>}
        {loading ? <p className="taxonomy-popover-empty" role="status">正在加载可筛选的项目标签…</p> : <div className="taxonomy-label-options" role="group" aria-label="可选标签筛选">
          <label className={`taxonomy-label-option is-unlabeled${selection.unlabeled ? ' is-selected' : ''}`}>
            <input type="checkbox" checked={selection.unlabeled} onChange={event => onChange({ ...selection, unlabeled: event.target.checked, labelIds: [] })} />
            <span className="taxonomy-check" aria-hidden="true"><Check size={12} strokeWidth={3} /></span>
            <span className="taxonomy-option-copy"><strong>无标签</strong><small>只显示尚未添加标签的任务</small></span>
          </label>
          {visibleLabels.map(label => {
            const checked = !selection.unlabeled && selection.labelIds.includes(label.id);
            const optionDisabled = !checked && atLabelLimit;
            return <label key={`${label.projectId ?? 'project'}:${label.id}`} className={`taxonomy-label-option${checked ? ' is-selected' : ''}${optionDisabled ? ' is-disabled' : ''}`} title={optionDisabled ? `最多选择 ${maxFilterLabels} 个标签` : undefined}>
              <input type="checkbox" checked={checked} disabled={optionDisabled} onChange={event => toggleLabel(label.id, event.target.checked)} />
              <span className="taxonomy-check" aria-hidden="true"><Check size={12} strokeWidth={3} /></span>
              <span className="taxonomy-option-copy"><strong>{label.name}</strong>{label.projectName && <small>{label.projectName}</small>}</span>
            </label>;
          })}
          {visibleLabels.length === 0 && <p className="taxonomy-popover-empty">{labels.length === 0 ? '当前没有可选的项目标签，仍可筛选无标签任务。' : '没有匹配的标签，请更换搜索词。'}</p>}
        </div>}
        {labelFilterActive && <p className="taxonomy-popover-footnote" role="status">{selection.unlabeled ? '当前只显示无标签任务。' : atLabelLimit ? `已选 ${selection.labelIds.length} 个标签，达到上限 ${maxFilterLabels} 个；取消一个后可选择其他标签。` : `已选 ${selection.labelIds.length} 个标签，只显示同时包含全部标签的任务。`}</p>}
      </div>}
    </div>
  </>;
}

export function clearTaskTaxonomySelection(): TaskTaxonomySelection {
  return { ...emptyTaskTaxonomySelection, labelIds: [] };
}
