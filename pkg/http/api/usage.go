package api

import (
	"net/http"

	"github.com/danieldin95/lightstar/pkg/metrics"
	"github.com/danieldin95/lightstar/pkg/schema"
)

// guestUsageSnapshot is the sampled guest usage used by /api/instance/usage. It
// is a variable so tests can answer without libvirt.
var guestUsageSnapshot = func() (int64, []metrics.GuestUsage) {
	return metrics.GUESTS.Snapshot()
}

// guestUsageList is the payload of GET /api/instance/usage.
type guestUsageList struct {
	At       int64                `json:"at"`
	Items    []metrics.GuestUsage `json:"items"`
	Metadata schema.MetaData      `json:"metadata"`
}

// Usage returns the CPU and memory usage sampled for every guest the signed-in
// user can see, busiest first. The background sampler is the only writer, so a
// request never talks to libvirt.
func (ins Instance) Usage(w http.ResponseWriter, r *http.Request) {
	user, ok := GetUser(r)
	if !ok {
		ErrorJson(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	at, all := guestUsageSnapshot()
	items := make([]metrics.GuestUsage, 0, len(all))
	for _, item := range all {
		if CanAccessInstance(&user, "", "", item.Name) {
			items = append(items, item)
		}
	}
	list := guestUsageList{At: at, Items: items}
	list.Metadata.Size = len(items)
	list.Metadata.Total = len(items)
	ResponseJson(w, list)
}
