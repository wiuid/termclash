package core

import (
	"testing"
	"time"

	"github.com/termclash/termclash/internal/model"
)

func trafficTestIdentity() trafficIdentity {
	return trafficIdentity{
		core:      model.CoreMihomo,
		pid:       4321,
		startedAt: 1700000000000000000,
		apiAddr:   "127.0.0.1:9090",
	}
}

func trafficTotals(up, down int64) model.ConnectionSnapshot {
	return model.ConnectionSnapshot{UploadTotal: up, DownloadTotal: down}
}

func TestTrafficIdentityOfActiveRuntime(t *testing.T) {
	start := time.Date(2026, 2, 3, 4, 5, 6, 789, time.UTC)
	a := model.ActiveRuntime{
		Core:      model.CoreSingBox,
		PID:       1234,
		StartedAt: start,
		APIAddr:   "127.0.0.1:19090",
	}
	got := trafficIdentityOf(a)
	want := trafficIdentity{core: model.CoreSingBox, pid: 1234, startedAt: start.UnixNano(), apiAddr: "127.0.0.1:19090"}
	if got != want {
		t.Fatalf("trafficIdentityOf = %#v, want %#v", got, want)
	}
	// Any field change must produce a different identity.
	for name, changed := range map[string]model.ActiveRuntime{
		"core":      {Core: model.CoreMihomo, PID: 1234, StartedAt: start, APIAddr: "127.0.0.1:19090"},
		"pid":       {Core: model.CoreSingBox, PID: 1235, StartedAt: start, APIAddr: "127.0.0.1:19090"},
		"startedAt": {Core: model.CoreSingBox, PID: 1234, StartedAt: start.Add(time.Nanosecond), APIAddr: "127.0.0.1:19090"},
		"apiAddr":   {Core: model.CoreSingBox, PID: 1234, StartedAt: start, APIAddr: "127.0.0.1:19091"},
	} {
		if trafficIdentityOf(changed) == got {
			t.Errorf("identity did not change when %s changed", name)
		}
	}
}

func TestTrafficTrackerFirstSampleThenRatesAndPeaks(t *testing.T) {
	var tr trafficTracker
	id := trafficTestIdentity()
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	// First sample: zero speed, zero peaks, totals from the snapshot.
	m := tr.sample(id, t0, trafficTotals(100, 200))
	if m.Up != 0 || m.Down != 0 {
		t.Errorf("first sample speed = %d/%d, want 0/0", m.Up, m.Down)
	}
	if m.UpPeak != 0 || m.DownPeak != 0 {
		t.Errorf("first sample peaks = %d/%d, want 0/0", m.UpPeak, m.DownPeak)
	}
	if m.UpTotal != 100 || m.DownTotal != 200 {
		t.Errorf("first sample totals = %d/%d, want 100/200", m.UpTotal, m.DownTotal)
	}
	if len(m.Samples) != 1 {
		t.Fatalf("samples after first call = %d, want 1", len(m.Samples))
	}
	if !m.Samples[0].Time.Equal(t0) || m.Samples[0].Up != 0 || m.Samples[0].Down != 0 {
		t.Errorf("first sample = %#v, want time %v and zero rates", m.Samples[0], t0)
	}

	// +1s: deltas 200/300 -> 200/300 bytes/sec.
	m = tr.sample(id, t0.Add(time.Second), trafficTotals(300, 500))
	if m.Up != 200 || m.Down != 300 {
		t.Errorf("second sample speed = %d/%d, want 200/300", m.Up, m.Down)
	}
	if m.UpPeak != 200 || m.DownPeak != 300 {
		t.Errorf("peaks after increase = %d/%d, want 200/300", m.UpPeak, m.DownPeak)
	}
	if m.UpTotal != 300 || m.DownTotal != 500 {
		t.Errorf("totals = %d/%d, want 300/500", m.UpTotal, m.DownTotal)
	}
	if len(m.Samples) != 2 || !m.Samples[0].Time.Equal(t0) || !m.Samples[1].Time.Equal(t0.Add(time.Second)) {
		t.Fatalf("samples are not oldest->newest: %#v", m.Samples)
	}

	// +1s: deltas 50/50 -> speeds drop; peaks must hold at the earlier maximum.
	m = tr.sample(id, t0.Add(2*time.Second), trafficTotals(350, 550))
	if m.Up != 50 || m.Down != 50 {
		t.Errorf("third sample speed = %d/%d, want 50/50", m.Up, m.Down)
	}
	if m.UpPeak != 200 || m.DownPeak != 300 {
		t.Errorf("peaks should hold at 200/300, got %d/%d", m.UpPeak, m.DownPeak)
	}
	if m.UpTotal != 350 || m.DownTotal != 550 {
		t.Errorf("totals = %d/%d, want 350/550", m.UpTotal, m.DownTotal)
	}
	if len(m.Samples) != 3 || m.Samples[2].Up != 50 || m.Samples[2].Down != 50 {
		t.Errorf("third sample not appended correctly: %#v", m.Samples)
	}

	// +1s: deltas 1000/1000 -> new peak wins.
	m = tr.sample(id, t0.Add(3*time.Second), trafficTotals(1350, 1550))
	if m.Up != 1000 || m.Down != 1000 {
		t.Errorf("fourth sample speed = %d/%d, want 1000/1000", m.Up, m.Down)
	}
	if m.UpPeak != 1000 || m.DownPeak != 1000 {
		t.Errorf("new peaks = %d/%d, want 1000/1000", m.UpPeak, m.DownPeak)
	}
}

