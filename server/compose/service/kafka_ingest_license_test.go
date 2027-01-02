package service

// Тест лицензионной паузы Kafka ingest (FR-021, quickstart §1.2 «Kafka
// pause»): пауза до FetchMessage без commit/attempts/DLQ; пауза в окне после
// FetchMessage держит сообщение и повторяет обработку без нового чтения.

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/require"
)

func TestKafkaIngestLicensePauseBeforeFetch(t *testing.T) {
	f := setupNSLicFixture(t, "enforce")
	req := require.New(t)

	// Пространство без слота → пауза.
	exp := time.Now().UTC().Add(time.Hour)
	f.rt.Replace(&license.Snapshot{
		Mode: "enforce", HasToken: true,
		IssuedAt: time.Now().UTC(), NotBefore: time.Now().UTC(), ExpiresAt: &exp, GraceHours: 72,
		Slots: map[uint64]license.SlotInfo{}, Agents: map[string][]string{},
	})

	reader := &fakeKafkaReader{messages: []kafka.Message{
		{Value: []byte(`{"Name":"x"}`)},
	}}
	sub := &kafkaSubscription{moduleID: 1, reader: reader, status: &kafkaIngestStatus{Enabled: true}}

	m := kafkaLicenseTestModule(t, f.st, 777, 999999)

	svc := &kafkaIngest{
		subs: map[uint64]*kafkaSubscription{},
	}

	oldInterval := kafkaLicensePauseInterval
	kafkaLicensePauseInterval = 10 * time.Millisecond
	t.Cleanup(func() { kafkaLicensePauseInterval = oldInterval })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		svc.loop(ctx, sub, m)
		close(done)
	}()

	// Даём циклу поработать в паузе: сообщение не извлечено, статус paused_license.
	time.Sleep(100 * time.Millisecond)
	svc.mu.Lock()
	state := sub.status.State
	reason := sub.status.LicenseReasonCode
	svc.mu.Unlock()
	req.Equal("paused_license", state)
	req.NotEmpty(reason)

	cancel()
	<-done
	req.Len(reader.messages, 1, "FetchMessage не вызывается в паузе — сообщение не извлечено")
	req.Len(reader.commits, 0, "коммитов нет")
}

func TestKafkaIngestLicensePauseTypedError(t *testing.T) {
	f := setupNSLicFixture(t, "enforce")
	req := require.New(t)

	// Пространство без слота: process обязан вернуть типизированную
	// ErrLicenseNamespacePaused (для ветки паузы в processWithRetries).
	exp := time.Now().UTC().Add(time.Hour)
	f.rt.Replace(&license.Snapshot{
		Mode: "enforce", HasToken: true,
		IssuedAt: time.Now().UTC(), NotBefore: time.Now().UTC(), ExpiresAt: &exp, GraceHours: 72,
		Slots:  map[uint64]license.SlotInfo{},
		Agents: map[string][]string{},
	})

	m := kafkaLicenseTestModule(t, f.st, 778, 999998)
	sub := &kafkaSubscription{moduleID: 778, reader: &fakeKafkaReader{}, status: &kafkaIngestStatus{Enabled: true}}

	svc := &kafkaIngest{subs: map[uint64]*kafkaSubscription{}}

	_, err := svc.process(context.Background(), sub, m, kafka.Message{Value: []byte(`{"Name":"x"}`)})
	req.Error(err)
	req.ErrorIs(err, ErrLicenseNamespacePaused)
	req.Equal(license.CodeNamespaceNotLicensed, license.CodeOf(err))

	// processWithRetries: typed-ошибка — пауза вне счётчика попыток без DLQ и
	// коммита. Лицензия не восстанавливается → отменяем контекст; цикл выходит.
	reader := &fakeKafkaReader{}
	sub.reader = reader

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		svc.processWithRetries(ctx, sub, m, kafka.Message{Offset: 3, Value: []byte(`{"Name":"y"}`)})
		close(done)
	}()

	// Даём войти в паузу, фиксируем состояние и отменяем.
	deadline := time.Now().Add(2 * time.Second)
	for sub.status.State != "paused_license" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	req.Equal("paused_license", sub.status.State)
	cancel()
	<-done

	req.Equal(uint64(0), sub.status.Counters.Failed, "пауза не тратит попытки")
	req.Equal(uint64(0), sub.status.Counters.DLQ, "пауза не пишет в DLQ")
	req.Empty(reader.commits, "сообщение не коммитится")
}

func kafkaLicenseTestModule(t *testing.T, st store.Storer, moduleID, namespaceID uint64) *types.Module {
	t.Helper()
	req := require.New(t)

	ctx := context.Background()
	ns := &types.Namespace{ID: namespaceID, Name: "kafka", Slug: fmtSf("kafka%d", namespaceID), Enabled: true}
	_ = store.CreateComposeNamespace(ctx, st, ns)

	m := &types.Module{ID: moduleID, NamespaceID: namespaceID, Handle: "events", Name: "events"}
	m.Config.Type = "default"
	m.Config.Connector.KafkaEnabled = true
	m.Config.Connector.KafkaMaxAttempts = 1
	m.Config.Connector.KafkaRunAsUserID = 42
	req.NoError(store.CreateComposeModule(ctx, st, m))

	return m
}

func mustJSONKV(t *testing.T, k, v string) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]string{k: v})
	require.NoError(t, err)
	return b
}

func fmtSf(format string, a ...interface{}) string {
	return fmt.Sprintf(format, a...)
}
