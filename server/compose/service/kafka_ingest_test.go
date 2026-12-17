package service

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/dal"
	"github.com/madnikulin50/lowcode/server/pkg/logger"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	"github.com/madnikulin50/lowcode/server/pkg/rulesgo"
	sysService "github.com/madnikulin50/lowcode/server/system/service"
	sysTypes "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// fakeKafkaReader — очередь сообщений + журнал коммитов для тестов.
type fakeKafkaReader struct {
	mu       sync.Mutex
	messages []kafka.Message
	commits  []kafka.Message
	closed   bool
}

func (f *fakeKafkaReader) FetchMessage(ctx context.Context) (kafka.Message, error) {
	f.mu.Lock()
	if len(f.messages) > 0 {
		m := f.messages[0]
		f.messages = f.messages[1:]
		f.mu.Unlock()
		return m, nil
	}
	f.mu.Unlock()
	// очередь пуста — ждём отмены, как настоящий consumer
	<-ctx.Done()
	return kafka.Message{}, ctx.Err()
}

func (f *fakeKafkaReader) CommitMessages(_ context.Context, msgs ...kafka.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commits = append(f.commits, msgs...)
	return nil
}

func (f *fakeKafkaReader) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeKafkaReader) push(msgs ...kafka.Message) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, msgs...)
}

func (f *fakeKafkaReader) commitsCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.commits)
}

// testNodeExecutor — адаптер функции под rulesgo.NodeExecutor.
type testNodeExecutor func(ctx context.Context, node rulesgo.ChainNode, ec *rulesgo.ExecutionContext) (map[string]interface{}, error)

func (f testNodeExecutor) Execute(ctx context.Context, node rulesgo.ChainNode, ec *rulesgo.ExecutionContext) (map[string]interface{}, error) {
	return f(ctx, node, ec)
}

type kafkaIngestFixture struct {
	recSvc      *record
	modSvc      *module
	rbacService rbacService
	ctx         context.Context
	ns          *types.Namespace
	mod         *types.Module
	user        *sysTypes.User
	reader      *fakeKafkaReader
	ingest      *kafkaIngest
	identity    auth.Identifiable
}

