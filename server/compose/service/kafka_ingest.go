package service

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/pkg/rulesgo"
	"github.com/madnikulin50/lowcode/server/store"
	sysService "github.com/madnikulin50/lowcode/server/system/service"
	systemTypes "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/segmentio/kafka-go"
	"github.com/segmentio/kafka-go/sasl/plain"
	"go.uber.org/zap"

	automationService "github.com/madnikulin50/lowcode/server/automation/service"
)

const (
	kafkaIngestGroupPrefix     = "lowcode-ingest-"
	kafkaIngestDefaultAttempts = 3
	kafkaIngestTriggerType     = "kafka-ingest"
	kafkaDLQModuleHandle       = "kafka_dlq"
	kafkaReadBackoffMax        = 30 * time.Second
)

// kafkaMessageReader — читатель Kafka; интерфейс для подмены в тестах.
type kafkaMessageReader interface {
	FetchMessage(ctx context.Context) (kafka.Message, error)
	CommitMessages(ctx context.Context, msgs ...kafka.Message) error
	Close() error
}

// newKafkaMessageReader — фабрика читателя (переменная — подменяется в тестах).
// cfg должен быть уже с разрешёнными SecretRefs (resolveConnectorSecrets).
var newKafkaMessageReader = func(cfg types.ModuleConfigConnector, groupID string) (kafkaMessageReader, error) {
	rc := kafka.ReaderConfig{
		Brokers:        splitKafkaBrokers(cfg.KafkaBrokers),
		Topic:          cfg.KafkaTopic,
		GroupID:        groupID,
		MinBytes:       1,
		MaxBytes:       10 << 20,
		MaxWait:        time.Second,
		CommitInterval: 0, // коммит только вручную, после успешной обработки
		StartOffset:    kafka.LastOffset,
	}
	if cfg.KafkaPassword != "" {
		rc.Dialer = &kafka.Dialer{SASLMechanism: plain.Mechanism{Username: cfg.KafkaUsername, Password: cfg.KafkaPassword}}
	}
	return kafka.NewReader(rc), nil
}

// kafkaRunAsLookup — загрузка пользователя для run-as identity
// (переменная — подменяется в тестах).
var kafkaRunAsLookup = func(ctx context.Context, userID uint64) (auth.Identifiable, error) {
	if sysService.DefaultUser == nil {
		return nil, fmt.Errorf("user service is not available")
	}
	return sysService.DefaultUser.FindByAny(auth.SetIdentityToContext(ctx, auth.ServiceUser()), userID)
}

func splitKafkaBrokers(s string) []string {
	out := make([]string, 0, 4)
	for _, b := range strings.Split(s, ",") {
		if b = strings.TrimSpace(b); b != "" {
			out = append(out, b)
		}
	}
	return out
}

type (
	// kafkaIngestCounters — счётчики подписки с момента старта процесса.
	kafkaIngestCounters struct {
		Received uint64 `json:"received"`
		Written  uint64 `json:"written"`
		Skipped  uint64 `json:"skipped"`
		Failed   uint64 `json:"failed"`
		DLQ      uint64 `json:"dlq"`
	}

	// kafkaIngestStatus — состояние приема для REST (data-model.md «Подписка»).
	kafkaIngestStatus struct {
		Enabled   bool   `json:"enabled"`
		State     string `json:"state"` // stopped | running | error | paused_license
		LastError string `json:"lastError,omitempty"`
		// PauseReason / LicenseReasonCode — пауза по лицензии (specs/010).
		PauseReason       string              `json:"pauseReason,omitempty"`
		LicenseReasonCode string              `json:"licenseReasonCode,omitempty"`
		Counters          kafkaIngestCounters `json:"counters"`
	}

	kafkaSubscription struct {
		moduleID uint64
		cancel   context.CancelFunc
		reader   kafkaMessageReader
		identity auth.Identifiable
		status   *kafkaIngestStatus
	}

	// kafkaIngest — managed consumer-пул: одна подписка на модуль с
	// включенным kafka-приемом (FR-004, FR-008).
	kafkaIngest struct {
		mu   sync.Mutex
		subs map[uint64]*kafkaSubscription

		// workflowExec — точка подмены в тестах (по умолчанию ExecWorkflowByRef).
		workflowExec func(ctx context.Context, ref string, input map[string]interface{}, async bool) (*rulesgo.WorkflowRunResult, error)
	}
)

