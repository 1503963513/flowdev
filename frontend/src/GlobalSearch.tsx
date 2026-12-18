import React, { useEffect, useId, useRef, useState } from 'react';
import { Archive, FolderKanban, LoaderCircle, Search } from 'lucide-react';
import { ApiError, Project, ProjectsApi } from './api';

type Props = {
  api: ProjectsApi;
  onOpenProject: (projectId: string) => void;
  onOpenProjects: () => void;
  onSessionExpired: () => void;
};

export default function GlobalSearch({ api, onOpenProject, onOpenProjects, onSessionExpired }: Props) {
  const [query, setQuery] = useState('');
  const [open, setOpen] = useState(false);
  const [results, setResults] = useState<Project[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [activeIndex, setActiveIndex] = useState(-1);
  const rootRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const listboxId = useId();
  const cleanQuery = query.trim();

  useEffect(() => {
    const onShortcut = (event: KeyboardEvent) => {
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault();
        inputRef.current?.focus();
        inputRef.current?.select();
        setOpen(true);
      }
    };
    const onPointerDown = (event: PointerEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener('keydown', onShortcut);
    document.addEventListener('pointerdown', onPointerDown);
    return () => {
      document.removeEventListener('keydown', onShortcut);
      document.removeEventListener('pointerdown', onPointerDown);
    };
  }, []);

  useEffect(() => {
    if (!open || !cleanQuery) {
      setResults([]);
      setLoading(false);
      setError('');
      setActiveIndex(-1);
      return undefined;
    }
    let cancelled = false;
    setResults([]);
    setActiveIndex(-1);
    setLoading(true);
    setError('');
    const timer = window.setTimeout(() => {
      api.listProjects({ query: cleanQuery, page: 1, pageSize: 6 }).then(page => {
        if (cancelled) return;
        setResults(page.items);
        setActiveIndex(page.items.length > 0 ? 0 : -1);
      }).catch((failure: unknown) => {
        if (cancelled) return;
        if (failure instanceof ApiError && failure.status === 401) {
          onSessionExpired();
          setOpen(false);
          return;
        }
        setResults([]);
        setError('暂时无法搜索项目，请稍后重试。');
      }).finally(() => {
        if (!cancelled) setLoading(false);
      });
    }, 220);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [api, cleanQuery, open, onSessionExpired]);

  function chooseProject(project: Project) {
    setQuery('');
    setOpen(false);
    onOpenProject(project.id);
  }

  function handleKeyDown(event: React.KeyboardEvent<HTMLInputElement>) {
    if (event.key === 'Escape') {
      setOpen(false);
      inputRef.current?.blur();
      return;
    }
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      if (results.length > 0) setActiveIndex(index => (index + 1) % results.length);
      return;
    }
    if (event.key === 'ArrowUp') {
      event.preventDefault();
      if (results.length > 0) setActiveIndex(index => (index <= 0 ? results.length - 1 : index - 1));
      return;
    }
    if (event.key === 'Enter' && open) {
      event.preventDefault();
      if (results[activeIndex]) chooseProject(results[activeIndex]);
      else if (cleanQuery && !loading) { setQuery(''); setOpen(false); onOpenProjects(); }
    }
  }

  const expanded = open && Boolean(cleanQuery);

  return <div className="global-search" ref={rootRef}>
    <div className={`global-search-field${open ? ' is-open' : ''}`}>
      <Search size={14} strokeWidth={2} aria-hidden="true" />
      <input
        ref={inputRef}
        type="search"
        value={query}
        aria-label="搜索项目"
        role="combobox"
        aria-expanded={expanded}
        aria-controls={listboxId}
        aria-activedescendant={expanded && activeIndex >= 0 ? `${listboxId}-${activeIndex}` : undefined}
        aria-autocomplete="list"
        autoComplete="off"
        spellCheck={false}
        placeholder="搜索项目…"
        onChange={event => { const next = event.target.value; if (next.trim() !== cleanQuery) { setResults([]); setActiveIndex(-1); setLoading(Boolean(next.trim())); } setQuery(next); setOpen(true); }}
        onFocus={() => setOpen(true)}
        onKeyDown={handleKeyDown}
      />
      {loading && <LoaderCircle className="spin" size={14} aria-hidden="true" />}
      {!query && <kbd className="search-shortcut" aria-hidden="true">Ctrl K</kbd>}
    </div>
    {expanded && <div className="global-search-popover">
      <div className="global-search-heading"><span>项目</span>{!loading && !error && <small>{results.length > 0 ? `找到 ${results.length} 个匹配` : '无匹配结果'}</small>}</div>
      <div id={listboxId} role="listbox" aria-label="项目搜索结果" className="global-search-results">
        {loading && results.length === 0 && <div className="global-search-state"><LoaderCircle className="spin" size={15} aria-hidden="true" /><span>正在搜索项目…</span></div>}
        {!loading && error && <div className="global-search-state is-error" role="alert">{error}</div>}
        {!loading && !error && results.length === 0 && <div className="global-search-state">
          <span>没有找到“{cleanQuery}”相关项目。</span>
          <button type="button" onClick={() => { setQuery(''); setOpen(false); onOpenProjects(); }}>打开项目空间</button>
        </div>}
        {results.map((project, index) => <button
          id={`${listboxId}-${index}`}
          key={project.id}
          type="button"
          role="option"
          aria-selected={index === activeIndex}
          className={`global-search-result${index === activeIndex ? ' is-active' : ''}`}
          onMouseEnter={() => setActiveIndex(index)}
          onClick={() => chooseProject(project)}
        >
          <span className="global-search-result-icon" aria-hidden="true"><FolderKanban size={15} /></span>
          <span className="global-search-result-copy">
            <strong>{project.name}</strong>
            <small>{project.description || '暂无项目描述'}</small>
          </span>
          {project.archived && <span className="global-search-result-badge"><Archive size={11} aria-hidden="true" />已归档</span>}
        </button>)}
      </div>
      <div className="global-search-footer"><span><kbd>↑</kbd><kbd>↓</kbd> 选择</span><span><kbd>Enter</kbd> 打开</span><span><kbd>Esc</kbd> 关闭</span></div>
    </div>}
  </div>;
}
