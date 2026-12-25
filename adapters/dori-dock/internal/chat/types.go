// Package chat holds the chat@1 types and turns dori-dock's data into them without exposing Mac paths.
package chat

type Space struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Selected bool   `json:"selected"`
}

type Thread struct {
	ID           string  `json:"id"`
	Title        *string `json:"title"`
	DisplayTitle string  `json:"displayTitle"`
	Status       string  `json:"status"`
	CreatedAt    string  `json:"createdAt"`
	UpdatedAt    string  `json:"updatedAt"`
	FinishedAt   *string `json:"finishedAt"`
	LastSeenAt   *string `json:"lastSeenAt"`
	LaneKey      *string `json:"laneKey"`
	LaneStatus   *string `json:"laneStatus"`
	UnseenDone   bool    `json:"unseenDone"`
}

type Message struct {
	ID        string  `json:"id"`
	Role      string  `json:"role"`
	Source    string  `json:"source"`
	CreatedAt string  `json:"createdAt"`
	LaneKey   *string `json:"laneKey"`
	Segments  []Part  `json:"segments"`
	Evidence  []Part  `json:"evidence"`
}

// Blob is a file in the daemon's blob store.
type Blob struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Name   string `json:"name"`
	MIME   string `json:"mime"`
}

// Part is one entry of a message's segments or evidence.
type Part interface{ part() }

type textPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type filePart struct {
	Type string `json:"type"`
	Blob Blob   `json:"blob"`
}

type missingFilePart struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

type urlPart struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

func (textPart) part()        {}
func (filePart) part()        {}
func (missingFilePart) part() {}
func (urlPart) part()         {}

func newText(text string) Part        { return textPart{Type: "text", Text: redact(text)} }
func newFile(blob Blob) Part          { return filePart{Type: "file", Blob: blob} }
func newMissingFile(name string) Part { return missingFilePart{Type: "missing_file", Name: name} }
func newURL(url string) Part          { return urlPart{Type: "url", URL: url} }
