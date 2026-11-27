package checkkit

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
)

// Rank упорядочивает вердикты для агрегации «худшего»:
// infected > unknown > queued > clean.
func Rank(s ScanStatus) int {
	switch s {
	case ScanInfected:
		return 3
	case ScanUnknown:
		return 2
	case ScanQueued:
		return 1
	default:
		return 0
	}
}

// Worst возвращает более тяжёлый из двух вердиктов.
func Worst(a, b ScanStatus) ScanStatus {
	if Rank(b) > Rank(a) {
		return b
	}
	return a
}

// ScanTarGz разворачивает архив по записям и шлёт каждый файл в сканер,
// без распаковки на диск. Останавливается на первом infected; записи,
// больше лимита сканера, читаются частично (LimitedReader внутри сканера).
// onEntry (может быть nil) вызывается с именем каждой регулярной записи —
// для прогресса.
func ScanTarGz(ctx context.Context, sc Scanner, r io.Reader, onEntry func(name string)) (*ScanResult, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return &ScanResult{Status: ScanUnknown, Detail: "gunzip: " + err.Error()}, nil
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	worst := &ScanResult{Status: ScanClean, Detail: "empty archive"}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return &ScanResult{Status: ScanUnknown, Detail: "tar: " + err.Error()}, nil
		}
		if hdr.FileInfo().IsDir() || hdr.Typeflag != tar.TypeReg {
			continue
		}
		if onEntry != nil {
			onEntry(hdr.Name)
		}
		res, err := sc.Scan(ctx, tr, hdr.Name)
		if err != nil {
			return &ScanResult{Status: ScanUnknown, Detail: err.Error()}, nil
		}
		worst.Bytes += res.Bytes
		if Rank(res.Status) > Rank(worst.Status) {
			worst.Status = res.Status
			worst.Signature = res.Signature
			worst.Detail = res.Detail
		}
		if worst.Status == ScanInfected {
			break
		}
	}
	return worst, nil
}