// DefaultKafkaIngest — менеджер kafka-приема (создаётся на загрузке пакета,
// зависимостей на старте не требует).
var DefaultKafkaIngest = &kafkaIngest{
	subs:         map[uint64]*kafkaSubscription{},
	workflowExec: automationService.ExecWorkflowByRef,
}

func (svc *kafkaIngest) log() *zap.Logger {
	if DefaultLogger != nil {
		return DefaultLogger
	}
	return zap.NewNop()
}

// ReconcileAll приводит подписки в соответствие с конфигами модулей
// (вызывается при старте сервера из compose Activate).
func (svc *kafkaIngest) ReconcileAll(ctx context.Context) {
	if DefaultModule == nil || DefaultStore == nil {
		return
	}
	if auth.GetIdentityFromContext(ctx) == nil {
		ctx = auth.SetIdentityToContext(ctx, auth.ServiceUser())
	}

	set, _, err := store.SearchComposeModules(ctx, DefaultStore, types.ModuleFilter{
		Paging: filter.Paging{Limit: 10000},
	})
	if err != nil {
		svc.log().Warn("kafka ingest: reconcile all: module list failed", zap.Error(err))
		return
	}

	enabled := map[uint64]bool{}
	for _, m := range set {
		if m.Config.Connector.Type != "kafka" || !m.Config.Connector.KafkaEnabled {
			continue
		}
		fields, _, err := store.SearchComposeModuleFields(ctx, DefaultStore, types.ModuleFieldFilter{
			ModuleID: []uint64{m.ID},
		})
		if err != nil {
			svc.log().Warn("kafka ingest: reconcile all: module fields load failed",
				zap.Uint64("moduleID", m.ID), zap.Error(err))
			continue
		}
		m.Fields = fields
		enabled[m.ID] = true
		svc.ReconcileModule(ctx, m)
	}

	svc.mu.Lock()
	for id, sub := range svc.subs {
		if !enabled[id] {
			svc.stopLocked(id, sub)
		}
	}
	svc.mu.Unlock()
}

// ReconcileModule запускает/перезапускает/останавливает подписку модуля
// (вызывается после сохранения/удаления модуля, пост-коммит).
func (svc *kafkaIngest) ReconcileModule(ctx context.Context, m *types.Module) {
	if m == nil {
		return
	}
	cfg := m.Config.Connector
	if cfg.Type != "kafka" || !cfg.KafkaEnabled {
		svc.Stop(m.ID)
		return
	}
	svc.start(ctx, m)
}

// Stop останавливает подписку модуля, если она есть.
func (svc *kafkaIngest) Stop(moduleID uint64) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if sub, ok := svc.subs[moduleID]; ok {
		svc.stopLocked(moduleID, sub)
	}
}

func (svc *kafkaIngest) stopLocked(moduleID uint64, sub *kafkaSubscription) {
	if sub.cancel != nil {
		sub.cancel()
	}
	if sub.reader != nil {
		_ = sub.reader.Close()
	}
	delete(svc.subs, moduleID)
}

// Status возвращает состояние приема модуля (для REST-статуса, FR-011).
func (svc *kafkaIngest) Status(moduleID uint64) kafkaIngestStatus {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if sub, ok := svc.subs[moduleID]; ok && sub.status != nil {
		return *sub.status
	}
	return kafkaIngestStatus{State: "stopped"}
}

