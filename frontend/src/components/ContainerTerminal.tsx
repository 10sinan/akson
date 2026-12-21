import { useEffect, useRef, useState } from 'react';
import { motion, AnimatePresence } from 'framer-motion';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import '@xterm/xterm/css/xterm.css';
import { RotateCw, SquareTerminal } from 'lucide-react';
import { execSocketUrl } from '../api/client';
import { snappyEase, snappyFast, wiseButtonTapProps } from '../utils/motion';

interface ContainerTerminalProps {
  containerId: string;
  running: boolean;
  /** Akson-created container (akson.managed=true); the backend refuses the others. */
  managed: boolean;
  /** false in demo mode: there is no backend to connect to. */
  live: boolean;
}

type Status = 'connecting' | 'open' | 'reconnecting' | 'ended' | 'failed';

const STATUS_TEXT: Record<Status, string> = {
  connecting: 'Bağlanıyor',
  open: 'Bağlı',
  reconnecting: 'Yeniden bağlanıyor',
  ended: 'Oturum kapandı',
  failed: 'Bağlanamadı',
};

/** Delays between automatic reconnect attempts after an open session drops. */
const RECONNECT_DELAYS_MS = [1000, 2000, 4000, 8000, 8000];

const MONO_FONT = 'ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace';

const THEME = {
  background: '#090a0f',
  foreground: '#e4e4e7',
  cursor: '#f4f4f5',
  cursorAccent: '#090a0f',
  selectionBackground: 'rgba(255, 255, 255, 0.18)',
  black: '#121318',
  brightBlack: '#52525b',
};

/** Turns a WebSocket close reason from the backend into a Turkish message. */
function closeMessage(reason: string): string {
  if (reason === 'no shell in container') return 'Konteynerde /bin/sh veya /bin/bash yok.';
  if (reason === 'failed to start shell') return 'Konteynerde shell başlatılamadı.';
  return 'Sunucuya bağlanılamadı. Konteynerin çalıştığını ve Akson tarafından yönetildiğini kontrol edin.';
}

