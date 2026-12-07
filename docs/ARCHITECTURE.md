# Smart Campaign Composer — Mimari

> Durum: **v3, uygulandı (Faz 0–9)**. Uygulama sırasında yapılan değişiklikler ilgili bölümlerde "Faz N" notlarıyla işaretlidir. Kararların gerekçeleri için bkz. [`DECISIONS.md`](../DECISIONS.md). Uygulama sırası: [`DEVELOPMENT_PLAN.md`](DEVELOPMENT_PLAN.md).
> v2 değişiklikleri: değişmez onay snapshot'ı, adres uygunluğu, lease_token ile korunan gönderim öncesi kontrol, toplam deneme sınırı, provider idempotency transaction'ı, kanal başına advisory lock + pacer.
> v3 değişiklikleri: `attempt_count` = "başlatılmış deneme" (§7.3), trigger yalnızca payload alanlarını korur (§4.5), `retry_deadline_exceeded` nedeni ve dashboard ayrımı (§7.7, §10, §11), `final_reason` kodları küçük harf snake_case.

## 1. Amaç ve kapsam

Pazarlamacı doğal dilde bir kampanya isteği (brief) yazar. Sistem:

1. Claude ile brief'ten **segment kuralı** (JSON AST) üretir, backend doğrular, kitle sayısını gösterir.
2. Claude ile **SMS ve e-posta içeriğini** stream ederek üretir, backend doğrular.
3. Pazarlamacı önizler, düzenler, **onaylar**. Onay, alıcıları ve kişiselleştirilmiş içerikleri **değişmez bir snapshot** olarak dondurur.
4. Onaylanan kampanya PostgreSQL tabanlı kuyruk üzerinden **mock provider'a** gönderilir.
5. Gönderim durumu **canlı** izlenir.

**MVP'de:** yukarıdaki çekirdek akış, mock LLM, mock provider, seed, CI pipeline.
**Kapsam dışı:** zamanlanmış gönderim, A/B varyantları, dile göre içerik, auth/multi-tenancy, HTML e-posta editörü, teslimat webhook'ları (delivered/bounced), duraklat/devam, başarısızları elle yeniden gönderme, Redis.

## 2. Bileşenler

```
┌──────────────┐  REST + SSE    ┌───────────────────────────┐        ┌───────────────┐
│  web         │ ─────────────▶ │  api  (Go, cmd/api)       │ ─────▶ │ LLM Provider  │
│  Vue 3 + TS  │ ◀───────────── │  - kampanya / segment     │        │ anthropic|mock│
│  (nginx)     │                │  - içerik stream (SSE)    │        └───────────────┘
└──────────────┘                │  - onay / iptal tx        │
                                │  - dashboard stream       │
                                └────────────┬──────────────┘
                                             │
                                     ┌───────▼────────┐
                                     │  PostgreSQL    │  app DB (scc): users, consents, events,
                                     │                │  campaigns, deliveries (= kuyruk),
                                     │                │  delivery_attempts, llm_calls
                                     └───────▲────────┘
                                             │ pool: sonuç tx, bakım (sweeper, tamamlayıcı)
                                             │ ayrılmış conn (lock oturumu): advisory lock
                                             │   (sms), (email) + claim + pre-send (§7.1)
                                ┌────────────┴──────────────┐  HTTP + Idempotency-Key  ┌──────────────────┐
                                │  worker (Go, cmd/worker)  │ ───────────────────────▶ │  mock-provider   │
                                │  kanal başına dispatcher: │ ◀── 200/4xx/429/5xx ──── │  (Go)            │
                                │  lock → pacer(100/s,b=1)  │      / timeout           │  chaos + dedup   │
                                │  → kapı → sender havuzu   │                          │  provider DB     │
                                └───────────────────────────┘                          └──────────────────┘
```

