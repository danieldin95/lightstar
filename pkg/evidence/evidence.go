// Package evidence stores diagnostic bundles: immutable snapshots of the facts
// LightStar can see for one guest (domain XML, console transcript, readiness
// facts and diagnostics). A bundle lives outside the guest directory so it
// survives guest deletion, and every entry is content-addressed with sha256 so
// a read-only facts consumer can verify that what it read is what was captured.
package evidence

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// SchemaVersion identifies the bundle document shape.
const SchemaVersion = "lightstar.bundle/1"

// MaxEntryBytes bounds a single entry; the console tail is already clamped far
// below it, so this only stops accidental large captures.
const MaxEntryBytes int64 = 16 << 20

var (
	// ErrNotFound reports an unknown bundle or entry.
	ErrNotFound = errors.New("bundle not found")
	// ErrInvalidEntry reports an entry name that could escape the bundle dir.
	ErrInvalidEntry = errors.New("invalid bundle entry name")
	// ErrEntryTooLarge reports an entry above MaxEntryBytes.
	ErrEntryTooLarge = errors.New("bundle entry is too large")
)

// Entry describes one captured file.
type Entry struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"` // console | transcript | xml | json | text | screenshot
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	CapturedAt  string `json:"capturedAt"`
}

// Bundle is the manifest of one capture.
type Bundle struct {
	Schema        string   `json:"schema"`
	Id            string   `json:"id"`
	InstanceUUID  string   `json:"instanceUuid"`
	InstanceName  string   `json:"instanceName"`
	Environment   string   `json:"environment,omitempty"`
	Owner         string   `json:"owner,omitempty"`
	SnapshotID    string   `json:"snapshotId,omitempty"`
	SnapshotError string   `json:"snapshotError,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	Notes         []string `json:"notes,omitempty"`
	CreatedAt     string   `json:"createdAt"`
	Entries       []Entry  `json:"entries"`
}

// File is one entry supplied to Create.
type File struct {
	Name        string
	Kind        string
	ContentType string
	Data        []byte
}

// NewBundleID returns a random bundle identifier.
func NewBundleID() string {
	var data [8]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "bnd-" + fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return "bnd-" + hex.EncodeToString(data[:])
}

// Store persists bundles under Root and mirrors their manifests to an index
// file so a restart keeps the evidence library.
type Store struct {
	Lock    sync.Mutex
	Root    string
	File    string
	Max     int
	Bundles map[string]*Bundle
}

var DEFAULT = &Store{Max: 200, Bundles: make(map[string]*Bundle)}

// Init loads the default store from root.
func Init(root string) error {
	store, err := NewStore(root, 200)
	if err != nil {
		return err
	}
	DEFAULT.Lock.Lock()
	defer DEFAULT.Lock.Unlock()
	DEFAULT.Root, DEFAULT.File, DEFAULT.Max = store.Root, store.File, store.Max
	DEFAULT.Bundles = store.Bundles
	return nil
}

// NewStore opens (or creates) a bundle store rooted at root.
func NewStore(root string, max int) (*Store, error) {
	store := &Store{Root: root, Max: max, Bundles: make(map[string]*Bundle)}
	if store.Max <= 0 {
		store.Max = 200
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	store.File = filepath.Join(root, "index.json")
	data, err := os.ReadFile(store.File)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &store.Bundles); err != nil {
			// A corrupt index must not take the facts API down; start empty but
			// keep the bundle directories for manual recovery.
			store.Bundles = make(map[string]*Bundle)
		}
	case os.IsNotExist(err):
	case err != nil:
		return nil, err
	}
	if store.Bundles == nil {
		store.Bundles = make(map[string]*Bundle)
	}
	return store, nil
}

// Reset clears the default store (tests).
func Reset() {
	DEFAULT.Lock.Lock()
	defer DEFAULT.Lock.Unlock()
	DEFAULT.Root, DEFAULT.File = "", ""
	DEFAULT.Bundles = make(map[string]*Bundle)
}

// validBundleID keeps a bundle id a single path component.
func validBundleID(id string) bool {
	if id == "" || id == "." || id == ".." {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// validEntryName accepts a flat file name: no separators, no dot files.
func validEntryName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// Create writes the supplied files and records the bundle. A bundle id and
// creation time are assigned when absent. A failure leaves no partial bundle.
func (s *Store) Create(bundle Bundle, files []File) (Bundle, error) {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	if s.Root == "" {
		return Bundle{}, errors.New("bundle store is not initialized")
	}
	if bundle.Id == "" {
		bundle.Id = NewBundleID()
	}
	if !validBundleID(bundle.Id) {
		return Bundle{}, fmt.Errorf("%w: %q", ErrInvalidEntry, bundle.Id)
	}
	if _, exists := s.Bundles[bundle.Id]; exists {
		return Bundle{}, fmt.Errorf("bundle %s already exists", bundle.Id)
	}
	if bundle.CreatedAt == "" {
		bundle.CreatedAt = time.Now().Format(time.RFC3339)
	}
	bundle.Schema = SchemaVersion
	dir := filepath.Join(s.Root, bundle.Id)
	if _, err := os.Stat(dir); err == nil {
		// Never overwrite an existing capture directory; a missing index entry
		// must be recovered by hand, not silently replaced.
		return Bundle{}, fmt.Errorf("bundle %s already exists on disk", bundle.Id)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Bundle{}, err
	}
	entries := make([]Entry, 0, len(files))
	for _, file := range files {
		if !validEntryName(file.Name) {
			_ = os.RemoveAll(dir)
			return Bundle{}, fmt.Errorf("%w: %q", ErrInvalidEntry, file.Name)
		}
		if int64(len(file.Data)) > MaxEntryBytes {
			_ = os.RemoveAll(dir)
			return Bundle{}, fmt.Errorf("%w: %s", ErrEntryTooLarge, file.Name)
		}
		sum := sha256.Sum256(file.Data)
		kind := file.Kind
		if kind == "" {
			kind = "text"
		}
		contentType := file.ContentType
		if contentType == "" {
			contentType = "text/plain; charset=utf-8"
		}
		if err := writeFile(filepath.Join(dir, file.Name), file.Data); err != nil {
			_ = os.RemoveAll(dir)
			return Bundle{}, err
		}
		entries = append(entries, Entry{
			Name:        file.Name,
			Kind:        kind,
			ContentType: contentType,
			Size:        int64(len(file.Data)),
			SHA256:      hex.EncodeToString(sum[:]),
			CapturedAt:  bundle.CreatedAt,
		})
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	bundle.Entries = entries
	if err := writeManifest(filepath.Join(dir, "manifest.json"), bundle); err != nil {
		_ = os.RemoveAll(dir)
		return Bundle{}, err
	}
	s.Bundles[bundle.Id] = &bundle
	if err := s.saveLocked(); err != nil {
		delete(s.Bundles, bundle.Id)
		_ = os.RemoveAll(dir)
		return Bundle{}, err
	}
	s.pruneLocked()
	return bundle, nil
}

func writeFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func writeManifest(path string, bundle Bundle) error {
	data, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(data, '\n'))
}

// Get returns one bundle manifest.
func (s *Store) Get(id string) (Bundle, bool) {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	bundle := s.Bundles[id]
	if bundle == nil {
		return Bundle{}, false
	}
	copy := *bundle
	copy.Entries = append([]Entry(nil), bundle.Entries...)
	return copy, true
}

// List returns bundles, newest first. An empty instance keeps every bundle.
func (s *Store) List(instanceUUID string) []Bundle {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	items := make([]Bundle, 0, len(s.Bundles))
	for _, bundle := range s.Bundles {
		if instanceUUID != "" && !strings.EqualFold(bundle.InstanceUUID, instanceUUID) {
			continue
		}
		copy := *bundle
		copy.Entries = append([]Entry(nil), bundle.Entries...)
		items = append(items, copy)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].CreatedAt == items[j].CreatedAt {
			return items[i].Id > items[j].Id
		}
		return items[i].CreatedAt > items[j].CreatedAt
	})
	return items
}

// Open resolves one entry for download. It only accepts names that exist in
// the bundle manifest, so a caller cannot walk the store directory.
func (s *Store) Open(id, name string) (string, Entry, error) {
	if !validBundleID(id) {
		return "", Entry{}, ErrNotFound
	}
	if !validEntryName(name) {
		return "", Entry{}, ErrNotFound
	}
	bundle, ok := s.Get(id)
	if !ok {
		return "", Entry{}, ErrNotFound
	}
	for _, entry := range bundle.Entries {
		if entry.Name != name {
			continue
		}
		path := filepath.Join(s.Root, bundle.Id, entry.Name)
		return path, entry, nil
	}
	return "", Entry{}, ErrNotFound
}

// Copy writes one entry to w without loading it all into memory.
func (s *Store) Copy(id, name string, w io.Writer) (Entry, error) {
	path, entry, err := s.Open(id, name)
	if err != nil {
		return Entry{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return Entry{}, err
	}
	defer file.Close()
	_, err = io.Copy(w, file)
	return entry, err
}

// Delete removes a bundle and its files.
func (s *Store) Delete(id string) error {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	if _, ok := s.Bundles[id]; !ok {
		return ErrNotFound
	}
	delete(s.Bundles, id)
	_ = os.RemoveAll(filepath.Join(s.Root, id))
	return s.saveLocked()
}

// pruneLocked keeps the newest Max bundles.
func (s *Store) pruneLocked() {
	if len(s.Bundles) <= s.Max {
		return
	}
	items := make([]Bundle, 0, len(s.Bundles))
	for _, bundle := range s.Bundles {
		items = append(items, *bundle)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].CreatedAt > items[j].CreatedAt })
	for _, bundle := range items[s.Max:] {
		delete(s.Bundles, bundle.Id)
		_ = os.RemoveAll(filepath.Join(s.Root, bundle.Id))
	}
	_ = s.saveLocked()
}

func (s *Store) saveLocked() error {
	if s.File == "" {
		return nil
	}
	data, err := json.MarshalIndent(s.Bundles, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(s.File), ".bundles-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), s.File)
}

// Package-level helpers on the default store.

func Create(bundle Bundle, files []File) (Bundle, error) { return DEFAULT.Create(bundle, files) }

func Get(id string) (Bundle, bool) { return DEFAULT.Get(id) }

func List(instanceUUID string) []Bundle { return DEFAULT.List(instanceUUID) }

func Open(id, name string) (string, Entry, error) { return DEFAULT.Open(id, name) }

func Delete(id string) error { return DEFAULT.Delete(id) }
