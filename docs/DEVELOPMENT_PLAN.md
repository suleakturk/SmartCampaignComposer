# Geliştirme Planı

Fazlar sırayla uygulanır. Her faz yalnızca kendi sınırındaki dosyalara dokunur ve bitiminde testleri yeşil olur. Bir sonraki faza onay alınmadan geçilmez.

Durum işaretleri: ⬜ başlanmadı · 🟨 sürüyor · ✅ tamamlandı.

| Faz | Durum | Dosyalar / sorumluluk | Doğrulama testleri |
|---|---|---|---|
| **0. İskelet ve araç zinciri** | ✅ | `go.mod`, `Makefile`, `docker-compose.yml`, `build/*.Dockerfile`, `build/nginx`, `build/postgres/init.sql`, `.env.example`, `.golangci.yml`, `.github/workflows/ci.yml`, `scripts/test-inventory.sh`, `internal/config`, `internal/httpserver`, `cmd/{api,worker,mockprovider}` (yalnızca config + `/healthz`), `web/` iskeleti (Vue 3 + Vite + TS + Pinia + Vitest + ESLint) | `internal/config`: `LLM_PROVIDER` eksik veya geçersizse ve `anthropic` + key yokken açık hata; varsayılanlar; süre ve tamsayı parse hataları; `LEASE_DURATION > SEND_TIMEOUT` kuralı. `internal/httpserver`: `/healthz` yanıtı. `web`: uygulama kabuğu render testi. CI: build, vet, lint, `test -race`, eslint, vue-tsc, vitest, vite build, compose config, image build |
| **1. Şema ve seed** | ✅ | `migrations/{scc,provider}` + `migrations/migrations.go` (embed), `cmd/migrate`, `cmd/seed`, `internal/store` (pool, migrator, şema kolon listeleri), `internal/contact` (adres desenleri), `internal/seed` (üretim + yükleme), `internal/testutil/pgtest`; compose'a `migrate` ve `seed` job'ları; `make test` entegrasyonu kapsar | Migration up → down → up (iki DB), down sonrası fonksiyon kalmaması, eşzamanlı migrate; seed deterministik (Go ve iki ayrı DB parmak izi), eksik/hatalı adres + izinsiz kullanıcı + 30 gün sepet terk edenler mevcut, Go ve SQL adres sınıflandırması aynı sayıları veriyor; **snapshot trigger testi** (tam worker yaşam döngüsü tüm operasyonel kolonları güncelleyebiliyor, 13 payload kolonunun her biri `P0001` ile reddediliyor, değişmeyen değer kabul ediliyor, kolon kapsaması); kampanya trigger'ı (onay sonrası 14 kolon donuk, operasyonel kolonlar serbest); `attempt_count ≤ 8`, sayaç tutarlılığı, `final_reason`↔durum, lease alanları, SMS 160/70, konu ≤80, tekil alıcı-kanal, delete reddi, provider kayıt kısıtları |
| **2. Saf domain mantığı** | ⬜ | `internal/segment`, `internal/content`, `internal/audience` | Validator tablo testleri; derleyici SQL snapshot'ı; injection denemesi içeren string'ler parametre olarak kalıyor; GSM-7/UCS-2 birim tablosu (Türkçe, extension karakterleri, emoji); kova toplamı segmente uyan sayıya eşit |
| **3. Mock provider** | ⬜ | `internal/mockprovider`, `cmd/mockprovider` (gerçek handler'lar) | Replay birebir aynı yanıt; aynı key ile 20 eşzamanlı istek → tek kayıt; farklı payload → 422; 429/5xx kaydedilmiyor; `drop_after_accept` commit'ten sonra yanıtı düşürüyor; kayan pencere 429 |
| **4. Gönderim çekirdeği** | ⬜ | `internal/delivery`, `internal/ratelimit`, `internal/dispatch`, `cmd/worker` | Retry kararı tablo testi (`retry_deadline_exceeded` dahil); pacer sahte saatle pencere başına ≤100 ve burst 1; pre-send tx'in tüm dalları; **deadline sweeper**; `attempt_count` semantiği (`leased` lease dolunca artmıyor; pre-send sonrası çökmede artıyor); fencing; iki worker arasında lock devri ve heartbeat kopunca durma; iptal tablosu |
| **5. LLM katmanı** | ⬜ | `internal/llm` (`mock`, `anthropic`, onarım döngüsü) | Onarımla başarı, onarım tükenmesi, bozuk JSON, timeout, stream fixture parse'ı |
| **6. Kampanya servisi ve API** | ⬜ | `internal/campaign`, `internal/httpapi`, `internal/health`, `cmd/api` | Onay tx (çift onay, versiyon uyuşmazlığı, limit rollback'i, boş kitle, adres kovaları, kullanıcı verisi değişince snapshot'ın sabit kalması); stats `failed_by_reason` ve `deadline_never_attempted`; SSE formatı; provider kapalıyken `/readyz` yeşil |
| **7. E2E güvenilirlik** | ⬜ | `tests/e2e` | Ack-loss, worker çökmesi, eşzamanlı key, toplu chaos (duplicate yok, `provider_requests ≤ attempt_count`), provider tarafında her saniye ≤100 |
| **8. Frontend** | ⬜ | `web/src/**` | Vitest: birim sayacı, kova tablosu, SSE store'u, onay akışı, başarısızlık nedeni kırılımı (süre aşımı ayrı) |
| **9. Teslim** | ⬜ | `README.md`, `DECISIONS.md`'nin son hali, `ai-sessions/` | Temiz checkout'ta `docker compose up` ve `make test` |

## Test kapsamı dürüstlüğü

- Testi henüz olmayan paketler `go test` çıktısında `[no test files]` olarak kalır. CI özetinde de "test yok" diye listelenir (`scripts/test-inventory.sh`).
- Kapsamı şişiren boş veya içeriksiz testler yazılmaz.
- Faz 0 sonunda testi olmayanlar: `cmd/*` (yalnızca kablolama içeriyor, kendi davranışı yok). Bu paketlerin davranışı Faz 3, 4 ve 6'da test edilecek.
- Faz 1 sonunda listeye eklenenler: `cmd/migrate`, `cmd/seed` (kablolama; çalıştıkları compose ile doğrulandı ama otomatik test yok), `migrations` (yalnızca embed; içeriği `internal/store` entegrasyon testlerinde çalıştırılıyor) ve `internal/testutil/pgtest` (test yardımcısı; her entegrasyon testi onu kullanıyor). Bu dolaylı kapsam, kendi testleri varmış gibi gösterilmiyor.
