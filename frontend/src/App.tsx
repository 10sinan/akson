import { useState, useMemo, useEffect, lazy, Suspense } from 'react';
import { motion, AnimatePresence, useReducedMotion } from 'framer-motion';
import { Sidebar, type ActiveNavTab } from './components/Sidebar';
import { Header } from './components/Header';
import { ContainerCard } from './components/ContainerCard';
import { ContainerDetail } from './components/ContainerDetail';
import { AiCopilotDrawer } from './components/AiCopilotDrawer';
import { CommandPalette } from './components/CommandPalette';
import { ToastContainer, type ToastItem } from './components/Toast';
import { ContextMenu, type ContextMenuState } from './components/ContextMenu';
import { PipelineColumn } from './components/dashboard/PipelineColumn';
import { MetricsColumn } from './components/dashboard/MetricsColumn';
import { DeployView } from './components/views/DeployView';
import { StorageView } from './components/views/StorageView';
import { LogsView } from './components/views/LogsView';
import { SettingsView } from './components/views/SettingsView';
import { NetworkView } from './components/views/NetworkView';
import { GalaxyView } from './components/views/GalaxyView';
import type { ContainerItem } from './types/container';
import { soundManager } from './utils/sound';
import { api } from './api/client';
import { LiveTopologyGraph } from './components/dashboard/LiveTopologyGraph';
import {
  Layers,
  LayoutGrid,
  RotateCw,
  Plus,
  Workflow,
  Activity,
} from 'lucide-react';
import { wiseBouncy, wiseSpring, wiseGentle, tab3DProps, panel3DProps, staggerContainerVariants } from './utils/motion';
import { demoContainers } from './demo/demoContainers';

// three.js is heavy, so the 3D scene ships as its own chunk and never blocks first paint.
const ClusterScene3D = lazy(() => import('./components/three/ClusterScene3D'));

const NAV_TABS: ActiveNavTab[] = ['dashboard', 'galaxy', 'deploy', 'storage', 'logs', 'network', 'settings'];

// The active tab lives in the URL hash (#deploy, #logs, ...) so a page refresh keeps it.
const readTabFromHash = (): ActiveNavTab => {
  const hash = window.location.hash.replace('#', '') as ActiveNavTab;
  return NAV_TABS.includes(hash) ? hash : 'dashboard';
};

