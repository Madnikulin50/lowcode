package license

// Подписанные claims лицензии (data-model.md §2, contracts/license-token.md).
// Порядок объявления полей фиксирован — он определяет байты json.Marshal при
// выпуске и совпадает с эталонным canonicalPayloadJSON тестовых векторов.

import (
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/madnikulin50/lowcode/server/pkg/handle"
)

type (
	Binding struct {
		Mode   string `json:"mode"` // "host" | "container"
		Source string `json:"source"`
		Hash   string `json:"hash"` // "sha256:" + 64 lowercase hex
	}

	Claims struct {
		V         int    `json:"v"` // 1
		LicenseID string `json:"licenseId"`
		Serial    string `json:"serial"`
		Revision  uint64 `json:"revision"`
		Customer  string `json:"customer"`

		IssuedAt  string `json:"issuedAt"` // RFC3339 UTC
		NotBefore string `json:"notBefore,omitempty"`
		ExpiresAt string `json:"expiresAt,omitempty"` // пусто = бессрочно

		GraceHours int `json:"graceHours"`

		Binding Binding `json:"binding"`

		// MaxNamespaces: nil = без лимита; 0 = 0 слотов. Тег без omitempty —
		// nil сериализуется явным JSON null.
		MaxNamespaces *uint64 `json:"maxNamespaces"`

		NamespaceSlugs []string            `json:"namespaceSlugs,omitempty"`
		Agents         map[string][]string `json:"agents,omitempty"`

		// Workers — гранты ИИ-работников: ключ лицензирования (ключ шаблона
		// или "custom") → slug namespace либо ["*"]. Поле добавлено в конец:
		// токены без него сериализуются теми же байтами (omitempty).
		Workers map[string][]string `json:"workers,omitempty"`
	}
)

// crockfordAlphabet — алфавит серийного номера без I, L, O, U.
const crockfordAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

const (
	maxCustomerRunes   = 200
	maxGraceHours      = 720
	maxNamespacesLimit = 1_000_000
	maxNamespaceSlugs  = 1024
	maxAgentHandles    = 256
	maxAgentSlugs      = 1024
	maxWorkerKeys      = 256
)

var (
	serialRe = regexp.MustCompile(`^LIC-[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}$`)
	hashRe   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	// agentHandleRe — канонический handle агента: lowercase, без заглавных,
	// "*" запрещён (handle.IsValid это не гарантирует).
	agentHandleRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
)

// validBindingPairs — фиксированная таблица источников привязки (D-3).
var validBindingPairs = map[string]map[string]bool{
	"host": {
		"dmi-product-uuid": true,
		"machine-id":       true,
		"dbus-machine-id":  true,
	},
	"container": {
		"container-cgroup-id": true,
		"pod-uid":             true,
		"container-id-env":    true,
	},
}

func schemaErr(field, msg string) *CodeError {
	return &CodeError{
		Code:    CodeSchemaInvalid,
		Message: msg,
		Meta:    map[string]any{"field": field},
	}
}

