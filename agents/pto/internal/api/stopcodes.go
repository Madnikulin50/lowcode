package api

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/madnikulin50/lowcode/agents/pto/assets"
)

// stopCode — человекочитаемая расшифровка кода остановки для UI.
type stopCode struct {
	Text     string `json:"text"`
	Action   string `json:"action"`
	Severity string `json:"severity"`
}

var (
	stopCodesOnce sync.Once
	stopCodes     map[string]stopCode
)

func loadStopCodes() {
	stopCodesOnce.Do(func() {
		stopCodes = map[string]stopCode{}
		raw, err := assets.FS.ReadFile("config/stop-codes.json")
		if err != nil {
			return
		}
		_ = json.Unmarshal(raw, &stopCodes)
	})
}

// humanizeIssue — текст и рекомендуемое действие по коду остановки.
// Неизвестный код возвращается как есть, чтобы не терять диагностику.
func humanizeIssue(code string) (text, action string) {
	loadStopCodes()
	code = strings.TrimSpace(code)
	if code == "" {
		return "", ""
	}
	if sc, ok := stopCodes[code]; ok {
		return sc.Text, sc.Action
	}
	// Коды вида "job_import_failed: ..." — по префиксу до двоеточия.
	if i := strings.IndexByte(code, ':'); i > 0 {
		if sc, ok := stopCodes[strings.TrimSpace(code[:i])]; ok {
			return sc.Text, sc.Action
		}
	}
	return code, "Передайте код администратору и перезапустите обработку."
}
