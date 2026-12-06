# DECISIONS

Projedeki önemli teknik kararlar ve gerekçeleri. Ayrıntılı tasarım: [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md).

Her kararın formatı: **Karar · Bağlam · Alternatifler · Gerekçe · Sonuçlar / kabul edilen riskler**

**Son hal (Faz 9, 2026-12-06):** D-01…D-22 uygulandı ve geçerlidir. Bir karar uygulama sırasında değiştiyse değişiklik aynı kaydın altında, fazıyla birlikte yazılıdır (ör. D-10 "Faz 4 değişiklikleri"); eski ifade yerinde bırakılıp işaretlenmiştir. Doğrulanmamış varsayımlar ve açık sorular bu dosyanın sonundadır.

| # | Karar | Durum |
|---|---|---|
| D-01 | Backend Go | Kabul |
| D-02 | Kuyruk = PostgreSQL + `SKIP LOCKED`, Redis yok | Kabul |
| D-03 | Segment = JSON AST + kendi SQL derleyicimiz | Kabul |
| D-04 | Yapılandırılmış LLM çıktısı + backend doğrulama + onarım döngüsü | Kabul |
| D-05 | Segment ve içerik için iki ayrı LLM çağrısı | Kabul |
| D-06 | `LLM_PROVIDER` ile açık seçim, sessiz mock geçişi yok | Kabul |
| D-07 | SMS tek segment: GSM-7 160 / UCS-2 70, render edilmiş içerik üzerinden | Kabul |
| D-08 | Onayda değişmez snapshot (alıcı + kişiselleştirilmiş içerik) | Kabul (v2) |
| D-09 | Consent üç noktada; gönderim öncesi kontrol `lease_token` korumalı tek tx | Kabul (v2) |
| D-10 | Kanal başına ayrı advisory lock + lock sahibinde tek pacer (100/s, burst 1) | Kabul (v2) |
| D-11 | Retry: toplam deneme sınırı 8 (429 dahil), `Retry-After` sınırı 300s, 30 dk deadline | Kabul (v2) |
| D-12 | Idempotency: `deliveries.id` = key, provider kaydı kabul tx'inde kalıcı; hash provider'da, replay rate limit'ten önce | Kabul (v2, Faz 3'te güncellendi) |
| D-13 | Readiness ile provider gönderim sağlığı ayrı | Kabul |
| D-14 | Canlı güncellemeler SSE | Kabul |
| D-15 | CI MVP'de, zamanlanmış gönderim dışında | Kabul |
| D-16 | Adres uygunluğu: eksik/geçersiz adres ayrı sayılır, delivery oluşturulmaz | Kabul (v2) |
| D-17 | `leased` ile `in_flight` ayrımı; deneme pre-send'de sayılır | Kabul (v2) |
| D-18 | Kampanya iptali: bekleyenler anında iptal, uçuştakiler sonucunu yazar | Kabul (v2) |
| D-19 | Segment AST biçimi, içerik doğrulama şiddeti, Go/SQL adres eşdeğerliği | Kabul (Faz 2) |
| D-20 | LLM katmanı: Backend / Engine ayrımı, `llm_calls` verisi, onarım kuralları | Kabul (Faz 5) |
| D-21 | Kampanya servisi, API sınırları, sağlık ve metrikler | Kabul (Faz 6) |
| D-22 | Frontend: bağımlılıksız gezinti, istemcide gösterge birim sayacı, tek SSE ayrıştırıcı, kampanya geneli başarısızlık kırılımı | Kabul (Faz 8) |

---

## D-01 — Backend dili: Go

- **Bağlam:** Sistemin zor kısımları eşzamanlı gönderim, hassas rate limit, SSE ve LLM stream'i.
- **Alternatifler:** PHP/Laravel (hazır queue ve Horizon, hızlı CRUD).
- **Gerekçe:** Goroutine, `context`, `x/time/rate` ve tek binary bu iş yüküne doğal olarak uyuyor. PHP-FPM ile uzun SSE bağlantıları ve global limiter ek altyapı ister.
- **Sonuçlar:** CRUD tarafında daha fazla kod elle yazılacak.

## D-02 — Kuyruk: PostgreSQL + `FOR UPDATE SKIP LOCKED`

- **Bağlam:** Asenkron gönderim, retry, idempotency ve canlı durum gerekli. Ölçek birkaç bin alıcı ve 100/s/kanal.
- **Alternatifler:**
  - Redis + asynq: olgun bir altyapı, ama dual-write problemi ve ek servis getirir.
  - RabbitMQ / NATS: aynı dual-write problemi.
  - Outbox + broker: doğru çözüm, ama bu ölçek için fazla.
- **Gerekçe:** Durum ve kuyruk aynı satırda durur. Onay ve delivery oluşturma tek transaction'dır. `UNIQUE` kısıtı idempotency katmanı olur. Dashboard aynı tablodan beslenir. Advisory lock da aynı DB'den gelir.
- **Sonuçlar:** Yüksek hacimde DB yükü ve bloat oluşur, bu ölçekte sorun değil. MVP'de Redis yok.

## D-03 — Segment: JSON AST + kendi SQL derleyicimiz

- **Bağlam:** LLM çıktısı doğrudan SQL olarak çalıştırılamaz.
- **Alternatifler:**
  - LLM'in yazdığı SQL: yasak.
  - Sabit segment şablonları: esnek değil.
- **Gerekçe:** Alan ve operatörler whitelist ile sınırlı. Değerler `$n` parametresiyle geçer. Açıklama AST'den deterministik üretilir.
- **Sonuçlar:** Desteklenmeyen kriterler `unsupported_criteria` alanında açıkça bildirilir.

## D-04 — LLM çıktısı: tool use + şema + anlamsal doğrulama + onarım

- **Bağlam:** Değerlendirmede LLM entegrasyonunun ağırlığı %25.
- **Alternatifler:** Prompt'ta "JSON döndür" deyip parse etmek.
- **Gerekçe:** Şema biçimi garanti eder, anlamı garanti etmez. Anlamsal kurallar kendi validator'ımızda. Onarım en fazla 2 tur, sonra insan düzeltir. Her çağrı `llm_calls` tablosuna yazılır.
- **Sonuçlar:** Onarım turları ek gecikme ve token maliyeti getirir, metriklerle izlenir.

## D-05 — İki ayrı LLM çağrısı

- **Gerekçe:** UI akışına uyar, kitle sayısı önce görünür, hatalar izole kalır, içerik bağımsız stream edilir.
- **Sonuçlar:** Brief iki kez gönderilir, token maliyeti biraz artar.

## D-06 — LLM sağlayıcısı açık konfigürasyonla seçilir

