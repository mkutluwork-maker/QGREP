# qgrep — Hızlı Kod Arama ve Değiştirme Aracı

ripgrep tarzında dosyalarda/kod satırlarında **arama** yapan, eşleşmeleri
**yerinde değiştirebilen** ve yapay zekânın kolayca kullanabileceği
(**JSON + özet + diff**) bir komut satırı aracı. Go ile yazılmıştır;
tek dosyalık çalıştırılabilir (`qgrep` / `qgrep.exe`) üretir.

**Depo:** https://github.com/mkutluwork-maker/QGREP

---

## Hızlı Başlangıç

```bash
# 1) Projeyi indir
git clone https://github.com/mkutluwork-maker/QGREP
cd QGREP
```

**Çalıştırma (Windows):** Depoda hazır `qgrep.exe` olduğu için derlemeden
doğrudan kullanabilirsin:

```powershell
.\qgrep.exe "TODO" .                                  # klasörde ara
.\qgrep.exe -i todo .                                 # harf duyarsız
.\qgrep.exe -json "TODO" .                            # JSON çıktı (yapay zeka için)
cat dosya.txt | .\qgrep.exe TODO                      # pipe ile ara
.\qgrep.exe -replace "YENI" "ESKI" dosya.txt          # diff önizleme (dosya değişmez)
.\qgrep.exe -replace "YENI" -w -backup "ESKI" dosya.txt  # gerçekten değiştir + yedek
```

**Çalıştırma (Linux/macOS):** Aynı komutlar, `.\qgrep.exe` yerine `./qgrep`.

**Kaynaktan derlemek istersen (Go 1.21+):**

```bash
go build -o qgrep .                                   # Linux/macOS
GOOS=windows GOARCH=amd64 go build -o qgrep.exe .     # Windows .exe
```

**Görsel arayüz (Görsel Programlama dersi):**

```bash
pip install PyQt5
python qgrep_gui.py
```

> Not: `qgrep_gui.py`, `qgrep.exe` ile **aynı klasörde** olmalı.

---

## Neden qgrep? (ripgrep'e göre farkı)

ripgrep saf arama hızında çok güçlüdür. qgrep'in farkı, bir yapay zekâ ajanının
gerçekten değer vereceği yerlerde:

- **Tek araçla bul + düzelt.** ripgrep dosyayı değiştiremez (find için ayrı,
  replace için `sed`/`sd` gerekir). qgrep tek komutta bulur, **diff önizler**,
  onaylayınca yazar ve yedek alır.
- **Yapay zekâ dostu JSON.** Her aramada satır/sütun/eşleşme metni + bir
  **`summary`** (taranan dosya, eşleşme sayısı, süre). AI "ne oldu"yu net görür.
- **Akıllı varsayılanlar.** `.git`, `node_modules`, `vendor`, `dist` gibi ağır
  klasörler otomatik atlanır → naif `grep -r`'den daha hızlı ve daha temiz.

---

## 1. Derleme

Go 1.21+ gerekir.

```bash
go build -o qgrep .                                  # Linux/macOS
GOOS=windows GOARCH=amd64 go build -o qgrep.exe .    # Windows .exe
```

Çıkan dosya tek başına çalışır, bağımlılık yoktur.

---

## 2. Kullanım

```bash
qgrep [bayraklar] <desen> [klasör]
```

### Arama

```bash
qgrep "func main" .          # arama
qgrep -i todo .              # harf duyarsız
qgrep -F "a[0]" .            # düz metin (regex değil)
qgrep -word log .            # sadece tam "log" kelimesi
qgrep -C 2 TODO ./src        # 2 satır bağlam
qgrep -ext go,py TODO .      # sadece .go ve .py
qgrep -count ERROR ./logs    # sadece say
qgrep -l import ./src        # sadece eşleşen dosya adları
```

### Pipe (sistem programlama H6)

```bash
cat dosya.txt | qgrep TODO   # başka komutun çıktısında ara
ps aux | qgrep python        # çalışan süreçlerde ara
```

