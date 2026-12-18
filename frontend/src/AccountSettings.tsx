import React, { useEffect, useState } from 'react';
import { ApiError, apiRequest, Session, User, userRole } from './api';

type Props = {
  base: string;
  session: Session;
  onUserUpdated: (user: User) => void;
  onPasswordChanged: (session: Session) => Promise<string>;
  onSessionExpired: () => void;
};

export default function AccountSettings({ base, session, onUserUpdated, onPasswordChanged, onSessionExpired }: Props) {
  const [displayName, setDisplayName] = useState(session.user.display_name);
  const [profileBusy, setProfileBusy] = useState(false);
  const [profileError, setProfileError] = useState('');
  const [profileNotice, setProfileNotice] = useState('');
  const [oldPassword, setOldPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [passwordBusy, setPasswordBusy] = useState(false);
  const [passwordError, setPasswordError] = useState('');
  const [passwordNotice, setPasswordNotice] = useState('');

  useEffect(() => { setDisplayName(session.user.display_name); }, [session.user.id, session.user.display_name]);

  async function saveProfile(event: React.FormEvent) {
    event.preventDefault();
    setProfileError('');
    setProfileNotice('');
    const next = displayName.trim();
    if (!next || [...next].length > 100) {
      setProfileError('显示名称不能为空，且不能超过 100 个字符。');
      return;
    }
    if (!session.token) return;
    setProfileBusy(true);
    try {
      const result = await apiRequest<Partial<Session> & Partial<User>>(base, 'auth/profile', {
        body: { display_name: next }, token: session.token,
      });
      const returnedUser = result.user && typeof result.user === 'object' ? result.user : result;
      onUserUpdated({ ...session.user, ...returnedUser, display_name: typeof returnedUser.display_name === 'string' ? returnedUser.display_name : next });
      setProfileNotice('显示名称已更新。');
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) { onSessionExpired(); return; }
      setProfileError(error instanceof Error ? error.message : '保存显示名称失败。');
    } finally { setProfileBusy(false); }
  }

  async function savePassword(event: React.FormEvent) {
    event.preventDefault();
    setPasswordError('');
    setPasswordNotice('');
    if ([...newPassword].length < 12) { setPasswordError('新密码至少需要 12 个字符。'); return; }
    if (newPassword !== confirmPassword) { setPasswordError('两次输入的新密码不一致。'); return; }
    if (!session.token) return;
    setPasswordBusy(true);
    try {
      const result = await apiRequest<Session>(base, 'auth/change-password', {
        body: { old_password: oldPassword, new_password: newPassword }, token: session.token,
      });
      const updated: Session = {
        ...session,
        ...result,
        token: result.token ?? session.token,
        must_change_password: false,
        user: { ...session.user, ...(result.user ?? {}) },
      };
      const notice = await onPasswordChanged(updated);
      setOldPassword(''); setNewPassword(''); setConfirmPassword('');
      setPasswordNotice(notice);
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) {
        try {
          await apiRequest<User>(base, 'auth/me', { token: session.token });
          setPasswordError('当前密码不正确，请核对后重试。');
        } catch (checkError) {
          if (checkError instanceof ApiError && checkError.status === 401) { onSessionExpired(); return; }
          setPasswordError('当前密码可能不正确，且暂时无法确认登录状态，请连接服务器后重试。');
        }
      } else {
        setPasswordError(error instanceof Error ? error.message : '修改密码失败。');
      }
    } finally { setPasswordBusy(false); }
  }

  return <div className="settings-grid">
    <section className="panel">
      <div className="panel-heading"><div><p className="eyebrow">个人资料</p><h3>账号信息</h3></div></div>
      <dl className="account-meta"><div><dt>登录名</dt><dd>{session.user.username}</dd></div><div><dt>账号角色</dt><dd>{userRole(session.user) === 'system_admin' ? '系统管理员' : '成员'}</dd></div></dl>
      <form className="compact-form" onSubmit={saveProfile}>
        <label>显示名称<input required value={displayName} maxLength={100} onChange={event => setDisplayName(event.target.value)} /></label>
        <p className="hint">显示名称用于项目和任务中的协作，修改后对团队可见。</p>
        {profileNotice && <p className="notice" role="status">{profileNotice}</p>}
        {profileError && <p className="error" role="alert">{profileError}</p>}
        <div className="form-actions"><button disabled={profileBusy}>{profileBusy ? '正在保存…' : '保存显示名称'}</button></div>
      </form>
    </section>

    <section className="panel">
      <div className="panel-heading"><div><p className="eyebrow">登录安全</p><h3>修改密码</h3></div></div>
      <p className="hint">先验证当前密码。修改成功后，其他设备上的登录会失效，当前设备保持登录。</p>
      <form className="compact-form" onSubmit={savePassword}>
        <label>当前密码<input required type="password" autoComplete="current-password" value={oldPassword} onChange={event => setOldPassword(event.target.value)} /></label>
        <label>新密码<input required type="password" autoComplete="new-password" value={newPassword} onChange={event => setNewPassword(event.target.value)} /></label>
        <label>确认新密码<input required type="password" autoComplete="new-password" value={confirmPassword} onChange={event => setConfirmPassword(event.target.value)} /></label>
        <p className="hint">至少 12 个字符，可使用密码短语。</p>
        {passwordNotice && <p className="notice" role="status">{passwordNotice}</p>}
        {passwordError && <p className="error" role="alert">{passwordError}</p>}
        <div className="form-actions"><button disabled={passwordBusy}>{passwordBusy ? '正在修改…' : '确认修改密码'}</button></div>
      </form>
    </section>
  </div>;
}


