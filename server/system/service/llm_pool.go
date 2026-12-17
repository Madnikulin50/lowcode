package service

// Реестр LLM-серверов (пул Ollama и OpenAI-совместимых бэкендов).
//
// Персистентность и RBAC живут здесь; живой снапшот маршрутизации,
// балансировка и health-цикл живут в pkg/llmpool. После каждой мутации
// реестра снапшот пересобирается и атомарно публикуется в llmpool.Pool.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/actionlog"
	intAuth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/llmpool"
	"github.com/madnikulin50/lowcode/server/pkg/secrets"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/system/types"
	"go.uber.org/zap"
)

const (
	llmServerHandleMaxLen = 64
	llmServerNameMaxLen   = 255
	llmServerURLMaxLen    = 512
	llmModelNameMaxLen    = 255
)

var llmHandleRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

var ErrLlmSecretKeyMissing = errors.InvalidData("secret key is not configured (SECRET_FIELD_KEY / SECRET_FIELD_KEYS)")

type (
	llmPoolAccessController interface {
		CanSearchLlmServers(context.Context) bool
		CanReadLlmServer(context.Context, *types.LlmServer) bool
		CanCreateLlmServer(context.Context) bool
		CanUpdateLlmServer(context.Context, *types.LlmServer) bool
		CanDeleteLlmServer(context.Context, *types.LlmServer) bool
		CanTestLlmServer(context.Context, *types.LlmServer) bool
		CanReadLlmModel(context.Context, *types.LlmModel) bool
		CanUpdateLlmModel(context.Context, *types.LlmModel) bool
	}

	llmPool struct {
		store     store.Storer
		ac        llmPoolAccessController
		actionlog actionlog.Recorder
		pool      *llmpool.Pool

		mu sync.Mutex
	}

	// LlmServerInput carries API write fields, including the plaintext secret
	// which is never stored on types.LlmServer directly.
	LlmServerInput struct {
		Handle         string `json:"handle"`
		Name           string `json:"name"`
		Backend        string `json:"backend"`
		URL            string `json:"url"`
		Secret         string `json:"secret"`
		ClearSecret    bool   `json:"clearSecret"`
		Priority       *int   `json:"priority"`
		Enabled        *bool  `json:"enabled"`
		MaxInFlight    *int   `json:"maxInFlight"`
		MaxPromptBytes *int   `json:"maxPromptBytes"`
		NumCtx         *int   `json:"numCtx"`
	}

	LlmModelInput struct {
		Enabled       *bool   `json:"enabled"`
		Structured    *bool   `json:"structured"`
		Tools         *bool   `json:"tools"`
		Vision        *bool   `json:"vision"`
		ContextWindow *int    `json:"contextWindow"`
		FallbackModel *string `json:"fallbackModel"`
	}

	LlmProbeResult struct {
		OK          bool     `json:"ok"`
		LatencyMs   int64    `json:"latencyMs"`
		ModelsFound int      `json:"modelsFound"`
		ModelsAdded []string `json:"modelsAdded"`
		Error       string   `json:"error"`
	}
)

var DefaultLlmPool = &llmPool{
	pool: llmpool.Default,
}

func LlmPool() *llmPool {
	return &llmPool{
		store:     DefaultStore,
		ac:        DefaultAccessControl,
		actionlog: DefaultActionlog,
		pool:      llmpool.Default,
	}
}

// Pool exposes the underlying runtime pool (for health monitor wiring).
func (svc *llmPool) Pool() *llmpool.Pool {
	if svc.pool == nil {
		svc.pool = llmpool.Default
	}
	return svc.pool
}

func maskLlmServer(s *types.LlmServer) {
	if s == nil {
		return
	}
	if s.Secret != "" {
		s.Secret = secrets.Mask
	}
	for _, m := range s.Models {
		_ = m
	}
}

func cloneLlmServer(s *types.LlmServer) *types.LlmServer {
	if s == nil {
		return nil
	}
	cp := *s
	if s.Models != nil {
		cp.Models = make([]*types.LlmModel, len(s.Models))
		for i, m := range s.Models {
			mc := *m
			cp.Models[i] = &mc
		}
	}
	return &cp
}

