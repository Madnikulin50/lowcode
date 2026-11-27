package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
	"github.com/madnikulin50/lowcode/agents/checkkit"
	"github.com/madnikulin50/lowcode/agents/sdk"
)

// Agent — домен backup-verify: диспетчеризация операций на движок проверок
// и коннекторы систем РК, in-memory джобы, healthcheck инфраструктуры.
type Agent struct {
	cfg       Config
	scanner   checkkit.Scanner
	sandbox   *checkkit.Sandbox
	vmSandbox *checkkit.VMSandbox
	engine    *Engine
	scenarios []Scenario

	mu   sync.RWMutex
	jobs map[string]*JobStatus
	sem  chan struct{}

	connectors map[string]connector.Connector // имя подключения → коннектор
}

// New собирает агента: сканер/песочница checkkit, движок, типовые сценарии.
func New(cfg Config) *Agent {
	n := cfg.Concurrency
	if n <= 0 {
		n = 2
	}
	if err := os.MkdirAll(cfg.StagingDir, 0o755); err != nil {
		log.Printf("staging dir %s: %v", cfg.StagingDir, err)
	}
	sandbox := &checkkit.Sandbox{DockerHost: cfg.DockerHost, Memory: "1g", CPUs: "1", TTL: cfg.SandboxTTL}
	scanner := checkkit.ResolveScanner(cfg.ClamAVAddr, cfg.ScanMaxMB)
	vmTTL := time.Duration(cfg.VMTimeoutMin) * time.Minute
	vm := &checkkit.VMSandbox{TTL: vmTTL, EnableKVM: cfg.VMKVM && KVMAvailable()}
	return &Agent{
		cfg:       cfg,
		scanner:   scanner,
		sandbox:   sandbox,
		vmSandbox: vm,
		engine: &Engine{
			Scanner:    scanner,
			Sandbox:    sandbox,
			StagingDir: cfg.StagingDir,
			QuickFiles: cfg.QuickFiles,
			QuickMB:    cfg.QuickMB,
		},
		scenarios:  DefaultScenarios(),
		jobs:       map[string]*JobStatus{},
		sem:        make(chan struct{}, n),
		connectors: map[string]connector.Connector{},
	}
}

// RegisterConnector подключает коннектор под именем подключения (storage,
// rubrik, …). До появления записей Compose (BV-12) — из env в main.go.
func (a *Agent) RegisterConnector(name string, c connector.Connector) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.connectors[name] = c
}

func (a *Agent) connector(name string) connector.Connector {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.connectors[name]
}

func (a *Agent) connectorNames() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]string, 0, len(a.connectors))
	for k := range a.connectors {
		out = append(out, k)
	}
	return out
}

// resolveConnector: имя из параметра connector/systemID, иначе единственный
// зарегистрированный, иначе ошибка со списком доступных.
func (a *Agent) resolveConnector(req sdk.StartRequest) (string, connector.Connector, error) {
	name := firstNonEmpty(req.Param("connector"), req.Param("systemID"))
	if name != "" {
		if c := a.connector(name); c != nil {
			return name, c, nil
		}
		return "", nil, fmt.Errorf("connector %q not registered (available: %s)", name, strings.Join(a.connectorNames(), ", "))
	}
	if names := a.connectorNames(); len(names) == 1 {
		return names[0], a.connector(names[0]), nil
	}
	return "", nil, fmt.Errorf("param connector is required (available: %s)", strings.Join(a.connectorNames(), ", "))
}

// resolveMode: режим из параметра, иначем первый поддерживаемый коннектором.
func resolveMode(req sdk.StartRequest, c connector.Connector) connector.AccessMode {
	if m := req.Param("accessMode"); m != "" {
		return connector.AccessMode(m)
	}
	modes := c.Modes()
	if len(modes) > 0 {
		return modes[0]
	}
	return connector.ModeAPI
}

func (a *Agent) runningCount() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	n := 0
	for _, j := range a.jobs {
		if j.Status == sdk.StatusRunning {
			n++
		}
	}
	return n
}

