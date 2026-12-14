package approvalqueue

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/model"
)

// Exercise the served app's requestCard callers, not just a text-rendering helper.
// The boundary is a rendering-mode switch, never a truncation/content limit.
func TestBrowserAgentTextWrappingBoundary(t *testing.T) {
	browser := startHeadlessBrowser(t)
	dir := t.TempDir()
	const wrapLimit = 64 * 1024 // UTF-16 code units; these ASCII fixtures have one per byte.
	now := time.Now().UTC()
	normal := strings.Repeat(strings.Repeat("A", 127)+"\n", wrapLimit/128)
	oversized := normal + "Z"
	lineNormal := strings.Repeat("A", 1024)
	lineOversized := lineNormal + "Z"
	sv := model.StateView{
		Schema:  model.SchemaSupported,
		Sources: []model.SourceView{{Source: "text-src", Status: "ready", Authority: "core", SelectionBasis: "test"}},
	}
	for i, description := range []string{normal, oversized, lineNormal, lineOversized} {
		sv.Requests = append(sv.Requests, model.RequestView{
			Schema: model.SchemaSupported, ID: []string{"r-normal", "r-oversized", "r-line-normal", "r-line-oversized"}[i], Source: "text-src",
			State: "pending", Filed: now, Expires: now.Add(10 * time.Minute),
			Headline: "text boundary", Description: description, HookOutput: description,
			// This is deliberately oversized too: the mode switch must not spread to
			// other agent text or security-critical metadata rendered by ordinary row().
			Title: oversized, HookFailure: oversized,
		})
	}
	snapshot, err := json.Marshal(sv)
	if err != nil {
		t.Fatal(err)
	}
	snapPath := filepath.Join(dir, "text-snap.json")
	if err := os.WriteFile(snapPath, snapshot, 0600); err != nil {
		t.Fatal(err)
	}
	sv.Event = model.EvState
	watch, err := json.Marshal(sv)
	if err != nil {
		t.Fatal(err)
	}
	watchPath := filepath.Join(dir, "text-watch.jsonl")
	if err := os.WriteFile(watchPath, append(watch, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	_, link, _ := startQueueForBrowser(t, snapPath, watchPath)
	page := browser.newPage(t)
	page.navigate(link)
	page.waitQueueLive()
	encoded := page.evalString(`JSON.stringify(Array.from(document.querySelectorAll('#main > section.card')).map(function(card) {
  var result = {};
  Array.from(card.querySelectorAll('dl > dt')).forEach(function(dt) {
   if (['Description', 'Hook output', 'Title', 'Hook failure'].indexOf(dt.textContent) < 0) return;
   var dd = dt.nextElementSibling;
   var style = getComputedStyle(dd);
   var selection = document.createRange();
   selection.selectNodeContents(dd);
   result[dt.textContent] = {text: dd.textContent, copyableText: selection.toString(), whiteSpace: style.whiteSpace,
    overflowX: style.overflowX, clientWidth: dd.clientWidth, scrollWidth: dd.scrollWidth};
  });
  return result;
 }))`, false)
	var cards []map[string]struct {
		Text         string `json:"text"`
		CopyableText string `json:"copyableText"`
		WhiteSpace   string `json:"whiteSpace"`
		OverflowX    string `json:"overflowX"`
		ClientWidth  int    `json:"clientWidth"`
		ScrollWidth  int    `json:"scrollWidth"`
	}
	if err := json.Unmarshal([]byte(encoded), &cards); err != nil {
		t.Fatal(err)
	}
	if len(cards) != 4 {
		t.Fatalf("got %d cards, want 4", len(cards))
	}
	for i, card := range cards {
		for _, label := range []string{"Description", "Hook output", "Title", "Hook failure"} {
			got, ok := card[label]
			if !ok {
				t.Errorf("card %d missing %s", i, label)
				continue
			}
			want := oversized
			if label == "Description" || label == "Hook output" {
				want = []string{normal, oversized, lineNormal, lineOversized}[i]
			}
			if got.Text != want || got.CopyableText != want {
				t.Errorf("card %d %s changed text: got length %d, want %d", i, label, len(got.Text), len(want))
			}
			scroll := (i == 1 || i == 3) && (label == "Description" || label == "Hook output")
			if scroll {
				if got.WhiteSpace != "pre" || got.OverflowX != "auto" || got.ScrollWidth <= got.ClientWidth {
					t.Errorf("card %d %s must preserve newlines and scroll horizontally: whiteSpace=%s overflowX=%s widths=%d/%d", i, label, got.WhiteSpace, got.OverflowX, got.ClientWidth, got.ScrollWidth)
				}
			} else if got.WhiteSpace != "pre-wrap" || got.ScrollWidth > got.ClientWidth {
				t.Errorf("card %d %s must still soft-wrap: whiteSpace=%s widths=%d/%d", i, label, got.WhiteSpace, got.ClientWidth, got.ScrollWidth)
			}
		}
	}
}
