package autostart

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// progress survives a service restart during partial boot recovery. Successful
// resources must not be restarted again if an operator subsequently stops them.
type progress struct {
	BootID string          `json:"bootId"`
	Done   map[string]bool `json:"done"`
	path   string
}

func loadProgress(confDir, bootID string) (*progress, error) {
	p := &progress{BootID: bootID, Done: make(map[string]bool), path: filepath.Join(confDir, "autostart-progress.json")}
	data, err := os.ReadFile(p.path)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, p); err != nil {
		return nil, err
	}
	if p.BootID != bootID || p.Done == nil {
		p.BootID, p.Done = bootID, make(map[string]bool)
	}
	return p, nil
}

func (p *progress) save() error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p.path), ".autostart-progress-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), p.path)
}

func (p *progress) run(kind, name string, start func() error) error {
	key := kind + "/" + name
	if p.Done[key] {
		return p.save()
	}
	if err := start(); err != nil {
		return err
	}
	p.Done[key] = true
	return p.save()
}

// completeBoot never acknowledges a boot until every dependency and guest
// succeeds. Failed attempts leave both the old boot ID and progress intact.
func completeBoot(commit func() error, stages ...func() error) error {
	for _, stage := range stages {
		if err := stage(); err != nil {
			return err
		}
	}
	return commit()
}
