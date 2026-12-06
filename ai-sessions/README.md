# AI oturumları

Bu klasör, Smart Campaign Composer'ın geliştirildiği Claude Code oturumlarını iki biçimde içerir:

- **`exports/*.zip`: teslim biçimi.** Claude masaüstü uygulamasının oturum menüsündeki **Export** ile alınan zip'ler (konuşma kaydı `transcript.jsonl`, alt ajan kayıtları, oturum meta verisi). Kişisel ve gizli bilgiler temizlendi, başka hiçbir şey değişmedi: dosya adları, sırası ve JSON yapısı aynıdır.
- **`NN-*.md`: okunabilir kopya.** Aynı oturumların GitHub'da doğrudan okunabilen Markdown dökümleri.

İkisi de gerçek oturum kayıtlarından üretildi; sırası, kullanıcı mesajları, Claude'un yanıtları, araç çağrıları ve araç sonuçları korunmuştur. Hiçbir oturum yeniden yazılmadı, özetlenmedi veya tamamlanmadı.

## Oturumlar

| # | Oturum (okunabilir kopya) | Başlangıç (UTC) | Kapsam |
|---|---|---|---|
| 01 | [Smart Campaign Composer case analizi](01-smart-campaign-composer-case-analizi.md) | 2026-12-05 14:37 | Case analizi, mimari ve kararlar, Faz 0 (iskelet, araç zinciri, CI), Faz 1 (şema ve seed) |
| 02 | [Faz 2 uygulaması](02-faz-2-uygulamasi.md) | 2026-12-05 17:47 | Faz 2: segment, içerik, kitle |
| 03 | [Faz 3 geliştirme planı](03-faz-3-gelistirme-plani.md) | 2026-12-05 18:35 | Faz 3 (mock provider) ve Faz 4 (gönderim çekirdeği, inceleme düzeltmeleri) |
| 04 | [Faz 5 uygulama planı](04-faz-5-uygulama-plani.md) | 2026-12-06 09:19 | Faz 5 (LLM katmanı) ve Faz 6 (kampanya servisi ve API) |
| 05 | [Faz 7 planlama ve değerlendirme](05-faz-7-planlama-ve-degerlendirme.md) | 2026-12-06 10:39 | Faz 7: uçtan uca güvenilirlik testleri |
| 06 | [Faz 8 uygulama planı](06-faz-8-uygulama-plani.md) | 2026-12-06 11:33 | Faz 8: frontend |
| 07 | [Smart Campaign Composer Faz 9 planlaması](07-smart-campaign-composer-faz-9-planlamasi.md) | 2026-12-06 12:36 | Faz 9: tutarlılık kontrolü, README, son belgeler, bu klasör, temiz kurulum doğrulaması (yalnızca Markdown, zip'i yok; aşağıdaki nota bakın) |

Satırların export'u `exports/` altında aynı adla `.zip` olarak durur (ör. `exports/01-smart-campaign-composer-case-analizi.zip`); **bu yalnızca 01–06 için geçerlidir; 07'nin zip'i yoktur.** Oturum başlıkları uygulamanın verdiği başlıklardır; bir oturum birden fazla fazı kapsayabildiği için "Kapsam" sütunu eklendi. Oturum 01'deki web-fetch alt ajanının dökümü o dosyanın sonundadır.

## Okunabilir kopyada neler dahil değil

Bu bölüm yalnızca Markdown dökümleri içindir; `exports/` içindeki zip'ler kaydın tamamını (sistem prompt'u ve ekler dahil) taşır.

