// Package prep — порт document_preparation.py: ограниченная подготовка
// оригиналов. Страницы остаются отдельными от OCR и фактов; никаких вызовов
// модели. PDF — pdfcpu (сплит страниц) + ledongthuc/pdf (текст);
// растр страниц — pdftoppm (poppler); OCR — tesseract; Word — LibreOffice;
// RAR — unar.
package prep

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ledongthuc/pdf"
	pdfcpuapi "github.com/pdfcpu/pdfcpu/pkg/api"
	pdfcpu "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/workregistry"
)

// PreparationError — порт PreparationError.
type PreparationError struct{ Code string }

func (e *PreparationError) Error() string { return e.Code }

func prepErr(code string) *PreparationError { return &PreparationError{Code: code} }

// Limits — порт Limits.
type Limits struct {
	MaxOriginalBytes   int64
	MaxUnpackedBytes   int64
	MaxDocuments       int
	MaxPages           int
	MaxDepth           int
	MaxPagePDFBytes    int64
	MaxNativeTextChars int
	MaxOcrPixels       float64
	OcrTimeoutSeconds  int
}

// DefaultLimits — порт Defaults.
func DefaultLimits() Limits {
	return Limits{
		MaxOriginalBytes: 128 * 1024 * 1024, MaxUnpackedBytes: 512 * 1024 * 1024,
		MaxDocuments: 250, MaxPages: 100, MaxDepth: 3, MaxPagePDFBytes: 16 * 1024 * 1024,
		MaxNativeTextChars: 200000, MaxOcrPixels: 24000000, OcrTimeoutSeconds: 90,
	}
}

// deterministicID — pdfcpu вставляет случайный /ID в трейлер; заменяем его на
// детерминированный хеш содержимого, чтобы повторная подготовка давала те же байты.
func deterministicID(pdfBytes []byte) []byte {
	const zeroID = "/ID[<00000000000000000000000000000000> <00000000000000000000000000000000>]"
	idx := bytes.Index(pdfBytes, []byte("/ID[<"))
	if idx < 0 {
		return pdfBytes
	}
	closeIdx := bytes.Index(pdfBytes[idx:], []byte(">]"))
	if closeIdx < 0 {
		return pdfBytes
	}
	closeIdx += idx
	end := closeIdx + 2
	blank := make([]byte, 0, len(pdfBytes))
	blank = append(blank, pdfBytes[:idx]...)
	blank = append(blank, zeroID...)
	blank = append(blank, pdfBytes[end:]...)
	sum := sha256.Sum256(blank)
	id := hex.EncodeToString(sum[:])[:32]
	replacement := "/ID[<" + id + "> <" + id + ">]"
	out := make([]byte, 0, len(pdfBytes))
	out = append(out, pdfBytes[:idx]...)
	out = append(out, replacement...)
	out = append(out, pdfBytes[end:]...)
	return out
}

// splitPagesPDFSeparate — разделение PDF на одностраничные PDF (poppler).
// На больших САПР-томах pdfseparate копирует общий граф объектов каталога
// (StructTree/ресурсы) в каждую страницу: 128-МБ том превращается в 278 файлов
// по 127 МБ (~40 минут CPU и десятки ГБ на диске). Для больших файлов и при
// раздувании страниц используется pdftocairo -pdf -f i -l i: он записывает
// только содержимое страницы (~0,1 с и ~100 КБ), сохраняя текст и вектор.
func splitPagesPDFSeparate(data []byte) ([][]byte, error) {
	tmp, err := os.MkdirTemp("", "inzh-split-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	src := filepath.Join(tmp, "source.pdf")
	if err := os.WriteFile(src, data, 0o600); err != nil {
		return nil, err
	}
	pageCount := 0
	if r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data))); err == nil {
		pageCount = r.NumPage()
	}
	cairoBin, cairoErr := exec.LookPath("pdftocairo")
	if cairoErr == nil && pageCount > 1 && len(data) >= 16<<20 {
		if out, err := splitPagesWithCairo(cairoBin, src, tmp, pageCount); err == nil {
			return out, nil
		}
	}
	binary, err := exec.LookPath("pdfseparate")
	if err != nil {
		return nil, err
	}
	pattern := filepath.Join(tmp, "page-%d.pdf")
	if err := exec.Command(binary, src, pattern).Run(); err != nil {
		return nil, err
	}
	var out [][]byte
	for i := 1; ; i++ {
		page := filepath.Join(tmp, fmt.Sprintf("page-%d.pdf", i))
		if _, err := os.Stat(page); err != nil {
			break
		}
		raw, err := os.ReadFile(page)
		if err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	if cairoErr == nil && len(out) > 1 {
		limit := int64(len(data))/int64(len(out))*4 + 4<<20
		if limit < 16<<20 {
			limit = 16 << 20
		}
		for _, p := range out {
			if int64(len(p)) > limit {
				if fixed, err := splitPagesWithCairo(cairoBin, src, tmp, len(out)); err == nil {
					return fixed, nil
				}
				break
			}
		}
	}
	return out, nil
}

