package agent

import "time"

// How a claim in a report is classified. The model picks one; Go decides what each is allowed to rest on.
const (
	// ClaimEstablished: something the records say. It must rest on facts from documents, the program or a person.
	ClaimEstablished = "established_fact"
	// ClaimQuestion: something the records leave open.
	ClaimQuestion = "unresolved_question"
	// ClaimGap: evidence that would help and that the records do not contain.
	ClaimGap = "evidence_gap"
	// ClaimAction: something a person could verify next.
	ClaimAction = "suggested_action"
)

var claimKinds = map[string]bool{ClaimEstablished: true, ClaimQuestion: true, ClaimGap: true, ClaimAction: true}

// RawClaim is a claim as the model wrote it. Nothing in it is trusted until Go has checked it.
type RawClaim struct {
	Classification string   `json:"classification"`
	Text           string   `json:"text"`
	FactIDs        []string `json:"fact_ids"`
}

// RawReport is the model's final answer as it wrote it.
type RawReport struct {
	Summary string     `json:"summary"`
	Claims  []RawClaim `json:"claims"`
}

// Source of a claim, copied by Go from the facts it rests on (never written by the model).
type ClaimSource struct {
	FactID     string `json:"factId"`
	Origin     string `json:"origin"`
	DocumentID string `json:"documentId,omitempty"`
	Filename   string `json:"filename,omitempty"`
	DocType    string `json:"docType,omitempty"`
	Page       int    `json:"page,omitempty"`
	Quote      string `json:"quote,omitempty"`
	// Text says what the fact is, so a program-made fact (a total, a search) can be read without a page.
	Text string `json:"text,omitempty"`
}

// Claim is a checked statement. Its text has every {F#} replaced by the fact's own value.
type Claim struct {
	Classification string        `json:"classification"`
	Text           string        `json:"text"`
	Sources        []ClaimSource `json:"sources"`
}

// Exposure is the program's own money figure for the finding, quoted from get_finding. The agent did not
// compute it.
type Exposure struct {
	FactID     string `json:"factId"`
	Amount     string `json:"amount"`
	Text       string `json:"text"`
	DocumentID string `json:"documentId,omitempty"`
	Filename   string `json:"filename,omitempty"`
	Page       int    `json:"page,omitempty"`
}

// Removal records a statement that did not pass the checks, so a reader can see that something was
// removed and why.
type Removal struct {
	Classification string `json:"classification"`
	Text           string `json:"text"`
	Reason         string `json:"reason"`
}

// Report is what a person reads. Everything in it has passed Go's checks.
type Report struct {
	Summary  string    `json:"summary"`
	Claims   []Claim   `json:"claims"`
	Exposure *Exposure `json:"exposure,omitempty"`
	// Examined says, in plain words, what the agent looked at, taken from the steps it really took.
	Examined []string  `json:"examined"`
	Removed  []Removal `json:"removed"`
}

// Step is one thing the agent really did, in order.
type Step struct {
	Index int `json:"index"`
	// Kind is "tool" for a tool call, or "note" for something about the run itself (a malformed answer,
	// a request to correct the report).
	Kind    string    `json:"kind"`
	Tool    string    `json:"tool,omitempty"`
	Args    ToolArgs  `json:"args"`
	Reason  string    `json:"reason,omitempty"`
	Summary string    `json:"summary"`
	FactIDs []string  `json:"factIds,omitempty"`
	Error   string    `json:"error,omitempty"`
	At      time.Time `json:"at"`
}

// How an investigation ended.
const (
	StatusCompleted    = "completed"
	StatusStoppedEarly = "stopped_early"
	StatusFailed       = "failed"
)

// Outcome is everything one run produced.
type Outcome struct {
	Status string
	// Reason says why it stopped early or failed, in words for a person.
	Reason    string
	Steps     []Step
	Facts     []Fact
	Report    *Report
	CallsUsed int
	// Model is the model that answered, as the provider reported it.
	Model string
}