func makeKafkaIngestFixture(t *testing.T, cfg types.ModuleConfigConnector) *kafkaIngestFixture {
	t.Helper()

	var (
		u           = &sysTypes.User{ID: nextID()}
		svcUser     = &sysTypes.User{ID: nextID(), Handle: auth.ServiceUserHandle}
		ns          = &types.Namespace{ID: nextID()}
		rbacService = rbac.NewService(zap.NewNop(), nil)

		authRoleID uint64 = 1
		writerRole           = &sysTypes.Role{Name: "writer", ID: nextID()}
		bypassRole           = &sysTypes.Role{ID: nextID(), Handle: auth.BypassRoleHandle}
	)

	if cfg.Type == "" {
		cfg.Type = "kafka"
	}
	cfg.KafkaEnabled = true
	if cfg.KafkaBrokers == "" {
		cfg.KafkaBrokers = "fake:9092"
	}
	if cfg.KafkaTopic == "" {
		cfg.KafkaTopic = "events"
	}
	if cfg.KafkaGroup == "" {
		cfg.KafkaGroup = "g1"
	}
	cfg.KafkaRunAsUserID = u.ID

	mod := &types.Module{
		ID: nextID(), NamespaceID: ns.ID, Name: "sensors", Handle: "sensors",
		Config: types.ModuleConfig{
			DAL:       types.ModuleConfigDAL{ConnectionID: 1},
			Connector: cfg,
		},
	}

	svc := makeTestRecordService(t, rbacService, u, svcUser, ns, mod,
		&types.ModuleField{ID: nextID(), ModuleID: mod.ID, NamespaceID: ns.ID, Name: "temperature", Kind: "String"},
		&types.ModuleField{ID: nextID(), ModuleID: mod.ID, NamespaceID: ns.ID, Name: "device", Kind: "String"},
	)
	modSvc := makeTestModuleService(t, rbacService, svc.store, svc.dal.(dal.FullService))
	modSvc.schemaAltManager = sysService.DefaultDalSchemaAlteration

	rbacService.UpdateRoles(
		rbac.BypassRole.Make(bypassRole.ID, bypassRole.Handle),
		rbac.AuthenticatedRole.Make(authRoleID, "authenticated"),
		rbac.CommonRole.Make(writerRole.ID, writerRole.Name),
	)
	rbacService.Grant(context.Background(),
		rbac.AllowRule(bypassRole.ID, (&types.Component{}).RbacResource(), "namespaces.search"),
		rbac.AllowRule(bypassRole.ID, types.NamespaceRbacResource(0), "read"),
		rbac.AllowRule(bypassRole.ID, types.ModuleRbacResource(0, 0), "read"),
		rbac.AllowRule(bypassRole.ID, mod.RbacResource(), "read"),
		rbac.AllowRule(authRoleID, mod.RbacResource(), "read"),
		rbac.AllowRule(authRoleID, types.RecordRbacResource(0, 0, 0), "read"),
		rbac.AllowRule(writerRole.ID, mod.RbacResource(), "record.create"),
		rbac.AllowRule(writerRole.ID, mod.RbacResource(), "records.search"),
		rbac.AllowRule(writerRole.ID, types.ModuleRbacResource(0, 0), "records.search"),
		rbac.AllowRule(writerRole.ID, types.RecordRbacResource(0, 0, 0), "read"),
		rbac.AllowRule(writerRole.ID, types.RecordRbacResource(0, 0, 0), "update"),
		rbac.AllowRule(writerRole.ID, types.ModuleFieldRbacResource(0, 0, 0), "record.value.read"),
		rbac.AllowRule(writerRole.ID, types.ModuleFieldRbacResource(0, 0, 0), "record.value.update"),
	)

	identity := auth.Authenticated(u.ID, writerRole.ID, authRoleID)
	ctx := auth.SetIdentityToContext(context.Background(), identity)

	// системные пользователи для ServiceUser-контекста (DLQ-путь) — в проде
	// их загружает system service; пакетные глобалы auth, чистый сброс
	// невозможен, на другие тесты не влияет (только добавляет пользователей)
	auth.SetSystemUsers(
		sysTypes.UserSet{svcUser},
		sysTypes.RoleSet{bypassRole},
	)
	auth.SetSystemRoles(sysTypes.RoleSet{bypassRole})

	// модуль с заполненным Fields (resourceMaker создаёт поля отдельными строками)
	mod, err := modSvc.FindByID(ctx, ns.ID, mod.ID)
	require.NoError(t, err)

	// глобалы, которые использует kafkaIngest
	origRecord, origModule, origStore := DefaultRecord, DefaultModule, DefaultStore
	DefaultRecord = svc
	DefaultModule = modSvc
	DefaultStore = svc.store
	t.Cleanup(func() { DefaultRecord, DefaultModule, DefaultStore = origRecord, origModule, origStore })

	reader := &fakeKafkaReader{}
	origFactory := newKafkaMessageReader
	newKafkaMessageReader = func(_ types.ModuleConfigConnector, _ string) (kafkaMessageReader, error) {
		return reader, nil
	}
	t.Cleanup(func() { newKafkaMessageReader = origFactory })

	origLookup := kafkaRunAsLookup
	kafkaRunAsLookup = func(_ context.Context, _ uint64) (auth.Identifiable, error) {
		return identity, nil
	}
	t.Cleanup(func() { kafkaRunAsLookup = origLookup })

	ingest := &kafkaIngest{
		subs: map[uint64]*kafkaSubscription{},
		workflowExec: func(context.Context, string, map[string]interface{}, bool) (*rulesgo.WorkflowRunResult, error) {
			return nil, fmt.Errorf("workflowExec not stubbed")
		},
	}
	t.Cleanup(func() { ingest.Stop(mod.ID) })

	if testing.Verbose() {
		origLog := DefaultLogger
		DefaultLogger = logger.MakeDebugLogger()
		t.Cleanup(func() { DefaultLogger = origLog })
	}

	return &kafkaIngestFixture{
		recSvc: svc, modSvc: modSvc, rbacService: rbacService,
		ctx: ctx, ns: ns, mod: mod, user: u,
		reader: reader, ingest: ingest, identity: identity,
	}
}

func (f *kafkaIngestFixture) records(t *testing.T) types.RecordSet {
	t.Helper()
	set, _, err := f.recSvc.Find(f.ctx, types.RecordFilter{NamespaceID: f.ns.ID, ModuleID: f.mod.ID})
	require.NoError(t, err)
	return set
}

