// qgrep — hızlı kod arama ve DEĞİŞTİRME aracı (ripgrep alternatifi).
//
// Bu aracın asıl gücü: tek komutta hem ARAMA hem DEĞİŞTİRME yapması ve
// her şeyi yapay zekânın kolayca okuyabileceği JSON + diff önizlemesiyle
// vermesi. ripgrep dosyayı değiştiremez; qgrep bulur, gösterir ve düzeltir.
//
// Mimari:
//   1) Klasör özyinelemeli gezilir; ağır klasörler (.git, node_modules ...)
//      varsayılan atlanır (ripgrep gibi) — temiz ve hızlı sonuç.
//   2) Worker havuzu dosyaları PARALEL tarar (çok çekirdek = hız).
//   3) Sonuçlar toplanır, JSON'da bir "summary" (özet/istatistik) ile sunulur.
//   4) -replace ile güvenli değiştirme: önce diff önizleme, -w ile yazma.
//
// Derleme:  go build -o qgrep .
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Varsayılan atlanan klasörler (ripgrep'in .gitignore davranışına benzer mantık).
// Bunlar çoğu projede gereksiz/devasa olur; -a ile dahil edilebilir.
var defaultIgnoreDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "dist": true,
	"build": true, "target": true, "__pycache__": true, ".venv": true,
	"venv": true, ".idea": true, ".vscode": true, ".next": true,
	"bin": true, "obj": true,
}

// Sayaç: kaç dosya gerçekten tarandı (istatistik için, atomik=iş parçacığı güvenli).
var filesScanned atomic.Int64

// ---------------------------------------------------------------------------
// Yapılandırma
// ---------------------------------------------------------------------------

type Config struct {
	Pattern     string
	Root        string
	RootDefault bool
	IgnoreCase  bool     // -i
	Fixed       bool     // -F : deseni düz metin say (regex değil)
	Word        bool     // -word : sadece tam kelime eşleşsin
	Before      int      // -B
	After       int      // -A
	JSON        bool     // -json
	Replace     string   // -replace
	DoReplace   bool
	Write       bool     // -w
	Backup      bool     // -backup
	Exts        []string // -ext
	All         bool     // -a : gizli + ağır klasörler dahil her şeyi tara
	Hidden      bool     // -hidden : gizli dosyaları dahil et
	Workers     int      // -j
	Color       bool
	CountOnly   bool // -count
	FilesOnly   bool // -l
	MaxCount    int  // -max-count : dosya başına en çok N eşleşme
	ShowStats   bool // -stats : özet istatistik göster
}

// ---------------------------------------------------------------------------
// Sonuç tipleri
// ---------------------------------------------------------------------------

type Match struct {
	Line    int      `json:"line"`
	Col     int      `json:"col,omitempty"`     // ilk eşleşmenin sütunu (1'den)
	End     int      `json:"end,omitempty"`     // ilk eşleşmenin bitiş sütunu
	Match   string   `json:"match,omitempty"`   // eşleşen metnin kendisi
	Text    string   `json:"text"`              // tüm satır
	Cols    [][2]int `json:"-"`                 // dahili: tüm eşleşme aralıkları
	Context []string `json:"context,omitempty"`
	Old     string   `json:"old,omitempty"` // replace: eski satır
	New     string   `json:"new,omitempty"` // replace: yeni satır
}

type FileResult struct {
	Path     string  `json:"path"`
	Matches  []Match `json:"matches"`
	Replaced int     `json:"replaced,omitempty"`
}

// Özet istatistik — yapay zekânın "ne oldu" diye anlaması için.
type Summary struct {
	FilesSearched int   `json:"files_searched"`
	FilesMatched  int   `json:"files_matched"`
	Matches       int   `json:"matches"`
	Replaced      int   `json:"replaced,omitempty"`
	ElapsedMs     int64 `json:"elapsed_ms"`
}

// ---------------------------------------------------------------------------
// Renkler
// ---------------------------------------------------------------------------

const (
	cReset  = "\033[0m"
	cPath   = "\033[35m"
	cLineNo = "\033[32m"
	cMatch  = "\033[1;31m"
	cSep    = "\033[36m"
	cDel    = "\033[31m" // diff: silinen
	cAdd    = "\033[32m" // diff: eklenen
	cDim    = "\033[90m"
)