func (svc *kafkaIngest) start(ctx context.Context, m *types.Module) {
	cfg := m.Config.Connector

	groupID := cfg.KafkaGroup
	if groupID == "" {
		groupID = fmt.Sprintf("%s%d", kafkaIngestGroupPrefix, m.ID)
	}

	resolved, err := resolveConnectorSecrets(ctx, cfg)
	if err != nil {
		svc.setError(m.ID, fmt.Errorf("secrets: %w", err))
		return
	}

	reader, err := newKafkaMessageReader(resolved, groupID)
	if err != nil {
		svc.setError(m.ID, err)
		return
	}

	identity, err := svc.runAsIdentity(ctx, m)
	if err != nil {
		_ = reader.Close()
		svc.setError(m.ID, err)
		return
	}

	runCtx, cancel := context.WithCancel(context.Background())
	sub := &kafkaSubscription{
		moduleID: m.ID,
		cancel:   cancel,
		reader:   reader,
		identity: identity,
		status:   &kafkaIngestStatus{Enabled: true, State: "running"},
	}

	svc.mu.Lock()
	if prev, ok := svc.subs[m.ID]; ok {
		svc.stopLocked(m.ID, prev)
	}
	svc.subs[m.ID] = sub
	svc.mu.Unlock()

	svc.log().Info("kafka ingest: subscription started",
		zap.Uint64("moduleID", m.ID), zap.String("topic", cfg.KafkaTopic), zap.String("group", groupID))
	go svc.loop(runCtx, sub, m)
}

// runAsIdentity — identity для записи (FR-005): паттерн
// automation/service/workflow.go — ServiceUser-lookup → полные роли
// пользователя. KafkaRunAsUserID обязателен при включенном приеме
// (validateModuleConnectorConfig); UI подставляет включившего прием.
func (svc *kafkaIngest) runAsIdentity(ctx context.Context, m *types.Module) (auth.Identifiable, error) {
	userID := m.Config.Connector.KafkaRunAsUserID
	if userID == 0 {
		return nil, fmt.Errorf("kafka ingest: не указан пользователь для записи (kafkaRunAsUserID)")
	}

	u, err := kafkaRunAsLookup(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("kafka ingest: run-as user %d: %w", userID, err)
	}
	return u, nil
}

// kafkaLicensePauseInterval — пауза между проверками лицензии в цикле
// приёма (production 5с; тесты укорачивают).
var kafkaLicensePauseInterval = 5 * time.Second

// ErrLicenseNamespacePaused — типизированная пауза по лицензии: не считается
// попыткой обработки, не идёт в DLQ, сообщение не коммитится (FR-021).
var ErrLicenseNamespacePaused = stderrors.New("kafka ingest: namespace license paused")

func (svc *kafkaIngest) loop(ctx context.Context, sub *kafkaSubscription, m *types.Module) {
	defer func() {
		if p := recover(); p != nil {
			svc.log().Error("kafka ingest: subscription panic",
				zap.Uint64("moduleID", sub.moduleID), zap.Any("panic", p), zap.String("stack", string(debug.Stack())))
		}
	}()

	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}

		// Пауза по лицензии до чтения: 0 fetch/commit/attempts (FR-021).
		if err := license.Default().CheckNamespaceBackground(m.NamespaceID); err != nil {
			svc.setLicensePause(sub, err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(kafkaLicensePauseInterval):
			}
			continue
		}
		svc.clearLicensePause(sub)

		msg, err := sub.reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			svc.setState(sub, "error", err)
			svc.log().Warn("kafka ingest: fetch failed", zap.Uint64("moduleID", sub.moduleID), zap.Error(err))
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff *= 2; backoff > kafkaReadBackoffMax {
				backoff = kafkaReadBackoffMax
			}
			continue
		}

		backoff = time.Second
		svc.setState(sub, "running", nil)
		svc.inc(sub, func(c *kafkaIngestCounters) { c.Received++ })
		svc.processWithRetries(ctx, sub, m, msg)
	}
}

