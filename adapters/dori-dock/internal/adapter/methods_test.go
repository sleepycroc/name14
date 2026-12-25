package adapter_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sleepycroc/name14/adapters/dori-dock/internal/adapter"
)

const key = "7d1f0c3e-52a4-4b8e-9c61-0a2f5e8b7d34"

func TestSpacesListReturnsProfiles(t *testing.T) {
	h, _ := startAdapter(t, newFakeDock(t), adapter.DefaultTiming)
	requireJSON(t, h.result("spaces.list", object{}), `{"spaces":[{"id":"work","name":"업무","selected":true}]}`)
}

func TestThreadsListPassesTheFiltersAndKeepsNulls(t *testing.T) {
	fake := newFakeDock(t)
	fake.handle("threads", func(args []string) reply {
		if flag(args, "--dori") == "work" && flag(args, "--query") == "버그" && flag(args, "--status") == "done" {
			return reply{line: `{"api":1,"threads":[]}`}
		}
		return reply{line: goldenThreads}
	})
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)

	requireJSON(t, h.result("threads.list", object{"space": "work"}), `{"threads":[`+threadA+`,`+threadB+`]}`)
	requireJSON(t, h.result("threads.list", object{"space": "work", "query": "버그", "status": "done"}), `{"threads":[]}`)
}

func TestThreadsGetHidesMacPaths(t *testing.T) {
	dir := t.TempDir()
	image := filepath.Join(dir, "화면 1.png")
	report := filepath.Join(dir, "report.pdf")
	for path, content := range map[string]string{image: "image", report: "report"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fake := newFakeDock(t)
	fake.handle("messages", func(args []string) reply {
		if flag(args, "--thread") != "4F0C2B9A" || flag(args, "--limit") != "7" {
			return reply{exitCode: 64, line: `{"api":1,"error":{"code":"usage","message":"wrong arguments"}}`}
		}
		return reply{line: messagesLine(`{"createdAt":"2026-12-25T08:50:00.000Z","id":"m3","laneKey":"fix-login","role":"lane",` +
			`"source":"cli","text":"raw ` + image + `","segments":[` +
			`{"text":"see /Users/me/secret/notes.md: ","type":"text"},` +
			`{"exists":true,"path":"` + image + `","type":"file"},` +
			`{"exists":false,"path":"/Users/me/.dori-dock/work/attachments/X/old.log","type":"file"}],` +
			`"evidence":["` + report + `","/Users/me/gone/trace.txt","https://github.com/sleepycroc/name14/pull/1","go test ok"]}`)}
	})
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)

	got := h.result("threads.get", object{"space": "work", "thread": "4F0C2B9A", "limit": 7})

	requireJSON(t, got, `{"thread":`+threadB+`,"messages":[{"id":"m3","role":"lane","source":"cli",
		"createdAt":"2026-12-25T08:50:00.000Z","laneKey":"fix-login","segments":[
			{"type":"text","text":"see notes.md: "},
			{"type":"file","blob":{"sha256":"6105d6cc76af400325e94d588ce511be5bfdbb73b437dc51eca43917d7a43e3d","size":5,"name":"화면 1.png","mime":"application/octet-stream"}},
			{"type":"missing_file","name":"old.log"}],
		"evidence":[
			{"type":"file","blob":{"sha256":"845e91831319e89c4d656bdb80c278ac09a7230d61e5dfd2e1b1fbb436ac8917","size":6,"name":"report.pdf","mime":"application/octet-stream"}},
			{"type":"text","text":"trace.txt"},
			{"type":"url","url":"https://github.com/sleepycroc/name14/pull/1"},
			{"type":"text","text":"go test ok"}]}],"hasMore":false,"before":null}`)
}