- **Karar:** `LLM_PROVIDER=mock|anthropic` zorunlu. `anthropic` seçiliyken key yoksa açık hata verilir ve süreç başlamaz.
- **Alternatifler:** Key yoksa otomatik mock.
- **Gerekçe:** Sessiz geçiş yanlış konfigürasyonu gizler. UI'da aktif sağlayıcı rozeti gösterilir.
- **Sonuçlar:** `.env.example` içinde `LLM_PROVIDER=mock` yazılı. Testler her zaman mock kullanır.

## D-07 — SMS tek segment, render edilmiş içerik üzerinden

- **Karar:**
  - Encoding GSM-7 ise sınır 160 birim (extension karakterleri 2 birim).
  - GSM-7 dışında tek bir karakter bile varsa encoding UCS-2 olur ve sınır 70 birim.
  - Hesap kişiselleştirme sonrası gerçek içerik üzerinden yapılır. National shift table kullanılmaz.
- **Alternatifler:** Düz 160 karakter sınırı, çok segmentli SMS, Türkçe shift table.
- **Gerekçe:** Gösterilen sınır gerçek maliyeti yansıtmalı. Encoding kişiye göre değişir ("Ayse" ve "Ayşe").
- **Sonuçlar:** Şablonda en kötü durum tahmini, önizleme ve onayda kesin hesap yapılır. UI encoding, birim ve sınırı gösterir.

## D-08 — Onayda değişmez snapshot

- **Karar:** Onay transaction'ı her `eligible` alıcı için şunları `deliveries` satırına **kopyalar**: adres, render edilmiş konu/gövde, encoding/birim, kişiselleştirmede kullanılan değerler (`personalization`) ve `payload_hash`. Snapshot kolonları bir `BEFORE UPDATE` trigger'ıyla değişmez kılınır. Kampanyanın onaylanmış segment ve içerik tanımı da trigger ile kilitlenir. `ON DELETE RESTRICT` ve bir `BEFORE DELETE` trigger'ı silmeyi engeller (tek DB rolü kullanıldığı için `REVOKE DELETE` yerine trigger; bkz. ARCHITECTURE §4.5). Worker gönderimde `users`'ı ve şablonları hiç okumaz.
- **Bağlam:** Onaydan sonra kullanıcı verisi (isim, adres) ya da segment verisi (event'ler) değişebilir. Onaylanan şeyle gönderilen şey aynı olmalı.
- **Alternatifler:**
  - Gönderim anında render: değişen veri, onaylanmamış içeriğe yol açar.
  - Sadece şablon versiyonunu saklamak: render girdisi (kullanıcı verisi) yine değişir.
  - Ayrı `campaign_recipients` tablosu + gönderimde render: bir join ve bir render adımı daha, kazancı yok.
- **Trigger kapsamı (v3):** Trigger **yalnızca açıkça listelenen payload kolonlarını** korur (`id, campaign_id, user_id, channel, recipient, subject, body, sms_encoding, sms_units, personalization, payload_hash, deadline_at, created_at`). Operasyonel kolonlar (`status, attempt_count, error_count, throttle_count, next_attempt_at, locked_*, lease_token, provider_message_id, final_reason, last_error*, sent_at, updated_at`) worker akışında serbestçe güncellenir. `internal/store/snapshot_trigger_test.go` (Faz 1) üç şeyi doğrular: tam bir worker yaşam döngüsünün trigger'a takılmadığını, her payload kolonunun reddedildiğini ve tablodaki her kolonun iki listeden tam birinde yer aldığını. Sonuncusu, yeni bir payload kolonunun korumasız kalmasını engeller.
- **Gerekçe:** "İnsan neyi onayladıysa o gider" ilkesi kodla değil **veri modeliyle** garanti edilir. Trigger, uygulama hatalarına karşı son savunma hattıdır. Onay `{segment_version, content_version}` taşır (optimistic concurrency) ve çift onay idempotenttir.
- **Sonuçlar / kabul edilen risk:** Onaydan sonra adresini değiştiren kullanıcıya mesaj eski adrese gider. Consent bilinçli olarak canlı okunan tek veridir. Satır başına içerik saklandığı için depolama artar, bu ölçekte önemsiz. Milyonlarca alıcıda materialization arka plan job'ına taşınmalı.

## D-09 — Consent kontrolü üç noktada; gönderim öncesi kontrol tek transaction

- **Karar:** Varsayılan "izin yok" (satır yoksa izin verilmemiş). Kontrol noktaları:
  1. Önizleme: kanal bazında `no_consent` sayısı.
  2. Onay: yalnızca `eligible` alıcılar için delivery.
  3. Gönderimden hemen önce **pre-send transaction'ı**. Bu tx satırı `id + lease_token` ile `FOR UPDATE` kilitler ve aynı tx içinde kampanya durumunu ve güncel consent'i okur. Sonuca göre satırı `skipped`, `cancelled`, `failed` ya da `in_flight` yapar. Bütün yazımlar `lease_token` koşulludur. HTTP isteği yalnızca `in_flight` commit edildikten sonra yapılır. Ağ isteği boyunca DB transaction'ı açık tutulmaz.
- **Alternatifler:**
  - Sadece onayda kontrol: arada izni geri çekene mesaj gider.
  - Consent kontrolü ile durum geçişini ayrı adımlarda yapmak: lease'i kaybetmiş bir worker başka worker'ın satırını `skipped` yapabilir.
  - HTTP boyunca transaction açık tutmak: bağlantı tükenir, kilitler uzar.
- **Gerekçe:** Lease kontrolü, kampanya durumu, consent ve durum geçişi atomik olur. Kontrol HTTP'ye mümkün olan en yakın noktada (pacer token'ından sonra) yapılır.
- **Kabul edilen risk:** Pre-send `COMMIT` ile HTTP isteğinin başlaması arasındaki pencerede yapılan consent iptali yakalanamaz.
- **Faz 4 değişikliği (D-10 ile birlikte):** Pre-send artık pacer token'ından **önce** çalışır. Böylece `skipped`/`cancelled`/`failed` olan satırlar token harcamaz ve pacer yalnızca gerçek HTTP başlangıçlarını aralar. Bedeli: yukarıdaki pencere mikrosaniyelerden **pacer ve başlatma kapısı beklemesine** çıkar: normalde bir pacer aralığı (100/s'de ~10,5 ms, 429 sonrası taban 10/s'de 100 ms), üst sınırı `ReservationTTL` (2,1 s; daha uzun bekleyen rezervasyon gönderilmez, geri alınır). "Kontrol HTTP'ye mümkün olan en yakın noktada" ifadesi bu ölçüde zayıfladı; consent iptali o istek için en fazla bu kadar geç kalabilir.

## D-10 — Kanal başına advisory lock + lock sahibinde tek pacer

