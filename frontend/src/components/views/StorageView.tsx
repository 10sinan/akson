import React, { useEffect, useState } from 'react';
import { Database, Copy, Check, FolderCheck, HardDrive } from 'lucide-react';
import { api, type ApiSavedFolder } from '../../api/client';

interface StorageViewProps {
  isLiveBackend: boolean;
}

interface StorageItem {
  id: string;
  name: string;
  description: string;
  path: string;
  format: string;
}

// Akson's own files. App folders come from the API.
const STORAGE_ITEMS: StorageItem[] = [
  {
    id: 'akson-db',
    name: 'akson.db',
    description: 'Servis ve dağıtım geçmişi',
    path: './data/akson.db',
    format: 'SQLite (WAL modu)',
  },
];

export const StorageView: React.FC<StorageViewProps> = ({ isLiveBackend }) => {
  const [folders, setFolders] = useState<ApiSavedFolder[] | null>(null);
  const [error, setError] = useState('');
  const [copiedPath, setCopiedPath] = useState<string | null>(null);

  useEffect(() => {
    if (!isLiveBackend) return;
    let cancelled = false;
    api
      .fetchSavedFolders()
      .then((list) => {
        if (cancelled) return;
        setFolders(list);
        setError('');
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(err instanceof Error ? err.message : String(err));
      });
    return () => {
      cancelled = true;
    };
  }, [isLiveBackend]);

  const handleCopyPath = (item: StorageItem) => {
    navigator.clipboard.writeText(item.path);
    setCopiedPath(item.id);
    setTimeout(() => setCopiedPath(null), 2000);
  };

  return (
    <div className="flex flex-col flex-1 space-y-6">
      <div className="pb-6 border-b border-[#262626]">
        <h1 className="text-2xl font-bold text-white tracking-tight font-sans">Depolama</h1>
        <p className="text-xs text-zinc-300 mt-1 font-sans">
          Uygulamaların saklanan klasörleri ve Akson&apos;un kendi dosyaları.
        </p>
      </div>

      <section className="space-y-3 max-w-2xl" aria-label="Saklanan klasörler">
        <h2 className="text-sm font-bold text-white">Saklanan klasörler</h2>
        {!isLiveBackend ? (
          <p className="text-xs text-zinc-300">Demo modu: backend bağlı olmadığı için saklanan klasörler okunamıyor.</p>
        ) : error ? (
          <p className="text-xs text-zinc-300">Saklanan klasörler alınamadı: {error}</p>
        ) : !folders ? (
          <p className="text-xs text-zinc-400">Yükleniyor…</p>
        ) : folders.length === 0 ? (
          <p className="text-xs text-zinc-300">
            Henüz yok. Yeni Dağıtım ekranında, Gelişmiş ayarların altından saklanacak klasör ekleyebilirsin.
          </p>
        ) : (
          folders.map((f) => (
            <div key={f.volume} className="bg-[#0a0a0a] border border-[#262626] rounded-2xl p-4 flex items-start gap-3">
              <FolderCheck className="w-4 h-4 mt-0.5 shrink-0 text-zinc-300" />
              <div className="min-w-0 space-y-1">
                <p className="text-sm text-white font-mono break-all">
                  <span className="font-bold">{f.app}</span> {f.path}
                </p>
                <p className="text-xs text-zinc-300">
                  {f.attached
                    ? 'Güncellemede ve eski sürüme dönünce korunur.'
                    : f.app_exists
                    ? 'Eski sürüme dönünce uygulamadan ayrıldı, dosyaları duruyor. Geri bağlamak için klasörü yeniden dağıtırken yaz.'
                    : 'Uygulama silinmiş, dosyaları duruyor. Aynı adla yeniden kurarsan geri gelir.'}
                </p>
                <p className="text-[12px] text-zinc-400 font-mono break-all">Docker volume: {f.volume}</p>
              </div>
            </div>
          ))
        )}
      </section>

      <div className="space-y-3 max-w-2xl">
        {STORAGE_ITEMS.map((item) => (
          <div
            key={item.id}
            className="bg-[#0a0a0a] border border-[#262626] rounded-2xl p-5 space-y-4"
          >
            <div className="flex items-center gap-3">
              <div className="w-9 h-9 rounded-xl bg-zinc-900 border border-zinc-800 flex items-center justify-center">
                <Database className="w-4 h-4 text-zinc-300" />
              </div>
              <div>
                <h2 className="text-sm font-bold text-white font-mono">{item.name}</h2>
                <p className="text-xs text-zinc-300 font-sans">
                  {item.description} • {item.format}
                </p>
              </div>
            </div>

            <div className="bg-[#121212] p-2.5 rounded-xl border border-[#262626] flex items-center justify-between font-mono text-xs">
              <span className="truncate pr-2 text-zinc-300">{item.path}</span>
              <button
                onClick={() => handleCopyPath(item)}
                className="text-zinc-300 hover:text-white transition cursor-pointer p-1"
                title="Yolu kopyala"
              >
                {copiedPath === item.id ? (
                  <Check className="w-3.5 h-3.5 text-zinc-100" />
                ) : (
                  <Copy className="w-3.5 h-3.5" />
                )}
              </button>
            </div>
          </div>
        ))}

        <div className="flex items-start gap-3 p-4 rounded-2xl border border-dashed border-[#262626] text-xs text-zinc-300 font-sans">
          <HardDrive className="w-4 h-4 mt-0.5 shrink-0 text-zinc-400" />
          <p>
            Akson dışında açılmış Docker volume&apos;leri burada görünmez. Hepsini görmek için
            terminalde <span className="font-mono text-zinc-300">docker volume ls</span> kullanabilirsiniz.
          </p>
        </div>
      </div>
    </div>
  );
};
