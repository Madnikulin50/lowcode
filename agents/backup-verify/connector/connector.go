// Package connector — интерфейс коннекторов систем РК/хранилищ (ТЗ §5.2).
// Реализации: rubrik (api), storage (storage-режим) — BV-06/BV-07; далее
// veeam, acronis, tivoli, rubackup, filecloud-коннекторы.
package connector

import (
	"context"
	"errors"
	"io"
	"time"
)

// ErrSelectorLimit — превышены лимиты выгрузки (Selector): потребитель решает,
// считать ли частичную выгрузку допустимой (quick-профиль) или ошибкой.
var ErrSelectorLimit = errors.New("connector: selector limit exceeded")

// AccessMode — режим доступа к содержимому копий (решение А6: оба режима
// в одном агенте, переключение — в настройках подключения).
type AccessMode string

const (
	ModeAPI     AccessMode = "api"     // REST API сервера управления
	ModeStorage AccessMode = "storage" // прямое чтение файлов хранилища
)

// Snapshot — точка восстановления объекта защиты.
type Snapshot struct {
	ExternalID string
	CreatedAt  time.Time
	SizeBytes  int64
}

// Object — объект защиты в системе РК / единица хранения.
type Object struct {
	ExternalID   string
	Name         string
	Kind         string // vm/host/fileset/share/database/application/saas/other
	PolicyName   string
	LastSnapshot Snapshot
}

// Selector — ограничения выгрузки (quick-профиль и drill-staging).
type Selector struct {
	Paths    []string // префиксы путей (пусто = всё)
	MaxFiles int
	MaxBytes int64
}

// Connector — единый интерфейс независимо от системы и режима.
type Connector interface {
	// Modes — поддерживаемые режимы доступа.
	Modes() []AccessMode
	// Test — доступность и права (read-only!) в заданном режиме.
	Test(ctx context.Context, mode AccessMode) error
	// Discover — объекты защиты + последний снапшот каждого.
	Discover(ctx context.Context, mode AccessMode) ([]Object, error)
	ListSnapshots(ctx context.Context, mode AccessMode, extID string) ([]Snapshot, error)
	// Open — потоковое чтение одного файла из снапшота (размер, если известен).
	Open(ctx context.Context, mode AccessMode, snap Snapshot, path string) (io.ReadCloser, int64, error)
	// Stage — выгрузка выбранного поддерева в dest (каталог на диске агента).
	Stage(ctx context.Context, mode AccessMode, snap Snapshot, dest string, sel Selector) error
	// ExportImage — экспорт загрузочного образа VM (путь, формат: qcow2/vmdk/vhdx). Фаза 2.
	ExportImage(ctx context.Context, snap Snapshot, dest string) (string, string, error)
}