// processWithRetries — попытки обработки ≤ kafkaMaxAttempts с backoff;
// исчерпание → DLQ → коммит; ошибка DLQ → без коммита (FR-009).
func (svc *kafkaIngest) processWithRetries(ctx context.Context, sub *kafkaSubscription, m *types.Module, msg kafka.Message) {
	maxAttempts := m.Config.Connector.KafkaMaxAttempts
	if maxAttempts < 1 {
		maxAttempts = kafkaIngestDefaultAttempts
	}

	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if attempt > 1 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(retryBackoff(attempt)):
			}
		}

		var skip bool
		skip, err = svc.process(ctx, sub, m, msg)
		if stderrors.Is(err, ErrLicenseNamespacePaused) {
			// Пауза по лицензии: держим сообщение, не тратим попытки, не DLQ,
			// не коммитим. Ждём восстановления и повторяем обработку.
			svc.setLicensePause(sub, err)
			for {
				select {
				case <-ctx.Done():
					return
				case <-time.After(kafkaLicensePauseInterval):
				}
				if err := license.Default().CheckNamespaceBackground(m.NamespaceID); err == nil {
					break
				}
				svc.setLicensePause(sub, err)
			}
			svc.clearLicensePause(sub)
			svc.setState(sub, "running", nil)
			skip, err = svc.process(ctx, sub, m, msg)
			if err == nil {
				if skip {
					svc.inc(sub, func(c *kafkaIngestCounters) { c.Skipped++ })
				} else {
					svc.inc(sub, func(c *kafkaIngestCounters) { c.Written++ })
				}
				svc.commit(ctx, sub, msg)
				return
			}
		}
		if err == nil {
			if skip {
				svc.inc(sub, func(c *kafkaIngestCounters) { c.Skipped++ })
			} else {
				svc.inc(sub, func(c *kafkaIngestCounters) { c.Written++ })
			}
			svc.commit(ctx, sub, msg)
			return
		}

		svc.log().Warn("kafka ingest: process attempt failed",
			zap.Uint64("moduleID", sub.moduleID), zap.Int("attempt", attempt), zap.Error(err))
	}

	svc.inc(sub, func(c *kafkaIngestCounters) { c.Failed++ })

	if kafkaDLQEnabled(m.Config.Connector) {
		if derr := svc.writeDLQ(ctx, m, msg, err); derr != nil {
			svc.setState(sub, "error", derr)
			svc.log().Error("kafka ingest: DLQ write failed, message not committed",
				zap.Uint64("moduleID", sub.moduleID), zap.Error(derr))
			return
		}
		svc.inc(sub, func(c *kafkaIngestCounters) { c.DLQ++ })
	}

	svc.commit(ctx, sub, msg)
}

func retryBackoff(attempt int) time.Duration {
	d := time.Second << (attempt - 1)
	if d > kafkaReadBackoffMax {
		return kafkaReadBackoffMax
	}
	return d
}

func (svc *kafkaIngest) commit(ctx context.Context, sub *kafkaSubscription, msg kafka.Message) {
	if err := sub.reader.CommitMessages(ctx, msg); err != nil && ctx.Err() == nil {
		svc.setState(sub, "error", err)
		svc.log().Warn("kafka ingest: commit failed", zap.Uint64("moduleID", sub.moduleID), zap.Error(err))
	}
}