func splitPagesWithCairo(cairoBin, src, tmp string, pageCount int) ([][]byte, error) {
	out := make([][]byte, pageCount)
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for i := 1; i <= pageCount; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(p int) {
			defer wg.Done()
			defer func() { <-sem }()
			dst := filepath.Join(tmp, fmt.Sprintf("cairo-%d.pdf", p))
			pstr := strconv.Itoa(p)
			err := exec.Command(cairoBin, "-pdf", "-f", pstr, "-l", pstr, src, dst).Run()
			if err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = fmt.Errorf("pdftocairo page %d: %w", p, err)
				}
				mu.Unlock()
				return
			}
			raw, err := os.ReadFile(dst)
			if err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
				return
			}
			out[p-1] = raw
		}(i)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// canonicalPDF — детерминированная пересборка PDF из pdfcpu: объекты
// сортируются по номеру, xref пересчитывается. Иначе map-итерация в pdfcpu
// даёт разный порядок объектов от запуска к запуску.
func canonicalPDF(pdfBytes []byte) ([]byte, bool) {
	// pdftocairo/pdfcpu пишут сжатые объектные и xref-потоки (/ObjStm, /XRef):
	// текстовый разбор верхнеуровневых obj теряет спрятанные внутри ObjStm
	// /Catalog и /Pages. Такие PDF оставляем в исходном виде.
	if bytes.Contains(pdfBytes, []byte("/ObjStm")) || bytes.Contains(pdfBytes, []byte("/Type/XRef")) ||
		bytes.Contains(pdfBytes, []byte("/Type /XRef")) {
		return pdfBytes, false
	}
	type obj struct {
		num  int
		body []byte
	}
	var objs []obj
	rest := pdfBytes
	for {
		i := bytes.Index(rest, []byte(" obj\n"))
		if j := bytes.Index(rest, []byte(" obj\r\n")); j >= 0 && (i < 0 || j < i) {
			i = j
		}
		if i < 0 {
			break
		}
		// токен "N 0 obj\n": '0' на i-1, пробел на i-2
		if i < 2 || rest[i-2] != ' ' || rest[i-1] != '0' {
			return pdfBytes, false
		}
		k := i - 3
		for k >= 0 && rest[k] >= '0' && rest[k] <= '9' {
			k--
		}
		numStart := k + 1
		if numStart == i-2 {
			return pdfBytes, false
		}
		num := atoi(string(rest[numStart : i-2]))
		bodyStart := i + len(" obj\n")
		if i+4 < len(rest) && rest[i+4] == '\r' {
			bodyStart = i + len(" obj\r\n")
		}
		end, endLen := findEndobj(rest[bodyStart:])
		if end < 0 {
			return pdfBytes, false
		}
		// Stream-объекты: тело содержит бинарный поток; endobj внутри
		// потока — не граница. Граница — первый endobj ПОСЛЕ endstream.
		if streamIdx := bytes.Index(rest[bodyStart:bodyStart+end], []byte("stream")); streamIdx >= 0 {
			if endstreamIdx := bytes.Index(rest[bodyStart:], []byte("endstream")); endstreamIdx >= 0 {
				afterStream := rest[bodyStart+endstreamIdx+len("endstream"):]
				if end2, endLen2 := findEndobj(afterStream); end2 >= 0 {
					end = endstreamIdx + len("endstream") + end2
					endLen = endLen2
				}
			}
		}
		objs = append(objs, obj{num: num, body: rest[bodyStart : bodyStart+end]})
		rest = rest[bodyStart+end+endLen:]
	}
	if len(objs) == 0 {
		return pdfBytes, false
	}
	// стабильная сортировка по номеру
	for a := 1; a < len(objs); a++ {
		for b := a; b > 0 && objs[b].num < objs[b-1].num; b-- {
			objs[b], objs[b-1] = objs[b-1], objs[b]
		}
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objs))
	for idx, o := range objs {
		offsets[idx] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", o.num)
		out.Write(o.body)
		out.WriteString("\nendobj\n")
	}
	maxNum := objs[len(objs)-1].num
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n", maxNum+1)
	out.WriteString("0000000000 65535 f \n")
	offByNum := map[int]int{}
	for idx, o := range objs {
		offByNum[o.num] = offsets[idx]
	}
	for n := 1; n <= maxNum; n++ {
		off, ok := offByNum[n]
		if !ok {
			out.WriteString("0000000000 00000 f \n")
			continue
		}
		fmt.Fprintf(&out, "%010d 00000 n \n", off)
	}
	rootNum := 0
	if m := regexp.MustCompile(`/Root\s+(\d+)\s+0\s+R`).FindSubmatch(pdfBytes); m != nil {
		rootNum = atoi(string(m[1]))
	}
	rootIdx := -1
	for idx, o := range objs {
		if o.num == rootNum {
			rootIdx = idx
			break
		}
	}
	if rootIdx < 0 || !bytes.Contains(objs[rootIdx].body, []byte("/Catalog")) {
		return pdfBytes, false
	}
	trailer := fmt.Sprintf("trailer\n<< /Size %d /Root %d 0 R >>\nstartxref\n%d\n%%%%EOF\n", maxNum+1, rootNum, xref)
	out.WriteString(trailer)
	return out.Bytes(), true
}

