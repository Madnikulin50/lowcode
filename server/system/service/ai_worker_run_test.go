package service

import (
	"context"
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/aiworker"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	"go.uber.org/zap"
)

// 7.9: запись журнала сохраняет handle и название работника на момент
// запуска: удаление и переименование работника не меняют историю.
func TestAiWorkerRunJournalStampsSubject(t *testing.T) {
	ctx := context.Background()

	s, err := sqlite.ConnectInMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Upgrade(ctx, zap.NewNop(), s); err != nil {
		t.Fatal(err)
	}

	svc := AiWorkerRun{store: s}
	rec := &aiworker.Record{
		UserID:      7,
		NamespaceID: 42,
		SubjectID:   5,
		Handle:      "estimator",
		Name:        "Сметчик",
		Request:     "вопрос",
		Status:      aiworker.StatusDone,
	}
	if err := svc.BeginRun(ctx, rec); err != nil {
		t.Fatal(err)
	}
	if err := svc.FinishRun(ctx, rec); err != nil {
		t.Fatal(err)
	}

	got, err := svc.Find(ctx, rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SubjectHandle != "estimator" || got.SubjectName != "Сметчик" || got.SubjectID != 5 {
		t.Fatalf("subject not stamped: %+v", got)
	}
}
