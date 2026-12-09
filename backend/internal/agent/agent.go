package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"siteledger/internal/llm"
)

// PromptVersion changes whenever the instructions below change, so a stored investigation says which
// instructions it ran under.
const PromptVersion = "inv2"

// Config bounds one investigation.
type Config struct {
	// MaxCalls is the most model calls one investigation may make. Each turn is one call.
	MaxCalls int
	// Timeout is the longest the whole investigation may take.
	Timeout time.Duration
	// OnStep, when set, is told about each step the moment it happens, with the facts known so far and the
	// model calls used, so the progress a person sees is the real progress. It must not block for long.
	OnStep func(Progress)
	// Now is the clock. Defaults to time.Now.
	Now func() time.Time
}

// Progress is what an investigation has done so far.
type Progress struct {
	Steps     []Step
	Facts     []Fact
	CallsUsed int
}

// DefaultConfig is the budget approved for the demo: six model calls, one minute.
func DefaultConfig() Config { return Config{MaxCalls: 6, Timeout: 60 * time.Second} }

const maxToolCallsPerTurn = 3

// turn is the model's answer for one turn.
type turn struct {
	Action    string     `json:"action"`
	ToolCalls []toolCall `json:"tool_calls"`
	Report    *RawReport `json:"report"`
}

type toolCall struct {
	Tool       string `json:"tool"`
	Reason     string `json:"reason"`
	DocumentID string `json:"document_id"`
	Page       int    `json:"page"`
	Query      string `json:"query"`
}

const systemPrompt = `You are the Investigator inside SiteLedger, a program that reconciles construction purchase documents (purchase orders, delivery notes, receiving reports and invoices). The program has already found one discrepancy by exact arithmetic. Your job is to look into it using the tools, and then report what the records establish and what they leave open. You are one careful assistant with read-only tools. You change nothing and you decide nothing; a person reads your report and decides.

HOW YOU WORK
- Each turn you answer with JSON: either {"action":"use_tools", "tool_calls":[...]} to look at records, or {"action":"finish", "report":{...}} when you are done.
- Ask for at most 3 tools per turn. Give each call a short reason. Decide what to look at next from what the last tools returned. Do not repeat a call you already made.
- Start with get_finding and get_purchase. Then follow the evidence: open the documents that matter, read the pages, and search the project's pages for words and references that might explain or relate to the discrepancy (a remark, a damage note, a return, a credit note, another delivery). A search that finds nothing is useful: it tells you the records are silent on that point.
- Every tool answer is a list of facts, each labelled F1, F2, and so on. You can only report what these facts say.

THE RULES YOU MUST FOLLOW
1. Never write a number, date or quantity yourself. When your text needs a figure, write the fact's label in braces, for example "the receiving report records {F7}". The program puts the exact figure there. Only facts that show a "value:" can be used this way. Never do arithmetic, never estimate and never round.
2. You may name references (such as DN-88290) and file names only if they appeared in a tool answer.
3. You may quote words from a document only if you copy them exactly from a page you were shown, and cite the fact for that page.
4. Never say why something happened unless a document says so in words you quote. The records can show what a document says; they usually cannot show why. Say "the records do not say".
5. Never accuse anyone and never suggest dishonesty. A discrepancy is something that needs review, not evidence of wrongdoing. Do not mention fraud, theft or similar words, even to deny them.
6. Do not repeat the program's own conclusions as if they were new. Add what the records show beyond it: where the difference opened (between which documents), what each document does and does not say, what is missing, and what a person could verify.
7. A note or report from an earlier AI investigation is not evidence. Check it against the documents again, or do not rely on it.

YOUR REPORT
- "summary": two or three plain sentences. No quotations. Figures only through {F#}.
- "claims": the list of statements, each with a classification and the labels of the facts it rests on in fact_ids:
  - established_fact: something the records say. It must cite at least one fact from a document, from the program or from a person. No causes.
  - unresolved_question: something the records leave open.
  - evidence_gap: evidence that would help and that the records do not contain (cite the search that found nothing, if you ran one).
  - suggested_action: something a person could verify next. Phrase it as a suggestion for a person to check, never as an instruction to pay, reject or contact anyone.
- Keep each statement to one or two sentences. Be specific and be brief.`

// turnSchema is the JSON Schema the provider enforces on each turn.
func turnSchema() json.RawMessage {
	names, _ := json.Marshal(ToolNames)
	return json.RawMessage(`{
  "type": "object",
  "properties": {
    "action": {"type": "string", "enum": ["use_tools", "finish"]},
    "tool_calls": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "tool": {"type": "string", "enum": ` + string(names) + `},
          "reason": {"type": "string"},
          "document_id": {"type": "string"},
          "page": {"type": "integer"},
          "query": {"type": "string"}
        },
        "required": ["tool", "reason"]
      }
    },
    "report": {
      "type": "object",
      "properties": {
        "summary": {"type": "string"},
        "claims": {
          "type": "array",
          "items": {
            "type": "object",
            "properties": {
              "classification": {"type": "string", "enum": ["established_fact", "unresolved_question", "evidence_gap", "suggested_action"]},
              "text": {"type": "string"},
              "fact_ids": {"type": "array", "items": {"type": "string"}}
            },
            "required": ["classification", "text", "fact_ids"]
          }
        }
      },
      "required": ["summary", "claims"]
    }
  },
  "required": ["action"]
}`)
}

