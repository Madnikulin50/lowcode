package agent

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
	"github.com/madnikulin50/lowcode/agents/checkkit"
)

// DrillProfile — одноразовый контейнер поверх staged-копии (DRL-1/DRL-2)
// или VM-учение (DRL-3..5, когда VM задан).
type DrillProfile struct {
	Image      string   `json:"image"`
	Cmd        string   `json:"cmd"` // shell-команда, /d = снапшот (read-only)
	Env        []string `json:"env,omitempty"`
	TimeoutSec int      `json:"timeoutSec,omitempty"`
	VM         *VMDrill `json:"vm,omitempty"` // не-nil → VM-учение в qemu
}

// DrillResult — итог учения (FR-4.3).
type DrillResult struct {
	BootOK bool          `json:"bootOK"`
	RTO    time.Duration `json:"rto"`
	Output string        `json:"output"`
}

// DrillContainer: staging → docker run --network none → вывод + RTO.
func (e *Engine) DrillContainer(ctx context.Context, conn connector.Connector, mode connector.AccessMode, snap connector.Snapshot, profile DrillProfile) (*DrillResult, error) {
	if profile.Image == "" || profile.Cmd == "" {
		return nil, fmt.Errorf("drill: image and cmd are required")
	}
	stage, err := os.MkdirTemp(e.StagingDir, "bv-drill-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	sel := connector.Selector{MaxFiles: e.QuickFiles, MaxBytes: e.QuickMB << 20}
	if err := conn.Stage(ctx, mode, snap, stage, sel); err != nil && err != connector.ErrSelectorLimit {
		return nil, fmt.Errorf("stage: %w", err)
	}

	runCtx := ctx
	cancel := func() {}
	if profile.TimeoutSec > 0 {
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(profile.TimeoutSec)*time.Second)
	}
	defer cancel()

	start := time.Now()
	sb := *e.Sandbox
	if profile.TimeoutSec > 0 {
		sb.TTL = time.Duration(profile.TimeoutSec) * time.Second
	}
	out, err := sb.Run(runCtx, checkkit.RunOpts{
		Image:    profile.Image,
		Cmd:      []string{"sh", "-c", profile.Cmd},
		MountDir: stage,
		Env:      profile.Env,
	})
	return & DrillResult{
		BootOK: err == nil,
		RTO:    time.Since(start),
		Output: truncate(out, 16<<10),
	}, nil
}

// Scenario — именованная конфигурация проверки/учения (решение А7: данные,
// не код). Записи модуля `scenarios` (BV-12) мапятся на эту структуру;
// типовой каталог — DefaultScenarios (ТЗ §3.5).
type Scenario struct {
	Handle  string `json:"handle"`
	Name    string `json:"name"`
	Kind    string `json:"kind"` // check | drill
	Profile string `json:"profile,omitempty"`
	Drill   DrillProfile `json:"drill,omitempty"`
}

// DefaultScenarios — типовой каталог (ТЗ §3.5): CHK-1..6, DRL-1..6.
func DefaultScenarios() []Scenario {
	return []Scenario{
		{Handle: "chk-documents", Name: "CHK-1 Документы файлового сервера", Kind: "check", Profile: "quick"},
		{Handle: "chk-pg-dump", Name: "CHK-2 PostgreSQL дамп", Kind: "drill",
			Drill: DrillProfile{Image: checkkit.PgImage, Cmd: pgValidateCmd(), Env: []string{"POSTGRES_PASSWORD=postgres"}}},
		{Handle: "chk-mysql-dump", Name: "CHK-3 MySQL дамп", Kind: "drill",
			Drill: DrillProfile{Image: checkkit.MySQLImage, Cmd: mysqlValidateCmd(), Env: []string{"MYSQL_ROOT_PASSWORD=rootroot"}}},
		{Handle: "chk-mssql-backup", Name: "CHK-4 MS SQL бэкап", Kind: "drill",
			Drill: DrillProfile{Image: checkkit.MSSQLImage, Cmd: mssqlValidateCmd(), Env: []string{"ACCEPT_EULA=Y", "MSSQL_SA_PASSWORD=Str0ngPa55w0rd!"}, TimeoutSec: 300}},
		{Handle: "chk-elastic-snapshot", Name: "CHK-5 Elastic снапшот", Kind: "check", Profile: "full"},
		{Handle: "chk-system-files", Name: "CHK-6 Системные файлы Linux-хоста", Kind: "check", Profile: "full"},
		{Handle: "drl-app-container", Name: "DRL-1 Приложение из файловой копии", Kind: "drill",
			Drill: DrillProfile{Image: "alpine:3", Cmd: "test -d /d"}},
		{Handle: "drl-db-replay", Name: "DRL-2 DB replay + контрольный запрос", Kind: "drill",
			Drill: DrillProfile{Image: checkkit.PgImage, Cmd: pgValidateCmd(), Env: []string{"POSTGRES_PASSWORD=postgres"}}},
		{Handle: "drl-vm-proxmox", Name: "DRL-3 VM Proxmox (vzdump → qemu)", Kind: "drill",
			Drill: DrillProfile{VM: &VMDrill{BootMarker: "login:", TimeoutSec: 600}, TimeoutSec: 600}},
		{Handle: "drl-vm-vmware", Name: "DRL-4 VM VMware (vmdk → qemu)", Kind: "drill",
			Drill: DrillProfile{VM: &VMDrill{BootMarker: "login:", TimeoutSec: 600}, TimeoutSec: 600}},
		{Handle: "drl-vm-hyperv", Name: "DRL-5 VM Hyper-V (vhdx → qemu)", Kind: "drill",
			Drill: DrillProfile{VM: &VMDrill{BootMarker: "login:", TimeoutSec: 600}, TimeoutSec: 600}},
	}
}

func mssqlValidateCmd() string {
	return `f=$(ls /d | head -1); test -n "$f" && /opt/mssql-tools18/bin/sqlcmd -S 127.0.0.1 -U sa -P "$MSSQL_SA_PASSWORD" -C -Q "RESTORE VERIFYONLY FROM DISK = N'/d/$f'" -l 60`
}

// pgValidateCmd/mysqlValidateCmd — команды проверки дампов (pg_restore --list /
// mysql replay) из checkkit. Базовое имя дампа указывается шаблоном:
// движок подставляет имя первого .sql/.dump файла из staging.
func pgValidateCmd() string {
	return `f=$(ls /d | head -1); test -n "$f" && pg_restore --list "/d/$f" >/tmp/l 2>/tmp/e || { cat /tmp/e; exit 1; }; wc -l < /tmp/l`
}

func mysqlValidateCmd() string {
	return `f=$(ls /d | head -1); test -n "$f" && mysql -h127.0.0.1 -uroot -p"$MYSQL_ROOT_PASSWORD" < "/d/$f" && mysql -h127.0.0.1 -uroot -p"$MYSQL_ROOT_PASSWORD" -N -e 'SELECT COUNT(*) FROM information_schema.tables WHERE table_schema NOT IN ("mysql","sys","information_schema","performance_schema")'`
}

// FindScenario ищет сценарий по handle (defaults + подмены из Compose).
func FindScenario(list []Scenario, handle string) (*Scenario, error) {
	for i := range list {
		if list[i].Handle == handle {
			return &list[i], nil
		}
	}
	return nil, fmt.Errorf("scenario %q not found", handle)
}
