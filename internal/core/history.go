package core

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/fsutil"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type totals struct{ Up, Down int64 }
type ledger struct {
	Started  time.Time
	Previous totals
	Days     map[string]totals
}

func (l *ledger) add(now, started time.Time, total totals) {
	if l.Days == nil {
		l.Days = map[string]totals{}
	}
	if !started.Equal(l.Started) {
		l.Started = started
		l.Previous = totals{}
	}
	day := now.UTC().Format(time.DateOnly)
	v := l.Days[day]
	if total.Up < l.Previous.Up {
		l.Previous.Up = 0
	}
	if total.Down < l.Previous.Down {
		l.Previous.Down = 0
	}
	v.Up += total.Up - l.Previous.Up
	v.Down += total.Down - l.Previous.Down
	l.Days[day] = v
	l.Previous = total
	cutoff := now.UTC().AddDate(0, 0, -365).Format(time.DateOnly)
	for k := range l.Days {
		if k < cutoff {
			delete(l.Days, k)
		}
	}
}
func (m *Manager) history(ctx context.Context, period string) ([]string, error) {
	if period != "" && period != "day" && period != "week" && period != "month" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "expected day, week or month")
	}
	m.historyMu.Lock()
	defer m.historyMu.Unlock()
	path := filepath.Join(m.p.Root, "traffic.json")
	var l ledger
	data, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(data, &l); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if a := m.ActiveInfo(); a != nil {
		snap, err := m.Connections(ctx)
		if b := m.ActiveInfo(); err == nil && b != nil && a.StartedAt.Equal(b.StartedAt) {
			l.add(m.now(), a.StartedAt, totals{snap.UploadTotal, snap.DownloadTotal})
			next, err := json.Marshal(l)
			if err != nil {
				return nil, err
			}
			if string(data) != string(next) {
				if err = fsutil.WriteFileAtomic(path, next, 0600); err != nil {
					return nil, err
				}
			}
		}
	}
	sums := map[string]totals{}
	for k, v := range l.Days {
		t, e := time.Parse(time.DateOnly, k)
		if e != nil {
			continue
		}
		if period == "month" {
			k = k[:7]
		} else if period == "week" {
			y, w := t.ISOWeek()
			k = fmt.Sprintf("%04d-W%02d", y, w)
		}
		s := sums[k]
		s.Up += v.Up
		s.Down += v.Down
		sums[k] = s
	}
	rows := []string{}
	for k, s := range sums {
		rows = append(rows, fmt.Sprintf("%s  ↑ %d B  ↓ %d B", k, s.Up, s.Down))
	}
	sort.Sort(sort.Reverse(sort.StringSlice(rows)))
	return rows, nil
}
func (m *Manager) TrackTraffic(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if m.ActiveInfo() != nil {
				c, cancel := context.WithTimeout(ctx, 8*time.Second)
				_, err := m.history(c, "day")
				cancel()
				if err != nil {
					m.logger.Warn("could not update traffic history")
				}
			}
		}
	}
}