| Servis | Sorumluluk |
|---|---|
| `web` | Vue 3 + Vite + TypeScript + Pinia SPA. nginx ile servis edilir, `/api` isteklerini `api`'ye proxy'ler. |
| `api` | REST API, LLM çağrıları, doğrulama, onay/iptal transaction'ları, SSE stream'leri. Durumsuz. |
| `worker` | Kanal başına dispatcher (advisory lock sahibi), pacer/limiter, gönderim öncesi kontrol, retry, lease geri kazanımı, kampanya tamamlanma tespiti. |
| `mock-provider` | `/sms/send`, `/email/send`. Chaos (hata, gecikme, 429, kabul-sonrası yanıt kaybı) üretir. Idempotency kaydını kabul transaction'ı içinde kalıcılaştırır. |
| `postgres` | İki veritabanı: `scc` (uygulama) ve `provider` (mock provider'ın kendi durumu). |
| `migrate` / `seed` | Tek seferlik job'lar: şema migration'ı (goose) ve deterministik seed (~5.000 kullanıcı). |

`api`, `worker`, `mockprovider` ve `seed` aynı Go modülünden derlenen ayrı binary'lerdir. Ortak kod `internal/` altında durur.

### Dizin yapısı

```
cmd/            api/ worker/ mockprovider/ migrate/ seed/
internal/
  config/       env okuma + fail-fast doğrulama
  contact/      telefon/e-posta geçerlilik desenleri (Go ve SQL'de aynı regex)
  seed/         deterministik sahte veri üretimi ve yükleme
  testutil/pgtest/  entegrasyon testleri için test başına izole, migrate edilmiş DB
  llm/          Provider interface, anthropic/, mock/, prompt'lar, tool şemaları, onarım döngüsü
  segment/      AST tipleri, validator, SQL derleyici, açıklama üretici
  audience/     uygunluk (consent/adres) sorgusu, önizleme sayıları
  content/      şablon parser'ı, render, SMS encoding/birim hesabı, validator
  campaign/     state machine, servis, onay ve iptal transaction'ları
  delivery/     claim, pre-send tx, sonuç tx, retry politikası, hata sınıflandırması
  dispatch/     advisory lock + heartbeat, lock oturumunda claim/pre-send, dispatch ve bakım döngüleri, provider istemcisi
  ratelimit/    kendi pacer'ımız ve başlatma kapısı (`Gate`), enjekte saat (sahte saatle test edilebilir)
  mockprovider/ handler'lar, idempotency store, chaos motoru
  store/        pgx repository'leri, tx yardımcıları
  httpapi/      handler'lar, SSE yardımcıları, hata modeli
  health/       liveness/readiness, gönderim sağlığı penceresi
migrations/     scc/  provider/
tests/e2e/      uçtan uca güvenilirlik testleri: gerçek api/worker/mock-provider binary'leri süreç olarak, test başına izole DB'ler
web/            Vue 3 SPA: src/api (istemci, SSE), src/lib (birim sayacı, etiketler), src/stores (Pinia), src/components (adım ekranları)
docs/
```

## 3. Konfigürasyon

| Değişken | Varsayılan | Açıklama |
|---|---|---|
| `LLM_PROVIDER` | **zorunlu** | `mock` veya `anthropic`. Başka bir değerde süreç başlamaz. |
| `ANTHROPIC_API_KEY` | — | `LLM_PROVIDER=anthropic` ise zorunlu. Yoksa açık hata verilir, **mock'a geçilmez**. |
| `LLM_MODEL` | `claude-sonnet-5-5` | |
| `LLM_TIMEOUT` | `60s` | |
| `LLM_MAX_REPAIR_ATTEMPTS` | `2` | |
| `DATABASE_URL` | — | |
| `PROVIDER_BASE_URL` | `http://mock-provider:8090` | |
| `RATE_LIMIT_PER_CHANNEL` | `100` | Mesaj/saniye. **Burst sabit 1.** |
| `DISPATCH_CONCURRENCY` | `32` | Kanal başına aynı anda uçuşta olabilecek en fazla istek. |
| `CLAIM_BATCH` | `50` | Bir claim'de lease alınan satır sayısı. |
| `SEND_TIMEOUT` | `5s` | Tek HTTP isteğinin timeout'u. |
| `LEASE_DURATION` | `30s` | `SEND_TIMEOUT` + batch tüketme süresinden çok büyük olmalı. |
| `MAX_ATTEMPTS_TOTAL` | `8` | **Kesin üst sınır.** 429 dahil, başlatılmış tüm gönderim denemeleri (tanım: §7.3). |
| `MAX_ERROR_ATTEMPTS` | `5` | 5xx, timeout, bağlantı hatası ve lease kaybı gibi 429 dışı başarısız denemeler. |
| `RETRY_BASE` / `RETRY_CAP` | `1s` / `60s` | Full-jitter exponential backoff. |
| `RETRY_AFTER_MAX` | `300s` | `Retry-After` için uygulanacak üst bekleme süresi. |
| `DELIVERY_DEADLINE` | `30m` | Onaydan itibaren bir mesajın gönderilebileceği süre. Aşılırsa `failed / retry_deadline_exceeded`. |
| `LOCK_HEARTBEAT_INTERVAL` | `2s` | Advisory lock bağlantısının yoklanma aralığı. |
| `LOCK_HEARTBEAT_TIMEOUT` | `1s` | Yoklama bu sürede yanıt vermezse dispatcher durur. |

Mock provider (`cmd/mockprovider`):

| Değişken | Varsayılan | Açıklama |
|---|---|---|
| `PROVIDER_DATABASE_URL` | **zorunlu** | `provider` veritabanı (idempotency kayıtları). |
| `PROVIDER_HTTP_ADDR` | `:8090` | |
| `PROVIDER_ADMIN` | `false` | `true` değilse `/admin/*` yolları `404` döner. |
| `PROVIDER_RATE_LIMIT` | `100` | Kanal başına kayan pencere (1 saniye) limiti, istek/saniye. En az 1. |
| `PROVIDER_RETRY_AFTER` | `1s` | 429 yanıtlarındaki `Retry-After` (tam saniyeye yukarı yuvarlanır). En az `1s`. |
| `CHAOS_SEED` | `1` | Chaos kararlarının tohumu. |
| `CHAOS_5XX_RATE`, `CHAOS_429_RATE`, `CHAOS_PERMANENT_RATE`, `CHAOS_DROP_AFTER_ACCEPT_RATE` | `0` | Her biri 0–1. Aynı isteğin **ayrışık** sonuçlarıdır, toplamı en çok 1 olmalı. |
| `LATENCY_MIN`, `LATENCY_MAX` | `0s` | Yeni bir isteğin işlenmeden önce beklediği süre aralığı (`MAX ≥ MIN`). |

## 4. Veri modeli

### 4.1 Müşteri verisi (seed)

```sql
cities (code text PRIMARY KEY, name text NOT NULL);

users (
  id          bigserial PRIMARY KEY,
  first_name  text NOT NULL,
  last_name   text NOT NULL,
  email       text,                 -- NULL / boş / hatalı olabilir (seed bilinçli üretir)
  phone       text,                 -- E.164 bekleniyor; NULL / boş / hatalı olabilir
  city_code   text NOT NULL REFERENCES cities(code),
  language    text NOT NULL DEFAULT 'tr',
  created_at  timestamptz NOT NULL,
  updated_at  timestamptz NOT NULL
);

user_consents (
  user_id     bigint NOT NULL REFERENCES users(id),
  channel     text   NOT NULL CHECK (channel IN ('sms','email')),
  status      text   NOT NULL CHECK (status IN ('granted','revoked')),
  updated_at  timestamptz NOT NULL,
  PRIMARY KEY (user_id, channel)
);                                  -- satır yok = izin yok

events (
  id          bigserial PRIMARY KEY,
  user_id     bigint NOT NULL REFERENCES users(id),
  type        text   NOT NULL CHECK (type IN ('cart_add','purchase','page_view')),
  amount      numeric(12,2),
  occurred_at timestamptz NOT NULL
);
CREATE INDEX ON events (type, occurred_at, user_id);
CREATE INDEX ON events (user_id, type, occurred_at);
```

### 4.2 Kanal uygunluğu (adres ve consent)

Segmente uyan her kullanıcı, **her kanal için** aşağıdaki kovalardan tam olarak birine düşer. Kontrol sırası tablodaki sırayla aynıdır:

| Kova | Koşul |
|---|---|
| `no_consent` | `user_consents` satırı yok veya `status <> 'granted'` |
| `missing_address` | İzin var, ama kanal adresi `NULL` veya boş (trim sonrası) |
| `invalid_address` | Adres var ama biçimi geçersiz (SMS: `^\+[1-9][0-9]{7,14}$`, e-posta: basit RFC-uyumlu desen) |
| `eligible` | Yukarıdakilerin hiçbiri değil |

Kovaların toplamı segmente uyan kişi sayısına eşittir. Bu sınıflandırma tek bir yerde tanımlıdır (`internal/audience`). Aynı SQL ifadesi hem önizlemede (`COUNT ... FILTER`) hem onayda (delivery oluşturma) kullanılır, böylece iki sayı aynı kurala göre hesaplanır. Regex'ler Go'da sabit olarak tutulur ve SQL'e parametre olarak geçer. Onayda **yalnızca `eligible`** kullanıcılar için delivery oluşturulur.

**Trim ve desen eşdeğerliği (Faz 2):** Go `strings.TrimSpace` bütün Unicode boşluklarını siler, SQL `btrim(x)` yalnızca boşluk karakterini. İkisini eşitlemek için SQL `btrim(x, contact.TrimCutset)` kullanır; `TrimCutset`, `unicode.IsSpace` kümesinin birebir kopyasıdır ve her Unicode kod noktası üzerinde test edilir. E-posta deseni de `[[:space:]]` yerine aynı karakterleri düz yazar, çünkü `[[:space:]]` Go'da yalnızca ASCII, Postgres'te locale'e bağlıdır (U+3000 içeren bir adres iki tarafta farklı sınıflanıyordu). `internal/audience` entegrasyon testleri bu eşdeğerliği her boşluk karakteri için doğrular.

**Sıfır genişlikli karakterler (teknik not):** `U+200B`, `U+2060` ve `U+FEFF` Unicode'da boşluk değildir (`unicode.IsSpace` false). Bu yüzden ne `TrimCutset` onları kırpar ne de desen onları boşluk sayar: içlerinde ya da sonlarında bu karakter olan e-posta adresi iki motorda da *geçerli*, telefon numarası iki motorda da *geçersiz* sınıflanır. Bu bilinçli ve testle sabitlenmiş davranıştır (`TestAddressWhitespaceParity`, `TestEmail`); "görünmez karakter içeren adresi geçersiz say" kapsamı genişletmesi yapılmadı.

**Tek tanım:** Kova kuralı `internal/audience` içinde yalnızca bir SQL ifadesi olarak yazılır. `Preview` (sayılar) ve `Recipients` (onay snapshot'ının alıcı listesi) bu ifadeyi paylaşır. `audience.Classify` aynı kuralın Go karşılığıdır ve yalnızca testlerde SQL'in doğruluğunu çapraz kontrol etmek için kullanılır.

### 4.3 Kampanya

```sql
campaigns (
  id                        uuid PRIMARY KEY,
  name                      text NOT NULL,
  brief                     text NOT NULL,
  status                    text NOT NULL,   -- draft|segment_ready|content_ready|sending|completed|cancelled
  channels                  text[] NOT NULL,

  segment                   jsonb,
  segment_explanation       text,
  segment_version           int NOT NULL DEFAULT 0,

  sms_body                  text,
  email_subject             text,
  email_body                text,
  content_version           int NOT NULL DEFAULT 0,

  approved_at               timestamptz,
  approved_segment_version  int,
  approved_content_version  int,
  approved_content_hash     text,
  audience_breakdown        jsonb,           -- onay anındaki kovalar (bkz. 4.2), kanal bazında
  cancelled_at              timestamptz,
  completed_at              timestamptz,
  created_at                timestamptz NOT NULL,
  updated_at                timestamptz NOT NULL
);

llm_calls (
  id uuid PRIMARY KEY, campaign_id uuid REFERENCES campaigns(id),
  kind text NOT NULL, provider text NOT NULL, model text, attempt int NOT NULL,
  outcome text NOT NULL, validation_errors jsonb, raw_output jsonb,
  input_tokens int, output_tokens int, latency_ms int, created_at timestamptz NOT NULL
);
```

### 4.4 Gönderim (kuyruk)

```sql
deliveries (
  -- ── Snapshot (onayda yazılır, bir daha DEĞİŞMEZ) ──────────────────────────
  id                  uuid PRIMARY KEY,         -- aynı zamanda provider Idempotency-Key'i
  campaign_id         uuid   NOT NULL REFERENCES campaigns(id) ON DELETE RESTRICT,
  user_id             bigint NOT NULL REFERENCES users(id)     ON DELETE RESTRICT,
  channel             text   NOT NULL,
  recipient           text   NOT NULL,          -- onay anındaki telefon / e-posta
  subject             text,                     -- render edilmiş (e-posta)
  body                text   NOT NULL,          -- render edilmiş, doğrulanmış nihai içerik
  sms_encoding        text,                     -- 'GSM7' | 'UCS2'
  sms_units           int,
  personalization     jsonb  NOT NULL,          -- render'da kullanılan değerler: {first_name, last_name, city}
  payload_hash        text   NOT NULL,          -- sha256(channel|recipient|subject|body)

  -- ── Gönderim durumu (değişebilir) ─────────────────────────────────────────
  status              text   NOT NULL,          -- pending|leased|in_flight|retry_scheduled|sent|failed|skipped|cancelled
  attempt_count       int    NOT NULL DEFAULT 0,  -- BAŞLATILMIŞ gönderim denemeleri (pre-send commit'inde artar; 429 dahil) — §7.3
  error_count         int    NOT NULL DEFAULT 0,  -- 429 dışı başarısız/belirsiz denemeler
  throttle_count      int    NOT NULL DEFAULT 0,  -- 429 sayısı (attempt_count'un alt kümesi)
  next_attempt_at     timestamptz NOT NULL,
  deadline_at         timestamptz NOT NULL,     -- approved_at + DELIVERY_DEADLINE
  locked_by           text,
  locked_until        timestamptz,
  lease_token         uuid,
  provider_message_id text,
  final_reason        text,                     -- terminal durumun nedeni; aşağıdaki CHECK listesi
  last_error_code     text,                     -- son provider/ağ hatası (ör. http_503, timeout)
  last_error          text,
  sent_at             timestamptz,
  created_at          timestamptz NOT NULL,
  updated_at          timestamptz NOT NULL,

  UNIQUE (campaign_id, user_id, channel),
  CHECK (attempt_count <= 8),                   -- MAX_ATTEMPTS_TOTAL ile senkron, son savunma hattı
  CHECK (final_reason IS NULL OR final_reason IN (
    'sent', 'rejected', 'consent_revoked', 'campaign_cancelled', 'cancelled_outcome_unknown',
    'attempts_exhausted', 'throttle_exhausted', 'retries_exhausted', 'retry_deadline_exceeded')),
  CHECK ((status IN ('sent','failed','skipped','cancelled')) = (final_reason IS NOT NULL))
);
CREATE INDEX deliveries_claim_idx ON deliveries (channel, next_attempt_at)
  WHERE status IN ('pending','retry_scheduled','leased','in_flight');
CREATE INDEX ON deliveries (campaign_id, status);

delivery_attempts (
  id bigserial PRIMARY KEY,
  delivery_id uuid NOT NULL REFERENCES deliveries(id),
  attempt_no int NOT NULL, lease_token uuid NOT NULL,
  started_at timestamptz NOT NULL, finished_at timestamptz,
  outcome text,        -- sent|replayed|permanent|throttled|retryable|ambiguous|lease_expired
  http_status int, error text, latency_ms int,
  UNIQUE (delivery_id, attempt_no)
);
```

### 4.5 Onay snapshot'ının değişmezliği

Amaç: onaylanan alıcılar ve kişiselleştirilmiş içerik, kullanıcı ya da segment verisi sonradan değişse bile **aynen** gönderilsin.

1. **Kopyalama, referans değil.** Gönderim için gereken her şey (adres, render edilmiş konu/gövde, encoding/birim, kişiselleştirmede kullanılan değerler) onay anında `deliveries` satırına **kopyalanır**. Worker gönderim yaparken `users`, `campaigns.segment` veya şablon kolonlarını **hiç okumaz**. `users`'a yalnızca consent için bakılır; bu bilinçli olarak canlı tutulan tek veridir (bkz. 7.4).
2. **DB seviyesinde değişmezlik.** `deliveries` üzerinde bir `BEFORE UPDATE` trigger'ı **yalnızca** açıkça listelenen payload kolonlarını korur: `id, campaign_id, user_id, channel, recipient, subject, body, sms_encoding, sms_units, personalization, payload_hash, deadline_at, created_at`. Bu kolonlardan biri değişirse (`OLD.x IS DISTINCT FROM NEW.x`) exception fırlatır (`SQLSTATE 'P0001'`, mesaj: `deliveries snapshot column <x> is immutable`). Uygulamada bir hata olsa bile snapshot bozulamaz.
   - **Operasyonel kolonlar serbesttir:** `status, attempt_count, error_count, throttle_count, next_attempt_at, locked_by, locked_until, lease_token, provider_message_id, final_reason, last_error_code, last_error, sent_at, updated_at`. Worker akışının bunları güncellemesi trigger'a takılmaz.
   - Trigger "her şey yasak, şunlar serbest" yerine "şunlar yasak" mantığıyla yazılır. Böylece ileride eklenen operasyonel bir kolon trigger'ı değiştirmeden güncellenebilir. Bunun riski (yeni bir payload kolonunun listeye eklenmeyi unutulması), aşağıdaki testin bütün kolonları `information_schema`'dan okuyup her birinin iki listeden birinde olmasını zorunlu tutmasıyla kapatılır.
   - **Doğrulama:** `internal/store/snapshot_trigger_test.go` (Faz 1, gerçek Postgres, migration sonrası):
     1. Bir delivery oluşturulur ve gerçek worker akışı sırasıyla uygulanır: `pending→leased→in_flight→retry_scheduled→leased→in_flight→sent`. Her adımda `status, attempt_count, error_count, throttle_count, next_attempt_at, lease_token, locked_*, provider_message_id, final_reason, last_error*, sent_at` güncellenir. **Hiçbiri hata vermez.**
     2. Her payload kolonu için ayrı bir `UPDATE` denenir. **Her biri `P0001` ile reddedilir** ve satır değişmeden kalır.
     3. Payload kolonunu kendi değerine eşitleyen `UPDATE` (değişiklik yok) hata vermez.
     4. Kolon kapsama kontrolü: tablodaki her kolon "payload" ya da "operasyonel" listelerinden tam olarak birinde olmalı. Listelenmemiş bir kolon testi düşürür.
3. **Kampanyanın onaylanmış tanımı da dondurulur.** `campaigns` üzerindeki trigger, `approved_at IS NOT NULL` olduktan sonra `segment`, `sms_body`, `email_subject`, `email_body`, `channels` ve `*_version` kolonlarının değişmesini engeller. API de 409 döner, trigger ikinci savunma hattıdır.
4. **Silme koruması.** `ON DELETE RESTRICT` sayesinde delivery'si olan kullanıcı veya kampanya silinemez. `deliveries` üzerindeki `BEFORE DELETE` trigger'ı (`deliveries_forbid_delete`) satır silmeyi reddeder. `REVOKE DELETE` yerine trigger seçildi, çünkü uygulama ve migration tek bir DB rolü kullanıyor ve tablo sahibi yetkiyi kendine geri verebilir; trigger rolden bağımsızdır. Seed'in `-reset` seçeneği ve testler `TRUNCATE` kullanır (satır trigger'larını tetiklemez).
5. **Bütünlük kontrolü.** `payload_hash` onayda hesaplanır ve snapshot'ın bütünlüğünü denetlemek içindir. Provider'a gönderilmez: provider kendi kanonik hash'ini kendisi hesaplar (bkz. 7.8). Test, snapshot'tan yeniden hesaplanan hash'in eşleştiğini doğrular.
6. **Doğrulanan = gönderilen.** Limit kontrolü (§9) `deliveries.body`'ye yazılan metin üzerinde yapılır. Gönderim sırasında yeniden render edilmez.

**Bilinçli istisna:** Kullanıcı onaydan sonra telefonunu değiştirirse mesaj onaydaki eski numaraya gider. Bu, snapshot tutarlılığı için kabul edilen davranıştır. Consent ise her zaman güncel değerden okunur.

### 4.6 Mock provider DB (`provider`)

```sql
idempotency_records (
  idempotency_key  text PRIMARY KEY,
  channel          text NOT NULL,
  recipient        text NOT NULL,
  payload_hash     text NOT NULL,
  outcome          text NOT NULL,    -- 'accepted' | 'rejected'   (yalnızca nihai sonuçlar)
  http_status      int  NOT NULL,    -- 200 | 400 | 422
  response_body    jsonb NOT NULL,   -- ilk yanıtın birebir kopyası
  provider_msg_id  text,             -- outcome='accepted' ise
  created_at       timestamptz NOT NULL
);
```

Mock provider için "mesajı gönderdim" ile "kaydı yazdım" aynı olaydır: `outcome='accepted'` satırları teslim edilen mesajların listesidir (`GET /admin/messages`).

- `outcome='rejected'` kalıcı ret demektir: payload doğrulamasından (`INVALID_RECIPIENT` vb.) ya da chaos `reject_permanent` kararından gelir; `http_status=400` ve `provider_msg_id IS NULL`.
- `http_status=422` şemada izinli ama **kod bunu hiç yazmaz**: anahtar yeniden kullanımı kaydedilmez.
- `response_body` PostgreSQL'in `jsonb` metin biçiminde döner (`{"a": 1}`, iki nokta sonrası boşluk). İlk yanıt da replay de bu metni **birebir** sunar; bu yüzden ikisi bayt bayt aynıdır.

## 5. Kampanya state machine

```
draft ──segment ok──▶ segment_ready ──content ok──▶ content_ready ──approve──▶ sending ──▶ completed
  ▲                       │   ▲                         │                        │
  └──── segment edit ─────┘   └──── content edit ───────┘                        └──cancel──▶ cancelled
```

- Segment düzenlenirse `segment_version++` olur ve kampanya `segment_ready`'ye döner. İçerik düzenlenirse `content_version++` olur.
- `sending` ve sonrasında tanım değiştirilemez (API 409, DB trigger).
- `completed`: kampanyanın non-terminal (`pending|leased|in_flight|retry_scheduled`) delivery'si kalmadığında worker tarafından işaretlenir.
- `cancelled`: bkz. 7.6.

## 6. Onay transaction'ı

`POST /api/v1/campaigns/{id}/approve` → `{ "segment_version": 3, "content_version": 5 }`

```
BEGIN;
1. SELECT * FROM campaigns WHERE id=$id FOR UPDATE;
     sending|completed ve aynı versiyonlar → 200, mevcut özet (idempotent tekrar)
     sending|completed ve farklı versiyon  → 409 ALREADY_APPROVED
     status != content_ready               → 409 INVALID_STATE
     versiyon uyuşmazlığı                  → 409 VERSION_MISMATCH

2. Segment AST'si ve şablonlar sunucuda yeniden doğrulanır          → hata: 422 VALIDATION_FAILED

3. Her kanal için segment + uygunluk sorgusu (bkz. 4.2):
     - kova sayıları → audience_breakdown
     - yalnızca 'eligible' satırlar: id, first_name, last_name, city_code, adres

4. Go'da her eligible alıcı için render + doğrulama (SMS encoding/birim, konu ≤80, çözülmemiş {{ }} yok)
     ihlal ≥1 → ROLLBACK, 422 RECIPIENT_LIMIT_EXCEEDED {count, samples[]}
     eligible toplamı 0 → ROLLBACK, 422 EMPTY_AUDIENCE

5. deliveries'e batch INSERT (snapshot kolonları + status='pending', next_attempt_at=now(),
   deadline_at=now()+DELIVERY_DEADLINE) ON CONFLICT (campaign_id,user_id,channel) DO NOTHING

6. UPDATE campaigns SET status='sending', approved_at=now(), approved_*_version, approved_content_hash,
                         audience_breakdown=$json
COMMIT;

→ 200 { status:"sending",
        audience: { sms:   {matched, eligible, no_consent, missing_address, invalid_address},
                    email: {...} },
        deliveries_created: N }
```

**Garantiler:** atomiklik (yarım kuyruk oluşmaz), çift onayda idempotent davranış, onaylanan versiyonların kaydı, §4.5'teki değişmez snapshot.

**Not:** Önizleme ile onay arasında kullanıcı verisi değişebilir. Onay yanıtı **gerçek** kova sayılarını döner ve UI önizlemeden fark varsa bunu gösterir.

**Ölçek notu:** Milyonlarca alıcıda materialization arka plan job'ına taşınmalı (`approving` durumu). README'de belirtilecek.

## 7. Gönderim hattı

### 7.1 Kanal başına advisory lock

- **Ayrı lock'lar.** İki-argümanlı form kullanılır: `pg_try_advisory_lock(73501, 1)` SMS için, `pg_try_advisory_lock(73501, 2)` e-posta için. `73501` uygulamanın lock namespace'idir, sabittir. SMS ve e-posta dispatcher'ları birbirinden bağımsızdır: biri başka bir worker'da, diğeri bu worker'da olabilir.
- **Ayrılmış bağlantı.** Session-level lock bağlantıya bağlıdır. Bu yüzden her dispatcher `pgx.Connect` ile **havuz dışı, kendine ait** bir bağlantı açar ve lock'ı bunun üzerinde alır. Havuz bağlantısı kullanılmaz, çünkü havuz bağlantıyı başka işlere verebilir ya da kapatabilir ve lock sessizce kaybolur. **Claim ve pre-send transaction'ları bu lock oturumunda çalışır** (aşağıda "Lock oturumu fence'i"). Sonuç, geri alma, lease iadesi ve bakım sorguları normal havuzdan gider, çünkü lock kaybından sonra da çalışmaları gerekir ve hepsi `lease_token` ile korunur. Lock bağlantısının `application_name` değeri `scc-worker <kanal> <worker_id>` olur (63 karaktere kırpılır), böylece `pg_stat_activity`'de hangi worker'ın hangi kanalı tuttuğu görülür.
- **Worker süresince tutulur.** Lock, dispatcher yaşadığı sürece tutulur. Graceful shutdown sırasında açıkça bırakılır: önce yeni claim ve yeni istek başlatma durdurulur; pre-send'i commit edilmiş ama HTTP'si başlamamış satırların rezervasyonu geri alınır (`Reservation.Undo`, §7.3); başlamış istekler (`SEND_TIMEOUT` ile sınırlı) tamamlanır ve sonuçları yazılır; lease'i alınmış ama denenmemiş satırlar yalnızca **kendi `lease_token`'ları ile** `pending`'e iade edilir (başka worker'ın lease'ine dokunulmaz); en son `pg_advisory_unlock` çağrılır ve bağlantı kapatılır. Lock kaybında da aynı sıra uygulanır (unlock hariç).
- **Heartbeat.** Lock bağlantısında her `LOCK_HEARTBEAT_INTERVAL` aralığında (`LOCK_HEARTBEAT_TIMEOUT` ile) `pg_locks`'ta bu oturumun (`pid = pg_backend_pid()`) kanal lock'ını hâlâ tuttuğu sorgulanır. Sorgu başarısız olur ya da lock görünmezse dispatcher **lock'ın kaybedildiğini varsayar**: pacer hemen durur, yeni istek başlatılmaz ve yeniden lock alma döngüsüne girilir. Heartbeat ile dispatch döngüsü aynı pgx bağlantısını paylaştığı için tek yuvalı bir semafor bağlantıyı sıraya sokar (pgx bağlantısı eşzamanlı kullanıma uygun değildir). Heartbeat bağlantıyı en fazla `LOCK_HEARTBEAT_TIMEOUT` kadar bekler; bağlantı bir transaction tarafından tutuluyorsa bu tur atlanır ve kayıp sayılmaz: o transaction ya commit eder (lock'ın tutulduğunu kanıtlar) ya da hata verip oturumu kapatır (dispatch döngüsü bunu lock kaybı olarak bildirir). Claim veya pre-send hatasından sonra oturum kapanmışsa (pgx ağ hatası, sunucu tarafı sonlandırma veya iptal edilen sorgudan sonra bağlantıyı kapatır) bu da anında lock kaybı sayılır; yani aktif bir dispatcher kaybı heartbeat'i beklemeden, bir sonraki transaction'ında öğrenir.
- **Çökme.** Süreç ölürse TCP bağlantısı kapanır, PostgreSQL oturumu sonlandırır ve lock otomatik serbest kalır. Yedek worker birkaç saniyelik deneme döngüsüyle lock'ı alır. Bağlantının FIN olmadan koptuğu durumlar (ağ bölünmesi, donmuş host) için sunucuda TCP keepalive ayarlanır (`tcp_keepalives_idle=10`, `interval=5`, `count=3`, yaklaşık 25 saniyede tespit).
- **Lock oturumu fence'i (B1).** Session-level advisory lock yalnızca oturum bittiğinde (ya da açık `pg_advisory_unlock` ile) serbest kalır. Claim ve pre-send lock oturumunda çalıştığı için **bu oturumda commit eden her pre-send, lock tutulurken commit etmiştir**. Oturum sunucu tarafında sonlandırıldığında yarıdaki transaction abort olur ve sonraki her transaction hata verir. Sonuç: başka bir worker lock'ı aldıktan sonra eski sahip **hiçbir yeni pre-send commit edemez**, heartbeat'i ne kadar geç kalırsa kalsın. Testler: `TestSession_OldOwnerCannotClaimOrPreSendAfterLosingTheLock`, sahiplik kontrolü ile commit arasında lock kaybını üreten `TestSession_LockLostBetweenOwnershipCheckAndCommit` ve heartbeat'i kapalı, grace'i sıfır bir eski sahibin bir sonraki transaction'ında durduğunu gösteren `TestDispatch_LockSessionFenceStopsTheOldOwnerWithoutGraceOrHeartbeat`.
- **Rezervasyon süresi (`ReservationTTL`).** Eski sahip, lock'ı kaybetmeden **önce** rezerve ettiği (pre-send'i commit edilmiş) istekleri hâlâ başlatabilir. Bunları sınırlamak için her rezervasyonun bir son kullanma anı vardır: pre-send'den hemen önce alınan saat + `ReservationTTL` (2 × `StartWindow` = 2,1 s; en uzun pacer beklemesi bir aralık ≤ 1,05 s, artı başlatma kapısının bir penceresi). Pacer'ı ve kapıyı bu süre içinde geçemeyen rezervasyon gönderilmez, geri alınır (§7.3). Sonuç: **eski sahibin her istek başlatması, kendi son pre-send commit'inden en fazla `ReservationTTL` sonra olur.** Bu, eski sahibin heartbeat ayarına, hızına ve eşzamanlılık ayarına bağlı değildir; `ReservationTTL` her worker'da aynı olan bir kod sabitidir.
- **Devir beklemesi (handover grace).** Yeni sahip lock'ı aldıktan sonra ilk claim'inden önce **`HandoverGrace = max(LOCK_HEARTBEAT_INTERVAL + LOCK_HEARTBEAT_TIMEOUT, ReservationTTL) + 1s`** (varsayılan `max(3s, 2,1s) + 1s = 4s`) bekler. Lock'ın serbest kaldığı an R ise eski sahibin son pre-send commit'i R'den öncedir (fence), son başlatması da `< R + ReservationTTL`'dir; yeni sahibin ilk başlatması `≥ R + HandoverGrace ≥ R + ReservationTTL + 1s`'dir. Heartbeat terimi garanti için gerekli değildir, grace'in önceki değerinin altına düşmemesi için tutuldu.
- **Farklı heartbeat ayarlarıyla devir:** Önceki tasarımda yeni sahibin grace'i eski sahibin heartbeat süresine bağlıydı; rolling deploy'da eski worker daha uzun bir `LOCK_HEARTBEAT_INTERVAL` kullanırsa garanti bozulabilirdi. Fence + `ReservationTTL` ile bu bağımlılık kalktı: canlı bir eski sahip, heartbeat'i hiç çalışmasa bile (`HeartbeatInterval = 1 saat` ile test edildi) en fazla `ReservationTTL` içinde durur. Kalan dağıtım varsayımı yalnızca şudur: **iki worker aynı `ReservationTTL`/`StartWindow` kod sabitleriyle çalışır** (bu sabitleri değiştiren bir sürüm, rolling deploy sırasında eski ve yeni sürümün aynı anda lock yarışmasına girmemesini gerektirir).
- **Garanti edilen ile beklenen ayrımı.**
  - *Garanti:* Lock'ı kaybetmiş bir oturumda pre-send commit edilemez; aynı mesaj iki kez kabul edilmez (`lease_token` §7.4–7.5 ve provider idempotency §7.8); eski sahip yeni sahibin satırlarının üzerine yazamaz.
  - *Monotonik saat ve süreç akışı varsayımıyla garanti:* Eski sahibin başlatmaları yeni sahibinkilerden önce biter. Varsayım: rezervasyon son kullanma kontrolü (`launch` içinde kapıdan hemen sonra) ile `http.Client.Do` arasında süreç donmaz; monotonik saat ilerler. Süreç tam bu mikro aralıkta donarsa ya da monotonik saati duran bir VM duraklaması/host uykusu olursa, uyanınca en fazla o anda kontrolü geçmiş istekler (pratikte 0–1, en fazla `DISPATCH_CONCURRENCY`) yeni sahiple aynı anda başlayabilir; yine de çift kabul olmaz.
  - *Yalnızca beklenen:* Provider'a varış sırası; ağda bekleyen bir isteğin (yeniden iletim) geç varması.
