import { useMemo, useState } from 'react';
import { FolderOpen, GitBranch, Loader2, Package, Search, Store, X } from 'lucide-react';
import { desktopApi } from '../../api/client';
import { BUILTIN_MARKETPLACES } from '../../data/extensionPresets';
import type { PluginCatalog, PluginCatalogEntry, PluginReview } from '../../types/actovo';

export type InstallModalTab = 'marketplace' | 'archive' | 'git';

interface PendingInstallSource {
  kind: 'plugin' | 'skill';
  payload: Record<string, unknown>;
  displayLabel: string;
}

interface ExtensionInstallModalProps {
  open: boolean;
  initialTab?: InstallModalTab;
  initialTarget?: 'plugin' | 'skill';
  onClose: () => void;
  onInstalled: (message: string) => void;
}

function parseErrorBody(raw: string, fallback?: string): string {
  if (raw) {
    try {
      const parsed = JSON.parse(raw) as { error?: string; message?: string };
      if (parsed.error) return parsed.error;
      if (parsed.message) return parsed.message;
    } catch {
      return raw;
    }
  }
  return fallback || '操作失败';
}

export function ExtensionInstallModal({
  open,
  initialTab = 'marketplace',
  initialTarget = 'plugin',
  onClose,
  onInstalled,
}: ExtensionInstallModalProps) {
  const [tab, setTab] = useState<InstallModalTab>(initialTab);
  const [targetKind, setTargetKind] = useState<'plugin' | 'skill'>(initialTarget);

  const [selectedMarketId, setSelectedMarketId] = useState<string>(BUILTIN_MARKETPLACES[0].id);
  const [customMarketUrl, setCustomMarketUrl] = useState('');
  const [customMarketAdapter, setCustomMarketAdapter] = useState<'auto' | 'openai' | 'claude'>('auto');
  const [catalog, setCatalog] = useState<PluginCatalog | null>(null);
  const [catalogQuery, setCatalogQuery] = useState('');
  const [catalogCategory, setCatalogCategory] = useState('all');

  const [localPath, setLocalPath] = useState('');
  const [gitUrl, setGitUrl] = useState('');
  const [gitRef, setGitRef] = useState('');
  const [gitSubdir, setGitSubdir] = useState('');

  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [pending, setPending] = useState<PendingInstallSource | null>(null);
  const [review, setReview] = useState<PluginReview | null>(null);
  const [skillPreview, setSkillPreview] = useState<{ valid: boolean; source: string; issues?: string[] } | null>(null);

  const categories = useMemo(() => {
    const set = new Set<string>();
    for (const entry of catalog?.entries ?? []) {
      if (entry.category) set.add(entry.category);
    }
    return ['all', ...Array.from(set).sort()];
  }, [catalog]);

  const filteredEntries = useMemo(() => {
    const q = catalogQuery.trim().toLowerCase();
    return (catalog?.entries ?? []).filter((entry) => {
      if (catalogCategory !== 'all' && entry.category !== catalogCategory) return false;
      if (!q) return true;
      return `${entry.name} ${entry.description ?? ''} ${entry.category ?? ''}`.toLowerCase().includes(q);
    });
  }, [catalog, catalogCategory, catalogQuery]);

  if (!open) return null;

  const resetReview = () => {
    setPending(null);
    setReview(null);
    setSkillPreview(null);
    setError('');
  };

  const loadMarketplace = async (source: string, adapter: 'auto' | 'openai' | 'claude') => {
    const trimmed = source.trim();
    if (!trimmed) {
      setError('请输入市场仓库 Git 地址');
      return;
    }
    setBusy(true);
    resetReview();
    try {
      const resp = await desktopApi.coreRequest('POST', '/internal/runtime/plugins', {
        action: 'catalog',
        source: trimmed,
        source_type: 'catalog',
        catalog: adapter,
        source_adapter: adapter,
      });
      if (!resp.ok) {
        setError(parseErrorBody(resp.body, resp.error));
        return;
      }
      const parsed = JSON.parse(resp.body) as { catalog?: PluginCatalog };
      setCatalog(parsed.catalog ?? null);
      setCatalogCategory('all');
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const validatePlugin = async (payload: Record<string, unknown>, displayLabel: string) => {
    setBusy(true);
    setError('');
    setSkillPreview(null);
    try {
      const resp = await desktopApi.coreRequest('POST', '/internal/runtime/plugins', {
        ...payload,
        action: 'validate',
      });
      if (!resp.ok) {
        setError(parseErrorBody(resp.body, resp.error));
        return;
      }
      const parsed = JSON.parse(resp.body) as { review?: PluginReview };
      if (!parsed.review) {
        setError('Core 未返回预检结果');
        return;
      }
      setPending({ kind: 'plugin', payload, displayLabel });
      setReview(parsed.review);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const validateSkill = async (source: string) => {
    const trimmed = source.trim();
    if (!trimmed) {
      setError('请先选择 Skill 压缩包或本地目录');
      return;
    }
    setBusy(true);
    setError('');
    setReview(null);
    try {
      const resp = await desktopApi.coreRequest('POST', '/internal/runtime/skills', {
        action: 'validate',
        source: trimmed,
      });
      if (!resp.ok) {
        setError(parseErrorBody(resp.body, resp.error));
        return;
      }
      const parsed = JSON.parse(resp.body) as { valid?: boolean; source?: string; issues?: Array<{ message?: string } | string> };
      const issues = (parsed.issues ?? []).map((item) =>
        typeof item === 'string' ? item : item.message ?? JSON.stringify(item),
      );
      setPending({ kind: 'skill', payload: { source: trimmed, activate: true }, displayLabel: trimmed });
      setSkillPreview({ valid: Boolean(parsed.valid), source: parsed.source || trimmed, issues });
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const confirmInstall = async () => {
    if (!pending) return;
    setBusy(true);
    setError('');
    try {
      if (pending.kind === 'skill') {
        const resp = await desktopApi.coreRequest('POST', '/internal/runtime/skills', {
          ...pending.payload,
          action: 'install',
        });
        if (!resp.ok) {
          setError(parseErrorBody(resp.body, resp.error));
          return;
        }
        onInstalled('Skill 已安装');
        onClose();
        return;
      }
      if (!review?.review_token) {
        setError('缺少预检令牌，请重新执行预检');
        return;
      }
      const resp = await desktopApi.coreRequest('POST', '/internal/runtime/plugins', {
        ...pending.payload,
        action: 'install',
        review_token: review.review_token,
        confirmed: true,
      });
      if (!resp.ok) {
        setError(parseErrorBody(resp.body, resp.error));
        return;
      }
      onInstalled(`插件 ${review.name ?? ''} 已安装`.trim());
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const handlePickArchive = async () => {
    try {
      const selected = await desktopApi.selectExtensionArchive();
      if (selected) {
        setLocalPath(selected);
        resetReview();
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    }
  };

  const handlePickDirectory = async () => {
    try {
      const selected = await desktopApi.selectExtensionDirectory();
      if (selected) {
        setLocalPath(selected);
        resetReview();
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    }
  };

  const handleInstallCatalogEntry = (entry: PluginCatalogEntry) => {
    const activeMarket = BUILTIN_MARKETPLACES.find((m) => m.id === selectedMarketId);
    const source = selectedMarketId === 'custom' ? customMarketUrl.trim() : activeMarket?.source ?? '';
    const catalogAdapter = selectedMarketId === 'custom' ? customMarketAdapter : activeMarket?.catalog ?? 'auto';
    void validatePlugin(
      {
        source,
        source_type: 'catalog',
        catalog: catalogAdapter,
        source_adapter: entry.adapter || catalogAdapter,
        catalog_item: entry.name,
      },
      `${entry.name}（${entry.catalog}）`,
    );
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/55 p-4" onMouseDown={onClose}>
      <div
        role="dialog"
        aria-modal="true"
        aria-label="安装扩展"
        onMouseDown={(e) => e.stopPropagation()}
        className="flex max-h-[85vh] w-full max-w-[760px] flex-col overflow-hidden rounded-[12px] border border-[var(--border-subtle)] bg-[var(--bg-sidebar)] shadow-2xl"
      >
        <div className="flex items-center justify-between border-b border-[var(--border-subtle)] px-5 py-3.5">
          <h2 className="text-[16px] font-semibold text-[var(--text-primary)]">安装扩展</h2>
          <button
            type="button"
            onClick={onClose}
            aria-label="关闭"
            className="flex h-7 w-7 items-center justify-center rounded-[6px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <X size={16} />
          </button>
        </div>

        <div className="flex items-center gap-1 border-b border-[var(--border-subtle)] px-5 py-2">
          {[
            { id: 'marketplace' as const, label: '插件市场', icon: Store },
            { id: 'archive' as const, label: '压缩包 / 本地目录', icon: Package },
            { id: 'git' as const, label: 'Git 仓库', icon: GitBranch },
          ].map(({ id, label, icon: Icon }) => (
            <button
              key={id}
              type="button"
              onClick={() => {
                setTab(id);
                resetReview();
              }}
              className={`flex h-8 items-center gap-1.5 rounded-[7px] px-3 text-[12px] ${
                tab === id
                  ? 'bg-[var(--bg-selected)] font-medium text-[var(--text-primary)]'
                  : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
              }`}
            >
              <Icon size={14} />
              <span>{label}</span>
            </button>
          ))}
        </div>

        <div className="flex-1 overflow-y-auto px-5 py-4">
          {error && (
            <div role="alert" className="mb-3 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] px-3.5 py-2 text-[12px] text-[var(--status-warn)]">
              {error}
            </div>
          )}

          {review && pending?.kind === 'plugin' ? (
            <div className="space-y-3 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-content)] p-4">
              <div className="flex items-start justify-between gap-4">
                <div>
                  <div className="text-[15px] font-semibold text-[var(--text-primary)]">
                    {review.name || pending.displayLabel}{' '}
                    {review.version && <span className="font-mono text-[12px] text-[var(--text-secondary)]">v{review.version}</span>}
                  </div>
                  {review.description && <p className="mt-1 text-[12px] text-[var(--text-secondary)]">{review.description}</p>}
                </div>
                <span className="rounded bg-[var(--bg-selected)] px-2 py-0.5 text-[11px] text-[var(--text-secondary)]">
                  {review.compatibility?.detected_format || 'portable'}
                </span>
              </div>

              <div className="grid gap-2 text-[12px] sm:grid-cols-2">
                <div className="rounded-[8px] border border-[var(--border-subtle)] p-2.5">
                  <div className="font-medium text-[var(--text-primary)]">包含 Skills（{review.skills?.length ?? 0}）</div>
                  <div className="mt-1 text-[var(--text-secondary)]">
                    {(review.skills ?? []).length === 0 ? '无' : review.skills?.map((s) => s.name).join('、')}
                  </div>
                </div>
                <div className="rounded-[8px] border border-[var(--border-subtle)] p-2.5">
                  <div className="font-medium text-[var(--text-primary)]">包含 MCP（{review.mcp?.length ?? 0}）</div>
                  <div className="mt-1 text-[var(--text-secondary)]">
                    {(review.mcp ?? []).length === 0 ? '无' : review.mcp?.map((m) => m.name).join('、')}
                  </div>
                </div>
              </div>

              {(review.warnings?.length ?? 0) > 0 && (
                <div className="rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] p-2.5 text-[12px] text-[var(--status-warn)]">
                  警告：{review.warnings?.join('；')}
                </div>
              )}
              {(review.unsupported?.length ?? 0) > 0 && (
                <div className="rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] p-2.5 text-[12px] text-[var(--text-secondary)]">
                  兼容跳过项：{review.unsupported?.join('；')}
                </div>
              )}
              {(review.issues?.length ?? 0) > 0 && (
                <div className="rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] p-2.5 text-[12px] text-[var(--status-warn)]">
                  问题：{review.issues?.join('；')}
                </div>
              )}

              <div className="flex items-center justify-end gap-2 pt-2">
                <button
                  type="button"
                  disabled={busy}
                  onClick={resetReview}
                  className="h-8 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
                >
                  返回
                </button>
                <button
                  type="button"
                  disabled={busy || !review.valid || !review.review_token}
                  onClick={() => void confirmInstall()}
                  className="flex h-8 items-center gap-1.5 rounded-[8px] bg-[var(--accent-action)] px-3.5 text-[12px] font-medium text-white disabled:opacity-45"
                >
                  {busy && <Loader2 size={13} className="animate-spin" />}
                  确认安装
                </button>
              </div>
            </div>
          ) : skillPreview && pending?.kind === 'skill' ? (
            <div className="space-y-3 rounded-[10px] border border-[var(--border-subtle)] bg-[var(--bg-content)] p-4">
              <div className="text-[14px] font-semibold text-[var(--text-primary)]">Skill 预检结果</div>
              <div className="break-all font-mono text-[12px] text-[var(--text-secondary)]">{skillPreview.source}</div>
              {skillPreview.issues && skillPreview.issues.length > 0 && (
                <div className="rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-subtle)] p-2.5 text-[12px] text-[var(--status-warn)]">
                  {skillPreview.issues.join('；')}
                </div>
              )}
              <div className="flex items-center justify-end gap-2 pt-1">
                <button
                  type="button"
                  disabled={busy}
                  onClick={resetReview}
                  className="h-8 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
                >
                  返回
                </button>
                <button
                  type="button"
                  disabled={busy || !skillPreview.valid}
                  onClick={() => void confirmInstall()}
                  className="flex h-8 items-center gap-1.5 rounded-[8px] bg-[var(--accent-action)] px-3.5 text-[12px] font-medium text-white disabled:opacity-45"
                >
                  {busy && <Loader2 size={13} className="animate-spin" />}
                  确认安装 Skill
                </button>
              </div>
            </div>
          ) : (
            <>
              {tab === 'marketplace' && (
                <div className="space-y-3">
                  <div className="flex flex-wrap gap-2">
                    {BUILTIN_MARKETPLACES.map((market) => {
                      const active = selectedMarketId === market.id;
                      return (
                        <button
                          key={market.id}
                          type="button"
                          onClick={() => {
                            setSelectedMarketId(market.id);
                            void loadMarketplace(market.source, market.catalog);
                          }}
                          className={`rounded-[8px] border px-3 py-2 text-left text-[12px] transition-colors ${
                            active
                              ? 'border-[var(--accent-action)] bg-[var(--bg-selected)] text-[var(--text-primary)]'
                              : 'border-[var(--border-subtle)] bg-[var(--bg-content)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                          }`}
                        >
                          <div className="font-medium text-[var(--text-primary)]">{market.name}</div>
                          <div className="mt-0.5 text-[11px] text-[var(--text-secondary)]">{market.description}</div>
                        </button>
                      );
                    })}
                    <button
                      type="button"
                      onClick={() => setSelectedMarketId('custom')}
                      className={`rounded-[8px] border px-3 py-2 text-left text-[12px] transition-colors ${
                        selectedMarketId === 'custom'
                          ? 'border-[var(--accent-action)] bg-[var(--bg-selected)] text-[var(--text-primary)]'
                          : 'border-[var(--border-subtle)] bg-[var(--bg-content)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                      }`}
                    >
                      <div className="font-medium text-[var(--text-primary)]">自定义市场</div>
                      <div className="mt-0.5 text-[11px] text-[var(--text-secondary)]">添加兼容 marketplace.json 的 Git 仓库</div>
                    </button>
                  </div>

                  {selectedMarketId === 'custom' && (
                    <div className="flex flex-wrap items-center gap-2">
                      <input
                        value={customMarketUrl}
                        onChange={(e) => setCustomMarketUrl(e.target.value)}
                        placeholder="https://github.com/owner/repo"
                        className="h-9 min-w-[240px] flex-1 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] text-[var(--text-primary)] outline-none"
                      />
                      <select
                        value={customMarketAdapter}
                        onChange={(e) => setCustomMarketAdapter(e.target.value as 'auto' | 'openai' | 'claude')}
                        className="h-9 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-2.5 text-[12px]"
                      >
                        <option value="auto">自动识别</option>
                        <option value="openai">OpenAI Codex</option>
                        <option value="claude">Claude Code</option>
                      </select>
                    </div>
                  )}

                  <div className="flex flex-wrap items-center gap-2">
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => {
                        const market = BUILTIN_MARKETPLACES.find((m) => m.id === selectedMarketId);
                        const source = selectedMarketId === 'custom' ? customMarketUrl : market?.source ?? '';
                        const adapter = selectedMarketId === 'custom' ? customMarketAdapter : market?.catalog ?? 'auto';
                        void loadMarketplace(source, adapter);
                      }}
                      className="flex h-8 items-center gap-1.5 rounded-[8px] bg-[var(--accent-action)] px-3 text-[12px] font-medium text-white disabled:opacity-45"
                    >
                      {busy && <Loader2 size={13} className="animate-spin" />}
                      加载目录
                    </button>

                    {catalog && (
                      <>
                        <div className="flex h-8 min-w-[180px] flex-1 items-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-2.5">
                          <Search size={13} className="text-[var(--text-secondary)]" />
                          <input
                            value={catalogQuery}
                            onChange={(e) => setCatalogQuery(e.target.value)}
                            placeholder="筛选插件…"
                            className="w-full bg-transparent text-[12px] text-[var(--text-primary)] outline-none"
                          />
                        </div>
                        {categories.length > 1 && (
                          <select
                            value={catalogCategory}
                            onChange={(e) => setCatalogCategory(e.target.value)}
                            className="h-8 rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-2 text-[12px]"
                          >
                            {categories.map((cat) => (
                              <option key={cat} value={cat}>
                                {cat === 'all' ? '全部分类' : cat}
                              </option>
                            ))}
                          </select>
                        )}
                      </>
                    )}
                  </div>

                  {catalog ? (
                    <div className="grid gap-2 sm:grid-cols-2">
                      {filteredEntries.map((entry) => (
                        <div
                          key={entry.name}
                          className="flex flex-col justify-between rounded-[9px] border border-[var(--border-subtle)] bg-[var(--bg-content)] p-3"
                        >
                          <div>
                            <div className="flex items-center justify-between gap-2">
                              <span className="text-[13px] font-medium text-[var(--text-primary)]">{entry.name}</span>
                              {entry.category && (
                                <span className="rounded bg-[var(--bg-selected)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)]">
                                  {entry.category}
                                </span>
                              )}
                            </div>
                            <p className="mt-1 line-clamp-2 text-[12px] text-[var(--text-secondary)]">
                              {entry.description || '无描述'}
                            </p>
                          </div>
                          <div className="mt-3 flex items-center justify-between">
                            <span className="font-mono text-[10px] text-[var(--text-disabled)]">
                              {entry.version ? `v${entry.version}` : entry.adapter}
                            </span>
                            <button
                              type="button"
                              disabled={busy}
                              onClick={() => handleInstallCatalogEntry(entry)}
                              className="h-7 rounded-[7px] border border-[var(--border-subtle)] px-2.5 text-[11px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)] disabled:opacity-45"
                            >
                              安装
                            </button>
                          </div>
                        </div>
                      ))}
                      {filteredEntries.length === 0 && (
                        <div className="col-span-full py-6 text-center text-[12px] text-[var(--text-secondary)]">
                          当前筛选条件下无匹配插件。
                        </div>
                      )}
                    </div>
                  ) : (
                    <div className="rounded-[9px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-4 py-8 text-center text-[12px] text-[var(--text-secondary)]">
                      选择上方官方市场或填写自定义仓库后点击“加载目录”。
                    </div>
                  )}
                </div>
              )}

              {tab === 'archive' && (
                <div className="space-y-3">
                  <div className="flex items-center gap-2 text-[12px]">
                    <span className="text-[var(--text-secondary)]">安装类型：</span>
                    <button
                      type="button"
                      onClick={() => setTargetKind('plugin')}
                      className={`rounded-[7px] px-2.5 py-1 ${targetKind === 'plugin' ? 'bg-[var(--bg-selected)] text-[var(--text-primary)]' : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'}`}
                    >
                      插件包
                    </button>
                    <button
                      type="button"
                      onClick={() => setTargetKind('skill')}
                      className={`rounded-[7px] px-2.5 py-1 ${targetKind === 'skill' ? 'bg-[var(--bg-selected)] text-[var(--text-primary)]' : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'}`}
                    >
                      独立 Skill
                    </button>
                  </div>

                  <div className="flex flex-wrap gap-2">
                    <button
                      type="button"
                      onClick={() => void handlePickArchive()}
                      className="flex h-8 items-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <Package size={13} />
                      选择压缩包 (.zip / .tar.gz / .tgz)
                    </button>
                    <button
                      type="button"
                      onClick={() => void handlePickDirectory()}
                      className="flex h-8 items-center gap-1.5 rounded-[8px] border border-[var(--border-subtle)] px-3 text-[12px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <FolderOpen size={13} />
                      选择本地目录
                    </button>
                  </div>

                  <input
                    value={localPath}
                    onChange={(e) => setLocalPath(e.target.value)}
                    placeholder="也可直接粘贴压缩包路径、目录路径或 HTTPS 下载链接"
                    className="h-9 w-full rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] text-[var(--text-primary)] outline-none"
                  />

                  <div className="flex justify-end">
                    <button
                      type="button"
                      disabled={busy || !localPath.trim()}
                      onClick={() =>
                        targetKind === 'skill'
                          ? void validateSkill(localPath)
                          : void validatePlugin({ source: localPath.trim() }, localPath.trim())
                      }
                      className="flex h-8 items-center gap-1.5 rounded-[8px] bg-[var(--accent-action)] px-3.5 text-[12px] font-medium text-white disabled:opacity-45"
                    >
                      {busy && <Loader2 size={13} className="animate-spin" />}
                      预检并继续
                    </button>
                  </div>
                </div>
              )}

              {tab === 'git' && (
                <div className="space-y-3">
                  <div>
                    <label className="mb-1 block text-[12px] text-[var(--text-secondary)]">Git 仓库地址（https / ssh）</label>
                    <input
                      value={gitUrl}
                      onChange={(e) => setGitUrl(e.target.value)}
                      placeholder="https://github.com/owner/plugin-repo.git"
                      className="h-9 w-full rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] text-[var(--text-primary)] outline-none"
                    />
                  </div>
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div>
                      <label className="mb-1 block text-[12px] text-[var(--text-secondary)]">分支或 Tag（可选）</label>
                      <input
                        value={gitRef}
                        onChange={(e) => setGitRef(e.target.value)}
                        placeholder="main"
                        className="h-9 w-full rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] text-[var(--text-primary)] outline-none"
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-[12px] text-[var(--text-secondary)]">子目录（可选）</label>
                      <input
                        value={gitSubdir}
                        onChange={(e) => setGitSubdir(e.target.value)}
                        placeholder="plugins/my-plugin"
                        className="h-9 w-full rounded-[8px] border border-[var(--border-subtle)] bg-[var(--bg-content)] px-3 text-[13px] text-[var(--text-primary)] outline-none"
                      />
                    </div>
                  </div>
                  <div className="flex justify-end">
                    <button
                      type="button"
                      disabled={busy || !gitUrl.trim()}
                      onClick={() =>
                        void validatePlugin(
                          {
                            source: gitUrl.trim(),
                            source_type: 'git',
                            ...(gitRef.trim() ? { git_ref: gitRef.trim() } : {}),
                            ...(gitSubdir.trim() ? { subdir: gitSubdir.trim() } : {}),
                          },
                          gitUrl.trim(),
                        )
                      }
                      className="flex h-8 items-center gap-1.5 rounded-[8px] bg-[var(--accent-action)] px-3.5 text-[12px] font-medium text-white disabled:opacity-45"
                    >
                      {busy && <Loader2 size={13} className="animate-spin" />}
                      拉取并预检
                    </button>
                  </div>
                </div>
              )}
            </>
          )}
        </div>
      </div>
    </div>
  );
}