- **Karar:**
  - SMS ve e-posta için ayrı lock: `pg_try_advisory_lock(73501, 1)` ve `pg_try_advisory_lock(73501, 2)`.
  - Lock, havuz dışı **ayrılmış bir bağlantıda** session-level alınır ve dispatcher yaşadığı sürece tutulur.
  - Heartbeat: 2 saniyede bir, 1 saniye timeout. Heartbeat başarısız olursa dispatcher lock'ı kaybedilmiş sayar ve gönderimi hemen durdurur. *(Faz 4'te değişti: yoklama `SELECT 1` değil, `pg_locks` sorgusudur; aşağıya bakın.)*
  - Süreç çökerse bağlantı kapanır ve PostgreSQL lock'ı serbest bırakır. FIN'siz kopmalar sunucu TCP keepalive'ı ile yaklaşık 25 saniyede tespit edilir.
  - Limiter (100/s, burst 1) **lock alınınca oluşturulur, kaybedilince atılır**. *(Faz 4'te değişti: `golang.org/x/time/rate` yerine kendi pacer'ımız ve ek olarak bir başlatma kapısı; hız `N / 1,05 s`. Aşağıdaki "Faz 4 değişiklikleri" bu maddeyi geçersiz kılar.)* Tek bir pacer goroutine'i sırayla semafor yeri bekler, token alır ve satırı sender'a verir. Sender'lar limiter'a dokunmaz. 429 geldiğinde limit yalnızca düşürülür.
- **Alternatifler:**
  - Tek lock ile iki kanal: kanallar birbirine bağlanır, biri diğerini bloklar.
  - Havuz bağlantısında lock: bağlantı geri verilince lock beklenmedik şekilde kaybolur ya da sızar.
  - Redis dağıtık limiter: MVP'de Redis yok.
  - Her sender'ın `limiter.Wait` çağırması: doğru ama başlatma sırası belirsiz ve lock kaybında durdurmak zor.
- **Gerekçe:** Kanal başına tek global limiter Redis olmadan elde edilir. Failover otomatiktir. Heartbeat süresi (en fazla ~3s) PostgreSQL'in oturumu düşürme süresinden (~25s) kısa olduğu için eski ve yeni sahip aynı anda gönderim yapmaz. Satır seviyesinde ayrıca `lease_token` fencing var.
- **Sonuçlar:** Kanal başına kapasite tek bir process ile sınırlı (100/s için yeterli). Lock devrinde birkaç saniyelik gönderim boşluğu olur.
- **Faz 4 değişiklikleri (uygulama sırasında, ARCHITECTURE §7.1–7.2):**
  - **Kendi pacer'ımız.** `golang.org/x/time/rate` eklenmedi; `internal/ratelimit` saati enjekte edilen küçük bir GCRA benzeri pacer'dır (burst 1). Gerekçe: 429 sonrası "son başlatmadan yeniden planla" davranışı ve toparlanma zamanlaması sahte saatle kesin test edilebilsin, yeni bağımlılık olmasın. 429 hızı yarıya indirir (taban `min(10, azami)`), son değişiklikten itibaren 5 saniyede bir +10 ile toparlanır.
  - **Sıra: semafor → pre-send (lock oturumunda) → pacer token'ı → sender: istek hazırlığı → başlatma kapısı → `Start` → HTTP** (D-09'daki pencere değişikliğine bakın).
  - **Lock kaybı ve shutdown'da** denenmemiş lease'ler kendi `lease_token`'larıyla hemen iade edilir, başarısız pre-send'in satırı da hemen bırakılır; bekleyen rezervasyonlar geri alınır (D-17); başlamış istekler tamamlanıp yazılır.
  - **Heartbeat `SELECT 1` değil, `pg_locks` sorgusu:** oturumun lock'ı gerçekten tuttuğu doğrulanır.
  - **İnceleme sonrası düzeltmeler (Faz 4 incelemesi, ARCHITECTURE §7.1–7.3):**
    - **Lock oturumu fence'i (B1).** Claim ve pre-send, advisory lock'ı tutan oturumda çalışır (heartbeat ile tek yuvalı semaforla paylaşılır). Session lock'ı yalnızca oturum bitince serbest kaldığı için bu oturumda commit eden pre-send lock tutulurken commit etmiştir; başka worker lock'ı aldıktan sonra eski sahip hiçbir pre-send commit edemez. Aktif bir dispatcher kaybı bir sonraki transaction'ında öğrenir, heartbeat'e bağlı değildir. Alternatif (B2): DB'de epoch tablosu ve her pre-send'de `FOR SHARE` kontrolü; aynı garantiyi verir ama migration ve satır kilidi maliyeti getirir, reddedildi. Bedeli: claim ve pre-send tek bağlantıda sıralı (zaten tek goroutine'deydi); kanal hızı `1 / pre-send süresi` ile sınırlı.
    - **Rezervasyon süresi.** Pre-send tek kullanımlık bir rezervasyon üretir (`Start` ya da `Undo`, atomik). Rezervasyon pre-send'den önce alınan saat + `ReservationTTL` (2 × `StartWindow` = 2,1 s) içinde başlatılamazsa geri alınır. Böylece eski sahibin son başlatması son pre-send commit'inden en fazla `ReservationTTL` sonradır.
    - **Devir beklemesi** korunur ve `max(heartbeat aralığı + timeout, ReservationTTL) + 1s` olur (varsayılan 4s, değişmedi). Önceki gerekçe yalnızca ağ bölünmesini düşünüyordu; oturum sunucu tarafında sonlandırıldığında lock anında serbest kalır ve fence'ten önceki uygulamada grace olmadan iki sahibin aynı anda başlattığı görülmüştü (hız 50'de 1 saniyede 53–66). Fence ile grace=0 ve heartbeat kapalıyken eski sahibin kayıptan sonra başlattığı istek sayısı 0–1 ölçüldü.
    - **Farklı heartbeat ayarları:** grace artık eski sahibin heartbeat'ine dayanmaz. Kalan dağıtım varsayımı: iki worker aynı `ReservationTTL`/`StartWindow` kod sabitlerini kullanır.
    - **Kalan zamana dayalı varsayım:** süreç, rezervasyon son kullanma kontrolü ile `http.Client.Do` arasındaki mikro aralıkta donmaz ve monotonik saat ilerler (VM duraklaması/host uykusu bunu bozabilir). Bozulursa yalnızca o anda kontrolü geçmiş istekler yeni sahiple çakışabilir; çift kabul yine olmaz.
  - **Başlatma kapısı (inceleme sonrası).** Pacer token'ı ile gerçek HTTP başlangıcı arasında goroutine zamanlaması vardı ve 100/s'de hiç pay yoktu: compose varsayılanında (worker 100, provider 100) tek bir zamanlama oynaması 429'a ve hızın yarıya inmesine yol açabilirdi. Sender, isteği hazırladıktan sonra `Do`'dan hemen önce kanal başına bir kayan pencere kaydından (`ratelimit.Gate`) geçer: kaydedilen zamanlarda her `1s + 50ms` penceresinde en fazla `RATE_LIMIT_PER_CHANNEL`. Pacer hızı da `N / 1,05 s` olur. **Garanti kapının kaydettiği zamanlar içindir.** Provider'da ≤ N, ancak kapı→varış gecikmesi 50 ms'den az oynadığı sürece geçerlidir; mutlak değildir. Payın gerekçesi ve sınırları ARCHITECTURE §7.2'de. Alternatif: yalnızca hızı 99/s yapmak (~10 ms tolerans, normal zamanlamayı zar zor karşılar, goroutine birikmesine karşı kesin sınır vermez), reddedildi. Bedel: N=100'de en fazla ~95,2/s.
  - Lock bağlantısının `application_name`'i worker kimliğini taşır. Sabit aralıklar (claim yoklaması 500 ms, lock yeniden deneme 2s, devir payı 1s, sweeper 10s, tamamlayıcı 5s) config değil koddadır, testlerde enjekte edilir.