func TestKafkaIngestValidateConfig(t *testing.T) {
	f := makeKafkaIngestFixture(t, types.ModuleConfigConnector{
		FieldMapping: types.ConnectorFieldMappingSet{{Field: "temperature", Source: "temp"}},
	})

	valid := f.mod.Config.Connector

	cases := []struct {
		name    string
		mutate  func(*types.ModuleConfigConnector)
		wantErr string
	}{
		{"valid direct", func(c *types.ModuleConfigConnector) {}, ""},
		{"no brokers", func(c *types.ModuleConfigConnector) { c.KafkaBrokers = "" }, "брокеров и топик"},
		{"no topic", func(c *types.ModuleConfigConnector) { c.KafkaTopic = "" }, "брокеров и топик"},
		{"no mapping no processing", func(c *types.ModuleConfigConnector) { c.FieldMapping = nil }, "маппинг полей или выберите"},
		{"chain+workflow", func(c *types.ModuleConfigConnector) {
			c.KafkaRuleChainID = "c1"
			c.KafkaWorkflowRef = "w1"
		}, "не обоими"},
		{"negative attempts", func(c *types.ModuleConfigConnector) { c.KafkaMaxAttempts = -1 }, "не меньше 1"},
		{"no run-as", func(c *types.ModuleConfigConnector) { c.KafkaRunAsUserID = 0 }, "run-as"},
		{"chain not found (no engine)", func(c *types.ModuleConfigConnector) {
			c.FieldMapping = nil
			c.KafkaRuleChainID = "missing-chain"
		}, "Цепочка обработки"},
		{"workflow not found", func(c *types.ModuleConfigConnector) {
			c.FieldMapping = nil
			c.KafkaWorkflowRef = "missing-wf"
		}, "Процесс с таким"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid
			tc.mutate(&cfg)
			m := &types.Module{Config: types.ModuleConfig{Connector: cfg}}
			err := validateModuleConnectorConfig(f.ctx, m)
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.wantErr)
			}
		})
	}

	// выключенный прием — валидация пропускается
	off := valid
	off.KafkaEnabled = false
	off.KafkaBrokers = ""
	require.NoError(t, validateModuleConnectorConfig(f.ctx, &types.Module{Config: types.ModuleConfig{Connector: off}}))
}

func TestKafkaIngestDirect(t *testing.T) {
	req := require.New(t)
	f := makeKafkaIngestFixture(t, types.ModuleConfigConnector{
		FieldMapping: types.ConnectorFieldMappingSet{
			{Field: "temperature", Source: "temp"},
			{Field: "device", Source: "device_id"},
		},
	})

	f.ingest.ReconcileModule(f.ctx, f.mod)
	st := f.ingest.Status(f.mod.ID)
	req.True(st.Enabled)
	req.Equal("running", st.State)

	f.reader.push(kafka.Message{Topic: "events", Key: []byte("k1"), Value: []byte(`{"temp":"21.5","device_id":"d-1"}`), Partition: 0, Offset: 42})

	req.Eventually(func() bool { return f.reader.commitsCount() == 1 }, 5*time.Second, 10*time.Millisecond)

	set := f.records(t)
	req.Len(set, 1)
	req.Equal("21.5", set[0].Values.Get("temperature", 0).Value)
	req.Equal("d-1", set[0].Values.Get("device", 0).Value)

	st = f.ingest.Status(f.mod.ID)
	req.Equal(uint64(1), st.Counters.Received)
	req.Equal(uint64(1), st.Counters.Written)
	req.Equal(uint64(0), st.Counters.Failed)

	f.ingest.Stop(f.mod.ID)
	req.Equal("stopped", f.ingest.Status(f.mod.ID).State)
}

