// @vitest-environment jsdom
import React from 'react';
import { afterEach, it, expect, vi } from 'vitest';
import { cleanup, render, screen, fireEvent, waitFor } from '@testing-library/react';
import { TaskImageEditor } from './TaskImages';
import type { TasksApi } from './api';
vi.mock('./ImageAnnotationEditor', () => ({ default: ({onSave, onCancel, allowIncludeOriginal, includeOriginalHint}: {onSave: (f: File, keep: boolean) => void; onCancel: () => void; allowIncludeOriginal?: boolean; includeOriginalHint?: string}) => <div><span>{allowIncludeOriginal === false ? includeOriginalHint : 'original-toggle'}</span><button onClick={() => onSave(new File(['flat'], 'marked.png', {type:'image/png'}), false)}>only</button><button onClick={() => onSave(new File(['flat'], 'marked.png', {type:'image/png'}), true)}>both</button><button onClick={onCancel}>cancel</button></div> }));
afterEach(() => cleanup());
it('keeps the original local when only the annotated image is selected', async () => {
  const upload = vi.fn(async (_project: string, f: File) => ({id:'1', original_name:f.name, size:f.size}));
  const api = {getImagePolicy: async () => ({max_bytes:1000,max_per_upload:10,max_per_task:10,max_per_comment:10,allowed_types:['image/png']}), uploadTaskImage:upload, deleteTaskImage:vi.fn(), getTaskImageBlob:vi.fn(async () => new Blob(['image']))} as unknown as TasksApi;
  const {container} = render(<TaskImageEditor api={api} projectId="1" onSessionExpired={() => {}} />);
  const file = new File(['secret'], 'original.png', {type:'image/png'});
  fireEvent.change(container.querySelector('input[type=file]')!, {target:{files:[file]}});
  expect(upload).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', {name:'\u6807\u6ce8'}));
  fireEvent.click(screen.getByText('cancel'));
  expect(upload).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', {name:'\u6807\u6ce8'}));
  fireEvent.click(screen.getByText('only'));
  await waitFor(() => expect(upload).toHaveBeenCalledTimes(1));
  expect(upload.mock.calls[0][1].name).toBe('marked.png');
  await screen.findByText(/\u5df2\u4e0a\u4f20/);
  await waitFor(() => expect(api.getTaskImageBlob).toHaveBeenCalled());
});

it('uploads both variants independently and retries only the failed image', async () => {
  const upload = vi.fn(async (_project: string, f: File) => {
    if (f.name === 'marked.png' && upload.mock.calls.filter(call => call[1].name === 'marked.png').length === 1) throw new Error('failed');
    return { id: f.name, original_name: f.name, size:f.size };
  });
  const api = {getImagePolicy: async () => ({max_bytes:1000,max_per_upload:10,max_per_task:10,max_per_comment:10,allowed_types:['image/png']}), uploadTaskImage:upload, deleteTaskImage:vi.fn(), getTaskImageBlob:vi.fn(async () => new Blob(['image']))} as unknown as TasksApi;
  const {container, unmount} = render(<TaskImageEditor api={api} projectId="1" onSessionExpired={() => {}} />);
  fireEvent.change(container.querySelector('input[type=file]')!, {target:{files:[new File(['original'], 'original.png', {type:'image/png'})]}});
  fireEvent.click(screen.getByRole('button', {name:'\u6807\u6ce8'}));
  fireEvent.click(screen.getByText('both'));
  await screen.findByRole('button', {name:'\u91cd\u8bd5\u4e0a\u4f20\uff1amarked.png'});
  expect(upload).toHaveBeenCalledTimes(2);
  fireEvent.click(screen.getByRole('button', {name:'\u91cd\u8bd5\u4e0a\u4f20\uff1amarked.png'}));
  await waitFor(() => expect(upload).toHaveBeenCalledTimes(3));
  await waitFor(() => expect(container.querySelectorAll('.image-status-uploaded').length).toBe(2));
  expect(upload.mock.calls.filter(call => call[1].name === 'original.png')).toHaveLength(1);
  unmount();
});

it('opens a saved task image, keeps the original, and uploads an annotated copy', async () => {
  const existing = { id: 'existing', project_id: '1', task_id: 'task-1', original_name: 'original.png', size: 12 };
  const upload = vi.fn(async (_project: string, f: File) => ({ id: 'marked', project_id: '1', task_id: null, original_name: f.name, size: f.size }));
  const getBlob = vi.fn(async () => new Blob(['image'], { type: 'image/png' }));
  const api = { getImagePolicy: async () => ({ max_bytes:1000,max_per_upload:10,max_per_task:10,max_per_comment:10,allowed_types:['image/png']}), uploadTaskImage:upload, deleteTaskImage:vi.fn(), getTaskImageBlob:getBlob } as unknown as TasksApi;
  const { container } = render(<TaskImageEditor api={api} projectId="1" initialImages={[existing as any]} onSessionExpired={() => {}} />);
  fireEvent.click(screen.getByRole('button', { name: '标注' }));
  await waitFor(() => expect(getBlob).toHaveBeenCalledWith('existing'));
  expect(screen.getByText('原图仍会保留并对有权成员可见；本次仅新增标注副本。')).toBeTruthy();
  fireEvent.click(screen.getByText('only'));
  await waitFor(() => expect(upload).toHaveBeenCalledTimes(1));
  expect(upload.mock.calls[0][1].name).toBe('marked.png');
  expect(container.querySelectorAll('.image-draft-card')).toHaveLength(2);
  expect(screen.getByText(/original\.png/)).toBeTruthy();
  expect(screen.getAllByText(/marked\.png/).length).toBeGreaterThan(0);
});