// The ID of a lane claim contains a Mac path, so the phone knows the message only by a replacement.
func TestThreadsGetPagesWithIDsThatContainPaths(t *testing.T) {
	const claim = "claim:live:/Users/me/proof.pdf"
	message := func(id string) string {
		return marshal(t, object{"createdAt": "2026-12-25T08:00:00Z", "id": id, "role": "lane", "source": "cli", "segments": []object{}, "evidence": []string{}})
	}
	page := func(messages, next string) reply {
		line := messagesLine(messages)
		if next != "" {
			line = strings.Replace(strings.Replace(line, `"hasMore":false`, `"hasMore":true`, 1), `"nextBefore":null`, `"nextBefore":`+marshal(t, next), 1)
		}
		return reply{line: line}
	}
	fake := newFakeDock(t)
	fake.handle("messages", func(args []string) reply {
		switch before := flag(args, "--before"); {
		case flag(args, "--limit") != "1":
			return page(message("m1")+","+message(claim)+","+message("m3"), "")
		case before == "":
			return page(message("m3"), "m3")
		case before == "m3":
			return page(message(claim), claim)
		case before == claim:
			return page(message("m1"), "")
		default:
			return reply{1, `{"api":1,"error":{"code":"not_found","message":"no message"}}`}
		}
	})
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)
	params := object{"space": "work", "thread": "4F0C2B9A", "limit": 1}
	var ids []any
	for {
		got := h.result("threads.get", params)
		checkStrings(t, got, []string{"/Users/"})
		id := got["messages"].([]any)[0].(object)["id"]
		ids = append(ids, id)
		if got["hasMore"] != true {
			if got["before"] != nil {
				t.Errorf("the last page has the cursor %v", got["before"])
			}
			break
		}
		if got["before"] != id {
			t.Fatalf("cursor %v for a page that starts with %v", got["before"], id)
		}
		params["before"] = got["before"]
	}
	if len(ids) != 3 || ids[0] != "m3" || ids[2] != "m1" {
		t.Errorf("walked %v", ids)
	}
	for _, unknown := range []string{"m9", "opaque-00000000000000000000000000000000"} {
		params["before"] = unknown
		if got := h.errorCode("threads.get", params); got != "not_found" {
			t.Errorf("before %s: %v", unknown, got)
		}
	}
}

func TestThreadsGetStaysReadableWhenTheDaemonRefusesAFile(t *testing.T) {
	fake := newFakeDock(t)
	fake.answer("messages", fileMessage("/Users/me/huge.mov"))
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)
	h.setImporter(func(string) (object, object) {
		return nil, object{"code": "bad_request", "message": "file is over the size limit"}
	})

	got := h.result("threads.get", object{"space": "work", "thread": "4F0C2B9A"})

	requireJSON(t, got["messages"].([]any)[0].(object)["segments"], `[{"type":"missing_file","name":"huge.mov"}]`)
}

func TestThreadsGetKeepsTheFirstImportOfAMessageFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "draft.txt")
	if err := os.WriteFile(path, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := newFakeDock(t)
	fake.answer("messages", fileMessage(path))
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)
	params := object{"space": "work", "thread": "4F0C2B9A"}
	first := h.result("threads.get", params)

	if err := os.WriteFile(path, []byte("edited later"), 0o600); err != nil {
		t.Fatal(err)
	}

	requireJSON(t, h.result("threads.get", params), marshal(t, first))
}

func TestThreadsSendIsIdempotentByMessageID(t *testing.T) {
	fake := newFakeDock(t)
	delivered := map[string][]string{} // Calls below run one at a time.
	fake.handle("send", func(args []string) reply {
		id := flag(args, "--message-id")
		if delivered[id] == nil {
			delivered[id] = args
		}
		return reply{line: `{"api":1,"messageId":"` + id + `","status":"working","threadId":"T-` + id[:8] + `"}`}
	})
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)
	params := object{
		"space": "work", "text": "--고쳐줘", "source": "voice",
		"attachmentPaths": []string{"/outbox/k/0-a b.png", "/outbox/k/1-c.txt"}, "idempotencyKey": key,
	}

	first := h.result("threads.send", params)
	second := h.result("threads.send", params)

	requireJSON(t, first, `{"threadId":"T-7d1f0c3e","messageId":"`+key+`","status":"working"}`)
	requireJSON(t, second, marshal(t, first))
	args := delivered[key]
	if len(delivered) != 1 || flag(args, "--text") != "--고쳐줘" || flag(args, "--source") != "voice" ||
		flags(args, "--thread") != nil ||
		!slices.Equal(flags(args, "--attach"), []string{"/outbox/k/0-a b.png", "/outbox/k/1-c.txt"}) {
		t.Errorf("delivered %q", delivered)
	}
}

func TestThreadsSendRepliesToAThread(t *testing.T) {
	fake := newFakeDock(t)
	fake.handle("send", func(args []string) reply {
		return reply{line: `{"api":1,"messageId":"` + flag(args, "--message-id") + `","status":"waiting","threadId":"` + flag(args, "--thread") + `"}`}
	})
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)

	got := h.result("threads.send", object{
		"space": "work", "thread": "4F0C2B9A", "text": "hi", "source": "text", "attachmentPaths": []string{},
		"idempotencyKey": "7D1F0C3E-52A4-4B8E-9C61-0A2F5E8B7D34",
	})

	requireJSON(t, got, `{"threadId":"4F0C2B9A","messageId":"`+key+`","status":"waiting"}`)
}