// Digest — порт digest.
func Digest(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// RARSignature — порт rar_inputs.RAR_SIGNATURE.
var RARSignature = []byte("Rar!\x1a\x07")

// SafeMember — порт safe_member.
func SafeMember(name string) (string, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	if path.IsAbs(name) || strings.HasPrefix(name, "/") || !filepath.IsLocal(name) || strings.HasPrefix(name, ":") {
		return "", prepErr("unsafe_archive_path")
	}
	return name, nil
}

// OcrResult — результат OCR одной страницы.
type OcrResult struct {
	Status string
	Text   string
	Words  pyx.L
	Error  any
}

// PageReadingPolicy — порт page_reading.POLICY.
var PageReadingPolicy = pyx.M{"version": "INZH-PAGE-READING-2026.10-29.2", "mode": "source_bound_numbers"}

// PageReadingEnabled — порт page_reading.enabled.
func PageReadingEnabled(manifest pyx.M) bool {
	value := pyx.Get(manifest, "pageReadingPolicy")
	if value != nil && canonjson.MustCanonical(value) != canonjson.MustCanonical(PageReadingPolicy) {
		panic(prepErr("page_reading_policy_invalid"))
	}
	return value != nil
}

// OcrDecision — порт page_reading.ocr_decision (упрощение: без растровых
// областей — распознавание требуется только при полном отсутствии текста).
func OcrDecision(nativeText string) pyx.M {
	noText := strings.TrimSpace(nativeText) == ""
	// Битая кодировка шрифта: текст «есть», но это мусор (модель честно
	// отвечала source_unreadable, строки ВОР не собирались) — OCR.
	garbled := garbledText(nativeText)
	required := noText || garbled
	reason := "native_body_available"
	if noText {
		reason = "no_native_text"
	} else if garbled {
		reason = "garbled_native_text"
	}
	return pyx.M{"version": pyx.GetS(PageReadingPolicy, "version"), "required": required,
		"reason":        reason,
		"rasterRegions": pyx.L{}}
}

// Original — вход prepare.
type Original struct {
	ID        string
	Path      string
	LocalPath string
	Size      int64
	SHA256    string
}

// ocrPage — порт ocr_page через tesseract.
func ocrPage(pngPath string, limits Limits) pyx.M {
	binary, err := exec.LookPath("tesseract")
	if err != nil {
		return pyx.M{"status": "unavailable", "text": "", "words": pyx.L{}, "error": "ocr_not_installed"}
	}
	out, err := exec.Command(binary, pngPath, "stdout", "-l", "rus+eng", "tsv").Output()
	if err != nil {
		return pyx.M{"status": "failed", "text": "", "words": pyx.L{}, "error": "ocr_failed"}
	}
	words := pyx.L{}
	for i, line := range strings.Split(string(out), "\n") {
		if i == 0 {
			continue
		}
		cells := strings.Split(line, "\t")
		if len(cells) != 12 || strings.TrimSpace(cells[11]) == "" {
			continue
		}
		conf := 0.0
		fmt.Sscanf(cells[10], "%f", &conf)
		words = append(words, pyx.M{"text": cells[11], "confidence": conf,
			"bboxPixels": pyx.L{atoi(cells[6]), atoi(cells[7]), atoi(cells[8]), atoi(cells[9])}})
	}
	status := "empty"
	if len(words) > 0 {
		status = "recognized"
	}
	texts := []string{}
	for _, w := range words {
		texts = append(texts, pyx.GetS(w.(pyx.M), "text"))
	}
	return pyx.M{"status": status, "text": strings.Join(texts, " "), "words": words, "error": nil, "dpi": 180}
}

// rasterizePageAndOCR — pdftoppm (poppler) → tesseract rus+eng TSV для сканов
// без текстового слоя. Вызывается лениво из ExtractReadingPage и кэшируется
// в CachedReadingPage. На больших форматах (A0/A1) снижает DPI под MaxOcrPixels.
func rasterizePageAndOCR(pagePDF []byte, limits Limits) pyx.M {
	ppm, err := exec.LookPath("pdftoppm")
	if err != nil {
		return pyx.M{"status": "unavailable", "text": "", "words": pyx.L{}, "error": "pdftoppm_not_installed"}
	}
	dpi := 180
	if w, h := safePageMediaBoxFromBytes(pagePDF); w > 0 && h > 0 && limits.MaxOcrPixels > 0 {
		for dpi > 96 && (w*float64(dpi)/72)*(h*float64(dpi)/72) > float64(limits.MaxOcrPixels) {
			dpi -= 12
		}
	}
	tmp, err := os.MkdirTemp("", "pto-ocr-")
	if err != nil {
		return pyx.M{"status": "failed", "text": "", "words": pyx.L{}, "error": "ocr_tmp_failed"}
	}
	defer os.RemoveAll(tmp)
	pdfPath := filepath.Join(tmp, "page.pdf")
	if err := os.WriteFile(pdfPath, pagePDF, 0o600); err != nil {
		return pyx.M{"status": "failed", "text": "", "words": pyx.L{}, "error": "ocr_tmp_failed"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	prefix := filepath.Join(tmp, "page")
	if err := exec.CommandContext(ctx, ppm, "-png", "-r", strconv.Itoa(dpi), "-singlefile", pdfPath, prefix).Run(); err != nil {
		return pyx.M{"status": "failed", "text": "", "words": pyx.L{}, "error": "raster_failed"}
	}
	res := ocrPage(prefix+".png", limits)
	res["dpi"] = dpi
	return res
}

func safePageMediaBoxFromBytes(pagePDF []byte) (w, h float64) {
	defer func() { _ = recover() }()
	r, err := pdf.NewReader(bytes.NewReader(pagePDF), int64(len(pagePDF)))
	if err != nil || r.NumPage() < 1 {
		return 0, 0
	}
	return pageMediaBox(r.Page(1))
}

func atoi(s string) int {
	n := 0
	neg := false
	for i, c := range s {
		if i == 0 && c == '-' {
			neg = true
			continue
		}
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	if neg {
		return -n
	}
	return n
}

// Options — параметры prepare.
type Options struct {
	Limits   Limits
	UseOcr   bool
	Progress func()
	// WorkRegistryPolicy — порт work_registry_policy: при установке metadata
	// получает workRegistry = workregistry.Extract(metadata).
	WorkRegistryPolicy any
}

// Prepare — порт prepare. Возвращает metadata и blobs (contentHash → PDF страницы).
func Prepare(originals []Original, opts Options) (pyx.M, map[string][]byte, error) {
	limits := opts.Limits
	if limits.MaxPages == 0 {
		limits = DefaultLimits()
	}
	progress := opts.Progress
	if progress == nil {
		progress = func() {}
	}
	pages := pyx.L{}
	documents := pyx.L{}
	errorsList := pyx.L{}
	blobs := map[string][]byte{}
	coverage := pyx.L{}
	countOnly := true
	controlFailed := false
	documentIndex := map[string]pyx.M{}
	expanded := int64(0)

	ids := []string{}
	for _, o := range originals {
		ids = append(ids, o.ID)
	}
	if len(ids) == 0 {
		return nil, nil, prepErr("invalid_original_ids")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			return nil, nil, prepErr("invalid_original_ids")
		}
		seen[id] = true
	}

	issue := func(fileID, member, code string) {
		errorsList = append(errorsList, pyx.M{"fileId": fileID, "memberPath": member, "code": code, "blocking": true})
	}
	checkpoint := func() {
		defer func() {
			if r := recover(); r != nil {
				controlFailed = true
				panic(r)
			}
		}()
		progress()
	}

	var visit func(data []byte, filename string, original Original, member string, depth int) error
	visit = func(data []byte, filename string, original Original, member string, depth int) error {
		checkpoint()
		if int64(len(data)) > limits.MaxOriginalBytes {
			return prepErr("pilot_document_size_limit")
		}
		expanded += int64(len(data))
		if expanded > limits.MaxUnpackedBytes {
			return prepErr("pilot_unpacked_size_limit")
		}
		suffix := strings.ToLower(path.Ext(filename))
		isRar := bytes.HasPrefix(data, RARSignature)
		if suffix == ".rar" || isRar {
			if depth >= limits.MaxDepth {
				return prepErr("archive_depth_limit")
			}
			// RAR через unar — внешний бинарник.
			tmp, err := os.MkdirTemp("", "inzh-rar-")
			if err != nil {
				return prepErr("rar_decoder_unavailable")
			}
			defer os.RemoveAll(tmp)
			src := filepath.Join(tmp, "archive.rar")
			if err := os.WriteFile(src, data, 0o600); err != nil {
				return prepErr("rar_decoder_unavailable")
			}
			unar, err := exec.LookPath("unar")
			if err != nil {
				return prepErr("rar_decoder_unavailable")
			}
			if err := exec.Command(unar, "-quiet", "-no-directory", "-output-directory", tmp, src).Run(); err != nil {
				return prepErr("invalid_archive")
			}
			entries, _ := os.ReadDir(tmp)
			for _, e := range entries {
				if e.IsDir() || e.Name() == "archive.rar" {
					continue
				}
				childPath := filepath.Join(tmp, e.Name())
				child, err := os.ReadFile(childPath)
				if err != nil {
					continue
				}
				name := e.Name()
				childMember := name
				if member != "" {
					childMember = member + "!/" + name
				}
				if err := visit(child, name, original, childMember, depth+1); err != nil {
					issue(original.ID, childMember, err.(*PreparationError).Code)
				}
			}
			return nil
		}
		if suffix != ".docx" && (suffix == ".zip" || bytes.HasPrefix(data, []byte("PK\x03\x04"))) {
			if depth >= limits.MaxDepth {
				return prepErr("archive_depth_limit")
			}
			zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				return prepErr("invalid_archive")
			}
			if len(zr.File) > limits.MaxDocuments {
				return prepErr("archive_entry_limit")
			}
			names := []string{}
			for _, e := range zr.File {
				if e.FileInfo().IsDir() {
					continue
				}
				n, err := SafeMember(e.Name)
				if err != nil {
					return err
				}
				names = append(names, n)
			}
			seenNames := map[string]bool{}
			for _, n := range names {
				if seenNames[n] {
					return prepErr("duplicate_archive_member")
				}
				seenNames[n] = true
			}
			for _, e := range zr.File {
				if e.FileInfo().IsDir() {
					continue
				}
				name, err := SafeMember(e.Name)
				if err != nil {
					return err
				}
				if e.Flags&1 != 0 {
					return prepErr("encrypted_archive")
				}
				if e.FileInfo().Mode()&os.ModeSymlink != 0 {
					return prepErr("archive_symlink")
				}
				if int64(e.UncompressedSize64) > limits.MaxOriginalBytes || expanded+int64(e.UncompressedSize64) > limits.MaxUnpackedBytes {
					return prepErr("pilot_unpacked_size_limit")
				}
				rc, err := e.Open()
				if err != nil {
					return prepErr("invalid_archive")
				}
				child, err := io.ReadAll(io.LimitReader(rc, limits.MaxOriginalBytes+1))
				rc.Close()
				if err != nil {
					return prepErr("invalid_archive")
				}
				if int64(len(child)) != int64(e.UncompressedSize64) {
					return prepErr("archive_member_size_mismatch")
				}
				childMember := name
				if member != "" {
					childMember = member + "!/" + name
				}
				if err := visit(child, e.Name, original, childMember, depth+1); err != nil {
					issue(original.ID, childMember, err.(*PreparationError).Code)
				}
			}
			return nil
		}
		documentID := Digest([]byte(original.ID + ":" + member))
		var document pyx.M
		if countOnly {
			if len(documents) >= limits.MaxDocuments {
				return prepErr("pilot_document_count_limit")
			}
			document = pyx.M{"id": documentID, "fileId": original.ID, "memberPath": member, "filename": filename,
				"sha256": Digest(data), "format": strings.TrimPrefix(suffix, "."), "documentType": "unconfirmed",
				"revision": "unconfirmed", "pages": pyx.L{}}
			documents = append(documents, document)
			documentIndex[documentID] = document
		} else {
			document = documentIndex[documentID]
			if pyx.GetS(document, "sha256") != Digest(data) {
				return prepErr("original_hash_mismatch")
			}
		}
		if suffix != ".pdf" && suffix != ".png" && suffix != ".jpg" && suffix != ".jpeg" && suffix != ".tif" &&
			suffix != ".tiff" && suffix != ".bmp" && suffix != ".doc" && suffix != ".docx" {
			issue(original.ID, member, "pilot_format_not_supported")
			return nil
		}
		renderData := data
		if suffix == ".doc" || suffix == ".docx" {
			converted, err := renderWord(data, suffix)
			if err != nil {
				return err
			}
			renderData = converted
			document["conversion"] = pyx.M{"format": "pdf", "sha256": Digest(renderData), "renderer": "LibreOffice"}
		}
		if !bytes.HasPrefix(renderData, []byte("%PDF-")) {
			issue(original.ID, member, "document_reader_failed")
			return nil
		}
		conf := pdfcpu.NewDefaultConfiguration()
		conf.ValidationMode = pdfcpu.ValidationRelaxed
		ctx, err := pdfcpuapi.ReadContext(bytes.NewReader(renderData), conf)
		if err != nil {
			issue(original.ID, member, "document_reader_failed")
			return nil
		}
		if ctx.Encrypt != nil {
			issue(original.ID, member, "encrypted_pdf")
			return nil
		}
		spans, splitErr := splitPagesPDFSeparate(renderData)
		expected := ctx.PageCount
		if expected <= 0 && splitErr == nil {
			expected = len(spans)
		}
		if countOnly {
			document["expectedPages"] = int64(expected)
			if expected == 0 {
				issue(original.ID, member, "empty_document")
			}
			return nil
		}
		if int(pyx.Num(document["expectedPages"])) != expected {
			return prepErr("document_page_count_mismatch")
		}
		if expected == 0 {
			issue(original.ID, member, "empty_document")
		}
		// Текст: ledongthuc по страницам.
		reader, err := pdf.NewReader(bytes.NewReader(renderData), int64(len(renderData)))
		var pageTexts []string
		if err == nil {
			n := reader.NumPage()
			for i := 1; i <= n; i++ {
				p := reader.Page(i)
				t, _ := p.GetPlainText(nil)
				pageTexts = append(pageTexts, t)
			}
		}
		if splitErr != nil || len(spans) != expected {
			issue(original.ID, member, "document_reader_failed")
			return nil
		}
		_ = conf
		for sourcePage := 1; sourcePage <= expected; sourcePage++ {
			checkpoint()
			if len(pages) >= limits.MaxPages {
				return prepErr("pilot_page_count_limit")
			}
			var fallbackText string
			if sourcePage-1 < len(pageTexts) {
				fallbackText = pageTexts[sourcePage-1]
			}
			pdfBytes := spans[sourcePage-1]
			pdfBytes = deterministicID(pdfBytes)
			if canonical, ok := canonicalPDF(pdfBytes); ok {
				pdfBytes = canonical
			}
			if int64(len(pdfBytes)) > limits.MaxPagePDFBytes {
				issue(original.ID, member, "pilot_page_pdf_size_limit")
				continue
			}
			contentHash := Digest(pdfBytes)
			blobs[contentHash] = pdfBytes
			text := extractPageText(pdfBytes, fallbackText)
			if limits.MaxNativeTextChars > 0 && len(text) > limits.MaxNativeTextChars {
				// Не блокируем весь том из-за одной плотной страницы: честно
				// усекаем текст с маркером (после схлопывания пробелов -layout).
				runes := []rune(text)
				if len(runes) > limits.MaxNativeTextChars {
					text = string(runes[:limits.MaxNativeTextChars]) + "\n… [текст страницы обрезан]"
				}
			}
			decision := OcrDecision(text)
			ocrRan := opts.UseOcr && pyx.GetB(decision, "required")
			status := "not_required"
			if pyx.GetB(decision, "required") {
				status = "disabled"
			}
			if ocrRan {
				// OCR выполняется лениво в ExtractReadingPage (с дисковым кэшем),
				// чтобы не растрировать весь том в Prepare.
				status = "pending"
			}
			scan := pyx.M{"status": status, "text": "", "words": pyx.L{}, "error": nil}
			globalPage := 1
			for _, p := range pages {
				if pyx.GetS(p.(pyx.M), "fileId") == original.ID {
					globalPage++
				}
			}
			item := pyx.M{"id": pyx.Str(document["id"]) + ":" + itoa(sourcePage), "fileId": original.ID,
				"documentId": pyx.Get(document, "id"), "memberPath": member, "page": int64(globalPage),
				"documentPage": int64(sourcePage), "originalSha256": original.SHA256, "documentSha256": pyx.Get(document, "sha256"),
				"pagePdfSha256": contentHash, "nativeText": text, "textBlocks": pyx.L{},
				"nativeTables": pyx.L{}, "tableExtractionError": nil, "ocr": scan, "ocrDecision": decision,
				"requiresVisualReading": true}
			pages = append(pages, item)
			document["pages"] = append(pyx.GetL(document, "pages"), item["id"])
		}
		return nil
	}

	visitOriginals := func() {
		for _, original := range originals {
			checkpoint()
			func() {
				defer func() {
					if r := recover(); r != nil {
						if controlFailed {
							panic(r)
						}
						code := "original_not_available"
						if pe, ok := r.(*PreparationError); ok {
							code = pe.Code
						}
						issue(original.ID, "", code)
					}
				}()
				st, err := os.Stat(original.LocalPath)
				if err != nil || st.Size() != original.Size || original.Size > limits.MaxOriginalBytes {
					panic(prepErr("pilot_original_size_limit"))
				}
				data, err := os.ReadFile(original.LocalPath)
				if err != nil {
					panic(prepErr("original_not_available"))
				}
				if Digest(data) != original.SHA256 {
					panic(prepErr("original_hash_mismatch"))
				}
				if err := visit(data, original.Path, original, "", 0); err != nil {
					panic(err)
				}
			}()
		}
	}
	_ = errorsList

	visitOriginals()
	totalPages := 0
	for _, d := range documents {
		totalPages += int(pyx.Num(pyx.Get(d.(pyx.M), "expectedPages")))
	}
	status := "blocked"
	if len(errorsList) == 0 && totalPages <= limits.MaxPages {
		status = "passed"
	}
	preflight := pyx.M{"pageCount": int64(totalPages), "pageCountComplete": len(errorsList) == 0,
		"pageLimit": int64(limits.MaxPages), "status": status, "extractionStarted": false}
	if totalPages > limits.MaxPages {
		errorsList = append(errorsList, pyx.M{"fileId": "", "memberPath": "", "code": "preflight_page_count_limit",
			"blocking": true, "actual": int64(totalPages), "limit": int64(limits.MaxPages), "phase": "extraction"})
	}
	if len(errorsList) == 0 {
		countOnly = false
		expanded = 0
		preflight["extractionStarted"] = true
		visitOriginals()
		// Чистка мусора до отправки в модель: колонтитулы/номера страниц/
		// повторы сокращают контекст без потери данных (строки таблиц не
		// трогаем — см. text_clean.go).
		if stats := CleanDocumentNoise(pages); pyx.Num(stats["removedLines"]) > 0 {
			preflight["textNoiseCleanup"] = stats
		}
	}
	for _, original := range originals {
		sourcePages := []any{}
		for _, p := range pages {
			if pyx.GetS(p.(pyx.M), "fileId") == original.ID {
				sourcePages = append(sourcePages, pyx.Get(p.(pyx.M), "page"))
			}
		}
		expectedPages := int64(0)
		blockedErrors := false
		for _, d := range documents {
			dm := d.(pyx.M)
			if pyx.GetS(dm, "fileId") == original.ID {
				expectedPages += pyx.Num(pyx.Get(dm, "expectedPages"))
			}
		}
		for _, e := range errorsList {
			em := e.(pyx.M)
			if pyx.GetS(em, "fileId") == "" || pyx.GetS(em, "fileId") == original.ID {
				blockedErrors = true
			}
		}
		coverage = append(coverage, pyx.M{"fileId": original.ID, "sha256": original.SHA256,
			"status":        map[bool]string{true: "complete", false: "blocked"}[len(sourcePages) > 0 && int64(len(sourcePages)) == expectedPages && !blockedErrors],
			"expectedPages": expectedPages, "processedPages": sourcePages})
	}
	complete := len(coverage) > 0
	for _, c := range coverage {
		if pyx.GetS(c.(pyx.M), "status") != "complete" {
			complete = false
		}
	}
	metadata := pyx.M{"schemaVersion": int64(1), "contract": "INZH-PREPARED-2026.10-03.1",
		"status":    map[bool]string{true: "prepared", false: "blocked"}[complete],
		"documents": documents, "pages": pages, "coverage": coverage, "errors": errorsList,
		"limits": pyx.M{"max_original_bytes": limits.MaxOriginalBytes, "max_unpacked_bytes": limits.MaxUnpackedBytes,
			"max_documents": int64(limits.MaxDocuments), "max_pages": int64(limits.MaxPages), "max_depth": int64(limits.MaxDepth),
			"max_page_pdf_bytes": limits.MaxPagePDFBytes, "max_native_text_chars": int64(limits.MaxNativeTextChars),
			"max_ocr_pixels": limits.MaxOcrPixels, "ocr_timeout_seconds": int64(limits.OcrTimeoutSeconds)},
		"preflight": preflight, "engineeringVerified": false, "aiCalls": 0}
	if opts.WorkRegistryPolicy != nil {
		if canonjson.MustCanonical(opts.WorkRegistryPolicy) != canonjson.MustCanonical(workregistry.Policy) {
			return nil, nil, contracts.NewBlock("work_registry_policy_invalid")
		}
		metadata["workRegistry"] = workregistry.Extract(metadata)
	}
	return metadata, blobs, nil
}

func itoa(n int) string {
	return fmt.Sprintf("%d", n)
}

// renderWord — порт office_inputs.render_word через LibreOffice.
func renderWord(data []byte, suffix string) ([]byte, error) {
	binary, err := exec.LookPath("libreoffice")
	if err != nil {
		binary, err = exec.LookPath("soffice")
	}
	if err != nil {
		return nil, prepErr("word_converter_unavailable")
	}
	tmp, err := os.MkdirTemp("", "inzh-word-")
	if err != nil {
		return nil, prepErr("word_converter_unavailable")
	}
	defer os.RemoveAll(tmp)
	source := filepath.Join(tmp, "source"+suffix)
	if err := os.WriteFile(source, data, 0o600); err != nil {
		return nil, prepErr("word_converter_unavailable")
	}
	cmd := exec.Command(binary, "-env:UserInstallation=file://"+filepath.Join(tmp, "profile"),
		"--headless", "--norestore", "--nodefault", "--convert-to", "pdf:writer_pdf_Export", "--outdir", tmp, source)
	cmd.Env = append(os.Environ(), "LANG=C.UTF-8", "LC_ALL=C.UTF-8", "SAL_USE_VCLPLUGIN=gen")
	if err := cmd.Run(); err != nil {
		return nil, prepErr("word_conversion_failed")
	}
	converted, err := os.ReadFile(filepath.Join(tmp, "source.pdf"))
	if err != nil {
		return nil, prepErr("word_conversion_failed")
	}
	return converted, nil
}

var _ = errors.Is

// findEndobj — граница объекта: \nendobj\n или \r\nendobj\r\n (и смешанные).
// Возвращает индекс начала маркера (перевод строки перед endobj) и его длину.
func findEndobj(data []byte) (int, int) {
	for i := 0; i+6 < len(data); i++ {
		if data[i] == '\n' && i+7 <= len(data) && string(data[i+1:i+7]) == "endobj" {
			j := i + 7
			if j < len(data) && data[j] == '\r' {
				j++
			}
			if j < len(data) && data[j] == '\n' {
				return i, j + 1 - i
			}
			// endobj в конце без перевода строки
			if j == len(data) {
				return i, j - i
			}
		}
		if data[i] == '\r' && i+8 < len(data) && data[i+1] == '\n' && string(data[i+2:i+8]) == "endobj" {
			j := i + 8
			if j < len(data) && data[j] == '\r' {
				j++
			}
			if j < len(data) && data[j] == '\n' {
				return i, j + 1 - i
			}
			if j == len(data) {
				return i, j - i
			}
		}
	}
	return -1, 0
}

// garbledText — текст с битой шрифтовой кодировкой: replacement-символы
// либо кириллица без единого частотного слова (реверс/скремблинг глифов).
func garbledText(t string) bool {
	if strings.Contains(t, "\uFFFD") {
		return true
	}
	cyr := 0
	for _, r := range t {
		if (r >= 'А' && r <= 'я') || r == 'Ё' || r == 'ё' {
			cyr++
		}
	}
	if cyr < 60 {
		return false
	}
	low := strings.ToLower(t)
	for _, w := range []string{"для", "рабо", "при", "как", "это", "или", "лист", "инв", "подп", "площад", "дата", "подл"} {
		if strings.Contains(low, w) {
			return false
		}
	}
	return true
}

// pdftotextExtract — извлечение текста страницы poppler'ом: его разбор
// битых ToUnicode CMap заметно сильнее pure-Go экстракторов (на ПД с
// «мусорным» шрифтом pdfcpu/ledongthuc дают �-салат, pdftotext — чистый
// текст). pdftotext уже в образе (poppler-utils, рядом с pdftoppm).
func pdftotextExtract(pagePDF []byte) (string, error) {
	binary, err := exec.LookPath("pdftotext")
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp("", "pto-pdftotext-*.pdf")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(pagePDF); err != nil {
		tmp.Close()
		return "", err
	}
	tmp.Close()
	out, err := exec.Command(binary, "-layout", tmp.Name(), "-").Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// extractPageText — каскад экстракторов страницы: pdftotext (poppler) →
// ledongthuc-fallback → что есть. Мусорный текст не отдаётся, пока есть
// читаемая альтернатива; OCR остаётся последней ступенью (OcrDecision).
var (
	layoutSpaceRunRe   = regexp.MustCompile(`[ \t]{3,}`)
	layoutTrailSpaceRe = regexp.MustCompile(`[ \t]+\n`)
)

// compactLayoutSpaces — pdftotext -layout на широких листах A0/A1 добивает
// строки пробелами до колонок (на стр. 249 ТКР5-1.2 — 1,59 МБ пробелов при
// 16 тыс. реальных символов). Схлопываем серии ≥3 пробелов до двух, сохраняя
// переносы строк и читаемую структуру таблиц без раздувания контекста.
func compactLayoutSpaces(s string) string {
	if !strings.Contains(s, "   ") && !strings.Contains(s, "\t") {
		return s
	}
	s = layoutSpaceRunRe.ReplaceAllString(s, "  ")
	return layoutTrailSpaceRe.ReplaceAllString(s, "\n")
}

func extractPageText(pagePDF []byte, fallback string) string {
	clean := func(s string) string {
		return compactLayoutSpaces(strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "\uFFFD"))
	}
	text, err := pdftotextExtract(pagePDF)
	if err == nil && strings.TrimSpace(text) != "" && !garbledText(text) {
		return clean(text)
	}
	if strings.TrimSpace(fallback) != "" && !garbledText(fallback) {
		return clean(fallback)
	}
	if strings.TrimSpace(text) != "" {
		return clean(text)
	}
	return clean(fallback)
}
