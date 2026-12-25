package dock

// Profile is one Dori registered in dori-dock.
type Profile struct {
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
	ID        string    `json:"id"`
	Role      string    `json:"role"`
	Source    string    `json:"source"`
	CreatedAt string    `json:"createdAt"`
	LaneKey   *string   `json:"laneKey"`
	Evidence  []string  `json:"evidence"`
	Segments  []Segment `json:"segments"`
	// EvidenceFiles are the files that dori-dock found for entries of Evidence.
	EvidenceFiles []EvidenceFile `json:"evidenceFiles"`
}

type EvidenceFile struct {
	Index int    `json:"index"`
	Path  string `json:"path"`
}

type SegmentType string

const (
	TextSegment SegmentType = "text"
	FileSegment SegmentType = "file"
)

// Segment has Text when it is a TextSegment, and the other fields when it is a FileSegment.
type Segment struct {
	Type   SegmentType `json:"type"`
	Text   string      `json:"text"`
	Path   string      `json:"path"`
	Exists bool        `json:"exists"`
	// Managed marks dori-dock's own copy of an attachment.
	Managed bool `json:"managed"`
}

type History struct {
	Thread   Thread    `json:"thread"`
	Messages []Message `json:"messages"`
	HasMore  bool      `json:"hasMore"`
	// NextBefore is the cursor of the page before this one, or nil when HasMore is false.
	NextBefore *string `json:"nextBefore"`
	// WorkingDirectory is what the profile's relative evidence is relative to.
	WorkingDirectory string `json:"workingDirectory"`
}

// Page selects messages of a thread: the latest ones, or those just before the message Before.
// A nil Limit uses dori-dock's default.
type Page struct {
	Before string
	Limit  *int
}

// Outgoing is an owner message. MessageID makes a repeated send deliver only once.
type Outgoing struct {
	Thread    *string
	Text      string
	Source    string
	Files     []string
	MessageID string
}

type Sent struct {
	ThreadID  string `json:"threadId"`
	MessageID string `json:"messageId"`
	Status    string `json:"status"`
}

type EventName string

const (
	Ready         EventName = "ready"
	ThreadChanged EventName = "thread.changed"
	ThreadDone    EventName = "thread.done"
)

// Event is one line of `api watch`. Thread is set for every event but Ready.
type Event struct {
	Name   EventName `json:"event"`
	Thread Thread    `json:"thread"`
}
