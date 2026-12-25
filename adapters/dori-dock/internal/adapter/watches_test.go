package adapter_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sleepycroc/name14/adapters/dori-dock/internal/adapter"
)

var fastTiming = adapter.Timing{Refresh: 10 * time.Millisecond, MinBackoff: time.Millisecond, MaxBackoff: 10 * time.Millisecond}

func TestWatchEventsReachTheDaemonAfterTheirFilesAreImported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.pdf")
	if err := os.WriteFile(path, []byte("report"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := newFakeDock(t)
	fake.answer("messages", fileMessage(path))
	h, watch := startAdapter(t, fake, adapter.DefaultTiming)

	watch.emit(t, readyLine)
	requireJSON(t, receive(t, h.events, "ready"), `{"event":"ready","space":"work","payload":{}}`)

	watch.emit(t, `{"api":1,"event":"something.new"}`)
	watch.emit(t, changedLine)
	requireJSON(t, receive(t, h.events, "thread.changed"),
		`{"event":"thread.changed","space":"work","payload":{"thread":`+threadB+`}}`)
	if got := h.importedPaths(); !slices.Equal(got, []string{path}) {
		t.Errorf("imported %q before the event", got)
	}

	watch.emit(t, doneLine)
	requireJSON(t, receive(t, h.events, "thread.done"),
		`{"event":"thread.done","space":"work","payload":{"thread":`+threadB+`}}`)
}

func TestAChangeIsReportedWhenItsMessagesCannotBeRead(t *testing.T) {
	fake := newFakeDock(t)
	fake.handle("messages", func([]string) reply {
		return reply{1, `{"api":1,"error":{"code":"internal","message":"database is locked"}}`}
	})
	h, watch := startAdapter(t, fake, adapter.DefaultTiming)

	watch.emit(t, changedLine)

	if got := receive(t, h.events, "thread.changed"); got["event"] != "thread.changed" {
		t.Errorf("got %v", got)
	}
}

func TestACrashedWatchIsRestarted(t *testing.T) {
	fake := newFakeDock(t)
	timing := fastTiming
	timing.Refresh = time.Hour
	h, watch := startAdapter(t, fake, timing)

	close(watch.crash)
	restarted := receive(t, fake.watches, "the restarted watch")
	restarted.emit(t, readyLine)

	requireJSON(t, receive(t, h.events, "ready"), `{"event":"ready","space":"work","payload":{}}`)
}

func TestWatchesFollowAddedAndRemovedProfiles(t *testing.T) {
	fake := newFakeDock(t)
	_, work := startAdapter(t, fake, fastTiming)

	fake.answer("profiles", twoProfiles)
	home := receive(t, fake.watches, "the added profile's watch")
	if home.dori != "home" {
		t.Fatalf("watching %s", home.dori)
	}

	fake.answer("profiles", goldenProfiles)
	receive(t, home.stopped, "the removed profile's watch to stop")
	select {
	case <-work.stopped:
		t.Error("the remaining profile's watch was stopped")
	default:
	}
}

func TestWatchesSurviveAFailedProfileRead(t *testing.T) {
	fake := newFakeDock(t)
	h, watch := startAdapter(t, fake, fastTiming)
	failed := make(chan struct{})
	reads := 0 // Profile reads run one at a time.
	fake.handle("profiles", func([]string) reply {
		if reads++; reads == 2 { // The first failure has been handled by the time of the second read.
			close(failed)
		}
		return reply{1, `{"api":1,"error":{"code":"internal","message":"cannot decode settings"}}`}
	})
	receive(t, failed, "two failed reads")

	watch.emit(t, readyLine)

	receive(t, h.events, "ready")
}

func TestListingAnUnknownSpaceReadsTheProfilesAgain(t *testing.T) {
	fake := newFakeDock(t)
	fake.answer("threads", goldenThreads)
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)
	fake.answer("profiles", twoProfiles)

	h.result("threads.list", object{"space": "home"})

	if got := receive(t, fake.watches, "the new space's watch"); got.dori != "home" {
		t.Errorf("watching %s", got.dori)
	}
}