- **Bu klasördeki dökümler yalnızca bu bilgisayardaki Claude Code oturumlarıdır** (`~/.claude/projects/` altındaki proje kayıtları). Bu kayıtların dışında yürütülen sohbetler buraya eklenmedi ve yeniden üretilmedi.
- **Oturum 07 eksiktir.** `07-….md` (Faz 9 planlaması) yalnızca Markdown dökümünün alındığı ana kadarını içerir. Aynı oturumun sonraki işleri (monitor düzeltmesi, D-18 iptal yarışı kaydı, zip'lerin temizlenmesi, belge düzeltmeleri) bu dökümde **yoktur**; geliştiricinin kararıyla bu oturumun Export zip'i alınmadı ve `exports/` içinde yoktur (yalnızca 01–06). Bir oturum kendi son yanıtını kendi export'una dahil edemez.
- **Thinking blokları:** Kayıtlarda yalnızca şifreli imza olarak, metni boş biçimde saklanır; dışa aktarılacak içerikleri yoktur.
- **Harness ekleri:** Sistem prompt'u, araç listeleri, ortam bilgisi, hesap ve organizasyon kimlikleri, `<system-reminder>` blokları çıkarıldı. Bunlar geliştirme sürecinin parçası değil, uygulamanın her oturuma eklediği bağlamdır.
- **Uzun araç sonuçları kısaltıldı:** araç sonucu (komut çıktısı, okunan dosya) 2.500 karakterde kesilir ve kesilen kısmın uzunluğu yazılır. Araç girdileri (komutlar, yazılan dosyalar, düzenlemeler) kesilmeden aktarılır.

## Biçim ve doğruluk

Case, oturumların Claude Code'dan dışa aktarılmasını istiyor. `exports/` içindeki zip'ler uygulamanın kendi Export çıktısıdır; yalnızca temizlenmiştir. Export içindeki `transcript.jsonl`, uygulamanın `~/.claude/projects/` altında tuttuğu ham kayıtla temizleme öncesi bayt bayt aynıydı. Temizlemeden sonra her zip'in dosya listesi ve satır sayısı aslıyla karşılaştırıldı, her JSON satırının hâlâ ayrıştırıldığı betik tarafından denetlendi.

Markdown dökümleri aynı ham kayıtlardan üretildi: kullanıcı mesajları, Claude'un yanıtları, her araç çağrısı (adı ve tam girdisi) ve her araç sonucu aynı sırayla yer alır.

Markdown dökümleri ham kayıtlarla karşılaştırıldı: her oturumda kullanıcı mesajı, Claude metin yanıtı, araç çağrısı ve araç sonucu sayıları birebir tutuyor; hiçbiri düşmedi.

## Temizleme

[`export_sessions.py`](export_sessions.py) (Markdown) ve [`scrub_exports.py`](scrub_exports.py) (zip'ler) her metne aynı kuralları uygular:

- **Kişisel bilgiler:** Geliştiricinin adı ve soyadı `<kullanıcı>`, GitHub kullanıcı adı `<github-user>`, bilgisayardaki kullanıcı adı (dosya yollarında) `<user>` olarak değiştirildi. Bu terimler betiğe komut satırından (`--redact`) verilir; gerçek değerleri repoya yazılmaz.
- **E-posta adresleri:** Test ve fixture'larda kullanılan sahte alan adları (`example.com` vb., betikteki liste) dışındaki her adres `<redacted-email>` oldu.
- **Gizli bilgiler:** Anthropic, OpenAI, GitHub, Slack ve AWS anahtar biçimleri, `Bearer` token'ları ve dolu bir `ANTHROPIC_API_KEY=` değeri `<redacted-secret>` ile değiştirilir. Kayıtlarda gerçek bir anahtar bulunmadı. `sk-ant-secret-value`, `internal/config` testindeki sahte bir değerdir ve bilerek bırakıldı.
- **Paylaşım bağlantıları:** claude.ai artifact bağlantıları ve sandbox frame adresleri erişim anahtarı gibi çalıştığı için `<redacted-share-link>` oldu (case dokümanının bağlantısı dahil).
- **Hesap kimlikleri (yalnızca zip'ler):** Organizasyon kimliği (`organizationUuid`) ve hash'lenmiş hesap kimlikleri (`account`), geçtikleri her yerde `<redacted-id>` oldu. Ekran görüntüleri (Faz 8 oturumu) yalnızca demo uygulamasını ve sahte seed verisini gösterir; değiştirilmeden bırakıldı.

İki betik de `--check` ile çıktıyı tekrar tarar: izin listesi dışında e-posta, anahtar biçimi, paylaşım bağlantısı veya `--redact` terimlerinden biri kalırsa betik sıfırdan farklı bir kodla çıkar.

## Yeniden üretme

```bash
python3 -I ai-sessions/export_sessions.py \
  --src ~/.claude/projects/<proje-klasörü> --out ai-sessions \
  --redact '<Ad Soyad>=<kullanıcı>' --redact '<github-kullanıcı-adı>=<github-user>' --redact '<yerel-kullanıcı>=<user>'
python3 -I ai-sessions/export_sessions.py --check --out ai-sessions --redact ...

# Uygulamadan alınan Export zip'leri (temizlenmemiş zip'ler repoya girmemeli):
python3 -I ai-sessions/scrub_exports.py --out ai-sessions/exports --redact ... session-export-*.zip
python3 -I ai-sessions/scrub_exports.py --check --out ai-sessions/exports --redact ...
```

`INDEX.generated.md` betiğin ürettiği ham listedir (oturum başına kullanıcı mesajı sayısı dahil).
