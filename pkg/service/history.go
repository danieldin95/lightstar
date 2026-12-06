package service

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
)

// maxHistoryEntries bounds history.json. Audit records are append-only from
// the API, so the oldest entries are dropped once the bound is reached.
const maxHistoryEntries = 20000

type History struct {
	Lock    sync.RWMutex
	File    string
	History []*schema.History `json:"history"`

	dirty bool
}

func (h *History) Save() error {
	h.Lock.Lock()
	defer h.Lock.Unlock()
	if !h.dirty || h.File == "" {
		return nil
	}
	// History carries user and client information; keep the file owner-only.
	if err := savePrivateJSON(h.File, h.History); err != nil {
		return err
	}
	h.dirty = false
	return nil
}

func (h *History) Load(file string) error {
	h.Lock.Lock()
	defer h.Lock.Unlock()
	h.File = file
	h.History = nil
	h.dirty = false
	data, err := os.ReadFile(file)
	if err != nil {
		// A fresh installation has no history yet.
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := json.Unmarshal(data, &h.History); err != nil {
		h.History = nil
		return err
	}
	return nil
}

func (h *History) Add(obj *schema.History) {
	if obj == nil {
		return
	}
	h.Lock.Lock()
	defer h.Lock.Unlock()
	h.History = append(h.History, obj)
	if len(h.History) > maxHistoryEntries {
		h.History = append([]*schema.History(nil), h.History[len(h.History)-maxHistoryEntries:]...)
	}
	h.dirty = true
}

func (h *History) List(user string) <-chan *schema.History {
	c := make(chan *schema.History, 128)
	go func() {
		h.Lock.RLock()
		defer h.Lock.RUnlock()

		for _, h := range h.History {
			if user == "" || user == h.User {
				c <- h
			}
		}
		c <- nil //Finish channel by nil.
	}()
	return c
}

// HistoryFilter selects audit records. Zero values mean "no filter"; a
// negative Limit returns every match (used by the CSV export).
type HistoryFilter struct {
	User        string
	Action      string
	Node        string // "localhost" is treated as the local node
	Method      string
	Result      string
	Search      string
	StatusClass int // 2, 3, 4 or 5; 0 means any
	From        time.Time
	To          time.Time
	Limit       int
	Offset      int
}

func (f HistoryFilter) matches(record *schema.History) bool {
	if record == nil {
		return false
	}
	if f.User != "" && record.User != f.User {
		return false
	}
	if f.Action != "" && record.Action != f.Action {
		return false
	}
	if f.Node != "" {
		node := f.Node
		if node == "localhost" {
			node = ""
		}
		if record.Node != node {
			return false
		}
	}
	if f.Method != "" && !strings.EqualFold(record.Method, f.Method) {
		return false
	}
	if f.StatusClass != 0 && record.Status/100 != f.StatusClass {
		return false
	}
	if f.Result != "" && !strings.Contains(strings.ToLower(record.Result), strings.ToLower(f.Result)) {
		return false
	}
	if !f.From.IsZero() || !f.To.IsZero() {
		date, err := time.Parse(time.RFC3339, record.Date)
		if err != nil {
			return false
		}
		if !f.From.IsZero() && date.Before(f.From) {
			return false
		}
		if !f.To.IsZero() && date.After(f.To) {
			return false
		}
	}
	if f.Search != "" {
		haystack := strings.ToLower(strings.Join([]string{
			record.User, record.Action, record.Node, record.Method,
			record.Url, record.Target, record.Result, record.Client,
		}, " "))
		if !strings.Contains(haystack, strings.ToLower(f.Search)) {
			return false
		}
	}
	return true
}

// Query returns matching records newest first and the total match count before
// paging.
func (h *History) Query(filter HistoryFilter) ([]schema.History, int) {
	h.Lock.RLock()
	defer h.Lock.RUnlock()

	matched := make([]schema.History, 0, 64)
	for i := len(h.History) - 1; i >= 0; i-- {
		record := h.History[i]
		if filter.matches(record) {
			matched = append(matched, *record)
		}
	}
	total := len(matched)
	if filter.Limit < 0 {
		return matched, total
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		return []schema.History{}, total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return matched[offset:end], total
}

// Facets returns the distinct filter values currently present in the audit
// log. The local node is reported as "localhost".
func (h *History) Facets() (users, actions, nodes []string) {
	h.Lock.RLock()
	defer h.Lock.RUnlock()

	uniqueUsers := make(map[string]struct{})
	uniqueActions := make(map[string]struct{})
	uniqueNodes := make(map[string]struct{})
	for _, record := range h.History {
		if record == nil {
			continue
		}
		if record.User != "" {
			uniqueUsers[record.User] = struct{}{}
		}
		if record.Action != "" {
			uniqueActions[record.Action] = struct{}{}
		}
		node := record.Node
		if node == "" {
			node = "localhost"
		}
		uniqueNodes[node] = struct{}{}
	}
	return sortedKeys(uniqueUsers), sortedKeys(uniqueActions), sortedKeys(uniqueNodes)
}

func sortedKeys(values map[string]struct{}) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
