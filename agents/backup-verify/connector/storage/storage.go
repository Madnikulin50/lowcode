// Package storage — storage-режим BV: прямое чтение файлового хранилища
// архивов (каталог/NFS-путь/S3-монтирование на хосте агента).
// Форматы фазы 1: tar.gz/tgz, zip. restic/kopia-репозитории определяются
// по маркерам, но чтение их — следующая итерация (честная ошибка).
package storage

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
	"github.com/madnikulin50/lowcode/agents/checkkit"
)

// ErrUnsupported — формат определён, но чтение в этой итерации не реализовано.
var ErrUnsupported = errors.New("storage: repository format detected but not implemented yet (restic/kopia reader is next iteration)")

// ErrLimit — превышены лимиты выгрузки (совместимая обёртка connector.ErrSelectorLimit).
var ErrLimit = connector.ErrSelectorLimit

// Config подключения хранилища.
type Config struct {
	URI    string // file:///path или голый путь к каталогу с копиями
	Format string // auto | targz | zip
}

const (
	fmtTarGz = "targz"
	fmtZip   = "zip"
)

// Storage — коннектор storage-режима (единый формат на подключение).
type Storage struct {
	cfg    Config
	root   string
	format string
}

// New создаёт коннектор. Формат архивов определяется по расширению каждой
// копии (per-archive); уровень подключения — только маркеры репозиториев
// (restic/kopia), их чтение — следующая итерация.
func New(cfg Config) (*Storage, error) {
	root := strings.TrimPrefix(cfg.URI, "file://")
	if root == "" {
		return nil, fmt.Errorf("storage: URI is required")
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("storage: %s is not a directory", root)
	}
	s := &Storage{cfg: cfg, root: root}
	if cfg.Format == "restic" || cfg.Format == "kopia" {
		s.format = cfg.Format
	} else {
		s.format = sniffRepo(root)
	}
	return s, nil
}

// sniffRepo ищет маркеры restic/kopia-репозитория (не архивы).
func sniffRepo(root string) string {
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		switch {
		case e.IsDir() && (name == "data" || name == "snapshots" || name == "index"):
			return "restic"
		case name == ".kopia-repository":
			return "kopia"
		}
	}
	return ""
}

func (s *Storage) Modes() []connector.AccessMode { return []connector.AccessMode{connector.ModeStorage} }

func (s *Storage) Test(ctx context.Context, mode connector.AccessMode) error {
	if mode != connector.ModeStorage {
		return fmt.Errorf("storage: mode %q not supported", mode)
	}
	if _, err := os.ReadDir(s.root); err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	if s.format == "restic" || s.format == "kopia" {
		return ErrUnsupported
	}
	return nil
}

// Discover — каждый архив каталога = объект защиты с единственным снапшотом.
func (s *Storage) Discover(ctx context.Context, mode connector.AccessMode) ([]connector.Object, error) {
	if s.format == "restic" || s.format == "kopia" {
		return nil, ErrUnsupported
	}
	var out []connector.Object
	err := filepath.WalkDir(s.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !isArchive(path) {
			return nil
		}
		rel, _ := filepath.Rel(s.root, path)
		info, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, connector.Object{
			ExternalID: rel,
			Name:       filepath.Base(path),
			Kind:       "fileset",
			LastSnapshot: connector.Snapshot{
				ExternalID: rel,
				CreatedAt:  info.ModTime().Truncate(time.Second),
				SizeBytes:  info.Size(),
			},
		})
		return nil
	})
	return out, err
}

func isArchive(path string) bool {
	name := strings.ToLower(filepath.Base(path))
	return strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".tgz") || strings.HasSuffix(name, ".zip")
}

func (s *Storage) ListSnapshots(ctx context.Context, mode connector.AccessMode, extID string) ([]connector.Snapshot, error) {
	info, err := os.Stat(filepath.Join(s.root, extID))
	if err != nil {
		return nil, err
	}
	return []connector.Snapshot{{
		ExternalID: extID,
		CreatedAt:  info.ModTime().Truncate(time.Second),
		SizeBytes:  info.Size(),
	}}, nil
}

// Open извлекает один файл из архива во временный файл и возвращает его.
func (s *Storage) Open(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, path string) (io.ReadCloser, int64, error) {
	stage, err := os.MkdirTemp("", "bv-open-*")
	if err != nil {
		return nil, 0, err
	}
	if err := s.extractOne(ctx, snap, path, stage); err != nil {
		os.RemoveAll(stage)
		return nil, 0, err
	}
	f, err := os.Open(filepath.Join(stage, filepath.Base(path)))
	if err != nil {
		os.RemoveAll(stage)
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		os.RemoveAll(stage)
		return nil, 0, err
	}
	return &tempFile{File: f, cleanup: func() { os.RemoveAll(stage) }}, info.Size(), nil
}

type tempFile struct {
	*os.File
	cleanup func()
}

func (t *tempFile) Close() error {
	err := t.File.Close()
	t.cleanup()
	return err
}

