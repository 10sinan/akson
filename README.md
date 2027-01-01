<div align="center">

# Akson

**Git linkini yapıştır, uygulaman yayında.** Docker için yerel, tek ekranlı kontrol paneli.

[![CI](https://github.com/10sinan/akson/actions/workflows/ci.yml/badge.svg)](https://github.com/10sinan/akson/actions/workflows/ci.yml)
[![Lisans: MIT](https://img.shields.io/badge/lisans-MIT-white)](LICENSE)
![Go](https://img.shields.io/badge/Go-black?logo=go)
![React 19](https://img.shields.io/badge/React_19-black?logo=react)
![TypeScript](https://img.shields.io/badge/TypeScript-black?logo=typescript)
![Docker](https://img.shields.io/badge/Docker-black?logo=docker)
![SQLite](https://img.shields.io/badge/SQLite-black?logo=sqlite)
![Traefik](https://img.shields.io/badge/Traefik-black?logo=traefikproxy)

<img src="docs/media/hero.gif" alt="Akson kontrol panelinden 3D Galaksi görünümüne geçiş" width="100%">

</div>

## Kurulum

Gereken tek şey **Docker**.

```bash
git clone https://github.com/10sinan/akson.git
cd akson
docker compose up -d --build
```

**http://localhost:3001** adresini aç. Durdurmak için: `docker compose down`

> [!WARNING]
> Akson, Docker soketine erişir; bu, bilgisayarındaki Docker üzerinde tam yetki demektir. Varsayılan olarak yalnızca bu bilgisayardan açılır. Dışarı açmadan önce mutlaka `AKSON_TOKEN` ayarla ([ayrıntılar](#güvenlik)).

## Neler yapar?

### 🚀 Git'ten tek tıkla dağıtım
`Dockerfile` yoksa proje türünü tanır, kendisi üretir ve boş bir port bulur.

<img src="docs/media/deploy.gif" alt="Git linki yapıştırılır, adımlar ilerler, uygulama yayına girer" width="100%">

### 🪐 Galaksi
Her uygulama bir gezegen, her Git dalı onun uydusu. Dalı seç, yayınla.

<img src="docs/media/galaxy.gif" alt="Galaksi görünümünde develop dalı seçilip yayınlanır" width="100%">

### ⏪ Eski sürüme dönüş
Yeni sürüm çöktü mü? Tek tıkla son çalışan sürüme dön, yeniden derleme yok.

<img src="docs/media/rollback.gif" alt="Bozuk sürüm hata verir, tek tıkla eski sürüme dönülür" width="100%">

### 📈 Canlı log ve kaynak takibi
Hataları süz, CPU ve RAM'i anlık izle.

<img src="docs/media/live.gif" alt="Canlı loglar ERROR ile süzülür, CPU ve RAM anlık değişir" width="100%">

<sub>Kayıtlar gerçek Akson'dan alındı, bekleme süreleri hızlandırıldı. Demo uygulama: <a href="https://github.com/10sinan/akson-demo">akson-demo</a></sub>

## Nasıl çalışır?

<img src="docs/media/mimari.svg" alt="Mimari: tarayıcı, Go arka yüz, Docker Engine, Traefik, Git ve SQLite" width="100%">

<img src="docs/media/dagitim.svg" alt="Dağıtım hattı: indir, tanı, derle, başlat, yayında; çökerse eski sürüme dön" width="100%">

## Ayrıntılar

<details>
<summary><b>Tüm özellikler</b></summary>

* **Canlı log:** Servislerin çıktısını anlık izle, sadece hata (`ERROR`) satırlarını süz.
* **Donanım takibi:** Sunucuyu yoran veya hafıza sızdıran konteyneri hemen fark et.
* **Otomatik port:** Her uygulama boş bir porta yerleşir, adresi `http://localhost:PORT` olarak gösterilir.
* **Alan adı (Traefik):** Sunucunda Traefik çalışıyorsa uygulamalara `uygulama.siten.com` gibi adresler ver.
* **Galaksi:** Dal değiştirince ortam değişkenleri, portlar ve alan adı korunur. Şimdilik yalnızca herkese açık repolar desteklenir; bu özellikten önce kurulmuş uygulamaları bir kez yeniden kurman gerekir.
* **Eski sürüme dönüş:** Her uygulamanın son 5 başarılı sürümü saklanır. Hata ekranındaki **Son çalışan sürüme dön** ya da uygulama detayındaki **Sürümler** sekmesinden dönülür. Ortam değişkenleri, portlar ve alan adı korunur. Bu özellikten önce kurulmuş uygulamalarda dönülecek kopya yoktur; bir kez yeniden kurman gerekir.
* **Hızlı işlem:** Kartlardan **Başlat**, **Durdur**, **Yeniden başlat**. Durdurmadan önce onay sorulur.
* **Ayarlar:** Docker sürümü, Traefik durumu ve sistem ayarları tek yerde. Kullanılmayan imajları buradan temizleyebilirsin.

</details>

<details>
<summary><b>Saklanan klasörler: güncellesen de veriler kalır</b></summary>

<img src="docs/media/storage.gif" alt="Uygulama yeni sürüme geçer, kayıtlı ziyaret sayısı kaldığı yerden devam eder" width="100%">

Yeni Dağıtım ekranında, Gelişmiş ayarlardaki **Saklanacak klasör** alanına uygulamanın verilerini yazdığı klasörü gir (örn. `/app/data`). Uygulamayı güncellesen, ortam değişkenlerini değiştirsen veya eski sürüme dönsen de bu klasördeki dosyalar kalır. Klasörü bir kez yazman yeterli. Bilmen gerekenler:

* Uygulamayı silsen de dosyalar durur; aynı adla yeniden kurarsan geri gelir. Listesi **Kalıcı Depolama** sekmesindedir.
* Eski sürüme dönmek bu dosyaları eski haline getirmez. Hiç açılamamış bir sürümle yeni eklenen klasörün ise bağlantısı kesilir; dosyaları silinmez.
* Zaten kurulu bir uygulamaya sonradan klasör eklersen, içindeki eski dosyalar taşınmaz.
* Panelde silme düğmesi henüz yok. Dosyaları tamamen silmek için önce uygulamayı sil, sonra sekmede yazan adla `docker volume rm <ad>` çalıştır.

</details>

<details>
<summary><b>Hangi projeler dağıtılabilir?</b></summary>

Repoda `Dockerfile` varsa doğrudan o kullanılır. Yoksa Akson şunları tanır:

| Proje | Nasıl tanınır | Nasıl çalıştırılır |
|---|---|---|
| Node.js | `package.json` içinde `start` scripti | `npm start` (port 3000) |
| Vite / React (sadece build) | `package.json` içinde sadece `build` scripti | Derlenir, nginx ile sunulur (port 80) |
| Python | `requirements.txt` + `main.py` / `app.py` | Flask, FastAPI veya `python app.py` (port 8000) |
| Go | `go.mod` | Derlenip çalıştırılır (port 8080) |
| Statik site | `index.html` | nginx ile sunulur (port 80) |

</details>

<a id="güvenlik"></a>
<details>
<summary><b>Güvenlik ve dışarıya açma</b></summary>

* **Docker soketi:** Akson, konteynerleri yönetmek için `/var/run/docker.sock` dosyasına erişir. Bu, Docker üzerinde tam yetki verir.
* **Token:** Akson'u internete açacaksan `AKSON_TOKEN` ayarla ve tarayıcıda `localStorage.setItem('akson_token', '<token>')` ile aynı değeri gir.
* **Yalnızca bu bilgisayar:** `docker-compose.yml` portu `127.0.0.1:3001` üzerinde açar, Docker dışında çalışan arka yüz de `HOST=127.0.0.1` adresini dinler. Başka bir makineden erişmek istiyorsan önce `AKSON_TOKEN` ayarla, sonra bu adresi bilerek değiştir (tercihen önüne HTTPS'li bir ters vekil koy).
* **Uygulama portları:** Dağıttığın uygulamalar da varsayılan olarak sadece `127.0.0.1` üzerinde açılır (alan adıyla Traefik üzerinden erişim etkilenmez). Ağdaki diğer cihazlardan port numarasıyla açmak için `AKSON_PUBLISH_IP=0.0.0.0` ayarla.

</details>

<details>
<summary><b>Geliştirme</b></summary>

Kaynak koddan çalıştırmak için Go, Node.js ve git gerekir:

```bash
npm run dev
```

Arka yüz `:3001`, ön yüz `http://localhost:5173` adresinde açılır.

Testler için: `npm run test:backend`. Ön yüzü derleyip tip kontrolü yapmak için: `cd frontend && npm run build`.

</details>

<details>
<summary><b>Sık karşılaşılan sorunlar</b></summary>

* **`npm run dev` "package.json bulunamadı" diyor:** Yanlış klasördesin. Önce proje klasörüne geç (`cd akson`), ilk seferde `npm install` çalıştır.
* **Ayarlar sayfasında "HTTP 404" görünüyor:** `:3001` portunu Docker'daki eski bir Akson konteyneri tutuyor olabilir. Onu durdur (`docker stop akson`) ya da imajı yeniden derle (`docker compose up -d --build`).
* **Arka yüz hiç açılmıyor:** Docker'ın çalıştığından emin ol. Akson, Docker'a bağlanamazsa başlamaz.
* **Bir servis sürekli yeniden başlıyor:** Servisin bağlandığı başka bir konteyner (veritabanı, kuyruk vb.) durmuş olabilir. Logları kontrol et.

</details>

---

<div align="center"><a href="LICENSE">MIT</a></div>
