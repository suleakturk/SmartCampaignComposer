# AI oturumları

Bu klasör, Smart Campaign Composer'ın geliştirildiği Claude Code oturumlarının temizlenmiş dökümlerini içerir. Dökümler gerçek oturum kayıtlarından üretildi; sırası, kullanıcı mesajları, Claude'un yanıtları, araç çağrıları ve araç sonuçları korunmuştur. Hiçbir oturum yeniden yazılmadı, özetlenmedi veya tamamlanmadı.

## Oturumlar

| # | Oturum | Başlangıç (UTC) | Kapsam |
|---|---|---|---|
| 01 | [Smart Campaign Composer case analizi](01-smart-campaign-composer-case-analizi.md) | 2026-12-05 14:37 | Case analizi, mimari ve kararlar, Faz 0 (iskelet, araç zinciri, CI), Faz 1 (şema ve seed) |
| 02 | [Faz 2 uygulaması](02-faz-2-uygulamasi.md) | 2026-12-05 17:47 | Faz 2: segment, içerik, kitle |
| 03 | [Faz 3 geliştirme planı](03-faz-3-gelistirme-plani.md) | 2026-12-05 18:35 | Faz 3 (mock provider) ve Faz 4 (gönderim çekirdeği, inceleme düzeltmeleri) |
| 04 | [Faz 5 uygulama planı](04-faz-5-uygulama-plani.md) | 2026-12-06 09:19 | Faz 5 (LLM katmanı) ve Faz 6 (kampanya servisi ve API) |
| 05 | [Faz 7 planlama ve değerlendirme](05-faz-7-planlama-ve-degerlendirme.md) | 2026-12-06 10:39 | Faz 7: uçtan uca güvenilirlik testleri |
| 06 | [Faz 8 uygulama planı](06-faz-8-uygulama-plani.md) | 2026-12-06 11:33 | Faz 8: frontend |
| 07 | [Smart Campaign Composer Faz 9 planlaması](07-smart-campaign-composer-faz-9-planlamasi.md) | 2026-12-06 12:36 | Faz 9: tutarlılık kontrolü, README, son belgeler, bu klasör, temiz kurulum doğrulaması |

Oturum başlıkları uygulamanın verdiği başlıklardır; bir oturum birden fazla fazı kapsayabildiği için "Kapsam" sütunu eklendi. Oturum 01'deki web-fetch alt ajanının dökümü o dosyanın sonundadır.

## Neler dahil değil

- **Bu klasördeki dökümler yalnızca bu bilgisayardaki Claude Code oturumlarıdır** (`~/.claude/projects/` altındaki proje kayıtları). Bu kayıtların dışında yürütülen sohbetler buraya eklenmedi ve yeniden üretilmedi.
- **Oturum 07, son dışa aktarmanın yapıldığı ana kadardır.** Faz 9 raporu ve commit öncesi son düzeltmeler dahildir; yalnızca dışa aktarma komutundan sonraki son yanıt (değişiklik özeti) dökümde yoktur, çünkü bir oturum kendisini bitmeden dışa aktaramaz.
- **Thinking blokları:** Kayıtlarda yalnızca şifreli imza olarak, metni boş biçimde saklanır; dışa aktarılacak içerikleri yoktur.
- **Harness ekleri:** Sistem prompt'u, araç listeleri, ortam bilgisi, hesap ve organizasyon kimlikleri, `<system-reminder>` blokları çıkarıldı. Bunlar geliştirme sürecinin parçası değil, uygulamanın her oturuma eklediği bağlamdır.
- **Uzun araç sonuçları kısaltıldı:** araç sonucu (komut çıktısı, okunan dosya) 2.500 karakterde kesilir ve kesilen kısmın uzunluğu yazılır. Araç girdileri (komutlar, yazılan dosyalar, düzenlemeler) kesilmeden aktarılır.

## Biçim ve doğruluk

Case, oturumların Claude Code `/export` ile ya da claude.ai paylaşım bağlantısıyla dışa aktarılmasını istiyor. Buradaki dökümler `/export` çıktısının kendisi değil; Claude Code'un aynı oturumlar için tuttuğu ham kayıtlardan (`*.jsonl`) üretilmiş Markdown dökümleridir. İçerik olarak `/export` metnini kapsar: kullanıcı mesajları, Claude'un yanıtları, her araç çağrısı (adı ve tam girdisi) ve her araç sonucu aynı sırayla yer alır. Bu yol, temizlemenin her oturuma aynı kurallarla ve denetlenebilir biçimde uygulanması için seçildi.

Dışa aktarma sonrası ham kayıtlarla karşılaştırıldı: her oturumda kullanıcı mesajı, Claude metin yanıtı, araç çağrısı ve araç sonucu sayıları birebir tutuyor; hiçbiri düşmedi.

## Temizleme

[`export_sessions.py`](export_sessions.py) her metne şunları uygular:

- **Kişisel bilgiler:** Geliştiricinin adı ve soyadı `<kullanıcı>`, GitHub kullanıcı adı `<github-user>`, bilgisayardaki kullanıcı adı (dosya yollarında) `<user>` olarak değiştirildi. Bu terimler betiğe komut satırından (`--redact`) verilir; gerçek değerleri repoya yazılmaz.
- **E-posta adresleri:** Test ve fixture'larda kullanılan sahte alan adları (`example.com` vb., betikteki liste) dışındaki her adres `<redacted-email>` oldu.
- **Gizli bilgiler:** Anthropic, OpenAI, GitHub, Slack ve AWS anahtar biçimleri, `Bearer` token'ları ve dolu bir `ANTHROPIC_API_KEY=` değeri `<redacted-secret>` ile değiştirilir. Kayıtlarda gerçek bir anahtar bulunmadı. `sk-ant-secret-value`, `internal/config` testindeki sahte bir değerdir ve bilerek bırakıldı.
- **Paylaşım bağlantıları:** claude.ai artifact bağlantıları ve sandbox frame adresleri erişim anahtarı gibi çalıştığı için `<redacted-share-link>` oldu (case dokümanının bağlantısı dahil).

Dışa aktarmadan sonra `--check` ile çıktı tekrar taranır: izin listesi dışında e-posta, anahtar biçimi, paylaşım bağlantısı veya `--redact` terimlerinden biri kalırsa betik sıfırdan farklı bir kodla çıkar.

## Yeniden üretme

```bash
python3 -I ai-sessions/export_sessions.py \
  --src ~/.claude/projects/<proje-klasörü> --out ai-sessions \
  --redact '<Ad Soyad>=<kullanıcı>' --redact '<github-kullanıcı-adı>=<github-user>' --redact '<yerel-kullanıcı>=<user>'
python3 -I ai-sessions/export_sessions.py --check --out ai-sessions --redact ...
```

`INDEX.generated.md` betiğin ürettiği ham listedir (oturum başına kullanıcı mesajı sayısı dahil).