- Kilidi alamayan worker o kanal için 2 saniyede bir yeniden dener. `/api/v1/health/delivery` her kanal için lock sahibini (`worker_id`) gösterir (Faz 6).

### 7.2 Lock sahibi süreçte rate limiter: pacer ve başlatma kapısı

```
           ┌──────────────────── dispatcher (kanal başına, yalnızca lock sahibi) ─────────────────────┐
claim ───▶ │ buffer ─▶ semaphore(32) ─▶ pre-send tx ─▶ pacer.Wait ─▶ sender gor.: prepare ─▶ gate.Wait ─▶ Start ─▶ Do │ ──▶ provider
  (lock oturumu)                    (lock oturumu)  (~95,2/s, burst 1)                  (≤100 / 1,05 s)            │
           └──────────────────────────────────────────────────────────────────────────────────────────┘
```

- **İki katman, iki görev.** Kanal başına bir pacer ve bir başlatma kapısı (`ratelimit.Gate`) vardır; ikisi de dispatcher yaşadığı sürece (lock dönemleri boyunca) yaşar, saatleri enjekte edilir ve SMS ile e-postanınkiler ayrıdır.
  - *Pacer* (GCRA benzeri, burst 1, kendi kodumuz) istekleri düzgün aralıklarla salar ve 429'a uyum sağlar. Hızı `RATE_LIMIT_PER_CHANNEL / 1,05 s`'dir (100 için ~95,2/s).
  - *Başlatma kapısı* kayan pencere kaydıdır: son N kabulün zamanını tutar ve **kaydettiği zaman damgalarında herhangi bir `StartWindow = 1s + 50ms` penceresinde en fazla N = `RATE_LIMIT_PER_CHANNEL` kabul** verir. Pencere 1 saniyeden uzun olduğu için bu, her kayan 1 saniyelik pencerede ≤ N demektir. Goroutine'ler nasıl zamanlanırsa zamanlansın (örneğin bir duraklamadan sonra kapıda birikip aynı anda uyansalar da) sınır kesindir; sahte saatle test edildi (`TestGate_*`).
