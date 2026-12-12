package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// approveelicit.go is `yolo approve` for an elicitation: a typed-form or URL prompt from
// something outside yolo (docs/design/generic-mcp-elicitation.md §3.4). It never grants a host
// capability, so none of the allow/deny/--for machinery applies, and every screen says so.

// approveStdin is where an interactive answer is read; a variable so a test can feed it.
var approveStdin io.Reader = os.Stdin

// approveOpenURL opens an already validated https URL in the host's browser; a variable so a
// test never launches one.
var approveOpenURL = openURLOnHost

func openURLOnHost(u string) error {
	if err := brokerstore.ValidateElicitationURL(u); err != nil {
		return err
	}
	bin := "xdg-open"
	if runtime.GOOS == "darwin" {
		bin = "open"
	}
	cmd := exec.Command(bin, u)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// elicitAnswer is what the command line asked for.
type elicitAnswer struct {
	action              string // "" means ask interactively
	acceptJSON          string
	hasJSON             bool
	deny, forSeen, note bool
	via                 string
}

// promptOrigin is the origin line of a prompt: who wrote it, in words a human can tell from a
// host grant.
func promptOrigin(q brokerstore.Request) string {
	label := termsafe.Visible(q.OriginLabel)
	if q.EffectiveProvenance() == brokerstore.ProvenanceJailClient {
		return "IN-JAIL PROMPT · " + label
	}
	return "EXTERNAL PROMPT · mcp:" + label
}

// printElicitHeader is the non-suppressible provenance header.
func printElicitHeader(out io.Writer, q brokerstore.Request) {
	fmt.Fprintf(out, "=== %s ===\n", promptOrigin(q))
	fmt.Fprintf(out, "Request %s, workspace %s. Expires %s.\n", termsafe.Visible(q.ID), termsafe.Visible(q.Workspace), q.Expires().UTC().Format("15:04 UTC"))
	fmt.Fprintln(out, "This is NOT a yolo permission request: answering it grants no host capability. Your answer goes back to the requester only.")
	if q.Kind == brokerstore.KindElicitationForm {
		fmt.Fprintln(out, "Do not enter passwords, tokens, or secrets — values return to the requester.")
	}
	fmt.Fprintln(out, "Message from the requester (their words, not yolo's):")
	for _, line := range strings.Split(termsafe.VisibleLines(q.ElicitMessage), "\n") {
		fmt.Fprintf(out, "  | %s\n", line)
	}
}

func urlOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// approveElicitation answers (or interactively asks for) one elicitation.
func approveElicitation(s *brokerstore.Store, q brokerstore.Request, a elicitAnswer, out, errs io.Writer) int {
	usage := func(format string, args ...any) int {
		fmt.Fprintf(errs, "yolo approve: "+format+" Run `yolo approve --help` for the flags.\n", args...)
		return approveExitUsage
	}
	switch {
	case a.deny:
		return usage("%s is a prompt from outside yolo, not a host permission, so there is nothing to deny. Use --decline to refuse it, or --cancel to withdraw your answer.", termsafe.Visible(q.ID))
	case a.forSeen:
		return usage("--for allows a host capability, and %s is not one. Answer it with --accept-json, --decline or --cancel.", termsafe.Visible(q.ID))
	case a.note:
		return usage("--note is only for denying a host permission request.")
	}
	d := brokerstore.ElicitDecision{Action: a.action, Via: a.via}
	printElicitHeader(out, q)
	var content map[string]any
	if a.hasJSON {
		d.Action = brokerstore.ActionAccept
		dec := json.NewDecoder(strings.NewReader(a.acceptJSON))
		if err := dec.Decode(&content); err != nil || dec.More() || content == nil {
			return usage("--accept-json needs one JSON object.")
		}
		if q.Kind == brokerstore.KindElicitationURL {
			if len(content) != 0 {
				return usage("a URL prompt takes no content; give --accept-json '{}'.")
			}
			content = nil
		}
	} else if d.Action == "" {
		var code int
		d.Action, content, code = askElicitation(q, out, errs)
		if code != 0 {
			return code
		}
	}
	if d.Action == brokerstore.ActionAccept {
		d.Content = content
	}
	res, err := s.DecideElicitation(q.ID, d)
	var bad *brokerstore.InvalidElicitContentError
	if errors.As(err, &bad) {
		fmt.Fprintf(errs, "yolo approve: %s. Nothing was answered; %s is still waiting. Next: fix the answer and run `yolo approve %s` again.\n", termsafe.Visible(bad.Error()), termsafe.Visible(q.ID), termsafe.Visible(q.ID))
		return approveExitUsage
	}
	if err != nil {
		return approveFailure(err, errs)
	}
	verb := map[string]string{brokerstore.ActionAccept: "Accepted", brokerstore.ActionDecline: "Declined", brokerstore.ActionCancel: "Cancelled"}[res.Action]
	fmt.Fprintf(out, "%s %s. The answer went back to the requester; no yolo host capability was granted.\n", verb, termsafe.Visible(q.ID))
	return 0
}

// askElicitation walks the person through the prompt. It returns a non-zero exit code when no
// answer was read, and then nothing is decided.
func askElicitation(q brokerstore.Request, out, errs io.Writer) (string, map[string]any, int) {
	in := bufio.NewReader(approveStdin)
	line := func(prompt string) (string, bool) {
		fmt.Fprint(out, prompt)
		s, err := in.ReadString('\n')
		if err != nil && s == "" {
			return "", false
		}
		return strings.TrimSpace(s), true
	}
	noAnswer := func() (string, map[string]any, int) {
		fmt.Fprintf(errs, "yolo approve: no answer was read, so %s is still waiting. Next: run `yolo approve %s` in a terminal, or answer with --accept-json, --decline or --cancel.\n", termsafe.Visible(q.ID), termsafe.Visible(q.ID))
		return "", nil, approveExitUsage
	}
	if q.Kind == brokerstore.KindElicitationURL {
		u := termsafe.Visible(q.ElicitURL)
		fmt.Fprintf(out, "Site: %s\nURL:  %s\n", termsafe.Visible(urlOrigin(q.ElicitURL)), u)
		for {
			c, ok := line("[o]pen in browser / [a]ccept / [d]ecline / [c]ancel: ")
			if !ok {
				return noAnswer()
			}
			switch strings.ToLower(c) {
			case "o", "open":
				if err := approveOpenURL(q.ElicitURL); err != nil {
					fmt.Fprintf(out, "Could not open it (%s). Copy the URL above if you want to visit it.\n", termsafe.Visible(err.Error()))
				}
			case "a", "accept":
				return brokerstore.ActionAccept, nil, 0
			case "d", "decline":
				return brokerstore.ActionDecline, nil, 0
			case "c", "cancel":
				return brokerstore.ActionCancel, nil, 0
			}
		}
	}
	fs, _, err := brokerstore.ParseFormSchema(q.FormSchema)
	if err != nil {
		fmt.Fprintf(errs, "yolo approve: the stored form is invalid (%s). Next: run `yolo approve %s --cancel`.\n", termsafe.Visible(err.Error()), termsafe.Visible(q.ID))
		return "", nil, approveExitFailed
	}
	content := map[string]any{}
	for _, f := range fs.Fields {
		v, present, ok := askField(f, line, out)
		if !ok {
			return noAnswer()
		}
		if present {
			content[f.Key] = v
		}
	}
	shown, _ := json.Marshal(content)
	fmt.Fprintf(out, "Your answer: %s\n", termsafe.Visible(string(shown)))
	for {
		c, ok := line("[a]ccept / [d]ecline / [c]ancel: ")
		if !ok {
			return noAnswer()
		}
		switch strings.ToLower(c) {
		case "a", "accept":
			return brokerstore.ActionAccept, content, 0
		case "d", "decline":
			return brokerstore.ActionDecline, nil, 0
		case "c", "cancel":
			return brokerstore.ActionCancel, nil, 0
		}
	}
}

// askField prompts for one field until its answer is valid. present is false for an optional
// field left blank; ok is false when input ended.
func askField(f brokerstore.FormField, line func(string) (string, bool), out io.Writer) (v any, present, ok bool) {
	name := termsafe.Visible(f.Key)
	if f.Title != "" {
		name = termsafe.Visible(f.Title) + " (" + name + ")"
	}
	if f.Required {
		name += " *required*"
	}
	fmt.Fprintf(out, "\n%s\n", name)
	if f.Description != "" {
		fmt.Fprintf(out, "  %s\n", termsafe.Visible(f.Description))
	}
	for i, o := range f.Options {
		fmt.Fprintf(out, "  %d) %s\n", i+1, termsafe.Visible(f.Labels[i]))
		_ = o
	}
	def := ""
	if f.Default != nil {
		b, _ := json.Marshal(f.Default)
		def = string(b)
	}
	hint := ""
	if def != "" {
		hint = " [default " + termsafe.Visible(def) + "]"
	}
	for {
		var prompt string
		switch {
		case f.Kind == "boolean":
			prompt = "  y/n" + hint + ": "
		case f.Kind == "array":
			prompt = "  numbers, comma separated" + hint + ": "
		case f.Options != nil:
			prompt = "  number" + hint + ": "
		default:
			prompt = "  value" + hint + ": "
		}
		s, more := line(prompt)
		if !more {
			return nil, false, false
		}
		if s == "" {
			switch {
			case f.Default != nil:
				return f.Default, true, true
			case !f.Required:
				return nil, false, true
			}
			fmt.Fprintln(out, "  this field is required")
			continue
		}
		val, err := parseFieldInput(f, s)
		if err == nil {
			err = f.Check(val)
		}
		if err != nil {
			fmt.Fprintf(out, "  %s\n", termsafe.Visible(err.Error()))
			continue
		}
		return val, true, true
	}
}

func parseFieldInput(f brokerstore.FormField, s string) (any, error) {
	pick := func(tok string) (string, error) {
		n, err := strconv.Atoi(strings.TrimSpace(tok))
		if err != nil || n < 1 || n > len(f.Options) {
			return "", fmt.Errorf("choose a number from 1 to %d", len(f.Options))
		}
		return f.Options[n-1], nil
	}
	switch {
	case f.Kind == "boolean":
		switch strings.ToLower(s) {
		case "y", "yes", "true":
			return true, nil
		case "n", "no", "false":
			return false, nil
		}
		return nil, errors.New("answer y or n")
	case f.Kind == "number" || f.Kind == "integer":
		n, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, errors.New("must be a number")
		}
		return n, nil
	case f.Kind == "array":
		var out []any
		for _, tok := range strings.Split(s, ",") {
			o, err := pick(tok)
			if err != nil {
				return nil, err
			}
			out = append(out, o)
		}
		return out, nil
	case f.Options != nil:
		return pick(s)
	}
	return s, nil
}