## D-11 — Retry sınırları

- **Karar:**
  - `attempt_count`: 429 dahil bütün denemeler. **Kesin üst sınır 8**, DB'de `CHECK` ile de korunur.
  - `throttle_count`: 429 alt sayacı, gözlem ve `final_reason` için.
  - `error_count`: 5xx, timeout, bağlantı ve lease kaybı. Üst sınır 5.
  - Backoff: full jitter, 1s taban, 60s tavan.
  - 429 bekleme süresi `min(max(Retry-After, backoff), 300s)`.
  - Her mesajın `deadline_at = approved_at + 30m` süresi vardır. Süre dolduğunda gönderilemeyen mesaj `status='failed'`, `final_reason='retry_deadline_exceeded'` olur. Bu nedenin uygulandığı üç yer: sonuç tx'i, pre-send tx'i ve 10 saniyede bir çalışan deadline sweeper. Sweeper hiç claim edilmeyen satırları da kapatır. Son hata (`last_error_code`) korunur.
  - Dashboard'da `failed` sayısı `final_reason` kırılımıyla gösterilir. `retry_deadline_exceeded` ayrı etiket ve renkle sunulur, "hiç denenmedi" (`attempt_count = 0`) alt sayısı ve filtrelenmiş liste bağlantısıyla birlikte.
  - `final_reason` kodları küçük harf snake_case'tir ve DB'de `CHECK` listesiyle sınırlıdır.
  - İptal edilmiş kampanyanın mesajları için retry planlanmaz.
- **Alternatifler:**
  - 429'u toplam bütçe dışında tutmak: sonsuz döngü riski.
  - `Retry-After`'a sınırsız uymak: mesaj saatler sonra gidebilir.
  - Uzun `Retry-After`'da hemen fail etmek: kısa süreli yoğunlukta gereksiz kayıp.
- **Gerekçe:** Her mesaj sonlu sayıda denemeyle ve sonlu bir sürede terminal duruma ulaşır. Pazarlama mesajının geç gitmesi gitmemesinden kötü olabilir (ör. biten indirim).
- **Sonuçlar:** Sınırlar config ile ayarlanabilir. `Retry-After` sınırının aşıldığı metrikle görünür olur.

## D-12 — Idempotency: delivery kimliği = key, provider kaydı kabul tx'inde

- **Karar:** `deliveries.id` her denemede değiştirilmeden `Idempotency-Key` olarak gönderilir. Payload snapshot'tan geldiği için her denemede aynıdır. Mock provider idempotency kaydını, mesajı **kabul ettiği transaction'ın içinde** `INSERT ... ON CONFLICT DO NOTHING` ile yazar. Yalnızca nihai sonuçlar kaydedilir (200 kabul, 400 kalıcı ret). Tekrar istek kaydedilen ilk yanıtı birebir ve `Idempotent-Replay: true` ile döner. Aynı key ile farklı payload gelirse 422 döner. Eşzamanlı aynı key, unique index beklemesiyle sıraya girer, ayrı bir "processing" durumu yoktur. Ön-kabul hataları (429, 5xx) kaydedilmez, çünkü "işlenmedi" anlamına gelirler.
- **Alternatifler:**
  - Kaydı kabulden sonra ayrı yazmak: arada çökme olursa duplicate.
  - In-memory dedup: provider yeniden başlayınca kaybolur.
  - Geçici hataları da kaydetmek: retry'lar sonsuza kadar aynı 5xx'i alır.
  - At-most-once: mesaj kaybı.
