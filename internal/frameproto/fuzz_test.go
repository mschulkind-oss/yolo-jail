package frameproto

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

// FuzzFrameAndEndpoint (frame half; the endpoint half is in internal/svcendpoint) feeds
// arbitrary bytes and limits to the bounded readers. A declared length above the limit must be
// refused with the typed error from the 4- or 5-byte prefix alone, which is how "before
// allocating" is observable: a reader that went on to read the body would instead report a
// short read. Anything accepted must be within the limit and byte-exact.
func FuzzFrameAndEndpoint(f *testing.F) {
	f.Add([]byte{0, 0, 0, 5, 'h', 'e', 'l', 'l', 'o'}, uint32(16))
	f.Add([]byte{0xff, 0xff, 0xff, 0xff}, uint32(16))
	f.Add([]byte{StreamStdout, 0xff, 0xff, 0xff, 0xff}, uint32(1<<20))
	f.Add([]byte{StreamExit, 0, 0, 0, 5, 1, 2, 3, 4, 5}, uint32(1<<20))
	f.Add([]byte{StreamExit, 0, 0, 0, 4, 0, 0, 0, 1}, uint32(0))
	f.Add([]byte{}, uint32(0))
	f.Fuzz(func(t *testing.T, data []byte, limit uint32) {
		body, err := ReadRequestBytesBounded(bytes.NewReader(data), limit)
		if len(data) >= 4 {
			n := binary.BigEndian.Uint32(data)
			if n > limit {
				if !errors.Is(err, ErrRequestFrameTooLarge) || body != nil {
					t.Fatalf("declared %d over limit %d: got %v, %d bytes", n, limit, err, len(body))
				}
			} else if err == nil {
				if uint32(len(body)) != n || !bytes.Equal(body, data[4:4+n]) {
					t.Fatalf("accepted body is not the declared %d bytes", n)
				}
			}
		}
		if err == nil && uint32(len(body)) > limit {
			t.Fatalf("accepted %d bytes over limit %d", len(body), limit)
		}

		fr, err := ReadFrameBounded(bytes.NewReader(data), limit)
		if len(data) >= 5 {
			n := binary.BigEndian.Uint32(data[1:])
			lim := limit
			if data[0] == StreamExit {
				lim = 4
			}
			if n > lim {
				if !errors.Is(err, ErrFrameTooLarge) || fr.Payload != nil {
					t.Fatalf("stream %d declared %d over limit %d: got %v", data[0], n, lim, err)
				}
			} else if err == nil {
				if uint32(len(fr.Payload)) != n || fr.StreamID != data[0] || !bytes.Equal(fr.Payload, data[5:5+n]) {
					t.Fatalf("accepted frame does not match its header")
				}
			}
		}
		if err == nil && fr.StreamID == StreamExit && len(fr.Payload) > 4 {
			t.Fatalf("exit frame of %d bytes accepted", len(fr.Payload))
		}
	})
}