func (svc *llmPool) List(ctx context.Context, f types.LlmServerFilter) (types.LlmServerSet, error) {
	if !svc.ac.CanSearchLlmServers(ctx) {
		return nil, errors.Unauthorized("not allowed to read LLM servers")
	}
	f.Deleted = filterStateLive(f.Deleted)
	f.Limit = 0
	set, _, err := store.SearchLlmServers(ctx, svc.store, f)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(set, func(i, j int) bool {
		if set[i].Priority != set[j].Priority {
			return set[i].Priority < set[j].Priority
		}
		return set[i].ID < set[j].ID
	})
	accessible := make(types.LlmServerSet, 0, len(set))
	for _, s := range set {
		if !svc.ac.CanReadLlmServer(ctx, s) {
			continue
		}
		if err := svc.attachModels(ctx, s); err != nil {
			return nil, err
		}
		maskLlmServer(s)
		accessible = append(accessible, s)
	}
	return accessible, nil
}

func (svc *llmPool) FindByID(ctx context.Context, id uint64) (*types.LlmServer, error) {
	s, err := store.LookupLlmServerByID(ctx, svc.store, id)
	if err != nil {
		return nil, err
	}
	if !svc.ac.CanReadLlmServer(ctx, s) {
		return nil, errors.Unauthorized("not allowed to read LLM server")
	}
	if err := svc.attachModels(ctx, s); err != nil {
		return nil, err
	}
	maskLlmServer(s)
	return s, nil
}

func (svc *llmPool) attachModels(ctx context.Context, s *types.LlmServer) error {
	models, _, err := store.SearchLlmModels(ctx, svc.store, types.LlmModelFilter{ServerID: s.ID, Deleted: filter.StateExcluded})
	if err != nil {
		return err
	}
	sort.SliceStable(models, func(i, j int) bool { return models[i].Name < models[j].Name })
	s.Models = models
	return nil
}

func NormalizeLlmServerURL(raw, backend string) (string, error) {
	kind := llmpool.BackendKind(backend)
	if kind != llmpool.BackendOpenAI {
		kind = llmpool.BackendOllama
	}
	u := llmpool.NormalizeBaseURL(raw, kind)
	if u == "" {
		return "", errors.InvalidData("url is required")
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.InvalidData("url must be a valid http:// or https:// address")
	}
	if parsed.Port() == "" {
		if kind == llmpool.BackendOllama && parsed.Scheme == "http" {
			// keep explicit default Ollama port for uniqueness checks
			if parsed.Hostname() != "" && !strings.Contains(parsed.Host, ":") {
				parsed.Host = parsed.Hostname() + ":11434"
			}
		}
	}
	u = strings.TrimRight(parsed.String(), "/")
	if len(u) > llmServerURLMaxLen {
		return "", errors.InvalidData("url is too long")
	}
	return u, nil
}

func validateLlmServer(s *types.LlmServer) error {
	s.Handle = strings.ToLower(strings.TrimSpace(s.Handle))
	if s.Handle == "" || len(s.Handle) > llmServerHandleMaxLen || !llmHandleRe.MatchString(s.Handle) {
		return errors.InvalidData("handle must match [a-z0-9][a-z0-9_-]* (max 64 chars)")
	}
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" || len(s.Name) > llmServerNameMaxLen {
		return errors.InvalidData("name is required (max 255 chars)")
	}
	if s.Backend == "" {
		s.Backend = types.LlmBackendOllama
	}
	if s.Backend != types.LlmBackendOllama && s.Backend != types.LlmBackendOpenAI {
		return errors.InvalidData("backend must be 'ollama' or 'openai'")
	}
	if s.Priority < 0 || s.MaxInFlight < 0 || s.MaxPromptBytes < 0 || s.NumCtx < 0 {
		return errors.InvalidData("priority, maxInFlight, maxPromptBytes and numCtx must be >= 0")
	}
	return nil
}

