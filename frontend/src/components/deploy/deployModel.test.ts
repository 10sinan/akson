import { describe, expect, it } from 'vitest';
import { friendlyError } from './deployModel';

// Messages are copied from the Go backend. If one changes there, update it here and in friendlyError.
const cases: [message: string, title: string][] = [
  ['git repository URL is required', 'Bu link kullanılamıyor'],
  ["invalid git URL: must not start with '-'", 'Bu link kullanılamıyor'],
  ['unsupported git URL scheme "ftp" (use https, ssh or git)', 'Bu link kullanılamıyor'],
  ["git clone branch 'main' failed: Remote branch main not found (exit status 128)", 'Kod indirilemedi'],
  ['no Dockerfile found and the project type could not be detected', 'Proje türü tanınamadı'],
  [
    'Node.js project has no "start" or "build" script and no entry file; add a "start" script to package.json',
    'Uygulamanın nasıl başlatılacağı bulunamadı',
  ],
  [
    'Python project has no main.py, app.py, server.py or run.py entry file',
    'Uygulamanın nasıl başlatılacağı bulunamadı',
  ],
  ['A deployment of web is already in progress', 'Bu uygulama zaten dağıtılıyor'],
  ['docker build failed: npm run build returned a non-zero code: 1', 'Derleme başarısız oldu'],
  [
    'Application exited right after starting (exit code 1). See the application output in the logs.',
    'Uygulama başladı ama hemen kapandı',
  ],
  ['Bind for 127.0.0.1:8080 failed: port is already allocated', 'Bu port dolu'],
  ['failed to pull image nope:latest: not found', 'İmaj indirilemedi'],
  ['No earlier working version of this app to roll back to', 'Dönülecek eski sürüm yok'],
  ['No copy of this version was kept (it is older than the last 5 versions)', 'Bu sürümün kopyası artık yok'],
  ['The kept copy of this version was removed', 'Bu sürümün kopyası artık yok'],
  ['This version is already running', 'Bu sürüm zaten çalışıyor'],
  ['saved folder "data" must be a full path inside the container, like /app/data', 'Saklanacak klasör geçersiz'],
  ['Container deploy failed: saved folder "/etc" is a system folder', 'Saklanacak klasör geçersiz'],
  [
    'Container deploy failed: saved folder "/app" holds the app\'s own code (WORKDIR /app): choose a folder with only data',
    'Bu klasörde uygulamanın kodu var',
  ],
  [
    'Container deploy failed: saved folder "/var/lib/postgresql" would not keep the image\'s own data folder: use "/var/lib/postgresql/data"',
    'Bu klasör verileri korumaz',
  ],
  ['Container deploy failed: saved folder "/app/db.sqlite" is a file in the image, not a folder', 'Bu bir klasör değil, dosya'],
  ['saved folder "/data" cannot be used: volume akson-x-1 was not created by Akson', 'Saklanacak klasör hazırlanamadı'],
  ['Docker is not available', 'Docker’a ulaşılamıyor'],
];

describe('friendlyError', () => {
  it.each(cases)('%s -> %s', (message, title) => {
    const result = friendlyError(message);
    expect(result.title).toBe(title);
    expect(result.hint).not.toBe('');
  });

  it('falls back to a general message for an unknown error', () => {
    expect(friendlyError('something odd happened').title).toBe('Dağıtım başarısız oldu');
  });
});
