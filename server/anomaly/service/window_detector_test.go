package service

import (
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/anomaly/types"
	"github.com/stretchr/testify/require"
)

func TestWindowSpikeDetection(t *testing.T) {
	req := require.New(t)
	p := DefaultWindowParams()
	p.MinSamples = 5
	p.MinCount = 10
	p.MinAbsDelta = 15

	st := &WindowBaselineState{}
	for i := 0; i < 5; i++ {
		v := EvaluateWindowSpike(4, st, 3, p)
		req.False(v.Anomalous, "warmup must not flag")
	}
	req.Equal(5, st.Count)

	// Всплеск x10 от базовой линии 4 → 40 (delta=36 >= 15)
	v := EvaluateWindowSpike(40, st, 3, p)
	req.True(v.Anomalous)
	req.Equal(types.SeverityHigh, v.Severity)
	req.Equal(4.0, v.Baseline)
	req.Equal(40.0, v.Current)
	req.Equal(5, st.Count, "anomalous window must not poison baseline")

	// Тихие окна возвращают Quiet=true только после 3 подряд
	for i := 0; i < 2; i++ {
		v = EvaluateWindowSpike(4, st, 3, p)
		req.False(v.Anomalous)
		req.False(v.Quiet)
	}
	v = EvaluateWindowSpike(4, st, 3, p)
	req.True(v.Quiet)
}

func TestWindowSpikeWithSingleBaselineSample(t *testing.T) {
	req := require.New(t)
	p := DefaultWindowParams()
	p.MinSamples = 1
	p.MinCount = 5
	p.MinAbsDelta = 10

	st := &WindowBaselineState{}
	EvaluateWindowSpike(2, st, 3, p)
	v := EvaluateWindowSpike(50, st, 3, p)
	req.True(v.Anomalous)
	req.Equal(1, st.Count, "burst must not enter baseline")
	req.Equal(types.SeverityHigh, v.Severity)
}

func TestWindowSpikeGuardsAgainstNoise(t *testing.T) {
	req := require.New(t)
	p := DefaultWindowParams()
	p.MinSamples = 10

	st := &WindowBaselineState{}
	for i := 0; i < 10; i++ {
		EvaluateWindowSpike(1, st, 3, p)
	}
	// value=12 >= minCount, delta=11 < minAbsDelta(15) — не аномалия
	v := EvaluateWindowSpike(12, st, 3, p)
	req.False(v.Anomalous)

	// Скачок с нуля при почти нулевой дисперсии требует minAbsDelta
	st2 := &WindowBaselineState{}
	for i := 0; i < 10; i++ {
		EvaluateWindowSpike(0, st2, 3, p)
	}
	req.False(EvaluateWindowSpike(5, st2, 3, p).Anomalous)
	req.True(EvaluateWindowSpike(50, st2, 3, p).Anomalous)
}

func TestWindowSubjectsIsolationAndTemplates(t *testing.T) {
	req := require.New(t)
	p := DefaultWindowParams()
	p.MinSamples = 3

	parent := &WindowBaselineState{
		Subjects: map[string]*WindowBaselineState{
			"process:sshd": {},
			"process:cron": {},
		},
	}
	for i := 0; i < 4; i++ {
		EvaluateWindowSpike(2, parent.Subjects["process:sshd"], 3, p)
		EvaluateWindowSpike(100, parent.Subjects["process:cron"], 3, p)
	}
	req.True(EvaluateWindowSpike(30, parent.Subjects["process:sshd"], 3, p).Anomalous)
	req.False(EvaluateWindowSpike(100, parent.Subjects["process:cron"], 3, p).Anomalous)

	tpl := &WindowBaselineState{}
	now := time.Now()
	req.False(tpl.IsKnownTemplate("hash-a"))
	tpl.RememberTemplate("hash-a", now)
	req.True(tpl.IsKnownTemplate("hash-a"))
	req.False(tpl.IsKnownTemplate("hash-b"))
}