func TestKafkaIngestDirectInvalidJSONToDLQ(t *testing.T) {
	req := require.New(t)
	f := makeKafkaIngestFixture(t, types.ModuleConfigConnector{
		FieldMapping:     types.ConnectorFieldMappingSet{{Field: "temperature", Source: "temp"}},
		KafkaMaxAttempts: 2,
	})

	f.ingest.ReconcileModule(f.ctx, f.mod)
	f.reader.push(kafka.Message{Topic: "events", Value: []byte(`{not-json`), Partition: 1, Offset: 7})

	// DLQ-модуль создаётся лениво; читаем под ServiceUser (у writer нет прав на него)
	sysCtx := auth.SetIdentityToContext(context.Background(), auth.ServiceUser())
	var dlqMod *types.Module
	req.Eventually(func() bool {
		m, err := f.modSvc.FindByHandle(sysCtx, f.ns.ID, kafkaDLQModuleHandle)
		if err != nil || m == nil {
			return false
		}
		dlqMod = m
		set, _, err := f.recSvc.Find(sysCtx, types.RecordFilter{NamespaceID: f.ns.ID, ModuleID: m.ID})
		return err == nil && len(set) == 1
	}, 10*time.Second, 20*time.Millisecond)

	set, _, err := f.recSvc.Find(sysCtx, types.RecordFilter{NamespaceID: f.ns.ID, ModuleID: dlqMod.ID})
	req.NoError(err)
	req.Len(set, 1)
	req.Equal("{not-json", set[0].Values.Get("value", 0).Value)
	req.Equal("events", set[0].Values.Get("topic", 0).Value)
	req.Equal("sensors", set[0].Values.Get("source_module", 0).Value)
	req.Contains(set[0].Values.Get("error", 0).Value, "invalid JSON")

	// после DLQ сообщение закоммичено (поток не встаёт)
	req.Eventually(func() bool { return f.reader.commitsCount() == 1 }, 5*time.Second, 10*time.Millisecond)

	st := f.ingest.Status(f.mod.ID)
	req.Equal(uint64(1), st.Counters.Failed)
	req.Equal(uint64(1), st.Counters.DLQ)
	req.Equal(uint64(0), st.Counters.Written)
}

func TestKafkaIngestReconcileStopsDisabled(t *testing.T) {
	req := require.New(t)
	f := makeKafkaIngestFixture(t, types.ModuleConfigConnector{
		FieldMapping: types.ConnectorFieldMappingSet{{Field: "temperature", Source: "temp"}},
	})

	f.ingest.ReconcileModule(f.ctx, f.mod)
	req.Equal("running", f.ingest.Status(f.mod.ID).State)

	disabled := *f.mod
	disabled.Config.Connector.KafkaEnabled = false
	f.ingest.ReconcileModule(f.ctx, &disabled)
	req.Equal("stopped", f.ingest.Status(f.mod.ID).State)
}

func TestKafkaIngestReconcileAllWithEmptyContext(t *testing.T) {
	req := require.New(t)
	f := makeKafkaIngestFixture(t, types.ModuleConfigConnector{
		FieldMapping: types.ConnectorFieldMappingSet{{Field: "temperature", Source: "temp"}},
	})

	// Старт сервера: контекст без identity и namespaceID — ReconcileAll обязан
	// использовать ServiceUser и поднять подписку.
	f.ingest.ReconcileAll(context.Background())
	req.Equal("running", f.ingest.Status(f.mod.ID).State)
}

func TestKafkaIngestChain(t *testing.T) {
	req := require.New(t)

	registry := rulesgo.NewRegistry()
	registry.Register("test.transform", testNodeExecutor(func(_ context.Context, _ rulesgo.ChainNode, ec *rulesgo.ExecutionContext) (map[string]interface{}, error) {
		return map[string]interface{}{"temperature": "99", "device": "chain-1"}, nil
	}))
	registry.Register("test.skip", testNodeExecutor(func(_ context.Context, _ rulesgo.ChainNode, ec *rulesgo.ExecutionContext) (map[string]interface{}, error) {
		return map[string]interface{}{"__skip": true}, nil
	}))

	origEngine := DefaultRuleEngine
	DefaultRuleEngine = rulesgo.NewEngineWithPersistence(registry, nil)
	DefaultRuleEngine.RegisterChain(&rulesgo.Chain{
		ID: "chain-transform", EntryNode: "n1",
		Nodes: []rulesgo.ChainNode{{ID: "n1", Type: "test.transform"}},
	})
	DefaultRuleEngine.RegisterChain(&rulesgo.Chain{
		ID: "chain-skip", EntryNode: "n1",
		Nodes: []rulesgo.ChainNode{{ID: "n1", Type: "test.skip"}},
	})
	t.Cleanup(func() { DefaultRuleEngine = origEngine })

	f := makeKafkaIngestFixture(t, types.ModuleConfigConnector{KafkaRuleChainID: "chain-transform"})

	f.ingest.ReconcileModule(f.ctx, f.mod)
	f.reader.push(kafka.Message{Topic: "events", Value: []byte(`{"temp":"1"}`), Offset: 1})

	req.Eventually(func() bool { return f.reader.commitsCount() == 1 }, 5*time.Second, 10*time.Millisecond)
	set := f.records(t)
	req.Len(set, 1)
	req.Equal("99", set[0].Values.Get("temperature", 0).Value)
	req.Equal("chain-1", set[0].Values.Get("device", 0).Value)

	// __skip: сообщение отклонено без записи, offset закоммичен
	f.mod.Config.Connector.KafkaRuleChainID = "chain-skip"
	f.ingest.ReconcileModule(f.ctx, f.mod)
	f.reader.push(kafka.Message{Topic: "events", Value: []byte(`{"temp":"2"}`), Offset: 2})

	req.Eventually(func() bool { return f.reader.commitsCount() == 2 }, 5*time.Second, 10*time.Millisecond)
	req.Len(f.records(t), 1, "skip не создаёт запись")
	req.Equal(uint64(1), f.ingest.Status(f.mod.ID).Counters.Skipped)
}

