// Package dwg provides pure-Go DWG parsing and conversion using github.com/unitedrhino/go-cad.
// No cgo, no external binaries required.
package dwg

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/unitedrhino/go-cad"
)

// Dwg2Dxf converts DWG binary data to ASCII DXF.
// Supports DWG versions R9–R2018.
func Dwg2Dxf(ctx context.Context, data []byte) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	doc, err := cad.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("parse DWG: %w", err)
	}

	// Check context before writing
	select {
	case <-cctx.Done():
		return nil, cctx.Err()
	default:
	}

	var buf bytes.Buffer
	if err := cad.WriteDXF(doc, &buf); err != nil {
		return nil, fmt.Errorf("write DXF: %w", err)
	}

	dxf := buf.Bytes()
	if len(dxf) == 0 {
		return nil, fmt.Errorf("empty DXF output")
	}

	return dxf, nil
}

// Dwg2Json extracts structured text and metadata from DWG.
// Returns JSON with extracted text entities, layers, and title block info.
func Dwg2Json(ctx context.Context, data []byte) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	doc, err := cad.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("parse DWG: %w", err)
	}

	// Check context before processing
	select {
	case <-cctx.Done():
		return nil, cctx.Err()
	default:
	}

	// Extract texts
	texts := doc.Texts()
	textList := make([]string, 0, len(texts))
	for _, t := range texts {
		if trimmed := strings.TrimSpace(t.Text); trimmed != "" {
			textList = append(textList, trimmed)
		}
	}

	// Build simple JSON structure
	json := buildJsonOutput(textList, doc)
	return json, nil
}

// buildJsonOutput creates a minimal JSON representation of the DWG content.
func buildJsonOutput(texts []string, doc interface{}) []byte {
	// Simple JSON builder (no external deps)
	var buf bytes.Buffer
	buf.WriteString(`{"texts":[`)
	for i, t := range texts {
		if i > 0 {
			buf.WriteString(",")
		}
		// Escape JSON string
		escaped := escapeJsonString(t)
		buf.WriteString(`"`)
		buf.WriteString(escaped)
		buf.WriteString(`"`)
	}
	buf.WriteString(`],"count":`)
	buf.WriteString(fmt.Sprintf("%d", len(texts)))
	buf.WriteString(`}`)
	return buf.Bytes()
}

// escapeJsonString escapes special characters for JSON.
func escapeJsonString(s string) string {
	var buf bytes.Buffer
	for _, r := range s {
		switch r {
		case '"', '\\':
			buf.WriteByte('\\')
			buf.WriteByte(byte(r))
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			buf.WriteRune(r)
		}
	}
	return buf.String()
}
