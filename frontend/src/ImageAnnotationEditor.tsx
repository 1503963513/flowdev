import React, { useEffect, useRef, useState } from 'react';
import './image-annotation.css';

type Point = { x: number; y: number };
type Tool = 'rect' | 'arrow' | 'pen' | 'text' | 'mosaic';
type Mark = { tool: Tool; points: Point[]; text?: string };
type Props = {
  file: File;
  onCancel: () => void;
  onSave: (file: File, includeOriginal: boolean) => void;
  allowIncludeOriginal?: boolean;
  includeOriginalDefault?: boolean;
  includeOriginalHint?: string;
};

/** Marks are rendered into the exported bitmap; no editable layer or original bytes are embedded. */
export default function ImageAnnotationEditor({
  file,
  onCancel,
  onSave,
  allowIncludeOriginal = true,
  includeOriginalDefault = true,
  includeOriginalHint,
}: Props) {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const imageRef = useRef<HTMLImageElement | null>(null);
  const startRef = useRef<Point[] | null>(null);
  const [marks, setMarks] = useState<Mark[]>([]);
  const [redo, setRedo] = useState<Mark[]>([]);
  const [tool, setTool] = useState<Tool>('rect');
  const [text, setText] = useState('');
  const [includeOriginal, setIncludeOriginal] = useState(includeOriginalDefault);
  const [error, setError] = useState('');
  const [ready, setReady] = useState(false);
  const [saving, setSaving] = useState(false);

  function drawMark(ctx: CanvasRenderingContext2D, mark: Mark) {
    const a = mark.points[0], b = mark.points[mark.points.length - 1];
    if (!a || !b) return;
    const scale = Math.max(1, ctx.canvas.width / 1000);
    ctx.strokeStyle = '#ef4444'; ctx.fillStyle = '#ef4444'; ctx.lineWidth = 4 * scale; ctx.lineCap = 'round'; ctx.lineJoin = 'round';
    if (mark.tool === 'mosaic') {
      const x = Math.max(0, Math.floor(Math.min(a.x, b.x))), y = Math.max(0, Math.floor(Math.min(a.y, b.y)));
      const w = Math.min(ctx.canvas.width - x, Math.ceil(Math.abs(b.x - a.x))), h = Math.min(ctx.canvas.height - y, Math.ceil(Math.abs(b.y - a.y)));
      if (w < 1 || h < 1) return;
      const small = document.createElement('canvas'); const block = Math.max(10, Math.round(16 * scale));
      small.width = Math.max(1, Math.ceil(w / block)); small.height = Math.max(1, Math.ceil(h / block));
      const s = small.getContext('2d'); if (!s) return;
      s.drawImage(ctx.canvas, x, y, w, h, 0, 0, small.width, small.height);
      ctx.save(); ctx.imageSmoothingEnabled = false; ctx.drawImage(small, 0, 0, small.width, small.height, x, y, w, h); ctx.restore();
    } else if (mark.tool === 'text') {
      ctx.font = `${Math.round(24 * scale)}px sans-serif`; ctx.textBaseline = 'top'; ctx.fillText(mark.text || '', a.x, a.y);
    } else if (mark.tool === 'rect') {
      ctx.strokeRect(a.x, a.y, b.x - a.x, b.y - a.y);
    } else {
      ctx.beginPath(); ctx.moveTo(a.x, a.y);
      for (const p of mark.points.slice(1)) ctx.lineTo(p.x, p.y);
      ctx.stroke();
      if (mark.tool === 'arrow') {
        const angle = Math.atan2(b.y - a.y, b.x - a.x), size = 16 * scale;
        ctx.beginPath(); ctx.moveTo(b.x, b.y); ctx.lineTo(b.x - size * Math.cos(angle - Math.PI / 6), b.y - size * Math.sin(angle - Math.PI / 6)); ctx.moveTo(b.x, b.y); ctx.lineTo(b.x - size * Math.cos(angle + Math.PI / 6), b.y - size * Math.sin(angle + Math.PI / 6)); ctx.stroke();
      }
    }
  }
  function render(all: Mark[]) {
    const canvas = canvasRef.current, image = imageRef.current; if (!canvas || !image) return;
    const ctx = canvas.getContext('2d'); if (!ctx) return;
    ctx.clearRect(0, 0, canvas.width, canvas.height); ctx.drawImage(image, 0, 0);
    all.forEach(mark => drawMark(ctx, mark));
  }
  useEffect(() => {
    let alive = true; const url = URL.createObjectURL(file); const image = new Image();
    image.onload = () => { if (!alive || !canvasRef.current) return; imageRef.current = image; canvasRef.current.width = image.naturalWidth; canvasRef.current.height = image.naturalHeight; setReady(true); render([]); };
    image.onerror = () => { if (alive) setError('图片无法读取，请取消后重新选择。'); };
    image.src = url;
    return () => { alive = false; URL.revokeObjectURL(url); imageRef.current = null; };
  }, [file]);
  useEffect(() => { if (ready) render(marks); }, [marks, ready]);
  function point(e: React.PointerEvent<HTMLCanvasElement>): Point {
    const rect = e.currentTarget.getBoundingClientRect();
    return { x: Math.max(0, Math.min(e.currentTarget.width, (e.clientX - rect.left) * e.currentTarget.width / rect.width)), y: Math.max(0, Math.min(e.currentTarget.height, (e.clientY - rect.top) * e.currentTarget.height / rect.height)) };
  }
  function down(e: React.PointerEvent<HTMLCanvasElement>) {
    if (!ready || saving) return; const p = point(e);
    if (tool === 'text') { if (!text.trim()) { setError('请输入要添加的文字。'); return; } setMarks(current => [...current, { tool, points: [p], text: text.trim() }]); setRedo([]); setError(''); return; }
    e.currentTarget.setPointerCapture(e.pointerId); startRef.current = [p];
  }
  function move(e: React.PointerEvent<HTMLCanvasElement>) {
    if (!startRef.current) return; const p = point(e);
    if (tool === 'pen') startRef.current.push(p); else startRef.current = [startRef.current[0], p];
    render([...marks, { tool, points: startRef.current }]);
  }
  function up(e: React.PointerEvent<HTMLCanvasElement>) {
    if (!startRef.current) return; const points = [...startRef.current, point(e)]; startRef.current = null;
    setMarks(current => [...current, { tool, points }]); setRedo([]);
  }
  function save() {
    const canvas = canvasRef.current; if (!canvas || !ready || saving) return; setSaving(true); setError(''); render(marks);
    try {
      canvas.toBlob(blob => { setSaving(false); if (!blob) { setError('\u5bfc\u51fa\u56fe\u7247\u5931\u8d25\uff0c\u8bf7\u91cd\u8bd5\u3002'); return; } onSave(new File([blob], `${file.name.replace(/\.[^.]+$/, '') || '\u622a\u56fe'}-\u6807\u6ce8.png`, { type: 'image/png' }), includeOriginal); }, 'image/png');
    } catch { setSaving(false); setError('\u5bfc\u51fa\u56fe\u7247\u5931\u8d25\uff0c\u8bf7\u91cd\u8bd5\u3002'); }
  }
  return <div className="annotation-backdrop" role="dialog" aria-modal="true" aria-labelledby="annotation-title"><div className="annotation-dialog">
    <div className="annotation-heading"><h3 id="annotation-title">标注图片</h3><span>标注会写入导出的图片</span></div>
    <div className="annotation-toolbar" role="toolbar" aria-label="标注工具">{([['rect','矩形'],['arrow','箭头'],['pen','画笔'],['text','文字'],['mosaic','马赛克']] as [Tool,string][]).map(([id,label]) => <button key={id} type="button" className={tool === id ? 'selected' : 'secondary'} aria-pressed={tool === id} onClick={() => setTool(id)}>{label}</button>)}<button type="button" className="secondary" disabled={!marks.length} onClick={() => { const last = marks[marks.length-1]; setMarks(marks.slice(0,-1)); setRedo([...redo,last]); }}>撤销</button><button type="button" className="secondary" disabled={!redo.length} onClick={() => { const last = redo[redo.length-1]; setRedo(redo.slice(0,-1)); setMarks([...marks,last]); }}>重做</button></div>
    {tool === 'text' && <label className="annotation-text">文字内容<input value={text} maxLength={200} onChange={event => setText(event.target.value)} placeholder="输入文字后点击图片放置" /></label>}
    <div className="annotation-stage"><canvas ref={canvasRef} aria-label="标注画布" onPointerDown={down} onPointerMove={move} onPointerUp={up} onPointerCancel={() => { startRef.current = null; render(marks); }} /></div>
    {error && <p className="error" role="alert">{error}</p>}
    <div className="annotation-footer">{allowIncludeOriginal ? <label><input type="checkbox" checked={includeOriginal} onChange={e => setIncludeOriginal(e.target.checked)} /> 同时上传原图</label> : <span className="annotation-original-hint">{includeOriginalHint || '原图仍会保留并对有权成员可见。'}</span>}<div><button type="button" className="secondary" disabled={saving} onClick={onCancel}>取消</button><button type="button" disabled={!ready || saving} onClick={save}>{saving ? '正在导出…' : '使用标注图'}</button></div></div>
  </div></div>;
}
