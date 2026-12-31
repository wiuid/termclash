// Package archive migrates private user data between stopped installations.
// It never copies binaries, service files, logs, live runtimes or API secrets.
package archive

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/termclash/termclash/internal/model"
	"github.com/termclash/termclash/internal/paths"
)

const (
	maxFile  = 16 << 20
	maxTotal = 512 << 20
	format   = "termclash-data-v1"
)

var profileFile = regexp.MustCompile(`^profiles/p_[a-z0-9]{2,38}/(meta\.json|(override|config)\.(yaml|json)|backups/[0-9TZ.-]+-[a-f0-9]+\.(yaml|json))$`)
var invalid = errors.New("invalid or unsupported TermClash backup")

type preferences struct {
	Format        string `json:"format,omitempty"`
	LastProfileID string `json:"last_profile_id,omitempty"`
	SystemProxy   bool   `json:"system_proxy,omitempty"`
}

func Create(p paths.Paths, client, file string) (err error) {
	if _, err := os.Lstat(p.Socket); !os.IsNotExist(err) {
		return errors.New("stop the daemon before creating an offline backup")
	}
	var pref preferences
	buf, err := os.ReadFile(p.StateFile)
	if err == nil {
		var state struct {
			Active *json.RawMessage `json:"active"`
		}
		if json.Unmarshal(buf, &pref) != nil || json.Unmarshal(buf, &state) != nil || state.Active != nil {
			return errors.New("invalid or active daemon state")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	pref.Format = format
	out, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		out.Close()
		if err != nil {
			_ = os.Remove(file)
		}
	}()
	z := zip.NewWriter(out)
	manifest, err := z.Create("manifest.json")
	if err != nil {
		return err
	}
	if err = json.NewEncoder(manifest).Encode(pref); err != nil {
		return err
	}
	total := int64(0)
	outputInfo, err := out.Stat()
	if err != nil {
		return err
	}
	add := func(name, path string) error {
		info, e := os.Lstat(path)
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() || info.Size() > maxFile || os.SameFile(info, outputInfo) {
			return invalid
		}
		total += info.Size()
		if total > maxTotal {
			return invalid
		}
		src, e := os.Open(path)
		if e != nil {
			return e
		}
		defer src.Close()
		dst, e := z.Create(name)
		if e != nil {
			return e
		}
		n, e := io.Copy(dst, io.LimitReader(src, maxFile+1))
		if e != nil {
			return e
		}
		if n != info.Size() {
			return errors.New("source changed during backup")
		}
		return nil
	}
	err = filepath.WalkDir(p.ProfilesDir, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return invalid
		}
		if d.IsDir() {
			return nil
		}
		rel, e := filepath.Rel(p.Root, path)
		if e != nil {
			return e
		}
		name := filepath.ToSlash(rel)
		if !profileFile.MatchString(name) {
			return invalid
		}
		return add(name, path)
	})
	if err != nil {
		return err
	}
	for name, path := range map[string]string{"traffic.json": filepath.Join(p.Root, "traffic.json"), "client/client.json": client} {
		if path != "" {
			if e := add(name, path); e != nil && !os.IsNotExist(e) {
				return e
			}
		}
	}
	if err = z.Close(); err != nil {
		return err
	}
	if err = out.Sync(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	return Restore(file, "")
}

// Restore with an empty destination verifies all entries without extracting.
// Only a new destination is accepted. Archive paths are never interpreted as links.
func Restore(file, dest string) (err error) {
	reader, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer reader.Close()
	if len(reader.File) > 50000 {
		return invalid
	}
	if dest != "" {
		if err = os.Mkdir(dest, 0700); err != nil {
			return err
		}
		defer func() {
			if err != nil {
				_ = os.RemoveAll(dest)
			}
		}()
	}
	seen := map[string]bool{}
	configs := map[string]string{}
	remaining := int64(maxTotal + 4096)
	for _, entry := range reader.File {
		name := entry.Name
		if seen[name] || !entry.Mode().IsRegular() || entry.UncompressedSize64 > maxFile {
			return invalid
		}
		seen[name] = true
		if name != "manifest.json" && name != "client/client.json" && name != "traffic.json" && !profileFile.MatchString(name) {
			return invalid
		}
		stream, e := entry.Open()
		if e != nil {
			return invalid
		}
		data, e := io.ReadAll(io.LimitReader(stream, maxFile+1))
		stream.Close()
		remaining -= int64(len(data))
		if e != nil || len(data) > maxFile || remaining < 0 {
			return invalid
		}
		switch {
		case name == "manifest.json":
			var pref preferences
			if json.Unmarshal(data, &pref) != nil || pref.Format != format {
				return invalid
			}
			pref.Format = ""
			name = "state.json"
			data, _ = json.Marshal(pref)
		case strings.HasSuffix(name, "/meta.json"):
			var meta model.Profile
			if json.Unmarshal(data, &meta) != nil || !meta.CoreType.Valid() || "profiles/"+meta.ID+"/meta.json" != name {
				return invalid
			}
			configs[meta.ID] = "profiles/" + meta.ID + "/config." + meta.CoreType.ConfigExtension()
		case name == "client/client.json" || name == "traffic.json":
			if !json.Valid(data) {
				return invalid
			}
		}
		if dest != "" {
			path := filepath.Join(dest, filepath.FromSlash(name))
			if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return err
			}
			if err = os.WriteFile(path, data, 0600); err != nil {
				return err
			}
		}
	}
	if !seen["manifest.json"] {
		return invalid
	}
	for _, cfg := range configs {
		if !seen[cfg] {
			return fmt.Errorf("%w: profile missing configuration", invalid)
		}
	}
	for name := range seen {
		if strings.HasPrefix(name, "profiles/") && configs[strings.Split(name, "/")[1]] == "" {
			return invalid
		}
	}
	return nil
}