// process — одна попытка обработки сообщения; skip=true — осознанное
// отклонение (__skip), не ошибка.
func (svc *kafkaIngest) process(ctx context.Context, sub *kafkaSubscription, m *types.Module, msg kafka.Message) (skip bool, err error) {
	// Лицензионная пауза в окне после FetchMessage: типизированная ошибка
	// вне счётчика попыток, без DLQ и коммита (FR-021).
	if err := license.Default().CheckNamespaceBackground(m.NamespaceID); err != nil {
		return false, fmt.Errorf("%w: %w", ErrLicenseNamespacePaused, err)
	}

	cfg := m.Config.Connector
	switch {
	case cfg.KafkaRuleChainID != "":
		return svc.processViaChain(ctx, sub, m, msg)
	case cfg.KafkaWorkflowRef != "":
		return svc.processViaWorkflow(ctx, sub, m, msg)
	default:
		return svc.processDirect(ctx, sub, m, msg)
	}
}

// processDirect — прямая запись по fieldMapping (+ same-name fallback)
// через переиспользование mapToRecordSet (FR-003).
func (svc *kafkaIngest) processDirect(ctx context.Context, sub *kafkaSubscription, m *types.Module, msg kafka.Message) (bool, error) {
	var item map[string]any
	if err := json.Unmarshal(msg.Value, &item); err != nil {
		return false, fmt.Errorf("invalid JSON in message value: %w", err)
	}

	set, err := mapToRecordSet([]map[string]any{item}, m)
	if err != nil {
		return false, err
	}
	if len(set) == 0 {
		return false, fmt.Errorf("message produced no record")
	}

	_, dd, err := DefaultRecord.Create(withKafkaRunAs(ctx, sub), set[0])
	if err != nil {
		return false, err
	}
	if dd != nil && !dd.IsValid() {
		return false, fmt.Errorf("record validation failed: %s", recordValueErrorsText(dd))
	}
	return false, nil
}

// processViaChain — обработка сообщения rule chain; запись — из финальных
// переменных цепочки (FR-006, contracts §2).
func (svc *kafkaIngest) processViaChain(ctx context.Context, sub *kafkaSubscription, m *types.Module, msg kafka.Message) (bool, error) {
	if DefaultRuleEngine == nil {
		return false, fmt.Errorf("rule engine is not available yet")
	}

	res, err := DefaultRuleEngine.RunWithLog(ctx, m.Config.Connector.KafkaRuleChainID, kafkaEnvelopeVars(msg), kafkaIngestTriggerType)
	if err != nil {
		return false, err
	}
	if res == nil {
		return false, fmt.Errorf("chain %q returned no result", m.Config.Connector.KafkaRuleChainID)
	}
	return svc.createFromVars(ctx, sub, m, res.Output)
}

// processViaWorkflow — обработка сообщения workflow; запись — из выходных
// переменных workflow (FR-007, contracts §3).
func (svc *kafkaIngest) processViaWorkflow(ctx context.Context, sub *kafkaSubscription, m *types.Module, msg kafka.Message) (bool, error) {
	input := kafkaEnvelopeVars(msg)
	input["__source"] = kafkaIngestTriggerType
	input["__moduleID"] = m.ID

	res, err := svc.workflowExec(ctx, m.Config.Connector.KafkaWorkflowRef, input, false)
	if err != nil {
		return false, err
	}
	if res == nil {
		return false, fmt.Errorf("workflow %q returned no result", m.Config.Connector.KafkaWorkflowRef)
	}
	return svc.createFromVars(ctx, sub, m, res.Results)
}

// createFromVars создаёт запись из переменных обработки: переменные с
// именами полей модуля → значения; __skip truthy → отклонение без ошибки.
func (svc *kafkaIngest) createFromVars(ctx context.Context, sub *kafkaSubscription, m *types.Module, vars map[string]interface{}) (bool, error) {
	if kafkaTruthy(vars["__skip"]) {
		return true, nil
	}

	values := make(types.RecordValueSet, 0, len(vars))
	for name, v := range vars {
		if strings.HasPrefix(name, "__") || v == nil {
			continue
		}
		if f := m.Fields.FindByName(name); f != nil {
			values = append(values, &types.RecordValue{Name: name, Value: kafkaStringify(v)})
		}
	}
	if len(values) == 0 {
		return false, fmt.Errorf("processing result has no variables matching fields of module %q", m.Handle)
	}

	_, dd, err := DefaultRecord.Create(withKafkaRunAs(ctx, sub), &types.Record{
		NamespaceID: m.NamespaceID,
		ModuleID:    m.ID,
		Values:      values,
	})
	if err != nil {
		return false, err
	}
	if dd != nil && !dd.IsValid() {
		return false, fmt.Errorf("record validation failed: %s", recordValueErrorsText(dd))
	}
	return false, nil
}