// run is the state of one investigation.
type run struct {
	cfg    Config
	gen    llm.Generator
	env    *env
	ledger *Ledger

	steps      []Step
	transcript strings.Builder
	calls      int
	model      string
	done       map[string]bool // tool calls already made, so a repeat is not run again
}

func (r *run) now() time.Time {
	if r.cfg.Now != nil {
		return r.cfg.Now()
	}
	return time.Now()
}

func (r *run) addStep(s Step) {
	s.Index = len(r.steps) + 1
	s.At = r.now()
	r.steps = append(r.steps, s)
	if r.cfg.OnStep != nil {
		r.cfg.OnStep(Progress{Steps: append([]Step(nil), r.steps...), Facts: r.ledger.All(), CallsUsed: r.calls})
	}
}

func (r *run) note(text string) {
	r.addStep(Step{Kind: "note", Summary: text})
}

// Run investigates the finding the Source is bound to. It never panics and never returns an error: what
// went wrong is in the Outcome, with everything learned so far kept.
func Run(ctx context.Context, gen llm.Generator, src Source, cfg Config) Outcome {
	if cfg.MaxCalls < 1 {
		cfg.MaxCalls = DefaultConfig().MaxCalls
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultConfig().Timeout
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()

	ledger := NewLedger()
	r := &run{cfg: cfg, gen: gen, env: newEnv(src, ledger), ledger: ledger, done: map[string]bool{}}
	out := r.loop(ctx)
	out.Steps, out.Facts, out.CallsUsed = r.steps, ledger.All(), r.calls
	out.Model = r.model
	if out.Steps == nil {
		out.Steps = []Step{}
	}
	return out
}

func (r *run) loop(ctx context.Context) Outcome {
	var first *Report // the first finished report, kept in case a correction does worse
	corrected := false

	for r.calls < r.cfg.MaxCalls {
		remaining := r.cfg.MaxCalls - r.calls
		resp, err := r.gen.GenerateJSON(ctx, llm.Request{System: systemPrompt, Prompt: r.prompt(remaining), Schema: turnSchema()})
		r.calls++
		if err != nil {
			return r.stopped("The model could not be reached: " + describeError(ctx, err))
		}
		if resp.Model != "" {
			r.model = resp.Model
		}
		var t turn
		if err := json.Unmarshal([]byte(resp.Text), &t); err != nil {
			r.note("The model's answer could not be read, so this turn was lost.")
			r.say("(Your last answer could not be read as the required JSON. Answer again in the required form.)")
			continue
		}

		switch t.Action {
		case "finish":
			if t.Report == nil {
				r.note("The model said it was finished but gave no report.")
				r.say("(You said finish but gave no report. Give the report.)")
				continue
			}
			if len(r.ledger.All()) == 0 {
				r.note("The model tried to finish before looking at any record, so it was sent back to look.")
				r.say("(You must look at the records before you report. Use get_finding first.)")
				continue
			}
			report := r.env.BuildReport(ctx, *t.Report, r.steps)
			if len(report.Removed) > 0 && !corrected && r.calls < r.cfg.MaxCalls && ctx.Err() == nil {
				corrected = true
				first = report
				r.note(fmt.Sprintf("%d statement(s) did not pass the program's checks; the agent was asked to correct them once.", len(report.Removed)))
				r.say(correctionRequest(report.Removed))
				continue
			}
			if first != nil && len(report.Claims) < len(first.Claims) {
				report = first
			}
			return r.finished(report)

		case "use_tools":
			if remaining == 1 {
				r.note("The model asked for more tools on its last allowed turn; nothing more was run.")
				return r.stopped(fmt.Sprintf("The agent reached its limit of %d model calls before it wrote a report.", r.cfg.MaxCalls))
			}
			if len(t.ToolCalls) == 0 {
				r.note("The model asked to use tools but named none.")
				r.say("(You asked to use tools but named none. Name a tool, or finish.)")
				continue
			}
			calls := t.ToolCalls
			if len(calls) > maxToolCallsPerTurn {
				r.note(fmt.Sprintf("The model asked for %d tools at once; only the first %d were run.", len(calls), maxToolCallsPerTurn))
				calls = calls[:maxToolCallsPerTurn]
			}
			for _, c := range calls {
				r.runTool(ctx, c)
			}

		default:
			r.note("The model's answer named no valid action.")
			r.say("(Your action must be use_tools or finish.)")
		}
	}
	return r.stopped(fmt.Sprintf("The agent reached its limit of %d model calls before it wrote a report.", r.cfg.MaxCalls))
}

// say adds something to what the model is told next turn.
func (r *run) say(s string) { r.transcript.WriteString("\n" + s + "\n") }

func (r *run) runTool(ctx context.Context, c toolCall) {
	args := ToolArgs{DocumentID: strings.TrimSpace(c.DocumentID), Page: c.Page, Query: strings.TrimSpace(c.Query)}
	key := fmt.Sprintf("%s|%s|%d|%s", c.Tool, args.DocumentID, args.Page, strings.ToLower(args.Query))
	reason := strings.TrimSpace(c.Reason)
	if len([]rune(reason)) > 240 {
		reason = string([]rune(reason)[:240]) + "…"
	}

	fmt.Fprintf(&r.transcript, "\n>>> You asked for %s %s (your reason: %s)\n", c.Tool, argsText(args), reason)
	if r.done[key] {
		r.addStep(Step{Kind: "tool", Tool: c.Tool, Args: args, Reason: reason, Error: "The agent asked for this again; it was not run a second time."})
		r.say("You already made exactly this call. Its answer is above; look at something else or finish.")
		return
	}
	r.done[key] = true

	res := r.env.Run(ctx, c.Tool, args)
	if res.Err != "" {
		r.addStep(Step{Kind: "tool", Tool: c.Tool, Args: args, Reason: reason, Error: res.Err})
		fmt.Fprintf(&r.transcript, "That call could not be made: %s\n", res.Err)
		return
	}
	r.addStep(Step{Kind: "tool", Tool: c.Tool, Args: args, Reason: reason, Summary: res.Summary, FactIDs: res.FactIDs})
	r.transcript.WriteString(res.Text)
}

func argsText(a ToolArgs) string {
	var p []string
	if a.DocumentID != "" {
		p = append(p, "document_id="+a.DocumentID)
	}
	if a.Page != 0 {
		p = append(p, fmt.Sprintf("page=%d", a.Page))
	}
	if a.Query != "" {
		p = append(p, fmt.Sprintf("query=%q", a.Query))
	}
	if len(p) == 0 {
		return ""
	}
	return "(" + strings.Join(p, ", ") + ")"
}

func (r *run) prompt(remaining int) string {
	var b strings.Builder
	b.WriteString("TOOLS (all read-only):\n")
	b.WriteString("- get_finding: the discrepancy the program found, its figures and the money at stake. No arguments.\n")
	b.WriteString("- get_purchase: the purchase this finding belongs to: its documents (with their ids), the four totals per material, what is still due, documents held out. No arguments.\n")
	b.WriteString("- get_document(document_id): one document's confirmed values and rows, each with its page and quote.\n")
	b.WriteString("- read_page(document_id, page): the text of one page. Pages start at 1.\n")
	b.WriteString("- search_documents(query): find a word or reference on every page of every document in the project.\n")
	b.WriteString("- get_history: notes and decisions people recorded about this finding, and earlier AI investigations (not evidence).\n\n")
	fmt.Fprintf(&b, "BUDGET: you have %d model call(s) left including this one.", remaining)
	if remaining == 1 {
		b.WriteString(" This is your LAST turn: you must finish now, with whatever the records have shown. Say what you could not check.")
	} else if remaining == 2 {
		b.WriteString(" Unless you need one more look, finish on your next turn.")
	}
	b.WriteString("\n\nWHAT HAS HAPPENED SO FAR:\n")
	if r.transcript.Len() == 0 {
		b.WriteString("Nothing yet. You have not looked at any record.\n")
	} else {
		b.WriteString(r.transcript.String())
	}
	b.WriteString("\nYour answer:")
	return b.String()
}

func correctionRequest(removed []Removal) string {
	var b strings.Builder
	b.WriteString("\nThe program checked your report and removed these statements:\n")
	for _, x := range removed {
		t := x.Text
		if len([]rune(t)) > 160 {
			t = string([]rune(t)[:160]) + "…"
		}
		fmt.Fprintf(&b, "- (%s) %q was removed because %s.\n", x.Classification, t, x.Reason)
	}
	b.WriteString("Finish again with a corrected report. Keep every statement that was fine, fix or drop the removed ones, and do not add anything the facts do not support.\n")
	return b.String()
}

func describeError(ctx context.Context, err error) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "the time limit for one investigation was reached"
	case errors.Is(err, llm.ErrBusy):
		return "the model service is busy; try again later"
	case errors.Is(err, llm.ErrNotConfigured):
		return "no model is configured on this server"
	case errors.Is(err, llm.ErrRefused):
		return "the model declined to answer"
	case errors.Is(err, llm.ErrTruncated):
		return "the model's answer was cut off"
	}
	return "an unexpected problem with the model service"
}

func (r *run) stopped(reason string) Outcome {
	status := StatusStoppedEarly
	if len(r.steps) == 0 {
		status = StatusFailed
	}
	return Outcome{Status: status, Reason: reason}
}

func (r *run) finished(rep *Report) Outcome {
	if len(rep.Claims) == 0 {
		return Outcome{Status: StatusStoppedEarly, Reason: "None of the agent's statements passed the program's checks, so there is nothing to rely on. The records it looked at are listed.", Report: rep}
	}
	return Outcome{Status: StatusCompleted, Report: rep}
}