- **Sıra.** Dispatch goroutine'i: semafor → pre-send (§7.4; `skipped`/`cancelled`/`failed` olan satır pacer ve kapı harcamaz) → pacer token'ı → sender goroutine'i. Sender: isteği hazırlar (JSON marshal, `http.NewRequest`, header'lar) → kapıda bekler → `Reservation.Start()` → `http.Client.Do`. Kapıdan sonra yalnızca `Start` (bir atomik CAS) ve isteğin kendisi gelir. Kapı beklemesi sırasında shutdown, lock kaybı ya da rezervasyon süresinin dolması olursa istek başlatılmaz ve rezervasyon geri alınır (§7.3).
- **Payın seçimi (50 ms).** Provider kendi 1 saniyelik kayan penceresinde varışları sayar. Varış = kapı zamanı + d (kapı→`Do`→bağlantı→yazma→ağ→handler gecikmesi). Herhangi bir 1 saniyelik provider penceresine düşen varışlar, kapı zamanlarında `1s + (d'nin en büyük − en küçük farkı)` uzunluğunda bir pencereye sığar. Kapı 1,05 s'de en fazla N verdiği için **gecikme farkı 50 ms'nin altında kaldıkça provider bir saniyede N'den fazlasını görmez.** 50 ms; normal goroutine zamanlaması ve Go GC duraklamaları (mikrosaniye–birkaç ms), loopback/Docker bridge ağ gecikmesi (< 1 ms) ve bağlantı havuzundan bağlantı alma için bir mertebeden fazla pay bırakır. Bedeli throughput'tur: N=100'de en fazla ~95,2/s (%4,8). Daha küçük pay (örneğin 10 ms ≈ 99/s) normal koşulları zar zor karşılar.
- **Bu, provider tarafında mutlak bir garanti değildir.** Kapı ile isteğin provider'a varışı arasındaki gecikme 50 ms'den fazla oynarsa provider bir saniyede N+1 görebilir ve 429 dönebilir. Örnekler: TCP yeniden iletimi (≥ 200 ms), yeni bağlantıda SYN kaybı, CPU kotası olan container'da CFS throttling (100 ms periyot), host/VM duraklaması, kapıdan hemen sonra süreç preemption'ı. Bu durumda 429, pacer'ı yavaşlatır ve istek `Retry-After` ile tekrar denenir; çift gönderim olmaz.
- **Ölçüm (gerçek Postgres ve mock provider, `-race`):** 100/s ayarında, provider limiti tam 100 iken 300 istekte provider hiç 429 dönmedi (`window_throttled=0`), istemci tarafında `Do` girişinde herhangi bir 1 saniyede en fazla 90–91 başlangıç görüldü (`TestDispatch_FullRateAgainstAnExactProviderLimitIsNotThrottled`). 20/s'de en fazla 19, iki kanal birlikte çalışırken her kanal kendi sınırında kaldı ve SMS'teki 429 fırtınası e-postayı yavaşlatmadı (`TestDispatch_TwoChannelsAtOnceKeepSeparateLimits`). Bunlar ölçümdür, kanıt değil.
- Kapı her kabulü, **provider'a giden her istek** için (ilk deneme, retry, replay) kaydeder.
- **429 uyarlaması:** Sender bir 429 aldığında pacer'a bildirir. Hız yarıya iner (taban `min(10, azami)`/s); son değişiklikten itibaren her 5 saniyede +10/s ile azami hıza geri çıkar. Hız değişince sonraki başlatma **son başlatmadan** yeniden hesaplanır: 429 sonrası birikmiş iş burst olarak salınmaz. Kapının sınırı 429'dan etkilenmez; zaten pacer'dan yüksektir.
- **Lock kaybı:** dispatch context'i iptal edilir. Pacer'da veya kapıda bekleyen rezervasyonlar geri alınır, buffer'daki denenmemiş satırlar kendi `lease_token`'larıyla **hemen** iade edilir, başarısız bir pre-send'in satırı da hemen bırakılır (lease süresi beklenmez; `TestDispatch_AfterLockLossUnstartedRowsReturnWithoutWaitingForTheLease`). Başlamış istekler tamamlanır ve sonuçları `lease_token` korumalı yazılır (§7.5).
- **Throughput tavanı:** Claim ve pre-send tek lock oturumunda sırayla çalışır (önceki tasarımda da pre-send'ler tek goroutine'de sıralıydı). Kanal hızı en fazla `1 / pre-send süresi` olabilir; 100/s için pre-send'in 10 ms'nin altında kalması gerekir. Testte `-race` altında bile ~91/s ölçüldü.
- **Gizli tekrar yok:** Go `net/http`, `Idempotency-Key` başlığı taşıyan bir isteği, yeniden kullanılan bağlantı yanıt vermeden ölürse kendiliğinden yeniden gönderebilir. Bu, pacer'ı ve `attempt_count`'u atlardı; istemci `req.GetBody = nil` ile bunu kapatır (testli).
- **Claim ritmi:** Buffer yarıya düştüğünde yeni claim yapılır. `CLAIM_BATCH=50` satır 100/s hızla yaklaşık 0,5 saniyede tükenir, `LEASE_DURATION=30s` bunun çok üstündedir.
- **Sabit aralıklar** (config değil, kodda sabit; testlerde `dispatch.Timings` ile enjekte edilir): boş kuyrukta claim yoklaması 500 ms, lock yeniden deneme 2s, devir payı (`HandoverMargin`) 1s, DB işlemi zaman aşımı 10s, deadline sweeper 10s, kampanya tamamlayıcı 5s. Pacer sabitleri: taban 10/s, toparlanma adımı +10/s, toparlanma aralığı 5s. Kapı: `StartMargin` 50 ms, `StartWindow` 1,05 s. `ReservationTTL` 2,1 s.
- **Kampanya tamamlayıcı** (worker, 5 saniyede bir): `sending` kampanyanın non-terminal satırı kalmadıysa kampanya `completed` olur; iptal edilmiş kampanyada lease'i dolmuş `in_flight` satırlar `cancelled_outcome_unknown` ile kapatılır (§7.6).

### 7.3 Delivery durumları ve claim

```
pending ─claim─▶ leased ─pre-send ok─▶ in_flight ─2xx─────────────────▶ sent
   ▲               │                      ├─4xx kalıcı────────────────▶ failed
   │               ├─consent yok─▶ skipped├─retryable/429/ambiguous───▶ retry_scheduled ─▶ (claim)
   │               ├─iptal──────▶ cancelled└─bütçe/deadline aşıldı────▶ failed
   │               └─lease doldu (deneme YOK) ─▶ tekrar claim edilebilir
   └── graceful shutdown iadesi
in_flight ─lease doldu─▶ ambiguous deneme sayılır (error_count++) ─▶ tekrar claim (aynı key)
```

Terminal durumlar: `sent`, `failed`, `skipped`, `cancelled`.

**`attempt_count`'un anlamı: "provider'a gönderim için başlatılmış deneme".** Sayaç claim'de değil, pre-send transaction'ı satırı `in_flight` yapıp **commit ettiğinde** artar. Bu noktadan sonra deneme "başlatılmış" kabul edilir. İsteğin provider'a gerçekten ulaşıp ulaşmadığı sayacın anlamına dahil değildir.

| Senaryo | `attempt_count` | Açıklama |
|---|---|---|
| Satır `leased` iken lease doldu (pre-send hiç çalışmadı) | Artmaz | Deneme başlatılmadı. Satır bütçe tüketmeden tekrar claim edilir |
| Pre-send commit oldu, istek provider'a ulaştı | Artar | Normal deneme |
| Pre-send commit oldu, worker HTTP'den **önce** çöktü | **Artar** | İstek hiç gitmediği halde sayaç tüketilir. Worker bunu ayırt edemez: çökme commit'ten sonra ve HTTP'den önce de olabilir, istek gittikten sonra da. Satır `in_flight` + süresi dolmuş lease olarak bulunur ve belirsiz deneme sayılır (`error_count++`) |
| Pre-send commit oldu, HTTP başlamadan shutdown, lock kaybı ya da rezervasyon süresi doldu (süreç yaşıyor) | **Geri alınır** | Pre-send tek kullanımlık bir `Reservation` döner. İstek yalnızca `Start()` başarılı olursa gönderilir, geri alma yalnızca `Undo()` başarılı olursa yapılır; ikisi aynı atomik durum üzerinde CAS yapar, ilk gelen kazanır (yarış testi: `TestReservation_ConcurrentStartAndUndoSettleExactlyOnce`). `Undo` tek transaction'da, `lease_token` ve `status='in_flight'` ve `attempt_count` koşuluyla: açık deneme kaydını siler (**tam olarak bir satır** silinmezse rollback), `attempt_count`'u bir azaltır ve satırı `pending` (önceden denenmişse `retry_scheduled`) yapar. **Kampanya bu arada iptal edildiyse** satır `cancelled / campaign_cancelled` olur, `pending`'e dönmez (iptal edilmiş kampanya bir daha claim edilmez; aksi halde satır 30 dakika sonra yanlış nedenle `retry_deadline_exceeded` olurdu). DB hatasında rezervasyon yine kapanmış sayılır, başlatılamaz; satır lease dolunca belirsiz deneme olarak geri gelir (yukarıdaki satır) |
| Pre-send hata döndü (commit olup olmadığı belirsiz) | Commit olduysa geri alınır | `ReleaseAfterFailedPreSend` havuz üzerinden, `lease_token` ile: satır hâlâ `leased` ise hemen `pending`'e döner; `in_flight` olduysa (commit olmuş ama yanıt kaybolmuş) deneme yukarıdaki gibi geri alınır. İstek başlamamıştır, çünkü rezervasyon hiç verilmedi. Lease'in 30 saniye dolması beklenmez |
| Pre-send commit oldu, bağlantı kurulamadı (connection refused, DNS) | Artar | Başlatılmış deneme; `error_count++` |
| Pre-send'de `skipped`, `cancelled` veya `failed` kararı | Artmaz | Gönderim başlatılmadı |

Dolayısıyla sistem **"provider'a ulaşmayan bir istek sayaç tüketmez" iddiasında bulunmaz**. Yalnızca şunu garanti eder: deneme başlatılmadan (pre-send commit'inden önce) sayaç tüketilmez ve sayaç hiçbir zaman provider'a yapılan gerçek istek sayısının **altında** kalmaz. Sayaç gerçek istek sayısını yukarı yönde aşabilir, aşağı yönde hiçbir zaman kaçırmaz. Bu, üst sınırın (`MAX_ATTEMPTS_TOTAL`) güvenli tarafta kalmasını sağlar. Bu nedenle bir mesaj, provider'a 8'den az istek ulaşmışken de `attempts_exhausted` olabilir.

Gerçek istek sayısı provider tarafında (`GET /admin/stats`, key başına istek sayacı) ayrıca görülebilir. Testler iki sayacı karşılaştırırken `provider_requests ≤ attempt_count` eşitsizliğini assert eder, eşitlik değil.

```sql
WITH picked AS (
  SELECT d.id, (d.status = 'in_flight') AS was_in_flight
  FROM deliveries d
  JOIN campaigns c ON c.id = d.campaign_id AND c.status = 'sending'
  WHERE d.channel = $channel
    AND (   (d.status IN ('pending','retry_scheduled') AND d.next_attempt_at <= now())
         OR (d.status IN ('leased','in_flight')        AND d.locked_until   <  now()) )
  ORDER BY d.next_attempt_at
  LIMIT $batch
  FOR UPDATE OF d SKIP LOCKED
)
UPDATE deliveries d SET
  status        = 'leased',
  error_count   = d.error_count + CASE WHEN picked.was_in_flight THEN 1 ELSE 0 END,
  locked_by     = $worker_id,
  locked_until  = now() + $lease,
  lease_token   = gen_random_uuid(),
  updated_at    = now()
FROM picked WHERE d.id = picked.id
RETURNING d.*, picked.was_in_flight;
-- was_in_flight=true olanların açık delivery_attempts kaydı 'lease_expired' ile kapatılır (aynı tx).
```

### 7.4 Gönderim öncesi (pre-send) transaction'ı

Dispatch goroutine'i semaforda yer aldıktan sonra, pacer token'ından **önce** şu transaction'ı **lock oturumunda** çalıştırır (§7.1 fence; Faz 4'te sıra değişti, bkz. aşağıdaki "Kalan pencere"):

```sql
BEGIN;
SELECT d.status, d.attempt_count, d.error_count, d.deadline_at,
       c.status  AS campaign_status,
       uc.status AS consent_status
FROM deliveries d
JOIN campaigns c        ON c.id = d.campaign_id
LEFT JOIN user_consents uc ON uc.user_id = d.user_id AND uc.channel = d.channel
WHERE d.id = $id AND d.lease_token = $token
FOR UPDATE OF d;
```

| Durum | Aksiyon | HTTP? |
|---|---|---|
| Satır yok veya `status <> 'leased'` | Lease kaybedilmiş (başka worker aldı veya iptal edildi). Hiçbir şey yazılmaz, `ROLLBACK` | Hayır |
| `campaign_status = 'cancelled'` | `status='cancelled', final_reason='campaign_cancelled'` | Hayır |
| `consent_status IS DISTINCT FROM 'granted'` | `status='skipped', final_reason='consent_revoked'` | Hayır |
| `attempt_count >= MAX_ATTEMPTS_TOTAL` | `status='failed', final_reason='attempts_exhausted'` | Hayır |
| `error_count >= MAX_ERROR_ATTEMPTS` | `status='failed', final_reason='retries_exhausted'` | Hayır |
| `now() > deadline_at` | `status='failed', final_reason='retry_deadline_exceeded'` | Hayır |
| Diğer, ama dispatcher bu arada lock'ı kaybetti (commit'ten hemen önce kontrol edilir) | `ROLLBACK`, satır iade edilir | Hayır |
| Diğer | `status='in_flight', attempt_count+=1, locked_until=now()+lease`, `delivery_attempts` satırı eklenir | **Evet** |

