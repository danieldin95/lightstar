package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danieldin95/lightstar/pkg/event"
)

// streamEvents opens the SSE endpoint with an optional Last-Event-ID and
// returns the replay written before the stream went idle.
func streamEvents(t *testing.T, password, lastEventID string) *httptest.ResponseRecorder {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "http://lightstar/api/v1/events", nil).WithContext(ctx)
	req.SetBasicAuth("admin", password)
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		v1Router().ServeHTTP(recorder, req)
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("event stream did not stop after cancel")
	}
	return recorder
}

func TestV1EventsResumeFromWatermark(t *testing.T) {
	password := automationFixture(t)
	event.Publish(event.Event{Type: "a"})
	event.Publish(event.Event{Type: "b"})
	event.Publish(event.Event{Type: "c"})
	recent := event.Recent(10)
	if len(recent) != 3 {
		t.Fatalf("events = %+v", recent)
	}
	if recent[0].Id == "" || recent[0].Seq == 0 {
		t.Fatalf("event has no watermark: %+v", recent[0])
	}

	recorder := streamEvents(t, password, recent[0].Id)
	body := recorder.Body.String()
	if recorder.Code != http.StatusOK {
		t.Fatalf("stream = %d: %s", recorder.Code, body)
	}
	if strings.Contains(body, `"type":"a"`) {
		t.Fatalf("resume replayed an event the client already saw: %s", body)
	}
	if !strings.Contains(body, `"type":"b"`) || !strings.Contains(body, `"type":"c"`) {
		t.Fatalf("resume missed later events: %s", body)
	}
	if !strings.Contains(body, "id: "+recent[1].Id+"\n") {
		t.Fatalf("SSE frame has no id line: %s", body)
	}
	if recorder.Header().Get("X-LightStar-Event-Id") != recent[2].Id {
		t.Fatalf("watermark header = %q", recorder.Header().Get("X-LightStar-Event-Id"))
	}
}

func TestV1EventsUnknownWatermarkResets(t *testing.T) {
	password := automationFixture(t)
	event.Publish(event.Event{Type: "a"})

	recorder := streamEvents(t, password, "e-unknown")
	body := recorder.Body.String()
	if recorder.Code != http.StatusOK {
		t.Fatalf("stream = %d: %s", recorder.Code, body)
	}
	if !strings.Contains(body, `"type":"stream.reset"`) {
		t.Fatalf("unknown watermark did not reset the stream: %s", body)
	}
	if !strings.Contains(body, `"type":"a"`) {
		t.Fatalf("reset did not replay the recent window: %s", body)
	}
}
