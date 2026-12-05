package callbroker

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

const httpFrontSealOp = "seal"

// Refusals for the selected HTTP front's generation gate and seal. Each names the
// next step; the jail cannot repair a stale or foreign generation itself.
var (
	errFrontNotSealed        = errors.New("The jail's local web proxy for this pack has not finished setting up, so nothing was sent. Stop the jail and start it again.")
	errFrontGenerationWrong  = errors.New("The jail's local web proxy does not match this launch of the jail, so nothing was sent. Stop the jail and start it again.")
	errFrontAlreadySealed    = errors.New("The jail's local web proxy was already set up for this launch, so nothing changed. Stop the jail and start it again.")
	errFrontTokenOutsideSlot = errors.New("The request carries the jail's local proxy token somewhere it does not belong, so nothing was sent. Remove the token from the request and send it again.")
	errFrontWithdrawn        = errors.New("The jail's local web proxy was shut down before the request was sent, so nothing was sent and no approval was used up. Restart the jail.")
)

// httpFrontState is the broker's in-memory view of its one sealed front. It is
// never consulted by currentAuthority or revalidateHTTP: yolo approve builds a
// fresh handler with no front state and must keep working.
type httpFrontState struct {
	mu    sync.Mutex
	seal  *callbrokerinput.PreparedHTTPFrontSeal
	token string
	// withdrawn is set once, by withdrawFront; inflight counts the calls past begin, each of
	// which may already have sent.
	withdrawn bool
	inflight  int
}

// begin is the last step before a selected front's call sends: it refuses once the front is
// withdrawn or while this start has not sealed it, and otherwise counts one call in flight,
// which the caller ends with end. Withdrawal and begin share one lock, so a call either begins
// before the withdrawal, and may send, or is refused with nothing sent or spent. A legacy input
// has no front to withdraw, and begin is a no-op for it.
func (h *HTTPHandler) begin() error {
	if h.input.HTTPFrontGeneration == "" {
		return nil
	}
	h.front.mu.Lock()
	defer h.front.mu.Unlock()
	if h.front.withdrawn {
		return errFrontWithdrawn
	}
	if h.front.seal == nil || h.start == "" || h.front.seal.BrokerStart != h.start {
		return errFrontNotSealed
	}
	h.front.inflight++
	return nil
}

// end closes one call that begin admitted.
func (h *HTTPHandler) end() {
	if h.input.HTTPFrontGeneration == "" {
		return
	}
	h.front.mu.Lock()
	defer h.front.mu.Unlock()
	if h.front.inflight > 0 {
		h.front.inflight--
	}
}

// withdrawFront stops every later begin and returns how many calls had already begun. It never
// waits for them: one may be blocked on the origin, and after a possible send there is no
// refund and no retry.
func (h *HTTPHandler) withdrawFront() int {
	h.front.mu.Lock()
	defer h.front.mu.Unlock()
	h.front.withdrawn = true
	return h.front.inflight
}

type httpFrontSealRequest struct {
	Address           string `json:"address"`
	CertificateBase64 string `json:"certificate_base64"`
}

type httpFrontSealReply struct {
	TokenSHA256      string `json:"token_sha256"`
	CredentialHeader string `json:"credential_header"`
	CredentialPrefix string `json:"credential_prefix"`
}

// checkFrontGeneration is the request-frame gate that runs before serveHTTP. A
// selected input with a prepared generation accepts only frames naming it, only
// after this broker start sealed it, and never a frame carrying the sealed token.
// A legacy input accepts no generation at all.
func (h *HTTPHandler) checkFrontGeneration(present bool, generation string, frame []byte, body []byte) error {
	want := h.input.HTTPFrontGeneration
	if want == "" {
		if present {
			return errFrontGenerationWrong
		}
		return nil
	}
	if !present || generation != want {
		return errFrontGenerationWrong
	}
	h.front.mu.Lock()
	defer h.front.mu.Unlock()
	if h.front.seal == nil || h.start == "" || h.front.seal.BrokerStart != h.start || h.front.seal.Generation != want || h.front.token == "" {
		return errFrontNotSealed
	}
	token := []byte(h.front.token)
	if bytes.Contains(frame, token) || bytes.Contains(body, token) {
		return errFrontTokenOutsideSlot
	}
	return nil
}

