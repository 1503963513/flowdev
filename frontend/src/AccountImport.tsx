import React, { useState } from 'react';
import { invoke, isTauri } from '@tauri-apps/api/core';
import { AccountsApi, ApiError, OneTimePassword, ValidationField } from './api';

type Props = { api: AccountsApi; onImported: () => void; onSessionExpired: () => void; onAccessDenied: () => void };

function csvCell(value: string): string {
  // Spreadsheet programs interpret leading formula characters even inside CSV quotes.
  const safe = /^[\s\u0000-\u001f]*[=+\-@]/.test(value) ? `'${value}` : value;
  return `"${safe.replace(/"/g, '""')}"`;
}

export function credentialCSV(credentials: OneTimePassword[]): string {
  if (credentials.some(item => /^[\s\u0000-\u001f]*[=+\-@]/.test(item.username) || /^[\s\u0000-\u001f]*[=+\-@]/.test(item.temporary_password))) {
    throw new Error('服务器返回了无法安全导出的登录名或密码，请升级服务端后逐个重置密码。');
  }
  return '\ufeff' + ['username,display_name,temporary_password', ...credentials.map(item =>
    [item.username, item.display_name, item.temporary_password].map(csvCell).join(','))].join('\r\n') + '\r\n';
}

async function saveCredentials(credentials: OneTimePassword[]): Promise<void> {
  const content = credentialCSV(credentials);
  if (isTauri()) {
    await invoke('save_account_credentials', { content });
    return;
  }
  const url = URL.createObjectURL(new Blob([content], { type: 'text/csv;charset=utf-8' }));
  const link = document.createElement('a');
  link.href = url; link.download = 'flowdev-credentials.csv';
  document.body.appendChild(link); link.click(); link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export default function AccountImport({ api, onImported, onSessionExpired, onAccessDenied }: Props) {
  const [visible, setVisible] = useState(false);
  const [file, setFile] = useState<File | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [fields, setFields] = useState<ValidationField[]>([]);
  const [credentials, setCredentials] = useState<OneTimePassword[] | null>(null);
  const [saved, setSaved] = useState(false);

  async function submit(event: React.FormEvent) {
    event.preventDefault(); setError(''); setFields([]);
    if (!file) { setError('请选择 CSV 文件。'); return; }
    if (file.size > 1024 * 1024) { setError('CSV 文件不能超过 1 MB。'); return; }
    setBusy(true);
    try {
      const result = await api.importUsers(await file.text());
      setCredentials(result); setSaved(false); setFile(null); setVisible(false); onImported();
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) onSessionExpired();
      else if (failure instanceof ApiError && failure.status === 403) onAccessDenied();
      else if (failure instanceof ApiError && failure.fields.length) setFields(failure.fields);
      else if (failure instanceof ApiError && failure.status === undefined) setError('未能确认导入结果。请刷新账号列表核对；如果账号已创建，请逐个重置密码。');
      else setError(failure instanceof Error ? failure.message : '导入失败，请重试。');
    } finally { setBusy(false); }
  }

  async function download() {
    if (!credentials) return;
    setError(''); setBusy(true);
    try { await saveCredentials(credentials); setSaved(true); }
    catch (failure) { setError(failure instanceof Error && failure.message.startsWith('服务器返回') ? failure.message : '保存失败，请检查下载目录后重试。'); }
    finally { setBusy(false); }
  }

  return <>
    <button type="button" className="secondary" disabled={busy || !!credentials} onClick={() => { setVisible(!visible); setError(''); setFields([]); }}>{visible ? '收起导入' : '批量导入账号'}</button>
    {visible && <section className="panel create-panel" aria-label="批量导入账号">
      <h4>批量导入账号</h4>
      <p className="hint">选择 UTF-8 编码的 CSV 文件，表头为 username,display_name。登录名不能以 =、+、- 或 @ 开头。系统会先校验全部账号；有错误时不会创建任何账号。</p>
      <form onSubmit={submit}><label>CSV 文件<input type="file" accept=".csv,text/csv" onChange={event => { setFile(event.target.files?.[0] ?? null); setError(''); setFields([]); }} /></label> <button disabled={busy}>{busy ? '正在导入…' : '导入账号'}</button></form>
      {error && <p className="error" role="alert">{error}</p>}
      {fields.length > 0 && <div className="error" role="alert"><p>请修正以下问题后重新导入：</p><ul>{fields.map((field, i) => <li key={i}>{field.line ? `第 ${field.line} 行：` : ''}{field.message}</li>)}</ul></div>}
    </section>}
    {credentials && <section className="one-time-panel" aria-label="批量临时密码">
      <div><h4>已创建 {credentials.length} 个账号</h4><p className="hint">临时密码仅在此处提供，请立即下载并妥善保管。离开账号管理页或关闭客户端后无法再次查看；如遗失，请逐个重置密码。</p>{saved && <p role="status">凭据文件已保存，请安全分发并及时删除本地文件。</p>}{error && <p className="error" role="alert">{error}</p>}</div>
      <div className="one-time-actions"><button type="button" disabled={busy} onClick={() => void download()}>下载临时密码 CSV</button><button type="button" className="secondary" disabled={busy || (!saved && !error.startsWith('服务器返回'))} onClick={() => { setCredentials(null); setSaved(false); setError(''); }}>{!saved && error.startsWith('服务器返回') ? '关闭并稍后重置密码' : '完成并关闭'}</button></div>
    </section>}
  </>;
}