func (svc *llmPool) Create(ctx context.Context, in *LlmServerInput) (*types.LlmServer, error) {
	var (
		props = &llmPoolActionProps{}
		out   *types.LlmServer
		err   error
	)
	defer func() { _ = svc.recordAction(ctx, props.setServer(out), LlmPoolActionCreate, err) }()

	if !svc.ac.CanCreateLlmServer(ctx) {
		return nil, errors.Unauthorized("not allowed to create LLM servers")
	}
	if in == nil {
		return nil, errors.InvalidData("payload is required")
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	priority := types.DefaultLlmServerPriority
	if in.Priority != nil {
		priority = *in.Priority
	}

	s := &types.LlmServer{
		ID:             nextID(),
		Handle:         in.Handle,
		Name:           in.Name,
		Backend:        strings.TrimSpace(in.Backend),
		Priority:       priority,
		Enabled:        enabled,
		MaxInFlight:    intVal(in.MaxInFlight),
		MaxPromptBytes: intVal(in.MaxPromptBytes),
		NumCtx:         intVal(in.NumCtx),
		CreatedAt:      *now(),
		CreatedBy:      intAuth.GetIdentityFromContext(ctx).Identity(),
	}
	if s.URL, err = NormalizeLlmServerURL(in.URL, s.Backend); err != nil {
		return nil, err
	}
	if err = validateLlmServer(s); err != nil {
		return nil, err
	}
	if secret := strings.TrimSpace(in.Secret); secret != "" && secret != secrets.Mask {
		if s.Secret, err = secrets.EncryptLlmServer(s.ID, secret); err != nil {
			return nil, ErrLlmSecretKeyMissing
		}
		props.setSecretChanged(true)
	}

	if err = store.CreateLlmServer(ctx, svc.store, s); err != nil {
		return nil, err
	}
	_ = svc.PublishSnapshot(ctx)

	out = cloneLlmServer(s)
	maskLlmServer(out)
	return out, nil
}

func (svc *llmPool) Update(ctx context.Context, id uint64, in *LlmServerInput) (*types.LlmServer, error) {
	var (
		props = &llmPoolActionProps{}
		out   *types.LlmServer
		err   error
	)
	defer func() { _ = svc.recordAction(ctx, props.setServer(out), LlmPoolActionUpdate, err) }()

	existing, err := store.LookupLlmServerByID(ctx, svc.store, id)
	if err != nil {
		return nil, err
	}
	if !svc.ac.CanUpdateLlmServer(ctx, existing) {
		return nil, errors.Unauthorized("not allowed to update LLM server")
	}
	if in == nil {
		return nil, errors.InvalidData("payload is required")
	}

	upd := *existing
	upd.Handle = in.Handle
	upd.Name = in.Name
	if in.Backend != "" {
		upd.Backend = strings.TrimSpace(in.Backend)
	}
	if upd.URL, err = NormalizeLlmServerURL(in.URL, upd.Backend); err != nil {
		return nil, err
	}
	if in.Priority != nil {
		upd.Priority = *in.Priority
	}
	if in.Enabled != nil {
		upd.Enabled = *in.Enabled
	}
	if in.MaxInFlight != nil {
		upd.MaxInFlight = *in.MaxInFlight
	}
	if in.MaxPromptBytes != nil {
		upd.MaxPromptBytes = *in.MaxPromptBytes
	}
	if in.NumCtx != nil {
		upd.NumCtx = *in.NumCtx
	}
	if err = validateLlmServer(&upd); err != nil {
		return nil, err
	}

	upd.UpdatedAt = now()
	upd.UpdatedBy = intAuth.GetIdentityFromContext(ctx).Identity()

	secret := strings.TrimSpace(in.Secret)
	switch {
	case in.ClearSecret:
		upd.Secret = ""
		props.setSecretChanged(true)
	case secret != "" && secret != secrets.Mask:
		if upd.Secret, err = secrets.EncryptLlmServer(upd.ID, secret); err != nil {
			return nil, ErrLlmSecretKeyMissing
		}
		props.setSecretChanged(true)
	}

	if err = store.UpdateLlmServer(ctx, svc.store, &upd); err != nil {
		return nil, err
	}
	_ = svc.PublishSnapshot(ctx)

	if err = svc.attachModels(ctx, &upd); err != nil {
		return nil, err
	}
	out = cloneLlmServer(&upd)
	maskLlmServer(out)
	return out, nil
}

func (svc *llmPool) Delete(ctx context.Context, id uint64) (err error) {
	var (
		props = &llmPoolActionProps{}
		srv   *types.LlmServer
	)
	defer func() { _ = svc.recordAction(ctx, props.setServer(srv), LlmPoolActionDelete, err) }()

	srv, err = store.LookupLlmServerByID(ctx, svc.store, id)
	if err != nil {
		return err
	}
	if !svc.ac.CanDeleteLlmServer(ctx, srv) {
		return errors.Unauthorized("not allowed to delete LLM server")
	}

	ts := now()
	srv.DeletedAt = ts
	srv.UpdatedAt = ts
	if err = store.UpdateLlmServer(ctx, svc.store, srv); err != nil {
		return err
	}
	_ = store.DeleteLLMModelsByServerID(ctx, svc.store, id)
	return svc.PublishSnapshot(ctx)
}

// TestServer probes a saved server and persists discovered models + health.
func (svc *llmPool) TestServer(ctx context.Context, id uint64) (res *LlmProbeResult, err error) {
	var (
		props = &llmPoolActionProps{}
		srv   *types.LlmServer
	)
	defer func() { _ = svc.recordAction(ctx, props.setServer(srv), LlmPoolActionTest, err) }()

	srv, err = store.LookupLlmServerByID(ctx, svc.store, id)
	if err != nil {
		return nil, err
	}
	if !svc.ac.CanTestLlmServer(ctx, srv) {
		return nil, errors.Unauthorized("not allowed to test LLM server")
	}
	if err = svc.attachModels(ctx, srv); err != nil {
		return nil, err
	}
	props.setServer(srv)
	res = svc.probeAndStore(ctx, srv)
	return res, nil
}

// TestDraft probes an unsaved server configuration (for the create modal).
func (svc *llmPool) TestDraft(ctx context.Context, in *LlmServerInput) (*LlmProbeResult, error) {
	if !svc.ac.CanCreateLlmServer(ctx) && !svc.ac.CanTestLlmServer(ctx, &types.LlmServer{}) {
		return nil, errors.Unauthorized("not allowed to test LLM server")
	}
	if in == nil {
		return nil, errors.InvalidData("payload is required")
	}
	backend := in.Backend
	if backend == "" {
		backend = types.LlmBackendOllama
	}
	u, err := NormalizeLlmServerURL(in.URL, backend)
	if err != nil {
		return nil, err
	}
	secret := strings.TrimSpace(in.Secret)
	if secret == secrets.Mask {
		secret = ""
	}
	snap := llmpool.ServerSnapshot{Backend: llmpool.BackendKind(backend), URL: u, Secret: secret}
	started := time.Now()
	models, perr := llmpool.ProbeServer(ctx, snap, nil)
	out := &LlmProbeResult{LatencyMs: time.Since(started).Milliseconds()}
	if perr != nil {
		out.Error = perr.Error()
		return out, nil
	}
	out.OK = true
	out.ModelsFound = len(models)
	for _, m := range models {
		out.ModelsAdded = append(out.ModelsAdded, m.Name)
	}
	return out, nil
}

func (svc *llmPool) probeAndStore(ctx context.Context, srv *types.LlmServer) *LlmProbeResult {
	known := make(map[string]llmpool.Capabilities, len(srv.Models))
	existing := make(map[string]*types.LlmModel, len(srv.Models))
	for _, m := range srv.Models {
		known[m.Name] = llmpool.Capabilities{
			Structured:    m.Structured,
			Tools:         m.Tools,
			Vision:        m.Vision,
			Embedding:     m.Embedding,
			ContextWindow: m.ContextWindow,
		}
		existing[m.Name] = m
	}

	snap := llmpool.ServerSnapshot{
		ID:      srv.ID,
		Backend: llmpool.BackendKind(srv.Backend),
		URL:     srv.URL,
	}
	if srv.Secret != "" {
		if dec, err := secrets.DecryptLlmServer(srv.ID, srv.Secret); err == nil {
			snap.Secret = dec
		}
	}

	started := time.Now()
	probed, perr := llmpool.ProbeServer(ctx, snap, known)
	ts := now()
	res := &LlmProbeResult{LatencyMs: time.Since(started).Milliseconds(), ModelsAdded: []string{}}

	srv.LastCheckedAt = ts
	if perr != nil {
		srv.LastError = perr.Error()
		res.Error = perr.Error()
		_ = store.UpdateLlmServer(ctx, svc.store, srv)
		svc.Pool().SetHealth(srv.ID, llmpool.HealthUnhealthy)
		_ = svc.PublishSnapshot(ctx)
		return res
	}

	res.OK = true
	srv.LastError = ""
	if probed == nil {
		res.ModelsFound = len(existing)
		_ = store.UpdateLlmServer(ctx, svc.store, srv)
		_ = svc.PublishSnapshot(ctx)
		return res
	}
	res.ModelsFound = len(probed)
	for _, pm := range probed {
		if _, ok := existing[pm.Name]; !ok {
			res.ModelsAdded = append(res.ModelsAdded, pm.Name)
		}
	}
	_ = store.UpdateLlmServer(ctx, svc.store, srv)
	_ = svc.applyProbedModels(ctx, srv.ID, existing, probed)
	_ = svc.PublishSnapshot(ctx)
	return res
}

func (svc *llmPool) applyProbedModels(ctx context.Context, serverID uint64, existing map[string]*types.LlmModel, probed []llmpool.ProbedModel) error {
	ts := now()
	for _, pm := range probed {
		if ex, ok := existing[pm.Name]; ok {
			ex.LastSeenAt = ts
			if !ex.ManualCaps {
				ex.Structured = pm.Capabilities.Structured
				ex.Tools = pm.Capabilities.Tools
				ex.Vision = pm.Capabilities.Vision
				ex.Embedding = pm.Capabilities.Embedding
				if pm.Capabilities.ContextWindow > 0 {
					ex.ContextWindow = pm.Capabilities.ContextWindow
				}
			}
			ex.Discovered = true
			ex.UpdatedAt = ts
			if err := store.UpdateLlmModel(ctx, svc.store, ex); err != nil {
				return err
			}
			continue
		}
		m := &types.LlmModel{
			ID:            nextID(),
			ServerID:      serverID,
			Name:          pm.Name,
			Enabled:       true,
			Structured:    pm.Capabilities.Structured,
			Tools:         pm.Capabilities.Tools,
			Vision:        pm.Capabilities.Vision,
			Embedding:     pm.Capabilities.Embedding,
			ContextWindow: pm.Capabilities.ContextWindow,
			Discovered:    true,
			LastSeenAt:    ts,
			CreatedAt:     *ts,
		}
		if err := store.CreateLlmModel(ctx, svc.store, m); err != nil {
			return err
		}
	}
	return nil
}

// HealthHook implements llmpool.HealthHook for the background monitor.
func (svc *llmPool) HealthHook(ctx context.Context, serverID uint64, health llmpool.HealthState, lastErr string, probed []llmpool.ProbedModel) error {
	srv, err := store.LookupLlmServerByID(ctx, svc.store, serverID)
	if err != nil {
		return err
	}
	if err := svc.attachModels(ctx, srv); err != nil {
		return err
	}
	existing := make(map[string]*types.LlmModel, len(srv.Models))
	for _, m := range srv.Models {
		existing[m.Name] = m
	}
	srv.LastCheckedAt = now()
	srv.LastError = lastErr
	if err := store.UpdateLlmServer(ctx, svc.store, srv); err != nil {
		return err
	}
	if health == llmpool.HealthHealthy && probed != nil {
		if err := svc.applyProbedModels(ctx, serverID, existing, probed); err != nil {
			return err
		}
	}
	return svc.PublishSnapshot(ctx)
}

// AddModel registers a model on a server manually (used when auto-discovery
// is unavailable or a model alias differs from the remote tag).
func (svc *llmPool) AddModel(ctx context.Context, serverID uint64, name string) (*types.LlmModel, error) {
	srv, err := store.LookupLlmServerByID(ctx, svc.store, serverID)
	if err != nil {
		return nil, err
	}
	if !svc.ac.CanUpdateLlmServer(ctx, srv) {
		return nil, errors.Unauthorized("not allowed to update LLM server")
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > llmModelNameMaxLen {
		return nil, errors.InvalidData("model name is required (max 255 chars)")
	}
	if err := svc.attachModels(ctx, srv); err != nil {
		return nil, err
	}
	for _, m := range srv.Models {
		if strings.EqualFold(m.Name, name) {
			return m, nil
		}
	}
	m := &types.LlmModel{
		ID:         nextID(),
		ServerID:   serverID,
		Name:       name,
		Enabled:    true,
		Structured: true,
		Tools:      srv.Backend == types.LlmBackendOpenAI,
		Discovered: false,
		ManualCaps: true,
		CreatedAt:  *now(),
	}
	if err := store.CreateLlmModel(ctx, svc.store, m); err != nil {
		return nil, err
	}
	_ = svc.PublishSnapshot(ctx)
	return m, nil
}

func (svc *llmPool) ListModels(ctx context.Context) (types.LlmModelSet, error) {
	if !svc.ac.CanReadLlmModel(ctx, &types.LlmModel{}) {
		return nil, errors.Unauthorized("not allowed to read LLM models")
	}
	set, _, err := store.SearchLlmModels(ctx, svc.store, types.LlmModelFilter{
		Deleted: filter.StateExcluded,
		Paging:  filter.Paging{Limit: 0},
	})
	return set, err
}

func (svc *llmPool) UpdateModel(ctx context.Context, id uint64, in *LlmModelInput) (out *types.LlmModel, warnings []string, err error) {
	var props = &llmPoolActionProps{}
	defer func() { _ = svc.recordAction(ctx, props.setModel(out), LlmPoolActionModelUpdate, err) }()

	m, err := store.LookupLlmModelByID(ctx, svc.store, id)
	if err != nil {
		return nil, nil, err
	}
	if !svc.ac.CanUpdateLlmModel(ctx, m) {
		return nil, nil, errors.Unauthorized("not allowed to update LLM model")
	}
	if in == nil {
		return nil, nil, errors.InvalidData("payload is required")
	}

	if in.Enabled != nil {
		m.Enabled = *in.Enabled
	}
	if in.Structured != nil {
		m.Structured = *in.Structured
	}
	if in.Tools != nil {
		m.Tools = *in.Tools
	}
	if in.Vision != nil {
		m.Vision = *in.Vision
	}
	if in.ContextWindow != nil {
		if *in.ContextWindow < 0 {
			return nil, nil, errors.InvalidData("contextWindow must be >= 0")
		}
		m.ContextWindow = *in.ContextWindow
	}
	if in.FallbackModel != nil {
		fb := strings.TrimSpace(*in.FallbackModel)
		if len(fb) > llmModelNameMaxLen {
			return nil, nil, errors.InvalidData("fallbackModel is too long")
		}
		m.FallbackModel = fb
	}
	m.ManualCaps = true
	m.UpdatedAt = now()

	if err = store.UpdateLlmModel(ctx, svc.store, m); err != nil {
		return nil, nil, err
	}
	if m.FallbackModel != "" {
		if cycle := svc.fallbackCycle(ctx, m.Name); cycle != "" {
			warnings = append(warnings, cycle)
		}
	}
	_ = svc.PublishSnapshot(ctx)
	props.setModel(m)
	return m, warnings, nil
}

func (svc *llmPool) fallbackCycle(ctx context.Context, start string) string {
	set, _, err := store.SearchLlmModels(ctx, svc.store, types.LlmModelFilter{Deleted: filter.StateExcluded, Paging: filter.Paging{Limit: 0}})
	if err != nil {
		return ""
	}
	next := map[string]string{}
	for _, m := range set {
		if m.Enabled && m.FallbackModel != "" {
			next[strings.ToLower(m.Name)] = strings.TrimSpace(m.FallbackModel)
		}
	}
	seen := map[string]bool{strings.ToLower(start): true}
	cur := strings.ToLower(start)
	for i := 0; i < llmpool.MaxFallbackHops; i++ {
		nxt, ok := next[cur]
		if !ok {
			return ""
		}
		low := strings.ToLower(nxt)
		if seen[low] {
			return fmt.Sprintf("fallback chain contains a cycle at %q", nxt)
		}
		seen[low] = true
		cur = low
	}
	return ""
}

// PublishSnapshot rebuilds the runtime pool snapshot from the database.
func (svc *llmPool) PublishSnapshot(ctx context.Context) error {
	servers, _, err := store.SearchLlmServers(ctx, svc.store, types.LlmServerFilter{
		Deleted: filter.StateExcluded,
		Paging:  filter.Paging{Limit: 0},
	})
	if err != nil {
		return err
	}
	models, _, err := store.SearchLlmModels(ctx, svc.store, types.LlmModelFilter{
		Deleted: filter.StateExcluded,
		Paging:  filter.Paging{Limit: 0},
	})
	if err != nil {
		return err
	}

	byServer := make(map[uint64][]llmpool.ModelSnapshot)
	for _, m := range models {
		byServer[m.ServerID] = append(byServer[m.ServerID], llmpool.ModelSnapshot{
			ID:       m.ID,
			ServerID: m.ServerID,
			Name:     m.Name,
			Enabled:  m.Enabled,
			Capabilities: llmpool.Capabilities{
				Structured:    m.Structured,
				Tools:         m.Tools,
				Vision:        m.Vision,
				Embedding:     m.Embedding,
				ContextWindow: m.ContextWindow,
			},
			FallbackModel: m.FallbackModel,
		})
	}

	snap := &llmpool.Snapshot{Servers: make([]llmpool.ServerSnapshot, 0, len(servers))}
	for _, s := range servers {
		ss := llmpool.ServerSnapshot{
			ID:             s.ID,
			Handle:         s.Handle,
			Name:           s.Name,
			Backend:        llmpool.BackendKind(s.Backend),
			URL:            s.URL,
			Priority:       s.Priority,
			Enabled:        s.Enabled,
			MaxInFlight:    s.MaxInFlight,
			MaxPromptBytes: s.MaxPromptBytes,
			NumCtx:         s.NumCtx,
			Models:         byServer[s.ID],
		}
		if s.Secret != "" {
			dec, derr := secrets.DecryptLlmServer(s.ID, s.Secret)
			if derr != nil {
				if DefaultLogger != nil {
					DefaultLogger.Warn("llm pool: cannot decrypt server secret", zap.Uint64("serverID", s.ID))
				}
			} else {
				ss.Secret = dec
			}
		}
		snap.Servers = append(snap.Servers, ss)
	}
	svc.Pool().ApplySnapshot(snap)
	return nil
}

// StartHealthMonitor launches the background health-check loop.
func (svc *llmPool) StartHealthMonitor(ctx context.Context) {
	mon := llmpool.NewHealthMonitor(svc.Pool())
	go mon.Run(ctx)
}

func intVal(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// SeedFromEnvIfEmpty populates an empty registry from legacy env/settings so
// existing installations keep working without manual migration.
func (svc *llmPool) SeedFromEnvIfEmpty(ctx context.Context) error {
	svc.mu.Lock()
	defer svc.mu.Unlock()

	var count uint64
	_ = count
	// Use deleted=all to avoid re-seeding after deleting every server.
	existing, _, err := store.SearchLlmServers(ctx, svc.store, types.LlmServerFilter{
		Deleted: filter.StateInclusive,
		Paging:  filter.Paging{Limit: 1},
	})
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		return svc.PublishSnapshot(ctx)
	}

	defaultURL := chat.EffectiveOllamaURL()
	largePrompt := 100 * 1024
	if raw := strings.TrimSpace(os.Getenv("OLLAMA_LARGE_PROMPT_BYTES")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			largePrompt = v
		}
	}

	type envSeed struct {
		handle string
		url    string
		model  string
		prompt int
	}
	seeds := []envSeed{{
		handle: "default",
		url:    defaultURL,
		prompt: largePrompt,
	}}
	for _, idx := range []string{"2", "3"} {
		u := strings.TrimSpace(os.Getenv("OLLAMA_URL_" + idx))
		if u == "" {
			continue
		}
		seeds = append(seeds, envSeed{
			handle: "env-secondary-" + idx,
			url:    u,
			model:  strings.TrimSpace(os.Getenv("OLLAMA_MODEL_" + idx)),
		})
	}

	seenURL := map[string]bool{}
	for _, sd := range seeds {
		u, err := NormalizeLlmServerURL(sd.url, types.LlmBackendOllama)
		if err != nil || seenURL[u] {
			continue
		}
		seenURL[u] = true
		srv := &types.LlmServer{
			ID:             nextID(),
			Handle:         sd.handle,
			Name:           sd.handle,
			Backend:        types.LlmBackendOllama,
			URL:            u,
			Priority:       types.DefaultLlmServerPriority,
			Enabled:        true,
			MaxPromptBytes: sd.prompt,
			CreatedAt:      *now(),
		}
		if err := store.CreateLlmServer(ctx, svc.store, srv); err != nil {
			continue
		}
		if sd.model != "" {
			_ = store.CreateLlmModel(ctx, svc.store, &types.LlmModel{
				ID:         nextID(),
				ServerID:   srv.ID,
				Name:       sd.model,
				Enabled:    true,
				Structured: true,
				Tools:      true,
				CreatedAt:  *now(),
			})
		}
	}

	if err := svc.PublishSnapshot(ctx); err != nil {
		return err
	}
	return nil
}
