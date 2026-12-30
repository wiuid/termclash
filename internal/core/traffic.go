package core

import (
	"time"

	"github.com/termclash/termclash/internal/model"
)

const (
	trafficSampleLimit = 60
	trafficMinInterval = 200 * time.Millisecond
)

// trafficIdentity identifies one active runtime so a restart or profile switch
// starts a fresh traffic history. It mirrors the contract exactly:
// core + pid + startedAt unixnano + APIAddr.
type trafficIdentity struct {
	core      model.CoreType
	pid       int
	startedAt int64
	apiAddr   string
}

func trafficIdentityOf(a model.ActiveRuntime) trafficIdentity {
	return trafficIdentity{
		core:      a.Core,
		pid:       a.PID,
		startedAt: a.StartedAt.UnixNano(),
		apiAddr:   a.APIAddr,
	}
}

// trafficTracker turns cumulative connection totals from GET /connections into
// bytes/sec samples. It only remembers the runtime it last sampled; a different
// runtime resets history and peaks.
type trafficTracker struct {
	identity trafficIdentity
	started  bool
	lastAt   time.Time
	lastUp   int64
	lastDown int64
	upPeak   int64
	downPeak int64
	samples  []model.TrafficSample
}

func (t *trafficTracker) reset(id trafficIdentity) {
	t.identity = id
	t.started = true
	t.lastAt = time.Time{}
	t.lastUp = 0
	t.lastDown = 0
	t.upPeak = 0
	t.downPeak = 0
	t.samples = t.samples[:0]
}

// sample records one connections snapshot for the active identity at time at
// and returns the resulting monitor. The first sample for an identity records a
// zero-rate point; later samples compute bytes/sec from the total deltas.
func (t *trafficTracker) sample(id trafficIdentity, at time.Time, snap model.ConnectionSnapshot) model.TrafficMonitor {
	if !t.started || t.identity != id {
		t.reset(id)
		t.lastAt = at
		t.lastUp = snap.UploadTotal
		t.lastDown = snap.DownloadTotal
		t.appendSample(model.TrafficSample{Time: at})
		return t.monitor(snap)
	}

	elapsed := at.Sub(t.lastAt)
	if elapsed < trafficMinInterval {
		// Too soon, or the clock moved backwards: keep the previous sample and
		// baseline so a rapid refresh cannot distort the computed rate.
		return t.monitor(snap)
	}
	upDelta := snap.UploadTotal - t.lastUp
	if upDelta < 0 {
		upDelta = 0 // the core reset its counters
	}
	downDelta := snap.DownloadTotal - t.lastDown
	if downDelta < 0 {
		downDelta = 0
	}
	seconds := elapsed.Seconds()
	upSpeed := int64(float64(upDelta) / seconds)
	downSpeed := int64(float64(downDelta) / seconds)
	t.lastAt = at
	t.lastUp = snap.UploadTotal
	t.lastDown = snap.DownloadTotal
	if upSpeed > t.upPeak {
		t.upPeak = upSpeed
	}
	if downSpeed > t.downPeak {
		t.downPeak = downSpeed
	}
	t.appendSample(model.TrafficSample{Time: at, Up: upSpeed, Down: downSpeed})
	return t.monitor(snap)
}

func (t *trafficTracker) appendSample(sample model.TrafficSample) {
	if t.samples == nil {
		t.samples = make([]model.TrafficSample, 0, trafficSampleLimit)
	}
	if len(t.samples) >= trafficSampleLimit {
		copy(t.samples, t.samples[len(t.samples)-trafficSampleLimit+1:])
		t.samples = t.samples[:trafficSampleLimit-1]
	}
	t.samples = append(t.samples, sample)
}

func (t *trafficTracker) monitor(snap model.ConnectionSnapshot) model.TrafficMonitor {
	samples := make([]model.TrafficSample, len(t.samples))
	copy(samples, t.samples)
	monitor := model.TrafficMonitor{
		UpPeak:    t.upPeak,
		DownPeak:  t.downPeak,
		UpTotal:   snap.UploadTotal,
		DownTotal: snap.DownloadTotal,
		Samples:   samples,
	}
	if len(samples) > 0 {
		last := samples[len(samples)-1]
		monitor.Up, monitor.Down = last.Up, last.Down
	}
	return monitor
}
