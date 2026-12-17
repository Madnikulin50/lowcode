package service

// Hand-written actionlog actions for the LLM pool service (see vault_actions.go).

import (
	"context"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/actionlog"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/system/types"
)

type llmPoolActionProps struct {
	server        *types.LlmServer
	model         *types.LlmModel
	secretChanged bool
}

type llmPoolAction struct {
	resource string
	action   string
	log      string
	severity actionlog.Severity
	props    *llmPoolActionProps
}

func (p *llmPoolActionProps) setServer(s *types.LlmServer) *llmPoolActionProps {
	p.server = s
	return p
}

func (p *llmPoolActionProps) setModel(m *types.LlmModel) *llmPoolActionProps {
	p.model = m
	return p
}

func (p *llmPoolActionProps) setSecretChanged(v bool) *llmPoolActionProps {
	p.secretChanged = v
	return p
}

func (p llmPoolActionProps) Serialize() actionlog.Meta {
	m := make(actionlog.Meta)
	if p.server != nil {
		m.Set("server.ID", p.server.ID, true)
		m.Set("server.handle", p.server.Handle, true)
		m.Set("server.backend", p.server.Backend, true)
		m.Set("server.url", p.server.URL, true)
		m.Set("server.enabled", p.server.Enabled, true)
		m.Set("secretChanged", p.secretChanged, true)
	}
	if p.model != nil {
		m.Set("model.ID", p.model.ID, true)
		m.Set("model.serverID", p.model.ServerID, true)
		m.Set("model.name", p.model.Name, true)
		m.Set("model.enabled", p.model.Enabled, true)
	}
	return m
}

func (a *llmPoolAction) ToAction() *actionlog.Action {
	return &actionlog.Action{
		Resource:    a.resource,
		Action:      a.action,
		Severity:    a.severity,
		Description: a.log,
		Meta:        a.props.Serialize(),
	}
}

func LlmPoolActionCreate(props ...*llmPoolActionProps) *llmPoolAction {
	return &llmPoolAction{resource: "system:llm-server", action: "create", log: "created LLM server", severity: actionlog.Info, props: firstLlmProps(props)}
}

func LlmPoolActionUpdate(props ...*llmPoolActionProps) *llmPoolAction {
	return &llmPoolAction{resource: "system:llm-server", action: "update", log: "updated LLM server", severity: actionlog.Info, props: firstLlmProps(props)}
}

func LlmPoolActionDelete(props ...*llmPoolActionProps) *llmPoolAction {
	return &llmPoolAction{resource: "system:llm-server", action: "delete", log: "deleted LLM server", severity: actionlog.Warning, props: firstLlmProps(props)}
}

func LlmPoolActionTest(props ...*llmPoolActionProps) *llmPoolAction {
	return &llmPoolAction{resource: "system:llm-server", action: "test", log: "tested LLM server connection", severity: actionlog.Info, props: firstLlmProps(props)}
}

func LlmPoolActionModelUpdate(props ...*llmPoolActionProps) *llmPoolAction {
	return &llmPoolAction{resource: "system:llm-model", action: "update", log: "updated LLM model settings", severity: actionlog.Info, props: firstLlmProps(props)}
}

func firstLlmProps(props []*llmPoolActionProps) *llmPoolActionProps {
	if len(props) > 0 && props[0] != nil {
		return props[0]
	}
	return &llmPoolActionProps{}
}

func (svc llmPool) recordAction(ctx context.Context, props *llmPoolActionProps, actionFn func(...*llmPoolActionProps) *llmPoolAction, err error) error {
	if svc.actionlog == nil || actionFn == nil {
		return err
	}
	if err == nil {
		svc.actionlog.Record(ctx, actionFn(props).ToAction())
		return nil
	}
	a := actionFn(props).ToAction()
	a.Timestamp = time.Now()
	a.Error = err.Error()
	if c, ok := err.(*errors.Error); ok {
		a.Severity = actionlog.Severity(c.Meta().AsInt("severity"))
	}
	svc.actionlog.Record(ctx, a)
	return err
}