func paint(on bool, color, s string) string {
	if !on {
		return s
	}
	return color + s + cReset
}

// ---------------------------------------------------------------------------
// main
// ---------------------------------------------------------------------------

func main() {
	start := time.Now()
	cfg, err := parseFlags()
	if err != nil {
		fmt.Fprintln(os.Stderr, "hata:", err)
		os.Exit(2)
	}

	re, err := buildRegex(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "geçersiz desen:", err)
		os.Exit(2)
	}

	// --- Pipe (stdin) modu ---
	if cfg.Root == "-" || (cfg.RootDefault && stdinPiped()) {
		data, _ := io.ReadAll(os.Stdin)
		filesScanned.Add(1)
		fr, ok := searchInFile("(stdin)", data, re, cfg)
		var all []FileResult
		if ok {
			all = append(all, fr)
		}
		printResults(all, cfg, makeSummary(all, start))
		exitCode(ok)
	}

	// --- Üretici: taranacak dosyaları bul ---
	files := make(chan string, 256)
	go func() {
		walkFiles(cfg, files)
		close(files)
	}()

	// --- İşçi havuzu: paralel tara ---
	results := make(chan FileResult, 256)
	var wg sync.WaitGroup
	for i := 0; i < cfg.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for path := range files {
				if fr, ok := processFile(path, re, cfg); ok {
					results <- fr
				}
			}
		}()
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	// --- Topla, sırala, yazdır ---
	var all []FileResult
	for fr := range results {
		all = append(all, fr)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Path < all[j].Path })

	printResults(all, cfg, makeSummary(all, start))
	exitCode(len(all) > 0)
}

func makeSummary(all []FileResult, start time.Time) Summary {
	s := Summary{
		FilesSearched: int(filesScanned.Load()),
		FilesMatched:  len(all),
		ElapsedMs:     time.Since(start).Milliseconds(),
	}
	for _, fr := range all {
		for _, m := range fr.Matches {
			s.Matches += maxi(1, len(m.Cols))
		}
		s.Replaced += fr.Replaced
	}
	return s
}

func stdinPiped() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) == 0
}

func exitCode(found bool) {
	if found {
		os.Exit(0)
	}
	os.Exit(1)
}

// ---------------------------------------------------------------------------
// Regex kurma (düz metin / tam kelime / harf duyarsızlık)
// ---------------------------------------------------------------------------

func buildRegex(cfg Config) (*regexp.Regexp, error) {
	pat := cfg.Pattern
	if cfg.Fixed {
		pat = regexp.QuoteMeta(pat) // tüm özel karakterleri kaçır = düz metin
	}
	if cfg.Word {
		pat = `\b` + pat + `\b` // kelime sınırı
	}
	if cfg.IgnoreCase {
		pat = "(?i)" + pat
	}
	return regexp.Compile(pat)
}

// ---------------------------------------------------------------------------
// Bayraklar
// ---------------------------------------------------------------------------