func TestTrafficTrackerClampsCounterResets(t *testing.T) {
	var tr trafficTracker
	id := trafficTestIdentity()
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	tr.sample(id, t0, trafficTotals(1000, 2000))
	// Upload counter reset (negative delta) while download kept growing.
	m := tr.sample(id, t0.Add(time.Second), trafficTotals(500, 3000))
	if m.Up != 0 || m.Down != 1000 {
		t.Errorf("upload reset sample = %d/%d, want 0/1000", m.Up, m.Down)
	}
	if m.UpTotal != 500 || m.DownTotal != 3000 {
		t.Errorf("totals after reset = %d/%d, want snapshot 500/3000", m.UpTotal, m.DownTotal)
	}
	if m.UpPeak != 0 || m.DownPeak != 1000 {
		t.Errorf("peaks after first reset = %d/%d, want 0/1000", m.UpPeak, m.DownPeak)
	}
	// Download counter reset while upload grows from the new baseline.
	m = tr.sample(id, t0.Add(2*time.Second), trafficTotals(1500, 2000))
	if m.Up != 1000 || m.Down != 0 {
		t.Errorf("download reset sample = %d/%d, want 1000/0", m.Up, m.Down)
	}
	if m.UpPeak != 1000 || m.DownPeak != 1000 {
		t.Errorf("peaks should hold at 1000/1000, got %d/%d", m.UpPeak, m.DownPeak)
	}
}

