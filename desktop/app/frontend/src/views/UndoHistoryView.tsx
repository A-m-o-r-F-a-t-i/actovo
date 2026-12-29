import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Folder, History, RefreshCw, RotateCcw } from 'lucide-react';
import { desktopApi } from '../api/client';
import type { FileSnapshotEntry } from '../types/actovo';

/**
 * 目录分组的文件撤销抽屉与 Diff 审阅视图：
 * 对接本机管理端口 /api/v1/undo/entries、/diff、/rollback，保留最近 50 条文件变更记录。
 */
export function UndoHistoryView() {
  const [entries, setEntries] = useState<FileSnapshotEntry[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [diffText, setDiffText] = useState<string>('');
  const [loading, setLoading] = useState(false);
  const [statusMsg, setStatusMsg] = useState<string>('');
  const [rollingBack, setRollingBack] = useState(false);
  const latestList = useRef(0);
  const pendingLists = useRef(0);

  const loadEntries = useCallback(async (showLoading = true) => {
    if (!showLoading && pendingLists.current > 0) return;
    const requestId = ++latestList.current;
    pendingLists.current++;
    if (showLoading) setLoading(true);
    try {
      const res = await desktopApi.coreRequest('GET', '/api/v1/undo/entries?limit=50');
      if (res.ok && requestId === latestList.current) {
        const data = JSON.parse(res.body) as { entries?: FileSnapshotEntry[] };
        const list = data.entries ?? [];
        setEntries(list);
        setSelectedId((current) => list.some((entry) => entry.id === current) ? current : list[0]?.id ?? null);
      } else if (!res.ok && showLoading) {
        setStatusMsg(res.error || '无法读取撤销历史。');
      }
    } catch (error) {
      if (showLoading) setStatusMsg(String(error));
    } finally {
      pendingLists.current--;
      if (showLoading) setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadEntries();
    const timer = window.setInterval(() => void loadEntries(false), 2000);
    return () => {
      ++latestList.current;
      window.clearInterval(timer);
    };
  }, [loadEntries]);

  const selected = entries.find((e) => e.id === selectedId) ?? null;
  const restoredCount = selected?.files.filter((file) => file.restored).length ?? 0;
  useEffect(() => {
    setDiffText('');
    if (!selectedId) return;
    let active = true;
    void desktopApi.coreRequest('GET', `/api/v1/undo/entries/${encodeURIComponent(selectedId)}/diff`).then((res) => {
      if (active && res.ok) {
        try {
          const data = JSON.parse(res.body) as { diff?: string };
          setDiffText(data.diff ?? '');
        } catch {
          setDiffText('');
        }
      }
    }).catch((error) => {
      if (active) setStatusMsg(String(error));
    });
    return () => { active = false; };
  }, [selectedId, restoredCount]);

  const grouped = useMemo(() => {
    const map = new Map<string, FileSnapshotEntry[]>();
    for (const entry of entries) {
      const key = entry.workspace_root || '默认工作区';
      const list = map.get(key) ?? [];
      list.push(entry);
      map.set(key, list);
    }
    return Array.from(map.entries());
  }, [entries]);

  const handleRollback = async (entryId: string, paths?: string[]) => {
    setRollingBack(true);
    setStatusMsg('');
    try {
      const res = await desktopApi.coreRequest(
        'POST', `/api/v1/undo/entries/${encodeURIComponent(entryId)}/rollback`, { paths },
      );
      if (res.ok) {
        setStatusMsg(paths ? '已撤销该文件的修改。' : '已撤销该批次文件修改。');
        await loadEntries();
      } else {
        setStatusMsg(res.body || res.error || '撤销失败，文件可能在快照后被手动修改。');
      }
    } catch (error) {
      setStatusMsg(String(error));
    } finally {
      setRollingBack(false);
    }
  };

  const revealFile = async (path: string) => {
    setStatusMsg('');
    try {
      await desktopApi.revealInFileManager(path);
    } catch (error) {
      setStatusMsg(`无法在文件管理器中定位文件：${String(error)}`);
    }
  };


  return (
    <div className="flex min-w-0 flex-1 overflow-hidden">
      <aside className="flex h-full w-[300px] shrink-0 flex-col border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-3">
        <div className="mb-3 flex items-center justify-between px-1">
          <div className="flex items-center gap-2">
            <History size={15} />
            <h2 className="text-[14px] font-semibold text-[var(--text-primary)]">撤销历史（近 50 条）</h2>
          </div>
          <button
            type="button"
            onClick={() => void loadEntries()}
            className="rounded p-1 text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            title="刷新历史"
          >
            <RefreshCw size={14} className={loading ? 'animate-spin' : ''} />
          </button>
        </div>

        <div className="flex-1 space-y-4 overflow-y-auto">
          {grouped.length === 0 ? (
            <p className="px-2 text-[12px] text-[var(--text-secondary)]">暂无可撤销的文件快照记录。</p>
          ) : (
            grouped.map(([workspace, items]) => (
              <div key={workspace} className="space-y-1">
                <div className="flex items-center gap-1.5 px-2 text-[11px] font-medium text-[var(--text-secondary)]">
                  <Folder size={12} />
                  <span className="truncate">{workspace}</span>
                </div>
                {items.map((item) => (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => setSelectedId(item.id)}
                    className={`w-full rounded-[8px] px-2.5 py-2 text-left text-[12px] ${
                      selectedId === item.id
                        ? 'bg-[var(--bg-selected)] text-[var(--text-primary)]'
                        : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                    }`}
                  >
                    <div className="flex items-center justify-between">
                      <span className="font-medium">{item.operation}</span>
                      {item.undone && <span className="text-[10px] text-emerald-400">已撤销</span>}
                    </div>
                    <div className="mt-0.5 truncate text-[11px] opacity-80">
                      {item.files.map((f) => f.path).join(', ')}
                    </div>
                  </button>
                ))}
              </div>
            ))
          )}
        </div>
      </aside>

      <main className="flex flex-1 flex-col overflow-hidden bg-[var(--bg-content)] p-6">
        {selected ? (
          <div className="flex min-h-0 flex-1 flex-col space-y-4">
            <div className="flex items-center justify-between border-b border-[var(--border-subtle)] pb-3">
              <div>
                <h1 className="text-[18px] font-semibold text-[var(--text-primary)]">{selected.operation}</h1>
                <p className="text-[12px] text-[var(--text-secondary)]">
                  {selected.timestamp} · 共 {selected.files.length} 个文件
                </p>
              </div>
              <button
                type="button"
                disabled={selected.undone || rollingBack}
                onClick={() => void handleRollback(selected.id)}
                className="flex h-8 items-center gap-1.5 rounded-[8px] bg-[var(--accent-action)] px-3 text-[12px] font-medium text-white hover:opacity-90 disabled:opacity-40"
              >
                <RotateCcw size={13} />
                {selected.undone ? '已撤销' : '一键撤销此变更'}
              </button>
            </div>

            <ul className="max-h-32 shrink-0 space-y-1 overflow-y-auto text-[12px]">
              {selected.files.map((file) => (
                <li key={file.path} className="flex items-center justify-between gap-2">
                  <button
                    type="button"
                    onClick={() => void revealFile(file.path)}
                    className="flex max-w-full items-center gap-1.5 px-1 text-left text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
                    title={`在文件管理器中定位 ${file.path}`}
                  >
                    <Folder size={12} className="shrink-0" />
                    <span className="truncate">{file.path}</span>
                  </button>
                  <button type="button" disabled={selected.undone || file.restored || rollingBack}
                    onClick={() => void handleRollback(selected.id, [file.path])}
                    className="shrink-0 rounded px-2 py-1 hover:bg-[var(--bg-hover)] disabled:opacity-40">
                    {file.restored ? '已撤销' : '撤销此文件'}
                  </button>
                </li>
              ))}
            </ul>

            {statusMsg && (
              <div className="rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-3 py-2 text-[12px] text-[var(--text-primary)]">
                {statusMsg}
              </div>
            )}

            <pre className="min-h-0 flex-1 overflow-auto rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-4 font-mono text-[12px] leading-relaxed text-[var(--text-primary)]">
              {diffText || '（无差异预览）'}
            </pre>
          </div>
        ) : (
          <div className="flex flex-1 items-center justify-center text-[13px] text-[var(--text-secondary)]">
            选择左侧文件变更批次查看 Unified Diff 并执行精准撤销。
          </div>
        )}
      </main>
    </div>
  );
}
