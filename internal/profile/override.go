package profile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/termclash/termclash/internal/apperr"
	"github.com/termclash/termclash/internal/fsutil"
	"github.com/termclash/termclash/internal/model"
	"gopkg.in/yaml.v3"
	"io"
	"os"
	"path/filepath"
)

func (m *Manager) overridePath(p model.Profile) string {
	return filepath.Join(m.profileDir(p.ID), "override."+p.CoreType.ConfigExtension())
}

// Revision changes on atomic replacement, even if a subscription is restored.
func (m *Manager) Revision(p model.Profile) int64 {
	var v int64
	for _, path := range []string{m.ConfigPath(p), m.overridePath(p)} {
		if info, err := os.Stat(path); err == nil {
			v ^= info.ModTime().UnixNano()
		}
	}
	return v
}

// Apply a declarative patch: maps merge, arrays replace, null removes a key.
func merge(base, patch map[string]any) {
	for k, v := range patch {
		if v == nil {
			delete(base, k)
			continue
		}
		if sub, ok := v.(map[string]any); ok {
			obj, _ := base[k].(map[string]any)
			if obj == nil {
				obj = map[string]any{}
			}
			merge(obj, sub)
			base[k] = obj
		} else {
			base[k] = v
		}
	}
}

func overlay(core model.CoreType, source, patch []byte) ([]byte, error) {
	if len(patch) == 0 {
		return source, nil
	}
	bad := apperr.New(apperr.CodeValidationFailed, "override and profile must be single mapping documents in the core format")
	var config, changes map[string]any
	for _, entry := range []struct {
		data []byte
		out  *map[string]any
	}{{source, &config}, {patch, &changes}} {
		var dec interface{ Decode(any) error }
		if core == model.CoreMihomo {
			dec = yaml.NewDecoder(bytes.NewReader(entry.data))
		} else {
			d := json.NewDecoder(bytes.NewReader(entry.data))
			d.UseNumber()
			dec = d
		}
		var extra any
		if dec.Decode(entry.out) != nil || *entry.out == nil || dec.Decode(&extra) != io.EOF {
			return nil, bad
		}
	}
	if core == model.CoreMihomo {
		if rules, ok := changes["prepend-rules"]; ok {
			head, ok := rules.([]any)
			if !ok {
				return nil, bad
			}
			old, _ := config["rules"].([]any)
			if _, conflict := changes["rules"]; conflict {
				return nil, bad
			}
			changes["rules"] = append(head, old...)
			delete(changes, "prepend-rules")
		}
	}
	merge(config, changes)
	if core == model.CoreMihomo {
		return yaml.Marshal(config)
	}
	return json.Marshal(config)
}

func (m *Manager) Effective(p model.Profile) ([]byte, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	src, err := os.ReadFile(m.ConfigPath(p))
	if err != nil {
		return nil, 0, err
	}
	patch, err := os.ReadFile(m.overridePath(p))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, 0, err
	}
	data, err := overlay(p.CoreType, src, patch)
	return data, m.Revision(p), err
}

func (m *Manager) SetOverride(ctx context.Context, id string, patch []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.loadMetaLocked(id)
	if err != nil {
		return err
	}
	path := m.overridePath(p)
	if len(patch) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if len(patch) > MaxConfigBytes {
		return apperr.New(apperr.CodeInvalidArgument, "override too large")
	}
	src, err := os.ReadFile(m.ConfigPath(p))
	if err != nil {
		return err
	}
	data, err := overlay(p.CoreType, src, patch)
	if err != nil {
		return err
	}
	candidate := path + ".check." + p.CoreType.ConfigExtension()
	if err = fsutil.WriteFileAtomic(candidate, data, 0600); err != nil {
		return err
	}
	defer os.Remove(candidate)
	if err = m.validateContentLocked(ctx, p.CoreType, candidate); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, patch, 0600)
}