// kafkaEnvelopeVars — вход обработки (contracts §2): метаданные + value +
// распарсенный json (null при невалидном).
func kafkaEnvelopeVars(msg kafka.Message) map[string]interface{} {
	vars := map[string]interface{}{
		"topic":     msg.Topic,
		"key":       string(msg.Key),
		"value":     string(msg.Value),
		"partition": msg.Partition,
		"offset":    msg.Offset,
	}
	var j map[string]any
	if err := json.Unmarshal(msg.Value, &j); err == nil {
		vars["json"] = j
	}
	return vars
}

func withKafkaRunAs(ctx context.Context, sub *kafkaSubscription) context.Context {
	return auth.SetIdentityToContext(ctx, sub.identity)
}

func kafkaDLQEnabled(cfg types.ModuleConfigConnector) bool {
	return cfg.KafkaDLQ == nil || *cfg.KafkaDLQ
}

func kafkaTruthy(v interface{}) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return t == "true" || t == "1" || t == "yes"
	case int:
		return t != 0
	case int64:
		return t != 0
	case float64:
		return t != 0
	default:
		return false
	}
}

func kafkaStringify(v interface{}) string {
	switch t := v.(type) {
	case string:
		return t
	case []byte:
		return string(t)
	default:
		if b, err := json.Marshal(v); err == nil {
			if _, isObj := v.(map[string]any); isObj {
				return string(b)
			}
			if _, isArr := v.([]any); isArr {
				return string(b)
			}
		}
		return fmt.Sprintf("%v", v)
	}
}

func recordValueErrorsText(dd *types.RecordValueErrorSet) string {
	msgs := make([]string, 0, len(dd.Set))
	for _, e := range dd.Set {
		msgs = append(msgs, fmt.Sprintf("%s: %s", e.Kind, e.Message))
	}
	return strings.Join(msgs, "; ")
}

// writeDLQ пишет сообщение в DLQ-модуль namespace'а (FR-009, contracts §4)
// под ServiceUser-контекстом.
func (svc *kafkaIngest) writeDLQ(ctx context.Context, m *types.Module, msg kafka.Message, cause error) error {
	sysCtx := auth.SetIdentityToContext(ctx, auth.ServiceUser())

	dlqMod, err := svc.ensureDLQModule(sysCtx, m.NamespaceID)
	if err != nil {
		return fmt.Errorf("DLQ module: %w", err)
	}

	source := m.Handle
	if source == "" {
		source = strconv.FormatUint(m.ID, 10)
	}

	_, dd, err := DefaultRecord.Create(sysCtx, &types.Record{
		NamespaceID: m.NamespaceID,
		ModuleID:    dlqMod.ID,
		Values: types.RecordValueSet{
			&types.RecordValue{Name: "topic", Value: msg.Topic},
			&types.RecordValue{Name: "key", Value: string(msg.Key)},
			&types.RecordValue{Name: "value", Value: string(msg.Value)},
			&types.RecordValue{Name: "partition", Value: strconv.Itoa(msg.Partition)},
			&types.RecordValue{Name: "offset", Value: strconv.FormatInt(msg.Offset, 10)},
			&types.RecordValue{Name: "error", Value: cause.Error()},
			&types.RecordValue{Name: "source_module", Value: source},
		},
	})
	if err != nil {
		var rve *types.RecordValueErrorSet
		if errors.As(err, &rve) {
			return fmt.Errorf("DLQ record: %s", recordValueErrorsText(rve))
		}
		return err
	}
	if dd != nil && !dd.IsValid() {
		return fmt.Errorf("DLQ record: %s", recordValueErrorsText(dd))
	}
	return nil
}

