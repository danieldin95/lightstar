package api

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// Audit exposes the administrator audit trail built from operator history.
type Audit struct {
}

func (a Audit) Router(router *mux.Router) {
	router.HandleFunc("/api/audit", a.Get).Methods("GET")
	router.HandleFunc("/api/audit/meta", a.Meta).Methods("GET")
	router.HandleFunc("/api/audit/export", a.Export).Methods("GET")
}

// parseAuditTime accepts RFC3339, date-time without a zone, and a plain date.
// Date-only values are interpreted in the server's local time zone.
func parseAuditTime(value string, endOfDay bool) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
		var (
			t   time.Time
			err error
		)
		if layout == time.RFC3339 {
			t, err = time.Parse(layout, value)
		} else {
			t, err = time.ParseInLocation(layout, value, time.Local)
		}
		if err != nil {
			continue
		}
		if layout == "2006-01-02" && endOfDay {
			t = t.AddDate(0, 0, 1).Add(-time.Nanosecond)
		}
		return t, nil
	}
	return time.Time{}, &time.ParseError{Layout: time.RFC3339, Value: value, Message: "unsupported audit time"}
}

func auditFilter(r *http.Request) (service.HistoryFilter, error) {
	query := r.URL.Query()
	filter := service.HistoryFilter{
		User:   strings.TrimSpace(query.Get("user")),
		Action: strings.TrimSpace(query.Get("action")),
		Node:   strings.TrimSpace(query.Get("node")),
		Method: strings.TrimSpace(query.Get("method")),
		Result: strings.TrimSpace(query.Get("result")),
		Search: strings.TrimSpace(query.Get("q")),
		Limit:  50,
	}
	if value := strings.TrimSpace(query.Get("statusClass")); value != "" {
		class, err := strconv.Atoi(value)
		if err != nil || class < 1 || class > 5 {
			return filter, &strconv.NumError{Func: "statusClass", Num: value, Err: strconv.ErrSyntax}
		}
		filter.StatusClass = class
	}
	if value := strings.TrimSpace(query.Get("limit")); value != "" {
		limit, err := strconv.Atoi(value)
		if err != nil || limit <= 0 {
			return filter, &strconv.NumError{Func: "limit", Num: value, Err: strconv.ErrSyntax}
		}
		if limit > 500 {
			limit = 500
		}
		filter.Limit = limit
	}
	if value := strings.TrimSpace(query.Get("offset")); value != "" {
		offset, err := strconv.Atoi(value)
		if err != nil || offset < 0 {
			return filter, &strconv.NumError{Func: "offset", Num: value, Err: strconv.ErrSyntax}
		}
		filter.Offset = offset
	}
	from, err := parseAuditTime(query.Get("from"), false)
	if err != nil {
		return filter, err
	}
	to, err := parseAuditTime(query.Get("to"), true)
	if err != nil {
		return filter, err
	}
	filter.From, filter.To = from, to
	return filter, nil
}

func (a Audit) Get(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		http.Error(w, "Authorization Required", http.StatusUnauthorized)
		return
	}
	filter, err := auditFilter(r)
	if err != nil {
		http.Error(w, "invalid audit filter: "+err.Error(), http.StatusBadRequest)
		return
	}
	// Guests may read the audit rail for their own records only; the full
	// filter set stays with administrators.
	if user.Type != "admin" {
		filter.User = user.Name
	}
	items, total := service.SERVICE.History.Query(filter)
	list := schema.ListHistory{Items: items}
	list.Metadata.Size = len(items)
	list.Metadata.Total = total
	list.Metadata.Offset = filter.Offset
	ResponseJson(w, list)
}

func (a Audit) Meta(w http.ResponseWriter, r *http.Request) {
	if !userAdmin(w, r) {
		return
	}
	users, actions, nodes := service.SERVICE.History.Facets()
	ResponseJson(w, struct {
		Users   []string `json:"users"`
		Actions []string `json:"actions"`
		Nodes   []string `json:"nodes"`
	}{Users: users, Actions: actions, Nodes: nodes})
}

func csvSafe(value string) string {
	if value == "" {
		return value
	}
	// Prevent spreadsheet formula injection in exported audit records.
	switch value[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + value
	}
	return value
}

func (a Audit) Export(w http.ResponseWriter, r *http.Request) {
	if !userAdmin(w, r) {
		return
	}
	filter, err := auditFilter(r)
	if err != nil {
		http.Error(w, "invalid audit filter: "+err.Error(), http.StatusBadRequest)
		return
	}
	filter.Limit = -1
	filter.Offset = 0
	records, _ := service.SERVICE.History.Query(filter)

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="audit-`+time.Now().Format("20060102-150405")+`.csv"`)
	writer := csv.NewWriter(w)
	_ = writer.Write([]string{"Date", "User", "Action", "Node", "Method", "URL", "Target", "Status", "Result", "Client"})
	for _, record := range records {
		node := record.Node
		if node == "" {
			node = "localhost"
		}
		_ = writer.Write([]string{
			csvSafe(record.Date),
			csvSafe(record.User),
			csvSafe(record.Action),
			csvSafe(node),
			csvSafe(record.Method),
			csvSafe(record.Url),
			csvSafe(record.Target),
			strconv.Itoa(record.Status),
			csvSafe(record.Result),
			csvSafe(record.Client),
		})
	}
	writer.Flush()
}