func TestKafkaIngestWorkflow(t *testing.T) {
	req := require.New(t)
	f := makeKafkaIngestFixture(t, types.ModuleConfigConnector{KafkaWorkflowRef: "wf-ingest"})

	var gotInput map[string]interface{}
	f.ingest.workflowExec = func(_ context.Context, ref string, input map[string]interface{}, async bool) (*rulesgo.WorkflowRunResult, error) {
		req.Equal("wf-ingest", ref)
		req.False(async)
		gotInput = input
		return &rulesgo.WorkflowRunResult{Results: map[string]interface{}{"temperature": "42", "device": "wf-1"}}, nil
	}

	f.ingest.ReconcileModule(f.ctx, f.mod)
	f.reader.push(kafka.Message{Topic: "events", Key: []byte("k9"), Value: []byte(`{"temp":"3"}`), Offset: 5})

	req.Eventually(func() bool { return f.reader.commitsCount() == 1 }, 5*time.Second, 10*time.Millisecond)
	set := f.records(t)
	req.Len(set, 1)
	req.Equal("42", set[0].Values.Get("temperature", 0).Value)
	req.Equal("wf-1", set[0].Values.Get("device", 0).Value)

	// вход workflow — конверт + служебные переменные
	req.Equal("events", gotInput["topic"])
	req.Equal(`{"temp":"3"}`, gotInput["value"])
	req.Equal("kafka-ingest", gotInput["__source"])
	req.Equal(f.mod.ID, gotInput["__moduleID"])
	req.NotNil(gotInput["json"])
}

func TestKafkaIngestWorkflowSkip(t *testing.T) {
	req := require.New(t)
	f := makeKafkaIngestFixture(t, types.ModuleConfigConnector{KafkaWorkflowRef: "wf-ingest"})

	f.ingest.workflowExec = func(context.Context, string, map[string]interface{}, bool) (*rulesgo.WorkflowRunResult, error) {
		return &rulesgo.WorkflowRunResult{Results: map[string]interface{}{"__skip": true}}, nil
	}

	f.ingest.ReconcileModule(f.ctx, f.mod)
	f.reader.push(kafka.Message{Topic: "events", Value: []byte(`{"temp":"4"}`), Offset: 6})

	req.Eventually(func() bool { return f.reader.commitsCount() == 1 }, 5*time.Second, 10*time.Millisecond)
	req.Empty(f.records(t))
	req.Equal(uint64(1), f.ingest.Status(f.mod.ID).Counters.Skipped)
}