// ensureDLQModule находит или лениво создаёт DLQ-модуль namespace'а
// (data-model.md «DLQ-модуль»).
func (svc *kafkaIngest) ensureDLQModule(ctx context.Context, namespaceID uint64) (*types.Module, error) {
	primaryID, err := svc.primaryConnectionID(ctx)
	if err != nil {
		return nil, err
	}

	if m, err := DefaultModule.FindByHandle(ctx, namespaceID, kafkaDLQModuleHandle); err == nil && m != nil {
		if m.Config.DAL.ConnectionID != primaryID {
			modSvc, ok := DefaultModule.(*module)
			if !ok {
				return nil, fmt.Errorf("unexpected module service type %T", DefaultModule)
			}
			ns, err := loadNamespace(ctx, DefaultStore, namespaceID)
			if err != nil {
				return nil, err
			}
			m.Config.DAL.ConnectionID = primaryID
			if err = DalModelReplace(ctx, DefaultStore, modSvc.schemaAltManager, modSvc.dal, ns, m); err != nil {
				return nil, err
			}
			if err = svc.applyModuleAlterations(ctx, namespaceID, m.ID); err != nil {
				return nil, err
			}
		}
		return m, nil
	}

	field := func(name, kind string) *types.ModuleField {
		return &types.ModuleField{Name: name, Kind: kind}
	}

	m, err := DefaultModule.Create(ctx, &types.Module{
		NamespaceID: namespaceID,
		Name:        "Kafka DLQ",
		Handle:      kafkaDLQModuleHandle,
		Config: types.ModuleConfig{
			DAL: types.ModuleConfigDAL{ConnectionID: primaryID},
		},
		Fields: types.ModuleFieldSet{
			field("topic", "String"),
			field("key", "String"),
			field("value", "Text"),
			field("partition", "Number"),
			field("offset", "Number"),
			field("error", "Text"),
			field("source_module", "String"),
		},
	})
	if err != nil {
		return nil, err
	}
	if err = svc.applyModuleAlterations(ctx, namespaceID, m.ID); err != nil {
		return nil, err
	}
	return m, nil
}

func (svc *kafkaIngest) primaryConnectionID(ctx context.Context) (uint64, error) {
	if DefaultStore == nil {
		return 1, nil
	}
	set, _, err := store.SearchDalConnections(ctx, DefaultStore, systemTypes.DalConnectionFilter{
		Type: systemTypes.DalPrimaryConnectionResourceType,
	})
	if err != nil || len(set) == 0 {
		return 1, nil
	}
	return set[0].ID, nil
}