- **Gerekçe:** At-least-once deneme ve idempotent alıcı birleşince fiilen tek gönderim elde edilir. Kabul ile kayıt aynı commit'te olduğu için arada tutarsız bir durum oluşamaz.
- **Doğrulama:** `tests/e2e` (ARCHITECTURE §7.8, Faz 7): kabul edildikten sonra yanıtı kaybolan istek, ardından SIGKILL ile çöken worker sürecinden sonraki lease devri, eşzamanlı aynı key (`ack_loss_test.go`) ve 2.000 mesajlık chaos koşusu (`bulk_test.go`). Hepsinde provider'da key başına tek kabul olduğu assert edilir.
- **Sınır:** Garanti provider'ın idempotency desteğine dayanır. Desteklemeyen provider için kanal bazında at-most-once modu gerekir (MVP dışı).
- **Faz 3'te eklenenler (aynı kararın uygulaması, bkz. ARCHITECTURE §7.8 ve §10):**
  - **Payload hash yalnızca provider tarafındadır.** İstemciden hash (`X-Payload-Hash`) kabul edilmez. Provider ayrıştırıp doğruladığı isteği kanonik JSON'a çevirir (`channel, to, subject, body, sms_encoding`) ve SHA-256 alır; alan sırası ve boşluk sonucu değiştirmez. Worker hash göndermez. Önceki metin worker'ın bu header'ı göndereceğini söylüyordu; kaldırıldı, çünkü istemcinin hash'ine güvenmek idempotency çakışma tespitini istemcinin dürüstlüğüne bağlardı.
  - **Replay kontrolü rate limit ve chaos'tan önce yapılır.** Daha önce kabul edilmiş aynı isteğin tekrarı yeni bir gönderim değildir, bu yüzden pencereyi tüketmez ve 429/5xx almaz. Önceki sıralama (limit, chaos, sonra kayıt) replay'i de sınırlıyordu. Eşzamanlı kopyalar süreç içinde anahtar başına kilitle sıraya girer; birden çok süreçte DB çakışması karar verir ve kaybeden aldığı pencere slotunu iade eder.
  - **Kalıcı payload reddi de kaydedilir** (`INVALID_RECIPIENT` gibi 400'ler); bozuk istek (key yok, gövde ayrıştırılamıyor) kaydedilmez, çünkü kanonik payload kurulamaz.
  - **Chaos determinizmi key bazlıdır:** karar `(seed, key, o key için istek numarası)` fonksiyonudur, paylaşılan rastgele akış yoktur; eşzamanlılık sonucu değiştirmez.
- **Tek instance (bilinçli MVP sınırı):** Mock provider tek süreçtir; kayan pencere ve sayaçlar bellektedir, rate limiter PostgreSQL'e taşınmadı. Kanal başına 100/s garantisi gönderen tarafta (D-10: kanal başına advisory lock + tek pacer) verilir; provider penceresi bunu sınayan bağımsız bir kontroldür ve yalnızca tek instance'ta anlamlıdır.
- **Sonuç:** Pencere yalnızca gerçekten yeni olan istekleri sayar; bir aynı-key kopyası yoğun anda 429 almaz (tek süreçte).

## D-13 — Readiness ile gönderim sağlığı ayrı

- **Karar:**
  - `/healthz`: liveness.
  - `/readyz` (api): DB, migration ve LLM konfigürasyonu. Provider'a bakılmaz.
  - `/readyz` (worker): DB ve dispatcher döngüleri.
  - `/api/v1/health/delivery`: gerçek denemelerden kanal sağlığı ve lock sahibi.
- **Gerekçe:** Provider çökmesi API'yi trafikten çıkarmamalı. Sentetik istek atılmaz, rate limit bütçesi tüketilmez.

## D-14 — SSE

- **Gerekçe:** Akış tek yönlü, düz HTTP üzerinden çalışır, LLM stream'i ve dashboard aynı mekanizmayı kullanır. İçerik üretimi POST olduğu için `fetch` + `ReadableStream` kullanılır.

## D-15 — Kapsam

- **Karar:** CI (GitHub Actions) MVP'de ve Faz 0'dan itibaren gerçek kontrolleri çalıştırıyor:
  - Go: `go build`, `go vet`, `golangci-lint`, `go test -race`.
  - Frontend: `npm ci`, `eslint`, `vue-tsc`, `vitest run`, `vite build`.
  - `docker compose config` ve image build'leri.

  Testi olmayan paketler CI özetinde açıkça "test yok" olarak listelenir. Kapsamı şişirmek için boş testler yazılmaz.

  Zamanlanmış gönderim, A/B varyantları ve dile göre içerik kapsam dışında.
- **Yerel araç zinciri:** `make` hedefleri yerel `go` veya uygun `node` sürümü yoksa aynı sürümlü Docker image'larına düşer. Değerlendirici yalnızca Docker ile `make test` çalıştırabilir. `make test` entegrasyon testlerini de içerir; compose Postgres'ini kendisi başlatır.

## D-16 — Adres uygunluğu

- **Karar:** Segmente uyan her kullanıcı, her kanal için tam olarak bir kovaya düşer. Kontrol sırası: `no_consent` → `missing_address` (NULL/boş) → `invalid_address` (E.164 veya e-posta biçimi geçersiz) → `eligible`. Önizleme ve onay aynı sınıflandırma kodunu kullanır. Delivery yalnızca `eligible` için oluşturulur ve kova sayıları `campaigns.audience_breakdown` içinde saklanır.
- **Alternatifler:** Adresi eksik olanlara delivery oluşturup provider'ın 400 dönmesini beklemek. Gereksiz trafik ve bozuk metrikler üretir.
- **Gerekçe:** Pazarlamacı kitlenin neden küçüldüğünü görmeli: izin eksikliği ile veri kalitesi sorunu farklı aksiyonlar gerektirir.
- **Sonuçlar:** Seed bilinçli olarak eksik ve hatalı adresler üretir.

## D-17 — `leased` ile `in_flight` ayrımı

- **Karar:** Claim satırı `leased` yapar. Pre-send transaction'ı satırı `in_flight` yapıp `attempt_count`'u artırır ve commit eder. **`attempt_count`'un tanımı "provider'a gönderim için başlatılmış deneme" sayısıdır**, provider'a ulaşmış istek sayısı değildir. Lease'i dolan bir `leased` satır sayaç tüketmeden tekrar claim edilir. Lease'i dolan bir `in_flight` satır belirsiz bir deneme sayılır (`error_count++`, deneme kaydı `lease_expired`) ve aynı key ile tekrar denenir.
- **Sınır (açıkça kabul edilen):** Pre-send commit'inden sonra ve HTTP isteğinden önce worker çökerse sayaç artmış olur, ama istek provider'a hiç ulaşmamıştır. Sistem "provider'a ulaşmayan istek sayaç tüketmez" **iddiasında bulunmaz**. Bağlantı kurulamayan istekler de sayaç tüketir. Verilen garanti şudur: pre-send commit'inden önce sayaç tüketilmez ve sayaç gerçek istek sayısının altına hiç düşmez (`provider_requests ≤ attempt_count`). Bu sayede üst sınır güvenli tarafta kalır.
- **Alternatifler:**
  - Sayacı HTTP yanıtından sonra artırmak: çökme durumunda gerçek istekler sayılmaz, üst sınır aşılabilir.
  - Sayacı claim'de artırmak: lock kaybı ve shutdown hiç başlatılmamış denemeleri cezalandırır.
- **Gerekçe:** Garanti yönü güvenli taraf olarak seçildi: fazla saymak yalnızca nadir bir çökme durumunda bir deneme hakkı kaybettirir. Eksik saymak ise üst sınırın delinmesine yol açar.
- **Faz 4 eki:** Süreç yaşarken (graceful shutdown veya lock kaybı) pre-send'i commit edilmiş ama HTTP'si başlamamış deneme **kesin olarak** bilinir, çünkü HTTP'yi yalnızca dispatch goroutine'i başlatır. Bu durumda deneme geri alınır (açık deneme kaydı silinir, `attempt_count` bir azalır, satır yeniden claim edilebilir). Bu eksik sayma değildir: istek hiç başlamadı. Fazla sayma yalnızca gerçekten ayırt edilemeyen durumda (süreç çökmesi) kalır. İlk uygulama bu satırın lease'ini sona erdirip belirsiz saydırıyordu; shutdown testi her seferinde gereksiz bir `in_flight` satırı bıraktığı için değiştirildi.
- **İnceleme sonrası:** "Başlamadı" artık çağrı yerine güvenilerek değil, **tek kullanımlık bir rezervasyonla** zorlanır: pre-send `Reservation` döner; istek yalnızca `Start()` CAS'ı kazanırsa gönderilir, geri alma yalnızca `Undo()` CAS'ı kazanırsa yapılır. Başlamış bir rezervasyon geri alınamaz (`ErrAlreadyStarted`), ikinci geri alma reddedilir. Geri alma transaction'ı `lease_token`, `status='in_flight'` ve `attempt_count` ile korunur; açık deneme kaydından **tam olarak bir** satır silinmezse rollback olur (sayaç ile kayıtlar ayrışmasın diye). Kampanya bu arada iptal edildiyse satır `cancelled/campaign_cancelled` olur. Pre-send hata verirse satır `ReleaseAfterFailedPreSend` ile hemen bırakılır (commit olmuşsa deneme geri alınır). `delivery_attempts` bu nedenle tamamen eklemeli bir log değildir: hiç başlamamış bir denemenin kaydı silinir ve numarası bir sonraki denemede yeniden kullanılır.

## D-18 — Kampanya iptali

- **Karar:** İptal tek transaction'dır. Kampanya `cancelled` olur, `pending`, `retry_scheduled` ve `leased` satırlar `cancelled` olur (`lease_token` sıfırlanır). Uçuştaki (`in_flight`) istekler gerçek sonucu yazar, ama retry planlanmaz. Worker'ı ölmüş `in_flight` satırlar `CANCELLED_OUTCOME_UNKNOWN` olarak kapatılır ve ayrıca raporlanır.
- **Alternatifler:**
  - Uçuştaki istekleri iptal etmek: mümkün değil, istek zaten yolda.
  - Belirsiz satırları iptalden sonra aynı key ile tekrar denemek: daha önce gitmemişse iptalden sonra gönderim olur, bu yüzden reddedildi.
- **Gerekçe:** İptalden sonra **yeni** gönderim başlamaz. Zaten yolda olanların sonucu dürüstçe raporlanır.
- **Faz 4 netleştirmesi:** Uçuştaki isteğin sonucu iptal edilmiş kampanyada şöyle yazılır: başarılı/replay → `sent`; kalıcı ret → `failed/rejected`; 429 veya retryable → `cancelled/campaign_cancelled`; **belirsiz** (timeout, yanıt öncesi kopma) → `cancelled/cancelled_outcome_unknown`, retry yok. Kampanya tamamlayıcı iptal edilmiş kampanyaları `completed` yapmaz. Sınır: pre-send ile HTTP arasındaki pacer/kapı beklemesinde (normalde bir pacer aralığı, en fazla `ReservationTTL`) gelen iptal o isteği durduramaz (D-09). İnceleme sonrası: bu beklemede iptal + shutdown/lock kaybı birlikte olursa satır artık `pending`'e dönmez, `cancelled/campaign_cancelled` olur.
- **Faz 9 sonrası gözlem: iptal transaction'ı sırasındaki yarış (2026-12-06).** Tam `docker compose` stack'inde (mock model, chaos kapalı) 6.317 teslimlik bir kampanya onaydan ~2,3 sn sonra iptal edildi. Sonuç: 6.145 satır `cancelled/campaign_cancelled`, 172 satır `sent`. Bunlardan 36 mesajın `sent_at`'i `cancelled_at`'ten sonra (29 SMS, 7 e-posta); 34 denemenin pre-send'i (`delivery_attempts.started_at`) `cancelled_at`'ten sonra başlamış: SMS'te en fazla 304 ms, e-postada 58 ms. Her iki zaman damgası da transaction başlangıcının `now()` değeridir, commit anı değildir. Çift gönderim, consent ihlali veya tutarsız satır yoktu.
  - **Mekanizma (koddan çıkarım; iptal transaction'ının süresi ölçülmedi):** İptal `READ COMMITTED` altında kampanya satırını ve ardından binlerce `deliveries` satırını tek transaction'da günceller. Commit edene kadar pre-send transaction'ları kampanyayı hâlâ `sending` görür. Pre-send, iptalin henüz dokunmadığı bir satırı `FOR UPDATE OF d` ile önce kilitlerse satırı `in_flight` yapıp commit eder. İptalin `UPDATE`'i o satıra gelince koşulu yeniden değerlendirir, satır artık `in_flight` olduğu için atlar. Bu yüzden iptalden sonra gidebilen istekler yalnızca pacer/kapı beklemesindekiler değildir; **iptal transaction'ı sürdüğü sürece commit edilen pre-send'ler** de gider. Pencere, iptal edilen satır sayısıyla büyür.
  - **Karar değişmedi:** Bu satırlar uçuştaki istek sayılır, gerçek sonuçlarını yazar ve D-18'in "uçuştakiler sonucunu yazar" kuralına uyar. "İptalden sonra yeni gönderim başlamaz" gerekçesi, iptalin commit anından itibaren geçerlidir, isteğin geldiği andan değil.
  - **Olası düzeltme (uygulanmadı):** Pre-send kampanya satırını `FOR SHARE OF c` ile de kilitlerse, iptal transaction'ının commit'ini bekler ve `READ COMMITTED` altında yeniden okuduğu satırda `cancelled` görür. Bedeli: pre-send'ler süren bir iptal veya onay transaction'ının sonunu bekler. Test edilmedi.

## D-19 — Segment AST biçimi, doğrulama şiddeti ve Go/SQL eşdeğerliği

- **Karar:**
  - Segment tek tip bir düğüm ağacıdır (`and`/`or` grupları, `city`/`language`/olay koşulları). Ayrıntılı şema ARCHITECTURE §8'dedir. Düşük seviyeli sınırlar: derinlik ≤4, koşul ≤12, `within_days` 1–365, bir koşulda ≤20 değer.
  - Derleyici AST'yi yeniden doğrular ve referans zamanını (`Now`) parametre olarak alır; böylece önizleme ve onay aynı pencereyi kullanır.
  - İçerik doğrulamada, şablon aşamasında **kesin** ihlal hata, **yalnızca bazı alıcılar için olası** ihlal uyarıdır. Bağlayıcı karar render edilmiş metinde verilir.
  - SQL tarafı boşluk kırpmayı `btrim(x, contact.TrimCutset)` ile, e-posta deseni de düz yazılmış boşluk karakterleriyle yapar; Go ve SQL aynı adresleri aynı kovaya koyar.
- **Alternatifler:**
  - Şablon aşamasında en kötü durumu her zaman hata saymak: UCS-2 en kötü durumu 70 birim olduğundan, Türkçe adı olan alıcılar yüzünden neredeyse her SMS şablonu daha yazılırken reddedilirdi.
  - Şablon aşamasında hiç uzunluk denetimi yapmamak: pazarlamacı sorunu ancak onayda, bütün kitle render edilince görürdü.
  - Brief'teki kodu alt dizgi olarak aramak: brief'te `SEPET300` varken `SEPET30` kabul ediliyordu. Tam kod eşleşmesine geçildi.
  - Harf+rakam içeren her büyük harfli ifadeyi kupon saymak: `100TL`, `50GB`, `A101` gibi sıradan ifadeleri reddediyordu; bu ifadeler artık hata değil, belirsiz olanlar yalnızca uyarı.
  - `btrim`'i parametresiz bırakmak: sekme veya NBSP ile çevrili adresler Go'da `eligible`, SQL'de `invalid_address` olurdu.
  - Desende `[[:space:]]` kullanmak: Go'da ASCII, Postgres'te locale'e bağlı (testte U+3000 ile farkı yakalandı).
- **Gerekçe:** Önizlemede gösterilen sayı ile onayda oluşan delivery sayısının aynı kuraldan çıkması, ve kullanıcıya gereksiz yere engel çıkarmadan erken uyarı vermesi.
- **Sonuçlar:**
  - Uyarılar onayı engellemez; onayda yine de bir alıcının metni sınırı aşarsa onay `RECIPIENT_LIMIT_EXCEEDED` ile geri alınır (§6 adım 4). Bu sert davranışın yumuşatılması (ör. uzun alıcıyı atlamak) açık soru olarak aşağıdadır.
  - Şablon aşamasındaki uzunluk tahmini değişken değerlerini karakter başına 1 birim sayar; extension karakteri içeren değerler yalnızca render sonrası kesin kontrolde yakalanır. Bu yüzden Faz 6'da onay transaction'ı, transaction içinde seçtiği gerçek alıcılar üzerinde kesin kontrolü **zorunlu** olarak çalıştırır. Faz 2'deki seed testi (`TestRecipientsRenderValidate_OnSeedData`) bunun yerine geçmez.
  - Tipografik noktalama (`’ “ ” – — …`, NBSP) metni sessizce UCS-2'ye çevirdiği için ayrı bir uyarıyla ve karakter adıyla bildirilir.
  - URL ve kupon denetimi bir uydurma-önleme emniyetidir: şemalı ve `www` bağlantılar her zaman, şemasız alan adları yalnızca listedeki uzantılarla yakalanır; e-posta adresleri bağlantı sayılmaz; brief'teki yalnız-alan-adı bağlantısı o alan adının her yoluna, yol içeren bağlantı yalnızca o yola (sorgu ve fragment serbest) izin verir. Açık kupon ifadeleri (kapalı işaret kelimesi listesi + tam kod eşleşmesi) hata, belirsiz harf+rakam ifadeleri uyarıdır. Sınırlar ARCHITECTURE §8'de listelidir.
  - Sıfır genişlikli karakterler (`U+200B`, `U+2060`, `U+FEFF`) boşluk sayılmaz; bu bilinçli ve testle sabittir, kapsam genişletilmedi.

## D-20 — LLM katmanı: Backend / Engine ayrımı, `llm_calls` verisinin üretimi ve onarım kuralları

- **Karar:**
  - `llm.Backend` tek bir model çağrısı yapar (anthropic, mock). `llm.Engine` `Provider` arayüzünü gerçekler: ayrıştırma, anlamsal doğrulama ve onarım döngüsü Engine'dedir. Mock da aynı Engine'den geçer; testlerde gerçek doğrulama ve onarım çalışır.
  - Her çağrı **zorunlu tek tool** ile yapılır (`tool_choice`). Tool şeması yalnızca biçimi sabitler (gevşek, özyinelemesiz); anlam `segment.ValidateProposal` ve `content.ValidateSMS/ValidateEmail` ile denetlenir.
  - Onarım: ilk çağrı + en fazla `LLM_MAX_REPAIR_ATTEMPTS` (2) tur, yani en çok 3 model çağrısı. Önceki cevap `tool_use`, hata listesi `is_error` tool sonucu olarak modele geri verilir. **Yalnızca doğrulama hatası ve bozuk/şemaya uymayan JSON onarım nedenidir.** Zaman aşımı, ağ/API hatası, kesilen çıktı (`max_tokens`), tool çağrısı olmaması ve stream hatası onarım turu açmaz, hata olarak döner. İçerikte yalnızca **hata** onarım başlatır, uyarı başlatmaz.
  - Onarım tükenince sonuç hatalarla birlikte **hata olmadan** döner (`Valid() == false`); kullanıcı elle düzenler.
  - **Zaman aşımı çağrı başınadır** (`LLM_TIMEOUT`), bütün döngü için değil. Çağıranın `ctx` iptali zaman aşımı sayılmaz.
  - SDK'nın kendi yeniden denemesi kapalıdır (`WithMaxRetries(0)`); aksi halde gecikme ve maliyet deneme kayıtlarından saklanırdı.
  - Faz 5 veritabanına yazmaz. Her model çağrısı `Usage.Attempts` içinde (ham çıktı, hatalar, token, gecikme, sonuç) döner; **`llm_calls` satırlarını Faz 6'daki kampanya servisi yazar**, deneme başına bir satır.
  - Segment hataları çağıran için segment köküne göre (`$.children[0]…`), modele giden geri bildirimde ve `Attempt.Issues` içinde tool girdisine göre (`$.segment.children[0]…`) yazılır.
- **Alternatifler:** Doğrulamayı her backend'e yazmak (mock gerçeği test etmezdi); Provider içinde DB'ye yazmak (Faz 5 kapsamı dışı, test için DB gerektirirdi); stream'siz içerik çağrısı (UI'da bekleme).
- **Gerekçe:** Güvenlik ve doğruluk kuralları tek yerde ve sağlayıcıdan bağımsız; mock ile gerçek yol aynı kodu çalıştırır.
- **Sonuçlar:** Doğrulanamayan şey: gerçek Claude API ile canlı davranış (anahtar yok, hiç çağrılmadı). SDK sürümü `anthropic-sdk-go v1.84.0`, SSE ayrıştırması kayıtlı fixture ve `httptest` ile sınandı.

## D-21 — Kampanya servisi, API sınırları, sağlık ve metrikler

- **Karar:**
  - `campaign.Service` HTTP'den bağımsızdır ve tipli hata kodları döner (`NOT_FOUND`, `BAD_REQUEST`, `INVALID_STATE`, `VERSION_MISMATCH`, `ALREADY_APPROVED`, `VALIDATION_FAILED`, `RECIPIENT_LIMIT_EXCEEDED`, `EMPTY_AUDIENCE`, `LLM_FAILED`, `LLM_TIMEOUT`); `httpapi` bunları durum koduna çevirir. 500 yanıtı ayrıntı sızdırmaz.
  - Onay tek transaction'dır: `REPEATABLE READ`, 40001'de yeniden deneme, kampanya satırı `FOR UPDATE`, aynı versiyonlarla tekrar çağrı idempotent yanıt, seçilen gerçek alıcılar üzerinde render + kesin doğrulama (D-19), tek ihlalde tüm kampanya reddi, `deliveries` toplu yazımı. Geçersiz LLM önerisi kaydedilmez, kullanıcıya döner.
  - Her model denemesi bir `llm_calls` satırıdır (D-20).
  - **Kimlik doğrulama yoktur** (vaka çalışması kapsamı, kullanıcı onayı). README'de API'nin demo amaçlı olduğu, kimlik doğrulama içermediği, gerçek kullanıcı verisi veya gerçek mesaj gönderimi için tasarlanmadığı açıkça belirtilecek (Faz 9).
  - Sağlık: `/readyz` veritabanı, migration sürümü ve LLM yapılandırmasına bakar, provider'a bakmaz (D-13). Delivery health ayrı bir uç noktadır ve kayıtlı denemelerden hesaplanır. Worker `/readyz` dispatcher döngülerinin canlılığına bakar.
  - Metrikler için `prometheus/client_golang` eklendi (kullanıcı onayı). Teslimat sayaçları ve kuyruk derinliği veritabanından okunur; dispatcher içi metrikler `dispatch.Observer` kancalarıyla gelir (varsayılan no-op).
- **Alternatifler:** Elle yazılmış metin formatı (hata riski); metrikleri yalnızca süreç içi sayaçlarla tutmak (yeniden başlatmada ve çok süreçte yanlış); onayı arka plan job'ı yapmak (açık sorular).
- **Sonuçlar:** Eşzamanlı onayın doğruluğu satır kilidine bağlı değildir: REPEATABLE READ, aynı transaction içindeki son `UPDATE campaigns` (ilk güncelleyen kazanır, diğerleri 40001) ve `ON CONFLICT DO NOTHING` ile benzersiz anahtar bunu sağlar. Kilit kimin kazandığını (onay, eşzamanlı düzenlemeye karşı), boşa render'ı ve retry tükenmesini belirler; yeri `TestApprove_LocksTheCampaignBeforeDoingAnyWork` ile doğrulanır (mutasyonla sınandı). `unsupported_criteria` saklanmaz. Gerçek Claude API ile doğrulanmadı.

## D-22 — Frontend: gezinti, birim sayacı, SSE ve başarısızlık kırılımı

- **Karar:**
  - **Yeni bağımlılık yok.** Gezinti vue-router yerine Pinia'daki adım durumu ve `#/campaigns/<id>/<adım>` biçiminde bir hash adresiyle yapılır (`web/src/workflow.ts`). Hangi adımın açılabileceği kampanya durumundan türetilir (§5): içerik için kayıtlı segment, onay için kayıtlı içerik, izleme için onay gerekir. Sayfa yenilenince kampanya ve adım korunur.
  - **Birim sayacı istemcide de vardır, ama yalnızca göstergedir.** `web/src/lib/smsUnits.ts`, `internal/content/sms.go` `Measure`'ın kopyasıdır ve kullanıcı yazarken GSM-7/UCS-2 ve birim gösterir; şablonda değişken başına 30 karakterlik en kötü durum tahmini ekler. Arayüzde "tahmini" diye etiketlenir. Bağlayıcı sayılar sunucunun önizlemesi (`content/preview`) ve onay transaction'ıdır (D-07, D-19).
  - **İki akış tek ayrıştırıcıdan geçer.** İçerik üretimi (POST) ve dashboard (GET) `fetch` + `ReadableStream` ile okunur (D-14); `EventSource` kullanılmaz. Akış başlamadan gelen hata normal JSON hatasıdır, akış içindeki hata `error` olayıdır. Dashboard akışı `end` gelmeden koparsa 1, 2, 5, 10 saniye aralıklarla yeniden bağlanır; bir `stats` olayı gelince aralık baştan başlar; `end` ve 404 sonrası bağlanmaz.
  - **Stream sırasında gösterilen metin yalnızca görüntüdür.** `delta` olaylarındaki yarım JSON'dan string alanlar çıkarılır (`web/src/lib/partialJson.ts`); `repair` metni sıfırlar. Kaydedilen ve doğrulanan içerik `done` olayındaki sonuçtur.
  - **Başarısızlık kırılımı kampanya genelidir.** API `failed_by_reason`'ı kanal başına değil kampanya toplamı olarak döner; arayüz de öyle gösterir. Süre aşımı ayrı kart ve renktedir, "hiç denenmedi" alt sayısıyla.
  - Onayda ekrandaki `segment_version` ve `content_version` gönderilir; `VERSION_MISMATCH` kampanyayı yeniden yükler. Onay yanıtındaki kova sayıları önizlemedekiyle karşılaştırılır, fark varsa gösterilir.
- **Alternatifler:** vue-router (ek bağımlılık, beş adımlık tek ekranlı akış için gereksiz); birim sayısını yalnızca kayıttan sonra sunucudan göstermek (kod tekrarı yok, ama yazarken geri bildirim de yok); sayacı her tuşta sunucuya sormak (yeni bir uç nokta gerektirir, Faz 8 dışında); dashboard için `EventSource` (iki ayrı SSE yolu, POST'u desteklemez); kanal başına kırılım için API'yi değiştirmek (backend değişikliği, Faz 8 dışında).
- **Sonuçlar / kabul edilen riskler:** Go ile TS sayaçları birbirinden ayrışabilir; iki taraf aynı sınır değerleriyle test edilir (`web/src/__tests__/smsUnits.spec.ts`), ama ortak bir fixture yoktur. `unsupported_criteria` sunucuda saklanmadığı için (D-21) yalnızca üretimden hemen sonra görünür, sayfa yenilenince kaybolur. Kimlik doğrulama yoktur (D-21); arayüz başlığında demo notu vardır.

---

## Doğrulanmamış varsayımlar

Kararların dayandığı ama test edilmemiş ya da edilemeyen noktalar. Ayrıntı ve test sonuçları: [`docs/PROGRESS.md`](docs/PROGRESS.md).

- **Gerçek Claude API (D-04, D-20):** Anthropic arka ucu yalnızca yerel bir test sunucusu ve kayıtlı bir SSE fixture'ı ile sınandı. Prompt'ların gerçek modeldeki davranışı, `tool_choice` ve Türkçe metin kalitesi doğrulanmadı.
- **Provider tarafında ≤100/s (D-10):** Gönderen taraftaki sınır kesindir. Provider'da da ≤100/s görülmesi, kapıdan varışa kadarki gecikmenin 50 ms'den az oynamasına bağlıdır. Ağ dalgalanması, CPU kısıtlaması ve VM duraklaması altında denenmedi.
- **Lock devri (D-10, D-17):** Eski sahip yalnızca canlı bir süreçken sınandı. Donmuş bir süreç, uzun bir GC duraklaması veya durmuş bir monotonik saat denenmedi. FIN'siz bir ağ kopması (~25 sn keepalive) da simüle edilmedi.
- **SSE ve proxy (D-14):** nginx arkasındaki SSE yalnızca elle bir duman testiyle denendi. Uzun bir model çağrısında proxy'nin boşta kalma timeout'u test edilmedi; akışta heartbeat yorumu yoktur.
- **Ölçek (D-02, D-08):** Onayın bellekte render edilmesi ve metriklerin her scrape'te veritabanından okunması binlerce alıcı için tasarlandı; yüz binler için ölçülmedi.

## Açık sorular / sonraya bırakılanlar

- Duraklat/devam ettir, başarısızları elle yeniden gönderme.
- Teslimat webhook'ları (`delivered`/`bounced`).
- Büyük kitlelerde onayın arka plan job'ına taşınması (`approving` durumu).
- Sessiz saatler, İYS gibi mevzuat kontrolleri.
- Idempotency desteği olmayan provider'lar için at-most-once modu.
- Onayda sınırı aşan tek bir alıcı yüzünden bütün kampanyanın reddedilmesi (D-19): alıcıyı atlayıp ayrıca raporlamak daha esnek olabilir, bu bir ürün kararı.