func TestKafkaIngestSyslogEventMapping(t *testing.T) {
	var (
		req         = require.New(t)
		u           = &sysTypes.User{ID: nextID()}
		svcUser     = &sysTypes.User{ID: nextID(), Handle: auth.ServiceUserHandle}
		ns          = &types.Namespace{ID: nextID()}
		rbacService = rbac.NewService(zap.NewNop(), nil)
		writerRole  = &sysTypes.Role{Name: "syslog-writer", ID: nextID()}
		bypassRole  = &sysTypes.Role{ID: nextID(), Handle: auth.BypassRoleHandle}
		authRoleID  = uint64(1)
	)

	fieldNames := []string{
		"timestamp", "hostname", "severity", "severityLabel", "facility",
		"process", "pid", "message", "messageTemplate", "cursor", "raw",
	}
	var fields types.ModuleFieldSet
	mapping := make(types.ConnectorFieldMappingSet, 0, len(fieldNames))
	for _, name := range fieldNames {
		kind := "String"
		switch name {
		case "timestamp":
			kind = "DateTime"
		case "severity", "pid":
			kind = "Number"
		case "message", "raw", "messageTemplate", "cursor":
			kind = "Text"
		}
		fields = append(fields, &types.ModuleField{
			ID: nextID(), NamespaceID: ns.ID, Name: name, Kind: kind,
		})
		mapping = append(mapping, types.ConnectorFieldMapping{Field: name, Source: name})
	}

	mod := &types.Module{
		ID: nextID(), NamespaceID: ns.ID, Name: "Syslog Events", Handle: "syslog_events",
		Config: types.ModuleConfig{
			DAL:       types.ModuleConfigDAL{ConnectionID: 1},
			Records:   types.ModuleConfigRecords{ReadOnly: true},
			Connector: types.ModuleConfigConnector{Type: "kafka", KafkaEnabled: true, FieldMapping: mapping},
		},
	}
	args := []any{rbacService, u, svcUser, ns, mod}
	for _, f := range fields {
		f.ModuleID = mod.ID
		args = append(args, f)
	}

	recSvc := makeTestRecordService(t, args...)
	modSvc := makeTestModuleService(t, rbacService, recSvc.store, recSvc.dal.(dal.FullService))
	modSvc.schemaAltManager = sysService.DefaultDalSchemaAlteration

	rbacService.UpdateRoles(
		rbac.BypassRole.Make(bypassRole.ID, bypassRole.Handle),
		rbac.AuthenticatedRole.Make(authRoleID, "authenticated"),
		rbac.CommonRole.Make(writerRole.ID, writerRole.Name),
	)
	rbacService.Grant(context.Background(),
		rbac.AllowRule(writerRole.ID, mod.RbacResource(), "read"),
		rbac.AllowRule(writerRole.ID, mod.RbacResource(), "record.create"),
		rbac.AllowRule(writerRole.ID, mod.RbacResource(), "records.search"),
		rbac.AllowRule(writerRole.ID, types.RecordRbacResource(0, 0, 0), "read"),
		rbac.AllowRule(writerRole.ID, types.RecordRbacResource(0, 0, 0), "update"),
		rbac.AllowRule(writerRole.ID, types.ModuleFieldRbacResource(0, 0, 0), "record.value.read"),
		rbac.AllowRule(writerRole.ID, types.ModuleFieldRbacResource(0, 0, 0), "record.value.update"),
	)

	identity := auth.Authenticated(u.ID, writerRole.ID, authRoleID)
	ctx := auth.SetIdentityToContext(context.Background(), identity)
	loaded, err := modSvc.FindByID(ctx, ns.ID, mod.ID)
	req.NoError(err)

	origRecord, origModule := DefaultRecord, DefaultModule
	DefaultRecord, DefaultModule = recSvc, modSvc
	t.Cleanup(func() { DefaultRecord, DefaultModule = origRecord, origModule })

	payload := `{"timestamp":"2026-12-15T12:54:56.789Z","hostname":"maxim-pc","severity":3,"severityLabel":"err","facility":"authpriv","process":"sshd","pid":4210,"message":"Ошибка входа 42","messageTemplate":"Ошибка входа <NUM>","cursor":"s=abc;i=42","raw":"{}"}`
	msg := kafka.Message{Topic: "syslog.events", Key: []byte("maxim-pc"), Value: []byte(payload)}
	ing := &kafkaIngest{}
	sub := &kafkaSubscription{moduleID: loaded.ID, identity: identity}

	skip, err := ing.processDirect(ctx, sub, loaded, msg)
	req.NoError(err)
	req.False(skip)

	set, _, err := recSvc.Find(ctx, types.RecordFilter{NamespaceID: ns.ID, ModuleID: loaded.ID})
	req.NoError(err)
	req.Len(set, 1)
	rec := set[0]
	req.Equal("maxim-pc", rec.Values.Get("hostname", 0).Value)
	req.Equal("3", rec.Values.Get("severity", 0).Value)
	req.Equal("err", rec.Values.Get("severityLabel", 0).Value)
	req.Equal("authpriv", rec.Values.Get("facility", 0).Value)
	req.Equal("Ошибка входа 42", rec.Values.Get("message", 0).Value)
	req.Equal("Ошибка входа <NUM>", rec.Values.Get("messageTemplate", 0).Value)
	req.NotEmpty(rec.Values.Get("timestamp", 0).Value)

	// readOnly=true блокирует Update, но не Create
	rec.Values.Set(&types.RecordValue{Name: "message", Value: "changed"})
	_, _, err = recSvc.Update(ctx, rec)
	req.Error(err)
}
