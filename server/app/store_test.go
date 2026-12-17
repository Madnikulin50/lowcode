package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/store"
	"go.uber.org/zap"
)

func TestClickHouseStoreDriverRegistered(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := store.Connect(ctx, zap.NewNop(), "clickhouse://default@127.0.0.1:1/syslog?dial_timeout=50ms", false)
	if err == nil {
		t.Fatal("expected connection error against closed port, got nil")
	}
	if strings.Contains(err.Error(), "unknown store type") {
		t.Fatalf("clickhouse store driver is not registered: %v", err)
	}
}
