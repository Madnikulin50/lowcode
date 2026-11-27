package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
	"github.com/madnikulin50/lowcode/agents/checkkit"
)

// Кросс-модовая сверка (решение А6, FR-1.8): один снапшот, проверенный в
// api- и storage-режиме, обязан дать одинаковый вердикт. Расхождение —
// находка category=mode_mismatch (антифрод: результат не подделан на
// уровне API системы РК).

// CheckCrossMode выполняет Check в обоих режимах (если коннектор их
// поддерживает) и возвращает пару вердиктов + находку при расхождении.
func (e *Engine) CheckCrossMode(ctx context.Context, conn connector.Connector, snap connector.Snapshot, opts CheckOptions) (api, storage *CheckResult, mismatch *Finding, err error) {
	modes := conn.Modes()
	var apiMode, storageMode bool
	for _, m := range modes {
		switch m {
		case connector.ModeAPI:
			apiMode = true
		case connector.ModeStorage:
			storageMode = true
		}
	}
	if !apiMode || !storageMode {
		return nil, nil, nil, fmt.Errorf("cross-mode check requires connector with both modes (has: %v)", modes)
	}
	apiRes, err := e.Check(ctx, conn, connector.ModeAPI, snap, opts)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("api mode: %w", err)
	}
	stRes, err := e.Check(ctx, conn, connector.ModeStorage, snap, opts)
	if err != nil {
		return apiRes, nil, nil, fmt.Errorf("storage mode: %w", err)
	}
	if apiRes.Verdict != stRes.Verdict {
		mismatch = &Finding{
			Severity: "medium", Category: "mode_mismatch",
			Path: snap.ExternalID,
			Detail: fmt.Sprintf("verdict mismatch: api=%s storage=%s", apiRes.Verdict, stRes.Verdict),
			Evidence: fmt.Sprintf("api stats %+v; storage stats %+v", apiRes.Stats, stRes.Stats),
		}
	}
	return apiRes, stRes, mismatch, nil
}

// VMDrill — профиль VM-учения (DRL-3..5).
type VMDrill struct {
	BootMarker string // маркер в serial-логе (guest signal)
	TimeoutSec int
}

// DrillVM: ExportImage → vzdump/qemu-img → qemu boot (без сети) → маркер.
func (e *Engine) DrillVM(ctx context.Context, conn connector.Connector, snap connector.Snapshot, vm VMDrill, vs *checkkit.VMSandbox) (*DrillResult, error) {
	if vs == nil {
		vs = &checkkit.VMSandbox{TTL: 10 * time.Minute, EnableKVM: true}
	}
	if vm.TimeoutSec > 0 {
		vs.TTL = time.Duration(vm.TimeoutSec) * time.Second
	}
	stage, err := os.MkdirTemp(e.StagingDir, "bv-vm-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)

	start := time.Now()
	imagePath, format, err := conn.ExportImage(ctx, snap, stage)
	if err != nil {
		return nil, fmt.Errorf("export image: %w", err)
	}
	// vmdk/vhd → qcow2 для загрузки.
	if format == "vmdk" || format == "vhd" {
		imagePath, err = vs.ConvertImage(ctx, imagePath, "qcow2")
		if err != nil {
			return nil, err
		}
		format = "qcow2"
	}
	if imagePath == "" || format == "" {
		return nil, fmt.Errorf("drill: empty image from ExportImage")
	}
	abs, err := filepath.Abs(imagePath)
	if err == nil {
		imagePath = abs
	}
	log, err := vs.BootImage(ctx, imagePath, format, vm.BootMarker)
	return &DrillResult{
		BootOK: err == nil,
		RTO:    time.Since(start),
		Output: truncate(log, 16<<10),
	}, nil
}

// ErrNoKVM — /dev/kvm недоступен (VM-учения требуют KVM, ТЗ §8).
var ErrNoKVM = errors.New("qemu: /dev/kvm not available")

// KVMAvailable проверяет доступность KVM на хосте агента.
func KVMAvailable() bool {
	_, err := os.Stat("/dev/kvm")
	return err == nil
}