Bütün `UPDATE`'ler `WHERE id=$id AND lease_token=$token` koşuluyla yazılır. `COMMIT` sonrası, yalnızca son satırdaki durumda HTTP isteği yapılır. DB transaction'ı ağ isteği boyunca **açık tutulmaz**.

**Kalan pencere:** Pre-send `COMMIT` ile HTTP isteğinin başlaması arasında pacer ve kapı beklemesi vardır. Normalde bu bir pacer aralığıdır (100/s'de ~10,5 ms; 429 sonrası taban 10/s'de 100 ms); üst sınırı `ReservationTTL` (2,1 s), çünkü daha uzun bekleyen rezervasyon gönderilmez, geri alınır. Bu aralıkta gelen consent iptali veya kampanya iptali o istek için yakalanamaz (bkz. D-09, D-18). Bekleme sırasında shutdown veya lock kaybı olursa ise istek başlamaz ve iptal edilmiş kampanyanın satırı `cancelled` olur (`TestDispatch_CancelWhileParkedAtThePacerThenShutdown`). Pre-send token'dan önce yapılır, çünkü böylece kapatılan satırlar token harcamaz ve pacer yalnızca gerçek HTTP başlangıçlarını aralar. Bedeli, önceki tasarımın mikrosaniyelik penceresinin milisaniyelere çıkmasıdır.

### 7.5 Sonuç transaction'ı

```sql
UPDATE deliveries SET ... WHERE id=$id AND lease_token=$token AND status='in_flight';
-- 0 satır: lease kaybedilmiş (reaper/claim devralmış). Sonuç yalnızca delivery_attempts'e yazılır.
```

Retry'a karar verilirken kampanyanın durumu aynı transaction içinde okunur. İptal edilmişse retry planlanmaz, satır `cancelled` olur (§7.6).

### 7.6 Kampanya iptali

`POST /campaigns/{id}/cancel`:

```sql
BEGIN;
UPDATE campaigns SET status='cancelled', cancelled_at=now() WHERE id=$1 AND status='sending';
UPDATE deliveries SET status='cancelled', final_reason='campaign_cancelled', lease_token=NULL
 WHERE campaign_id=$1 AND status IN ('pending','retry_scheduled','leased');
COMMIT;
```

| Delivery durumu | İptalin etkisi |
|---|---|
| `pending`, `retry_scheduled` | Anında `cancelled`. Bir daha claim edilmez (claim sorgusu yalnızca `sending` kampanyaları seçer) |
| `leased` | `cancelled`, `lease_token=NULL`. İptal commit edildikten sonra sender'ın pre-send tx'i satırı bulamaz ve HTTP isteği yapmaz. İptal tx'i sürerken commit edilen bir pre-send için aşağıdaki nota bakın |
| `in_flight` (istek yolda) | Dokunulmaz. Provider'ın gerçek sonucu yazılır (`sent` / `failed`). Sonuç retryable veya 429 ise sonuç tx'i kampanyanın iptal edildiğini görür ve satırı `cancelled` / `campaign_cancelled` yapar. Sonuç **belirsiz** ise (timeout, yanıt öncesi kopma) satır `cancelled` / `cancelled_outcome_unknown` olur: mesaj gitmiş olabilir. Her iki durumda retry yok |
| `in_flight` + lease doldu (worker öldü) | Claim artık almaz. Tamamlanma görevi bu satırları `cancelled` + `final_reason='cancelled_outcome_unknown'` olarak kapatır ve dashboard'da "belirsiz" olarak ayrıca sayar. İptal edilmiş bir kampanya için tekrar deneme yapılmaz |

**İptal transaction'ı sırasındaki yarış (D-18, Faz 9 sonrası gözlem):** İptal `READ COMMITTED` altında çalışır ve commit edene kadar pre-send'ler kampanyayı `sending` görür. Pre-send, iptalin henüz güncellemediği bir `leased` satırı `FOR UPDATE` ile önce kilitlerse onu `in_flight` yapıp commit eder; iptalin `UPDATE`'i satırı yeniden değerlendirir ve `in_flight` olduğu için atlar. Bu satır uçuştaki istek gibi gönderilir ve sonucunu yazar. Yani "iptalden sonra yeni gönderim başlamaz" kuralı iptalin **commit** anından itibaren geçerlidir; pencere iptal edilen satır sayısıyla büyür. Tam stack'te 6.317 teslimlik bir kampanyada iptalden sonra 36 mesaj gitti (pre-send'ler iptal tx'inin başlangıcından en fazla 304 ms sonra); çift gönderim veya consent ihlali olmadı. Mekanizma koddan çıkarımdır, iptal tx'inin süresi ölçülmedi. Olası düzeltme (pre-send'de `FOR SHARE OF c`) uygulanmadı.

### 7.7 Retry politikası ve sınırlar

