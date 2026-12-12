package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/metrics"
	"github.com/danieldin95/lightstar/pkg/schema"
)

// guestUsageSnapshot is the sampled guest usage used by /api/instance/usage. It
// is a variable so tests can answer without libvirt.
var guestUsageSnapshot = func() (int64, []metrics.GuestUsage) {
	return metrics.GUESTS.Snapshot()
}

// guestUsageHistoryQuery answers /api/instance/usage/history from the in-memory
// sampler; tests substitute it as well.
var guestUsageHistoryQuery = func(since int64, keep func(string) bool) []metrics.GuestSeries {
	return metrics.GUESTS.Series(since, keep)
}

// guestUsageList is the payload of GET /api/instance/usage.
type guestUsageList struct {
	At       int64                `json:"at"`
	Items    []metrics.GuestUsage `json:"items"`
	Metadata schema.MetaData      `json:"metadata"`
}

// guestUsageHistory is the payload of GET /api/instance/usage/history: one
// series per guest for the last hour, plus the newest sample of each guest.
type guestUsageHistory struct {
	At     int64                 `json:"at"`
	Range  string                `json:"range"`
	Start  int64                 `json:"start"`
	End    int64                 `json:"end"`
	Step   int                   `json:"step"`
	Guests int                   `json:"guests"`
	Cores  uint                  `json:"cores"`
	Series []metrics.GuestSeries `json:"series"`
}

// Usage returns the CPU, memory and disk usage sampled for every guest the
// signed-in user can see, busiest first. The background sampler is the only
// writer, so a request never talks to libvirt.
func (ins Instance) Usage(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	at, all := guestUsageSnapshot()
	items := make([]metrics.GuestUsage, 0, len(all))
	for _, item := range all {
		// The instance list grants access by UUID or by name; pass both so a
		// UUID assignment shows up in the monitoring cards too.
		if CanAccessInstance(&user, "", item.UUID, item.Name) {
			items = append(items, item)
		}
	}
	list := guestUsageList{At: at, Items: items}
	list.Metadata.Size = len(items)
	list.Metadata.Total = len(items)
	ResponseJson(w, list)
}

// UsageHistory returns the last hour of CPU and disk usage for every guest the
// signed-in user can see, one series per guest. The series are kept in memory
// by the sampler, so the request never talks to libvirt.
func (ins Instance) UsageHistory(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	rng := strings.TrimSpace(r.URL.Query().Get("range"))
	if rng == "" {
		rng = metrics.GuestRange1h
	}
	if rng != metrics.GuestRange1h {
		ErrorJson(w, http.StatusBadRequest, "invalid range",
			fmt.Sprintf("range must be %s", metrics.GuestRange1h))
		return
	}
	end := time.Now().Unix()
	start := end - int64(metrics.GuestHistoryWindow.Seconds())
	// The sampler keeps the UUID with each series but its keep callback is
	// name-based; build the name -> UUID map from the newest samples so
	// UUID assignments are honoured for the history chart as well.
	_, samples := guestUsageSnapshot()
	uuids := make(map[string]string, len(samples))
	for _, sample := range samples {
		if sample.UUID != "" {
			uuids[sample.Name] = sample.UUID
		}
	}
	series := guestUsageHistoryQuery(start, func(name string) bool {
		return CanAccessInstance(&user, "", uuids[name], name)
	})
	if series == nil {
		series = []metrics.GuestSeries{}
	}
	at, cores := int64(0), uint(0)
	for _, item := range series {
		cores += item.VCPU
		if item.At > at {
			at = item.At
		}
	}
	ResponseJson(w, guestUsageHistory{
		At:     at,
		Range:  rng,
		Start:  start,
		End:    end,
		Step:   int(metrics.Interval.Seconds()),
		Guests: len(series),
		Cores:  cores,
		Series: series,
	})
}
