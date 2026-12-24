# CLAUDE.md

## Proje
Akson, yerel bir Docker ve servis kontrol paneli. Konteynerleri listeler, canlı log ve CPU/RAM gösterir.
Git reposundan imaj derleyip yayınlar, Traefik ile alan adı yönlendirir.
Arka yüz: Go (chi, Docker Engine SDK, SQLite `modernc.org/sqlite`).
Ön yüz: React 19, Vite, Tailwind v4, framer-motion, three. README ve arayüz metinleri Türkçe.

## Komutlar (kök dizinden)
- `npm run dev`: `scripts/dev.sh` ile Go arka yüz :3001, Vite :5173. Docker'a ulaşamazsa arka yüz açılmaz.
- `npm run test:backend`: `go test ./...`. Docker çalışıyorsa bazı testler gerçek konteyner ve ağ oluşturur, yoksa `t.Skip`.
- Tek test: `cd backend && go test ./internal/api -run TestGitSource -v`
- `cd backend && go vet ./...`
- `cd frontend && npm ci && npm run lint && npm run build`. `build` = `tsc -b && vite build`, tip kontrolü budur.
- `npm run test:frontend`: ön yüz testleri (Vitest + jsdom, sahte `fetch`). Docker ve arka yüz gerekmez. Test dosyaları kodun yanında: `*.test.ts(x)`.
- `docker compose up -d --build`: tek konteyner kurulum, arayüz ve API `127.0.0.1:3001`.
- CI (`.github/workflows/ci.yml`): backend vet+test, frontend lint+test+build, `docker build`.
- Gerekenler: Go, Node.js, git, Docker.

## Yapı
- `backend/cmd/server/main.go`: env okur, SQLite açar, Docker'a ping atar (başarısızsa çıkar), `akson-bridge` ağını kurar.
- `backend/internal/api`:
  - `routes.go`: tüm rotalar
  - `deploy_runner.go`: `runDeploy`, tüm dağıtımların tek yolu
  - `galaxy.go`: branch listeleme ve yeniden dağıtma
  - `rollback.go`: sürüm geçmişi ve eski sürüme dönme. Her başarılı dağıtımın imajı `akson/<ad>:<deployment id>` olarak saklanır (son 5).
  - `helpers.go`: yanıt yardımcıları
- `backend/internal/`:
  - `docker`: SDK sarmalayıcı
  - `db`: şema `schema.go`'da
  - `git`: sistem `git` komutunu çalıştırır
  - `detect`: Dockerfile yoksa üretir
  - `proxy`: Traefik etiketleri ve ağ
  - `redact`: gizli bilgileri maskeler
- `frontend/src`:
  - `api/client.ts`: tüm API çağrıları ve tipleri
  - `App.tsx`: üst seviye state
  - `components/views/`: her sekme bir dosya
  - `components/deploy/`: dağıtım ilerlemesi ve sonuç kartları

## Kurallar ve kalıplar
- API yanıtları `respond` / `errorResponse` / `okResponse` ile yazılır.
- Uzun işlemler NDJSON akışıdır (`streamDeployRun`). Log ve istatistik SSE ile gelir.
- Her dağıtım sonucu (başarılı ya da başarısız) `deployments` tablosuna yazılır.
- Konteyner yeniden kurulurken `docker.ConfigFromInspect` + `docker.UserEnv` kullanılır. Ayarlar korunur, imajdan gelen ENV taşınmaz.
- Saklanan klasörler (`docker/persist.go`) etiketli Docker volume'leridir, veritabanında tutulmaz. `DeployContainer` uygulamanın volume'lerini her kurulumda kendisi bağlar. Akson içinde veri olabilecek volume'ü silmez; eski sürüme dönüş, açılamamış sürümün eklediği klasörü yalnızca ayırır (`unprovenVolumes`).
- Yalnızca `akson.managed=true` etiketli konteynerler değiştirilir veya silinir.
- JSON alanları snake_case. `client.ts` tipleri Go etiketleriyle aynı adları kullanır.
- Backend veya Docker yoksa arayüz demo moduna geçer. Arayüz değişiklikleri iki modda da çalışmalı.
- Env: `PORT`, `HOST`, `DB_PATH`, `AKSON_PUBLISH_IP`, `STATIC_DIR`, `ACME_EMAIL`, `AKSON_TOKEN`.
- Backend hata metinleri İngilizce. Arayüz bunları `deploy/deployModel.ts` içindeki `friendlyError` ile Türkçeye çevirir.

## Dikkat
- Güvenlik varsayılanları bilerek seçildi: `HOST` ve yayın IP'si `127.0.0.1`, compose portu loopback, `--api.insecure` kaldırıldı. Sormadan gevşetme.
- Git URL'lerindeki şifreler ve ENV değerleri DB'ye maskelenerek yazılır (`internal/redact`). Bu adımı atlama.
- Domain ve path Traefik kuralına girmeden önce `proxy.ValidateRoute` ile doğrulanır.
- `CREATE TABLE IF NOT EXISTS` mevcut tabloları güncellemez. Yeni kolonu `schema.go` içinde hem tabloya hem `addedColumns` listesine ekle, indeksini `indexDDL`'e yaz. Eski veritabanı açılışta yedeklenir (`<DB_PATH>.yedek-<tarih>`), sonra kolonlar tek işlemde eklenir.
- Canlı Docker testleri bu makinedeki Docker'ı kullanır: konteyner açar, imaj çeker (ör. `nginx:alpine` güncellenebilir).
- `Dockerfile` base imajları digest ile sabitlenmiş. Bilerek güncelle.

## Çalışma kuralları
- Türkçe, kısa ve eleştirel ol.
- Belirsizse sor. Büyük işlerde önce plan sun.
- En basit çözümü uygula. İstenmeyen değişiklik yapma.
- Değişiklikten sonra test et. Çalıştırmadığın şeye "çalışıyor" deme.
- Silme, migration, deploy, commit ve push öncesi onay al.
- Gizli anahtarları koda yazma.