func TestTrafficTrackerIgnoresTooFrequentOrBackwardsSamples(t *testing.T) {
	var tr trafficTracker
	id := trafficTestIdentity()
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	tr.sample(id, t0, trafficTotals(0, 0))

	// 0.1s is below the 0.2s minimum: no sample, no baseline move.
	m := tr.sample(id, t0.Add(100*time.Millisecond), trafficTotals(100, 200))
	if len(m.Samples) != 1 {
		t.Errorf("too-frequent sample was appended: %#v", m.Samples)
	}
	if m.Up != 0 || m.Down != 0 {
		t.Errorf("too-frequent sample speed = %d/%d, want previous 0/0", m.Up, m.Down)
	}
	if m.UpTotal != 100 || m.DownTotal != 200 {
		t.Errorf("too-frequent totals = %d/%d, want snapshot 100/200", m.UpTotal, m.DownTotal)
	}

	// Exactly 0.2s after the first sample is accepted; the delta spans the full
	// 0.2s, so the skipped call did not move the baseline.
	m = tr.sample(id, t0.Add(200*time.Millisecond), trafficTotals(200, 400))
	if m.Up != 1000 || m.Down != 2000 {
		t.Errorf("0.2s sample speed = %d/%d, want 1000/2000", m.Up, m.Down)
	}
	if len(m.Samples) != 2 {
		t.Fatalf("samples at 0.2s = %d, want 2", len(m.Samples))
	}

	// A clock moving backwards is ignored as well.
	m = tr.sample(id, t0.Add(100*time.Millisecond), trafficTotals(300, 500))
	if len(m.Samples) != 2 {
		t.Errorf("backwards sample was appended: %#v", m.Samples)
	}
	if m.Up != 1000 || m.Down != 2000 {
		t.Errorf("backwards sample changed speed to %d/%d", m.Up, m.Down)
	}
	if m.UpTotal != 300 || m.DownTotal != 500 {
		t.Errorf("backwards totals = %d/%d, want snapshot 300/500", m.UpTotal, m.DownTotal)
	}

	// One second after the last accepted sample, deltas are measured from that
	// accepted baseline.
	m = tr.sample(id, t0.Add(1200*time.Millisecond), trafficTotals(1300, 2500))
	if m.Up != 1100 || m.Down != 2100 {
		t.Errorf("later sample speed = %d/%d, want 1100/2100", m.Up, m.Down)
	}
}

func TestTrafficTrackerHistoryCapsAtSixtyOldestToNewest(t *testing.T) {
	var tr trafficTracker
	id := trafficTestIdentity()
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	var m model.TrafficMonitor
	for i := 0; i < trafficSampleLimit; i++ {
		at := t0.Add(time.Duration(i) * time.Second)
		m = tr.sample(id, at, trafficTotals(int64(i)*100, int64(i)*200))
	}
	if len(m.Samples) != trafficSampleLimit {
		t.Fatalf("samples after 60 calls = %d, want %d", len(m.Samples), trafficSampleLimit)
	}
	if !m.Samples[0].Time.Equal(t0) || m.Samples[0].Up != 0 || m.Samples[0].Down != 0 {
		t.Errorf("oldest retained sample = %#v, want first zero sample at %v", m.Samples[0], t0)
	}
	if !m.Samples[59].Time.Equal(t0.Add(59*time.Second)) || m.Samples[59].Up != 100 || m.Samples[59].Down != 200 {
		t.Errorf("newest retained sample = %#v", m.Samples[59])
	}

	// The 61st sample drops the oldest zero sample.
	lastAt := t0.Add(60 * time.Second)
	m = tr.sample(id, lastAt, trafficTotals(6000, 12000))
	if len(m.Samples) != trafficSampleLimit {
		t.Fatalf("samples after 61 calls = %d, want %d", len(m.Samples), trafficSampleLimit)
	}
	if !m.Samples[0].Time.Equal(t0.Add(time.Second)) {
		t.Errorf("oldest retained sample after cap = %v, want %v", m.Samples[0].Time, t0.Add(time.Second))
	}
	if !m.Samples[59].Time.Equal(lastAt) || m.Samples[59].Up != 100 || m.Samples[59].Down != 200 {
		t.Errorf("newest retained sample after cap = %#v", m.Samples[59])
	}
	for i := 1; i < len(m.Samples); i++ {
		if !m.Samples[i].Time.After(m.Samples[i-1].Time) {
			t.Fatalf("samples are not oldest->newest at %d: %v then %v", i, m.Samples[i-1].Time, m.Samples[i].Time)
		}
	}
	if m.Up != 100 || m.Down != 200 {
		t.Errorf("current speed = %d/%d, want 100/200", m.Up, m.Down)
	}
	if m.UpPeak != 100 || m.DownPeak != 200 {
		t.Errorf("peaks = %d/%d, want 100/200", m.UpPeak, m.DownPeak)
	}
	if m.UpTotal != 6000 || m.DownTotal != 12000 {
		t.Errorf("totals = %d/%d, want latest snapshot 6000/12000", m.UpTotal, m.DownTotal)
	}
}