it('retries only a failed annotated copy for a saved image', async () => {
  const existing = { id: 'existing', project_id: '1', task_id: 'task-1', original_name: 'original.png', size: 12 };
  const upload = vi.fn()
    .mockRejectedValueOnce(new Error('failed'))
    .mockResolvedValueOnce({ id: 'marked', project_id: '1', task_id: null, original_name: 'marked.png', size: 5 });
  const api = { getImagePolicy: async () => ({ max_bytes:1000,max_per_upload:10,max_per_task:10,max_per_comment:10,allowed_types:['image/png']}), uploadTaskImage:upload, deleteTaskImage:vi.fn(), getTaskImageBlob:vi.fn(async () => new Blob(['image'], { type: 'image/png' })) } as unknown as TasksApi;
  render(<TaskImageEditor api={api} projectId="1" initialImages={[existing as any]} onSessionExpired={() => {}} />);
  fireEvent.click(screen.getByRole('button', { name: '标注' }));
  await screen.findByText('原图仍会保留并对有权成员可见；本次仅新增标注副本。');
  fireEvent.click(screen.getByText('only'));
  await screen.findByRole('button', { name: '重试上传：marked.png' });
  expect(upload).toHaveBeenCalledTimes(1);
  fireEvent.click(screen.getByRole('button', { name: '重试上传：marked.png' }));
  await waitFor(() => expect(upload).toHaveBeenCalledTimes(2));
  expect(upload.mock.calls.every(call => call[1].name === 'marked.png')).toBe(true);
});

it('blocks an annotated copy when the saved image already fills the task limit', async () => {
  const existing = { id: 'existing', project_id: '1', task_id: 'task-1', original_name: 'original.png', size: 12 };
  const upload = vi.fn();
  const api = { getImagePolicy: async () => ({ max_bytes:1000,max_per_upload:10,max_per_task:1,max_per_comment:10,allowed_types:['image/png']}), uploadTaskImage:upload, deleteTaskImage:vi.fn(), getTaskImageBlob:vi.fn(async () => new Blob(['image'], { type: 'image/png' })) } as unknown as TasksApi;
  const { container } = render(<TaskImageEditor api={api} projectId="1" initialImages={[existing as any]} onSessionExpired={() => {}} />);
  fireEvent.click(screen.getByRole('button', { name: '标注' }));
  await screen.findByText('only');
  fireEvent.click(screen.getByText('only'));
  expect((await screen.findByRole('alert')).textContent).toContain('图片数量已达上限');
  expect(upload).not.toHaveBeenCalled();
  expect(container.querySelectorAll('.image-draft-card')).toHaveLength(1);
});

it('shows a retryable read error when a saved image cannot be loaded for annotation', async () => {
  const existing = { id: 'existing', project_id: '1', task_id: 'task-1', original_name: 'original.png', size: 12 };
  const api = { getImagePolicy: async () => ({ max_bytes:1000,max_per_upload:10,max_per_task:10,max_per_comment:10,allowed_types:['image/png']}), uploadTaskImage:vi.fn(), deleteTaskImage:vi.fn(), getTaskImageBlob:vi.fn(async () => { throw new Error('read failed'); }) } as unknown as TasksApi;
  render(<TaskImageEditor api={api} projectId="1" initialImages={[existing as any]} onSessionExpired={() => {}} />);
  fireEvent.click(screen.getByRole('button', { name: '标注' }));
  expect((await screen.findByRole('alert')).textContent).toContain('read failed');
  expect(screen.queryByText('原图仍会保留并对有权成员可见；本次仅新增标注副本。')).toBeNull();
});

it('quick screenshot keeps only marked pixels and reuses successful uploads on task retry', async () => {
  const { default: QuickScreenshotTask } = await import('./QuickScreenshotTask');
  const project = {id:'1', name:'Test', archived:false};
  const projectsApi = {listProjects: vi.fn(async () => ({items:[project]}))} as any;
  const upload = vi.fn(async (_project: string, f: File) => ({id:f.name, original_name:f.name, size:f.size}));
  const createTask = vi.fn().mockRejectedValueOnce(new Error('failed')).mockResolvedValueOnce({id:'task'});
  const tasksApi = {getImagePolicy: async () => ({max_bytes:1000,max_per_upload:10,max_per_task:10,max_per_comment:10,allowed_types:['image/png']}), listTaskLabels:async () => [], uploadTaskImage:upload, createTask, deleteTaskImage:vi.fn()} as unknown as TasksApi;
  const created = vi.fn();
  const {unmount} = render(<QuickScreenshotTask projectsApi={projectsApi} tasksApi={tasksApi} file={new File(['original'],'original.png',{type:'image/png'})} onClose={() => {}} onCreated={created} onSessionExpired={() => {}} />);
  await screen.findByRole('button',{name:'\u6807\u6ce8\u622a\u56fe'});
  fireEvent.click(screen.getByRole('button',{name:'\u6807\u6ce8\u622a\u56fe'}));
  fireEvent.click(screen.getByText('only'));
  expect(upload).not.toHaveBeenCalled();
  fireEvent.change(screen.getByLabelText('\u4efb\u52a1\u6807\u9898'),{target:{value:'test'}});
  await waitFor(() => expect((screen.getByRole('button',{name:'\u521b\u5efa\u4efb\u52a1'}) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole('button',{name:'\u521b\u5efa\u4efb\u52a1'}));
  await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
  await screen.findByRole('alert');
  expect(upload.mock.calls.map(call=>call[1].name)).toEqual(['marked.png']);
  fireEvent.click(screen.getByRole('button',{name:'\u521b\u5efa\u4efb\u52a1'}));
  await waitFor(() => expect(created).toHaveBeenCalledTimes(1));
  expect(upload).toHaveBeenCalledTimes(1);
  unmount();
});
