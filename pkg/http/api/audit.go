package api

import (
	"encoding/csv"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
	"github.com/danieldin95/lightstar/pkg/service"
	"github.com/gorilla/mux"
)

// Audit exposes the audit trail built from operator history.
//
// The zero value is the node dashboard's audit API: guests may read the rail for
// their own records and the meta/export views stay administrator-only. Manager
// is set by the PolarStar listener, which reads its own trail and carries the
// targeted cluster node per record. Administrators read everything; a manager
// guest password session reads only its own records (including its scoped meta
// and CSV export), while guest-owned tokens stay denied.
type Audit struct {
	Manager bool
}

func (a Audit) Router(router *mux.Router) {
	router.HandleFunc("/api/audit", a.Get).Methods("GET")
	router.HandleFunc("/api/audit/meta", a.Meta).Methods("GET")
	router.HandleFunc("/api/audit/export", a.Export).Methods("GET")
}

// begin marks a manager audit response as user-scoped and uncacheable, matching
// the cluster API's Cache-Control policy. Node responses keep their historical
// headers.
func (a Audit) begin(w http.ResponseWriter) {
	if a.Manager {
		w.Header().Set("Cache-Control", "no-store")
	}
}

// auditUser authenticates an audit read. The node surface keeps its historical
// plain errors and lets every signed-in account read (guests are narrowed to
// their own records by Get). The manager surface uses the manager API error
// envelope; administrators and manager guest password sessions may read, and
// guest sessions are scoped to their own records by the callers.
func (a Audit) auditUser(w http.ResponseWriter, r *http.Request) (schema.User, bool) {
	user, ok := GetUser(r)
	if !ok {
		if a.Manager {
			ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		} else {
			http.Error(w, "Authorization Required", http.StatusUnauthorized)
		}
		return schema.User{}, false
	}
	if a.Manager && !IsAdmin(user) && !isManagerGuestSession(user) {
		ErrorJson(w, http.StatusForbidden, "forbidden", "administrator access required")
		return schema.User{}, false
	}
	return user, true
}

// filterError reports an invalid audit filter. The manager surface uses the
// manager API error envelope; the node surface keeps its plain 400 message.
func (a Audit) filterError(w http.ResponseWriter, err error) {
	if a.Manager {
		ErrorJson(w, http.StatusBadRequest, "invalid_filter", "invalid audit filter: "+err.Error())
		return
	}
	http.Error(w, "invalid audit filter: "+err.Error(), http.StatusBadRequest)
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
		Method: strings.TrimSpace(query.Get("method")),
		Result: strings.TrimSpace(query.Get("result")),
		Search: strings.TrimSpace(query.Get("q")),
		Node:   strings.TrimSpace(query.Get("node")),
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
	a.begin(w)
	user, ok := a.auditUser(w, r)
	if !ok {
		return
	}
	filter, err := auditFilter(r)
	if err != nil {
		a.filterError(w, err)
		return
	}
	// Non-administrators read only their own records: node guests and manager
	// guest password sessions both get their selected user filter overwritten.
	if !IsAdmin(user) {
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
	a.begin(w)
	if a.Manager {
		user, ok := a.auditUser(w, r)
		if !ok {
			return
		}
		if !IsAdmin(user) {
			// Guest sessions only get facets derived from their own records;
			// other accounts' names, actions and nodes must not leak.
			users, actions, nodes := auditFacetsForUser(user.Name)
			ResponseJson(w, struct {
				Users   []string `json:"users"`
				Actions []string `json:"actions"`
				Nodes   []string `json:"nodes"`
			}{Users: users, Actions: actions, Nodes: nodes})
			return
		}
		users, actions, nodes := service.SERVICE.History.Facets()
		ResponseJson(w, struct {
			Users   []string `json:"users"`
			Actions []string `json:"actions"`
			Nodes   []string `json:"nodes"`
		}{Users: users, Actions: actions, Nodes: nodes})
		return
	}
	// The node dashboard's meta view keeps its historical administrator-only
	// access and response shape.
	if !userAdmin(w, r) {
		return
	}
	users, actions, _ := service.SERVICE.History.Facets()
	ResponseJson(w, struct {
		Users   []string `json:"users"`
		Actions []string `json:"actions"`
	}{Users: users, Actions: actions})
}

// auditFacetsForUser derives the user/action/node filter values from one
// account's own records. Used by the manager's guest audit view so the meta
// endpoint cannot enumerate other accounts or their resources.
func auditFacetsForUser(user string) (users, actions, nodes []string) {
	records, _ := service.SERVICE.History.Query(service.HistoryFilter{User: user, Limit: -1})
	uniqueActions := make(map[string]struct{})
	uniqueNodes := make(map[string]struct{})
	for _, record := range records {
		if record.Action != "" {
			uniqueActions[record.Action] = struct{}{}
		}
		if record.Node != "" {
			uniqueNodes[record.Node] = struct{}{}
		}
	}
	actions = make([]string, 0, len(uniqueActions))
	for key := range uniqueActions {
		actions = append(actions, key)
	}
	nodes = make([]string, 0, len(uniqueNodes))
	for key := range uniqueNodes {
		nodes = append(nodes, key)
	}
	sort.Strings(actions)
	sort.Strings(nodes)
	if user != "" {
		users = []string{user}
	}
	return users, actions, nodes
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

func (a Audit) exportRows(records []schema.History) [][]string {
	rows := make([][]string, 0, len(records)+1)
	if a.Manager {
		rows = append(rows, []string{"Date", "User", "Action", "Method", "URL", "Target", "Node", "RequestId", "Status", "Result", "Client"})
	} else {
		rows = append(rows, []string{"Date", "User", "Action", "Method", "URL", "Target", "Status", "Result", "Client"})
	}
	for _, record := range records {
		row := []string{
			csvSafe(record.Date),
			csvSafe(record.User),
			csvSafe(record.Action),
			csvSafe(record.Method),
			csvSafe(record.Url),
			csvSafe(record.Target),
		}
		if a.Manager {
			// Node and RequestId are the manager-only correlation columns; every
			// string field passes through csvSafe.
			row = append(row, csvSafe(record.Node), csvSafe(record.RequestId))
		}
		row = append(row, strconv.Itoa(record.Status), csvSafe(record.Result), csvSafe(record.Client))
		rows = append(rows, row)
	}
	return rows
}

func (a Audit) Export(w http.ResponseWriter, r *http.Request) {
	a.begin(w)
	user, ok := a.auditUser(w, r)
	if !ok {
		return
	}
	if !a.Manager && !IsAdmin(user) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	filter, err := auditFilter(r)
	if err != nil {
		a.filterError(w, err)
		return
	}
	if !IsAdmin(user) {
		// Manager guest password sessions export only their own records; the
		// node surface has already returned above for non-administrators.
		filter.User = user.Name
	}
	filter.Limit = -1
	filter.Offset = 0
	records, _ := service.SERVICE.History.Query(filter)

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="audit-`+time.Now().Format("20060102-150405")+`.csv"`)
	writer := csv.NewWriter(w)
	for _, row := range a.exportRows(records) {
		_ = writer.Write(row)
	}
	writer.Flush()
}