// findRequestAny is the request with this id in whichever store holds it, in any state.
func findRequestAny(stores []*brokerstore.Store, id string) (brokerstore.Request, *brokerstore.Store, bool, error) {
	for _, s := range stores {
		snap, err := s.Snapshot()
		if err != nil {
			return brokerstore.Request{}, nil, false, err
		}
		for _, q := range snap.Requests {
			if q.ID == id {
				return q, s, true, nil
			}
		}
	}
	return brokerstore.Request{}, nil, false, nil
}

// printElicitations lists prompts from outside yolo apart from the host grants, each tagged so
// none reads as a permission request.
func printElicitations(out io.Writer, reqs []brokerstore.Request) {
	first := true
	for _, r := range reqs {
		if !r.IsElicitation() {
			continue
		}
		if first {
			fmt.Fprintln(out, "Prompts from outside yolo. Answering one grants nothing; your answer goes to the requester:")
			first = false
		}
		what := "form"
		if r.Kind == brokerstore.KindElicitationURL {
			what = "url " + termsafe.Visible(urlOrigin(r.ElicitURL))
		}
		fmt.Fprintf(out, "%s  %s  [%s]  %s  [%s]: %s\n", termsafe.Visible(r.ID), termsafe.Visible(r.State), promptOrigin(r), what, termsafe.Visible(r.Workspace), termsafe.Visible(oneLine(r.ElicitMessage)))
	}
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 120 {
		s = s[:120] + "…"
	}
	return s
}