func parseFlags() (Config, error) {
	var c Config
	var extStr string
	var noColor bool

	flag.BoolVar(&c.IgnoreCase, "i", false, "büyük/küçük harf duyarsız arama")
	flag.BoolVar(&c.Fixed, "F", false, "deseni düz metin olarak ara (regex değil)")
	flag.BoolVar(&c.Word, "word", false, "sadece tam kelime eşleşmelerini bul")
	flag.IntVar(&c.Before, "B", 0, "eşleşmeden önce gösterilecek bağlam satırı")
	flag.IntVar(&c.After, "A", 0, "eşleşmeden sonra gösterilecek bağlam satırı")
	ctx := flag.Int("C", 0, "eşleşmenin önünde ve arkasında bağlam satırı")
	flag.BoolVar(&c.JSON, "json", false, "çıktıyı JSON ver (yapay zeka için, özet dahil)")
	flag.StringVar(&c.Replace, "replace", "", "eşleşmeyi bu metinle değiştir ($1 ile regex grubu)")
	flag.BoolVar(&c.Write, "w", false, "değişikliği dosyaya gerçekten yaz (yoksa diff önizleme)")
	flag.BoolVar(&c.Backup, "backup", false, "yazmadan önce .bak yedeği oluştur")
	flag.StringVar(&extStr, "ext", "", "sadece bu uzantılar, virgülle: go,js,py")
	flag.BoolVar(&c.All, "a", false, "her şeyi tara (.git, node_modules ve gizliler dahil)")
	flag.BoolVar(&c.Hidden, "hidden", false, "gizli dosya/klasörleri de tara")
	flag.IntVar(&c.Workers, "j", runtime.NumCPU(), "paralel işçi (goroutine) sayısı")
	flag.BoolVar(&noColor, "no-color", false, "renkli çıktıyı kapat")
	flag.BoolVar(&c.CountOnly, "count", false, "sadece toplam eşleşme sayısı")
	flag.BoolVar(&c.FilesOnly, "l", false, "sadece eşleşen dosya adları")
	flag.IntVar(&c.MaxCount, "max-count", 0, "dosya başına en çok N eşleşme (0=sınırsız)")
	flag.BoolVar(&c.ShowStats, "stats", false, "özet istatistik satırını göster")

	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, `qgrep — hızlı kod arama ve değiştirme aracı

KULLANIM:
  qgrep [bayraklar] <desen> [klasör]

ARAMA ÖRNEKLERİ:
  qgrep "func main" .            klasörde "func main" ara
  qgrep -i todo .               harf duyarsız
  qgrep -F "a[0]" .             düz metin (regex değil)
  qgrep -word log .             sadece tam "log" kelimesi
  qgrep -C 2 TODO ./src         eşleşmenin 2 satır öncesi/sonrası
  qgrep -ext go,py TODO .       sadece .go ve .py dosyaları
  qgrep -count ERROR ./logs     sadece say
  cat dosya | qgrep TODO        pipe (stdin) ile ara

DEĞİŞTİRME (ripgrep bunu yapamaz):
  qgrep -replace YENI ESKI .            diff önizleme (dosya değişmez)
  qgrep -replace YENI -w -backup ESKI . gerçekten yaz + yedek al

YAPAY ZEKA İÇİN:
  qgrep -json "TODO" .          yapılandırılmış çıktı + özet istatistik

ÇIKIŞ KODU: eşleşme bulunursa 0, bulunmazsa 1 (bash script'lerde kullanılır).

BAYRAKLAR:`)
		flag.PrintDefaults()
	}
	flag.Parse()

	args := flag.Args()
	if len(args) < 1 {
		flag.Usage()
		return c, fmt.Errorf("arama deseni belirtilmedi")
	}
	c.Pattern = args[0]
	c.Root = "."
	c.RootDefault = true
	if len(args) >= 2 {
		c.Root = args[1]
		c.RootDefault = false
	}

	if *ctx > 0 {
		c.Before, c.After = *ctx, *ctx
	}
	if extStr != "" {
		for _, e := range strings.Split(extStr, ",") {
			e = strings.TrimSpace(strings.TrimPrefix(e, "."))
			if e != "" {
				c.Exts = append(c.Exts, "."+e)
			}
		}
	}
	c.DoReplace = flagPassed("replace")
	c.Color = !noColor && !c.JSON
	if c.All {
		c.Hidden = true
	}
	if c.Workers < 1 {
		c.Workers = 1
	}
	return c, nil
}

func flagPassed(name string) bool {
	found := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

// ---------------------------------------------------------------------------
// Dosya gezme
// ---------------------------------------------------------------------------

func walkFiles(cfg Config, out chan<- string) {
	filepath.Walk(cfg.Root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		name := info.Name()

		if info.IsDir() {
			if path == cfg.Root {
				return nil
			}
			// Varsayılan ağır klasörleri atla (-a kapatır).
			if !cfg.All && defaultIgnoreDirs[name] {
				return filepath.SkipDir
			}
			// Gizli klasörleri atla (-hidden / -a kapatır).
			if !cfg.Hidden && strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}

		// Gizli dosyaları atla.
		if !cfg.Hidden && strings.HasPrefix(name, ".") {
			return nil
		}
		// Uzantı filtresi.
		if len(cfg.Exts) > 0 {
			ext := strings.ToLower(filepath.Ext(path))
			ok := false
			for _, e := range cfg.Exts {
				if ext == e {
					ok = true
					break
				}
			}
			if !ok {
				return nil
			}
		}
		out <- path
		return nil
	})
}

// ---------------------------------------------------------------------------
// Tek dosya işleme
// ---------------------------------------------------------------------------