### Bash script — çıkış kodu (H4/H5)

Eşleşme bulursa **0**, bulamazsa **1** döner:

```bash
if cat log.txt | qgrep -count "HATA" > /dev/null; then
    echo "Logda hata var!"
fi
```

### Değiştirme (ripgrep bunu yapamaz)

```bash
qgrep -replace "yeniAd" "eskiAd" .            # diff önizleme (dosya değişmez)
qgrep -replace "yeniAd" -w -backup "eskiAd" . # gerçekten yaz + .bak yedeği
```

Regex grupları: `qgrep -replace 'log.Error($1)' 'print\((.*)\)' .`

### Yapay zekâ için JSON

```bash
qgrep -json "TODO" .
```

```json
{
  "pattern": "TODO",
  "summary": { "files_searched": 120, "files_matched": 5, "matches": 23, "elapsed_ms": 12 },
  "results": [
    { "path": "src/app.go",
      "matches": [ { "line": 5, "col": 4, "end": 8, "match": "TODO", "text": "// TODO: ..." } ] }
  ]
}
```

---

## 3. Bayraklar

| Bayrak       | Açıklama |
|--------------|----------|
| `-i`         | harf duyarsız |
| `-F`         | düz metin ara (regex değil) |
| `-word`      | sadece tam kelime |
| `-A n / -B n`| sonra / önce n satır bağlam |
| `-C n`       | önde ve arkada n satır bağlam |
| `-json`      | JSON çıktı (özet + detay) |
| `-replace s` | eşleşmeyi `s` ile değiştir |
| `-w`         | değişikliği gerçekten yaz |
| `-backup`    | yazmadan önce `.bak` yedeği |
| `-ext list`  | sadece bu uzantılar |
| `-a`         | her şeyi tara (.git, node_modules, gizliler dahil) |
| `-hidden`    | gizli dosyaları da tara |
| `-max-count n`| dosya başına en çok n eşleşme |
| `-l`         | sadece eşleşen dosya adları |
| `-count`     | sadece eşleşme sayısı |
| `-j n`       | paralel işçi sayısı |
| `-no-color`  | renksiz çıktı |

---

## 4. Mimari

1. **Üretici:** klasör özyinelemeli gezilir; ağır/gizli klasörler atlanır.
2. **İşçi havuzu:** CPU çekirdeği kadar goroutine dosyaları **paralel** tarar.
3. **Hız:** düz metin desende SIMD destekli `bytes.Index`; baytlar üzerinde
   satır gezme; `-count` için tampon üzerinde doğrudan sayım.
4. **Çıktı:** metin (renkli + diff) veya JSON (özet istatistik dahil).

---

## 5. Görsel Arayüz (PyQt5) — Görsel Programlama dersi

`qgrep_gui.py`, arka planda `qgrep`'i çalıştıran masaüstü uygulamasıdır.
Kullanıcı kelimeyi/klasörü seçer; arayüz `qgrep -json ...` çalıştırır ve sonucu
tabloya döker. Değiştirme de yapılabilir.

```bash
pip install PyQt5
python qgrep_gui.py
```

`qgrep.exe`, `qgrep_gui.py` ile **aynı klasörde** olmalı. Arayüz arama yapmaz;
sistem dersinde yazılan aracı çağırıp görselleştirir.

---

## 6. Yapay zekâ değerlendirmesi

`AGENT.md` dosyası, qgrep'i değerlendirecek bir yapay zekâya verilebilecek
kısa kullanım rehberidir (komutlar + JSON şeması). AI bu sayede qgrep'in en
güçlü özelliklerini —tek araçla bul+düzelt, JSON, diff— doğru kullanır.

---

## 7. Yol haritası

- [ ] Tam `.gitignore` desteği (şu an yaygın klasörler atlanıyor).
- [ ] Büyük dosyalar için memory-map (mmap) okuma.
- [ ] Akış halinde (streaming) çıktı — devasa repolar için.
- [ ] MCP sunucu sarmalayıcı (yapay zekâ doğrudan tool olarak çağırsın).
