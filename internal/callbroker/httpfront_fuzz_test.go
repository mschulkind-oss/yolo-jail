package callbroker

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

const (
	fuzzFrontHeader = "X-Front-Credential"
	fuzzFrontPrefix = "Bearer "
	fuzzFrontToken  = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

// fuzzUpstream publishes a real, parseable endpoint file whose address is a bare
// counting TCP listener. HTTPFront reaches that listener only by dialing its
// upstream, so a nonzero count is an upstream call. It is spelled independently of
// the front's own code and never answers.
type fuzzUpstream struct {
	endpoint string
	accepted atomic.Int64
	listener net.Listener
	done     sync.WaitGroup
}

func newFuzzUpstream(f *testing.F) *fuzzUpstream {
	f.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		f.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: svcendpoint.ServerName},
		DNSNames:     []string{svcendpoint.ServerName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		f.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		f.Fatal(err)
	}
	u := &fuzzUpstream{listener: listener}
	dir := f.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		f.Fatal(err)
	}
	u.endpoint = filepath.Join(dir, "endpoint")
	token, err := svcendpoint.NewToken()
	if err != nil {
		f.Fatal(err)
	}
	if err := svcendpoint.Publish(u.endpoint, svcendpoint.Endpoint{HostPort: listener.Addr().String(), CertDER: der, Token: token}); err != nil {
		f.Fatal(err)
	}
	u.done.Add(1)
	go func() {
		defer u.done.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			u.accepted.Add(1)
			_ = conn.Close()
		}
	}()
	f.Cleanup(func() {
		_ = listener.Close()
		u.done.Wait()
		if n := u.accepted.Load(); n != 0 {
			f.Errorf("the front made %d upstream call(s) for requests that must fail closed", n)
		}
	})
	return u
}

func fuzzPercentEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		fmt.Fprintf(&b, "%%%02X", s[i])
	}
	return b.String()
}

// FuzzHTTPFrontRequest drives HTTPFront.ServeHTTP in process. Every case it builds
// must fail closed, so a counting upstream must never be dialed: a request without
// exactly one valid caller token in the declared field gets 401, and a request that
// authenticates but hides the token elsewhere (an escaped target, Host, another
// header, the body), uses CONNECT, PRI or an absolute-form target, or carries
// trailers gets 403. The fuzzer chooses the case (mode, sub) and the noise around it.
func FuzzHTTPFrontRequest(f *testing.F) {
	upstream := newFuzzUpstream(f)
	sum := sha256.Sum256([]byte(fuzzFrontToken))
	front := HTTPFront{Endpoint: upstream.endpoint, Timeout: time.Second, Generation: strings.Repeat("g", 32),
		TokenSHA256: sum[:], Header: fuzzFrontHeader, Prefix: fuzzFrontPrefix}

	f.Add(uint8(0), uint8(0), "v1/items", "X-Other", "x")
	f.Add(uint8(1), uint8(0), "a+b", "X-Other", "x")
	f.Add(uint8(2), uint8(0), "", "", "")
	f.Add(uint8(3), uint8(0), "", "X-Leak", "pre-"+fuzzFrontToken)
	f.Add(uint8(4), uint8(0), "body ", "", "")
	f.Add(uint8(5), uint8(0), "t", "", "")
	f.Add(uint8(6), uint8(0), "x", "", "")
	f.Add(uint8(7), uint8(0), "x", "", "")
	f.Add(uint8(8), uint8(0), "x", "", "")
	for sub := uint8(0); sub < 7; sub++ {
		f.Add(uint8(9), sub, "n", "", "")
	}

	f.Fuzz(func(t *testing.T, mode, sub uint8, noise, extraName, extraValue string) {
		valid := fuzzFrontPrefix + fuzzFrontToken
		r := &http.Request{Method: http.MethodGet, Header: http.Header{}, Body: http.NoBody, Host: "front.invalid"}
		r.URL = &url.URL{Path: "/v1"}
		r.Header.Set(fuzzFrontHeader, valid)
		wantStatus := http.StatusForbidden
		hidden := false // the token sits where tokenOutsideField must find it

		setTarget := func(target string) bool {
			u, err := url.ParseRequestURI(target)
			if err != nil {
				return false
			}
			r.URL = u
			return true
		}
		switch mode % 10 {
		case 0: // token percent-encoded in the path
			if !setTarget("/" + noise + "/" + fuzzPercentEncode(fuzzFrontToken)) {
				t.Skip()
			}
			hidden = true
		case 1: // token hidden in the query behind malformed escapes and plus signs
			r.URL = &url.URL{Path: "/v1", RawQuery: "a+b=%zz&c=%&" + noise + "&k+=" + fuzzPercentEncode(fuzzFrontToken)}
			if sub%2 == 1 {
				r.URL.RawQuery = "%zz+" + fuzzPercentEncode(fuzzFrontToken)
			}
			hidden = true
		case 2: // token in Host
			r.Host = noise + fuzzFrontToken
			hidden = true
		case 3: // token in another header (value or name)
			name := http.CanonicalHeaderKey("X-Leak-" + strings.Map(func(c rune) rune {
				if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
					return c
				}
				return -1
			}, extraName))
			r.Header[name] = []string{extraValue, noise + fuzzFrontToken}
			hidden = true
		case 4: // token in the body
			r.Body = io.NopCloser(strings.NewReader(noise + fuzzFrontToken + extraValue))
			r.ContentLength = -1
		case 5: // trailers, with or without the token
			r.Header.Set("Trailer", "X-T")
			r.Trailer = http.Header{"X-T": {noise}}
		case 6:
			r.Method = http.MethodConnect
		case 7:
			r.Method = "PRI"
			r.URL = &url.URL{Path: "*"}
		case 8: // absolute-form target
			r.URL = &url.URL{Scheme: "http", Host: "upstream.invalid", Path: "/" + noise}
		default: // no exactly-one valid caller token in the declared field
			wantStatus = http.StatusUnauthorized
			switch sub % 7 {
			case 0:
				r.Header.Del(fuzzFrontHeader)
			case 1:
				r.Header[fuzzFrontHeader] = []string{valid, valid}
			case 2:
				r.Header.Set(fuzzFrontHeader, fuzzFrontToken) // prefix missing
			case 3:
				r.Header.Set(fuzzFrontHeader, valid+"x"+noise)
			case 4:
				r.Header.Del(fuzzFrontHeader)
				r.Header.Set("Authorization", valid) // wrong field
			case 5:
				r.Header.Set(fuzzFrontHeader, fuzzFrontPrefix+noise)
				if noise == fuzzFrontToken {
					t.Skip()
				}
			case 6:
				r.Header[fuzzFrontHeader] = []string{valid, fuzzFrontPrefix + noise}
			}
		}

		if hidden {
			token, ok := front.authenticate(r)
			if !ok || !front.tokenOutsideField(r, token) {
				t.Fatalf("tokenOutsideField missed the token (mode %d, sub %d, url %q, host %q, headers %v)", mode%10, sub, r.URL, r.Host, r.Header)
			}
		}
		rec := httptest.NewRecorder()
		front.ServeHTTP(rec, r)
		if rec.Code != wantStatus {
			t.Fatalf("mode %d sub %d: status %d, want %d (body %q)", mode%10, sub, rec.Code, wantStatus, rec.Body.String())
		}
		if n := upstream.accepted.Load(); n != 0 {
			t.Fatalf("mode %d sub %d: upstream dialed %d time(s) before refusing", mode%10, sub, n)
		}
	})
}
