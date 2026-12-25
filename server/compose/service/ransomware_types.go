package service

// Общие константы и типы ransomware-защиты (specs/009-ransomware-detection).
// Используются сервисом инцидентов (ransom_incident.go), syslog-сканером
// (anomaly/service/ransom_syslog.go), REST-хендлерами и инструментами
// чата/MCP. Имена полей совпадают с compose-модулем ransom_incidents
// (см. data-model.md фичи 009).

// Статусы инцидента.
const (
	RansomStatusNew           = "new"
	RansomStatusAcknowledged  = "acknowledged"
	RansomStatusContained     = "contained"
	RansomStatusResolved      = "resolved"
	RansomStatusFalsePositive = "false_positive"
)

// Критичность.
const (
	RansomSeverityLow      = "low"
	RansomSeverityMedium   = "medium"
	RansomSeverityHigh     = "high"
	RansomSeverityCritical = "critical"
)

// Источники сигнала.
const (
	RansomSignalSyslog       = "syslog"
	RansomSignalCanary       = "canary"
	RansomSignalDelta        = "delta"
	RansomSignalEntropy      = "entropy"
	RansomSignalCorrelated   = "correlated"
	RansomSignalBackupTamper = "backup_tamper"
)

// Статусы защиты источника (поле sources.ransom_status).
const (
	RansomSourceProtected  = "protected"
	RansomSourceSuspicious = "suspicious"
	RansomSourceBlocked    = "blocked"
)

// Вердикты снапшота (поле snapshots.ransom_status).
const (
	RansomVerdictUnknown    = "unknown"
	RansomVerdictClean      = "clean"
	RansomVerdictSuspicious = "suspicious"
	RansomVerdictInfected   = "infected"
)

// Лимиты доказательств (data-model.md §1).
const (
	ransomEvidenceSampleLimit = 20
	ransomHistoryLimit        = 100
	ransomCooldownMinutes     = 10
)

func ransomSeverityRank(s string) int {
	switch s {
	case RansomSeverityLow:
		return 1
	case RansomSeverityMedium:
		return 2
	case RansomSeverityHigh:
		return 3
	case RansomSeverityCritical:
		return 4
	default:
		return 0
	}
}

func ransomIsActiveStatus(s string) bool {
	return s == RansomStatusNew || s == RansomStatusAcknowledged || s == RansomStatusContained
}

// allowedRansomTransitions — допустимые операторские переходы статусов
// инцидента (data-model.md §1 «Статусная модель»). Терминальные статусы
// финальны: повторный переход из них запрещён.
var allowedRansomTransitions = map[string]map[string]bool{
	RansomStatusNew: {
		RansomStatusAcknowledged:  true,
		RansomStatusContained:     true,
		RansomStatusResolved:      true,
		RansomStatusFalsePositive: true,
	},
	RansomStatusAcknowledged: {
		RansomStatusContained:     true,
		RansomStatusResolved:      true,
		RansomStatusFalsePositive: true,
	},
	RansomStatusContained: {
		RansomStatusResolved:      true,
		RansomStatusFalsePositive: true,
	},
	RansomStatusResolved:      {},
	RansomStatusFalsePositive: {},
}

// RansomIncidentInput — вход для создания/обновления (upsert) инцидента.
type RansomIncidentInput struct {
	Severity     string                 `json:"severity"`
	Confidence   int                    `json:"confidence"`
	SignalSource string                 `json:"signalSource"`
	SourceID     uint64                 `json:"sourceID"`
	Hostname     string                 `json:"hostname"`
	Detector     string                 `json:"detector"`
	Evidence     map[string]interface{} `json:"evidence"`
	// CleanSnapshotID — чистая точка до атаки; 0 = вычислить автоматически.
	CleanSnapshotID uint64 `json:"cleanSnapshotID"`
}

// RansomEvidenceLimits — правила обрезки доказательств по data-model.md §1:
// каждый массив примеров ≤ 20 элементов, полный счётчик в count.
func ransomCapSamples(list []interface{}) []interface{} {
	if len(list) > ransomEvidenceSampleLimit {
		return list[:ransomEvidenceSampleLimit]
	}
	return list
}
