package service

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/madnikulin50/lowcode/server/anomaly/types"
)

const (
	DetectorFrequencySpike = "frequency_spike"
	DetectorErrorSpike     = "error_spike"
	DetectorNewPattern     = "new_pattern"
	DetectorNoisyProcess   = "noisy_process"
)

func IsWindowDetector(name string) bool {
	switch name {
	case DetectorFrequencySpike, DetectorErrorSpike, DetectorNewPattern, DetectorNoisyProcess:
		return true
	default:
		return false
	}
}

type WindowParams struct {
	WindowSec      int     `json:"windowSec"`
	MinSamples     int     `json:"minSamples"`
	MaxSubjects    int     `json:"maxSubjects"`
	MinCount       float64 `json:"minCount"`
	MinAbsDelta    float64 `json:"minAbsDelta"`
	TimestampField string  `json:"timestampField"`
}

func DefaultWindowParams() WindowParams {
	return WindowParams{
		WindowSec:      60,
		MinSamples:     20,
		MaxSubjects:    50,
		MinCount:       10,
		MinAbsDelta:    15,
		TimestampField: "timestamp",
	}
}

func ParseWindowParams(raw types.FindingExplanation) (WindowParams, error) {
	p := DefaultWindowParams()
	if len(raw) > 0 {
		b, err := json.Marshal(raw)
		if err != nil {
			return p, err
		}
		if err = json.Unmarshal(b, &p); err != nil {
			return p, fmt.Errorf("invalid window params: %w", err)
		}
	}
	if p.WindowSec == 0 {
		p.WindowSec = 60
	}
	if p.WindowSec < 10 {
		return p, fmt.Errorf("windowSec must be >= 10 (got %d)", p.WindowSec)
	}
	if p.MinSamples <= 0 {
		p.MinSamples = 20
	}
	if p.MaxSubjects <= 0 {
		p.MaxSubjects = 50
	}
	if p.MinCount <= 0 {
		p.MinCount = 10
	}
	if p.MinAbsDelta <= 0 {
		p.MinAbsDelta = 15
	}
	if p.TimestampField == "" {
		p.TimestampField = "timestamp"
	}
	return p, nil
}

type WindowBaselineState struct {
	Watermark      *time.Time                     `json:"watermark,omitempty"`
	Count          int                            `json:"count"`
	Mean           float64                        `json:"mean"`
	M2             float64                        `json:"m2"`
	Ewma           float64                        `json:"ewma"`
	QuietWindows   int                            `json:"quietWindows"`
	KnownTemplates map[string]string              `json:"knownTemplates,omitempty"`
	Subjects       map[string]*WindowBaselineState `json:"subjects,omitempty"`
}

type WindowVerdict struct {
	Anomalous bool
	Quiet     bool
	Score     float64
	Severity  string
	Current   float64
	Baseline  float64
}

func (st *WindowBaselineState) stddev() float64 {
	if st.Count < 2 || st.M2 <= 0 {
		return 0
	}
	return math.Sqrt(st.M2 / float64(st.Count-1))
}

func (st *WindowBaselineState) learn(value float64) {
	n := float64(st.Count + 1)
	delta := value - st.Mean
	st.Mean += delta / n
	st.M2 += delta * (value - st.Mean)
	st.Count++
	if st.Count == 1 {
		st.Ewma = value
	} else {
		st.Ewma = 0.2*value + 0.8*st.Ewma
	}
}

func EvaluateWindowSpike(value float64, st *WindowBaselineState, threshold float64, p WindowParams) WindowVerdict {
	if threshold <= 0 {
		threshold = 3
	}
	baseline := st.Mean
	delta := value - baseline
	sd := st.stddev()

	var z float64
	switch {
	case st.Count == 0:
		z = 0
	case sd > 0:
		z = delta / sd
	case delta > 0:
		scale := math.Max(baseline*0.1, 1)
		z = delta / scale
	default:
		z = 0
	}

	anomalous := st.Count >= p.MinSamples && value >= p.MinCount && delta >= p.MinAbsDelta && z >= threshold
	v := WindowVerdict{
		Anomalous: anomalous,
		Score:     math.Round(z*100) / 100,
		Current:   value,
		Baseline:  math.Round(baseline*100) / 100,
		Severity:  types.SeverityLow,
	}

	if anomalous {
		ratio := 0.0
		if baseline > 0 {
			ratio = value / baseline
		}
		switch {
		case z >= threshold*2 || ratio >= 10:
			v.Severity = types.SeverityHigh
		case z >= threshold*1.5 || ratio >= 5:
			v.Severity = types.SeverityMedium
		}
		st.QuietWindows = 0
		return v
	}

	st.learn(value)
	if st.QuietWindows < 1000 {
		st.QuietWindows++
	}
	v.Quiet = st.QuietWindows >= 3
	return v
}

func (st *WindowBaselineState) IsKnownTemplate(hash string) bool {
	if st.KnownTemplates == nil {
		return false
	}
	_, ok := st.KnownTemplates[hash]
	return ok
}

func (st *WindowBaselineState) RememberTemplate(hash string, seenAt time.Time) {
	if st.KnownTemplates == nil {
		st.KnownTemplates = make(map[string]string)
	}
	if _, ok := st.KnownTemplates[hash]; !ok {
		st.KnownTemplates[hash] = seenAt.UTC().Format(time.RFC3339)
	}
	st.Count++
	st.QuietWindows = 0
}