func (s *Storage) extractOne(ctx context.Context, snap connector.Snapshot, path, dest string) error {
	matched := false
	err := s.walk(ctx, snap, func(name string, size int64, open func() (io.ReadCloser, error)) error {
		if name != path && filepath.Base(name) != filepath.Base(path) {
			return nil
		}
		matched = true
		rc, err := open()
		if err != nil {
			return err
		}
		defer rc.Close()
		out, err := os.Create(filepath.Join(dest, filepath.Base(name)))
		if err != nil {
			return err
		}
		_, err = io.Copy(out, rc)
		out.Close()
		return err
	})
	if err != nil {
		return err
	}
	if !matched {
		return fmt.Errorf("storage: %s not found in %s", path, snap.ExternalID)
	}
	return nil
}

// Stage выгружает выбранные префиксы путей в dest с лимитами (zip-slip safe).
func (s *Storage) Stage(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, dest string, sel connector.Selector) error {
	if s.format == "restic" || s.format == "kopia" {
		return ErrUnsupported
	}
	var files, total int64
	return s.walk(ctx, snap, func(name string, size int64, open func() (io.ReadCloser, error)) error {
		if !selected(name, sel) {
			return nil
		}
		if sel.MaxFiles > 0 && files >= int64(sel.MaxFiles) {
			return ErrLimit
		}
		if sel.MaxBytes > 0 && total+size > sel.MaxBytes {
			return ErrLimit
		}
		target := filepath.Join(dest, name)
		if !within(dest, target) {
			return fmt.Errorf("storage: entry %q escapes destination", name)
		}
		rc, err := open()
		if err != nil {
			return err
		}
		defer rc.Close()
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		n, err := io.Copy(out, rc)
		out.Close()
		if err != nil {
			return err
		}
		files++
		total += n
		return nil
	})
}

func selected(name string, sel connector.Selector) bool {
	if len(sel.Paths) == 0 {
		return true
	}
	for _, p := range sel.Paths {
		p = strings.TrimPrefix(filepath.ToSlash(p), "/")
		if name == p || strings.HasPrefix(name, p+"/") || strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func within(root, target string) bool {
	rootAbs, _ := filepath.Abs(root)
	targetAbs, _ := filepath.Abs(target)
	return strings.HasPrefix(targetAbs, rootAbs+string(os.PathSeparator))
}

// walk итерирует регулярные записи архива; формат — по расширению копии.
func (s *Storage) walk(ctx context.Context, snap connector.Snapshot, fn func(name string, size int64, open func() (io.ReadCloser, error)) error) error {
	if s.format == "restic" || s.format == "kopia" {
		return ErrUnsupported
	}
	full := filepath.Join(s.root, snap.ExternalID)
	name := strings.ToLower(full)
	switch {
	case strings.HasSuffix(name, ".zip"):
		return s.walkZip(ctx, full, fn)
	case strings.HasSuffix(name, ".tar.gz"), strings.HasSuffix(name, ".tgz"):
		return s.walkTarGz(ctx, full, fn)
	}
	return fmt.Errorf("storage: unsupported archive format %s (tar.gz/tgz/zip supported)", snap.ExternalID)
}

func (s *Storage) walkZip(ctx context.Context, full string, fn func(string, int64, func() (io.ReadCloser, error)) error) error {
	zr, err := zip.OpenReader(full)
	if err != nil {
		return fmt.Errorf("storage: zip %s: %w", full, err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			continue
		}
		entry := f
		err := fn(entry.Name, int64(entry.UncompressedSize64), func() (io.ReadCloser, error) { return entry.Open() })
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Storage) walkTarGz(ctx context.Context, full string, fn func(string, int64, func() (io.ReadCloser, error)) error) error {
	f, err := os.Open(full)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("storage: gunzip %s: %w", full, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("storage: tar %s: %w", full, err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		// Каждую запись открываем через независимый поток: копируем во
		// временный файл, чтобы walk не зависел от позиции tar-ридера.
		tmp, err := os.CreateTemp("", "bv-entry-*")
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tmp, tr)
		tmp.Close()
		if copyErr != nil {
			os.Remove(tmp.Name())
			return copyErr
		}
		name := tmp.Name()
		open := func() (io.ReadCloser, error) { return os.Open(name) }
		callErr := fn(hdr.Name, hdr.Size, open)
		os.Remove(name)
		if callErr != nil {
			return callErr
		}
	}
}

// ExportImage — vzdump-архивы Proxmox: извлекаем образ диска из архива
// (DRL-3). Для прочих архивов — неприменимо (VM-экспорт через Veeam/Acronis
// идёт через их ExportImage).
func (s *Storage) ExportImage(ctx context.Context, snap connector.Snapshot, dest string) (string, string, error) {
	full := filepath.Join(s.root, snap.ExternalID)
	if !checkkit.IsVzdumpArchive(full) {
		return "", "", fmt.Errorf("storage: %s is not a vzdump archive (VM image export supported for Proxmox vzdump)", snap.ExternalID)
	}
	return checkkit.VzdumpExtractImage(full, dest)
}
