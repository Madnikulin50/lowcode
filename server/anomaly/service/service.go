package service

import (
	"context"
	"fmt"
	"time"

	composeService "github.com/madnikulin50/lowcode/server/compose/service"
	"github.com/madnikulin50/lowcode/server/store"
	"go.uber.org/zap"
)

var (
	// DefaultStore mirrors federation/service.DefaultStore: kept here (not
	// referenced from the base store package, which has no singleton of its
	// own) so REST handlers and the scanner share one instance without a
	// dedicated business-logic layer for what is, so far, plain CRUD over
	// config rows gated by the referenced Compose module's own permissions.
	DefaultStore store.Storer

	DefaultLogger *zap.Logger

	DefaultScanner *scanner

	// DefaultRansomScanner — syslog-детекция ransomware (specs/009, US3):
	// отдельный указатель, чтобы nil-сканер не ломал существующие ScanWindows.
	DefaultRansomScanner *scanner

	// ScanInterval is how often the scanner walks watched modules; not yet
	// exposed as a user-facing option (see options.AnomalyOpt in a later
	// pass if this needs to be admin-configurable).
	ScanInterval = 5 * time.Minute

	// WindowScanInterval is how often windowed stream rules (frequency/error
	// spikes, new templates, noisy processes) are evaluated.
	WindowScanInterval = time.Minute

	// RansomScanInterval is how often the syslog ransomware detector
	// (specs/009, US3) scans syslog_events against ransom_rules signatures.
	RansomScanInterval = time.Minute
)

func Initialize(_ context.Context, log *zap.Logger, s store.Storer) error {
	DefaultStore = s
	DefaultLogger = log.Named("anomaly")
	DefaultScanner = Scanner(DefaultLogger, DefaultStore, composeService.DefaultRecord)
	DefaultRansomScanner = DefaultScanner

	// Мост для compose/service (chat/MCP-инструменты ransom_scan_syslog):
	// compose/service не может импортировать anomaly/service (цикл).
	composeService.RansomSyslogScan = func(ctx context.Context, nsID uint64, windowSec int) (map[string]interface{}, error) {
		if DefaultRansomScanner == nil {
			return nil, fmt.Errorf("anomaly scanner is not initialized")
		}
		stats, err := DefaultRansomScanner.ScanRansomSyslog(ctx, nsID, RansomSyslogOpts{WindowSec: windowSec})
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{
			"rulesLoaded":       stats.RulesLoaded,
			"rowsRead":          stats.RowsRead,
			"matched":           stats.Matched,
			"incidentsCreated":  stats.IncidentsCreated,
			"incidentsUpdated":  stats.IncidentsUpdated,
			"watermark":         stats.Watermark,
			"skipped":           stats.Skipped,
			"skipReason":        stats.SkipReason,
		}, nil
	}

	return nil
}

// Watch starts the periodic anomaly scan. Called once at boot, alongside the
// other service Watch()ers (see server/app/boot_levels.go).
func Watch(ctx context.Context) {
	DefaultScanner.Watch(ctx, ScanInterval)
	DefaultScanner.WatchWindows(ctx, WindowScanInterval)
	DefaultRansomScanner.WatchRansomSyslog(ctx, RansomScanInterval)
}