func processFile(path string, re *regexp.Regexp, cfg Config) (FileResult, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return FileResult{}, false
	}
	// İkili dosyaları atla.
	head := data
	if len(head) > 8000 {
		head = head[:8000]
	}
	if bytes.IndexByte(head, 0) != -1 {
		return FileResult{}, false
	}
	filesScanned.Add(1) // bu dosya gerçekten tarandı

	if cfg.DoReplace {
		return replaceInFile(path, data, re, cfg)
	}
	if cfg.CountOnly {
		if lit, ok := literalOf(re, cfg.IgnoreCase); ok {
			n := countLiteral(data, lit, cfg.IgnoreCase)
			if n == 0 {
				return FileResult{}, false
			}
			return FileResult{Path: path, Matches: make([]Match, n)}, true
		}
	}
	return searchInFile(path, data, re, cfg)
}

func searchInFile(path string, data []byte, re *regexp.Regexp, cfg Config) (FileResult, bool) {
	literal, isLit := literalOf(re, cfg.IgnoreCase)
	_, lineBytes := iterLines(data)
	var matches []Match

	if isLit && bytes.Index(maybeLower(data, cfg.IgnoreCase), literal) < 0 {
		return FileResult{}, false
	}

	for i, lb := range lineBytes {
		var cols [][2]int
		if isLit {
			cols = findLiteral(lb, literal, cfg.IgnoreCase)
		} else {
			for _, l := range re.FindAllIndex(lb, -1) {
				cols = append(cols, [2]int{l[0], l[1]})
			}
		}
		if cols == nil {
			continue
		}
		line := string(lb)
		first := cols[0]
		m := Match{
			Line:  i + 1,
			Col:   first[0] + 1,
			End:   first[1] + 1,
			Match: safeSlice(line, first[0], first[1]),
			Text:  line,
			Cols:  cols,
		}
		if cfg.Before > 0 || cfg.After > 0 {
			s := maxi(0, i-cfg.Before)
			e := mini(len(lineBytes)-1, i+cfg.After)
			for k := s; k <= e; k++ {
				if k == i {
					continue
				}
				m.Context = append(m.Context, fmt.Sprintf("%d:%s", k+1, string(lineBytes[k])))
			}
		}
		matches = append(matches, m)
		if cfg.MaxCount > 0 && len(matches) >= cfg.MaxCount {
			break
		}
	}
	if len(matches) == 0 {
		return FileResult{}, false
	}
	return FileResult{Path: path, Matches: matches}, true
}

func replaceInFile(path string, data []byte, re *regexp.Regexp, cfg Config) (FileResult, bool) {
	lines := splitLines(data)
	var matches []Match
	count := 0
	for i, line := range lines {
		if !re.MatchString(line) {
			continue
		}
		newLine := re.ReplaceAllString(line, cfg.Replace)
		n := len(re.FindAllStringIndex(line, -1))
		count += n
		matches = append(matches, Match{
			Line: i + 1,
			Text: line,
			Old:  line,
			New:  newLine,
		})
		lines[i] = newLine
	}
	if count == 0 {
		return FileResult{}, false
	}
	if cfg.Write {
		if cfg.Backup {
			_ = os.WriteFile(path+".bak", data, 0644)
		}
		out := strings.Join(lines, "\n")
		if len(data) > 0 && data[len(data)-1] == '\n' {
			out += "\n"
		}
		_ = os.WriteFile(path, []byte(out), 0644)
	}
	return FileResult{Path: path, Matches: matches, Replaced: count}, true
}

// ---------------------------------------------------------------------------
// Çıktı
// ---------------------------------------------------------------------------

