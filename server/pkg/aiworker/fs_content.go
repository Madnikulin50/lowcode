package aiworker

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DirContentStore хранит исходники документов в каталоге на диске. Ключ
// «workerID/docID» превращается в путь внутри Dir; внешние пути отвергаются,
// права — только владельцу.
type DirContentStore struct {
	Dir string
}

func (s *DirContentStore) path(key string) (string, error) {
	key = strings.Trim(strings.TrimSpace(key), "/")
	if key == "" || strings.Contains(key, "..") {
		return "", fmt.Errorf("недопустимый ключ содержимого: %q", key)
	}
	return filepath.Join(s.Dir, filepath.FromSlash(key)), nil
}

func (s *DirContentStore) Save(_ context.Context, key string, data []byte) error {
	p, err := s.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0750); err != nil {
		return err
	}
	return os.WriteFile(p, data, 0600)
}

func (s *DirContentStore) Load(_ context.Context, key string) ([]byte, error) {
	p, err := s.path(key)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

func (s *DirContentStore) Delete(_ context.Context, key string) error {
	p, err := s.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

var _ DocContentStore = (*DirContentStore)(nil)
