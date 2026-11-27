package prep

import (
	"archive/zip"
	"io"
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
)

func canon(v any) string {
	raw, err := canonjson.Canonical(v)
	if err != nil {
		panic(err)
	}
	return raw
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

type zipWriter struct{ zw *zip.Writer }

func newZipWriter(w io.Writer) *zipWriter { return &zipWriter{zw: zip.NewWriter(w)} }

func (z *zipWriter) add(t *testing.T, name, content string) {
	t.Helper()
	f, err := z.zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
}

func (z *zipWriter) close(t *testing.T, w io.Closer) {
	t.Helper()
	if err := z.zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}
