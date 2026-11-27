package agent

import (
	"github.com/google/uuid"
	"github.com/madnikulin50/lowcode/agents/sdk"
)

// Envelope мапит доменную джобу на wire-контракт lowcode.agent.v1.
func Envelope(st *JobStatus, kind sdk.EventKind) *sdk.Envelope {
	status, progress, message, errmsg := st.snapshot()
	st.mu.RLock()
	defer st.mu.RUnlock()
	id := st.ID
	if id == "" {
		id = uuid.New().String()
	}
	return &sdk.Envelope{
		Schema:      sdk.SchemaV1,
		Service:     "backup-verify",
		Operation:   string(st.Kind),
		ID:          id,
		JobID:       id,
		Kind:        kind,
		Status:      status,
		Progress:    progress,
		Message:     message,
		Error:       errmsg,
		NamespaceID: st.NamespaceID,
		RecordID:    st.RecordID,
		StartedAt:   st.StartedAt,
		FinishedAt:  st.FinishedAt,
		Result:      st.Result,
		Items:       st.Items,
	}
}