// Health — расширенный healthcheck: состояние инфраструктуры проверок.
func (a *Agent) Health(ctx context.Context) map[string]any {
	heuristicOnly := false
	if cs, ok := a.scanner.(*checkkit.ClamAVScanner); ok {
		heuristicOnly = cs.Ping(ctx) != nil
	} else {
		heuristicOnly = true
	}
	var stagingUsed int64
	_ = filepath.WalkDir(a.cfg.StagingDir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, serr := d.Info(); serr == nil {
				stagingUsed += info.Size()
			}
		}
		return nil
	})
	return map[string]any{
		"status":        "ok",
		"clamav":        !heuristicOnly,
		"heuristicOnly": heuristicOnly,
		"docker":        a.sandbox.Available(),
		"stagingDir":    a.cfg.StagingDir,
		"stagingUsedMb": stagingUsed >> 20,
		"stagingMaxGb":  a.cfg.StagingMaxGB,
		"connectors":    a.connectorNames(),
		"jobsRunning":   a.runningCount(),
	}
}

// StartJob создаёт и запускает асинхронную джобу (check/drill/canary/discover).
func (a *Agent) StartJob(req sdk.StartRequest) (*JobStatus, error) {
	kind := JobKind(req.Operation)
	switch kind {
	case KindCheck, KindDrill, KindCanary, KindDiscover:
	default:
		return nil, fmt.Errorf("unknown async operation %q", req.Operation)
	}
	st := &JobStatus{
		ID:          uuid.New().String(),
		Kind:        kind,
		Status:      sdk.StatusRunning,
		RecordID:    req.RecordID,
		NamespaceID: req.NamespaceID.String(),
		Token:       req.Token,
		CallbackURL: req.CallbackURL,
		StartedAt:   time.Now(),
		Result:      map[string]any{},
	}
	if (st.NamespaceID == "" || st.NamespaceID == "0") && a.cfg.NamespaceID > 0 {
		st.NamespaceID = fmtUint(a.cfg.NamespaceID)
	}
	a.mu.Lock()
	a.jobs[st.ID] = st
	a.mu.Unlock()
	go a.run(context.Background(), st, req)
	return st, nil
}

func (a *Agent) run(ctx context.Context, st *JobStatus, req sdk.StartRequest) {
	a.sem <- struct{}{}
	defer func() { <-a.sem }()
	var err error
	switch st.Kind {
	case KindCheck:
		err = a.runCheck(ctx, st, req)
	case KindDrill:
		err = a.runDrill(ctx, st, req)
	case KindCanary:
		err = a.runCanary(ctx, st, req)
	case KindDiscover:
		err = a.runDiscover(ctx, st, req)
	}
	kind := st.finish(err)
	a.notify(st, kind)
}

// notify шлёт финальный колбэк цепочке (прогресс — throttled, позже BV-13).
func (a *Agent) notify(st *JobStatus, kind sdk.EventKind) {
	if st.CallbackURL == "" {
		return
	}
	env := Envelope(st, kind)
	sdk.NewCallback().NotifyEnv(st.ID, st.CallbackURL, st.Token, *env)
}

// --- Исполнители операций ----------------------------------------------------

func (a *Agent) runCheck(ctx context.Context, st *JobStatus, req sdk.StartRequest) error {
	_, conn, err := a.resolveConnector(req)
	if err != nil {
		return err
	}
	mode := resolveMode(req, conn)
	snap := connector.Snapshot{ExternalID: firstNonEmpty(req.Param("snapshotID"), req.Param("objectID"))}
	if snap.ExternalID == "" {
		return fmt.Errorf("snapshotID (external id копии) is required")
	}
	opts := CheckOptions{
		Profile:    firstNonEmpty(req.Param("profile"), "quick"),
		AccessMode: mode,
		Progress:   func(p string) { st.setMessage("checking " + p) },
	}
	res, err := a.engine.Check(ctx, conn, mode, snap, opts)
	if err != nil {
		return err
	}
	st.setResult(map[string]any{
		"verdict":  string(res.Verdict),
		"stats":    res.Stats,
		"findings": res.Findings,
	})
	st.setMessage("verdict: " + string(res.Verdict))
	return nil
}