export function App() {
  const [activeTab, setActiveTab] = useState<ActiveNavTab>(readTabFromHash);

  useEffect(() => {
    const target = activeTab === 'dashboard' ? '' : `#${activeTab}`;
    if (window.location.hash !== target) {
      window.history.replaceState(null, '', `${window.location.pathname}${window.location.search}${target}`);
    }
    // A new tab opens from the top instead of keeping the previous tab's scroll position.
    window.scrollTo({ top: 0 });
  }, [activeTab]);

  useEffect(() => {
    const onHashChange = () => setActiveTab(readTabFromHash());
    window.addEventListener('hashchange', onHashChange);
    return () => window.removeEventListener('hashchange', onHashChange);
  }, []);
  const [containers, setContainers] = useState<ContainerItem[]>([]);
  const [selectedId, setSelectedId] = useState<string>('');
  const [isDetailOpen, setIsDetailOpen] = useState(false);
  const [searchQuery, setSearchQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'running' | 'stopped'>('all');
  const [isAiOpen, setIsAiOpen] = useState(false);
  const [isCommandPaletteOpen, setIsCommandPaletteOpen] = useState(false);
  const [isRefreshing, setIsRefreshing] = useState(false);
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const [dockerStatus, setDockerStatus] = useState<'online' | 'demo' | 'checking'>('checking');
  const [isLiveBackend, setIsLiveBackend] = useState<boolean>(false);
  const [dashboardView, setDashboardView] = useState<'topology' | 'columns'>('topology');

  // Ping backend on mount to detect live Docker daemon
  useEffect(() => {
    let isMounted = true;
    const showDemoContainers = () => {
      if (!isMounted) return;
      setContainers(demoContainers);
      setSelectedId(demoContainers[0].id);
    };
    const initBackend = async () => {
      try {
        const health = await api.checkHealth();
        if (!isMounted) return;
        const isDockerOk = health.docker === 'ok';
        setIsLiveBackend(true);
        setDockerStatus(isDockerOk ? 'online' : 'demo');
        if (!isDockerOk) showDemoContainers();
        if (isDockerOk) {
          const liveContainers = await api.fetchContainers();
          if (isMounted) {
            setContainers(liveContainers);
            if (liveContainers.length > 0) {
              setSelectedId(liveContainers[0].id);
            }
          }
        }
      } catch {
        if (isMounted) {
          setIsLiveBackend(false);
          setDockerStatus('demo');
          showDemoContainers();
        }
      }
    };
    initBackend();
    return () => {
      isMounted = false;
    };
  }, []);

  const dismissToast = (id: string) => {
    setToasts((prev) => prev.filter((t) => t.id !== id));
  };

  const addToast = (toast: Omit<ToastItem, 'id'>) => {
    const id = Math.random().toString(36).substring(2, 9);
    setToasts((prev) => [...prev, { ...toast, id }]);
    setTimeout(() => {
      dismissToast(id);
    }, toast.duration || 3500);
  };

  const [contextMenu, setContextMenu] = useState<ContextMenuState>({
    isOpen: false,
    x: 0,
    y: 0,
    container: null,
  });

  const handleOpenContextMenu = (e: React.MouseEvent, container: ContainerItem) => {
    setContextMenu({
      isOpen: true,
      x: e.clientX,
      y: e.clientY,
      container,
    });
  };

  const handleCloseContextMenu = () => {
    setContextMenu((prev) => ({ ...prev, isOpen: false }));
  };

  // Filtered containers
  const filteredContainers = useMemo(() => {
    return containers.filter((c) => {
      const matchesSearch =
        c.name.toLowerCase().includes(searchQuery.toLowerCase()) ||
        c.image.toLowerCase().includes(searchQuery.toLowerCase()) ||
        c.subtitle.toLowerCase().includes(searchQuery.toLowerCase());

      const matchesStatus =
        statusFilter === 'all' ||
        (statusFilter === 'running' && c.status === 'running') ||
        (statusFilter === 'stopped' && c.status !== 'running');

      return matchesSearch && matchesStatus;
    });
  }, [containers, searchQuery, statusFilter]);

  // Selected container
  const selectedContainer = useMemo(() => {
    return containers.find((c) => c.id === selectedId) || containers[0] || null;
  }, [containers, selectedId]);

  // Global metrics summary
  const runningCount = containers.filter((c) => c.status === 'running').length;
  const reducedMotion = useReducedMotion() ?? false;
  const sceneNodes = useMemo(
    () => containers.map((c) => ({ id: c.id, running: c.status === 'running' })),
    [containers],
  );
  const totalCpu = containers.reduce(
    (acc, c) => acc + (c.status === 'running' ? c.cpuPercent : 0),
    0
  );
  const totalMemory = containers.reduce(
    (acc, c) => acc + (c.status === 'running' ? c.memoryUsageMb : 0),
    0
  );

  // Actions
  const handleAction = async (action: 'start' | 'stop' | 'restart' | 'delete', id: string) => {
    const target = containers.find((c) => c.id === id);
    const targetName = target?.name || 'Konteyner';

    if (action === 'delete' && !window.confirm(`${targetName} silinsin mi? Bu işlem geri alınamaz.`)) {
      return;
    }

    if (action === 'stop') {
      const isSelf = targetName === 'akson';
      const msg = isSelf
        ? `${targetName} bu paneli çalıştıran servis olabilir. Durdurursan panel kapanabilir. Yine de durdurulsun mu?`
        : `${targetName} durdurulsun mu?`;
      if (!window.confirm(msg)) return;
    }

    // If live Docker daemon is active, call Go backend REST API
    if (isLiveBackend && dockerStatus === 'online') {
      try {
        await api.containerAction(id, action);
      } catch (err: unknown) {
        const errMsg = err instanceof Error ? err.message : String(err);
        addToast({
          type: 'error',
          title: 'Docker Hatası',
          description: errMsg || `${targetName} üzerinde işlem başarısız oldu.`,
        });
        return;
      }
    }

    if (action === 'delete') {
      const remaining = containers.filter((c) => c.id !== id);
      setContainers(remaining);
      if (selectedId === id && remaining.length > 0) {
        setSelectedId(remaining[0].id);
      }
      addToast({
        type: 'error',
        title: 'Konteyner Silindi',
        description: `${targetName} sistemden başarıyla kaldırıldı.`,
      });
      return;
    }

    setContainers((prev) =>
      prev.map((c) => {
        if (c.id !== id) return c;

        if (action === 'start') {
          return {
            ...c,
            status: 'running',
            statusText: 'Çevrimiçi',
            uptime: 'Az önce başlatıldı',
            cpuPercent: 1.5,
            memoryUsageMb: 40,
            logs: [...c.logs, `[akson] Konteyner kullanıcı tarafından başlatıldı: ${new Date().toLocaleTimeString()}`],
          };
        } else if (action === 'stop') {
          return {
            ...c,
            status: 'stopped',
            statusText: 'Durduruldu',
            uptime: 'Durduruldu',
            cpuPercent: 0,
            memoryUsageMb: 0,
            logs: [...c.logs, `[akson] Konteyner kullanıcı tarafından durduruldu: ${new Date().toLocaleTimeString()}`],
          };
        } else if (action === 'restart') {
          return {
            ...c,
            status: 'running',
            statusText: 'Çevrimiçi',
            restartCount: c.restartCount + 1,
            uptime: 'Az önce yeniden başlatıldı',
            logs: [...c.logs, `[akson] Konteyner sıfır kesintiyle yeniden başlatıldı: ${new Date().toLocaleTimeString()}`],
          };
        }
        return c;
      })
    );

    if (action === 'start') {
      soundManager.playSuccess();
      addToast({
        type: 'success',
        title: 'Konteyner Başlatıldı',
        description: `${targetName} başarıyla ayağa kaldırıldı.`,
      });
    } else if (action === 'stop') {
      soundManager.playPop();
      addToast({
        type: 'warning',
        title: 'Konteyner Durduruldu',
        description: `${targetName} güvenle durduruldu.`,
      });
    } else if (action === 'restart') {
      soundManager.playClick();
      addToast({
        type: 'info',
        title: 'Konteyner Yeniden Başlatıldı',
        description: `${targetName} sıfır kesintiyle yeniden başlatıldı.`,
      });
    }
  };

  // A recreated container gets a new id: reload the list and keep it selected by name.
  const refreshAndSelect = async (name: string): Promise<boolean> => {
    try {
      const liveList = await api.fetchContainers();
      setContainers(liveList);
      const fresh = liveList.find((c) => c.name === name);
      if (fresh) setSelectedId(fresh.id);
      return true;
    } catch {
      return false; // list refresh failed; the user can refresh manually
    }
  };

  const handleEnvSaved = async (name: string) => {
    if (await refreshAndSelect(name)) {
      addToast({ type: 'success', title: 'ENV Güncellendi', description: `${name} yeni değişkenlerle yeniden oluşturuldu.` });
    }
  };

  const handleRolledBack = async (name: string) => {
    const live = isLiveBackend && dockerStatus === 'online';
    if (live) await refreshAndSelect(name);
    addToast({
      type: 'success',
      title: live ? 'Geri Alındı' : 'Demo: Geri Alındı',
      description: `${name} seçilen eski sürüme döndü.`,
    });
  };

  const handleRefresh = async () => {
    soundManager.playPop();
    setIsRefreshing(true);

    if (isLiveBackend && dockerStatus === 'online') {
      try {
        const liveList = await api.fetchContainers();
        setContainers(liveList);
        if (liveList.length > 0 && !liveList.some((c) => c.id === selectedId)) {
          setSelectedId(liveList[0].id);
        }
      } catch {
        // Silently continue with local list on network glitch
      }
    }

    setTimeout(() => {
      setIsRefreshing(false);
      addToast({
        type: 'info',
        title: isLiveBackend && dockerStatus === 'online' ? 'Liste Güncellendi' : 'Demo Modu',
        description:
          isLiveBackend && dockerStatus === 'online'
            ? 'Konteyner listesi Docker\'dan yeniden okundu.'
            : 'Docker bağlı değil, yenilenecek gerçek veri yok.',
        duration: 2500,
      });
    }, 450);
  };

  const handleDeployNew = (newContainer: ContainerItem) => {
    soundManager.playSuccess();
    // A redeploy replaces the old container with the same name, so drop its stale card.
    setContainers((prev) => [
      newContainer,
      ...prev.filter((c) => c.id !== newContainer.id && c.name !== newContainer.name),
    ]);
    setSelectedId(newContainer.id);
    setIsDetailOpen(true);
    addToast({
      type: 'success',
      title: 'Konteyner Dağıtıldı',
      description: `${newContainer.name} (${newContainer.image}) başarıyla oluşturuldu.`,
    });
  };

  const handleSelectContainer = (container: ContainerItem) => {
    soundManager.playClick();
    if (selectedId === container.id && isDetailOpen) {
      setIsDetailOpen(false);
    } else {
      setSelectedId(container.id);
      setIsDetailOpen(true);
    }
  };

  const getTabTitle = () => {
    switch (activeTab) {
      case 'dashboard':
        return 'kontrol-paneli';
      case 'galaxy':
        return 'galaksi';
      case 'deploy':
        return 'yeni-dagitim';
      case 'storage':
        return 'depolama-ve-birimler';
      case 'logs':
        return 'sistem-gunlukleri';
      case 'network':
        return 'ag-ve-traefik-proxy';
      case 'settings':
        return 'ayarlar';
      default:
        return 'kontrol-paneli';
    }
  };

  return (
    <div className="bg-[#0c0d10] text-zinc-200 min-h-screen flex selection:bg-white/20 selection:text-white">
      {/* 1. SOL SABİT MENÜ */}
      <Sidebar
        activeTab={activeTab}
        onSelectTab={(tab) => {
          setActiveTab(tab);
          if (tab !== 'dashboard') {
            setIsDetailOpen(false);
          }
        }}
        onOpenAiModal={() => setIsAiOpen((prev) => !prev)}
        isAiOpen={isAiOpen}
        hasRunningContainers={runningCount > 0}
      />

      {/* 2. ANA SARMALAYICI & ÜST BAR */}
      <div className="flex-1 flex flex-col min-w-0 bg-[#0c0d10]">
        {/* Üst Başlık Çubuğu */}
        <Header
          currentTabName={getTabTitle()}
          activeTab={activeTab}
          totalContainers={containers.length}
          runningContainers={runningCount}
          totalCpu={totalCpu}
          totalMemoryMb={totalMemory}
          searchQuery={searchQuery}
          onSearchChange={setSearchQuery}
          onRefresh={handleRefresh}
          onOpenDeploy={() => setActiveTab('deploy')}
          onOpenCommandPalette={() => setIsCommandPaletteOpen(true)}
          isRefreshing={isRefreshing}
          dockerStatus={dockerStatus}
        />

        {/* 3. GÖMÜLÜ İÇ KANVAS */}
        <main
          className={`ml-16 mt-14 min-h-[calc(100vh-3.5rem)] bg-black rounded-tl-3xl border-t border-l border-[#262626] p-6 lg:p-8 flex-1 flex flex-col min-w-0 overflow-y-auto transition-all duration-300 ease-in-out relative z-10 ${
            isAiOpen ? '2xl:ml-[444px]' : ''
          }`}
        >
          {/* Ambient 3D cluster scene: sits behind every panel, never takes input.
              Hidden on the Galaxy tab, which has its own interactive scene. */}
          <div
            className={`fixed top-14 left-16 right-0 bottom-0 -z-10 pointer-events-none transition-opacity duration-300 ${
              activeTab === 'galaxy' ? 'opacity-0' : 'opacity-60'
            }`}
            aria-hidden="true"
          >
            <Suspense fallback={null}>
              <ClusterScene3D
                nodes={sceneNodes}
                selectedId={isDetailOpen ? selectedId : null}
                tabIndex={NAV_TABS.indexOf(activeTab)}
                reducedMotion={reducedMotion}
              />
            </Suspense>
          </div>

          {dockerStatus === 'demo' && (
            <div className="mb-6 px-4 py-2.5 rounded-xl border border-[#262626] bg-[#0a0a0a] text-xs text-zinc-300 font-sans">
              Demo modu: {isLiveBackend ? 'Docker çalışmıyor.' : 'backend bağlı değil.'} İşlemler gerçek Docker&apos;a uygulanmaz.
            </div>
          )}

          {/* Sayfalar arası geçiş: "wait" eski sekme çıkmadan yenisini koymaz, böylece sayfa yüksekliği zıplamaz */}
          <AnimatePresence mode="wait" initial={false}>
            {/* TAB 1: KONTROL PANELİ & MASTER-DETAIL (1/3 + 2/3) */}
            {activeTab === 'dashboard' && (
              <motion.div
                key="dashboard"
                {...tab3DProps}
                className="flex flex-col flex-1 space-y-6"
              >
                {/* SubHeader Bar */}
                <div className="flex flex-col lg:flex-row lg:items-center justify-between gap-4 pb-6 border-b border-[#262626]">
                  <div>
                    <h1 className="text-2xl font-bold text-white tracking-tight flex items-center gap-3 font-sans">
                      Akson Kontrol Paneli
                    </h1>
                    <p className="text-xs text-zinc-300 mt-1 font-sans">
                      İnteraktif servis topolojisi, Traefik ters vekil ve anlık donanım telemetrisi
                    </p>
                  </div>

                  {/* Aksiyon & Görünüm Butonları */}
                  <div className="flex items-center space-x-2 sm:space-x-3">
                    <div className="flex items-center bg-zinc-900 p-1 rounded-xl border border-zinc-800 shadow-sm">
                      <button
                        onClick={() => {
                          soundManager.playClick();
                          setDashboardView('topology');
                        }}
                        className={`flex items-center space-x-1.5 px-3 py-1.5 rounded-lg text-xs font-sans transition cursor-pointer active:scale-95 ${
                          dashboardView === 'topology'
                            ? 'bg-zinc-800 text-white shadow-sm border border-zinc-700 font-semibold'
                            : 'text-zinc-300 hover:text-white'
                        }`}
                      >
                        <Workflow className="w-3.5 h-3.5 text-white" />
                        <span>Canlı Topoloji Şeması</span>
                      </button>
                      <button
                        onClick={() => {
                          soundManager.playClick();
                          setDashboardView('columns');
                        }}
                        className={`flex items-center space-x-1.5 px-3 py-1.5 rounded-lg text-xs font-sans transition cursor-pointer active:scale-95 ${
                          dashboardView === 'columns'
                            ? 'bg-zinc-800 text-white shadow-sm border border-zinc-700 font-semibold'
                            : 'text-zinc-300 hover:text-white'
                        }`}
                      >
                        <LayoutGrid className="w-3.5 h-3.5 text-white" />
                        <span className="hidden sm:inline">3 Sütunlu Görünüm</span>
                      </button>
                    </div>

                    <button
                      onClick={handleRefresh}
                      className="flex items-center space-x-1 px-3 py-2 bg-zinc-900 hover:bg-zinc-800 text-zinc-300 font-medium text-xs rounded-xl border border-zinc-800 shadow-sm transition cursor-pointer active:scale-95 font-sans"
                      title="Metrikleri Yenile"
                    >
                      <RotateCw className={`w-3.5 h-3.5 text-zinc-300 ${isRefreshing ? 'animate-spin text-white' : ''}`} />
                      <span className="hidden sm:inline text-xs">Yenile</span>
                    </button>

                    <button
                      onClick={() => setActiveTab('deploy')}
                      className="flex items-center space-x-1.5 px-4 py-2 bg-white hover:bg-zinc-200 text-black font-semibold text-xs rounded-xl transition active:scale-95 cursor-pointer font-sans"
                    >
                      <Plus className="w-3.5 h-3.5 stroke-[2.5]" />
                      <span>Yeni Servis Dağıt</span>
                    </button>
                  </div>
                </div>

                {/* GÖRÜNÜM 1: CANLI TOPOLOJİ VE DÜĞÜM AKIŞI (Default) */}
                {dashboardView === 'topology' ? (
                  <div
                    className={`transition-all duration-200 ${
                      isDetailOpen
                        ? 'grid grid-cols-1 xl:grid-cols-12 gap-5 items-start'
                        : 'w-full'
                    }`}
                  >
                    {/* SOL PANEL: Canlı Topoloji & Dağıtım Tüneli */}
                    <div
                      className={`transition-all duration-200 ${
                        isDetailOpen ? 'xl:col-span-7 flex flex-col gap-5' : 'w-full'
                      }`}
                    >
                      <LiveTopologyGraph
                        containers={containers}
                        selectedId={isDetailOpen ? selectedId : null}
                        isDetailOpen={isDetailOpen}
                        onSelectContainer={handleSelectContainer}
                        onAction={handleAction}
                        onDeployClick={() => setActiveTab('deploy')}
                      />
                    </div>

                    {/* SAĞ PANEL: Seçilen Düğümün Canlı Detay Sayfası */}
                    <AnimatePresence mode="wait">
                      {isDetailOpen && (
                        <motion.section
                          key={selectedId || 'node-detail-panel'}
                          {...panel3DProps}
                          className="xl:col-span-5 w-full xl:sticky xl:top-20"
                        >
                          {selectedContainer ? (
                            <ContainerDetail
                              container={selectedContainer}
                              onAction={handleAction}
                              onClose={() => setIsDetailOpen(false)}
                              onOpenAiAnalyze={() => setIsAiOpen(true)}
                              onEnvSaved={handleEnvSaved}
                              onRolledBack={handleRolledBack}
                              live={isLiveBackend && dockerStatus === 'online'}
                            />
                          ) : (
                            <div className="bg-zinc-900 border border-zinc-800 rounded-2xl p-8 text-center space-y-4 shadow-xl">
                              <div className="w-12 h-12 rounded-2xl bg-zinc-800 border border-zinc-700 text-zinc-300 flex items-center justify-center mx-auto">
                                <Activity className="w-6 h-6" />
                              </div>
                              <div>
                                <h3 className="text-sm font-bold text-white font-sans">
                                  Servis Detayı Bulunamadı
                                </h3>
                                <p className="text-xs text-zinc-300 font-sans mt-1">
                                  Seçilen servis düğümüne ait telemetri verisi mevcut değil veya servis sistemden kaldırılmış olabilir.
                                </p>
                              </div>
                              <button
                                type="button"
                                onClick={() => setIsDetailOpen(false)}
                                className="px-4 py-2 rounded-xl bg-white text-black font-sans font-semibold text-xs transition active:scale-95 cursor-pointer shadow-md hover:bg-zinc-200"
                              >
                                Görünümü Kapat
                              </button>
                            </div>
                          )}
                        </motion.section>
                      )}
                    </AnimatePresence>
                  </div>
                ) : (
                  /* GÖRÜNÜM 2: 3 SÜTUNLU KLASİK MASTER-DETAIL */
                  <div className="grid grid-cols-1 lg:grid-cols-3 gap-6 items-start transition-all duration-300">
                    {/* 1. SÜTUN: Aktif Servisler */}
                    <motion.section
                      layout
                      transition={wiseSpring}
                      className="space-y-4 bg-zinc-900/60 p-4 rounded-2xl border border-zinc-800 transition-all duration-300 ease-in-out lg:col-span-1"
                    >
                      <div className="flex items-center justify-between px-1">
                        <div className="flex items-center gap-2">
                          <Layers className="w-4 h-4 text-zinc-300" />
                          <h2 className="text-sm font-semibold text-white tracking-tight font-sans">
                            Aktif Servisler ({filteredContainers.length})
                          </h2>
                        </div>

                        {/* Wise-Style Sliding Filter Pills */}
                        <div className="flex items-center gap-1 bg-zinc-950 p-1 rounded-lg border border-zinc-800 text-[13px] font-sans">
                          <button
                            onClick={() => setStatusFilter('all')}
                            className={`relative px-2.5 py-0.5 rounded transition-colors cursor-pointer select-none ${
                              statusFilter === 'all'
                                ? 'text-white font-semibold'
                                : 'text-zinc-300 hover:text-white'
                            }`}
                          >
                            {statusFilter === 'all' && (
                              <motion.div
                                layoutId="statusFilterPill"
                                className="absolute inset-0 bg-zinc-800 rounded shadow-sm border border-zinc-700"
                                transition={wiseBouncy}
                              />
                            )}
                            <span className="relative z-10">Tümü</span>
                          </button>
                          <button
                            onClick={() => setStatusFilter('running')}
                            className={`relative px-2.5 py-0.5 rounded transition-colors cursor-pointer select-none ${
                              statusFilter === 'running'
                                ? 'text-white font-semibold'
                                : 'text-zinc-300 hover:text-white'
                            }`}
                          >
                            {statusFilter === 'running' && (
                              <motion.div
                                layoutId="statusFilterPill"
                                className="absolute inset-0 bg-zinc-800 rounded shadow-sm border border-zinc-700"
                                transition={wiseBouncy}
                              />
                            )}
                            <span className="relative z-10">Aktif</span>
                          </button>
                          <button
                            onClick={() => setStatusFilter('stopped')}
                            className={`relative px-2.5 py-0.5 rounded transition-colors cursor-pointer select-none ${
                              statusFilter === 'stopped'
                                ? 'text-white font-semibold'
                                : 'text-zinc-300 hover:text-white'
                            }`}
                          >
                            {statusFilter === 'stopped' && (
                              <motion.div
                                layoutId="statusFilterPill"
                                className="absolute inset-0 bg-zinc-800 rounded shadow-sm border border-zinc-700"
                                transition={wiseBouncy}
                              />
                            )}
                            <span className="relative z-10">Pasif</span>
                          </button>
                        </div>
                      </div>

                      {/* Cards List with Staggered Children */}
                      <motion.div
                        variants={staggerContainerVariants}
                        initial="hidden"
                        animate="visible"
                        className="space-y-2.5 max-h-[calc(100vh-280px)] overflow-y-auto pr-1"
                      >
                        {filteredContainers.map((container) => (
                          <ContainerCard
                            key={container.id}
                            container={container}
                            isSelected={isDetailOpen && container.id === selectedContainer?.id}
                            onSelect={handleSelectContainer}
                            isRefreshing={isRefreshing}
                            onContextMenu={handleOpenContextMenu}
                            onAction={handleAction}
                          />
                        ))}
                        {filteredContainers.length === 0 && (
                          <div className="p-8 text-center text-xs text-zinc-400 font-sans bg-zinc-950 rounded-xl border border-zinc-800">
                            Arama kriterlerine uygun konteyner bulunamadı.
                          </div>
                        )}
                      </motion.div>
                    </motion.section>

                    {/* 3 SÜTUN / 1/3+2/3 GEÇİŞİ */}
                    <AnimatePresence mode="popLayout">
                      {!isDetailOpen && (
                        <>
                          {!isAiOpen && (
                            <motion.section
                              key="col-pipeline"
                              layout
                              initial={{ opacity: 0, scale: 0.96, x: -12 }}
                              animate={{ opacity: 1, scale: 1, x: 0 }}
                              exit={{ opacity: 0, scale: 0.96, x: -16 }}
                              transition={wiseGentle}
                              className="lg:col-span-1"
                            >
                              <PipelineColumn
                                containers={containers}
                                onSelectPipeline={(pipeline) => {
                                  const matched = containers.find(
                                    (c) =>
                                        pipeline.name.includes(c.name) ||
                                        pipeline.description.includes(c.name)
                                  );
                                  if (matched) {
                                    setSelectedId(matched.id);
                                  }
                                  setIsDetailOpen(true);
                                }}
                              />
                            </motion.section>
                          )}

                          <motion.section
                            key="col-metrics"
                            layout
                            initial={{ opacity: 0, scale: 0.96, x: -12 }}
                            animate={{ opacity: 1, scale: 1, x: 0 }}
                            exit={{ opacity: 0, scale: 0.96, x: -16 }}
                            transition={wiseGentle}
                            className={isAiOpen ? 'lg:col-span-2' : 'lg:col-span-1'}
                          >
                            <MetricsColumn
                              totalCpu={totalCpu}
                              totalMemoryMb={totalMemory}
                              runningCount={runningCount}
                              totalCount={containers.length}
                              isRefreshing={isRefreshing}
                            />
                          </motion.section>
                        </>
                      )}

                      {isDetailOpen && selectedContainer && (
                        <motion.section
                          key="detail-view"
                          layout
                          initial={{ opacity: 0, x: 28, scale: 0.98 }}
                          animate={{ opacity: 1, x: 0, scale: 1 }}
                          exit={{ opacity: 0, x: 24, scale: 0.98 }}
                          transition={wiseGentle}
                          className="lg:col-span-2 h-full"
                        >
                          <ContainerDetail
                            container={selectedContainer}
                            onAction={handleAction}
                            onClose={() => setIsDetailOpen(false)}
                            onOpenAiAnalyze={() => setIsAiOpen(true)}
                            onEnvSaved={handleEnvSaved}
                            onRolledBack={handleRolledBack}
                            live={isLiveBackend && dockerStatus === 'online'}
                          />
                        </motion.section>
                      )}
                    </AnimatePresence>
                  </div>
                )}
              </motion.div>
            )}

            {/* TAB 2: YENİ DAĞITIM (DEPLOY) */}
            {activeTab === 'deploy' && (
              <motion.div
                key="deploy"
                {...tab3DProps}
                className="flex flex-col flex-1"
              >
                <DeployView
                  onDeploySuccess={handleDeployNew}
                  onNavigateDashboard={() => setActiveTab('dashboard')}
                  isLiveBackend={isLiveBackend}
                  existingApps={containers.map((c) => c.name)}
                />
              </motion.div>
            )}

            {/* TAB 3: DEPOLAMA & BİRİMLER (STORAGE) */}
            {activeTab === 'storage' && (
              <motion.div
                key="storage"
                {...tab3DProps}
                className="flex flex-col flex-1"
              >
                <StorageView isLiveBackend={isLiveBackend} />
              </motion.div>
            )}

            {/* GALAKSİ: uygulamalar gezegen, Git dalları galaksi */}
            {activeTab === 'galaxy' && (
              <motion.div
                key="galaxy"
                {...tab3DProps}
                className="flex flex-col flex-1"
              >
                <GalaxyView
                  containers={containers}
                  live={isLiveBackend && dockerStatus === 'online'}
                  reducedMotion={reducedMotion}
                  onRedeployed={handleDeployNew}
                />
              </motion.div>
            )}

            {/* TAB 4: SİSTEM GÜNLÜKLERİ (LOGS) */}
            {activeTab === 'logs' && (
              <motion.div
                key="logs"
                {...tab3DProps}
                className="flex flex-col flex-1"
              >
                <LogsView containers={containers} />
              </motion.div>
            )}

            {/* TAB 5: AĞ & TRAEFIK PROXY (NETWORK) */}
            {activeTab === 'network' && (
              <motion.div
                key="network"
                {...tab3DProps}
                className="flex flex-col flex-1"
              >
                <NetworkView containers={containers} isLiveBackend={isLiveBackend} />
              </motion.div>
            )}

            {/* TAB 6: AYARLAR (SETTINGS) */}
            {activeTab === 'settings' && (
              <motion.div
                key="settings"
                {...tab3DProps}
                className="flex flex-col flex-1"
              >
                <SettingsView isLiveBackend={isLiveBackend} />
              </motion.div>
            )}
          </AnimatePresence>
        </main>
      </div>

      {/* Global Modals */}
      <AiCopilotDrawer
        isOpen={isAiOpen}
        onClose={() => setIsAiOpen(false)}
        activeContainer={selectedContainer || undefined}
      />

      <CommandPalette
        isOpen={isCommandPaletteOpen}
        onClose={() => setIsCommandPaletteOpen(false)}
        containers={containers}
        onSelectContainer={handleSelectContainer}
        onSelectTab={setActiveTab}
        onOpenAi={() => setIsAiOpen(true)}
        onRefresh={handleRefresh}
      />

      {/* Floating Glass Toasts */}
      <ToastContainer toasts={toasts} onDismiss={dismissToast} />

      {/* Glassmorphic Fast Action Context Menu */}
      <ContextMenu
        state={contextMenu}
        onClose={handleCloseContextMenu}
        onAction={handleAction}
        onSelectContainer={handleSelectContainer}
        onOpenLogs={() => {
          setActiveTab('logs');
        }}
      />
    </div>
  );
}

export default App;
