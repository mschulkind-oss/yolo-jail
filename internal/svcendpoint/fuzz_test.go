package svcendpoint

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"testing"
)

// FuzzFrameAndEndpoint (endpoint half; the frame half is in internal/frameproto) feeds
// arbitrary text to Parse and arbitrary bytes to ReadPreamble. Parse accepts only exactly three
// whitespace-separated fields whose middle one is base64; an endpoint that Probe would call usable
// (certificate parses, IsToken holds) can only come out of such a line. ReadPreamble accepts
// only a frame of 1..preambleMax bytes of JSON at PreambleVersion.
func FuzzFrameAndEndpoint(f *testing.F) {
	tok := strings.Repeat("ab", 32)
	f.Add("127.0.0.1:1 "+base64.StdEncoding.EncodeToString([]byte("der"))+" "+tok+"\n", []byte{})
	f.Add("127.0.0.1:1 AAAA\n", []byte{})
	f.Add("a b c d\n", []byte{})
	f.Add("a !!! c", []byte{})
	f.Add("", []byte{0, 0, 0, 0})
	f.Add("", []byte{0xff, 0xff, 0xff, 0xff})
	f.Add("", append([]byte{0, 0, 0, 33}, `{"jail_id":"j","service":"s","v":1}`...))
	f.Add("", append([]byte{0, 0, 0, 15}, `{"mode":"list"}`...))
	f.Fuzz(func(t *testing.T, line string, wire []byte) {
		ep, err := Parse(line)
		if err != nil {
			if !errors.Is(err, ErrEndpointMalformed) {
				t.Fatalf("Parse refusal is not ErrEndpointMalformed: %v", err)
			}
		} else {
			fields := strings.Fields(line)
			if len(fields) != 3 {
				t.Fatalf("Parse accepted %d fields: %q", len(fields), line)
			}
			der, derr := base64.StdEncoding.DecodeString(fields[1])
			if derr != nil || string(der) != string(ep.CertDER) || ep.HostPort != fields[0] || ep.Token != fields[2] {
				t.Fatalf("Parse result does not match its fields: %q", line)
			}
			if IsToken(ep.Token) && len(ep.Token) != 64 {
				t.Fatalf("IsToken accepted %d characters", len(ep.Token))
			}
			if _, perr := x509.ParseCertificate(ep.CertDER); perr == nil && len(ep.CertDER) == 0 {
				t.Fatalf("an empty certificate parsed")
			}
		}

		c, s := net.Pipe()
		defer c.Close()
		go func() {
			s.Write(wire)
			s.Close()
		}()
		p, err := ReadPreamble(c)
		if err != nil {
			return
		}
		if len(wire) < 4 {
			t.Fatalf("preamble accepted from %d bytes", len(wire))
		}
		n := binary.BigEndian.Uint32(wire)
		if n == 0 || n > preambleMax || uint32(len(wire)) < 4+n {
			t.Fatalf("preamble accepted with length %d from %d bytes", n, len(wire))
		}
		if p.V != PreambleVersion {
			t.Fatalf("preamble accepted at v=%d", p.V)
		}
	})
}