func TestThreadsMarkSeenMarksTheThread(t *testing.T) {
	fake := newFakeDock(t)
	seen := make(chan string, 1)
	fake.handle("mark-seen", func(args []string) reply {
		seen <- flag(args, "--dori") + "/" + flag(args, "--thread")
		return reply{line: goldenMarkSeen}
	})
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)

	requireJSON(t, h.result("threads.markSeen", object{"space": "work", "thread": "4F0C2B9A"}), `{}`)
	if got := receive(t, seen, "mark-seen"); got != "work/4F0C2B9A" {
		t.Errorf("marked %s", got)
	}
}

func TestDoriDockErrorsMapToContractCodes(t *testing.T) {
	failure := func(code string) string { return `{"api":1,"error":{"code":"` + code + `","message":"no"}}` }
	for name, test := range map[string]struct {
		reply reply
		want  string
	}{
		"usage":               {reply{64, failure("usage")}, "bad_request"},
		"not found":           {reply{1, failure("not_found")}, "not_found"},
		"delivery":            {reply{1, failure("delivery")}, "app_error"},
		"internal":            {reply{1, failure("internal")}, "app_error"},
		"crash":               {reply{2, "Fatal error"}, "app_error"},
		"garbage":             {reply{0, "not json"}, "app_error"},
		"unknown API version": {reply{0, `{"api":2,"threads":[]}`}, "app_error"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeDock(t)
			fake.handle("threads", func([]string) reply { return test.reply })
			h, _ := startAdapter(t, fake, adapter.DefaultTiming)
			if got := h.errorCode("threads.list", object{"space": "work"}); got != test.want {
				t.Errorf("got %v, want %s", got, test.want)
			}
		})
	}
}

func TestInvalidRequestsAreRejectedBeforeDoriDockRuns(t *testing.T) {
	h, _ := startAdapter(t, newFakeDock(t), adapter.DefaultTiming)
	send := func(changes object) object {
		params := object{
			"space": "work", "text": "hi", "source": "text", "attachmentPaths": []string{}, "idempotencyKey": key,
		}
		for name, value := range changes {
			params[name] = value
		}
		return params
	}
	for name, test := range map[string]struct {
		method string
		params object
	}{
		"unknown method":            {"threads.delete", object{}},
		"params of a wrong type":    {"threads.list", object{"space": 1}},
		"list without a space":      {"threads.list", object{}},
		"get without a thread":      {"threads.get", object{"space": "work"}},
		"get before nothing":        {"threads.get", object{"space": "work", "thread": "T", "before": ""}},
		"seen without a thread":     {"threads.markSeen", object{"space": "work"}},
		"send without a space":      {"threads.send", send(object{"space": ""})},
		"send to an empty thread":   {"threads.send", send(object{"thread": ""})},
		"send with a bad key":       {"threads.send", send(object{"idempotencyKey": "k1"})},
		"send with a relative path": {"threads.send", send(object{"attachmentPaths": []string{"a.png"}})},
		"send with unmaterialized attachments": {"threads.send", send(object{
			"attachmentPaths": nil, "attachments": []string{"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"},
		})},
	} {
		t.Run(name, func(t *testing.T) {
			if got := h.errorCode(test.method, test.params); got != "bad_request" {
				t.Errorf("got %v", got)
			}
		})
	}
}

func TestMalformedLinesAreSkipped(t *testing.T) {
	h, _ := startAdapter(t, newFakeDock(t), adapter.DefaultTiming)
	h.sendLine("not json")
	h.sendLine("")
	h.sendLine(`{"id":"a999","result":{}}`)
	h.result("spaces.list", object{})
}

func TestCallsAreAnsweredWhileAnotherWaitsForAnImport(t *testing.T) {
	fake := newFakeDock(t)
	fake.answer("messages", fileMessage("/Users/me/slow.png"))
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)
	importing, release := make(chan struct{}), make(chan struct{})
	h.setImporter(func(string) (object, object) {
		close(importing)
		<-release
		return nil, object{"code": "app_error", "message": "disk full"}
	})
	slow := h.start("threads.get", object{"space": "work", "thread": "4F0C2B9A"})
	receive(t, importing, "the import")

	h.result("spaces.list", object{})

	close(release)
	receive(t, slow, "threads.get")
}
