import React, { useEffect, useState } from 'react';
import { getCurrentWindow } from '@tauri-apps/api/window';
import { isTauri } from '@tauri-apps/api/core';
import { Minus, X } from 'lucide-react';

export default function WindowControls() {
  const [desktop] = useState(isTauri);
  if (!desktop) return null;

  function minimize() {
    void getCurrentWindow().minimize().catch(() => undefined);
  }

  function close() {
    void getCurrentWindow().close().catch(() => undefined);
  }

  return <div className="window-controls" aria-label="窗口控制">
    <button type="button" className="window-control" aria-label="最小化窗口" title="最小化" onClick={minimize}><Minus size={15} aria-hidden="true" /></button>
    <button type="button" className="window-control window-control-close" aria-label="关闭窗口" title="关闭" onClick={close}><X size={15} aria-hidden="true" /></button>
  </div>;
}