func printResults(all []FileResult, cfg Config, sum Summary) {
	if cfg.JSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"pattern": cfg.Pattern,
			"summary": sum,
			"results": all,
		})
		return
	}
	if cfg.CountOnly {
		fmt.Println(sum.Matches)
		return
	}
	if cfg.FilesOnly {
		for _, fr := range all {
			fmt.Println(fr.Path)
		}
		return
	}

	w := bufio.NewWriter(os.Stdout)
	defer w.Flush()

	for _, fr := range all {
		fmt.Fprintln(w, paint(cfg.Color, cPath, fr.Path))
		for _, m := range fr.Matches {
			ln := paint(cfg.Color, cLineNo, fmt.Sprintf("%4d", m.Line))
			if cfg.DoReplace {
				// Diff önizleme: - eski / + yeni
				fmt.Fprintf(w, "  %s  %s%s\n", ln, paint(cfg.Color, cDel, "- "), paint(cfg.Color, cDel, m.Old))
				fmt.Fprintf(w, "        %s%s\n", paint(cfg.Color, cAdd, "+ "), paint(cfg.Color, cAdd, m.New))
			} else {
				text := highlight(m.Text, m.Cols, cfg.Color)
				fmt.Fprintf(w, "  %s  %s\n", ln, text)
				for _, c := range m.Context {
					fmt.Fprintf(w, "  %s  %s\n", "    ", paint(cfg.Color, cDim, c))
				}
			}
		}
		fmt.Fprintln(w)
	}

	// Özet satırı (her zaman; AI ve insan için net).
	if cfg.DoReplace {
		mode := paint(cfg.Color, cAdd, "ÖNİZLEME — yazmak için -w ekle")
		if cfg.Write {
			mode = paint(cfg.Color, cDel, "YAZILDI")
		}
		fmt.Fprintf(w, "%s · %d dosyada %d değişiklik · %d ms\n",
			mode, sum.FilesMatched, sum.Replaced, sum.ElapsedMs)
	} else {
		fmt.Fprintf(w, "%s · %d dosyada %d eşleşme · %d dosya tarandı · %d ms\n",
			paint(cfg.Color, cSep, "ÖZET"), sum.FilesMatched, sum.Matches, sum.FilesSearched, sum.ElapsedMs)
	}
	_ = cfg.ShowStats
}

func highlight(line string, cols [][2]int, color bool) string {
	if !color || len(cols) == 0 {
		return line
	}
	var b strings.Builder
	prev := 0
	for _, c := range cols {
		if c[0] < prev || c[1] > len(line) {
			continue
		}
		b.WriteString(line[prev:c[0]])
		b.WriteString(cMatch + line[c[0]:c[1]] + cReset)
		prev = c[1]
	}
	b.WriteString(line[prev:])
	return b.String()
}

// ---------------------------------------------------------------------------
// Yardımcılar
// ---------------------------------------------------------------------------

func splitLines(data []byte) []string {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	return strings.Split(s, "\n")
}

func iterLines(data []byte) (starts []int, lines [][]byte) {
	start := 0
	for i := 0; i < len(data); i++ {
		if data[i] == '\n' {
			line := data[start:i]
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line = line[:len(line)-1]
			}
			starts = append(starts, start)
			lines = append(lines, line)
			start = i + 1
		}
	}
	if start <= len(data) {
		starts = append(starts, start)
		lines = append(lines, data[start:])
	}
	return
}

func literalOf(re *regexp.Regexp, ignoreCase bool) ([]byte, bool) {
	lit, complete := re.LiteralPrefix()
	if !complete || lit == "" {
		return nil, false
	}
	if ignoreCase {
		lit = strings.ToLower(lit)
	}
	return []byte(lit), true
}

func findLiteral(line, lit []byte, ignoreCase bool) [][2]int {
	hay := line
	if ignoreCase {
		hay = bytes.ToLower(line)
	}
	var cols [][2]int
	off := 0
	for {
		idx := bytes.Index(hay[off:], lit)
		if idx < 0 {
			break
		}
		s := off + idx
		cols = append(cols, [2]int{s, s + len(lit)})
		off = s + len(lit)
	}
	return cols
}

func countLiteral(data, lit []byte, ignoreCase bool) int {
	hay := data
	if ignoreCase {
		hay = bytes.ToLower(data)
	}
	n, off := 0, 0
	for {
		idx := bytes.Index(hay[off:], lit)
		if idx < 0 {
			break
		}
		n++
		off += idx + len(lit)
	}
	return n
}

func maybeLower(b []byte, ignoreCase bool) []byte {
	if ignoreCase {
		return bytes.ToLower(b)
	}
	return b
}

func safeSlice(s string, a, b int) string {
	if a < 0 || b > len(s) || a > b {
		return ""
	}
	return s[a:b]
}

func maxi(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func mini(a, b int) int {
	if a < b {
		return a
	}
	return b
}