export const ContainerTerminal: React.FC<ContainerTerminalProps> = ({ containerId, running, managed, live }) => {
  const hostRef = useRef<HTMLDivElement>(null);
  const [status, setStatus] = useState<Status>('connecting');
  const [error, setError] = useState('');
  // Bumped by the "Yeniden bağlan" button to start a fresh session.
  const [session, setSession] = useState(0);

  const enabled = live && managed && running;

  useEffect(() => {
    const host = hostRef.current;
    if (!enabled || !host) return;

    const term = new Terminal({
      fontFamily: MONO_FONT,
      fontSize: 13,
      lineHeight: 1.2,
      cursorBlink: true,
      scrollback: 5000,
      theme: THEME,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host);
    fit.fit();

    const encoder = new TextEncoder();
    let ws: WebSocket | null = null;
    let disposed = false;
    let everOpened = false;
    let attempt = 0;
    let retryTimer: ReturnType<typeof setTimeout> | undefined;

    const send = (data: string | Uint8Array<ArrayBuffer>) => {
      if (ws?.readyState === WebSocket.OPEN) ws.send(data);
    };

    const connect = () => {
      setStatus(everOpened ? 'reconnecting' : 'connecting');
      setError('');
      const sock = new WebSocket(execSocketUrl(containerId, term.cols, term.rows));
      sock.binaryType = 'arraybuffer';
      ws = sock;

      sock.onopen = () => {
        everOpened = true;
        attempt = 0;
        setStatus('open');
        // The window may have been resized while reconnecting.
        send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
        term.focus();
      };
      sock.onmessage = (e) => {
        if (e.data instanceof ArrayBuffer) term.write(new Uint8Array(e.data));
      };
      sock.onclose = (e) => {
        if (disposed || ws !== sock) return;
        ws = null;
        if (e.code === 1000) {
          // The shell exited (exit, container stopped): do not reconnect on our own.
          setStatus('ended');
          term.write('\r\n\x1b[90m[oturum kapandı]\x1b[0m\r\n');
          return;
        }
        if (everOpened && attempt < RECONNECT_DELAYS_MS.length) {
          setStatus('reconnecting');
          retryTimer = setTimeout(connect, RECONNECT_DELAYS_MS[attempt]);
          attempt += 1;
          return;
        }
        setStatus('failed');
        setError(closeMessage(e.reason));
      };
    };

    const onData = term.onData((d) => send(encoder.encode(d)));
    const onBinary = term.onBinary((d) => send(Uint8Array.from(d, (c) => c.charCodeAt(0))));
    const onResize = term.onResize(({ cols, rows }) => send(JSON.stringify({ type: 'resize', cols, rows })));

    const observer = new ResizeObserver(() => {
      try {
        fit.fit();
      } catch {
        // the element is hidden (zero size) during tab transitions
      }
    });
    observer.observe(host);

    connect();

    return () => {
      disposed = true;
      clearTimeout(retryTimer);
      observer.disconnect();
      onData.dispose();
      onBinary.dispose();
      onResize.dispose();
      ws?.close(1000);
      term.dispose();
    };
  }, [enabled, containerId, session]);

  if (!enabled) {
    let message = 'Terminal için konteynerin çalışıyor olması gerekir. Önce başlatın.';
    if (!live) message = 'Demo modunda terminal kullanılamaz. Arka yüz ve Docker bağlıyken açılır.';
    else if (!managed) message = "Terminal yalnızca Akson'un oluşturduğu konteynerlerde açılır.";
    return (
      <div className="flex flex-col items-center justify-center gap-3 py-16 rounded-xl border border-zinc-800 bg-[#090a0f] text-center">
        <SquareTerminal className="w-6 h-6 text-zinc-500" />
        <p className="text-xs text-zinc-300 font-sans max-w-sm">{message}</p>
      </div>
    );
  }

  const busy = status === 'connecting' || status === 'reconnecting';
  const canRetry = status === 'ended' || status === 'failed';

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-2">
          <span className="flex items-center gap-1.5 px-2 py-0.5 rounded-full bg-zinc-900 text-white border border-zinc-800 text-[12px] font-sans">
            <motion.span
              className={`w-1.5 h-1.5 rounded-full ${status === 'open' ? 'bg-white' : 'bg-zinc-500'}`}
              animate={busy ? { opacity: [1, 0.3, 1] } : { opacity: 1 }}
              transition={busy ? { duration: 1.2, repeat: Infinity, ease: 'easeInOut' } : snappyFast}
            />
            <AnimatePresence mode="wait" initial={false}>
              <motion.span
                key={status}
                initial={{ opacity: 0, y: 3 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0, y: -3 }}
                transition={snappyFast}
              >
                {STATUS_TEXT[status]}
              </motion.span>
            </AnimatePresence>
          </span>
          <span className="text-xs text-zinc-300 font-mono">docker exec</span>
        </div>
        <AnimatePresence initial={false}>
          {canRetry && (
            <motion.button
              key="retry"
              initial={{ opacity: 0 }}
              animate={{ opacity: 1 }}
              exit={{ opacity: 0 }}
              {...wiseButtonTapProps}
              onClick={() => setSession((n) => n + 1)}
              className="flex items-center gap-1 text-xs text-zinc-300 hover:text-white px-2.5 py-1 rounded-lg bg-zinc-900 border border-zinc-700 transition-colors cursor-pointer font-sans hover:bg-zinc-800"
            >
              <RotateCw className="w-3.5 h-3.5" />
              <span>Yeniden bağlan</span>
            </motion.button>
          )}
        </AnimatePresence>
      </div>

      <div className="relative rounded-xl border border-zinc-800 bg-[#121318] p-2">
        <div ref={hostRef} className="h-[360px] w-full overflow-hidden rounded-lg bg-[#090a0f] px-2 py-1.5" />

        <AnimatePresence>
          {(busy || status === 'failed') && (
            <motion.div
              key="overlay"
              initial={{ opacity: 0 }}
              animate={{ opacity: 1 }}
              exit={{ opacity: 0 }}
              transition={snappyEase}
              className="absolute inset-2 flex items-center justify-center rounded-lg bg-[#090a0f]/80 pointer-events-none"
            >
              <span className="text-xs text-zinc-300 font-sans px-4 text-center max-w-sm">
                {status === 'failed' ? error : `${STATUS_TEXT[status]}…`}
              </span>
            </motion.div>
          )}
        </AnimatePresence>
      </div>
    </div>
  );
};
