package checkkit

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"io"
	"net"
	"sort"
	"strings"
	"testing"
	"time"
)

// fakeClamd принимает zINSTREAM/zPING-соединения и отвечает verdict.
func fakeClamd(t *testing.T, verdict string) (addr string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
				br := bufio.NewReader(conn)
				for {
					line, err := br.ReadString(0)
					if err != nil {
						return
					}
					switch {
					case strings.HasPrefix(line, "zPING"):
						io.WriteString(conn, "PONG\000")
					case strings.HasPrefix(line, "zINSTREAM"):
						// Чанки <len:4><data> до нулевой длины.
						for {
							var lenBuf [4]byte
							if _, err := io.ReadFull(br, lenBuf[:]); err != nil {
								return
							}
							n := binary.LittleEndian.Uint32(lenBuf[:])
							if n == 0 {
								break
							}
							if _, err := io.ReadFull(br, make([]byte, n)); err != nil {
								return
							}
						}
						io.WriteString(conn, verdict+"\000")
					default:
						return
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().String()
}

func TestClamAVScanCleanAndInfected(t *testing.T) {
	cases := []struct {
		verdict string
		want    ScanStatus
		sig     string
	}{
		{"stream: OK", ScanClean, ""},
		{"stream: Eicar-Test-Signature FOUND", ScanInfected, "Eicar-Test-Signature"},
	}
	for _, tc := range cases {
		addr := fakeClamd(t, tc.verdict)
		sc := NewClamAVScanner(addr, 1<<20)
		if err := sc.Ping(context.Background()); err != nil {
			t.Fatalf("ping: %v", err)
		}
		res, err := sc.Scan(context.Background(), strings.NewReader("hello world"), "x")
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		if res.Status != tc.want {
			t.Fatalf("%s: got %s want %s", tc.verdict, res.Status, tc.want)
		}
		if tc.sig != "" && !strings.Contains(res.Signature, tc.sig) {
			t.Fatalf("signature %q", res.Signature)
		}
	}
}

func TestHeuristicScannerAlwaysUnknown(t *testing.T) {
	res, err := (&HeuristicScanner{MaxScan: 1 << 10}).Scan(context.Background(), strings.NewReader(strings.Repeat("a", 1<<16)), "x")
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != ScanUnknown {
		t.Fatalf("heuristic must never claim clean: %s", res.Status)
	}
	if res.Detail == "" {
		t.Fatal("detail should explain")
	}
}

func TestEntropy(t *testing.T) {
	if got := Entropy(nil); got != 0 {
		t.Fatalf("empty entropy: %v", got)
	}
	// Константный поток — энтропия 0; случайная выборка — высокая.
	constant := Entropy(bytes.Repeat([]byte{0xAA}, 1<<10))
	if constant != 0 {
		t.Fatalf("constant entropy: %v", constant)
	}
	var rnd [256]byte
	for i := range rnd {
		rnd[i] = byte(i)
	}
	if e := Entropy(rnd[:]); e < 7.9 {
		t.Fatalf("uniform entropy too low: %.2f", e)
	}
}

// packTarGz собирает tar.gz из пар имя→содержимое (только regular-файлы).
// Ключи сортируются — порядок записей в тестах детерминирован.
func packTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var names []string
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range names {
		body := files[name]
		if err := tw.WriteHeader(&tar.Header{
			Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestScanTarGzWorstVerdict(t *testing.T) {
	// Два файла, "сканер" помечает второй infected — итог должен быть infected.
	archive := packTarGz(t, map[string]string{
		"a.txt": "clean content",
		"b.bin": "evil content",
	})
	sc := &scriptedScanner{verdicts: map[string]ScanStatus{"b.bin": ScanInfected}}
	var seen []string
	res, err := ScanTarGz(context.Background(), sc, bytes.NewReader(archive), func(name string) {
		seen = append(seen, name)
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != ScanInfected {
		t.Fatalf("worst verdict: %s", res.Status)
	}
	if len(seen) != 2 || seen[0] != "a.txt" || seen[1] != "b.bin" {
		t.Fatalf("seen: %v", seen)
	}
}

func TestScanTarGzAllClean(t *testing.T) {
	archive := packTarGz(t, map[string]string{"doc.txt": "hello"})
	res, err := ScanTarGz(context.Background(), &scriptedScanner{}, bytes.NewReader(archive), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != ScanClean {
		t.Fatalf("verdict: %s", res.Status)
	}
}

func TestScanTarGzNotGzip(t *testing.T) {
	res, err := ScanTarGz(context.Background(), &scriptedScanner{}, strings.NewReader("not an archive"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != ScanUnknown {
		t.Fatalf("verdict: %s", res.Status)
	}
}

func TestWorst(t *testing.T) {
	if got := Worst(ScanClean, ScanInfected); got != ScanInfected {
		t.Fatalf("Worst(clean,infected)=%s", got)
	}
	if got := Worst(ScanUnknown, ScanClean); got != ScanUnknown {
		t.Fatalf("Worst(unknown,clean)=%s", got)
	}
}

type scriptedScanner struct {
	verdicts map[string]ScanStatus
}

func (s *scriptedScanner) MaxBytes() int64 { return 1 << 20 }
func (s *scriptedScanner) Scan(_ context.Context, r io.Reader, name string) (*ScanResult, error) {
	if _, err := io.Copy(io.Discard, r); err != nil {
		return nil, err
	}
	st := s.verdicts[name]
	if st == "" {
		st = ScanClean
	}
	res := &ScanResult{Status: st}
	if st == ScanInfected {
		res.Signature = "test-sig"
	}
	return res, nil
}