func (a *Agent) runDrill(ctx context.Context, st *JobStatus, req sdk.StartRequest) error {
	_, conn, err := a.resolveConnector(req)
	if err != nil {
		return err
	}
	mode := resolveMode(req, conn)
	snap := connector.Snapshot{ExternalID: firstNonEmpty(req.Param("snapshotID"), req.Param("objectID"))}
	if snap.ExternalID == "" {
		return fmt.Errorf("snapshotID is required")
	}
	handle := firstNonEmpty(req.Param("scenarioID"), req.Param("scenario"), "drl-app-container")
	sc, err := FindScenario(a.scenarios, handle)
	if err != nil {
		return err
	}
	if sc.Kind != "drill" {
		return fmt.Errorf("scenario %q is not a drill", handle)
	}
	st.setMessage("drill " + handle)
	var res *DrillResult
	if sc.Drill.VM != nil {
		res, err = a.engine.DrillVM(ctx, conn, snap, *sc.Drill.VM, a.vmSandbox)
	} else {
		res, err = a.engine.DrillContainer(ctx, conn, mode, snap, sc.Drill)
	}
	if err != nil {
		return err
	}
	st.setResult(map[string]any{
		"bootOK": res.BootOK,
		"rtoSec": int64(res.RTO / time.Second),
		"output": res.Output,
	})
	if !res.BootOK {
		return fmt.Errorf("drill %s failed (see output)", handle)
	}
	st.setMessage("drill ok, RTO " + res.RTO.String())
	return nil
}

func (a *Agent) runCanary(ctx context.Context, st *JobStatus, req sdk.StartRequest) error {
	_, conn, err := a.resolveConnector(req)
	if err != nil {
		return err
	}
	mode := resolveMode(req, conn)
	snap := connector.Snapshot{ExternalID: firstNonEmpty(req.Param("snapshotID"), req.Param("objectID"))}
	if snap.ExternalID == "" {
		return fmt.Errorf("snapshotID is required")
	}
	var canaries []Canary
	if raw := req.Param("canaries"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &canaries); err != nil {
			return fmt.Errorf("canaries JSON: %w", err)
		}
	}
	if len(canaries) == 0 {
		return fmt.Errorf("no canaries provided (param canaries JSON array)")
	}
	findings, err := a.engine.CheckCanaries(ctx, conn, mode, snap, canaries)
	if err != nil {
		return err
	}
	st.setResult(map[string]any{
		"findings": findings,
		"checked":  len(canaries),
	})
	if len(findings) > 0 {
		return fmt.Errorf("%d canary findings", len(findings))
	}
	st.setMessage("canaries ok")
	return nil
}

func (a *Agent) runDiscover(ctx context.Context, st *JobStatus, req sdk.StartRequest) error {
	_, conn, err := a.resolveConnector(req)
	if err != nil {
		return err
	}
	mode := resolveMode(req, conn)
	objects, err := conn.Discover(ctx, mode)
	if err != nil {
		return err
	}
	items := make([]map[string]any, 0, len(objects))
	for _, o := range objects {
		items = append(items, map[string]any{
			"externalID": o.ExternalID,
			"name":       o.Name,
			"kind":       o.Kind,
			"policyName": o.PolicyName,
			"snapshotID": o.LastSnapshot.ExternalID,
		})
	}
	st.setItems(items)
	st.setResult(map[string]any{"found": len(objects)})
	st.setMessage(fmt.Sprintf("discovered %d objects", len(objects)))
	return nil
}

// --- Синхронные операции -----------------------------------------------------

// SystemTest — инфраструктура проверок или конкретное подключение (по
// параметру connector/systemID), режим — accessMode, иначе первый поддерживаемый.
func (a *Agent) SystemTest(ctx context.Context, req sdk.StartRequest) (any, error) {
	name := firstNonEmpty(req.Param("connector"), req.Param("systemID"))
	if name != "" {
		conn := a.connector(name)
		if conn == nil {
			return nil, fmt.Errorf("connector %q not registered (available: %s)", name, strings.Join(a.connectorNames(), ", "))
		}
		mode := resolveMode(req, conn)
		if err := conn.Test(ctx, mode); err != nil {
			return map[string]any{"ok": false, "connector": name, "mode": string(mode), "error": err.Error()}, nil
		}
		return map[string]any{"ok": true, "connector": name, "mode": string(mode)}, nil
	}
	h := a.Health(ctx)
	return map[string]any{
		"ok":          true,
		"clamav":      h["clamav"],
		"docker":      h["docker"],
		"connectors":  h["connectors"],
		"scannerMode": modeOf(a.scanner),
	}, nil
}

// Due — объекты, у которых подошло расписание (read-only, А5).
// Полноценная реализация — с чтением protected_objects из Compose (BV-13).
func (a *Agent) Due(ctx context.Context, req sdk.StartRequest) (any, error) {
	return []map[string]string{}, nil
}

func modeOf(sc checkkit.Scanner) string {
	if _, ok := sc.(*checkkit.ClamAVScanner); ok {
		return "clamav"
	}
	return "heuristic"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func fmtUint(v uint64) string {
	return fmt.Sprintf("%d", v)
}