func (svc *kafkaIngest) applyModuleAlterations(ctx context.Context, namespaceID, moduleID uint64) error {
	modSvc, ok := DefaultModule.(*module)
	if DefaultStore == nil || !ok || modSvc.schemaAltManager == nil {
		return nil
	}
	resource := fmt.Sprintf("corteza::compose:module/%d/%d", namespaceID, moduleID)
	set, _, err := store.SearchDalSchemaAlterations(ctx, DefaultStore, systemTypes.DalSchemaAlterationFilter{
		Resource: []string{resource},
	})
	if err != nil {
		return err
	}
	var ids []uint64
	for _, a := range set {
		if a.CompletedAt == nil && a.DismissedAt == nil {
			ids = append(ids, a.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return sysService.DefaultDalSchemaAlteration.Apply(ctx, ids...)
}

func (svc *kafkaIngest) setState(sub *kafkaSubscription, state string, err error) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	sub.status.State = state
	if err != nil {
		sub.status.LastError = err.Error()
	} else if state == "running" {
		sub.status.LastError = ""
	}
}

// setLicensePause фиксирует состояние паузы по лицензии с кодом причины.
func (svc *kafkaIngest) setLicensePause(sub *kafkaSubscription, err error) {
	svc.mu.Lock()
	sub.status.State = "paused_license"
	sub.status.PauseReason = "license"
	if ce := new(license.CodeError); errors.As(err, &ce) {
		sub.status.LicenseReasonCode = ce.Code
		sub.status.LastError = ce.Error()
	} else {
		sub.status.LicenseReasonCode = license.CodeNamespaceNotLicensed
		sub.status.LastError = err.Error()
	}
	svc.mu.Unlock()
}

// clearLicensePause снимает паузу (вызывается при восстановлении лицензии).
func (svc *kafkaIngest) clearLicensePause(sub *kafkaSubscription) {
	svc.mu.Lock()
	if sub.status.State == "paused_license" {
		sub.status.State = "running"
		sub.status.PauseReason = ""
		sub.status.LicenseReasonCode = ""
		sub.status.LastError = ""
	}
	svc.mu.Unlock()
}

// setError фиксирует ошибку старта подписки (без goroutine/reader).
func (svc *kafkaIngest) setError(moduleID uint64, err error) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if prev, ok := svc.subs[moduleID]; ok {
		svc.stopLocked(moduleID, prev)
	}
	svc.subs[moduleID] = &kafkaSubscription{
		moduleID: moduleID,
		status:   &kafkaIngestStatus{Enabled: true, State: "error", LastError: err.Error()},
	}
	svc.log().Warn("kafka ingest: subscription error", zap.Uint64("moduleID", moduleID), zap.Error(err))
}

func (svc *kafkaIngest) inc(sub *kafkaSubscription, fn func(*kafkaIngestCounters)) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	fn(&sub.status.Counters)
}

// validateModuleConnectorConfig — валидация конфига kafka-приема при
// сохранении модуля (FR-003, contracts/kafka-ingest-config.md). Вызывается
// из module.Create и handleUpdate.
func validateModuleConnectorConfig(ctx context.Context, m *types.Module) error {
	cfg := m.Config.Connector
	if cfg.Type != "kafka" || !cfg.KafkaEnabled {
		return nil
	}

	if len(splitKafkaBrokers(cfg.KafkaBrokers)) == 0 || cfg.KafkaTopic == "" {
		return fmt.Errorf("Укажите брокеров и топик Kafka")
	}

	if cfg.KafkaRuleChainID != "" && cfg.KafkaWorkflowRef != "" {
		return fmt.Errorf("Обработка задаётся либо цепочкой, либо процессом — не обоими")
	}

	if len(cfg.FieldMapping) == 0 && cfg.KafkaRuleChainID == "" && cfg.KafkaWorkflowRef == "" {
		return fmt.Errorf("Задайте маппинг полей или выберите цепочку/процесс обработки")
	}

	if cfg.KafkaMaxAttempts < 0 {
		return fmt.Errorf("Число попыток обработки должно быть не меньше 1")
	}

	if cfg.KafkaRunAsUserID == 0 {
		return fmt.Errorf("Укажите пользователя для записи (run-as)")
	}

	if cfg.KafkaRuleChainID != "" {
		if DefaultRuleEngine == nil || DefaultRuleEngine.Chain(cfg.KafkaRuleChainID) == nil {
			return fmt.Errorf("Цепочка обработки с таким ID не найдена")
		}
	}

	if cfg.KafkaWorkflowRef != "" && !automationService.WorkflowRefExists(cfg.KafkaWorkflowRef) {
		return fmt.Errorf("Процесс с таким именем/ID не найден")
	}

	if cfg.KafkaRunAsUserID != 0 {
		if _, err := kafkaRunAsLookup(ctx, cfg.KafkaRunAsUserID); err != nil {
			return fmt.Errorf("Пользователь для записи не найден")
		}
	}

	return nil
}
