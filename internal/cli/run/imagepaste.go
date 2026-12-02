package run

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/clipimage"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// imagepaste.go wires the host terminal proxy's Ctrl+V image paste arm
// (docs/design/image-paste.md §3, §4, §7, §8.3, §8.4, §10 step 4):
//
//   - At session start, checks the user-scope `image_paste` toggle (default true, PA-D16)
//     and probes the host clipboard reader once, emitting the non-suppressible launch
//     disclosure line.
//   - Supplies the effectful host callback to internal/ttyproxy (which never imports
//     internal/clipimage): read, normalize, save atomically into <workspace>/.yolo/paste/,
//     record one line in launch.log (never on the terminal mid-session), and return the
//     in-jail path.
//   - At session end, after the terminal is restored, emits one summary line when anything
//     happened (count of pasted images, plus one line per refusal naming its next step).

type imagePasteSession struct {
	workspace     string
	jailWorkspace string
	reader        clipimage.Reader
	now           func() time.Time
	rnd           io.Reader
	logWriter     io.Writer

	mu       sync.Mutex
	pasted   int
	refusals []string
}

func defaultImagePasteReader() clipimage.Reader {
	return clipimage.HostReader(runtime.GOOS)
}

// prepareImagePaste probes the paste arm for one interactive session on this host, emits
// the launch's disclosure line, and installs the callback on o when active. Returns nil
// when the arm is off (or on a platform/invocation with no terminal proxy).
func (o *Options) prepareImagePaste(out printer, jailWS string) *imagePasteSession {
	if !hasPasteProxy || o.SessionStdout != nil {
		return nil
	}
	if o.ImagePasteConfig != nil && !o.ImagePasteConfig() {
		out.print("[dim]image paste: off — disabled by image_paste = false in user config; " +
			"run yolo config set --user image_paste true to re-enable[/dim]")
		return nil
	}
	readerFn := o.ImagePasteReader
	if readerFn == nil {
		readerFn = defaultImagePasteReader
	}
	reader := readerFn()
	tool, err := reader.Probe()
	if err != nil {
		if errors.Is(err, clipimage.ErrNoSession) {
			out.print("[dim]image paste: off — no graphical session (DISPLAY and WAYLAND_DISPLAY unset)[/dim]")
		} else if reader.GOOS == "darwin" {
			out.print("[dim]image paste: off — no clipboard reader on this host (osascript is not on PATH); add /usr/bin to PATH[/dim]")
		} else {
			out.print("[dim]image paste: off — no clipboard reader on this host; install wl-clipboard (wl-paste) or xclip[/dim]")
		}
		return nil
	}
	out.printf("[dim]image paste: Ctrl+V with an image on the host clipboard saves it to .yolo/paste/ and types its path (%s)[/dim]", tool)
	nowFn := o.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	s := &imagePasteSession{
		workspace:     o.Workspace,
		jailWorkspace: jailWS,
		reader:        reader,
		now:           nowFn,
		rnd:           rand.Reader,
		logWriter:     launchLogOnly(o.Stderr),
	}
	o.onImagePaste = s.handlePaste
	return s
}

func (s *imagePasteSession) handlePaste() (string, bool) {
	clip, err := s.reader.Read(context.Background())
	if err != nil {
		if errors.Is(err, clipimage.ErrNoImage) {
			return "", false
		}
		s.recordRefusal(pasteArmRefusal(err))
		return "", false
	}
	img, err := clipimage.Normalize(clip.Data, clip.Type)
	if err != nil {
		s.recordRefusal(pasteArmRefusal(err))
		return "", false
	}
	name, err := clipimage.Save(s.workspace, img.PNG, s.now(), s.rnd)
	if err != nil {
		s.recordRefusal(fmt.Sprintf("could not save pasted image into %s (%v); check disk space and permissions, then paste again",
			termsafe.Visible(clipimage.StoreDir(s.workspace)), err))
		return "", false
	}
	if s.logWriter != nil {
		_, _ = fmt.Fprintf(s.logWriter, "%s  image paste: %s (%s, %d bytes, %dx%d)\n",
			s.now().UTC().Format(time.RFC3339), name, img.SourceType, len(img.PNG), img.Width, img.Height)
	}
	s.mu.Lock()
	s.pasted++
	s.mu.Unlock()
	return clipimage.InJailPath(s.jailWorkspace, name), true
}

func (s *imagePasteSession) recordRefusal(msg string) {
	s.mu.Lock()
	s.refusals = append(s.refusals, msg)
	s.mu.Unlock()
}

// reportSummary prints the end-of-session disclosure after the terminal is restored
// (§8.3). Silent when no paste was attempted or refused.
func (s *imagePasteSession) reportSummary(out printer) {
	if s == nil {
		return
	}
	s.mu.Lock()
	pasted := s.pasted
	refusals := append([]string(nil), s.refusals...)
	s.mu.Unlock()
	if pasted == 1 {
		out.print("[dim]image paste: 1 image pasted into .yolo/paste/ this session[/dim]")
	} else if pasted > 1 {
		out.printf("[dim]image paste: %d images pasted into .yolo/paste/ this session[/dim]", pasted)
	}
	for _, r := range refusals {
		out.printf("[yellow]image paste: %s[/yellow]", r)
	}
}

func pasteArmRefusal(err error) string {
	msg := err.Error()
	msg = strings.ReplaceAll(msg, "run `yolo paste` again", "paste again")
	return msg
}
