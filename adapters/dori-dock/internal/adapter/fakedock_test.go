package adapter_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"sync"
	"testing"
)

const (
	fakeURLEnv     = "FAKE_DORI_DOCK_URL"
	exitCodeHeader = "Exit-Code"
)

// TestMain lets this test binary stand in for dori-dock. The stand-in sends its arguments to the test's
// fakeDock and copies the answer to its own output.
func TestMain(m *testing.M) {
	if url := os.Getenv(fakeURLEnv); url != "" {
		code, err := runFakeBinary(url, os.Args[1:])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = 1
		}
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func runFakeBinary(url string, args []string) (int, error) {
	body, err := json.Marshal(args)
	if err != nil {
		return 0, err
	}
	response, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	code, err := strconv.Atoi(response.Header.Get(exitCodeHeader))
	if err != nil {
		return 0, err
	}
	out := os.Stdout
	if code != 0 {
		out = os.Stderr
	}
	_, err = io.Copy(out, response.Body)
	return code, err
}

type reply struct {
	exitCode int
	line     string
}

// fakeDock decides what the fake dori-dock commands print.
type fakeDock struct {
	t       *testing.T
	watches chan *fakeWatch

	mu      sync.Mutex
	replies map[string]func(args []string) reply
}

// fakeWatch is one running `api watch`.
type fakeWatch struct {
	dori  string
	lines chan string
	// crash ends the command; stopped closes once the adapter has killed it.
	crash, stopped chan struct{}
}

// emit prints one line, failing the test if the command has ended.
func (w *fakeWatch) emit(t *testing.T, line string) {
	t.Helper()
	select {
	case w.lines <- line:
	case <-w.stopped:
		t.Fatalf("the watch of %s was stopped", w.dori)
	}
}

func newFakeDock(t *testing.T) *fakeDock {
	fake := &fakeDock{t: t, watches: make(chan *fakeWatch, 16), replies: map[string]func([]string) reply{}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	t.Setenv(fakeURLEnv, server.URL)
	// Under -race every exiting fake process would otherwise sleep for a second.
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	fake.answer("profiles", goldenProfiles)
	return fake
}

func (f *fakeDock) answer(command, line string) {
	f.handle(command, func([]string) reply { return reply{line: line} })
}

func (f *fakeDock) handle(command string, answer func(args []string) reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies[command] = answer
}

func (f *fakeDock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var args []string
	if err := json.NewDecoder(r.Body).Decode(&args); err != nil || len(args) < 2 || args[0] != "api" {
		f.t.Errorf("unexpected dori-dock arguments %q (%v)", args, err)
		return
	}
	command, args := args[1], args[2:]
	if command == "watch" {
		f.stream(w, r, flag(args, "--dori"))
		return
	}
	f.mu.Lock()
	answer := f.replies[command]
	f.mu.Unlock()
	if answer == nil {
		f.t.Errorf("unexpected dori-dock api %s %q", command, args)
		return
	}
	result := answer(args)
	w.Header().Set(exitCodeHeader, strconv.Itoa(result.exitCode))
	fmt.Fprintln(w, result.line)
}

func (f *fakeDock) stream(w http.ResponseWriter, r *http.Request, dori string) {
	watch := &fakeWatch{
		dori: dori, lines: make(chan string), crash: make(chan struct{}), stopped: make(chan struct{}),
	}
	w.Header().Set(exitCodeHeader, "0")
	f.watches <- watch
	for {
		select {
		case line := <-watch.lines:
			fmt.Fprintln(w, line)
			if err := http.NewResponseController(w).Flush(); err != nil {
				f.t.Errorf("flush watch line: %v", err)
			}
		case <-watch.crash:
			return
		case <-r.Context().Done():
			close(watch.stopped)
			return
		}
	}
}

func flag(args []string, name string) string {
	if values := flags(args, name); len(values) > 0 {
		return values[0]
	}
	return ""
}

func flags(args []string, name string) []string {
	var values []string
	for pair := range slices.Chunk(args, 2) {
		if pair[0] == name && len(pair) == 2 {
			values = append(values, pair[1])
		}
	}
	return values
}
