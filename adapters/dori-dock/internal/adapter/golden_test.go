package adapter_test

// Output lines in the shape of dori-dock's API version 1.
const (
	threadA = `{"createdAt":"2026-12-25T09:00:00.120Z","displayTitle":"배포 확인해줘","finishedAt":null,"id":"A81D77E3",` +
		`"laneKey":null,"laneStatus":null,"lastSeenAt":null,"status":"working","title":null,"unseenDone":false,` +
		`"updatedAt":"2026-12-25T09:00:00.120Z"}`
	threadB = `{"createdAt":"2026-12-25T08:00:00.000Z","displayTitle":"로그인 버그 수정","finishedAt":"2026-12-25T09:00:00.500Z",` +
		`"id":"4F0C2B9A","laneKey":"fix-login","laneStatus":"verified-done","lastSeenAt":"2026-12-25T08:30:00.000Z",` +
		`"status":"done","title":"로그인 버그 수정","unseenDone":true,"updatedAt":"2026-12-25T09:00:00.500Z"}`

	goldenProfiles = `{"api":1,"profiles":[{"id":"work","name":"업무","selected":true}]}`
	twoProfiles    = `{"api":1,"profiles":[{"id":"work","name":"업무","selected":true},{"id":"home","name":"개인","selected":false}]}`
	goldenThreads  = `{"api":1,"threads":[` + threadA + `,` + threadB + `]}`
	goldenMarkSeen = `{"api":1,"thread":` + threadB + `}`
	readyLine      = `{"api":1,"event":"ready"}`
	changedLine    = `{"api":1,"event":"thread.changed","thread":` + threadB + `}`
	doneLine       = `{"api":1,"event":"thread.done","thread":` + threadB + `}`
)

func messagesLine(messages string) string {
	return `{"api":1,"attachmentsDirectory":"/Users/me/.dori-dock/work/attachments","hasMore":false,"messages":[` + messages +
		`],"nextBefore":null,"thread":` + threadB + `}`
}

// fileMessage is an unmanaged file explicitly shared by Dori. Owner text
// cannot authorize this import (see TestOwnerTextNeverRequestsAnImport).
func fileMessage(path string) string {
	return messagesLine(`{"createdAt":"2026-12-25T08:00:00.000Z","evidence":[],"id":"m1","laneKey":null,"role":"dori",` +
		`"segments":[{"exists":true,"path":"` + path + `","type":"file"}],"source":"cli","text":"` + path + `"}`)
}
