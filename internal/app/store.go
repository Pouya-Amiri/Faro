package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// maxStateFile bounds a state file; real ones are a few kilobytes.
const maxStateFile = 4 << 20

// SetStateDirectory chooses the folder where this device keeps what Faro
// remembers between runs, such as the rooms it hosted. Without one, nothing
// is remembered.
func (s *Service) SetStateDirectory(directory string) {
	s.stateMu.Lock()
	s.stateDir = directory
	s.stateMu.Unlock()
}

// loadState reads the JSON state file name into value. A missing or damaged
// file leaves value as it was.
func (s *Service) loadState(name string, value any) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.stateDir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(s.stateDir, name))
	if err != nil || len(data) > maxStateFile {
		return
	}
	_ = json.Unmarshal(data, value)
}

// updateState reads the state file name into a value of type T, lets change
// edit it, and writes it back; the file is readable by this user only, since
// state can hold room secrets. Reading and writing are one step, so
// concurrent updates cannot lose each other's changes.
func updateState[T any](s *Service, name string, change func(*T)) error {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.stateDir == "" {
		return nil
	}
	path := filepath.Join(s.stateDir, name)
	var value T
	if data, err := os.ReadFile(path); err == nil && len(data) <= maxStateFile {
		_ = json.Unmarshal(data, &value)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	change(&value)
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.stateDir, 0o700); err != nil {
		return err
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}