**Sayaçlar:**
- `attempt_count`: başlatılmış bütün gönderim denemeleri (429 dahil, tanım ve sınırları §7.3'te). Kesin üst sınır **`MAX_ATTEMPTS_TOTAL = 8`** ve DB'de `CHECK` ile de korunur.
- `throttle_count`: 429 sayısı. `attempt_count`'un alt kümesidir, gözlem ve `final_reason` ayrımı için tutulur.
- `error_count`: 5xx, timeout, bağlantı hatası ve lease kaybı. Sınırı `MAX_ERROR_ATTEMPTS = 5`.

| Sonuç | Sınıf | Aksiyon |
|---|---|---|
| 2xx | `sent` | `sent`, `provider_message_id`, `sent_at` |
| 2xx + `Idempotent-Replay: true` | `replayed` | `sent` ile aynı, duplicate oluşmadı |
| 400, 422 | `permanent` | `failed`, `final_reason='rejected'` |
| 401, 403 | `permanent` | `failed`, alarm metriği |
| 429 | `throttled` | `throttle_count++`. Bekleme = `min(max(Retry-After, backoff), RETRY_AFTER_MAX)`. Limiter yavaşlar |
| 5xx / bağlantı kurulamadı | `retryable` | `error_count++`, backoff |
| Timeout / yanıt öncesi kopma | `ambiguous` | `error_count++`, backoff, **aynı Idempotency-Key** |

**Retry kararı** (sonuç transaction'ında, sırayla):

0. `sent` / `replayed` → `sent` (kampanya iptal edilmiş olsa bile; mesaj gitti).
1. `permanent` → `failed / rejected` (iptal edilmiş olsa bile; gerçek sonuç budur).
2. Kampanya `cancelled` → belirsiz sonuçta `cancelled / cancelled_outcome_unknown`, aksi halde `cancelled / campaign_cancelled`.
3. `attempt_count >= 8` → `failed / attempts_exhausted` (son deneme 429 ise `throttle_exhausted`).
4. `error_count >= 5` → `failed / retries_exhausted`.
5. `next = now() + delay`. `next > deadline_at` → `failed / retry_deadline_exceeded`.
6. Aksi halde `retry_scheduled`, `next_attempt_at = next`.

### 7.7.1 Retry deadline (`retry_deadline_exceeded`)

Her delivery'nin `deadline_at = approved_at + DELIVERY_DEADLINE` (30 dk) değeri onayda yazılır ve snapshot'ın parçasıdır. Süre dolduğunda gönderilemeyen mesaj **`status='failed'`, `final_reason='retry_deadline_exceeded'`** olur. `last_error_code` ve `last_error` son deneme hatasını korur, bu yüzden "neden gecikti" sorusu (ör. art arda 429) cevaplanabilir kalır.

Deadline üç yerde uygulanır, böylece hiçbir satır süresi geçtiği halde non-terminal durumda kalmaz:

| Nokta | Ne zaman tetiklenir |
|---|---|
| Sonuç transaction'ı (§7.7 adım 5) | Planlanan bir sonraki deneme deadline'ı aşacaksa. Retry planlanmaz |
| Pre-send transaction'ı (§7.4) | Satır deadline geçmişken claim edildiyse (kuyruk birikmesi). HTTP yapılmaz |
| **Deadline sweeper** (worker, 10 saniyede bir) | Hiç claim edilmeyen satırlar için. Örneğin dispatcher lock'ı kimsede değilken `pending`/`retry_scheduled` kalanlar, ya da lease'i dolmuş `leased` satırlar: `UPDATE ... SET status='failed', final_reason='retry_deadline_exceeded' WHERE status IN ('pending','retry_scheduled','leased') AND deadline_at < now() AND (status <> 'leased' OR locked_until < now())`. `in_flight` satırlara dokunmaz; onların sonucu sonuç tx'inde ya da lease dolduktan sonra claim'de belirlenir |

Hiç denenmeden süresi dolan mesajlar da aynı nedeni alır. `attempt_count = 0` olmaları sayesinde dashboard'da ayrıca gösterilebilirler ("hiç denenmedi").

**Dashboard'da ayırt edilebilirlik:**
- `GET /campaigns/{id}/stats` yanıtı `failed` sayısını `final_reason` kırılımıyla, **kampanya geneli** olarak döner (kanal başına yalnızca durum sayıları vardır; Faz 8 incelemesinde düzeltildi, D-22): `failed_by_reason: {rejected, attempts_exhausted, throttle_exhausted, retries_exhausted, retry_deadline_exceeded}`. `retry_deadline_exceeded` için ek alan: `deadline_never_attempted` (`attempt_count = 0` olanlar).
- UI'da "Başarısız" kartı nedenlere göre bölünür. "Süre aşımı (30 dk)" ayrı bir renk ve etiketle gösterilir ve tıklanınca `GET /campaigns/{id}/deliveries?final_reason=retry_deadline_exceeded` listesine gider. Listede son hata ve deneme sayısı görünür.
- Metrik: `scc_deliveries_total{channel, final_reason="retry_deadline_exceeded"}`.
- Kampanya `completed` olduğunda özet satırı süre aşımı sayısını ayrıca belirtir: "1.240 gönderildi · 12 başarısız (5 süre aşımı)".

**Backoff:** `random(0, min(60s, 1s·2^(n-1)))`. Burada `n` ilgili sayaçtır: 429 için `throttle_count`, diğerleri için `error_count`.

**Çok uzun `Retry-After`:**
- Değer saniye veya HTTP-date olarak parse edilir. Geçersizse backoff kullanılır.
- `RETRY_AFTER_MAX = 300s` üst sınırı uygulanır. Provider 1 saat dese bile mesaj en geç 5 dakika sonra tekrar denenir. Bu durumda büyük olasılıkla yine 429 alınır, ama sınırlı toplam deneme ve `DELIVERY_DEADLINE` (30 dk) sayesinde mesaj en kötü durumda **sonlu bir sürede** terminal duruma ulaşır. Bir kampanya mesajının saatler sonra gitmesi (ör. indirim bitmişken) istenmeyen bir durumdur.
- Sınırın aşıldığı `retry_after_clamped` metriğiyle görünür olur.

**En kötü süre (bilgi amaçlı):** 8 deneme × 300 saniye üst sınır = 40 dakika olabilir, ama 30 dakikalık deadline bunu keser. Bir mesaj onaydan en geç yaklaşık 30 dakika sonra terminal durumdadır.

### 7.8 Provider idempotency ve timeout sonrası davranış

**Worker tarafı:** `deliveries.id` her denemede `Idempotency-Key` olarak **değiştirilmeden** gönderilir. Payload snapshot'tan geldiği için her denemede bayt bayt aynıdır. Worker hiçbir hash göndermez: provider payload hash'ini **tamamen kendisi** hesaplar, istemciden hash kabul etmez (bir `X-Payload-Hash` header'ı varsa yok sayılır).

**Mock provider istek işleme sırası:**

```
1. Idempotency-Key yoksa/255 karakterden uzunsa ya da gövde bozuksa → 400.            [kayıt YOK]
   Bozuk: geçersiz JSON, bilinmeyen alan, eksik zorunlu alan, kanala uymayan alan.
2. Aynı key'li istekler süreç içinde sıraya girer (anahtar başına kilit).
3. Key için kayıt VARSA (rate limit ve chaos'tan ÖNCE):
     payload_hash farklıysa → 422 IDEMPOTENCY_KEY_REUSED                              [kaydedilmez]
     aynıysa → kayıttaki http_status + response_body, header: Idempotent-Replay: true
   Replay yeni bir gönderim değildir: kayan pencereyi tüketmez, chaos'tan etkilenmez.
4. Kanal kayan pencere limiti aşıldıysa → 429 + Retry-After.                          [kayıt YOK]
5. Chaos ön-kabul kararı: gecikme, 5xx, 429.                                          [kayıt YOK]
   (Bu yanıtlar "işlenmedi" anlamına gelir; aynı key ile retry yeni bir deneme sayılır.)
6. BEGIN;
   INSERT INTO idempotency_records (...) ON CONFLICT (idempotency_key) DO NOTHING RETURNING *;
     ├─ eklendi → nihai karar: payload geçersizse ya da chaos reject_permanent ise
     │            'rejected' + 400, değilse 'accepted' + 200; COMMIT → kaydedilen yanıt döner
     └─ çakışma → (başka bir süreç kazandı) SELECT kayıt, pencere slotu iade edilir,
                  adım 3'teki gibi replay veya 422
7. Chaos kabul-sonrası: "drop_after_accept" tetiklendiyse COMMIT'ten SONRA (isteğe bağlı
   gecikmeden sonra) bağlantı yanıt yazılmadan kapatılır. Yalnızca 'accepted' kayıtlar için.
```

**Payload hash (yalnızca provider tarafında):** İstek ayrıştırılıp doğrulandıktan sonra kanonik bir JSON üretilir: sabit alan sırasıyla `{channel, to, subject (yalnız e-posta), body, sms_encoding (yalnız SMS)}`. Hash bunun SHA-256'sıdır (hex). `channel` yoldan gelir. JSON alan sırası ve boşluklar sonucu değiştirmez; `to` ve `body` baytlarıyla birebir kullanılır (kırpma veya Unicode normalizasyonu yok). Bu hash, `deliveries.payload_hash`'ten (§4.4, snapshot bütünlüğü) bağımsızdır.

**Kalıcı ve geçici hata ayrımı:**
- *Geçici (kaydedilmez):* pencere 429'u, chaos 5xx/429, sunucu içi hata. İstemci aynı key ile tekrar dener.
- *Kalıcı (kaydedilir, replay edilir):* ayrıştırılabilen ama kabul edilemeyen payload (`INVALID_RECIPIENT`, `INVALID_SUBJECT`, `INVALID_BODY`, `INVALID_SMS_ENCODING`) ve chaos `reject_permanent` (`REJECTED_BY_PROVIDER`). Hepsi 400'dür.
- *Bozuk istek (kaydedilmez):* key yok ya da gövde ayrıştırılamıyor (`MISSING_IDEMPOTENCY_KEY`, `INVALID_REQUEST`). Kanonik payload kurulamadığı için kayıt anahtarı olamaz; key sonradan doğru bir istekle kullanılabilir.

- **Kabul ve kayıt tek transaction'da:** Mesajın kabulü (mock'ta "gönderim" budur) ile idempotency kaydı aynı `COMMIT`'tedir. Kabul edilmiş ama kaydedilmemiş bir mesaj ya da tersi oluşamaz.
- **Eşzamanlı aynı key:** Aynı süreçte anahtar başına kilit, kopyaları ilk istek bitene kadar bekletir; sonra kayıttan replay alırlar ve pencereye hiç girmezler. Birden çok provider sürecinde (testte iki `Server` ile simüle edilir) karar veritabanındadır: ikinci `INSERT` unique index üzerinde ilk transaction'ın bitmesini bekler, çakışma alır, ilk sonucu replay eder ve aldığı pencere slotunu geri verir. Ayrı bir "processing" durumuna ve 409'a gerek kalmaz.
- **Chaos determinizmi:** Oran tabanlı kararlar paylaşılan bir rastgele akıştan değil, `SHA-256(seed | idempotency key | o key için istek numarası)` değerinden türetilir. Aynı seed ve aynı key için her denemenin sonucu, isteklerin araya girme sırasından bağımsız olarak aynıdır. Deterministik olmayan kısımlar: (a) **aynı key'li eşzamanlı** isteklerde "kaçıncı istek" numarası varış sırasına göre verilir; (b) gecikmeler gerçek saatle beklenir, yani süreye bağlı timeout sonuçları makineye göre değişebilir; (c) pencere 429'u gerçek zamana bağlıdır ve chaos kararından ayrıdır; (d) istek sayaçları bellektedir, süreç yeniden başlayınca ya da `/admin/reset` ile sıfırlanır.
- **Tek instance (bilinçli MVP sınırı):** Mock provider **tek süreç** olarak çalışır; compose'ta tek servistir ve ölçeklenmez. Kayan pencere, istatistik sayaçları, istek numaraları ve chaos kuralları süreç belleğindedir. Birden çok instance çalışırsa her biri kendi `PROVIDER_RATE_LIMIT`'ini uygular (kanal başına toplam, instance sayısı × limit olur) ve `/admin/stats` toplamı vermez. Süreçler arasında paylaşılan tek şey `idempotency_records` tablosudur ve yalnızca tekrar/çakışma kararını verir, hız sınırını değil. Rate limiter bilerek PostgreSQL'e taşınmadı: gerçek bir provider limitini kendisi uygular, mock'un görevi gönderen tarafı sınamaktır.
- **Kanal başına 100/s garantisi nerede:** Garanti **gönderen tarafta** verilir: kanal başına tek advisory lock sahibi dispatcher ve tek pacer (§7.1–7.2, D-10; Faz 4'te uygulandı). Provider'ın kayan penceresi bu garantinin yerine geçmez, onu bağımsız olarak sınayan bir kontroldür (Faz 7: her 1 saniyelik pencerede ≤100, aşağıda 8. madde). Bu sınama yalnızca tek provider instance'ı ile ve provider limiti gönderenin limitinden **yüksek** tutulduğunda anlamlıdır: `PROVIDER_RATE_LIMIT=100` iken pencere sınırı provider'ın kendisi uygular ve saniye başına sayım her durumda ≤100 çıkar. Lock devri sırasındaki kısa üst üste binme (§7.1) Faz 4'te `internal/dispatch` entegrasyon testleriyle sınandı.
- **İstek numarası:** Bir key için, geçerli biçimde ayrıştırılmış her istek sayılır (replay'ler ve pencere 429'ları dahil). `nth_request_for_key: 1` bu yüzden "bu key'in ilk isteği"dir.
- **Tekrar istek ilk sonucu döner:** Kaydedilen nihai yanıt (200 veya 400, gövde ve `provider_message_id` dahil) birebir döner.
- **Gerçek provider notu:** Gerçek bir entegrasyonda provider'ın idempotency desteği yoksa bu garanti kurulamaz. O durumda kanal bazında "belirsizse retry etme" (at-most-once) modu gerekir (MVP dışı).

**"Kabul edildi, yanıt kayboldu" senaryosunda duplicate olmadığını gösteren test akışı** (`tests/e2e`, Faz 7; adımlar 1–6 `ack_loss_test.go`, 7 `bulk_test.go`, 8 `rate_test.go`):

Ortam: `TestMain` `cmd/api`, `cmd/worker` ve `cmd/mockprovider`'ı `-race` ile derler; her test kendi `scc` ve `provider` veritabanlarını açar (`pgtest`) ve binary'leri boş portlarda, yalnızca verilen ortam değişkenleriyle işletim sistemi süreci olarak başlatır. Kampanya API üzerinden kurulur (oluştur, segmenti ve içeriği elle kaydet, onayla; `LLM_PROVIDER=mock`, model çağrılmaz). Bir süreç SIGTERM ile sıfır dışı çıkış kodu verirse ya da çıktısında veri yarışı raporu varsa test başarısız olur. Testler `integration` ve `e2e` build tag'lerini ister ve `make test-e2e` ile çalışır (`make check`'in parçası değildir; CI'da ayrı job). `docker compose`, nginx ve ağ katmanı bu testlerin kapsamında değildir.

1. **Kurulum:** gerçek Postgres, worker (`SEND_TIMEOUT=300ms`, `RETRY_BASE=50ms`), mock provider (chaos rastgele oranları kapalı). Provider'a deterministik kural yüklenir: `POST /admin/chaos/rules` gövdesi `{match: {nth_request_for_key: 1}, action: "drop_after_accept", delay: "1s"}`.
2. Tek alıcılı bir kampanya oluşturulur ve onaylanır, ardından delivery'nin `id`'si (K) alınır.
3. **Beklenen akış:**
   - Deneme 1: provider K'yı kabul eder ve commit eder, yanıtı 1 saniye geciktirir. Worker 300 ms'de timeout alır. `delivery_attempts[1].outcome='ambiguous'`, `error_count=1`, `status='retry_scheduled'`.
   - Deneme 2: aynı K gönderilir. Provider çakışmayı görür ve kaydedilen 200 yanıtını `Idempotent-Replay: true` ile döner. `delivery_attempts[2].outcome='replayed'`, `status='sent'`.
4. **Assert'ler:**
   - `deliveries.provider_message_id` == provider'daki K kaydının `provider_msg_id`'si (ilk kabulün kimliği).
   - Provider: K için `idempotency_records` satır sayısı = 1. Alıcıya ait `outcome='accepted'` mesaj sayısı = 1.
   - Provider istek sayacı K için 2 (gerçekten iki istek geldi), kabul sayacı 1.
   - `attempt_count=2`, kampanya `completed`.
5. **Varyant A, worker çökmesi:** Provider deneme 1'i kabul edip commit eder ve yanıtı 30 saniye tutar (`SEND_TIMEOUT=2s`, `LEASE_DURATION=3s`). Kayıt provider DB'sinde görülür görülmez worker süreci **SIGKILL** ile öldürülür; test, satırın hâlâ `in_flight` ve denemenin açık olduğunu (yani worker'ın sonuç yazamadığını) assert eder. Ardından ikinci bir worker süreci başlatılır; kanal kilidini alır, devir beklemesinden sonra süresi dolan satırı claim eder. Assert: önceki deneme `lease_expired` olarak kapanır, ikinci deneme `replayed`, `attempt_count=2`, provider'da 2 istek ve 1 kabul, kampanya `completed`.
   *Önceki metin* worker'ın context'inin iptal edilmesini öneriyordu. Faz 4'ten (D-17, D-18) beri context iptali bir çökmeyi taklit etmez: başlamış istekler bitirilip kaydedilir, başlamamış rezervasyonlar geri alınır. Bu yüzden gerçek süreç ölümü kullanılır.
6. **Varyant B, eşzamanlı aynı key:** Çalışan provider binary'sine aynı K ve aynı payload ile 20 eşzamanlı istek gönderilir. Assert: tek kayıt, 20 yanıtın gövdeleri bayt bayt aynı, yalnızca biri `Idempotent-Replay` taşımıyor, provider istek sayacı 20 ve kabul sayacı 1, pencereye yalnızca 1 giriş.
7. **Toplu varyant:** 1.000 müşteri × 2 kanal = 2.000 delivery, iki worker süreci, chaos açık (`drop_after_accept` %10, 5xx %5, 429 %5, sabit `CHAOS_SEED`). Assert: kampanya `completed` ve tüm delivery'ler `sent`; her delivery için provider istek sayısı ≤ `attempt_count` ve en fazla 1 kabul; `sent` delivery'nin `provider_message_id`'si provider kaydıyla aynı; provider'da `count(*) = count(DISTINCT idempotency_key)`, her `(channel, recipient)` için en fazla 1 kabul, kampanyaya ait olmayan key yok; `sent` sayısı == provider kabul sayısı; üç chaos türü de gerçekten oluştu ve kesilen her bağlantıdan sonra replay geldi.
8. **Hız sınırı provider tarafında:** 1.500 müşteri × 2 kanal, tek worker (`RATE_LIMIT_PER_CHANNEL=100`), provider limiti **1.000** (provider hiçbir şeyi reddetmez, gönderenin hızını ölçer). Assert: her kanal için her takvim saniyesinde provider'a giren yeni istek ≤100 (provider sayacı) ve provider'daki kabul zamanlarına göre her kayan 1 saniyelik pencerede ≤100; tepe değer ≥50 (test gerçekten yük altında koştu); `window_throttled = 0`. İkinci koşu compose ayarıyla aynıdır (provider limiti tam 100): her mesajın bir kez gittiği assert edilir, `window_throttled` yalnızca loglanır, çünkü gönderenin provider tarafındaki sınırı ağ gecikmesindeki dalgalanmaya bağlıdır (§7.2).

## 8. LLM katmanı

```go
type Provider interface {
    GenerateSegment(ctx, SegmentRequest) (SegmentProposal, Usage, error)
    StreamContent(ctx, ContentRequest, onDelta func(ContentDelta)) (ContentProposal, Usage, error)
}
```

- **Katmanlar (Faz 5, D-20):** `llm.Engine` `Provider`'ı gerçekler ve bir `llm.Backend` (tek model çağrısı: `anthropic`, `mock`) üzerinde ayrıştırma + anlamsal doğrulama + onarım döngüsünü çalıştırır. `internal/llm/factory` `config.LLM`'den seçer (anahtarsız `anthropic` ve bilinmeyen değer hata verir). Prompt'lar ve tool şemaları `internal/llm/prompt.go`'dadır; brief `<brief>` içinde veri olarak verilir.
- **Dönen veri:** `SegmentProposal{Segment, UnsupportedCriteria, Issues, Raw}` ve `ContentProposal{SMSBody, EmailSubject, EmailBody, Issues, Raw}`; `Valid()` hata kalmadığını söyler (içerikte uyarılar `Issues` içinde kalır ama `Valid()`'i bozmaz). `Usage.Attempts[]`: deneme numarası, onarım mı, sonuç (`valid|invalid|unparsable|timeout|error`), ham çıktı, hatalar, token, gecikme. **`llm_calls` satırları Faz 6'da bu veriden yazılır; Faz 5 DB'ye yazmaz.**
- **`ContentDelta`:** `delta` (tool girdisinin JSON parçası, `attempt` ile) ve `repair` (bir önceki denemenin hataları, yeni deneme başlıyor). Stream bittikten sonra doğrulanır; onarım yeni bir stream açar.
- **Segment çağrısı senkron** (stream'siz), içerik çağrısı stream'dir. İkisi de `tool_choice` ile tek tool'u zorlar; tool şeması gevşektir, anlamı doğrulayıcılar denetler. `max_tokens` ile kesilen, tool çağrısı içermeyen ve yarıda kesilen stream onarım turu açmaz, hata olarak döner.

- `LLM_PROVIDER=anthropic` → anthropic-sdk-go, tool use + JSON schema. `LLM_PROVIDER=mock` → deterministik fixture'lar, testte enjekte edilebilen senaryolar. `make test` API key istemez.
- **Doğrulama zinciri:** JSON parse → şema doğrulaması → anlamsal doğrulama. Hatalar yapılandırılmış olarak modele geri gönderilir (en fazla 2 onarım turu). Hâlâ geçersizse sonuç hatalarla birlikte kullanıcıya gösterilir ve elle düzenlenir. Her çağrı `llm_calls` tablosuna yazılır.
- **Segment kuralları:**
  - Alan whitelist'i.
  - Operatörün alan tipine uygunluğu.
  - `within_days` 1–365 aralığında.
  - Şehir `cities` tablosunda bulunmalı.
  - Ağaç derinliği ≤4, toplam koşul ≤12.
  - Desteklenmeyen kriterler `unsupported_criteria[]` alanında döner.
- **İçerik kuralları:**
  - Değişken whitelist'i: `first_name`, `last_name`, `city`.
  - Şablon sözdizimi geçerli olmalı.
  - Brief'te olmayan URL veya kupon kodu bulunmamalı (kurallar aşağıda, "URL ve kupon denetimi").
  - SMS en kötü durum tahmini sınır içinde olmalı.
  - E-posta konusu ≤80.
- **Segment AST biçimi (Faz 2'de kesinleşti):**

  ```json
  {"op":"and","children":[
    {"field":"city","op":"in","values":["istanbul"]},
    {"field":"cart_add","op":"performed","within_days":30},
    {"field":"purchase","op":"not_performed","within_days":30}]}
  ```

  | Öğe | Kural |
  |---|---|
  | Grup | `op` = `and` \| `or`, en az bir `children`; başka alan taşımaz |
  | `city`, `language` | `op` = `eq` (tam 1 değer) \| `in` \| `not_in`, `values` 1–20 adet. Şehir `cities.code` olmalı (`istanbul`, görünen ad değil). Dil iki küçük harf (`tr`) |
  | `cart_add`, `purchase`, `page_view` | `op` = `performed` \| `not_performed`, `within_days` 1–365; `values` yok |
  | Sınırlar | Derinlik ≤4 (kökten koşula kadar düğüm sayısı, ikisi de dahil), toplam koşul ≤12 |
  | Strict ayrıştırma | Bilinmeyen anahtar ve JSON sonrası fazlalık hata verir |
  | Hatalar | Her sorun `{path, code, message}` olarak, hepsi birden döner (onarım turu için) |

  Derleyici (`segment.Compile`) yapıyı kendisi yeniden doğrular ve geçersiz AST'yi derlemez. SQL metni yalnızca sabit parçalardan ve `$n` yer tutucularından oluşur; şehir/dil değerleri, olay türü, gün sayısı ve referans zamanı (`Now`) parametredir. Pencere `occurred_at BETWEEN now - n gün AND now` biçimindedir; `Now` dışarıdan verilir, böylece önizleme ve onay aynı anı kullanır. `Proposal` (`segment` + `unsupported_criteria[]`) LLM yanıtının biçimidir.
- **İçerik doğrulama şiddeti (Faz 2'de kesinleşti):** Şablon aşamasında kesin olarak sınırı aşan metin **hata**, yalnızca bazı alıcılar için aşabilecek metin **uyarı**dır. SMS: sabit metin UCS-2 gerektiriyorsa en uzun değerlerle 70'i aşmak hata; sabit metin GSM-7 ise 160'ı aşmak hata, ama en uzun değerlerin UCS-2'ye çevirdiği durumda 70'i aşmak uyarı (yalnızca adı/şehri ş, ğ, ı gibi karakter içeren alıcıları etkiler). E-posta konusu aynı mantıkla. Kesin ve bağlayıcı karar render edilmiş metin üzerinde (`ValidateRenderedSMS`, `ValidateRenderedEmail`) önizleme ve onayda verilir (§6 adım 4). Tipografik noktalama (`’ “ ” – — …` ve NBSP) tek başına metni UCS-2'ye çevirip limiti 160'tan 70'e düşürüyorsa ayrı bir **uyarı** (`sms_typographic_forces_ucs2`) çıkar; uyarı her karakteri kod noktasıyla ve önerilen düz karşılığıyla adlandırır. Metin başka bir nedenle (ş, ğ, emoji) zaten UCS-2 ise uyarı verilmez.

  **Tahminin bilinen sınırı:** Şablon aşamasındaki tahmin değişken değerlerini karakter başına 1 birim sayar, çünkü müşterilerin hangi karakterleri taşıdığını bilemez. GSM-7 extension karakteri (`[`, `{`, `€` …) içeren bir değer tahminde görünmez ve ancak render sonrası kesin kontrolle yakalanır (`TestExtensionCharacters`).

  **Faz 6 için zorunlu:** `ValidateSMS` / `ValidateEmail` erken uyarıdır, onay kontrolü değildir. Onay transaction'ı (§6 adım 4), o transaction içinde seçtiği **gerçek alıcılar** üzerinde `Render` + `ValidateRenderedSMS` / `ValidateRenderedEmail` çalıştırmak zorundadır. Faz 2'deki `TestRecipientsRenderValidate_OnSeedData` yalnızca bu üçlünün gerçekçi bir kitlede tasarlandığı gibi davrandığını gösterir; transaction, versiyon kontrolü, rollback ve delivery yazımı içermez ve Faz 6 onay akışının yerine geçmez.
- **URL ve kupon denetimi (Faz 2'de netleşti, `internal/content/brief.go`):** Değişkenler taranmaz, yalnızca şablonun sabit metni taranır. Bu bir uydurma-önleme emniyetidir, güvenlik sınırı değildir.
  - *Bağlantılar.* (1) `http://`, `https://` veya `www.` ile başlayanlar, alan adı ne ile biterse bitsin her zaman yakalanır. (2) E-posta adresleri bağlantı sayılmaz ve taramadan çıkarılır (hangi e-posta adresinin yazılabileceği denetlenmez). (3) Şemasız ve `www`'suz alan adları yalnızca `com net org io co tr app info biz shop store link ly me xyz online site dev ai edu gov` ile bitiyorsa yakalanır. Bu liste dışında kalanlar (`evil.ru`), gizlenmiş olanlar (`evil[.]com`, `evil . com`) ve değişkenle kurulanlar (`{{city}}.com`) **yakalanmaz**. Brief'te olmayan bağlantı **hata**dır (`url_not_in_brief`).
  - *Brief bağlantısının izin verdikleri.* Karşılaştırma büyük/küçük harfi, şemayı, baştaki `www.`'yu, sondaki `/` ve noktalamayı yok sayar. Yalnızca alan adı veren brief bağlantısı (`magaza.example.org`) o alan adının **her yoluna** izin verir (alt alan adlarına ve başka alan adlarına vermez). Yol içeren brief bağlantısı (`shop.example.com/sepet`) **yalnızca o yola** izin verir; sorgu dizesi ve fragment (`?utm_…`, `#odeme`) serbesttir, daha derin (`/sepet/baska`) veya başka yol değildir. `https://shop.example.com@evil.net` ve `shop.example.com.evil.net` reddedilir.
  - *Kupon kodları.* Bir işaret kelimesinden hemen sonra yazılan kod **açık koddur** ve brief'te **tam kod olarak** (alt dizgi değil; `SEPET30` ≠ `SEPET300`, büyük/küçük harf önemsiz) geçmiyorsa **hata**dır (`coupon_not_in_brief`). İşaret kelimeleri kapalı bir listedir: `kupon kuponu kuponunuz kod kodu kodun kodunuz code coupon promokod promokodu`; ardından isteğe bağlı `kodu/kodun/kodunuz/code`, sonra `:`, `=` veya boşluk gelir. Kod 3–20 karakter, büyük harf/rakam/`-`, küçük harf içermez.
  - *Belirsiz ifadeler.* İşaret kelimesi olmadan en az 4 harf ve 2 rakam içeren büyük harfli ifade (`SEPET30`) brief'te yoksa yalnızca **uyarı**dır (`possible_coupon_not_in_brief`). `100TL`, `50GB`, `12MP`, `A101`, `B2B`, `5G`, `SMS160`, `TR12345678`, `iPhone15`, büyük harfle yazılmış cümleler (`SEPETİN SENİ BEKLİYOR`) hiç işaretlenmez.
  - *Bilinen sınırlar.* Küçük harfli kod (`Kod: sepet30`), boşlukla bölünmüş kod (`SEPET 30`, yalnızca ilk kelime okunur), listede olmayan işaret kelimesi ve 20 karakterden uzun kod yakalanmaz (`TestCoupons`, `TestURLs` içindeki "limit:" satırları bunları kayıt altına alır).
  - *Akıştaki etkisi.* Hata kodları Faz 5'te onarım turuna girdi olur, Faz 6'da onay adım 2 yeniden doğrular ve `422 VALIDATION_FAILED` döner. Kullanıcı, brief'te olmayan bir bağlantı veya kodu içeriğe elle eklemek isterse engellenir; bunun için ayrı bir "izin ver" mekanizması yoktur.
- **Streaming:** `input_json_delta` olayları SSE ile aktarılır. Nihai doğrulama stream bittikten sonra yapılır. Onarım gerekirse UI'a `repair` olayı gönderilir.

## 9. SMS encoding ve birim hesabı

- **GSM-7:** temel tablodaki karakter 1 birim, extension tablosundaki karakter (`^ { } \ [ ~ ] | €`) 2 birim. Sınır **160**.
- **UCS-2:** GSM-7 dışında tek bir karakter bile varsa (ş, ğ, ı, İ, küçük ç, emoji…) bütün mesaj UCS-2 olur. Birim = UTF-16 code unit sayısı. Sınır **70**.
- National shift table kullanılmaz.
- Extension tablosu: `^ { } \ [ ~ ] | €` ve form feed (GSM 03.38'in tamamı). Temel tabloda büyük `Ç`, `Ü`, `Ö`, `ü`, `ö` vardır; küçük `ç`, `ş`, `ğ`, `ı`, `İ` yoktur.
- UCS-2'de BMP dışı karakter (emoji) 2 birimdir (UTF-16 surrogate çifti).
- Değişken değerlerindeki satır sonu ve kontrol karakterleri render sırasında boşluğa çevrilir (SMS'e satır eklenemez, e-posta konusu header'a taşamaz). Değerler tek geçişte eklenir, yeniden ayrıştırılmaz.
- Hesap, **render edilmiş gerçek içerik** üzerinden yapılır. Şablon aşamasında en kötü durum tahmini, önizleme ve onayda bütün kitle için kesin hesap yapılır. Kesin hesap `deliveries`'e yazılan metindir.
- UI şunları gösterir: örnek alıcı için `UCS-2 · 64/70`, kitledeki encoding dağılımı, maksimum birim, ihlal sayısı.
- E-posta konusu: render sonrası rune sayısı ≤80.

## 10. API taslağı

> **Faz 6 durumu:** Aşağıdaki uç noktalar uygulandı (`internal/httpapi`); ayrıca `GET /info`, `GET /campaigns/{id}/stats`, `GET /campaigns/{id}/stream` (SSE: aralıklı `stats`, sonda `end`), `GET /campaigns/{id}/deliveries` (keyset imleç) ve `GET /campaigns/{id}/deliveries/{did}/attempts` vardır. Kimlik doğrulama yoktur. 500 yanıtı opaktır (`iç sunucu hatası`).

Taban yol: `/api/v1`. Hata gövdesi: `{ "error": { "code", "message", "details" } }`.

| Metot | Yol | Açıklama |
|---|---|---|
| `POST` | `/campaigns` | `{name, brief, channels}` |
| `GET` | `/campaigns`, `/campaigns/{id}` | Liste / detay |
| `POST` | `/campaigns/{id}/segment/generate` | Senkron. `{segment, explanation, unsupported_criteria, validation, audience, segment_version}` |
| `PUT` | `/campaigns/{id}/segment` | Elle AST düzenleme |
| `GET` | `/campaigns/{id}/audience` | Aşağıdaki örneğe bakın |
| `POST` | `/campaigns/{id}/content/generate` | SSE: `delta`, `repair`, `validation`, `done`, `error` (frontend `fetch` + `ReadableStream` kullanır) |
| `PUT` | `/campaigns/{id}/content` | `{sms_body, email_subject, email_body, base_content_version}` |
| `GET` | `/campaigns/{id}/content/preview?user_id=` | Örnek render + kitle geneli encoding/birim/ihlal istatistikleri |
| `POST` | `/campaigns/{id}/approve` | §6 |
| `POST` | `/campaigns/{id}/cancel` | §7.6 |
| `GET` | `/campaigns/{id}/stats` | Kanal × durum sayıları, `failed_by_reason` / `skipped_by_reason` / `cancelled_by_reason` kırılımları, `deadline_never_attempted`, throughput (§7.7.1) |
| `GET` | `/campaigns/{id}/stream` | SSE, saniyede bir `stats` |
| `GET` | `/campaigns/{id}/deliveries?status=&channel=&final_reason=&cursor=` | Sayfalı liste |
| `GET` | `/campaigns/{id}/deliveries/{did}/attempts` | Deneme geçmişi |

`GET /campaigns/{id}/audience` örnek yanıtı:

```json
{
  "matched": 412,
  "channels": {
    "sms":   { "eligible": 301, "no_consent": 88, "missing_address": 17, "invalid_address": 6 },
    "email": { "eligible": 344, "no_consent": 51, "missing_address": 12, "invalid_address": 5 }
  },
  "reachable_any_channel": 389,
  "samples": [ { "user_id": 17, "first_name": "Ayşe", "city": "İstanbul", "sms": "eligible", "email": "missing_address" } ]
}
```

### Sağlık ve metrikler

| Yol | Servis | Anlamı |
|---|---|---|
| `GET /healthz` | hepsi | Liveness. Bağımlılık kontrolü yok |
| `GET /readyz` | api | DB erişimi, migration'lar güncel, LLM konfigürasyonu geçerli. **Provider'a bakmaz** |
| `GET /readyz` | worker | DB erişimi, dispatcher döngüleri çalışıyor (lock sahibi olmak şart değil: yedek worker da hazırdır) |
| `GET /api/v1/health/delivery` | api | Kanal başına: son 60 saniyedeki başarı, 429 ve timeout oranları, p95, `healthy`/`degraded`/`down`/`unknown`, lock sahibi |
| `GET /metrics` | api, worker | Prometheus |

**Faz 6 durumu:** Faz 4'te ertelenen worker `/readyz`, `/metrics` ve `/api/v1/health/delivery` eklendi (D-21). Worker olayları ayrıca `slog` ile loglar. `scc_deliveries_total` ve `scc_queue_depth` her scrape'te veritabanından okunur (süreçler ve yeniden başlatmalar arası doğru); diğer metrikler `dispatch.Observer` kancalarından gelir ve süreç başınadır. Delivery health son 60 saniyedeki kayıtlı denemelerden hesaplanır (en az 5 deneme, aksi halde `unknown`; başarı ≥ %90 `healthy`, ≥ %50 `degraded`, altı `down`; iş bekleyip kilit sahibi yoksa `down`) ve provider'ı çağırmaz. Lock sahibi `pg_locks` ile `pg_stat_activity.application_name` birleşiminden okunur ve yalnızca geçerli veritabanıyla sınırlıdır (advisory kilitler veritabanı başınadır). Worker `/readyz` her dispatcher döngüsünün son 15 saniyede çalışmış olmasını ister. Kimlik doğrulama yoktur (demo kapsamı; README'de belirtilecek).

**Temel metrikler:**
- `scc_llm_calls_total{kind,outcome}`
- `scc_deliveries_total{channel,final_reason}`
- `scc_send_latency_seconds{channel}`
- `scc_throttled_total{channel}`
- `scc_retry_after_clamped_total{channel}`
- `scc_send_attempts_total{channel,class}`
- `scc_limiter_rate{channel}`
- `scc_dispatch_lock_held{channel}`
- `scc_queue_depth{channel,status}`

### Mock provider

| Metot | Yol | Açıklama |
|---|---|---|
| `POST` | `/sms/send`, `/email/send` | `Idempotency-Key` zorunlu |
| `GET` | `/admin/messages` | Kabul edilen mesajlar (`?channel=sms\|email`, `?limit=n`) |
| `GET` | `/admin/stats` | Sayaçlar, kanal başına saniye bazında pencere girişleri, key başına istek ve kabul sayaçları |
| `POST` | `/admin/chaos/rules` | Deterministik test kuralı ekler |
| `POST` | `/admin/reset` | Tabloyu, sayaçları, pencereyi ve kuralları sıfırlar |

Mock provider tek instance olarak çalıştırılır (bkz. §7.8, "Tek instance"); pencere ve sayaçlar süreç belleğindedir.

`PROVIDER_ADMIN=true` değilse tüm `/admin/*` yolları (her metotta) `404` döner. Admin uç noktaları gönderim yolunu etkilemez: pencereyi tüketmez, yalnızca okur ya da testler arasında sıfırlar.

**Gönderim isteği** (`Content-Type: application/json`, kanal yoldan gelir):

```jsonc
// POST /sms/send                       // POST /email/send
{ "to": "+905551234567",                { "to": "ayse@example.com",
  "body": "Merhaba Ayşe",                 "subject": "Selam",
  "sms_encoding": "GSM7" }                "body": "Merhaba Ayşe" }   // "GSM7" | "UCS2"
```

Zorunlu alanlar: SMS için `to`, `body`, `sms_encoding`; e-posta için `to`, `subject`, `body`. Bilinmeyen alan ve kanala uymayan alan (`subject` SMS'te, `sms_encoding` e-postada) **bozuk istek**tir. İstek gövdesi en çok 64 KiB.

**Yanıtlar:**

| Durum | Gövde | Kaydedilir | Not |
|---|---|---|---|
| `200` | `{"status":"accepted","channel":"sms","provider_message_id":"pm_…"}` | evet | |
| `200` + `Idempotent-Replay: true` | kayıttaki ilk yanıt, bayt bayt | — | Aynı key + aynı payload |
| `400` | `{"error":{"code":"INVALID_RECIPIENT\|INVALID_SUBJECT\|INVALID_BODY\|INVALID_SMS_ENCODING\|REJECTED_BY_PROVIDER","message":…}}` | evet | Kalıcı ret; replay edilir |
| `400` | `MISSING_IDEMPOTENCY_KEY` ya da `INVALID_REQUEST` | hayır | Bozuk istek |
| `422` | `IDEMPOTENCY_KEY_REUSED` | hayır | Aynı key, farklı payload |
| `429` + `Retry-After: <tam saniye>` | `RATE_LIMITED` | hayır | Kayan pencere ya da chaos |
| `5xx` (varsayılan `503`) | `PROVIDER_UNAVAILABLE` | hayır | Yalnızca chaos; `500` iç hata için |

Hata gövdesi her zaman `{"error":{"code":…,"message":…}}`. `to` doğrulaması `internal/contact` desenleriyle yapılır (E.164 / e-posta) ve baştaki-sondaki boşluğa izin vermez. Kayan pencere: kanal başına, 1 saniyelik yarı açık pencerede en çok `PROVIDER_RATE_LIMIT` giriş; reddedilen istek pencereye yazılmaz. `Retry-After` her zaman `PROVIDER_RETRY_AFTER`'ın tam saniyeye yukarı yuvarlanmış halidir (pencere 1 sn olduğundan bu her zaman yeterlidir).

**Chaos kuralı** (`POST /admin/chaos/rules`, `201` ve kural `id`'si döner; kurallar oranlardan önce değerlendirilir, ilk eşleşen kazanır):

```json
{ "match": { "idempotency_key": "…", "channel": "sms", "nth_request_for_key": 1 },
  "action": "drop_after_accept", "delay": "1s" }
```

`action`: `error_5xx` (`status` 500–599, varsayılan 503), `throttle_429`, `reject_permanent`, `drop_after_accept`. `match` alanlarının hepsi isteğe bağlıdır (boş alan her şeyle eşleşir). `delay`, `drop_after_accept` için commit'ten **sonra** bağlantı kesilmeden önce, diğerleri için işlemeden **önce** beklenir.

## 11. Frontend akışı

1. Brief ekranı.
2. Segment: kural açıklaması, `unsupported_criteria` uyarıları, **kanal başına kova tablosu** (uygun / izin yok / adres eksik / adres geçersiz), örnek kullanıcılar.
3. İçerik: canlı stream, encoding rozeti ve birim sayacı, ihlaller, elle düzenleme.
4. Önizleme ve onay: örnek alıcı, kitle istatistikleri, onay diyaloğu. Onay yanıtındaki gerçek sayılar önizlemeden farklıysa fark gösterilir.
5. Dashboard: SSE ile canlı sayaçlar. "Başarısız" kartı `final_reason`'a göre bölünür: reddedildi, deneme tükendi, 429 tükendi, hata tükendi ve ayrı renkte **süre aşımı (`retry_deadline_exceeded`)**. Süre aşımının "hiç denenmedi" alt sayısı da gösterilir. Her neden tıklanınca filtrelenmiş delivery listesine gider. Ayrıca belirsiz iptaller (`cancelled_outcome_unknown`), iptal butonu, gönderim sağlığı ve lock sahibi gösterilir.

**Faz 8 durumu (D-22):** Beş adım `web/src` altında uygulandı. Gezinti `#/campaigns/<id>/<adım>` hash adresiyle yapılır, yeni bağımlılık yoktur; açılabilen adımlar kampanya durumundan türetilir. Segment JSON'u elle düzenlenebilir (`PUT /segment`). İçerik akışı `fetch` + `ReadableStream` ile okunur; yazarken görülen birim sayacı istemcide hesaplanır ve "tahmini" diye etiketlenir, bağlayıcı sayılar önizleme ve onaydır. Onay bir diyalogla istenir; `RECIPIENT_LIMIT_EXCEEDED` ve `VALIDATION_FAILED` ayrıntılarıyla gösterilir. Dashboard akışı koparsa yeniden bağlanır, `end` sonrası bağlanmaz; gönderim sağlığı 5 saniyede bir okunur. Başarısızlık kırılımı kampanya genelidir (§7.7.1).

## 12. Test stratejisi (özet)

| Seviye | Kapsam |
|---|---|
| Unit | segment validator/derleyici (injection denemeleri dahil), SMS encoding/birim, şablon, retry kararı (tablo bazlı: sayaçlar, `Retry-After` sınırı, deadline), pacer (sahte saat) |
| LLM | Mock senaryolar: onarım başarısı, onarım tükenmesi, bozuk JSON, timeout, stream fixture'ı |
| Entegrasyon (Postgres) | Onay tx (çift onay, versiyon uyuşmazlığı, rollback, adres kovaları), snapshot trigger'ı (payload korunur, operasyonel alanlar serbest, kolon kapsaması, §4.5), pre-send tx'in tüm dalları, deadline sweeper, iptal tablosu, claim/lease/fencing, iki worker ile advisory lock devri |
| E2E (`tests/e2e`, gerçek binary'ler süreç olarak) | §7.8'deki ack-loss senaryoları (`provider_requests ≤ attempt_count`), SIGKILL ile worker çökmesi, eşzamanlı aynı key; toplu chaos koşusu; provider tarafında her takvim saniyesinde ve her kayan 1 saniyelik pencerede ≤100 istek |
| Frontend (`web/src/__tests__`, Vitest + jsdom, `fetch` taklit edilir) | Birim sayacı (Go ile aynı sınırlar), kova tablosu, SSE ayrıştırıcı ve iki SSE store'u (içerik üretimi, dashboard yeniden bağlanma), onay akışı (sürümler, idempotent tekrar, önizleme farkı, ret türleri), başarısızlık nedeni kırılımı (süre aşımı ayrı), segment ve içerik ekranları, hash gezintisi, API istemcisi. Gerçek backend çağrılmaz |

**Komutlar:**
- `make test`: Go unit + entegrasyon testleri (`-race`, compose Postgres'i otomatik başlatır) ve frontend testleri.
- `make go-test`: yalnızca Go unit testleri (DB gerekmez).
- `make test-integration`: Go unit + `integration` build tag'li testler. Her test `TEST_DATABASE_URL` sunucusunda kendine ait, migrate edilmiş geçici bir veritabanı açar ve test bitince siler. Değişken yoksa testler **atlanmaz, başarısız olur**.
- `make lint`: `golangci-lint` + `eslint` + `vue-tsc`.
- `make test-e2e`: `tests/e2e` (`integration` + `e2e` tag'leri, `-race`): binary'leri derler ve süreç olarak compose Postgres'e karşı çalıştırır. Birkaç dakika sürer; `make test` ve `make check`'e dahil değildir. `make e2e-lint` aynı paketi `go vet` ve `golangci-lint` ile denetler (genel lint `integration` tag'iyle çalıştığı için e2e dosyalarını görmez).

**CI** (GitHub Actions) Faz 0'dan itibaren şu adımları **gerçekten** çalıştırır:
- Go: `go build ./...`, `go vet ./...`, `golangci-lint`, `go test -race ./...`.
- Frontend: `npm ci`, `eslint`, `vue-tsc`, `vitest run`, `vite build`.
- Compose dosyası doğrulaması ve Docker image build'leri.
- E2E (Faz 7'den itibaren ayrı job): `make e2e-lint`, `make test-e2e`.

Henüz testi olmayan paketler `go test` çıktısında `[no test files]` olarak görünür ve CI özetinde **"test yok"** diye listelenir. Boş veya içeriksiz testlerle kapsam varmış gibi gösterilmez. Hangi alanın hangi fazda test kazanacağı [`DEVELOPMENT_PLAN.md`](DEVELOPMENT_PLAN.md)'de yazılıdır.

### CHECK kısıtlarında NULL tuzağı

SQL `CHECK` kısıtı, ifadesi `NULL` (bilinmiyor) olduğunda **geçer**. Faz 1 testleri bunu iki yerde yakaladı: `final_reason` NULL olan bir `failed` satırı ve `sms_encoding` NULL olan bir SMS kabul ediliyordu. NULL olabilen kolonlara bakan kısıtlar `coalesce(<ifade>, false)` ile yazılır ve her kısıt için NULL vakasını içeren bir negatif test bulunur (`internal/store/constraints_integration_test.go`).