// Validate — чистая проверка схемы claims без часов и привязки.
func (c Claims) Validate() error {
	if c.V != 1 {
		return schemaErr("v", "unsupported token version")
	}

	if c.LicenseID == "" {
		return schemaErr("licenseId", "missing licenseId")
	}
	parsed, err := uuid.Parse(c.LicenseID)
	if err != nil || parsed == uuid.Nil || parsed.String() != c.LicenseID {
		return schemaErr("licenseId", "invalid licenseId")
	}

	if !serialRe.MatchString(c.Serial) {
		return schemaErr("serial", "invalid serial format")
	}

	if c.Revision < 1 {
		return schemaErr("revision", "revision must be >= 1")
	}

	if strings.TrimSpace(c.Customer) == "" {
		return schemaErr("customer", "customer must not be blank")
	}
	if len([]rune(c.Customer)) > maxCustomerRunes {
		return schemaErr("customer", "customer too long")
	}

	issuedAt, err := parseRFC3339Field("issuedAt", c.IssuedAt)
	if err != nil {
		return err
	}

	notBeforeEffective := issuedAt
	if c.NotBefore != "" {
		nb, err := parseRFC3339Field("notBefore", c.NotBefore)
		if err != nil {
			return err
		}
		notBeforeEffective = nb
	}
	if issuedAt.After(notBeforeEffective) {
		return schemaErr("issuedAt", "issuedAt after notBefore")
	}

	if c.ExpiresAt != "" {
		exp, err := parseRFC3339Field("expiresAt", c.ExpiresAt)
		if err != nil {
			return err
		}
		if !exp.After(notBeforeEffective) {
			return schemaErr("expiresAt", "expiresAt must be after notBefore")
		}
	}

	if c.GraceHours < 0 || c.GraceHours > maxGraceHours {
		return schemaErr("graceHours", "graceHours out of range 0..720")
	}

	if !validBindingPairs[c.Binding.Mode][c.Binding.Source] {
		return schemaErr("binding.source", "invalid binding mode/source pair")
	}
	if !hashRe.MatchString(c.Binding.Hash) {
		return schemaErr("binding.hash", "invalid binding hash")
	}

	if c.MaxNamespaces != nil && *c.MaxNamespaces > maxNamespacesLimit {
		return schemaErr("maxNamespaces", "maxNamespaces out of range")
	}

	seenSlugs := make(map[string]bool, len(c.NamespaceSlugs))
	for _, s := range c.NamespaceSlugs {
		if len(c.NamespaceSlugs) > maxNamespaceSlugs {
			return schemaErr("namespaceSlugs", "too many namespace slugs")
		}
		if s == "" || len(s) < 2 || s == "*" || !handle.IsValid(s) {
			return schemaErr("namespaceSlugs", "invalid namespace slug")
		}
		if seenSlugs[s] {
			return schemaErr("namespaceSlugs", "duplicate namespace slug")
		}
		seenSlugs[s] = true
	}

	if len(c.Agents) > maxAgentHandles {
		return schemaErr("agents", "too many agent handles")
	}
	if err := validateGrants("agents", "agent handle", "agent", c.Agents); err != nil {
		return err
	}

	if len(c.Workers) > maxWorkerKeys {
		return schemaErr("workers", "too many worker keys")
	}
	if err := validateGrants("workers", "worker key", "worker", c.Workers); err != nil {
		return err
	}

	return nil
}

// validateGrants проверяет карту «ключ → список slug namespace или ["*"]».
// field — имя поля в Meta ошибки, keyLabel/noun — фрагменты сообщений.
func validateGrants(field, keyLabel, noun string, grants map[string][]string) error {
	for h, slugs := range grants {
		if !agentHandleRe.MatchString(h) {
			return schemaErr(field, "invalid "+keyLabel)
		}
		if len(slugs) == 0 || len(slugs) > maxAgentSlugs {
			return schemaErr(field, "invalid "+noun+" namespace list length")
		}
		if slugs[0] == "*" {
			if len(slugs) != 1 {
				return schemaErr(field, "wildcard "+noun+" list must be exactly [\"*\"]")
			}
			continue
		}
		seen := make(map[string]bool, len(slugs))
		for _, s := range slugs {
			if s == "" || len(s) < 2 || !handle.IsValid(s) {
				return schemaErr(field, "invalid "+noun+" namespace slug")
			}
			if seen[s] {
				return schemaErr(field, "duplicate "+noun+" namespace slug")
			}
			seen[s] = true
		}
	}
	return nil
}

func parseRFC3339Field(field, s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, schemaErr(field, "invalid RFC3339 timestamp")
	}
	return t.UTC(), nil
}

// mandatoryClaimKeys — обязательные ключи JSON payload (проверяются в сыром
// map до decode, т.к. отсутствующий graceHours неотличим от явного 0).
var mandatoryClaimKeys = []string{
	"v", "licenseId", "serial", "revision", "customer", "issuedAt", "graceHours", "binding",
}

// decodeClaimsStrict строго декодирует payload: проверяет наличие всех
// обязательных ключей, запрещает неизвестные поля и trailing-данные.
func decodeClaimsStrict(payload []byte) (out Claims, err error) {
	raw := map[string]json.RawMessage{}
	if err = json.Unmarshal(payload, &raw); err != nil {
		return out, schemaErr("payload", "invalid JSON object")
	}

	for _, k := range mandatoryClaimKeys {
		if _, ok := raw[k]; !ok {
			return out, schemaErr(k, "missing mandatory field")
		}
	}

	dec := json.NewDecoder(strings.NewReader(string(payload)))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&out); err != nil {
		return out, schemaErr("payload", "invalid claims JSON: "+err.Error())
	}

	var trailing any
	if err = dec.Decode(&trailing); err != io.EOF {
		return out, schemaErr("payload", "trailing data after JSON value")
	}

	return out, nil
}

// ValidBindingPair проверяет допустимость пары (mode, source) по таблице
// источников привязки.
func ValidBindingPair(mode, source string) bool {
	return validBindingPairs[mode][source]
}
