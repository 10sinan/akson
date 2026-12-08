import React, { useCallback, useEffect, useRef, useState } from 'react';
import { AlertTriangle, CheckCircle2, GitCommit, History, Loader2, RotateCcw, XCircle } from 'lucide-react';
import { api } from '../../api/client';
import type { ApiVersion, ApiVersionsResponse, DeployEvent } from '../../api/client';
import { friendlyError, ROLLBACK_STEPS } from './deployModel';

interface VersionHistoryProps {
  /** Container name: stays the same when a rollback recreates the container. */
  app: string;
  /** true when the backend and Docker are reachable; otherwise demo data is shown. */
  live: boolean;
  onRolledBack: (app: string) => void;
}

const formatDate = (iso: string) => {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString('tr-TR', { day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' });
};

const shortCommit = (c: string) => (c && c !== 'latest' && c !== 'unknown' ? c.slice(0, 7) : '');

// Demo mode: a made-up history so the tab can be tried without Docker.
function demoVersions(app: string): ApiVersionsResponse {
  const ago = (min: number) => new Date(Date.now() - min * 60_000).toISOString();
  const v = (id: string, min: number, status: string, commit: string, extra: Partial<ApiVersion> = {}): ApiVersion => ({
    id,
    service_id: app,
    commit_hash: commit,
    branch: 'main',
    status,
    triggered_at: ago(min),
    image: status === 'success' ? `akson/${app}:${id}` : '',
    current: false,
    can_rollback: status === 'success',
    ...extra,
  });
  return {
    app,
    current_id: 'dep-demo-4',
    versions: [
      v('dep-demo-4', 12, 'failed', 'e4f5a6b', { current: true, can_rollback: false }),
      v('dep-demo-3', 95, 'success', 'c3d4e5f'),
      v('dep-demo-2', 60 * 26, 'success', 'b2c3d4e'),
      v('dep-demo-1', 60 * 72, 'success', 'a1b2c3d'),
    ],
  };
}

export const VersionHistory: React.FC<VersionHistoryProps> = ({ app, live, onRolledBack }) => {
  const [data, setData] = useState<ApiVersionsResponse | null>(() => (live ? null : demoVersions(app)));
  const [loading, setLoading] = useState(live);
  const [loadError, setLoadError] = useState('');
  const [confirmId, setConfirmId] = useState<string | null>(null);
  const [runningId, setRunningId] = useState<string | null>(null);
  const [stepLabel, setStepLabel] = useState('');
  const [lastLog, setLastLog] = useState('');
  const [runError, setRunError] = useState('');
  const abortRef = useRef<AbortController | null>(null);
  const demoTimers = useRef<number[]>([]);

  // Fetches the live history; state is only set once the request settles.
  const load = useCallback(() => {
    if (!live) return;
    api
      .fetchVersions(app)
      .then((res) => {
        setData(res);
        setLoadError('');
      })
      .catch((err) => setLoadError(err instanceof Error ? err.message : 'Sürümler alınamadı'))
      .finally(() => setLoading(false));
  }, [app, live]);

  useEffect(() => {
    load();
  }, [load]);

  const retry = () => {
    setLoading(true);
    setLoadError('');
    load();
  };

  useEffect(
    () => () => {
      abortRef.current?.abort();
      demoTimers.current.forEach((t) => window.clearTimeout(t));
    },
    []
  );

  const stepText = (step: string) => ROLLBACK_STEPS.find((s) => s.id === step)?.hint ?? '';

  const runDemoRollback = (target: ApiVersion) => {
    ROLLBACK_STEPS.forEach((s, i) => {
      demoTimers.current.push(window.setTimeout(() => setStepLabel(s.hint), 500 * i));
    });
    demoTimers.current.push(
      window.setTimeout(() => {
        setData((prev) => {
          if (!prev) return prev;
          const id = `dep-demo-${Date.now()}`;
          const restored: ApiVersion = {
            ...target,
            id,
            status: 'success',
            triggered_at: new Date().toISOString(),
            rollback_of: target.id,
            current: true,
            can_rollback: false,
          };
          const others = prev.versions.map((v) => ({
            ...v,
            current: false,
            // the restored version's image is now running: restoring it again changes nothing
            can_rollback: v.status === 'success' && v.id !== target.id,
          }));
          return { ...prev, current_id: id, versions: [restored, ...others] };
        });
        setRunningId(null);
        onRolledBack(app);
      }, 500 * ROLLBACK_STEPS.length)
    );
  };

  const rollback = async (target: ApiVersion) => {
    setConfirmId(null);
    setRunningId(target.id);
    setRunError('');
    setLastLog('');
    setStepLabel('Başlatılıyor…');

    if (!live) {
      runDemoRollback(target);
      return;
    }

    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    let failed = '';
    let done = false;
    const onEvent = (ev: DeployEvent) => {
      if (ev.type === 'step' && ev.status === 'running') setStepLabel(stepText(ev.step) || ev.detail || '');
      if (ev.type === 'log') setLastLog(ev.line);
      if (ev.type === 'error') failed = ev.message;
      if (ev.type === 'result') done = true;
    };
    try {
      await api.rollback(app, target.id, onEvent, controller.signal);
      if (!done && !failed) failed = 'Bağlantı koptu: işlemin sonucu bilinmiyor. Listeyi yenileyip kontrol et.';
    } catch (err) {
      if (controller.signal.aborted) return;
      failed = err instanceof Error ? err.message : 'Geri alma başarısız oldu';
    }
    setRunningId(null);
    if (failed) {
      setRunError(failed);
    } else {
      onRolledBack(app);
    }
    load();
  };

  if (loading && !data) {
    return (
      <div className="flex items-center gap-2 text-xs text-zinc-400 p-4">
        <Loader2 className="w-4 h-4 animate-spin" /> Sürümler yükleniyor…
      </div>
    );
  }

  if (loadError) {
    return (
      <div className="p-4 rounded-xl bg-zinc-900 border border-zinc-800 text-xs space-y-2">
        <p className="text-zinc-200">Sürüm geçmişi alınamadı.</p>
        <p className="text-zinc-400 font-mono break-words">{loadError}</p>
        <button
          type="button"
          onClick={retry}
          className="text-xs text-white px-2.5 py-1 rounded-lg bg-zinc-800 border border-zinc-700 hover:bg-zinc-700 cursor-pointer"
        >
          Tekrar dene
        </button>
      </div>
    );
  }

  const versions = data?.versions ?? [];
  const byId = new Map(versions.map((v) => [v.id, v]));

  return (
    <div className="space-y-3">
      <div className="flex items-start gap-2 text-xs text-zinc-300">
        <History className="w-4 h-4 mt-0.5 shrink-0 text-zinc-400" />
        <p>
          Her başarılı yüklemenin bir kopyası saklanır (son 5). Yeni sürüm bozulursa{' '}
          <span className="text-white font-semibold">Bu sürüme dön</span> ile eski haline birkaç saniyede dönebilirsin.
        </p>
      </div>

      {runningId && (
        <div className="p-3 rounded-xl bg-zinc-900 border border-zinc-700 text-xs space-y-1" role="status">
          <div className="flex items-center gap-2 text-white font-semibold">
            <Loader2 className="w-4 h-4 animate-spin" /> Geri alınıyor… {stepLabel}
          </div>
          {lastLog && <p className="font-mono text-zinc-400 truncate">{lastLog}</p>}
        </div>
      )}

      {runError && (
        <div className="p-3 rounded-xl bg-zinc-900 border border-zinc-500 text-xs space-y-1" role="alert">
          <div className="flex items-center gap-2 text-white font-semibold">
            <AlertTriangle className="w-4 h-4" /> {friendlyError(runError).title}
          </div>
          <p className="text-zinc-300">{friendlyError(runError).hint}</p>
          <p className="font-mono text-zinc-400 break-words">{runError}</p>
        </div>
      )}

      {versions.length === 0 ? (
        <div className="p-4 rounded-xl bg-zinc-900 border border-zinc-800 text-xs text-zinc-400">
          Bu uygulama için kayıtlı sürüm yok. Akson ile yüklenen her yeni sürüm burada görünecek.
        </div>
      ) : (
        <ul className="space-y-2">
          {versions.map((v) => {
            const ok = v.status === 'success';
            const commit = shortCommit(v.commit_hash);
            const restoredFrom = v.rollback_of ? byId.get(v.rollback_of) : undefined;
            return (
              <li
                key={v.id}
                className={`p-3 rounded-xl border text-xs flex flex-col sm:flex-row sm:items-center gap-3 ${
                  v.current ? 'bg-zinc-800/70 border-zinc-600' : 'bg-zinc-900 border-zinc-800'
                }`}
              >
                <div className="flex items-start gap-2.5 min-w-0 flex-1">
                  {ok ? (
                    <CheckCircle2 className="w-4 h-4 mt-0.5 shrink-0 text-emerald-400" />
                  ) : (
                    <XCircle className="w-4 h-4 mt-0.5 shrink-0 text-red-400" />
                  )}
                  <div className="min-w-0 space-y-0.5">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="text-white font-semibold">{formatDate(v.triggered_at)}</span>
                      <span
                        className={`px-1.5 py-0.5 rounded-md text-[11px] ${
                          ok ? 'bg-emerald-950 text-emerald-300' : 'bg-red-950 text-red-300'
                        }`}
                      >
                        {ok ? 'Başarılı' : 'Hatalı'}
                      </span>
                      {v.current && (
                        <span className="px-1.5 py-0.5 rounded-md text-[11px] bg-white text-black font-semibold">
                          {ok ? 'Şu an çalışan' : 'Şu anki (kapalı)'}
                        </span>
                      )}
                      {v.rollback_of && (
                        <span className="px-1.5 py-0.5 rounded-md text-[11px] bg-zinc-700 text-zinc-100">Geri alma</span>
                      )}
                    </div>
                    <div className="flex flex-wrap items-center gap-x-2 text-zinc-400 font-mono">
                      {v.branch && <span>{v.branch}</span>}
                      {commit && (
                        <span className="inline-flex items-center gap-1">
                          <GitCommit className="w-3 h-3" />
                          {commit}
                        </span>
                      )}
                      {v.rollback_of && (
                        <span className="font-sans">
                          ← {restoredFrom ? `${formatDate(restoredFrom.triggered_at)} sürümüne dönüldü` : 'eski bir sürüme dönüldü'}
                        </span>
                      )}
                    </div>
                  </div>
                </div>

                {v.can_rollback && (
                  <div className="flex items-center gap-2 shrink-0">
                    {confirmId === v.id ? (
                      <>
                        <span className="text-zinc-300">Emin misin?</span>
                        <button
                          type="button"
                          onClick={() => setConfirmId(null)}
                          className="px-2.5 py-1 rounded-lg bg-zinc-900 border border-zinc-700 text-zinc-300 hover:text-white cursor-pointer"
                        >
                          Vazgeç
                        </button>
                        <button
                          type="button"
                          onClick={() => rollback(v)}
                          className="px-2.5 py-1 rounded-lg bg-white text-black font-semibold hover:bg-zinc-200 cursor-pointer"
                        >
                          Evet, dön
                        </button>
                      </>
                    ) : (
                      <button
                        type="button"
                        disabled={runningId !== null}
                        onClick={() => setConfirmId(v.id)}
                        className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg bg-zinc-800 border border-zinc-600 text-white hover:bg-zinc-700 cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
                      >
                        <RotateCcw className="w-3.5 h-3.5" /> Bu sürüme dön
                      </button>
                    )}
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
};
