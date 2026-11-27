// Package storage — общий S3-совместимый объектный стор агентов
// (вынесен из agents/backup/agent: ObjectStore + MinioConfig + safeStorageKey).
// ПТО использует его для оригиналов комплектов, страниц и артефактов.
package storage

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// MinioConfig — подключение к S3-совместимому хранилищу.
type MinioConfig struct {
	Endpoint string
	Access   string
	Secret   string
	Bucket   string
	Region   string
	Secure   bool
}

// ObjectStore — MinIO/S3 клиент.
type ObjectStore struct {
	client *minio.Client
	cfg    MinioConfig
}

// NewObjectStore — конструктор; пустой bucket по умолчанию — "backups"
// (совместимость с backup; ПТО передаёт свой явно).
func NewObjectStore(cfg MinioConfig) (*ObjectStore, error) {
	if strings.TrimSpace(cfg.Endpoint) == "" {
		return nil, fmt.Errorf("minio endpoint is empty")
	}
	if cfg.Bucket == "" {
		cfg.Bucket = "backups"
	}
	cl, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.Access, cfg.Secret, ""),
		Secure: cfg.Secure,
		Region: cfg.Region,
	})
	if err != nil {
		return nil, err
	}
	return &ObjectStore{client: cl, cfg: cfg}, nil
}

// EnsureBucket — создать бакет, если нет.
func (s *ObjectStore) EnsureBucket(ctx context.Context) error {
	ok, err := s.client.BucketExists(ctx, s.cfg.Bucket)
	if err != nil {
		return err
	}
	if ok {
		return nil
	}
	return s.client.MakeBucket(ctx, s.cfg.Bucket, minio.MakeBucketOptions{Region: s.cfg.Region})
}

// Bucket — имя бакета.
func (s *ObjectStore) Bucket() string { return s.cfg.Bucket }

// Config — конфигурация клиента.
func (s *ObjectStore) Config() MinioConfig { return s.cfg }

// Location — endpoint для локаторов.
func (s *ObjectStore) Location() string { return s.cfg.Endpoint }

// Close — no-op (соединение stateless).
func (s *ObjectStore) Close() error { return nil }

// Put — записать объект в основной бакет.
func (s *ObjectStore) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) (int64, error) {
	return s.PutBucket(ctx, s.cfg.Bucket, key, r, size, contentType)
}

// PutBucket — записать объект в явный бакет.
func (s *ObjectStore) PutBucket(ctx context.Context, bucket, key string, r io.Reader, size int64, contentType string) (int64, error) {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	info, err := s.client.PutObject(ctx, bucket, key, r, size, minio.PutObjectOptions{ContentType: contentType})
	if err != nil {
		return 0, err
	}
	return info.Size, nil
}

// Get — прочитать объект основного бакета.
func (s *ObjectStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.GetBucket(ctx, s.cfg.Bucket, key)
}

// GetBucket — прочитать объект явного бакета.
func (s *ObjectStore) GetBucket(ctx context.Context, bucket, key string) (io.ReadCloser, error) {
	return s.client.GetObject(ctx, bucket, key, minio.GetObjectOptions{})
}

// GetRange — Range-чтение [start,end) байт (читатель страниц получает
// части оригинала по 16 МиБ, как из кабинетного /files/{fileId}).
func (s *ObjectStore) GetRange(ctx context.Context, bucket, key string, start, end int64) (io.ReadCloser, error) {
	if bucket == "" {
		bucket = s.cfg.Bucket
	}
	opts := minio.GetObjectOptions{}
	if end > start {
		if err := opts.SetRange(start, end-1); err != nil {
			return nil, err
		}
	} else {
		if err := opts.SetRange(start, 0); err != nil {
			return nil, err
		}
	}
	return s.client.GetObject(ctx, bucket, key, opts)
}

// ListBucket — список ключей по префиксу.
func (s *ObjectStore) ListBucket(ctx context.Context, bucket, prefix string) ([]string, error) {
	var out []string
	for obj := range s.client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if obj.Err != nil {
			return nil, obj.Err
		}
		out = append(out, obj.Key)
	}
	return out, nil
}

// RemoveBucket — удалить объект явного бакета.
func (s *ObjectStore) RemoveBucket(ctx context.Context, bucket, key string) error {
	return s.client.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{})
}

// Remove — удалить объект основного бакета.
func (s *ObjectStore) Remove(ctx context.Context, key string) error {
	return s.RemoveBucket(ctx, s.cfg.Bucket, key)
}

// Stat — размер и MIME объекта (проверка неизменяемости при приёмке).
func (s *ObjectStore) Stat(ctx context.Context, bucket, key string) (size int64, contentType string, err error) {
	if bucket == "" {
		bucket = s.cfg.Bucket
	}
	info, err := s.client.StatObject(ctx, bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return 0, "", err
	}
	return info.Size, info.ContentType, nil
}

// Ping — лёгкая проверка доступности.
func (s *ObjectStore) Ping(ctx context.Context) error {
	_, err := s.client.BucketExists(ctx, s.cfg.Bucket)
	return err
}

// SafeKey отсекает key traversal: ключи вида "a/b/c" без ведущего слэша.
func SafeKey(key string) (string, error) {
	key = strings.TrimSpace(strings.ReplaceAll(key, "\\", "/"))
	key = strings.TrimPrefix(key, "/")
	if key == "" || key == "." || strings.HasPrefix(key, "..") || strings.Contains(key, "/../") {
		return "", fmt.Errorf("invalid storage key %q", key)
	}
	return key, nil
}