// seal records the selected front's loopback address and pinned certificate for
// this broker start, mints the local token into a host-private leaf, and returns
// only the token's hash and the binding's credential field to the front.
func (h *HTTPHandler) seal(jail, generation string, req httpFrontSealRequest) (httpFrontSealReply, error) {
	var reply httpFrontSealReply
	if h.input.HTTPFrontGeneration == "" {
		return reply, errors.New("This launch of the jail has no local web proxy for this pack, so nothing changed. Restart the jail with the pack selected.")
	}
	if generation != h.input.HTTPFrontGeneration {
		return reply, errFrontGenerationWrong
	}
	if jail == "" || jail != h.input.FrontJailID {
		return reply, errors.New("The local web proxy setup did not come from this jail, so nothing changed. This is a yolo bug. Stop the jail, start it again, and report it at the issues page with yolo --version.")
	}
	if h.start == "" {
		return reply, errors.New("yolo does not know which jail this broker serves, so nothing changed. Stop the jail and start it again.")
	}
	if _, err := validatePreparedHTTPGeneration(h.inputFile, h.input); err != nil {
		return reply, err
	}
	sf, _, err := h.currentAuthority()
	if err != nil {
		return reply, err
	}
	h.front.mu.Lock()
	defer h.front.mu.Unlock()
	sealPath, tokenPath := h.inputFile+".prepared.seal", h.inputFile+".prepared.token"
	if h.front.seal != nil {
		return reply, errFrontAlreadySealed
	}
	for _, leaf := range []string{sealPath, tokenPath} {
		if _, err := os.Lstat(leaf); !errors.Is(err, os.ErrNotExist) {
			return reply, errFrontAlreadySealed
		}
	}
	if _, ok := callbrokerinput.ValidHTTPFrontAddress(req.Address); !ok {
		return reply, errors.New("The jail's local web proxy did not give a valid local address, so nothing changed. This is a yolo bug. Stop the jail, start it again, and report it at the issues page with yolo --version.")
	}
	der, err := base64.StdEncoding.Strict().DecodeString(req.CertificateBase64)
	if err != nil || len(der) == 0 {
		return reply, errors.New("The jail's local web proxy gave a certificate yolo cannot read, so nothing changed. This is a yolo bug. Stop the jail, start it again, and report it at the issues page with yolo --version.")
	}
	if err := callbrokerinput.CheckHTTPFrontCertificate(der, req.Address); err != nil {
		return reply, errors.New("The jail's local web proxy gave a certificate yolo cannot use (" + err.Error() + "), so nothing changed. This is a yolo bug. Stop the jail, start it again, and report it at the issues page with yolo --version.")
	}
	sum := sha256.Sum256(der)
	record := callbrokerinput.PreparedHTTPFrontSeal{Version: callbrokerinput.PreparedHTTPFrontSealVersion,
		Generation: generation, Container: sf.Container, FrontJailID: h.input.FrontJailID, LaunchID: sf.LaunchID,
		BrokerStart: h.start, Loophole: h.input.Loophole, DeclarationHash: h.input.DeclarationHash,
		Address: req.Address, CertificateSHA256: hex.EncodeToString(sum[:]), CertificateDER: der}
	if err := record.Validate(); err != nil {
		return reply, errors.New("The jail's local web proxy setup is incomplete (" + err.Error() + "), so nothing changed. This is a yolo bug. Stop the jail, start it again, and report it at the issues page with yolo --version.")
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		return reply, err
	}
	token, err := svcendpoint.NewToken()
	if err != nil {
		return reply, errors.New("yolo could not create the jail's local proxy token, so nothing changed. Stop the jail and start it again.")
	}
	if err := writeExclusivePrivateLeaf(tokenPath, []byte(token)); err != nil {
		return reply, errors.New("yolo could not save the jail's local proxy token, so nothing changed. Stop the jail and start it again.")
	}
	if h.beforeSealWrite != nil {
		h.beforeSealWrite()
	}
	if err := writeExclusivePrivateLeaf(sealPath, encoded); err != nil {
		_ = os.Remove(tokenPath)
		return reply, errors.New("yolo could not save the jail's local web proxy setup, so nothing changed. Stop the jail and start it again.")
	}
	h.front.seal, h.front.token = &record, token
	tokenSum := sha256.Sum256([]byte(token))
	credential := h.input.HTTPBinding.HTTP.Credential
	return httpFrontSealReply{TokenSHA256: hex.EncodeToString(tokenSum[:]),
		CredentialHeader: credential.Header, CredentialPrefix: credential.Prefix}, nil
}

// handleSeal answers the selected front's one side-effect-free seal operation.
// Its jail identity is the authenticated preamble's, never the frame's hint.
func (h *HTTPHandler) handleSeal(s *hostservice.Session, generation string) {
	raw, present := s.Get("front")
	encoded, err := jsonx.DumpsCompact(raw)
	var req httpFrontSealRequest
	if !present || err != nil || json.Unmarshal([]byte(encoded), &req) != nil {
		s.Stderr("Invalid HTTP front seal; update the selected front.\n")
		s.Exit(64)
		return
	}
	reply, err := h.seal(s.JailID, generation, req)
	if err != nil {
		s.Stderr("HTTP front seal refused: " + err.Error() + "\n")
		s.Exit(64)
		return
	}
	answer, err := json.Marshal(reply)
	if err != nil {
		s.Stderr("HTTP front seal reply cannot be encoded; stop the jail and relaunch.\n")
		s.Exit(64)
		return
	}
	s.StdoutBytes(answer)
	s.Exit(0)
}

// writeExclusivePrivateLeaf creates path 0600 and refuses an existing file or link.
func writeExclusivePrivateLeaf(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		_ = os.Remove(path)
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		_ = os.Remove(path)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}