func TestTrafficTrackerResetsWhenActiveIdentityChanges(t *testing.T) {
	var tr trafficTracker
	id := trafficTestIdentity()
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	// Build up history and peaks for the first runtime.
	tr.sample(id, t0, trafficTotals(100, 100))
	m := tr.sample(id, t0.Add(time.Second), trafficTotals(3100, 5100))
	if len(m.Samples) != 2 || m.UpPeak != 3000 || m.DownPeak != 5000 {
		t.Fatalf("setup failed: %#v", m)
	}

	variants := []struct {
		name string
		id   trafficIdentity
	}{
		{name: "different pid", id: func() trafficIdentity { v := id; v.pid++; return v }()},
		{name: "same pid, different startedAt", id: func() trafficIdentity { v := id; v.startedAt++; return v }()},
		{name: "different core", id: func() trafficIdentity { v := id; v.core = model.CoreSingBox; return v }()},
		{name: "different apiAddr", id: func() trafficIdentity { v := id; v.apiAddr = "127.0.0.1:9999"; return v }()},
		{name: "back to original identity", id: id},
	}
	at := t0.Add(2 * time.Second)
	for i, tc := range variants {
		at = at.Add(time.Second)
		total := int64(9000 + i*1000)
		m = tr.sample(tc.id, at, trafficTotals(total, total*2))
		if len(m.Samples) != 1 {
			t.Fatalf("%s: samples after reset = %d, want 1", tc.name, len(m.Samples))
		}
		if m.Samples[0].Up != 0 || m.Samples[0].Down != 0 {
			t.Errorf("%s: first sample after reset = %#v, want zero rates", tc.name, m.Samples[0])
		}
		if m.Up != 0 || m.Down != 0 {
			t.Errorf("%s: current speed after reset = %d/%d, want 0/0", tc.name, m.Up, m.Down)
		}
		if m.UpPeak != 0 || m.DownPeak != 0 {
			t.Errorf("%s: peaks after reset = %d/%d, want 0/0", tc.name, m.UpPeak, m.DownPeak)
		}
		if m.UpTotal != total || m.DownTotal != total*2 {
			t.Errorf("%s: totals = %d/%d, want snapshot %d/%d", tc.name, m.UpTotal, m.DownTotal, total, total*2)
		}

		// The next sample computes from the new baseline, not the old one.
		m = tr.sample(tc.id, at.Add(time.Second), trafficTotals(total+500, total*2+1000))
		if m.Up != 500 || m.Down != 1000 {
			t.Errorf("%s: second sample after reset = %d/%d, want 500/1000", tc.name, m.Up, m.Down)
		}
		if len(m.Samples) != 2 {
			t.Errorf("%s: samples after second call = %d, want 2", tc.name, len(m.Samples))
		}
		if m.UpPeak != 500 || m.DownPeak != 1000 {
			t.Errorf("%s: peaks after second call = %d/%d, want 500/1000", tc.name, m.UpPeak, m.DownPeak)
		}
		at = at.Add(time.Second)
	}
}

func TestTrafficMonitorSamplesAreACopy(t *testing.T) {
	var tr trafficTracker
	id := trafficTestIdentity()
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tr.sample(id, t0, trafficTotals(0, 0))
	m := tr.sample(id, t0.Add(time.Second), trafficTotals(100, 200))
	m.Samples[0].Up = -999
	m.Samples[1].Down = -999
	next := tr.sample(id, t0.Add(2*time.Second), trafficTotals(200, 400))
	if next.Samples[0].Up != 0 || next.Samples[1].Down != 200 {
		t.Errorf("caller mutated tracker history through returned samples: %#v", next.Samples)
	}
}
