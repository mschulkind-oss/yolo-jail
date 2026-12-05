package svcendpoint

import (
	"net"
	"time"
)

// Helpers with no production caller, kept for tests only.

// readAck reads the server's one-byte accept ack under a handshake deadline and
// then clears BOTH deadlines, so the returned conn carries none.
//
// ONLY A CLEAN EOF IS A REJECTION SIGNAL, and that distinction is load-bearing. A
// rejecting listener returns errBadToken and drops the connection WITHOUT writing
// (see verifyToken above), so the client reads zero bytes and gets io.EOF — and
// because the ack precedes the request, nothing else can have closed it yet.
//
// A TIMEOUT or a RESET is not a verdict, it is the connection dying: the listener
// accepted TCP and TLS and then went away mid-handshake. That is exactly what a
// front RESTART looks like — a relaunch republishing over a jail's endpoint file
// while a client is mid-dial — so mapping it to ErrAuthRejected hands a transient
// the message
// reserved for the one fault that needs a human ("your token does not match").
// An earlier version wrapped every read error, which moved that misattribution
// rather than removing it.
func readAck(conn net.Conn) error {
	return readAckUntil(conn, time.Time{})
}
